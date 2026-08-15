// Command mediaserver indexes a video library and serves it over HTTP.
//
// It reads its configuration, opens and migrates the SQLite index, reconciles
// the configured library roots into it, and serves the API on the configured
// address until it is interrupted. Everything it does beyond that lives in
// internal/: this package is wiring, and deliberately holds no logic worth
// testing on its own.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// version is the build's version, stamped at link time by a release build and
// empty otherwise. The health endpoint omits the field when it is empty, which
// is what the contract specifies for a build with no version to report.
var version string

// Timeouts on the HTTP server.
//
// There is deliberately no WriteTimeout. A value long enough to serve a
// two-hour film would leave the JSON API open to a slow reader for two hours;
// a value short enough for the JSON API would cut every stream. The bound is
// applied per route inside internal/api instead.
//
// ReadTimeout is safe for streaming despite that: net/http arms the read
// deadline while it is reading a request and re-arms it for the next request on
// a keep-alive connection, not while a handler is writing. Nothing in this API
// uploads, so the largest body it will ever read is a playback position.
const (
	// readHeaderTimeout bounds how long a client may take to send its request
	// headers, which is what closes the slow-loris window.
	readHeaderTimeout = 10 * time.Second
	// readTimeout bounds reading a whole request.
	readTimeout = 30 * time.Second
	// idleTimeout bounds how long a keep-alive connection may sit unused.
	idleTimeout = 120 * time.Second
	// maxHeaderBytes bounds the header block.
	maxHeaderBytes = 1 << 16
)

// shutdownTimeout bounds the graceful drain after a signal.
//
// It is bounded rather than open-ended because an in-flight request will one
// day be a film somebody is halfway through, and waiting for it would hang
// until the supervisor sends SIGKILL — which is exactly the state where SQLite
// skips its WAL checkpoint. Ten seconds is comfortably inside Home Assistant's
// stop grace period.
const shutdownTimeout = 10 * time.Second

// main runs the server and exits 1 on failure.
//
// It is one call on purpose: os.Exit runs no deferred function, so everything
// with cleanup to do lives in run and this frame owns nothing.
func main() {
	if err := run(context.Background(), os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr, nil); err != nil {
		fmt.Fprintln(os.Stderr, "mediaserver:", err)
		os.Exit(1)
	}
}

// run is main's body, returning an error instead of exiting.
//
// The extraction is what lets every deferred call in here execute before the
// process exits — os.Exit runs none of them — and what lets a test drive a real
// server end to end. ready, when non-nil, is called with the bound address once
// the listener exists, which is how a test started on port 0 discovers the port
// it was given.
func run(
	ctx context.Context,
	args []string,
	lookupEnv func(string) (string, bool),
	stdout, stderr io.Writer,
	ready func(net.Addr),
) error {
	cfg, err := config.Load(args, lookupEnv, stderr)
	if errors.Is(err, config.ErrVersionRequested) {
		fmt.Fprintln(stdout, versionString())
		return nil
	}
	if err != nil {
		return err
	}

	// Deliberately not installed as slog's process-wide default. run is built to
	// be called from a test, and slog.SetDefault is global state that parallel
	// tests would fight over. Nothing needs it: the one component that would
	// otherwise log outside this logger is net/http, and its ErrorLog is wired
	// to this handler explicitly below.
	logger := newLogger(cfg.Log, stderr)

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	warnAboutConfiguration(ctx, logger, cfg)

	db, err := storage.Open(ctx, storage.Options{
		Path:   cfg.IndexPath(),
		Logger: logger,
	})
	if err != nil {
		return err
	}
	defer func() {
		// Reported rather than discarded: closing the index is what checkpoints
		// the write-ahead log, and a failure there is worth knowing about even
		// though the process is leaving anyway.
		if err := db.Close(); err != nil {
			logger.Error("closing the index failed", "error", err)
		}
	}()

	if _, err := db.Libraries().Sync(ctx, configuredLibraries(cfg)); err != nil {
		return err
	}

	server, err := api.New(api.Options{
		Logger:    logger,
		Version:   version,
		StartedAt: time.Now(),
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		// net/http's own errors — a malformed request line, a connection that
		// failed before a handler saw it — arrive as structured records rather
		// than on the standard logger's output.
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	// Listening explicitly rather than through ListenAndServe means a port
	// already in use is an error returned from here, before anything has
	// announced that the server is up.
	listener, err := net.Listen("tcp", cfg.HTTP.Addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.HTTP.Addr, err)
	}
	if ready != nil {
		ready(listener.Addr())
	}
	logger.Info("listening", "addr", listener.Addr().String())

	// Serve returning an error stops the accept loop but leaves handler
	// goroutines running, and run's deferred db.Close would then pull the index
	// out from under them. Harmless while no handler touches it; not harmless
	// once one does.
	defer srv.Close()

	// Buffered so the goroutine can send and exit even on the shutdown path
	// below, where nothing ever receives from this channel.
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(listener) }()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serving: %w", err)

	case <-ctx.Done():
		logger.Info("shutting down")
		// Derived with WithoutCancel because ctx is already cancelled by the
		// time this runs — deriving the deadline from it would make Shutdown
		// return immediately and drain nothing.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			// The drain ran out of time. Close what is left rather than
			// returning with connections still open.
			_ = srv.Close()
			return fmt.Errorf("shutting down: %w", err)
		}
		return nil
	}
}

