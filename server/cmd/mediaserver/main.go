// Command mediaserver indexes a video library and serves it over HTTP.
//
// It reads its configuration, opens and migrates the SQLite index, reconciles
// the configured library roots into it, and serves the API on the configured
// address until it is interrupted. Nothing walks the mount on the way up: the
// roots are reconciled as rows, and the files under them are indexed when a scan
// is asked for through the admin API. Everything it does beyond that lives in
// internal/: this package is wiring, and holds as little logic of its own as it
// can. Three things are its own. One is provisioning the stream-URL signing key —
// see signingkey.go, which explains why that decision belongs to the command
// rather than to a package under internal/. Another is the process umask, and
// it is here for a different reason than the key is: a umask is an attribute of
// the process rather than a decision about the library, and only the entry
// point owns the process. The third is answering internal/memlimit's re-exec
// trampoline, for the same reason as the umask — a bound on a forked child's
// own memory is likewise a property of the process rather than of the
// library. Dispatch is main's first statement, not the first thing that
// runs: every package this binary imports has already had its own init() run
// by the time main is entered, Go's own guarantee, unrelated to how the
// binary was invoked. run applies a fourth, related but distinct bound —
// applyMemoryLimit, on this process's own Go runtime rather than on a child
// it forks — once configuration is loaded; see that function's doc for why
// it cannot join the first three here.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"
	// The tz database, built in, for the scan schedule's local time (#44). The
	// binary is static and the add-on's image is not promised to ship
	// /usr/share/zoneinfo, and without either the TZ the Supervisor sets
	// resolves to UTC and "03:00" runs at the wrong hour. The system database
	// still wins where there is one; this is the fallback, about 450 KB.
	_ "time/tzdata"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/schedule"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/streaming"
	"github.com/juthoff/Media-Player/server/internal/webui"
)

// version is the build's version, stamped at link time by the Makefile's build
// targets (`-X main.version=$(VERSION)`: the add-on version, `+`, the short
// commit; see the Makefile's VERSION) and empty for a `go run` or a bare
// `go build`. getServerInfo omits the field when it is empty, which is what
// the contract specifies for a build with no version to report; the health probe
// does not carry it at all, because that operation answers to anyone who can
// reach the port.
var version string

// descendantSweep is what run calls with its logger before the first media
// child starts: media.EnableDescendantSweep, which main sets, or nil, which
// every test leaves it. Once on, the sweep kills every child of the process
// that internal/media is not tracking (#962), and a test binary starts such
// children in parallel; so, like the umask, it is main's to install, never
// run's. Written once by main before run, so no read races it.
var descendantSweep func(*slog.Logger)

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

// minPlausibleMemoryLimitMiB is the smallest runtime.memoryLimitMiB that
// warnAboutConfiguration lets pass without a warning (#273). A set limit below
// it is still applied, never refused: debug.SetMemoryLimit treats it as a soft
// target, so the runtime degrades into near-continuous garbage collection
// rather than failing.
//
// 64 MiB is about three times the roughly 20 MiB resident peak this server was
// measured at, and far enough above a handful of MiB to catch a value written
// in GiB where MiB was meant. It is deliberately not derived from #217's
// numbers (a 736 MiB boot, about 1 GiB recommended): those are an RLIMIT_AS
// address-space floor, while this field is a heap target, and a threshold
// taken from them would warn on perfectly reasonable settings.
const minPlausibleMemoryLimitMiB = 64

// shutdownTimeout bounds the graceful drain after a signal.
//
// It is bounded rather than open-ended because an in-flight request will one
// day be a film somebody is halfway through, and waiting for it would hang
// until the supervisor sends SIGKILL — which is exactly the state where SQLite
// skips its WAL checkpoint. Ten seconds is comfortably inside Home Assistant's
// stop grace period.
const shutdownTimeout = 10 * time.Second

// processUmask is the floor under the permission bits of every file and
// directory this process creates, for the life of the process.
//
// Group-write plus everything belonging to anyone else. That is the requirement
// written as a mask rather than rounded to a more familiar number, and it is by
// value internal/storage's dataDirTightenMask — the floor and the repair agree.
// Written out here rather than borrowed from there for the reason signingkey.go
// gives at length for dataDirMode: exporting a package's internal detail so one
// caller in another directory can read it is the worse trade.
//
// Not 0o077. That would take every data directory this server creates down to
// 0700 and revoke, from another package, the group read-and-traverse
// dataDirMode grants on purpose. 0o027 is the widest floor this tree's stated
// intent allows, and it is also exactly what is wanted: nothing
// group-writable, nothing readable by the rest of the machine.
//
// What it buys is narrower than a umask usually sounds, and worth saying
// without inflating. os.MkdirAll's 0750 and os.CreateTemp's 0600 already sit
// under it, so nothing this command asks for moves. The one creation it
// narrows is the index itself, which SQLite makes at 0644 less the umask —
// and internal/storage's tightening pass takes it to 0600 just after
// migrating, so what the floor covers on its own is the window in between.
// The names SQLite uses beside the index are not reached by it at all: a
// write-ahead log, a shared-memory file or a rollback journal is created with
// the mode of the database file, and an fchmod puts it back there if the umask
// took anything away. They inherit this floor through index.db or not at all.
//
// The thumbnail cache is reached the same way and for the same reason. Its
// directory is asked for at 0750 and each frame is created by os.CreateTemp at
// 0600, both already under this floor; internal/scanner then chmods the frame
// up to 0640 explicitly, and an fchmod is not subject to the mask, so that mode
// is what lands whatever the umask says.
//
// Untyped, so it converts to the int syscall.Umask takes. internal/storage's
// masks are fs.FileMode because they are tested against a mode; this one never
// is.
//
// There is no setting for it. A knob that let an operator widen this would be a
// knob whose only function is to reopen what it closes.
const processUmask = 0o027

