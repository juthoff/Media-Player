// Command mediaserver indexes a video library and serves it over HTTP.
//
// It reads its configuration, opens and migrates the SQLite index, reconciles
// the configured library roots into it, and serves the API on the configured
// address until it is interrupted. Nothing walks the mount on the way up: the
// roots are reconciled as rows, and the files under them are indexed when a scan
// is asked for through the admin API. Everything it does beyond that lives in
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
	"strings"
	"syscall"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// version is the build's version, stamped at link time by a release build and
// empty otherwise. getServerInfo omits the field when it is empty, which is what
// the contract specifies for a build with no version to report; the health probe
// does not carry it at all, because that operation answers to anyone who can
// reach the port.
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

// minAdminTokenBytes is the shortest admin token worth having, deliberately the
// same number as streaming.MinSigningKeyBytes and kept as its own literal
// rather than borrowed from it.
//
// It is a warning rather than a requirement, which is where the two part
// company: a signing key below its floor is refused outright, because a
// signature nobody can trust is worse than no signature. Raising the crypto
// floor there must not silently move this one, so the two do not share a value.
//
// The two credentials are attacked differently — a signing key is guessed
// offline against an observed signature, an admin token online against this
// server — but the recipe an operator is given for both is the same
// `openssl rand -base64 32`, and a threshold that differed between them would
// only invite someone to work out which one they were looking at.
const minAdminTokenBytes = 32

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

	prober, err := newProber(ctx, logger)
	if err != nil {
		return err
	}

	scan, err := scanner.New(scanner.Options{
		DB:         db,
		Prober:     prober,
		Extensions: cfg.Scan.Extensions,
		Logger:     logger,
	})
	if err != nil {
		return err
	}
	// Declared after the index's own deferred Close, so that it runs before it:
	// deferred calls run in reverse, and a scan still writing into a handle that
	// has gone away is the one thing the scanner can break outside itself.
	defer func() {
		// Derived without cancellation because ctx is already done on the
		// shutdown path, which is the path this matters on.
		drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()

		if err := scan.Shutdown(drainCtx); err != nil {
			logger.Error("stopping the scanner failed", "error", err)
		}
	}()

	// Reveal is the one way to get at a Secret, named so that every use of one
	// is obvious in a diff. This is the only place this particular value is
	// unwrapped, and it goes straight into the streamer without passing through
	// anything that formats or logs.
	stream, err := streaming.New(streaming.Options{
		DB:         db,
		Logger:     logger,
		SigningKey: []byte(cfg.Streaming.SigningKey.Reveal()),
	})
	if err != nil {
		return err
	}

	// The second and last Reveal in this file, for the same reason as the first:
	// the value goes straight into the component that needs it, without passing
	// through anything that formats or logs.
	credentials, err := auth.New(auth.Options{
		DB:         db,
		Logger:     logger,
		AdminToken: cfg.Admin.Token.Reveal(),
	})
	if err != nil {
		return err
	}

	server, err := api.New(api.Options{
		Logger:    logger,
		DB:        db,
		Scanner:   scan,
		Streamer:  stream,
		Auth:      credentials,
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
	// out from under them. Every library operation reads the index, so this is
	// load-bearing rather than a precaution.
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

// newProber resolves ffprobe once, and treats its absence as a warning rather
// than a failure.
//
// The same judgement warnAboutConfiguration makes about an unreachable library
// root, for the same reason: the add-on supervisor restarts a container that
// exits, so refusing to start over a missing ffmpeg package would turn a broken
// image into a restart loop. Nothing in the serving path needs ffprobe either —
// browsing and range-serving read the index and the mount — so refusing to boot
// would take an already-indexed library away from a household that can still
// watch it. A scan reports the absence through the contract's failed state
// instead, and internal/scanner accepts a nil Prober precisely so it can.
//
// Any other error from media.New is a programming fault rather than a
// deployment one, and is returned.
func newProber(ctx context.Context, logger *slog.Logger) (*media.Prober, error) {
	prober, err := media.New(media.Options{Logger: logger})
	switch {
	case errors.Is(err, media.ErrProbeUnavailable):
		// The error itself is not logged: it names the binary and repeats
		// exec.LookPath's cause, neither of which tells an operator anything
		// this sentence does not.
		logger.WarnContext(ctx,
			"ffprobe was not found; library scans will fail until ffmpeg is installed")
		return nil, nil
	case err != nil:
		return nil, err
	}

	logger.InfoContext(ctx, "media inspection is ready", "ffprobe", prober.Binary())
	return prober, nil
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
	// Trimmed and measured exactly as streaming.NewSigner does it, against the
	// same threshold, so that what is warned about here and what is refused
	// there cannot drift apart. A key whose whitespace is the only thing
	// carrying it over the floor must warn rather than pass in silence.
	switch key := strings.TrimSpace(cfg.Streaming.SigningKey.Reveal()); {
	case key == "":
		logger.WarnContext(ctx,
			"no stream-URL signing key is configured; playback URLs cannot be signed")
	case len(key) < streaming.MinSigningKeyBytes:
		// The length is safe to report where the key is not: it says the value
		// is too short without narrowing what it is. The consequence is spelled
		// out because it is the whole point — this is not advice about a
		// weaker signature, it is notice that nothing will be signed at all.
		logger.WarnContext(ctx,
			"the stream-URL signing key is too short to sign with; no playback URL will be issued "+
				"and no stream token will be accepted until it is replaced",
			"bytes", len(key), "minimum", streaming.MinSigningKeyBytes)
	}
	switch token := cfg.Admin.Token.Reveal(); {
	case token == "":
		// The consequence is spelled out rather than left to be discovered: an
		// operator who reads "no admin token" and shrugs will not connect it to a
		// device that cannot be approved half an hour later, on the machine
		// furthest from anyone able to fix it.
		logger.WarnContext(ctx,
			"no admin token is configured; the administration routes will refuse every request, "+
				"so no device can be approved and nothing can pair")
	case len(token) < minAdminTokenBytes:
		logger.WarnContext(ctx,
			"the admin token is shorter than recommended; it is the credential that approves every device",
			"bytes", len(token), "recommended", minAdminTokenBytes)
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