// newLogger builds the logger from the configured level and format, writing
// every record to w.
//
// w has to be stderr in the running server, and is a parameter only so a test
// can read what was logged. Stdout is reserved for --version, which has to be
// capturable on its own. A file is not an option at all: a request log can
// capture a signed stream URL, which is a working credential until it expires,
// and a file keeps it long after that.
func newLogger(cfg config.Log, w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.Level}

	var handler slog.Handler
	if cfg.Format == config.FormatJSON {
		handler = slog.NewJSONHandler(w, opts)
	} else {
		handler = slog.NewTextHandler(w, opts)
	}
	return slog.New(handler)
}

// versionString renders the build's version for --version.
func versionString() string {
	if version == "" {
		// A build made outside the release pipeline has no version to report,
		// and saying so is more useful than printing an empty line.
		return "mediaserver (development build)"
	}
	return "mediaserver " + version
}

// configuredLibraries converts the configured roots into the domain type the
// storage layer reconciles. The identifiers and timestamps are left zero:
// reconciliation mints one for a root it has not seen and keeps the existing
// one otherwise.
func configuredLibraries(cfg config.Config) []library.Library {
	libraries := make([]library.Library, 0, len(cfg.Libraries))
	for _, configured := range cfg.Libraries {
		libraries = append(libraries, library.Library{
			Name: configured.Name,
			Type: configured.Type,
			Path: configured.Path,
		})
	}
	return libraries
}

// warnAboutConfiguration reports the settings that are legal but probably not
// what was intended, without refusing to start.
//
// Each of these is a condition the server can run in and a household would want
// to know about. None is fatal: the add-on supervisor restarts a container that
// exits, so refusing to start over a missing mount would turn a NAS reboot into
// a restart loop, and the health endpoint deliberately reports on the process
// rather than the library.
func warnAboutConfiguration(ctx context.Context, logger *slog.Logger, cfg config.Config) {
	if cfg.Streaming.SigningKey.Reveal() == "" {
		logger.WarnContext(ctx,
			"no stream-URL signing key is configured; playback URLs cannot be signed")
	}
	if len(cfg.Libraries) == 0 {
		logger.WarnContext(ctx,
			"no library roots are configured; there is nothing to index")
	}

	for _, lib := range cfg.Libraries {
		info, err := os.Stat(lib.Path)
		switch {
		case err != nil:
			// Unwrapped before logging. os.Stat fails with an *fs.PathError,
			// whose message embeds the absolute path — so logging err itself
			// would put the mount layout in the add-on log on every boot with a
			// missing mount, which is the common case this branch exists for
			// and the exact opposite of what the name-only rule intends. The
			// unwrapped errno keeps "no such file or directory" and drops the
			// path; the name is what identifies the root in the add-on's own
			// configuration form anyway.
			reason := err
			if unwrapped := errors.Unwrap(err); unwrapped != nil {
				reason = unwrapped
			}
			logger.WarnContext(ctx, "a configured library root is unreadable",
				"library", lib.Name, "error", reason)
		case !info.IsDir():
			logger.WarnContext(ctx, "a configured library root is not a directory",
				"library", lib.Name)
		}
	}
}