// applyUmask installs processUmask and returns the mask it replaced.
//
// Set once and never lifted. A floor taken away around any window is not a
// floor, and there is nothing to lift it for: the mask belongs to the process
// for its whole life, and main's failure path leaves through os.Exit, which
// would run no restore even if one were deferred.
//
// The returned mask has no consumer in the running server — main discards it —
// and is returned so that what it replaced can be asserted on, which is the
// only way to tell this apart from a call that reports the mask it installed.
// run's ready parameter is the same shape for the same reason.
//
// A child process inherits it, so ffprobe and ffmpeg run under it too. Neither
// creates a file — ffprobe prints a document and ffmpeg writes its frame to a
// pipe — so that is a consequence rather than a purpose.
func applyUmask() int {
	return syscall.Umask(processUmask)
}

// applyMemoryLimit sets a soft ceiling on this Go runtime's own accounted
// memory from memoryLimitMiB, when one was configured, and logs what it did
// and what it replaced. It says nothing about the ffprobe and ffmpeg
// children forked elsewhere in this process tree — those carry their own,
// separate RLIMIT_AS ceiling from internal/memlimit.
//
// Left at zero or less, this calls nothing: debug.SetMemoryLimit is never
// invoked, so the process keeps its ordinary GOGC-driven behaviour exactly as
// before this setting existed. The guard is <= 0 rather than == 0 because
// config.Config.Validate already refuses a negative value before this ever
// runs, and treating that refusal as the only thing standing between a
// negative and debug.SetMemoryLimit — which would silently do nothing with
// it, since a negative argument only reads the current limit back — would
// leave this function's own behavior for that input undefined by anything
// visible here. See config.Runtime.MemoryLimitMiB's own doc for why it
// defaults off, and scanner's maxWalkedFiles doc for the arithmetic it
// backstops.
//
// Unlike applyUmask, this cannot run in main before run is called: the value
// comes from configuration, which run is what loads. The conversion to bytes
// cannot overflow int64: config.Config.Validate caps memoryLimitMiB at
// config's own maxMemoryLimitMiB before this ever runs.
func applyMemoryLimit(logger *slog.Logger, memoryLimitMiB int) {
	if memoryLimitMiB <= 0 {
		return
	}
	configured := int64(memoryLimitMiB) << 20

	// A negative argument to debug.SetMemoryLimit reads the current limit
	// back without changing it — the same query internal/memlimit's own
	// RLIMIT_AS clamp uses before deciding whether to tighten a pre-existing
	// ceiling. Mirroring that precedent here: an operator-set GOMEMLIMIT
	// stricter than the configured value is left alone rather than widened,
	// so the two configuration surfaces can never fight to whichever set the
	// limit last.
	previous := debug.SetMemoryLimit(-1)

	applied := min(previous, configured)
	if previous >= configured {
		debug.SetMemoryLimit(configured)
	}

	// math.MaxInt64 is debug.SetMemoryLimit's own sentinel for "nothing had
	// set a limit" — the ordinary case on every boot that does not export
	// GOMEMLIMIT. Rendered as a raw byte count it reads as a real, enormous
	// ceiling rather than the absence of one.
	previousLog := "unlimited"
	if previous != math.MaxInt64 {
		previousLog = strconv.FormatInt(previous, 10)
	}
	logger.Info("applied a Go runtime memory limit",
		"limitMiB", memoryLimitMiB, "previousBytes", previousLog, "appliedBytes", applied)
}

// main answers memlimit's trampoline, sets the umask, arms the media
// descendant sweep for run to turn on (descendantSweep), runs the server, and
// exits 1 on failure.
//
// This frame owns nothing with cleanup to do, which is the invariant the
// one-call shape was protecting: os.Exit runs no deferred function, so anything
// that has to be closed, drained or restored lives in run. applyUmask qualifies
// because it has nothing to undo, and memlimit.Dispatch qualifies more strongly
// still: on the path this process was actually re-exec'd for, it never returns
// at all, so nothing after it in main would run in any case.
//
// The floor is set here rather than in run because run is built to be called
// from a test, and a umask is process-global state that parallel tests would
// fight over — the same argument this file makes about slog.SetDefault below.
// No assertion in the package would flip today: signingkey_test.go and its
// Unix half stage files at 0644 and 0666 in parallel and chmod each one after
// creating it, because the mask the runner carries is already not theirs to
// control.
// What run must not become is the thing that moves it.
//
// Nor in an init function, which fires in the test binary too and offers no
// way to opt out. main is the earliest point in the program that does not, so
// what the floor cannot cover is whatever an imported package's init created
// before it — nothing does today — and there is no seam earlier than this one
// that a test can be kept out of.
//
// Nor through a hook handed to run: that would leave the floor the shipped
// binary sets untested by the path the tests actually drive, and would not make
// the thing that matters — that it is installed before anything creates a
// file — observable either.
func main() {
	memlimit.Dispatch(os.Args[1:])
	applyUmask()
	descendantSweep = media.EnableDescendantSweep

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
// it was given. Every startup line, the listening one included, is already
// written by then, so a caller can read the log as soon as ready returns (#512).
//
// It is main's body less one thing: the process umask, which main installs
// before calling this and which cannot move in here for the reason main
// gives. It does install process-global state of its own. One piece is
// applyMemoryLimit, right below, because that value comes from configuration,
// which only run loads; see that function's doc for why it cannot move to main
// either. The other is the media descendant sweep, turned on in here because it
// logs through this logger, but only when main armed it (descendantSweep).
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
	// Before anything starts a child, and before the logger and the sweep below
	// install process-global state a refused boot would leave behind.
	if err := refuseServerUIDInChildRange(cfg.Runtime, currentServerUIDs()); err != nil {
		return err
	}

	// Deliberately not installed as slog's process-wide default. run is built to
	// be called from a test, and slog.SetDefault is global state that parallel
	// tests would fight over. Nothing needs it: the one component that would
	// otherwise log outside this logger is net/http, and its ErrorLog is wired
	// to this handler explicitly below.
	logger := newLogger(cfg.Log, stderr)
	applyMemoryLimit(logger, cfg.Runtime.MemoryLimitMiB)
	// Before media.New, whose self-checks are the first children.
	if descendantSweep != nil {
		descendantSweep(logger)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Which build this is, first of all: a log that never names the commit
	// cannot say whether a fix has reached the device it was pushed to (#86).
	revision, modified := buildRevision()
	logger.InfoContext(ctx, "starting", "version", version, "revision", revision, "modified", modified)

	warnAboutConfiguration(ctx, logger, cfg)

	db, err := storage.Open(ctx, storage.Options{
		Path:       cfg.IndexPath(),
		Logger:     logger,
		PriorState: cfg.PriorStatePaths(),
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

	libraries, err := db.Libraries().Sync(ctx, configuredLibraries(cfg))
	if err != nil {
		return err
	}

	prober, err := newProber(ctx, logger, childIdentity(cfg.Runtime))
	if err != nil {
		return err
	}

	// Resolved once, ahead of every consumer that needs it: streaming derives its
	// own signing key from this text, the scanner derives an independent
	// image-id key from the same text below, and newThumbnailer withholds
	// ffmpeg altogether when the text is too short to sign with. Its position is
	// free of storage.Open above — writeSigningKey creates the data directory
	// itself. Nothing here can fail the boot — see resolveSigningKey.
	signingKey := resolveSigningKey(ctx, logger, cfg)

	thumbnailer, err := newThumbnailer(ctx, logger, cfg, signingKey)
	if err != nil {
		return err
	}
	converter, err := newSubtitleConverter(ctx, logger, cfg, thumbnailer)
	if err != nil {
		return err
	}

	// Before the Scanner exists, and therefore before any scan can be admitted:
	// whatever is left at that shape is the residue of a process that died
	// between a cache entry's create and its rename, and nothing this boot has
	// written yet.
	//
	// Deliberately not conditional on a thumbnailer or a converter. Litter from
	// an earlier run is on the volume whether or not this boot found ffmpeg, and
	// both directories are handed to the Scanner either way.
	if litter := scanner.SweepThumbnailLitter(cfg.ThumbnailDir()); litter > 0 {
		logger.InfoContext(ctx, "removed half-written thumbnails left by an earlier run",
			"files", litter)
	}
	if litter := scanner.SweepSubtitleLitter(cfg.SubtitleDir()); litter > 0 {
		logger.InfoContext(ctx, "removed half-written subtitles left by an earlier run",
			"files", litter)
	}

	// Rotating this key rotates every image id, so the next scan re-extracts the
	// whole thumbnail cache — including on resolveSigningKey's in-memory fallback.
	//
	// Derived even under a key too short to sign with, because scanner.New
	// requires one: a scan still computes the ids of files it already holds, to
	// keep the sweep off their cached frames. Those ids stay inside the scan.
	// With no thumbnailer nothing new is minted, so nothing derived from a
	// guessable key reaches a list response that was not already there.
	imageIDKey, err := library.DeriveImageIDKey(signingKey)
	if err != nil {
		// Unlike streaming's own deriveKey, this is not structurally
		// unreachable: DeriveImageIDKey applies no floor to a short configured
		// key, so a build running under GODEBUG=fips140=only against a
		// signing key under 14 bytes can reach it — see that function's own
		// doc. It also refuses an empty secret, which resolveSigningKey never
		// hands it. Surfaced as a boot failure rather than ignored because a build
		// where it started failing would otherwise mint unkeyed image ids
		// with nothing to say why.
		return err
	}
	// The subtitle cache's own key, from the same text and on the same terms
	// (#607, ADR 0019). Only a converter mints under it, and a converter is
	// built only behind the same signing-key gate as the thumbnailer, so
	// nothing derived from a guessable key names a cached subtitle.
	subtitleIDKey, err := library.DeriveSubtitleIDKey(signingKey)
	if err != nil {
		return err
	}

	scan, err := scanner.New(scanner.Options{
		DB:                 db,
		Prober:             prober,
		Thumbnailer:        thumbnailer,
		ThumbnailDir:       cfg.ThumbnailDir(),
		SubtitleConverter:  converter,
		SubtitleDir:        cfg.SubtitleDir(),
		SubtitleIDKey:      subtitleIDKey,
		Extensions:         cfg.Scan.Extensions,
		Logger:             logger,
		NumberingOverrides: numberingOverrides(cfg),
		BareSeasonFolders:  bareSeasonFolders(cfg),
		ImageIDKey:         imageIDKey,
		Roots:              libraryPaths(libraries),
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

	// signingKey is resolved above rather than here, since streaming stopped
	// being its only consumer. A key too short to sign with still costs this
	// deployment its playback and its new thumbnails, and never its boot — see
	// streaming.ErrKeyTooShort and newThumbnailer.
	stream, err := streaming.New(streaming.Options{
		DB:          db,
		Logger:      logger,
		SigningKey:  signingKey,
		Roots:       libraryPaths(libraries),
		Lifetime:    cfg.Streaming.Lifetime,
		IdleTimeout: cfg.Streaming.IdleTimeout,
		// Now is left unset. It exists on Options for a test to inject a
		// clock, not for an operator to configure one — nothing sensible
		// goes in a settings form for "which function tells the time" — so
		// nil here reaches streaming.New's own default of time.Now, the same
		// as leaving Lifetime or IdleTimeout at their own zero value does.
	})
	if err != nil {
		return err
	}

	// Reveal is the one way at a Secret, named so that every use of one shows up
	// in a diff. This value goes straight into auth, through nothing that
	// formats or logs.
	credentials, err := auth.New(auth.Options{
		DB:         db,
		Logger:     logger,
		AdminToken: cfg.Admin.Token.Reveal(),
	})
	if err != nil {
		return err
	}

	// A binary compiled without `make build-web` first embeds no client. It still
	// serves the API, so this is a warning rather than a refusal, and it is the
	// one place an operator learns why the root answers 404.
	ui := webui.FS()
	if ui == nil {
		logger.Warn("this binary was built without the web client; build it with `make build`")
	}
	// A race build runs every media child without its address-space ceiling
	// (internal/memlimit, #17). That is right for `make test-race` and wrong
	// anywhere else, so it is said once, at startup.
	if memlimit.RaceBuild {
		logger.Warn("this is a race-instrumented build: media children run without their address-space ceiling; build with `make build`")
	}

	// Listening explicitly rather than through ListenAndServe means a port
	// already in use is an error returned from here, before anything has
	// announced that the server is up. Bound ahead of api.New for the same
	// reason it is bound ahead of Serve: startedAt is what getServerInfo
	// reports as uptime, and "began serving" is this instant, not the one
	// construction happened to reach — everything above is setup a client
	// cannot see, and everything below is answering requests.
	listener, err := net.Listen("tcp", cfg.HTTP.Addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.HTTP.Addr, err)
	}
	// Closed on every return from here until srv.Serve takes ownership of it
	// below, via the same srv.Close deferred there — a second Close on an
	// already-closed listener is a no-op error this discards. Binding ahead of
	// api.New opens exactly one early-return window that did not exist before
	// this instant moved earlier; nothing api.New currently checks can fail
	// against a valid Options struct, but the fix costs nothing and outlives
	// today's preconditions.
	listenerOwned := false
	defer func() {
		if !listenerOwned {
			_ = listener.Close()
		}
	}()
	startedAt := time.Now()

	server, err := api.New(api.Options{
		Logger:          logger,
		DB:              db,
		Scanner:         scan,
		Streamer:        stream,
		Auth:            credentials,
		Version:         version,
		StartedAt:       startedAt,
		ThumbnailDir:    cfg.ThumbnailDir(),
		SubtitleDir:     cfg.SubtitleDir(),
		LibraryIDs:      libraryIDs(libraries),
		AllowedHosts:    cfg.HTTP.AllowedHosts,
		TrustedProxies:  cfg.HTTP.TrustedProxyPrefixes(),
		TrustedHops:     cfg.HTTP.TrustedHopPrefixes(),
		IdentityProxies: cfg.HTTP.IdentityProxyPrefixes(),
		WebUI:           ui,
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

	// See api.LimitConnections' doc for why the caps live in one wrapper in
	// internal/api rather than here, why the per-address caps are checked
	// ahead of the total one, and why this is not built on
	// golang.org/x/net/netutil.LimitListener despite copying its shape. Zero
	// disables any cap, matching every other numeric setting internal/config
	// exposes; LimitConnections itself treats all-zero as "return the
	// listener unwrapped" rather than a no-op wrapper.
	listener = api.LimitConnections(listener, api.ConnLimits{
		Total:           cfg.HTTP.MaxConnections,
		PerAddress:      cfg.HTTP.MaxConnectionsPerAddress,
		PerAddressGroup: cfg.HTTP.MaxConnectionsPerAddressGroup,
	}, logger)

	// Admitted before the listening line and ready, so whoever ready tells the
	// server is up already sees the run in getScanStatus (#899). A refusal is
	// logged rather than returned: a boot that failed over it would be the
	// restart loop internal/config's package doc warns about, and the admin
	// scan route is still there to try again.
	if cfg.Scan.OnStartup {
		startStartupScan(ctx, scan, logger)
	}
	// Armed before the listening line so its "scheduled a daily library scan"
	// line is out before ready (#512), and its stop deferred here, after the
	// scanner's Shutdown was deferred above, so it runs first: the schedule
	// has stopped admitting scans before the scanner is drained, and it stops
	// on every return from run, not only on a signal (#44).
	if at, ok := cfg.Scan.DailyAt(); ok {
		stopSchedule := startScanSchedule(ctx, at, schedule.System, scan, logger)
		defer stopSchedule()
	}

	// Logged before ready is called, so whoever ready tells the address to can
	// read every startup line, this one included, without waiting for it (#512).
	logger.Info("listening", "addr", listener.Addr().String())
	if ready != nil {
		ready(listener.Addr())
	}

	// Serve returning an error stops the accept loop but leaves handler
	// goroutines running, and run's deferred db.Close would then pull the index
	// out from under them. Every library operation reads the index, so this is
	// load-bearing rather than a precaution.
	defer srv.Close()
	// From here, srv.Close above owns closing listener; the earlier defer backs
	// off rather than closing it out from under Serve.
	listenerOwned = true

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

// startStartupScan admits the scan config.Scan.OnStartup asks for: an
// incremental scan of every configured root, the same one an empty
// startLibraryScan body starts, so the empty-root refusal still protects an
// unmounted share. ctx bounds only the admission; the run itself belongs to
// the Scanner and is drained by its Shutdown.
func startStartupScan(ctx context.Context, scan *scanner.Scanner, logger *slog.Logger) {
	if _, err := scan.Start(ctx, scanner.Request{}); err != nil {
		logger.WarnContext(ctx, "the startup scan was not started", "error", err)
		return
	}
	logger.InfoContext(ctx, "started the startup scan")
}

// scanStarter is the part of *scanner.Scanner the scan schedule uses, an
// interface so a test can answer Start without an index behind it.
type scanStarter interface {
	// Start admits a scan, or refuses it; see scanner.Scanner.Start.
	Start(ctx context.Context, req scanner.Request) (scanner.Status, error)
}

// startScanSchedule rescans every root daily at at, by clock's reading, until
// ctx is done or the returned stop is called (#44). It logs the time it
// scheduled and the first run before it returns, runs schedule.Run on a
// goroutine of its own, and admits each run through scheduledScan.
//
// stop cancels the schedule and waits for its goroutine to return, so once it
// has returned no further scan is admitted; it is safe to call more than once.
// A run whose scan is still going when stop is called is the scanner's own to
// drain — stop waits only for the admission, which never blocks on the scan.
func startScanSchedule(ctx context.Context, at schedule.Daily, clock schedule.Clock, scan scanStarter,
	logger *slog.Logger) (stop func()) {
	logger.InfoContext(ctx, "scheduled a daily library scan",
		"at", at.String(), "next", at.Next(clock.Now()))

	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		schedule.Run(ctx, at, clock, func(ctx context.Context) { scheduledScan(ctx, scan, logger) })
	}()
	return func() {
		cancel()
		<-done
	}
}

// scheduledScan admits one scheduled scan: an incremental scan of every root,
// the one an empty startLibraryScan body starts, so the empty-root refusal
// still protects an unmounted share. A scan already running — an operator's,
// or the startup scan — is reported and the run skipped, never queued: the
// next night's comes round anyway, and a queued one would walk the share again
// right after a scan that just did. A refusal because ctx ended meanwhile, the
// server shutting down as the run came due, is not logged at all. Any other
// refusal is a warning, as it is for the startup scan, and the schedule
// carries on.
func scheduledScan(ctx context.Context, scan scanStarter, logger *slog.Logger) {
	_, err := scan.Start(ctx, scanner.Request{})
	switch {
	case errors.Is(err, scanner.ErrScanInProgress):
		logger.InfoContext(ctx, "skipped the scheduled scan; a scan is already running")
	case err != nil && ctx.Err() != nil:
		// The server began shutting down between the timer firing and the
		// admission; nothing went wrong, so nothing is said.
	case err != nil:
		logger.WarnContext(ctx, "the scheduled scan was not started", "error", err)
	default:
		logger.InfoContext(ctx, "started the scheduled scan")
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
// Any other error from media.New is returned, and stops the server booting
// rather than degrading: unlike a missing binary, this is a resolved ffprobe
// this build cannot actually use for every probe alike — a rejected argv
// (#208) or an unusable /dev/fd (#324) — and letting a scan run against it
// would misread that machine fault as a wave of per-file refusals rather
// than surface it at boot, where an operator can act on it. A configured
// runAs this server cannot switch to, because it is not root, fails the same
// way, through the self-checks media.New runs as that identity.
func newProber(ctx context.Context, logger *slog.Logger, runAs *media.Identity) (*media.Prober, error) {
	prober, err := media.New(media.Options{Logger: logger, MemoryLimit: media.ProbeMemoryLimit, RunAs: runAs})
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

// newThumbnailer resolves ffmpeg once, when signingKey is long enough to sign
// with, and treats its absence as a warning rather than a failure. Under a
// shorter key it returns nil and a nil error without looking for ffmpeg at all;
// see the last paragraph.
//
// The same judgement newProber makes, and for a milder case. A missing ffprobe
// costs a scan the ability to index anything; a missing ffmpeg costs it only the
// pictures, and a household with an indexed library can still browse it and
// watch it. Refusing to boot over either would turn a broken image into a
// restart loop under the add-on supervisor, and this one would do it for
// thumbnails.
//
// In practice one package supplies both binaries — deploy/addon installs ffmpeg
// and the add-on's only runtime dependency is that package — so a deployment
// carrying one and not the other is unusual. It is still resolved separately,
// because exec.LookPath is the only thing that can answer and an image built by
// hand is not obliged to be tidy.
//
// Any other error from media.NewThumbnailer is returned, for newProber's own
// reason: a rejected argv (#208) or an unusable /dev/fd (#324) is a resolved
// ffmpeg every extraction would fail identically, which construction refuses
// rather than lets a scan discover silently, one warning per file forever.
// An ffmpeg that cannot compose posters is the exception: NewThumbnailer warns
// and still returns a Thumbnailer, which grabs every frame and composes no
// poster (#87).
//
// A signingKey too short to sign with is a third way to have no thumbnailer,
// answered before ffmpeg is looked for (#352), and judged by signingKeyUsable so
// it cannot disagree with the warning resolveSigningKey gives. Every image id is
// keyed from that key and appears in every list response, so an id minted under
// a short one is an offline guessing oracle for it, in a deployment that already
// plays nothing. Nothing is logged here, because resolveSigningKey's warning
// already names the thumbnails. One cost: an ffmpeg that would be refused goes
// unnoticed until the key is replaced, which is when it would first be used —
// so this path cannot fail the boot even on an image whose ffmpeg is unusable.
//
// signingKey must therefore be resolveSigningKey's result, which is what makes
// run call that first.
func newThumbnailer(ctx context.Context, logger *slog.Logger, cfg config.Config, signingKey []byte) (*media.Thumbnailer, error) {
	if !signingKeyUsable(signingKey) {
		return nil, nil
	}

	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
		Logger: logger, MemoryLimit: media.ExtractMemoryLimit, RunAs: childIdentity(cfg.Runtime),
	})
	switch {
	case errors.Is(err, media.ErrExtractUnavailable):
		// The error itself is not logged, for the reason newProber gives: it
		// names the binary and repeats exec.LookPath's cause, neither of which
		// adds anything to this sentence.
		logger.WarnContext(ctx,
			"ffmpeg was not found; scans will index the library but generate no thumbnails")
		return nil, nil
	case err != nil:
		return nil, err
	}

	// posters is false only where NewThumbnailer has just warned that this
	// ffmpeg cannot compose them (#87); the ready line records it beside the
	// binary so the two lines read together.
	logger.InfoContext(ctx, "thumbnail extraction is ready",
		"ffmpeg", thumbnailer.Binary(), "cache", cfg.ThumbnailDir(), "posters", thumbnailer.ComposesPosters())
	return thumbnailer, nil
}

// newSubtitleConverter builds the ffmpeg-backed subtitle converter the scanner
// caches WebVTT with (#607, ADR 0019), or returns nil when there is to be none.
//
// It rides on newThumbnailer's answer rather than asking its own questions: a
// nil thumbnailer means ffmpeg is missing or the signing key is too short, and
// in either case newThumbnailer or resolveSigningKey has already said so —
// the converter needs the same binary and mints under a key derived from the
// same text, so it answers nil, nil without resolving anything or logging a
// second line. Given a thumbnailer it resolves the same ffmpeg once more and
// runs the converter's own self-check, a real conversion of a staged SubRip
// cue: a build that extracts frames but lacks the webvtt encoder or the srt
// demuxer is a resolved binary every conversion would fail identically, which
// is refused at boot on newThumbnailer's reasoning for its own argv check
// rather than discovered one warning per track per scan.
//
// thumbnailer must be newThumbnailer's result, which is what makes run call
// that first.
func newSubtitleConverter(ctx context.Context, logger *slog.Logger, cfg config.Config, thumbnailer *media.Thumbnailer) (*media.SubtitleConverter, error) {
	if thumbnailer == nil {
		return nil, nil
	}

	converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{
		Binary: thumbnailer.Binary(), Logger: logger, MemoryLimit: media.ExtractMemoryLimit,
		RunAs: childIdentity(cfg.Runtime),
	})
	if err != nil {
		return nil, err
	}

	logger.InfoContext(ctx, "subtitle conversion is ready",
		"ffmpeg", converter.Binary(), "cache", cfg.SubtitleDir())
	return converter, nil
}

// childIdentity turns runtime.childUid and runtime.childGid into the identity
// the three media constructors run their children as (#717), or nil when the
// pair is unset and the children run as this server. config.Validate has
// already held both to a uint32 and to being set together, so the conversion
// cannot wrap and a half-set pair never reaches here. runtime.childUidCount
// becomes the identity's UIDCount, the range each concurrent child leases its
// own uid from (#1111); Validate holds UID+UIDCount-1 within a uint32 too.
func childIdentity(rt config.Runtime) *media.Identity {
	if rt.ChildUID == 0 && rt.ChildGID == 0 {
		return nil
	}
	return &media.Identity{UID: uint32(rt.ChildUID), GID: uint32(rt.ChildGID), UIDCount: uint32(rt.ChildUIDCount)} //nolint:gosec // config.Validate holds all three to a uint32, so no conversion can wrap
}

// errChildRangeHoldsServerUID is the sentinel refuseServerUIDInChildRange
// wraps, so a test and a caller can tell this refusal from any other boot error.
var errChildRangeHoldsServerUID = errors.New("the server's own uid is in the child uid range")

// refuseServerUIDInChildRange refuses a configuration whose child uids include
// any of the server's own uids (#1170, #1207): the real and the effective uid,
// and the saved one, since kill(2) matches a target by its real or saved uid
// too, so a setuid install could keep the server out of the range by euid
// alone. The range is ChildUID through ChildUID+ChildUIDCount-1, one uid when
// the count is unset, and a child leased a uid the server holds would run, with
// the thread that kills a released uid's leftovers, as the server: a decoder exploit in that child could signal
// the server, and would hold the admin token and the signing key. uids is
// currentServerUIDs(), a parameter so a test that is not that uid can drive
// every branch. The first match in the order real, effective, saved is named.
//
// A root server and a server with no child identity are never refused: uid 0 is
// below any range, since an identity needs both ids non-zero. config.Validate
// has already held the range within a uint32, so the arithmetic below cannot
// wrap in an int64. It is main's check rather than Validate's because Validate
// is a pure function of the configuration and knows nothing of the process.
func refuseServerUIDInChildRange(rt config.Runtime, uids serverUIDs) error {
	if childIdentity(rt) == nil {
		return nil
	}
	count := max(rt.ChildUIDCount, 1)
	first, last := int64(rt.ChildUID), int64(rt.ChildUID)+int64(count)-1
	for _, u := range []struct {
		kind string
		uid  int
	}{{"real", uids.Real}, {"effective", uids.Effective}, {"saved", uids.Saved}} {
		if u.uid <= 0 || int64(u.uid) < first || int64(u.uid) > last {
			continue
		}
		return fmt.Errorf("runtime.childUid: the server's own %s uid %d is in the child uid range %d through %d; "+
			"a media child would run as the server itself, so give the children uids of their own: %w",
			u.kind, u.uid, first, last, errChildRangeHoldsServerUID)
	}
	return nil
}

// warnAboutChildIdentity warns when the server runs as root on linux with no
// child identity configured: every ffprobe and ffmpeg it starts then parses
// files from the share as root, where a decoder exploit could read the admin
// token and the signing key. euid and goos are os.Geteuid() and runtime.GOOS,
// parameters so a test that is neither root nor on linux can drive the branch.
// A server that is not root has nothing to drop, and off linux the add-on does
// not run, so both stay quiet.
func warnAboutChildIdentity(ctx context.Context, logger *slog.Logger, rt config.Runtime, euid int, goos string) {
	if euid != 0 || goos != "linux" || childIdentity(rt) != nil {
		return
	}
	logger.WarnContext(ctx,
		"running as root with no runtime.childUid and runtime.childGid; ffprobe and ffmpeg will "+
			"parse library files as root")
}

// versionString renders the build's version for --version.
func versionString() string {
	if version == "" {
		// A build made without make (go run, a bare go build) has no version to report,
		// and saying so is more useful than printing an empty line.
		return "mediaserver (development build)"
	}
	return "mediaserver " + version
}

// buildRevision returns the version-control revision the binary was built
// from and whether the tree had uncommitted changes then, as the Go toolchain
// stamped them. A binary built outside a checkout, or with -buildvcs=false,
// carries neither, and gets an empty revision and false.
func buildRevision() (revision string, modified bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	return revision, modified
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

// libraryPaths extracts the configured root paths, for streaming.Options.Roots
// and scanner.Options.Roots — the set a stored library row's path is checked
// against before the streamer will open anything beneath it, or the scanner
// walk it.
//
// It exists because the index is not evidence of configuration. Library
// reconciliation never deletes a row, so a root an operator has since removed
// from the configuration still resolves out of the index on every later boot,
// and without this list the streamer would go on serving files under it and
// every scan would go on probing them. What this boot was actually given has to
// travel there separately, and this is the carrier.
//
// Takes the slice Sync itself returned, not a second pass over cfg: both
// consumers match these paths against a stored row exactly, so a value read
// back from storage is structurally guaranteed to agree with it, where
// re-deriving from cfg would only coincidentally agree for as long as syncOne
// keeps writing a root's path back unchanged. Empty when nothing is
// configured, which correctly leaves both trusting no root at all.
func libraryPaths(libraries []library.Library) []string {
	paths := make([]string, len(libraries))
	for i, lib := range libraries {
		paths[i] = lib.Path
	}
	return paths
}

// libraryIDs extracts the configured roots' identifiers, for api.Options.LibraryIDs
// — the set the catalog holds a title to before it lists or serves it.
//
// The catalog's counterpart to libraryPaths, and taken from the same Sync result
// for the same reason: a title the streamer refuses to play because its root was
// dropped from the configuration must not still be offered in a listing, so the
// two sets have to describe the same rows. Empty when nothing is configured,
// which leaves the catalog empty.
func libraryIDs(libraries []library.Library) []string {
	ids := make([]string, len(libraries))
	for i, lib := range libraries {
		ids[i] = lib.ID
	}
	return ids
}

// numberingOverrides converts cfg's per-library numbering-mode override
// configuration into the shape internal/scanner consumes: keyed by library
// name, then by series folder name.
//
// Keyed by name rather than carried on the library.Library configuredLibraries
// builds above, because that value round-trips through the index between here
// and where the scanner reads it back — LibraryRepo.Sync persists only its
// name, type, path and identifiers, so an override field placed there would
// silently vanish before the scanner ever saw it. Name is safe as the key:
// Config.Validate rejects a duplicate library name, and library reconciliation
// keeps a root's stored name equal to the current config's on every restart.
func numberingOverrides(cfg config.Config) map[string]map[string]naming.Override {
	overrides := make(map[string]map[string]naming.Override, len(cfg.Libraries))
	for _, lib := range cfg.Libraries {
		if len(lib.NumberingOverrides) == 0 {
			continue
		}
		// Two ordered lists collapse into maps here, which is lossless only
		// because Config.Validate already rejected a duplicate series name and
		// a duplicate season number within one series — otherwise the last
		// entry would silently win with no error and no log.
		perSeries := make(map[string]naming.Override, len(lib.NumberingOverrides))
		for _, series := range lib.NumberingOverrides {
			seasons := make(map[int]library.NumberingMode, len(series.Seasons))
			for _, season := range series.Seasons {
				seasons[season.Number] = season.Mode
			}
			perSeries[series.Series] = naming.Override{Series: series.Mode, Seasons: seasons}
		}
		overrides[lib.Name] = perSeries
	}
	return overrides
}

// bareSeasonFolders collects the names of the libraries in cfg that opted into
// bare-number season folders, the set internal/scanner's
// Options.BareSeasonFolders reads (#613). Keyed by name for the reason
// numberingOverrides gives. Never nil, so the scanner holds an empty set
// rather than a nil one when nothing opted in.
func bareSeasonFolders(cfg config.Config) map[string]struct{} {
	optedIn := make(map[string]struct{})
	for _, lib := range cfg.Libraries {
		if lib.BareSeasonFolders {
			optedIn[lib.Name] = struct{}{}
		}
	}
	return optedIn
}

// warnAboutConfiguration reports the settings that are legal but probably not
// what was intended, or that trade away a protection the household should know
// it gave up, without refusing to start.
//
// Each of these is a condition the server can run in and a household would want
// to know about. None is fatal: the add-on supervisor restarts a container that
// exits, so refusing to start over a missing mount would turn a NAS reboot into
// a restart loop, and the health endpoint deliberately reports on the process
// rather than the library.
//
// The signing key is not among them, though it used to be. It is reported by
// resolveSigningKey instead, which is also what provisions it — the two have to
// be decided together, or what a household is told and what the server did drift
// apart.
//
// The child identity, the connection caps, the allowed hosts and the library
// roots are each reported by a function of their own, called from here in a
// fixed order: the sequence of calls below is the order the boot log carries
// the warnings in.
func warnAboutConfiguration(ctx context.Context, logger *slog.Logger, cfg config.Config) {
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
		// The token's own length is not logged, unlike the signing key's
		// equivalent warning in resolveSigningKey: that key is refused and
		// signs nothing once it is too short, while this token is still
		// accepted and still authenticates every admin request, so its
		// length is exactly the fact an online guesser benefits from reading
		// in a log. recommended is a fixed constant and discloses nothing
		// about the configured value.
		logger.WarnContext(ctx,
			"the admin token is shorter than recommended; it is the credential that approves every device",
			"recommended", minAdminTokenBytes)
	}
	if len(cfg.Libraries) == 0 {
		logger.WarnContext(ctx,
			"no library roots are configured; there is nothing to index")
	}
	// Zero is unset and never warns: no limit is applied at all.
	if limit := cfg.Runtime.MemoryLimitMiB; limit > 0 && limit < minPlausibleMemoryLimitMiB {
		logger.WarnContext(ctx,
			"runtime.memoryLimitMiB is implausibly low; the Go runtime will collect garbage "+
				"near-continuously, and a value meant in GiB may have been written in MiB",
			"limitMiB", limit,
			"recommendedMinMiB", minPlausibleMemoryLimitMiB)
	}
	warnAboutChildIdentity(ctx, logger, cfg.Runtime, os.Geteuid(), runtime.GOOS)

	warnAboutConnectionCaps(ctx, logger, cfg)

	// Config.Validate already refuses anything past the contract's hour, so
	// what is left here is legal — but per ADR 0006 a signed URL travels over
	// plain HTTP and is only safe because it expires. Raising the lifetime
	// stretches how long one observed on the LAN can be replayed, and revoking
	// the device it was issued to does not withdraw it — only rotating the
	// signing key does — so the household is told the trade it made.
	// Zero means DefaultLifetime and is deliberately not caught by the `>`.
	if cfg.Streaming.Lifetime > streaming.DefaultLifetime {
		logger.WarnContext(ctx,
			"the signed stream URL lifetime is raised above the default; a URL observed on plain HTTP "+
				"can be replayed for that long, and revoking a device does not withdraw one; "+
				"only rotating the signing key does",
			"lifetime", cfg.Streaming.Lifetime,
			"default", streaming.DefaultLifetime)
	}

	warnAboutAllowedHosts(ctx, logger, cfg)

	warnAboutLibraryRoots(ctx, logger, cfg)
}

// warnAboutConnectionCaps is the part of warnAboutConfiguration that reports
// the http connection caps: one disabled, or set so that it adds no protection
// beyond another.
//
// warnAboutConfiguration calls it after the child identity and before the
// stream lifetime, which is where these warnings stand in the boot log.
func warnAboutConnectionCaps(ctx context.Context, logger *slog.Logger, cfg config.Config) {
	// Unlike the settings warnAboutConfiguration checks before calling this, a
	// zero cap is not a typo this server can tell apart from a deliberate
	// choice — internal/config.Defaults ships all three positive, so reaching
	// zero here took an explicit override. It is still worth a line: every
	// route including /healthz is unauthenticated to a connection, so a cap
	// left at zero is the one setting standing between an unauthenticated LAN
	// host and the process running out of memory one connection at a time.
	if cfg.HTTP.MaxConnections == 0 {
		logger.WarnContext(ctx,
			"no total connection cap is configured; a single LAN host can hold open "+
				"connections without limit")
	}
	if cfg.HTTP.MaxConnectionsPerAddress == 0 {
		logger.WarnContext(ctx,
			"no per-address connection cap is configured; a single LAN host can claim "+
				"every connection the total cap allows")
	}
	// Legal and never refused by Config.Validate, because nothing about it is
	// harmful — a household that set both probably meant the smaller one to
	// add protection beyond the total, and at this setting it does not: one
	// address can still reach the per-address cap and, since that equals or
	// exceeds the total, still ends up holding every connection the total
	// allows. The per-address check does still fire at exact equality — it
	// refuses that address's next connection before the total's own check
	// would — but by then the outcome is the same as if only the total cap
	// existed, which is what this warns about rather than whether the check
	// technically runs.
	if cfg.HTTP.MaxConnections > 0 && cfg.HTTP.MaxConnectionsPerAddress >= cfg.HTTP.MaxConnections {
		logger.WarnContext(ctx,
			"the per-address connection cap is not below the total; "+
				"one address can still claim every connection the total allows",
			"maxConnections", cfg.HTTP.MaxConnections,
			"maxConnectionsPerAddress", cfg.HTTP.MaxConnectionsPerAddress)
	}
	// The group cap has two ways to be legal and useless, one on either side.
	// At or above the total it never binds, which is issue #365 back again. At
	// or below the per-address cap, one device fills its whole /64 on its own
	// and every other IPv6 device sharing that prefix — on a home LAN, usually
	// every IPv6 device in the house — is refused while it does.
	if cfg.HTTP.MaxConnectionsPerAddressGroup == 0 {
		logger.WarnContext(ctx,
			"no per-address-group connection cap is configured; a single IPv6 host can claim "+
				"every connection the total cap allows by spreading across its own addresses")
	}
	if cfg.HTTP.MaxConnections > 0 && cfg.HTTP.MaxConnectionsPerAddressGroup >= cfg.HTTP.MaxConnections {
		logger.WarnContext(ctx,
			"the per-address-group connection cap is not below the total; "+
				"one IPv6 host can still claim every connection the total allows",
			"maxConnections", cfg.HTTP.MaxConnections,
			"maxConnectionsPerAddressGroup", cfg.HTTP.MaxConnectionsPerAddressGroup)
	}
	if cfg.HTTP.MaxConnectionsPerAddress > 0 && cfg.HTTP.MaxConnectionsPerAddressGroup > 0 &&
		cfg.HTTP.MaxConnectionsPerAddressGroup <= cfg.HTTP.MaxConnectionsPerAddress {
		logger.WarnContext(ctx,
			"the per-address-group connection cap is not above the per-address cap; "+
				"one device can fill its /64 and lock out every other device sharing it",
			"maxConnectionsPerAddress", cfg.HTTP.MaxConnectionsPerAddress,
			"maxConnectionsPerAddressGroup", cfg.HTTP.MaxConnectionsPerAddressGroup)
	}
}

// warnAboutAllowedHosts is the part of warnAboutConfiguration that reports
// each http.allowedHosts entry under a public top-level domain, as
// hostname.UnderPublicTLD rules on it. The zones its advice names are written
// out here, .lan among them, which is a private label rather than one of the
// LAN-only zones; TestWarnAboutAllowedHosts holds each to a zone the warning
// stays quiet about.
//
// warnAboutConfiguration calls it after the stream lifetime and before the
// library roots, which is where this warning stands in the boot log.
func warnAboutAllowedHosts(ctx context.Context, logger *slog.Logger, cfg config.Config) {
	// Legal, and sometimes the only name a household has, but each such entry
	// hands back the protection http.allowedHosts exists for: whoever controls
	// the zone above it can publish that exact name, and a browser resolving
	// through DNS over HTTPS before falling back to the router can be rebound
	// through it (ADR 0017). Logged per entry so the household can see which.
	for _, host := range cfg.HTTP.AllowedHosts {
		if hostname.UnderPublicTLD(host) {
			logger.WarnContext(ctx,
				"an allowed host name sits under a top-level domain that exists in public DNS; "+
					"whoever controls that zone can publish the same name and rebind a browser to this "+
					"server through it — prefer the address or a name under .lan, .home.arpa or .local",
				"host", host)
		}
	}
}

// warnAboutLibraryRoots is the part of warnAboutConfiguration that reports
// each configured library root that cannot be read or is not a directory,
// naming the root by its library name and never by its path.
//
// warnAboutConfiguration calls it last, so these warnings close the boot
// log's configuration warnings. A configuration with no roots at all is reported by
// warnAboutConfiguration itself, earlier, and reaches no line here.
func warnAboutLibraryRoots(ctx context.Context, logger *slog.Logger, cfg config.Config) {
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
