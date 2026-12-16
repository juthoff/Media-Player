// Tests for run, the body of cmd/mediaserver's main.
//
// Placement note: this file is `package main`. That is forced by the language
// rather than chosen — a main package cannot be imported, so an external test
// package in this directory could not reach run at all. run exists as a
// separate function for exactly this reason: main calls os.Exit, which runs no
// deferred call and returns no error a test could inspect.
//
// The first scenario is the milestone's acceptance criterion in executable
// form: the binary starts, migrates an index into a directory that did not
// exist, answers a health probe on a real socket, and shuts down cleanly when
// it is interrupted. Everything it touches is a parameter — the argument list,
// the environment lookup, both output streams and a callback fired once the
// listener is bound — so nothing reads os.Args or os.Environ, and port 0 means
// no test needs a port nobody else is using.
//
// Scenarios:
//  1. the server starts, serves and shuts down — checks: that ready reported a
//     bound address, the status and decoded body of GET /healthz, that the
//     index file exists with a populated schema_migration table, that the
//     configured library root was reconciled into it, and that run returns nil
//     within the shutdown budget after the context is cancelled
//  2. a configuration with no roots starts anyway, warning — checks: the
//     warning about the roots on the stderr stream, that no warning about an
//     absent signing key was issued because there is no longer such a state,
//     that a key file was generated into the data directory, and that the
//     server still served
//  3. a signing key too short to sign with starts anyway, warning — checks: the
//     warning on the stderr stream, its thumbnail clause and the two lengths it
//     carries, that ffmpeg was never consulted, that no key file was generated
//     behind the configured one, that the key itself is nowhere in the log, and
//     that the server still answered a health probe
//  4. a signing key of exactly the minimum warns about nothing — checks: that
//     the too-short warning was not issued, that ffmpeg was consulted, that no
//     key file was generated, and that the server answered a health probe and
//     stopped cleanly
//  5. an unset signing key is generated into the data directory and signs a
//     working URL — checks: that the key file exists, that a token minted in
//     the test from that file's contents is answered 404 rather than 403, and
//     that a token minted from a different key is answered 403
//  6. a key generated on one start is reused by the next — checks: that the
//     file's bytes are identical across two runs, and that a token minted from
//     the file between them still verifies against the second server
//  7. --version writes to stdout and returns nil — checks: the returned error,
//     the line on stdout, that stderr stayed empty, and that no index was
//     created
//  8. an unusable command line stops before anything is opened — checks: the
//     returned error and that no data directory was created
//  9. an address already in use is reported — checks: the returned error, that
//     ready was never called, and that the index was still closed cleanly
//  10. a boot collects the half-written thumbnails an earlier one left —
//     checks: the presence of a staged "<identifier>.jpg.<digits>" and of a
//     finished "<identifier>.jpg" beside it once the listener was bound, the
//     line recording the collection on the stderr stream and the count it
//     carries, and run's return value
//  11. a configured memory limit is applied to the runtime — checks: that
//     debug.SetMemoryLimit reflects the configured ceiling once the server is
//     up, and the line recording it on the stderr stream. Not parallel; see
//     the subtest's own comment for why
//  12. an index that cannot be opened stops the boot after the configuration is
//     reported — checks: run's returned error and the step it names, that ready
//     was never called, and that the configuration warnings had already been
//     issued by then
//  13. two library roots that swap names are refused rather than half-applied —
//     checks: run's returned error and the sentinel it unwraps to, that ready
//     was never called, and that both rows in the index still hold the names the
//     boot before gave them
//  14. a drain that runs out of time is reported rather than waited out —
//     checks: that nothing answers a request whose body never arrives, run's
//     returned error after the budget expires, and that the connection the drain
//     gave up on was closed rather than left attached to an index about to go
//     away
//  15. a per-address connection cap refuses the connection past it and serves
//     the rest — checks: the status of a health probe on each connection inside
//     the cap, that the one past it is closed without completing a round trip,
//     that the refusal reached the log without the client's address in it, that
//     the admitted connections still serve afterwards, that a connection
//     dialled after one of them closes is admitted, and run's return value
//  16. a total connection cap holds the connection past it until a slot frees —
//     checks: the status of a health probe on each connection inside the total
//     cap, that a request on the connection past it goes unanswered while they
//     are held, that it is answered once one of them closes, that nothing was
//     logged as refused, and run's return value
//  17. a configured stream-URL lifetime reaches the streamer that issues them —
//     checks: the status of each of the three pairing steps, the status of
//     GET /api/v1/items/movie/{id}/stream-url, that StreamUrl.Url is non-empty,
//     and that StreamUrl.ExpiresAt falls inside the window the configured
//     lifetime allows rather than the one streaming.DefaultLifetime or the
//     configured idle timeout would produce
//  18. a configured admin token reaches an administration route — checks: the
//     status of GET /api/v1/admin/info presenting the configured token, no
//     credential at all, and a token the configuration never named; the
//     decoded ServerInfo.UptimeSeconds and .StreamingUnsigned and the raw
//     `streamingUnsigned` key of the body the first of those answers; that the
//     configured token appears nowhere on the stderr stream; and run's return
//     value
//  19. the configured roots reach the scanner — checks: the status of
//     POST /api/v1/admin/scan naming the configured root by the identifier the
//     index gave it, and run's return value
//  20. a library dropped from the configuration leaves the catalog until it is
//     configured again — checks: the film listing and the status of the film's
//     detail route on a boot that no longer names its root and on a later one
//     that names it again, and run's return value after each
//  21. a configured host name is answered and a public one is refused —
//     checks: the status of GET /healthz naming the configured host, the
//     listening address, a public host, and a public host in an absolute-form
//     request line, the startup warning that the configured name sits under a
//     public TLD, and run's return value
//  22. a boot collects the half-written subtitles an earlier one left —
//     scenario 10 for the subtitle cache (#607): checks the presence of a
//     staged "<name>.vtt.<digits>" and of a finished "<name>.vtt" beside it
//     once the listener was bound, the line recording the collection and the
//     count it carries, and run's return value
//  23. the listening line is logged before ready is called — checks: that the
//     stderr stream, read inside ready itself, already holds msg=listening
//     with the address ready was handed, and run's return value (#512)
//  24. an opted-in boot admits a scan before it reports ready (#899) — for
//     scan.onStartup in the file and for MEDIAPLAYER_SCAN_ON_STARTUP, checks:
//     that GET /api/v1/admin/scan/status is no longer idle once ready fires
//     although nothing POSTed a scan, that the line naming the startup scan is
//     logged at INFO, and run's return value
//  25. a startup scan indexes the library without anyone asking (#899) —
//     checks: that the scan status reaches completed (polled, bounded), that
//     GET /api/v1/movies then lists the one film on the mount by its Title
//     with a probed DurationSeconds, and run's return value. Encodes the film
//     with the real ffmpeg and skips without ffmpeg, ffprobe or libx264
//  26. a boot that did not opt in starts no scan (#899) — checks: that the
//     scan status is idle once ready fires, that no line names a startup
//     scan, and run's return value. Boots with scan.schedule off, so the
//     nightly rescan (#44) cannot move the status at 03:00
//  27. the Home Assistant identity is believed only from a configured identity
//     proxy (#1584) — for the loopback peer listed under http.identityProxies,
//     and for the same peer listed only under http.trustedProxies, checks: the
//     status of GET /api/v1/movies carrying only X-Remote-User-Id, the decoded
//     MovieList where that status is 200, the status of the same request with
//     no identity header, and run's return value
//  28. a boot announces the daily rescan it scheduled (#44) — for the default,
//     scan.schedule in the file and MEDIAPLAYER_SCAN_SCHEDULE over the file,
//     checks: that a line saying a daily library scan was scheduled is logged
//     at INFO with the expected at attribute (03:00, 04:30, 22:15), that it
//     comes before the listening line, and run's return value
//  29. a schedule turned off announces nothing and scans nothing (#44) — for
//     scan.schedule off in the file and MEDIAPLAYER_SCAN_SCHEDULE=off, checks:
//     that the scan status is idle once ready fires, that no schedule line is
//     logged, and run's return value
//  30. a schedule no clock can read stops the boot (#44) — checks: that run,
//     given MEDIAPLAYER_SCAN_SCHEDULE=25:00, returns an error naming
//     scan.schedule and never calls ready
//
// Scenarios 5 and 6 lean on a split internal/api makes and this file does not
// restate lightly: a token that verifies but names a title the index does not
// hold is answered 404, while a token whose signature does not check out is
// answered 403. Asserting 404-and-not-403 is therefore a statement that the
// server is signing with the bytes in that file, and it needs no media file on
// disk to make it.
//
// Out of scope:
//   - main itself, which wraps run in a call to os.Exit and, before it, the one
//     thing it does that run does not: installing the process umask. The floor
//     is umask_test.go's subject, and mainentry_test.go drives main for the one
//     argument list that lets it return; the exit is what no test in this binary
//     can observe, because a process that calls it reports nothing afterwards.
//   - Signal handling. run registers SIGINT and SIGTERM through
//     signal.NotifyContext; delivering a real signal to the test process would
//     be delivering it to the test runner, and the cancellation path it feeds
//     into is what scenario 1 already exercises.
//   - Every state the signing key file itself can be in — unreadable, empty,
//     too short, readable beyond its owner. signingkey_test.go drives
//     resolveSigningKey directly for those; the two scenarios here are about
//     the wiring, which is that the file the server writes is the key the
//     server signs with.
//   - The four constructors run can only fail on with an argument it does not
//     take from configuration — scanner.New, streaming.New, auth.New and
//     api.New. Each refuses a nil index, logger or collaborator, or a value
//     config.Config.Validate has already rejected: scanner.New's own
//     numbering-override check deliberately repeats config's, both asking
//     library.NumberingMode.Overridable, and streaming.New's
//     two lifetime refusals — negative, and past streaming.MaxLifetime — are
//     the same two bounds Validate applies to config.Streaming.Lifetime before
//     run ever reaches the constructor. So although run does now pass
//     streaming.New a configured lifetime (scenario 17), no configuration this
//     binary accepts can carry one those branches would reject. No scenario can
//     enter them without a seam this package does not have.
//   - The `case err := <-serveErr:` arm of run's final select, both halves.
//     Serve returns only when the listener fails permanently or when the server is
//     closed, and run closes it in a deferred call that cannot execute before
//     this select — so the arm is reachable only from a listener a caller could
//     close, and ready is handed a net.Addr rather than the net.Listener.
//   - streaming.Options.IdleTimeout's own effect on a stalled stream. Observing
//     it means holding a range request open past the configured bound and
//     racing a deadline against a copy, which internal/streaming's
//     deadline_test.go already drives against the Streamer directly. Scenario
//     17 covers what this package is responsible for instead: that the
//     configured value is not misrouted into Lifetime, which it asserts by
//     configuring the two to different durations and pinning the expiry to the
//     lifetime's.
//   - The db.Close() failure log and the scan.Shutdown(drainCtx) failure log,
//     both in run's deferred teardown. The first needs the write-ahead
//     checkpoint to fail on a handle this process opened successfully; the
//     second needs a scan still running when the drain budget expires, which
//     internal/scanner's own Shutdown already records as untested for the
//     reason that applies here too — forcing that ordering races a deadline
//     against goroutines unwinding, so a test would be flaky rather than
//     reliable.
//   - A startup scan that Start refuses, which run is to log as a warning
//     while it keeps booting (#899). An unscoped Request{} at boot is refused
//     only when the index cannot list its library rows — a fault on a handle
//     run has just opened and migrated — so no configuration reaches that arm
//     through run. TestStartStartupScan drives startStartupScan directly
//     instead, against a real Scanner that has already been shut down, and
//     checks the level, message and cause of the line it logs.
package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
	"github.com/juthoff/Media-Player/server/internal/realffmpeg"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
	"github.com/juthoff/Media-Player/server/internal/streaming"

	// The pure-Go SQLite driver, so a scenario can read the index run left
	// behind. The server reaches it through internal/storage; a test asserting
	// on the file opens its own connection.
	_ "modernc.org/sqlite"
)

// TestMain answers memlimit's trampoline before anything else, for the same
// reason internal/media's own TestMain does: os.Executable() inside a test
// resolves to this test binary, not to the real mediaserver, and newProber
// wires media.ProbeMemoryLimit into every Prober it builds — so a scenario
// that ever starts a scan against a real ffprobe would otherwise have the
// trampoline re-exec this test binary with no sentinel handler to answer it,
// which falls through to running the whole suite again as a child of itself.
// Scenario 25 does exactly that, through a startup scan, and the coupling is
// invisible from the call site that trips it; answering the sentinel is free for every
// other scenario: nothing here sets a MemoryLimit greater than zero, so
// Dispatch never recognises what go test itself passes and returns at once.
func TestMain(m *testing.M) {
	memlimit.Dispatch(os.Args[1:])
	os.Exit(m.Run())
}

// syncBuffer is a writer that is safe to read while the server is still
// writing to it. run's logger writes from every request goroutine, so a plain
// bytes.Buffer read by the test would be a data race.
type syncBuffer struct {
	// mu guards buf.
	mu sync.Mutex
	// buf holds everything written so far.
	buf strings.Builder
}

// Write appends to the buffer.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// noEnv is an environment in which nothing is set, so no scenario depends on
// what the developer's shell exports.
func noEnv(string) (string, bool) { return "", false }

// signingKeyFile is the name the generated stream-URL signing key is kept under
// inside the data directory.
//
// Written out rather than borrowed from internal/config, whose constant is
// unexported and would have to be exported for this one reader. It is a second,
// independent statement of the same name: renaming the file has to be a
// deliberate act on both sides, and the scenarios below are the ones that would
// notice a server writing its key somewhere a household cannot find it.
const signingKeyFile = "stream-signing.key"

// unknownItemID names a title the index does not hold, which is the whole trick
// scenarios 5 and 6 turn on. A verified token for it reaches internal/streaming's
// lookup and comes back as a 404; a token that does not verify never gets that
// far and is a 403. See the file header.
const unknownItemID = "01JQZ0000000000000000MISSING"

// mintStreamToken signs a token for unknownItemID with key, exactly as the
// server would have signed one for a title that is actually there.
//
// The key is only ever passed through, never rendered: a failure here reports
// the error NewSigner or Sign returned and nothing about the value it was given.
func mintStreamToken(t *testing.T, key []byte) string {
	t.Helper()

	signer, err := streaming.NewSigner(key, nil)
	if err != nil {
		t.Fatalf("streaming.NewSigner(a %d-byte key) = %v, want a signer", len(key), err)
	}
	token, err := signer.Sign(streaming.Claims{
		ItemType:  library.ItemMovie,
		ItemID:    unknownItemID,
		Holder:    streaming.UnpairedHolder,
		ExpiresAt: time.Now().Add(streaming.DefaultLifetime).UTC().Truncate(time.Second),
	})
	if err != nil {
		t.Fatalf("signing a stream token: %v", err)
	}
	return token
}

// readSigningKey returns the key the server generated into dataDir.
//
// The bytes are a live credential for as long as that server runs, so nothing
// that reads them may render them: every caller below compares them or hands
// them to a signer.
func readSigningKey(t *testing.T, dataDir string) []byte {
	t.Helper()

	path := filepath.Join(dataDir, signingKeyFile)
	key, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the generated signing key at %s: %v", path, err)
	}
	return key
}

// started holds what a running server told the test about itself.
type started struct {
	// addr is the address the listener actually bound, which is how a test that
	// asked for port 0 discovers its port.
	addr net.Addr
	// done receives run's return value when it returns.
	done <-chan error
	// stdout and stderr are the two streams run was given.
	stdout, stderr *syncBuffer
}

// startServer runs the server in a goroutine and waits until its listener is
// bound. It fails the test if run returns before that happens, so a scenario
// never goes on to make requests against a server that is not there.
func startServer(t *testing.T, ctx context.Context, args ...string) started {
	t.Helper()

	return startServerWithEnv(t, ctx, noEnv, args...)
}

// startServerWithEnv is startServer with an environment of the caller's
// choosing, for a scenario about a setting a variable supplies. lookupEnv is
// handed to run as it is, so the scenario still sees nothing the developer's
// shell exports.
func startServerWithEnv(t *testing.T, ctx context.Context, lookupEnv func(string) (string, bool),
	args ...string) started {
	t.Helper()

	var stdout, stderr syncBuffer
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)

	go func() {
		done <- run(ctx, args, lookupEnv, &stdout, &stderr, func(addr net.Addr) { ready <- addr })
	}()

	select {
	case addr := <-ready:
		return started{addr: addr, done: done, stdout: &stdout, stderr: &stderr}
	case err := <-done:
		t.Fatalf("run() returned %v before it was listening (stderr: %s)", err, stderr.String())
	case <-time.After(30 * time.Second):
		t.Fatalf("run() did not bind a listener within 30s (stderr: %s)", stderr.String())
	}
	return started{}
}

// get performs one GET against the running server.
func get(t *testing.T, addr net.Addr, path string) (*http.Response, []byte) {
	t.Helper()

	// A client of its own, with a timeout: the default client has none, so a
	// wedged server would hang the test until the package timeout killed the
	// whole run with a stack dump instead of a failure.
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get("http://" + addr.String() + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	t.Cleanup(func() { resp.Body.Close() })

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body: %v", err)
	}
	return resp, body
}

// waitForLog returns the first log line containing want, waiting until one
// arrives.
//
// The server logs from its own goroutines, so a record about something the test
// has already observed — a connection it saw closed — may not have been written
// yet when the test looks. Polling turns that into a wait rather than a flake,
// and a failure here still says which record never came.
func (s started) waitForLog(t *testing.T, want string) string {
	t.Helper()

	deadline := time.Now().Add(20 * time.Second)
	for {
		for line := range strings.SplitSeq(s.stderr.String(), "\n") {
			if strings.Contains(line, want) {
				return line
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no log record containing %q arrived within 20s; the log is %s",
				want, s.stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// rawConn is one client connection held open by hand, which is what the two
// connection-cap scenarios count in. The reader is kept alongside it because a
// bufio.Reader buffers past the response it was asked for, so a second request
// on the same connection has to read through the same one.
type rawConn struct {
	// conn is the connection itself.
	conn net.Conn
	// reader is buffered over conn, for http.ReadResponse.
	reader *bufio.Reader
}

// dialServer opens a raw connection to the running server.
//
// Raw rather than through http.Client, because the caps count connections and
// a client's own pool decides how many of those there are — the thing under
// test would be the client's, not the server's.
func dialServer(t *testing.T, addr net.Addr) *rawConn {
	t.Helper()

	conn, err := net.Dial("tcp", addr.String())
	if err != nil {
		t.Fatalf("dialling the running server: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	return &rawConn{conn: conn, reader: bufio.NewReader(conn)}
}

// healthz sends one GET /healthz over c and returns the response, or the error
// that stopped it. Keep-alive is left on, so the connection is still counted
// afterwards.
func (c *rawConn) healthz(addr net.Addr) (*http.Response, error) {
	if _, err := c.conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: " +
		addr.String() + "\r\n\r\n")); err != nil {
		return nil, err
	}
	resp, err := http.ReadResponse(c.reader, nil)
	if err != nil {
		return nil, err
	}
	// Drained and closed so the connection is idle rather than half-read: an
	// unread body would leave net/http waiting on this connection instead of
	// keeping it for the next request.
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return nil, err
	}
	resp.Body.Close()
	return resp, nil
}

// mustServe asserts that c completes a health probe, which is what says the
// server admitted this connection rather than merely letting the kernel accept
// it.
func (c *rawConn) mustServe(t *testing.T, addr net.Addr, why string) {
	t.Helper()

	resp, err := c.healthz(addr)
	if err != nil {
		t.Fatalf("GET /healthz on a connection that should have been served: %v — %s", err, why)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /healthz = %d, want %d — %s", resp.StatusCode, http.StatusOK, why)
	}
}

// request performs one HTTP request against the running server, optionally
// carrying a bearer credential and a JSON body, and returns the response and
// its body.
//
// The credential is passed through and never rendered: nothing here logs
// bearer, so a failure in a caller reports a status and never the token that
// earned it. body is encoded as JSON when non-nil and omitted when nil, which
// is what lets one helper serve both the pairing posts and the authenticated
// get below.
func request(t *testing.T, addr net.Addr, method, path, bearer string, body any) (*http.Response, []byte) {
	t.Helper()

	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encoding the request body for %s %s: %v", method, path, err)
		}
		payload = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+addr.String()+path, payload)
	if err != nil {
		t.Fatalf("building %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	// A client of its own with a timeout, for the reason get gives: the default
	// client has none, so a wedged server would hang the test until the package
	// timeout killed the whole run with a stack dump instead of a failure.
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	t.Cleanup(func() { resp.Body.Close() })

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body of %s %s: %v", method, path, err)
	}
	return resp, responseBody
}

// seedPlayableMovie writes one playable film into the index at dataDir, under a
// library root at libRoot holding relPath, and returns the film's identifier.
//
// It exists because a stream URL cannot be issued for a title that is not
// there: internal/streaming resolves the identifier to a media file, refuses one
// that is not marked playable, and stats the file under a root this boot was
// actually configured with. Seeding the rows directly rather than running a scan
// keeps the scenario off ffprobe, which CI is not obliged to have, and off a
// real media file, which this repository does not commit.
//
// The library row is written through the same LibraryRepo.Sync the server calls
// at startup, so the identifier and the path the server reconciles are the ones
// these rows already reference — a root written some other way would resolve to
// a different row, or to a path outside the set streaming trusts.
//
// Deliberately deferred rather than registered with t.Cleanup, which is the
// opposite of this package's usual rule for a helper: the index has to be closed
// before the helper returns, because the server this seeds for opens the same
// file next.
func seedPlayableMovie(t *testing.T, dataDir, libRoot, relPath string) string {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(dataDir, "index.db"),
		Logger: storagetest.DiscardLogger(),
	})
	if err != nil {
		t.Fatalf("opening an index to seed at %s: %v", dataDir, err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the seeded index: %v", err)
		}
	}()

	roots, err := db.Libraries().Sync(t.Context(), []library.Library{{
		Name: "Filme",
		Type: library.TypeMovie,
		Path: libRoot,
	}})
	if err != nil {
		t.Fatalf("reconciling the library root to seed under: %v", err)
	}

	// Playable is the field that matters: internal/streaming answers a 409
	// rather than a grant for a file a probe has not cleared, so a row left at
	// the walked-but-unprobed default would never reach the signing this
	// scenario is about. The codec fields are what a probe would have recorded
	// alongside it.
	file, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID:    roots[0].ID,
		RelativePath: relPath,
		SizeBytes:    int64(len(seededFilmBytes)),
		ModTime:      time.Now().UTC().Truncate(time.Second),
		Container:    new("mp4"),
		VideoCodec:   new("h264"),
		AudioCodec:   new("aac"),
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding the media file row: %v", err)
	}

	movie, err := db.Movies().Upsert(t.Context(), library.Movie{
		LibraryID:   roots[0].ID,
		MediaFileID: file.ID,
		Title:       "Ein Film",
	})
	if err != nil {
		t.Fatalf("seeding the movie row: %v", err)
	}
	return movie.ID
}

// pairDevice runs the contract's whole pairing flow against the running server
// and returns the device token it issued.
//
// Three requests, because there is no shorter route from no credential to one:
// startPairing opens an attempt, approvePairing admits it behind the admin
// token, and claimPairing exchanges the device code for the token. Driving them
// over HTTP rather than reaching into internal/auth is deliberate — the token
// has to be one this server will actually accept on a later request, and the
// server stores only a hash of it.
//
// The claim's response body is never rendered, even on failure: it is the one
// body in this API that carries a device token, and a failing test must not put
// a working credential in the run log. The two steps before it carry no secret
// the log needs to withhold — the user code is meant to be read off a screen —
// but the device code is not printed either, on the same principle.
func pairDevice(t *testing.T, addr net.Addr, adminToken string) string {
	t.Helper()

	resp, body := request(t, addr, http.MethodPost, "/api/v1/pairing", "",
		gen.PairingRequest{DeviceName: "the test"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/pairing = %d, want %d", resp.StatusCode, http.StatusCreated)
	}
	var session gen.PairingSession
	if err := json.Unmarshal(body, &session); err != nil {
		t.Fatalf("decoding the pairing session: %v", err)
	}

	resp, body = request(t, addr, http.MethodPost, "/api/v1/admin/pairing/approve", adminToken,
		gen.PairingApproval{UserCode: session.UserCode})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
			resp.StatusCode, http.StatusOK, body)
	}

	resp, body = request(t, addr, http.MethodPost, "/api/v1/pairing/claim", "",
		gen.PairingClaim{DeviceCode: session.DeviceCode})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/pairing/claim = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	var issued gen.DeviceToken
	if err := json.Unmarshal(body, &issued); err != nil {
		t.Fatalf("decoding the issued device token: %v", err)
	}
	if issued.Token == "" {
		t.Fatal("claimPairing answered 200 with no token; every authenticated request below " +
			"would be indistinguishable from an unauthenticated one")
	}
	return issued.Token
}

// seededFilmBytes stands in for a film on the mount.
//
// internal/streaming stats the file before it will sign a URL for it, so
// something has to be there — but nothing in this scenario reads a byte of it,
// because a grant is issued without opening the file. A handful of bytes is
// therefore the whole fixture, and it is deliberately not a valid MP4: a real
// one would suggest a probe runs here, and none does.
var seededFilmBytes = []byte("not a film, just bytes on the mount")

// scanOnStartupEnv is the variable that opts a boot into its startup scan.
//
// Written out rather than borrowed from config.EnvScanOnStartup, for the
// reason signingKeyFile is: the name is a promise to the add-on's run.sh as
// much as to this package, and renaming it has to be a deliberate act on both
// sides.
const scanOnStartupEnv = "MEDIAPLAYER_SCAN_ON_STARTUP"

// scanScheduleEnv is the variable that sets the daily rescan's time (#44).
// Written out rather than borrowed from config.EnvScanSchedule, for
// scanOnStartupEnv's reason.
const scanScheduleEnv = "MEDIAPLAYER_SCAN_SCHEDULE"

// scheduleOffYAML is the scan: block that turns the nightly rescan off (#44),
// for a scenario that asserts the scan status stays idle: without it, a run
// at 03:00 would see the default schedule's scan.
const scheduleOffYAML = "scan:\n  schedule: \"off\"\n"

// scanTestAdminToken is the admin credential the startup-scan scenarios read
// the scan status with. Thirty-two characters, so warnAboutConfiguration has
// nothing to say about it.
const scanTestAdminToken = "0123456789abcdef0123456789abcdef"

// scanTestBootArgs writes the configuration the startup-scan scenarios boot
// with — one movie library at mount, scanTestAdminToken, then extraYAML — to a
// fresh file, and returns the arguments that boot run from it on a free
// loopback port with a fresh data directory (#993).
func scanTestBootArgs(t *testing.T, mount, extraYAML string) []string {
	t.Helper()

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	document := fmt.Sprintf(
		"libraries:\n  - name: Filme\n    type: movie\n    path: %q\n"+
			"admin:\n  token: %s\n%s",
		mount, scanTestAdminToken, extraYAML)
	if err := os.WriteFile(configPath, []byte(document), 0o600); err != nil {
		t.Fatalf("writing the configuration file: %v", err)
	}
	return []string{
		"--config", configPath,
		"--http-addr", "127.0.0.1:0",
		"--data-dir", filepath.Join(t.TempDir(), "data"),
	}
}

// scanStatus reads GET /api/v1/admin/scan/status with the admin token and
// decodes it into the contract's own type, failing the test on anything but
// 200.
func scanStatus(t *testing.T, addr net.Addr, adminToken string) gen.ScanStatus {
	t.Helper()

	resp, body := request(t, addr, http.MethodGet, "/api/v1/admin/scan/status", adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/scan/status = %d, want %d (body: %s)",
			resp.StatusCode, http.StatusOK, body)
	}
	var status gen.ScanStatus
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatalf("decoding the scan status: %v", err)
	}
	return status
}

// awaitScanFinished polls the scan status until it reports completed or
// failed, and returns that status. It fails the test, naming the last state it
// saw, if neither arrives within the deadline — so a scan that never started
// reads as "stayed idle" rather than as a bare timeout.
func awaitScanFinished(t *testing.T, addr net.Addr, adminToken string) gen.ScanStatus {
	t.Helper()

	deadline := time.Now().Add(60 * time.Second)
	for {
		status := scanStatus(t, addr, adminToken)
		if status.State == gen.Completed || status.State == gen.Failed {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("the scan status was still %q after 60s, want it completed or failed — "+
				"no POST /api/v1/admin/scan was made, so only a startup scan could have moved it",
				status.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// encodeFilm encodes a one-second H.264/AAC MP4 at path with the real ffmpeg,
// the file a startup scan has to probe and index.
//
// A machine without ffmpeg, ffprobe or libx264 skips rather than fails, on
// internal/media's terms: a fixture this build cannot produce is not evidence
// that the server is wrong, and the startup scan's admission is pinned without
// it by the scenario before the one that calls this.
func encodeFilm(t *testing.T, path string) {
	t.Helper()

	for _, binary := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("skipping: %s is not on PATH", binary)
		}
	}
	realffmpeg.RequireEncoder(t, "libx264")

	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-nostdin", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest", "-movflags", "+faststart", path)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		t.Skipf("skipping: this ffmpeg could not produce the fixture (%v): %s", err, diagnostics.String())
	}
}

// homeAssistantUserIDHeader is the header the Home Assistant Supervisor names
// the logged-in user in, which scenario 27 presents in place of a credential.
//
// Written out rather than borrowed from internal/api, whose constant is
// unexported, for the reason signingKeyFile is: the name is a promise to the
// Supervisor and to the contract's ingressAuth scheme, so renaming it has to be
// a deliberate act on both sides.
const homeAssistantUserIDHeader = "X-Remote-User-Id"

// homeAssistantUserID is a Home Assistant user id in the shape the Supervisor
// sends, 32 hexadecimal characters (#1294).
const homeAssistantUserID = "8d7f3e2a1b0c4d5e6f708192a3b4c5d6"

// getAsHomeAssistantUser performs one GET against the running server with no
// credential, carrying userID in homeAssistantUserIDHeader when it is not
// empty, and returns the response and its body.
//
// A helper of its own rather than a header parameter on request, which every
// other scenario calls and none of them needs one for.
func getAsHomeAssistantUser(t *testing.T, addr net.Addr, path, userID string) (*http.Response, []byte) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr.String()+path, nil)
	if err != nil {
		t.Fatalf("building GET %s: %v", path, err)
	}
	if userID != "" {
		req.Header.Set(homeAssistantUserIDHeader, userID)
	}

	// A client of its own with a timeout, for the reason get gives.
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	t.Cleanup(func() { resp.Body.Close() })

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body of GET %s: %v", path, err)
	}
	return resp, body
}

// TestRun drives the server end to end. See the file header for the scenario
// list and for why this test is in package main.
func TestRun(t *testing.T) {
	t.Parallel()

	t.Run("the server starts, serves and shuts down", func(t *testing.T) {
		// Attributes checked: the bound address, the status and body of
		// GET /healthz, the index file and its schema_migration rows, the library
		// root reconciled into it, and run's return value after cancellation.
		t.Parallel()

		// The data directory deliberately does not exist yet: creating it is part
		// of what starting up means, and a fresh checkout has none.
		dataDir := filepath.Join(t.TempDir(), "data")
		mount := t.TempDir()
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(
			"libraries:\n  - name: Filme\n    type: movie\n    path: "+mount+"\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
			"--log-format", "json",
		)

		// Port 0 means the kernel chose the port, which is what makes this
		// runnable alongside anything else on the machine.
		if port := server.addr.(*net.TCPAddr).Port; port == 0 {
			t.Fatal("the listener reported port 0; the callback fires after the bind")
		}

		resp, body := get(t, server.addr, "/healthz")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
		}
		// The status is the whole of the body: what the build is and how long it
		// has been up moved behind the admin token, and internal/api's tests are
		// where that boundary is asserted.
		var health struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(body, &health); err != nil {
			t.Fatalf("decoding %q: %v", body, err)
		}
		if health.Status != "ok" {
			t.Errorf("health status = %q, want %q", health.Status, "ok")
		}

		// The index has to be migrated before the server accepts a request, so by
		// the time the health probe answered it is already on disk.
		indexPath := filepath.Join(dataDir, "index.db")
		if _, err := os.Stat(indexPath); err != nil {
			t.Fatalf("os.Stat(%s) = %v, want the index to have been created", indexPath, err)
		}
		db, err := sql.Open("sqlite", "file:"+indexPath)
		if err != nil {
			t.Fatalf("opening the index directly: %v", err)
		}
		defer db.Close()

		var migrations int
		if err := db.QueryRow(`SELECT count(*) FROM schema_migration`).Scan(&migrations); err != nil {
			t.Fatalf("reading schema_migration: %v", err)
		}
		if migrations == 0 {
			t.Error("schema_migration is empty; the server started on an unmigrated index")
		}

		// The configured root is reconciled at startup, before the listener is
		// bound, so a scan has something to walk the moment it is asked to.
		var name, path string
		if err := db.QueryRow(`SELECT name, path FROM library`).Scan(&name, &path); err != nil {
			t.Fatalf("reading the library table: %v", err)
		}
		if name != "Filme" || path != mount {
			t.Errorf("the index holds the root %q at %q, want %q at %q", name, path, "Filme", mount)
		}

		// Interrupting the process is the ordinary way it stops: the supervisor
		// sends a signal, run drains in-flight requests and returns.
		cancel()
		select {
		case err := <-server.done:
			if err != nil {
				t.Errorf("run() = %v after cancellation, want nil: a clean stop is what "+
					"checkpoints the write-ahead log", err)
			}
		case <-time.After(shutdownTimeout + 10*time.Second):
			t.Fatalf("run() did not return within the shutdown budget (stderr: %s)",
				server.stderr.String())
		}

		if got := server.stderr.String(); !strings.Contains(got, "shutting down") {
			t.Errorf("the log does not record the shutdown: %s", got)
		}
	})

	t.Run("a configuration with no roots starts anyway, warning", func(t *testing.T) {
		// Attributes checked: the roots warning on the stderr stream, the absence
		// of any warning about an absent signing key, the existence of the
		// generated key file, and that the server served a request regardless.
		t.Parallel()

		// An empty configuration is not fatal. The supervisor restarts a container
		// that exits, so refusing to start over a missing mount would turn a NAS
		// reboot into a restart loop — and the health endpoint deliberately reports
		// on the process rather than on the library.
		dataDir := filepath.Join(t.TempDir(), "data")
		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		if resp, body := get(t, server.addr, "/healthz"); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
		}

		logged := server.stderr.String()
		if want := "no library roots"; !strings.Contains(logged, want) {
			t.Errorf("the log is %s, want it to warn about %q", logged, want)
		}
		// An unset signing key used to be a warning and is now a thing that gets
		// done. Warning about it as well would tell a household to fix something
		// the server has already fixed, and would send them looking for a setting
		// they do not need to write.
		if unwanted := "no stream-URL signing key"; strings.Contains(logged, unwanted) {
			t.Errorf("the log is %s, want no warning about %q: an unset key is provisioned rather "+
				"than complained about", logged, unwanted)
		}
		// Provisioned before the listener was bound, so by the time the health
		// probe answered it is already on disk.
		if _, err := os.Stat(filepath.Join(dataDir, signingKeyFile)); err != nil {
			t.Errorf("os.Stat(%s) = %v, want a signing key to have been generated",
				filepath.Join(dataDir, signingKeyFile), err)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a signing key too short to sign with starts anyway, warning", func(t *testing.T) {
		// Attributes checked: the status of GET /healthz, the warning on the
		// stderr stream, its thumbnail clause and the two lengths it carries,
		// that ffmpeg was never consulted, that no key file was generated behind
		// the configured one, that the configured key appears nowhere in the
		// log, and run's return value.
		t.Parallel()

		// A key below the floor is refused where it would be signed with, not
		// where it is read: the server boots, the library is still browsable,
		// and only playback and new thumbnails stop until the setting is
		// replaced. Anything stricter would turn one bad line in a settings form
		// into a container that will not come up.
		//
		// Through a file rather than the environment because run is handed a
		// lookup that reports nothing set, which is what keeps these scenarios
		// independent of the developer's shell.
		//
		// The value shares no substring with the warning that reports it, which is
		// what makes the redaction assertion below mean anything: a key of "short"
		// would be "found" in "too short to sign with" and the check would pass on
		// a server that had logged the key in full.
		const key = "kurz-und-falsch"
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte("streaming:\n  signingKey: "+key+"\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		dataDir := filepath.Join(t.TempDir(), "data")
		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		if resp, body := get(t, server.addr, "/healthz"); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
		}

		logged := server.stderr.String()
		// The lengths are the actionable part: they say what was configured and
		// what it has to reach without narrowing what the value is.
		wants := []string{
			"too short to sign with",
			"no new thumbnails will be generated",
			"bytes=" + strconv.Itoa(len(key)),
			"minimum=" + strconv.Itoa(streaming.MinSigningKeyBytes),
		}
		for _, want := range wants {
			if !strings.Contains(logged, want) {
				t.Errorf("the log is %s, want it to mention %q", logged, want)
			}
		}
		// The same key derives every image id, and every id is on the wire in
		// every list response — an offline oracle for a key this weak (#352).
		// So ffmpeg is not consulted at all: the server would otherwise log one
		// of these two lines, whichever kind of machine the suite runs on.
		for _, unwanted := range []string{"thumbnail extraction is ready", "ffmpeg was not found"} {
			if strings.Contains(logged, unwanted) {
				t.Errorf("the log is %s, want no %q line: no thumbnailer is built under a key too "+
					"short to sign with", logged, unwanted)
			}
		}
		// The load-bearing half of the scenario, and the reason the server does not
		// quietly generate a key here. Signing with a random one while an operator
		// believes their own value is in use is the same failure the floor exists
		// to prevent, one level up: the deployment would look like it worked while
		// the setting meant nothing, and nobody would ever find out.
		if _, err := os.Stat(filepath.Join(dataDir, signingKeyFile)); err == nil {
			t.Errorf("a key was generated at %s behind a short configured one; the server would be "+
				"signing with something the operator never chose and cannot see",
				filepath.Join(dataDir, signingKeyFile))
		}
		// The length says what to do about the key; the key itself says what the
		// key is. A warning that reported one by quoting the other would put a
		// credential in the add-on log on every boot — and this one is weak
		// enough that reading it is the whole attack.
		if strings.Contains(logged, key) {
			t.Errorf("the log is %s, want it not to carry the configured signing key", logged)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a signing key of exactly the minimum warns about nothing", func(t *testing.T) {
		// Attributes checked: the absence of the too-short warning from the stderr
		// stream, that ffmpeg was consulted, that no key file was generated, the
		// status of GET /healthz, and run's return value.
		t.Parallel()

		// The quiet side of the floor, and the only thing that holds the boundary
		// where streaming.NewSigner draws it: the warning is written on `<`, so a
		// drift to `<=` would tell every household running the recommended
		// minimum that their key is too short to sign with while the server went
		// on signing with it perfectly well.
		key := strings.Repeat("k", streaming.MinSigningKeyBytes)
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte("streaming:\n  signingKey: "+key+"\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		dataDir := filepath.Join(t.TempDir(), "data")
		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		if resp, body := get(t, server.addr, "/healthz"); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
		}

		logged := server.stderr.String()
		if unwanted := "too short to sign with"; strings.Contains(logged, unwanted) {
			t.Errorf("the log is %s, want no warning about %q for a key of exactly %d bytes",
				logged, unwanted, streaming.MinSigningKeyBytes)
		}
		// The thumbnail gate shares the boundary. One of these lines means ffmpeg
		// was consulted, which a drift to `<=` would stop for every household on
		// the recommended minimum.
		if !strings.Contains(logged, "thumbnail extraction is ready") &&
			!strings.Contains(logged, "ffmpeg was not found") {
			t.Errorf("the log is %s, want ffmpeg to have been consulted for a key of exactly %d bytes",
				logged, streaming.MinSigningKeyBytes)
		}
		// The quiet side of the boundary has to be quiet on disk as well. A key
		// generated here would mean the server had judged the operator's value
		// unusable at exactly the length it documents as the minimum.
		if _, err := os.Stat(filepath.Join(dataDir, signingKeyFile)); err == nil {
			t.Errorf("a key was generated at %s behind a configured one of exactly the minimum",
				filepath.Join(dataDir, signingKeyFile))
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("an unset signing key is generated into the data directory and signs a working URL", func(t *testing.T) {
		// Attributes checked: that the key file exists, the status of
		// GET /stream/{token} for a token minted from that file's contents, and
		// the status for a token minted from a different key.
		t.Parallel()

		// The two statuses are the whole assertion, and they discriminate because
		// internal/api maps them from two different causes: a token that verifies
		// but names a title the index does not hold is ErrFileGone and a 404, while
		// a token whose MAC does not check out is ErrTokenRejected and a 403. So a
		// token this test minted from the generated file earning a 404 says the
		// server derived its HMAC key from those same bytes — and needs no media
		// file, no library root and no scan to say it.
		//
		// The second half is what stops that from being a tautology. A token over a
		// key the server has never seen has to earn the 403, or a server that
		// accepted everything would pass the first check just as well.
		dataDir := filepath.Join(t.TempDir(), "data")
		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		key := readSigningKey(t, dataDir)

		resp, body := get(t, server.addr, "/stream/"+mintStreamToken(t, key))
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET /stream/{a token over the generated key} = %d, want %d — a %d would mean "+
				"the server is signing with something other than the file it wrote (body: %s)",
				resp.StatusCode, http.StatusNotFound, http.StatusForbidden, body)
		}

		other := strings.Repeat("o", streaming.MinSigningKeyBytes)
		resp, body = get(t, server.addr, "/stream/"+mintStreamToken(t, []byte(other)))
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET /stream/{a token over an unrelated key} = %d, want %d: without this the "+
				"check above would pass on a server that verified nothing (body: %s)",
				resp.StatusCode, http.StatusForbidden, body)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a key generated on one start is reused by the next", func(t *testing.T) {
		// Attributes checked: byte equality of the key file across two runs, and
		// the status of GET /stream/{token} against the second server for a token
		// minted between them.
		t.Parallel()

		// This is what persisting the key is for. A key regenerated on every start
		// would invalidate every URL already handed out, so a household mid-film
		// would see playback die on a restart that changed nothing else — and there
		// is nothing in the add-on log that would let anyone connect the two.
		dataDir := filepath.Join(t.TempDir(), "data")

		firstCtx, stopFirst := context.WithCancel(t.Context())
		first := startServer(t, firstCtx, "--http-addr", "127.0.0.1:0", "--data-dir", dataDir)
		firstKey := readSigningKey(t, dataDir)
		stopFirst()
		if err := <-first.done; err != nil {
			t.Fatalf("run() = %v on the first start, want nil", err)
		}

		// Minted against the file while nothing is running, which is the honest
		// shape of the case: the URL was issued by the server that has just gone
		// away, and the one coming up has to honour it.
		token := mintStreamToken(t, firstKey)

		secondCtx, stopSecond := context.WithCancel(t.Context())
		second := startServer(t, secondCtx, "--http-addr", "127.0.0.1:0", "--data-dir", dataDir)

		if !bytes.Equal(readSigningKey(t, dataDir), firstKey) {
			t.Error("the second start rewrote the signing key; every URL the first start issued is " +
				"now dead")
		}

		resp, body := get(t, second.addr, "/stream/"+token)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET /stream/{a token minted before the restart} = %d, want %d — a %d means the "+
				"second server derived a different key from the same file (body: %s)",
				resp.StatusCode, http.StatusNotFound, http.StatusForbidden, body)
		}

		stopSecond()
		if err := <-second.done; err != nil {
			t.Errorf("run() = %v on the second start, want nil", err)
		}
	})

	t.Run("--version writes to stdout and returns nil", func(t *testing.T) {
		// Attributes checked: run's return value, the line on stdout, that stderr
		// stayed empty, and that no data directory was created.
		t.Parallel()

		// The two streams are separate so that --version's output can be captured
		// on its own: the logger writes to stderr precisely so this line does not
		// have to be filtered out of it.
		dataDir := filepath.Join(t.TempDir(), "data")
		var stdout, stderr syncBuffer

		err := run(t.Context(), []string{"--version", "--data-dir", dataDir},
			noEnv, &stdout, &stderr, nil)
		if err != nil {
			t.Fatalf("run(--version) = %v, want nil: printing a version is a successful run", err)
		}

		if got := strings.TrimSpace(stdout.String()); !strings.HasPrefix(got, "mediaserver") {
			t.Errorf("stdout = %q, want a line naming the program", got)
		}
		if got := stderr.String(); got != "" {
			t.Errorf("stderr = %q, want empty", got)
		}
		// Nothing is opened, migrated or listened on: --version answers and
		// leaves.
		if _, err := os.Stat(dataDir); err == nil {
			t.Errorf("--version created %s; it must not touch the index", dataDir)
		}
	})

	t.Run("an unusable command line stops before anything is opened", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			args []string
			want string
		}{
			{
				name: "a flag that does not exist",
				args: []string{"--colour", "blue"},
				want: "flag provided but not defined",
			},
			{
				name: "a setting that cannot be started on",
				args: []string{"--http-addr", ""},
				want: "http.addr",
			},
			{
				name: "a configuration file that is not there",
				args: []string{"--config", filepath.Join("does", "not", "exist.yaml")},
				want: "configuration file",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: run's returned error, and that no data
				// directory was created.
				t.Parallel()

				dataDir := filepath.Join(t.TempDir(), "data")
				var stdout, stderr syncBuffer

				err := run(t.Context(), append(tc.args, "--data-dir", dataDir),
					noEnv, &stdout, &stderr, func(net.Addr) {
						t.Error("the listener was bound despite the configuration being rejected")
					})
				if err == nil {
					t.Fatal("run() = nil, want the configuration rejected")
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("run() = %v, want it to mention %q", err, tc.want)
				}
				if _, statErr := os.Stat(dataDir); statErr == nil {
					t.Errorf("run() created %s before rejecting its configuration", dataDir)
				}
			})
		}
	})

	t.Run("an address already in use is reported", func(t *testing.T) {
		// Attributes checked: run's returned error, and that ready was never
		// called.
		t.Parallel()

		// Listening explicitly rather than through ListenAndServe means a port
		// already in use is an error returned from run, before anything has
		// announced that the server is up — which is what lets the supervisor see
		// a failed start rather than a healthy-looking process serving nothing.
		occupied, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("occupying a port: %v", err)
		}
		defer occupied.Close()

		var stdout, stderr syncBuffer
		err = run(t.Context(),
			[]string{"--http-addr", occupied.Addr().String(), "--data-dir", filepath.Join(t.TempDir(), "data")},
			noEnv, &stdout, &stderr, func(net.Addr) {
				t.Error("ready was called even though the listen failed")
			})
		if err == nil {
			t.Fatal("run() = nil, want the port conflict reported")
		}
		if !strings.Contains(err.Error(), "listening on") {
			t.Errorf("run() = %v, want it to say what it could not do", err)
		}
	})

	t.Run("the listening line is logged before ready is called", func(t *testing.T) {
		// Attributes checked: that the stderr stream, read inside ready itself,
		// already holds msg=listening and the bound address, and run's return
		// value.
		t.Parallel()

		// ready is the moment a caller is told the server is up, and startServer
		// returns at it — so any startup line still unwritten then is a line a
		// scenario reading stderr can miss (#512). Reading the stream inside the
		// callback, rather than after startServer returns, removes the race: the
		// snapshot is exactly what had been written when ready fired.
		var stdout, stderr syncBuffer
		type snapshot struct {
			// addr is the address ready was handed.
			addr net.Addr
			// logged is the stderr stream as it stood inside ready.
			logged string
		}
		ready := make(chan snapshot, 1)
		done := make(chan error, 1)

		dataDir := filepath.Join(t.TempDir(), "data")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			done <- run(ctx,
				[]string{"--http-addr", "127.0.0.1:0", "--data-dir", dataDir},
				noEnv, &stdout, &stderr, func(addr net.Addr) {
					ready <- snapshot{addr: addr, logged: stderr.String()}
				})
		}()

		var got snapshot
		select {
		case got = <-ready:
		case err := <-done:
			t.Fatalf("run() returned %v before it was listening (stderr: %s)", err, stderr.String())
		case <-time.After(30 * time.Second):
			t.Fatalf("run() did not bind a listener within 30s (stderr: %s)", stderr.String())
		}

		if want := "msg=listening addr=" + got.addr.String(); !strings.Contains(got.logged, want) {
			t.Errorf("when ready was called the log was %s, want it to already hold %q — "+
				"every startup line must be written before the server announces itself",
				got.logged, want)
		}

		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run() = %v after cancellation, want nil", err)
			}
		case <-time.After(shutdownTimeout + 10*time.Second):
			t.Fatalf("run() did not return within the shutdown budget (stderr: %s)", stderr.String())
		}
	})

	t.Run("a boot collects the half-written thumbnails an earlier one left", func(t *testing.T) {
		// Attributes checked: the presence of the staged temporary file and of
		// the finished frame beside it once the listener was bound, the line on
		// the stderr stream and the count it carries, and run's return value.
		t.Parallel()

		// A SIGKILL or a power cut runs no deferred call, so writeThumbnail's own
		// cleanup cannot reach the residue of the process that died, and every
		// crashed run would otherwise leave another orphan nothing collects. The
		// scanner's own sweep does not close this: it runs at the end of a scan,
		// and a household that never presses the button never gets one.
		//
		// The finished frame beside it is what makes the assertion worth making.
		// The two names differ only in the trailing dot and digits, so a pattern
		// one character looser here would empty the whole cache on every boot —
		// and every title would come back grey until somebody rescanned the
		// library over SMB.
		dataDir := filepath.Join(t.TempDir(), "data")
		cacheDir := filepath.Join(dataDir, "thumbnails")
		if err := os.MkdirAll(cacheDir, 0o750); err != nil {
			t.Fatalf("staging the thumbnail cache: %v", err)
		}
		const (
			litter   = "im_aaaaaaaaaaaaaaaaaaaaaaaaaa.jpg.123456789"
			finished = "im_bbbbbbbbbbbbbbbbbbbbbbbbbb.jpg"
		)
		for _, name := range []string{litter, finished} {
			if err := os.WriteFile(filepath.Join(cacheDir, name), []byte("stale\n"), 0o640); err != nil {
				t.Fatalf("staging %s: %v", name, err)
			}
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
			"--log-format", "json",
		)

		// The sweep runs before the Scanner exists and therefore long before the
		// listener is bound, so by the time startServer returned it has happened.
		if _, err := os.Stat(filepath.Join(cacheDir, litter)); err == nil {
			t.Errorf("%s is still in the cache after a boot; nothing else ever collects a "+
				"frame a dead process left half written", litter)
		}
		if _, err := os.Stat(filepath.Join(cacheDir, finished)); err != nil {
			t.Errorf("os.Stat(%s) = %v, want the finished frame untouched — the trailing dot "+
				"is the whole difference between the two names", finished, err)
		}

		logged := server.stderr.String()
		if want := "removed half-written thumbnails"; !strings.Contains(logged, want) {
			t.Errorf("the log is %s, want it to record %q: this is the only trace a collected "+
				"orphan leaves", logged, want)
		}
		if want := `"files":1`; !strings.Contains(logged, want) {
			t.Errorf("the log is %s, want it to carry %q — the count is what tells an operator "+
				"how often this deployment is being killed rather than stopped", logged, want)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a boot collects the half-written subtitles an earlier one left", func(t *testing.T) {
		// Attributes checked: the staged temporary file and the finished subtitle
		// beside it once the listener was bound, the line on the stderr stream
		// and its count, and run's return value.
		t.Parallel()

		// The subtitle cache is the thumbnail cache's sibling on the same volume,
		// written through the same create-then-rename, so it collects the same
		// residue for the same reason — and the two directories are swept apart,
		// each by the pattern of the names it mints.
		dataDir := filepath.Join(t.TempDir(), "data")
		cacheDir := filepath.Join(dataDir, "subtitles")
		if err := os.MkdirAll(cacheDir, 0o750); err != nil {
			t.Fatalf("staging the subtitle cache: %v", err)
		}
		const (
			litter   = "sb_aaaaaaaaaaaaaaaaaaaaaaaaaa.vtt.123456789"
			finished = "sb_bbbbbbbbbbbbbbbbbbbbbbbbbb.vtt"
		)
		for _, name := range []string{litter, finished} {
			if err := os.WriteFile(filepath.Join(cacheDir, name), []byte("WEBVTT\n"), 0o640); err != nil {
				t.Fatalf("staging %s: %v", name, err)
			}
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
			"--log-format", "json",
		)

		if _, err := os.Stat(filepath.Join(cacheDir, litter)); err == nil {
			t.Errorf("%s is still in the cache after a boot; nothing else ever collects a "+
				"subtitle a dead process left half written", litter)
		}
		if _, err := os.Stat(filepath.Join(cacheDir, finished)); err != nil {
			t.Errorf("os.Stat(%s) = %v, want the finished subtitle untouched", finished, err)
		}

		logged := server.stderr.String()
		if want := "removed half-written subtitles"; !strings.Contains(logged, want) {
			t.Errorf("the log is %s, want it to record %q", logged, want)
		}
		if want := `"files":1`; !strings.Contains(logged, want) {
			t.Errorf("the log is %s, want it to carry %q", logged, want)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a configured memory limit is applied to the runtime", func(t *testing.T) {
		// Attributes checked: that debug.SetMemoryLimit reflects the configured
		// ceiling once the server is up, and the line recording it on stderr,
		// including the configured value.
		//
		// Deliberately not parallel. debug.SetMemoryLimit is one process-global
		// value: two subtests reading or setting it at once could observe or
		// clobber each other's write. Every other subtest here calls
		// t.Parallel(), which defers its actual execution until this whole
		// function's body returns — this one runs to completion, restoring the
		// limit before it does, without ever overlapping any of them.
		// TestApplyMemoryLimit is the only other place in this package that
		// touches it, and it stays clear for the same reason: a serial
		// top-level test runs to completion before any parallel one resumes.
		dataDir := filepath.Join(t.TempDir(), "data")
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte("runtime:\n  memoryLimitMiB: 256\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}
		// A negative argument reads the current limit back rather than setting
		// one — the only way runtime/debug offers to observe it. Restoring
		// what was actually there, rather than math.MaxInt64's "no limit",
		// leaves an operator-set GOMEMLIMIT in the test process untouched.
		previous := debug.SetMemoryLimit(-1)
		defer debug.SetMemoryLimit(previous)

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		const wantBytes = 256 << 20
		if got := debug.SetMemoryLimit(-1); got != wantBytes {
			t.Errorf("debug.SetMemoryLimit(-1) = %d, want %d — the configured ceiling was not "+
				"applied to the running process", got, wantBytes)
		}
		got := server.stderr.String()
		if !strings.Contains(got, "applied a Go runtime memory limit") ||
			!strings.Contains(got, "limitMiB=256") {
			t.Errorf("the log does not record the applied limit: %s", got)
		}

		// The actual guarantee this feature exists to provide: the ceiling is
		// in force before the server can admit a request, not merely that both
		// lines eventually appear somewhere in the log (#275).
		limitAt := strings.Index(got, "applied a Go runtime memory limit")
		listeningAt := strings.Index(got, "msg=listening")
		if limitAt == -1 || listeningAt == -1 || limitAt > listeningAt {
			t.Errorf("the memory-limit log line is not before the listening line: %s", got)
		}

		cancel()
		select {
		case err := <-server.done:
			if err != nil {
				t.Errorf("run() = %v after cancellation, want nil", err)
			}
		case <-time.After(shutdownTimeout + 10*time.Second):
			t.Fatalf("run() did not return within the shutdown budget (stderr: %s)", server.stderr.String())
		}
	})

	t.Run("an index that cannot be opened stops the boot after the configuration is reported", func(t *testing.T) {
		// Attributes checked: run's returned error and the step it names, that
		// ready was never called, and that the configuration warnings were
		// already on the stderr stream by then.
		t.Parallel()

		// A regular file where the data directory should be. storage.Open's
		// MkdirAll is the first thing that touches it, so this is the earliest
		// failure the boot has after the configuration has been read — which is
		// what makes the ordering assertion below worth making.
		dataDir := filepath.Join(t.TempDir(), "data")
		if err := os.WriteFile(dataDir, []byte("not a directory"), 0o600); err != nil {
			t.Fatalf("staging a file where the data directory should be: %v", err)
		}

		var stdout, stderr syncBuffer
		err := run(t.Context(),
			[]string{"--http-addr", "127.0.0.1:0", "--data-dir", dataDir},
			noEnv, &stdout, &stderr, func(net.Addr) {
				t.Error("the listener was bound despite the index never being opened")
			})

		if err == nil {
			t.Fatal("run() = nil, want the index refused: every library operation reads it, so a " +
				"server that answered without one would answer nothing")
		}
		if want := "creating the data directory"; !strings.Contains(err.Error(), want) {
			t.Errorf("run() = %v, want it to name the step that failed (%q)", err, want)
		}
		// warnAboutConfiguration runs before the index is opened on purpose: a
		// household whose boot fails here still gets told what else is wrong with
		// the configuration, rather than one problem per restart.
		if want := "no library roots"; !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr is %s, want the configuration warnings to have been issued before the "+
				"index was opened (%q)", stderr.String(), want)
		}
	})

	t.Run("two library roots that swap names are refused rather than half-applied", func(t *testing.T) {
		// Attributes checked: run's returned error, that it names the root it
		// stopped on, that ready was never called, and that both rows in the
		// index still hold the names the first boot gave them.
		t.Parallel()

		// Reconciliation matches a root by path first and by name second, and
		// updates in place. Two roots exchanging names is therefore an update
		// that collides with the other root's row before the other root has been
		// reached — library_name_unique refuses it, and the whole transaction is
		// rolled back. findRoot's own doc names this class of failure; this is
		// the shape of it that the two-step lookup does not rescue, and the
		// guarantee worth pinning is that it is refused whole rather than
		// applied halfway.
		dataDir := filepath.Join(t.TempDir(), "data")
		filme, serien := t.TempDir(), t.TempDir()
		configFor := func(t *testing.T, firstName, secondName string) string {
			t.Helper()
			path := filepath.Join(t.TempDir(), "config.yaml")
			body := "libraries:\n" +
				"  - name: " + firstName + "\n    type: movie\n    path: " + filme + "\n" +
				"  - name: " + secondName + "\n    type: movie\n    path: " + serien + "\n"
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("writing the configuration file: %v", err)
			}
			return path
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configFor(t, "Filme", "Serien"),
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)
		cancel()
		if err := <-server.done; err != nil {
			t.Fatalf("the first boot returned %v, want nil", err)
		}

		var stdout, stderr syncBuffer
		err := run(t.Context(),
			[]string{"--config", configFor(t, "Serien", "Filme"),
				"--http-addr", "127.0.0.1:0", "--data-dir", dataDir},
			noEnv, &stdout, &stderr, func(net.Addr) {
				t.Error("the listener was bound despite the roots never being reconciled")
			})

		if err == nil {
			t.Fatal("run() = nil, want the reconciliation refused")
		}
		// LibraryRepo.Sync wraps each root's failure as `library %q: %w` and
		// says in its own comment that a bare constraint violation "with three
		// roots configured says nothing about which one to go and look at" —
		// storage's writeTx passes every error through translate, which wraps
		// rather than replaces on a constraint violation, so that name survives
		// all the way to this boot-level error. See internal/storage/tx_test.go
		// for the unit-level pinning of the same guarantee.
		if !errors.Is(err, storage.ErrConflict) {
			t.Errorf("run() = %v, want an error unwrapping to storage.ErrConflict", err)
		}
		if want := "reconciling library roots"; !strings.Contains(err.Error(), want) {
			t.Errorf("run() = %v, want it to mention %q — the step is what tells an operator that "+
				"the configuration, rather than the index itself, is what stopped the boot", err, want)
		}
		if want := `"Serien"`; !strings.Contains(err.Error(), want) {
			t.Errorf("run() = %v, want it to name the root that failed (%s) — otherwise an operator "+
				"with more than two roots configured has no way to tell which one to go and fix", err, want)
		}

		// The half-applied state is the one worth ruling out: a row renamed and
		// its partner left alone would leave an index whose names no
		// configuration produces, and the next boot would fail on it too.
		db, openErr := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "index.db"))
		if openErr != nil {
			t.Fatalf("opening the index directly: %v", openErr)
		}
		defer db.Close()
		for path, want := range map[string]string{filme: "Filme", serien: "Serien"} {
			var name string
			if err := db.QueryRow(`SELECT name FROM library WHERE path = ?`, path).Scan(&name); err != nil {
				t.Errorf("reading the root at %s back: %v", path, err)
				continue
			}
			if name != want {
				t.Errorf("the root at %s is named %q, want %q: a refused reconciliation must leave "+
					"the index exactly as the boot before it did", path, name, want)
			}
		}
	})

	t.Run("a drain that runs out of time is reported rather than waited out", func(t *testing.T) {
		// Attributes checked: run's returned error, that it names the shutdown,
		// and that the connection the drain gave up on was closed rather than
		// left open.
		t.Parallel()

		// The drain is bounded rather than open-ended because an in-flight
		// request will one day be a film somebody is halfway through, and
		// waiting for it would hang until the supervisor sends SIGKILL — which
		// is exactly the state where SQLite skips its WAL checkpoint. This
		// scenario is the boundary: a request that outlives the budget.
		dataDir := filepath.Join(t.TempDir(), "data")
		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx, "--http-addr", "127.0.0.1:0", "--data-dir", dataDir)

		conn, err := net.Dial("tcp", server.addr.String())
		if err != nil {
			t.Fatalf("dialling the running server: %v", err)
		}
		t.Cleanup(func() { conn.Close() })
		buffered := bufio.NewReader(conn)

		// One complete request first, answered and read to the end. It is not
		// the subject: it is what makes the connection one net/http has accepted
		// and is tracking, so that the partial request below cannot race the
		// shutdown by still sitting in the accept backlog — where Shutdown would
		// simply drop it and return cleanly.
		if _, err := conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: " +
			server.addr.String() + "\r\n\r\n")); err != nil {
			t.Fatalf("writing the warm-up request: %v", err)
		}
		warmUp, err := http.ReadResponse(buffered, nil)
		if err != nil {
			t.Fatalf("reading the warm-up response: %v", err)
		}
		if _, err := io.Copy(io.Discard, warmUp.Body); err != nil {
			t.Fatalf("draining the warm-up response: %v", err)
		}
		warmUp.Body.Close()

		// Headers complete, body promised and never sent. The pairing route
		// takes no credential — a device with no token cannot present one to ask
		// for one — and reads a JSON body, so the handler parks in its decoder
		// until the server's own 30s ReadTimeout. That is three times the drain
		// budget, so the drain is what expires first, and the connection is
		// active rather than idle for all of it.
		request := "POST /api/v1/pairing HTTP/1.1\r\n" +
			"Host: " + server.addr.String() + "\r\n" +
			"Content-Type: application/json\r\n" +
			"Content-Length: 64\r\n\r\n"
		if _, err := conn.Write([]byte(request)); err != nil {
			t.Fatalf("writing a request that never finishes: %v", err)
		}

		// An assertion rather than a wait dressed up as one: nothing may come
		// back, because the handler cannot answer a body that has not arrived.
		// Reaching the deadline is what says the request is in flight and the
		// connection is not idle, which is the state the shutdown has to meet.
		if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatalf("setting a read deadline on the in-flight request: %v", err)
		}
		if n, err := buffered.Read(make([]byte, 1)); err == nil {
			t.Fatalf("the server answered %d byte(s) to a request whose body never arrived; the "+
				"drain has nothing to run out of time on", n)
		}
		if err := conn.SetReadDeadline(time.Time{}); err != nil {
			t.Fatalf("clearing the read deadline: %v", err)
		}

		cancel()
		select {
		case err := <-server.done:
			if err == nil {
				t.Fatalf("run() = nil, want the drain reported as having run out of time "+
					"(stderr: %s)", server.stderr.String())
			}
			if want := "shutting down"; !strings.Contains(err.Error(), want) {
				t.Errorf("run() = %v, want it to say %q — an operator reading the supervisor's log "+
					"needs to know the stop was not clean", err, want)
			}
		case <-time.After(shutdownTimeout + 20*time.Second):
			t.Fatalf("run() did not return after the drain budget expired (stderr: %s)",
				server.stderr.String())
		}

		// Closed rather than left open: run calls srv.Close on this path
		// precisely so it does not return with connections still attached to an
		// index its deferred Close is about to pull away.
		if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			t.Fatalf("setting a read deadline on the abandoned connection: %v", err)
		}
		if _, err := buffered.Read(make([]byte, 1)); err == nil {
			t.Error("the abandoned connection is still readable after run returned; a handler still " +
				"holding it would be reading an index that has already been closed")
		}
	})

	t.Run("a per-address connection cap refuses the connection past it and serves the rest", func(t *testing.T) {
		// Attributes checked: the status of a health probe on each of the
		// first max connections, that the one past the cap is closed without
		// completing a round trip, that the refusal reached the log without
		// the client's address in it, that the admitted connections still
		// serve afterwards, that a connection dialled after one of them closes
		// is admitted, and run's return value.
		t.Parallel()

		// Configured through a file rather than a flag because there is no
		// flag: the connection caps are deployment tuning values, delivered by
		// the add-on as a setting or a variable, the same treatment
		// runtime.memoryLimitMiB gets. Two is the smallest cap with an inside
		// — one connection below it, one at it, one past it — and every
		// connection here is from 127.0.0.1, which is exactly the bucket the
		// wrapper counts.
		const maxPerAddress = 2
		dataDir := filepath.Join(t.TempDir(), "data")
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(
			"http:\n  maxConnectionsPerAddress: 2\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
			"--log-format", "json",
		)

		held := make([]*rawConn, 0, maxPerAddress)
		for i := range maxPerAddress {
			conn := dialServer(t, server.addr)
			conn.mustServe(t, server.addr, fmt.Sprintf(
				"connection %d of %d is inside the per-address cap", i+1, maxPerAddress))
			held = append(held, conn)
		}

		// The dial itself succeeds — the kernel completes the handshake before
		// the server sees the connection at all — so what a refused client
		// observes is the close, either on its write or on the read after it.
		past := dialServer(t, server.addr)
		if err := past.conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
			t.Fatalf("setting a deadline on the connection past the cap: %v", err)
		}
		if resp, err := past.healthz(server.addr); err == nil {
			t.Fatalf("the connection past the cap was answered %d; it must be closed before a "+
				"request on it is ever read", resp.StatusCode)
		}

		// The refusal is recorded, and the record names no address: on a home
		// LAN that would identify which household member's device was turned
		// away. The whole stream cannot be searched for the address — the
		// "listening" line carries the bound one — so the assertion is scoped
		// to the record that reports the refusal.
		//
		// Waited for rather than read once: the server closes the connection
		// before it writes the record, so the client learns it was refused
		// fractionally before the log says so.
		refusal := server.waitForLog(t, "refused a connection")
		if strings.Contains(refusal, "127.0.0.1") {
			t.Errorf("the refusal record carries the client's address: %s", refusal)
		}

		// The connections inside the cap are untouched by the refusal, which
		// is the point of counting per address rather than in aggregate.
		for i, conn := range held {
			conn.mustServe(t, server.addr, fmt.Sprintf(
				"connection %d was already admitted and must keep serving through a refusal", i+1))
		}

		// One departure, one slot. Retried rather than dialled once: the
		// server releases the slot when its own side of the closed connection
		// finishes, which is not synchronous with the client's Close.
		held[0].conn.Close()
		deadline := time.Now().Add(20 * time.Second)
		for {
			replacement := dialServer(t, server.addr)
			if err := replacement.conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatalf("setting a deadline on the replacement connection: %v", err)
			}
			resp, err := replacement.healthz(server.addr)
			if err == nil {
				if resp.StatusCode != http.StatusOK {
					t.Errorf("GET /healthz on the replacement connection = %d, want %d",
						resp.StatusCode, http.StatusOK)
				}
				replacement.conn.Close()
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no connection was admitted within 20s of a slot being freed: %v", err)
			}
			replacement.conn.Close()
			time.Sleep(10 * time.Millisecond)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a total connection cap holds the connection past it until a slot frees", func(t *testing.T) {
		// Attributes checked: the status of a health probe on each connection
		// inside the total cap, that a request on the connection past it goes
		// unanswered while they are held, that it is answered once one of them
		// closes, that nothing was logged as refused, and run's return value.
		t.Parallel()

		// The total cap answers differently from the per-address and group
		// caps on purpose, and this is the half a per-address test cannot
		// show: a connection past the shared total is held unserved until a
		// slot frees, so a brief burst above the cap drains rather than
		// failing. The per-address cap is set well above the total here
		// precisely so it never binds — every connection in this scenario
		// comes from 127.0.0.1, so a per-address cap at or below the total
		// would be the constraint doing the work.
		const maxTotal = 2
		dataDir := filepath.Join(t.TempDir(), "data")
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(
			"http:\n  maxConnections: 2\n  maxConnectionsPerAddress: 8\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
			"--log-format", "json",
		)

		held := make([]*rawConn, 0, maxTotal)
		for i := range maxTotal {
			conn := dialServer(t, server.addr)
			conn.mustServe(t, server.addr, fmt.Sprintf(
				"connection %d of %d is inside the total cap", i+1, maxTotal))
			held = append(held, conn)
		}

		// Written and left unanswered: the listener is not accepting while
		// every slot is held, so nothing has read a byte of this request.
		waiting := dialServer(t, server.addr)
		if _, err := waiting.conn.Write([]byte("GET /healthz HTTP/1.1\r\nHost: " +
			server.addr.String() + "\r\n\r\n")); err != nil {
			t.Fatalf("writing a request on the connection past the total cap: %v", err)
		}
		if err := waiting.conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatalf("setting a read deadline on the waiting connection: %v", err)
		}
		if n, err := waiting.reader.Read(make([]byte, 1)); err == nil {
			t.Fatalf("the connection past the total cap was answered %d byte(s) while every slot "+
				"was held; the total cap has to hold it, not serve it", n)
		}

		// And held rather than refused: closing one of the admitted
		// connections is what lets this one through, where the per-address cap
		// would have closed it on arrival.
		if err := waiting.conn.SetReadDeadline(time.Time{}); err != nil {
			t.Fatalf("clearing the read deadline: %v", err)
		}
		held[0].conn.Close()

		if err := waiting.conn.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
			t.Fatalf("setting a read deadline on the connection behind a freed slot: %v", err)
		}
		resp, err := http.ReadResponse(waiting.reader, nil)
		if err != nil {
			t.Fatalf("the connection past the total cap was never answered after a slot freed: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET /healthz on the connection behind a freed slot = %d, want %d",
				resp.StatusCode, http.StatusOK)
		}
		resp.Body.Close()

		// Nothing was refused: no address came near its cap of 8 here, so the
		// only line the wrapper may have written is the one saying the total
		// was full while a connection waited. A refusal in this log would mean
		// the total cap had been enforced by closing rather than by waiting.
		if logged := server.stderr.String(); strings.Contains(logged, "refused a connection") {
			t.Errorf("the log records a refusal: %s — a connection past the total cap waits for a "+
				"slot, and only a per-address flood is turned away", logged)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a configured stream-URL lifetime reaches the streamer that issues them", func(t *testing.T) {
		// Attributes checked: the status of each pairing step, the status of
		// GET /api/v1/items/movie/{id}/stream-url, that StreamUrl.Url is
		// non-empty, StreamUrl.ExpiresAt against the window the configured
		// lifetime allows, and run's return value.
		t.Parallel()

		// A lifetime is only observable through a grant, and a grant needs a
		// paired device and a playable title on a root this boot trusts — so
		// this scenario builds all three rather than asserting on a value
		// nothing consumes.
		//
		// The three durations in play are deliberately all different, which is
		// what makes the expiry below discriminating rather than merely
		// plausible. An expiry five minutes out would mean run passes
		// streaming.New no lifetime at all and streaming.DefaultLifetime
		// applied; one 90 seconds out would mean the idle timeout was passed in
		// the lifetime's place. Only the configured 30 seconds is consistent
		// with both fields being wired to the settings they name.
		const lifetime = 30 * time.Second
		const idleTimeout = 90 * time.Second

		// Thirty-two characters, so warnAboutConfiguration has nothing to say
		// about a short admin token and the log this scenario does not read
		// stays honest for the next reader of it.
		const adminToken = "0123456789abcdef0123456789abcdef"
		const relPath = "Ein Film (2020).mp4"

		libRoot := filepath.Join(t.TempDir(), "filme")
		if err := os.MkdirAll(libRoot, 0o750); err != nil {
			t.Fatalf("creating the library root: %v", err)
		}
		if err := os.WriteFile(filepath.Join(libRoot, relPath), seededFilmBytes, 0o600); err != nil {
			t.Fatalf("writing the film on the mount: %v", err)
		}

		dataDir := filepath.Join(t.TempDir(), "data")
		movieID := seedPlayableMovie(t, dataDir, libRoot, relPath)

		// The two durations are written as Go duration strings, which is the
		// form the setting takes precisely so a value in a file states its own
		// unit. The path is quoted because it comes from t.TempDir().
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		document := fmt.Sprintf(
			"libraries:\n  - name: Filme\n    type: movie\n    path: %q\n"+
				"streaming:\n  lifetime: %s\n  idleTimeout: %s\n"+
				"admin:\n  token: %s\n",
			libRoot, lifetime, idleTimeout, adminToken)
		if err := os.WriteFile(configPath, []byte(document), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		deviceToken := pairDevice(t, server.addr, adminToken)

		// Bracketed rather than compared against a single instant: the server
		// mints the expiry from its own clock somewhere between these two reads,
		// and Issue truncates it to the second, which can take it up to a second
		// below whatever that clock said.
		before := time.Now()
		resp, body := request(t, server.addr, http.MethodGet,
			"/api/v1/items/movie/"+movieID+"/stream-url", deviceToken, nil)
		after := time.Now()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/items/movie/{id}/stream-url = %d, want %d (body: %s)",
				resp.StatusCode, http.StatusOK, body)
		}

		// Decoded into the contract's own generated type rather than a local
		// struct, so a field renamed in contracts/openapi.yaml stops compiling
		// here rather than silently decoding to a zero time.
		var grant gen.StreamUrl
		if err := json.Unmarshal(body, &grant); err != nil {
			t.Fatalf("decoding the stream URL response: %v", err)
		}
		// Checked for presence and never rendered: the URL is a bearer
		// credential for that file until it expires.
		if grant.Url == "" {
			t.Error("createStreamUrl answered 200 with no url; an expiry on its own plays nothing")
		}

		earliest := before.Add(lifetime).Add(-time.Second)
		latest := after.Add(lifetime)
		if grant.ExpiresAt.Before(earliest) || grant.ExpiresAt.After(latest) {
			t.Errorf("StreamUrl.ExpiresAt = %s, want it inside [%s, %s] — the %s this "+
				"deployment configured. An expiry near %s would mean run passes streaming.New "+
				"no lifetime and streaming.DefaultLifetime (%s) applied; one near %s would mean "+
				"the configured idle timeout was passed in the lifetime's place",
				grant.ExpiresAt.UTC(), earliest.UTC(), latest.UTC(), lifetime,
				before.Add(streaming.DefaultLifetime).UTC(), streaming.DefaultLifetime,
				before.Add(idleTimeout).UTC())
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("the configured roots reach the scanner", func(t *testing.T) {
		// Attributes checked: the status of POST /api/v1/admin/scan naming the
		// configured root, and run's return value.
		t.Parallel()

		// A Scanner built with no roots is a legal one — it admits every scan
		// and covers nothing — so the internal/scanner suite cannot notice run
		// forgetting to pass them. Naming the root by identifier is what makes
		// that visible from here: a root the Scanner was not given is refused
		// with 404, exactly as one the index does not hold.
		const adminToken = "0123456789abcdef0123456789abcdef"

		mount := t.TempDir()
		dataDir := filepath.Join(t.TempDir(), "data")
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		document := fmt.Sprintf(
			"libraries:\n  - name: Filme\n    type: movie\n    path: %q\n"+
				"admin:\n  token: %s\n",
			mount, adminToken)
		if err := os.WriteFile(configPath, []byte(document), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		// Read straight from the index rather than through the API, since no
		// operation lists library rows and the identifier is minted at startup.
		db, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "index.db"))
		if err != nil {
			t.Fatalf("opening the index directly: %v", err)
		}
		defer db.Close()
		var libraryID string
		if err := db.QueryRow(`SELECT id FROM library WHERE path = ?`, mount).Scan(&libraryID); err != nil {
			t.Fatalf("reading the configured root's identifier: %v", err)
		}

		// The root is empty, so the run itself is refused per root moments
		// later. Admission is the whole assertion: it is decided against the
		// roots run handed the Scanner, before anything is walked.
		resp, body := request(t, server.addr, http.MethodPost, "/api/v1/admin/scan", adminToken,
			gen.ScanRequest{LibraryIds: &[]gen.Id{libraryID}})
		if resp.StatusCode != http.StatusAccepted {
			t.Errorf("POST /api/v1/admin/scan naming the configured root = %d, want %d — a 404 "+
				"means run built the scanner without the roots it synced (body: %s)",
				resp.StatusCode, http.StatusAccepted, body)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("an opted-in boot admits a scan before it reports ready", func(t *testing.T) {
		t.Parallel()

		// Both sources an operator can opt in from. The library root is empty
		// and the test makes no POST, so the status leaving idle can only be the
		// startup scan — and since run starts it before the listening line and
		// the ready callback, it has left idle by the time ready fires, with no
		// polling needed to see it.
		tests := []struct {
			// name is the subtest's name.
			name string
			// yaml is appended to the configuration document.
			yaml string
			// env is the environment run sees.
			env map[string]string
		}{
			{name: "from scan.onStartup in the file", yaml: "scan:\n  onStartup: true\n"},
			{name: "from MEDIAPLAYER_SCAN_ON_STARTUP", env: map[string]string{scanOnStartupEnv: "true"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ScanStatus.State right after ready, the
				// level of the log line naming the startup scan, and run's
				// return value.
				t.Parallel()

				ctx, cancel := context.WithCancel(t.Context())
				server := startServerWithEnv(t, ctx, func(name string) (string, bool) {
					v, ok := tc.env[name]
					return v, ok
				}, scanTestBootArgs(t, t.TempDir(), tc.yaml)...)

				if got := scanStatus(t, server.addr, scanTestAdminToken).State; got == gen.Idle {
					t.Errorf("ScanStatus.State right after ready = %q, want anything but %q — the "+
						"option was set and no scan was started before the server said it was up",
						got, gen.Idle)
				}

				line := server.waitForLog(t, "startup scan")
				if !strings.Contains(line, "level=INFO") {
					t.Errorf("the startup scan was logged as %s, want an INFO line — an admitted scan "+
						"is the ordinary case, not a problem", line)
				}

				cancel()
				if err := <-server.done; err != nil {
					t.Errorf("run() = %v, want nil", err)
				}
			})
		}
	})

	t.Run("a startup scan indexes the library without anyone asking", func(t *testing.T) {
		// Attributes checked: ScanStatus.State and .Error once the run
		// finished, MovieList.Total, and the listed film's Title and
		// DurationSeconds; and run's return value.
		t.Parallel()

		mount := t.TempDir()
		encodeFilm(t, filepath.Join(mount, "Ein Film (2020).mp4"))

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx, scanTestBootArgs(t, mount, "scan:\n  onStartup: true\n")...)

		status := awaitScanFinished(t, server.addr, scanTestAdminToken)
		if status.State != gen.Completed {
			reason := "(none given)"
			if status.Error != nil {
				reason = *status.Error
			}
			t.Fatalf("ScanStatus.State = %q (error: %s), want %q", status.State, reason, gen.Completed)
		}

		deviceToken := pairDevice(t, server.addr, scanTestAdminToken)
		resp, body := request(t, server.addr, http.MethodGet, "/api/v1/movies", deviceToken, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/movies = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
		}
		var movies gen.MovieList
		if err := json.Unmarshal(body, &movies); err != nil {
			t.Fatalf("decoding the film listing: %v", err)
		}
		if movies.Total != 1 || len(movies.Items) != 1 {
			t.Fatalf("listMovies after the startup scan = %+v, want the one film on the mount", movies)
		}
		if got, want := movies.Items[0].Title, "Ein Film"; got != want {
			t.Errorf("MovieSummary.Title = %q, want %q", got, want)
		}
		// A duration only a probe can supply: the film was indexed by a real
		// scan, not merely walked.
		if movies.Items[0].DurationSeconds == nil {
			t.Error("MovieSummary.DurationSeconds is absent; the startup scan walked the film " +
				"without probing it")
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a boot that did not opt in starts no scan", func(t *testing.T) {
		// Attributes checked: ScanStatus.State right after ready, the absence
		// of a log line naming the startup scan, and run's return value.
		t.Parallel()

		// The guard on the other direction: scanning at every boot by default
		// would walk a whole NAS on each add-on restart. The nightly schedule
		// is turned off (#44), so a run of this test at 03:00 cannot see the
		// scheduled scan instead.
		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx, scanTestBootArgs(t, t.TempDir(), scheduleOffYAML)...)

		if got := scanStatus(t, server.addr, scanTestAdminToken).State; got != gen.Idle {
			t.Errorf("ScanStatus.State right after ready = %q, want %q — nothing opted this boot "+
				"into a scan", got, gen.Idle)
		}
		if log := server.stderr.String(); strings.Contains(log, "startup scan") {
			t.Errorf("the log is %s, want no line about a startup scan on a boot that did not ask "+
				"for one", log)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a boot announces the daily rescan it scheduled", func(t *testing.T) {
		t.Parallel()

		// Every source of the setting, and the default nobody set: the line is
		// what tells an operator reading the add-on log when the library will
		// next be rescanned (#44).
		tests := []struct {
			// name is the subtest's name.
			name string
			// yaml is appended to the configuration document.
			yaml string
			// env is the environment run sees.
			env map[string]string
			// wantAt is the at attribute the line must carry.
			wantAt string
		}{
			{name: "nightly at 03:00 by default", wantAt: "03:00"},
			{name: "from scan.schedule in the file", yaml: "scan:\n  schedule: \"04:30\"\n", wantAt: "04:30"},
			{
				name:   "from MEDIAPLAYER_SCAN_SCHEDULE over the file",
				yaml:   "scan:\n  schedule: \"04:30\"\n",
				env:    map[string]string{scanScheduleEnv: "22:15"},
				wantAt: "22:15",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the level, message and at attribute of the
				// line announcing the schedule, that it was logged before the
				// listening line, and run's return value.
				t.Parallel()

				ctx, cancel := context.WithCancel(t.Context())
				server := startServerWithEnv(t, ctx, func(name string) (string, bool) {
					v, ok := tc.env[name]
					return v, ok
				}, scanTestBootArgs(t, t.TempDir(), tc.yaml)...)

				line := server.waitForLog(t, "scheduled a daily library scan")
				if !strings.Contains(line, "level=INFO") {
					t.Errorf("the schedule was announced as %s, want an INFO line", line)
				}
				if !strings.Contains(line, "at="+tc.wantAt) && !strings.Contains(line, `at="`+tc.wantAt+`"`) {
					t.Errorf("the schedule was announced as %s, want at=%s", line, tc.wantAt)
				}
				// Before ready, like every startup line (#512): whoever ready
				// tells the server is up can read when it will next scan.
				log := server.stderr.String()
				if strings.Index(log, "scheduled a daily library scan") > strings.Index(log, "msg=listening") {
					t.Errorf("the schedule was announced after the listening line, want it among the "+
						"startup lines before it: %s", log)
				}

				cancel()
				if err := <-server.done; err != nil {
					t.Errorf("run() = %v, want nil", err)
				}
			})
		}
	})

	t.Run("a schedule turned off announces nothing and scans nothing", func(t *testing.T) {
		// Attributes checked: ScanStatus.State right after ready, the absence
		// of a line announcing a schedule, and run's return value.
		t.Parallel()

		for _, tc := range []struct {
			// name is the subtest's name.
			name string
			// yaml is appended to the configuration document.
			yaml string
			// env is the environment run sees.
			env map[string]string
		}{
			{name: "by scan.schedule in the file", yaml: scheduleOffYAML},
			{name: "by MEDIAPLAYER_SCAN_SCHEDULE", env: map[string]string{scanScheduleEnv: "off"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: as the parent's.
				t.Parallel()

				ctx, cancel := context.WithCancel(t.Context())
				server := startServerWithEnv(t, ctx, func(name string) (string, bool) {
					v, ok := tc.env[name]
					return v, ok
				}, scanTestBootArgs(t, t.TempDir(), tc.yaml)...)

				if got := scanStatus(t, server.addr, scanTestAdminToken).State; got != gen.Idle {
					t.Errorf("ScanStatus.State right after ready = %q, want %q", got, gen.Idle)
				}
				if log := server.stderr.String(); strings.Contains(log, "scheduled a daily library scan") {
					t.Errorf("the log is %s, want no schedule announced when it is turned off", log)
				}

				cancel()
				if err := <-server.done; err != nil {
					t.Errorf("run() = %v, want nil", err)
				}
			})
		}
	})

	t.Run("a schedule no clock can read stops the boot before it listens", func(t *testing.T) {
		// Attributes checked: run's returned error, and that ready was never
		// called.
		t.Parallel()

		// Refused rather than read as off: an operator who typed a time meant a
		// scan. run is called directly, since startServer fails the test on a
		// boot that never listens.
		lookupEnv := func(name string) (string, bool) {
			if name == scanScheduleEnv {
				return "25:00", true
			}
			return "", false
		}
		var stdout, stderr syncBuffer
		readied := false
		err := run(t.Context(), scanTestBootArgs(t, t.TempDir(), ""), lookupEnv, &stdout, &stderr,
			func(net.Addr) { readied = true })
		if err == nil || !strings.Contains(err.Error(), "scan.schedule") {
			t.Errorf("run() = %v, want an error naming scan.schedule", err)
		}
		if readied {
			t.Error("ready was called; a configuration Load refuses must stop the boot before it listens")
		}
	})

	t.Run("a library dropped from the configuration leaves the catalog until it is configured again", func(t *testing.T) {
		// Attributes checked: the MovieList GET /api/v1/movies answers and the
		// status of GET /api/v1/movies/{id}, on a boot whose configuration names
		// another root and on a later boot that names the film's root again; and
		// run's return value after each.
		t.Parallel()

		// Two boots over one index, because what is under test is the set run
		// hands internal/api, and only the configuration decides it. A server
		// given no set at all would show nothing on either boot, and one given
		// every row in the index would show the film on both — so the film has
		// to vanish on the first and come back on the second.
		const adminToken = "0123456789abcdef0123456789abcdef"
		const relPath = "Ein Film (2020).mp4"

		libRoot := filepath.Join(t.TempDir(), "filme")
		if err := os.MkdirAll(libRoot, 0o750); err != nil {
			t.Fatalf("creating the library root: %v", err)
		}
		dataDir := filepath.Join(t.TempDir(), "data")
		movieID := seedPlayableMovie(t, dataDir, libRoot, relPath)

		// boot runs the server with only the named root configured, and returns
		// what the catalog showed of the film before shutting it down again.
		boot := func(name, path, deviceToken string) (gen.MovieList, int, string) {
			t.Helper()

			configPath := filepath.Join(t.TempDir(), "config.yaml")
			document := fmt.Sprintf(
				"libraries:\n  - name: %s\n    type: movie\n    path: %q\n"+
					"admin:\n  token: %s\n",
				name, path, adminToken)
			if err := os.WriteFile(configPath, []byte(document), 0o600); err != nil {
				t.Fatalf("writing the configuration file: %v", err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			server := startServer(t, ctx,
				"--config", configPath,
				"--http-addr", "127.0.0.1:0",
				"--data-dir", dataDir,
			)
			// Paired on the first boot and presented again on the second: the
			// device lives in the same index, which is the point of reusing it.
			if deviceToken == "" {
				deviceToken = pairDevice(t, server.addr, adminToken)
			}

			resp, body := request(t, server.addr, http.MethodGet, "/api/v1/movies", deviceToken, nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/v1/movies = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
			}
			var movies gen.MovieList
			if err := json.Unmarshal(body, &movies); err != nil {
				t.Fatalf("decoding the film listing: %v", err)
			}
			detail, _ := request(t, server.addr, http.MethodGet, "/api/v1/movies/"+movieID, deviceToken, nil)

			cancel()
			if err := <-server.done; err != nil {
				t.Errorf("run() = %v, want nil", err)
			}
			return movies, detail.StatusCode, deviceToken
		}

		// "Archiv" is a new root rather than a rename of "Filme": Sync matches a
		// configured root by path and then by name, and neither matches, so the
		// film's row stays in the index under a root this boot does not have.
		movies, status, deviceToken := boot("Archiv", t.TempDir(), "")
		if movies.Total != 0 || len(movies.Items) != 0 {
			t.Errorf("listMovies with the film's root dropped = %+v, want an empty list — the "+
				"film is under a root streaming will not play from", movies)
		}
		if status != http.StatusNotFound {
			t.Errorf("GET /api/v1/movies/{id} with the film's root dropped = %d, want %d",
				status, http.StatusNotFound)
		}

		movies, status, _ = boot("Filme", libRoot, deviceToken)
		if movies.Total != 1 || len(movies.Items) != 1 || movies.Items[0].Id != movieID {
			t.Errorf("listMovies with the film's root configured again = %+v, want the film %q",
				movies, movieID)
		}
		if status != http.StatusOK {
			t.Errorf("GET /api/v1/movies/{id} with the film's root configured again = %d, want %d",
				status, http.StatusOK)
		}
	})

	t.Run("a configured admin token reaches an administration route", func(t *testing.T) {
		// Attributes checked: the status of GET /api/v1/admin/info for the
		// configured token, for no credential and for a token the configuration
		// never named; the decoded ServerInfo.UptimeSeconds and
		// .StreamingUnsigned and the raw `streamingUnsigned` key of the first
		// body; the absence of the token from the stderr stream; and run's
		// return value.
		t.Parallel()

		// The whole chain in one request: the configuration file is read, its
		// admin token reaches auth.New, the middleware compares a presented
		// credential against it, and an administration handler runs. Every
		// piece of that is covered somewhere on its own, and until this
		// scenario nothing joined them — scenario 17 approves a pairing with
		// the admin token, but only as a step towards a stream URL, so an
		// administration route answering an operator was never the assertion.
		//
		// getServerInfo is the cheapest probe there is for it: no index rows,
		// no mount, no ffprobe, and a body whose three fields are all read from
		// the process. What it proves beyond the middleware's own tests is the
		// wiring — that the token in the file is the token the server accepts.
		//
		// Thirty-two characters, so warnAboutConfiguration has nothing to say
		// about a short admin token.
		const adminToken = "0123456789abcdef0123456789abcdef"

		dataDir := filepath.Join(t.TempDir(), "data")
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath,
			[]byte("admin:\n  token: "+adminToken+"\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		resp, body := request(t, server.addr, http.MethodGet, "/api/v1/admin/info", adminToken, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/info with the configured admin token = %d, want %d "+
				"(body: %s) — the token in the configuration file is the one this server is "+
				"supposed to accept", resp.StatusCode, http.StatusOK, body)
		}

		// Decoded into the contract's own generated type, so a field renamed in
		// contracts/openapi.yaml stops compiling here rather than silently
		// decoding to a zero value.
		var info gen.ServerInfo
		if err := json.Unmarshal(body, &info); err != nil {
			t.Fatalf("decoding the server info: %v", err)
		}
		// A real reading rather than a plausible one: run measures uptime from
		// the instant its listener bound and began accepting connections (#92),
		// so a process this test started moments ago reports a small number.
		// The zero time would report something around 1.7 billion.
		if info.UptimeSeconds < 0 || info.UptimeSeconds > 60 {
			t.Errorf("ServerInfo.UptimeSeconds = %d, want a small non-negative number — this "+
				"process started seconds ago, and a huge value would mean the uptime is "+
				"measured from the zero time rather than from the boot", info.UptimeSeconds)
		}
		// This boot was given no signing key and generated one into the data
		// directory, so the server it assembled can sign. False here is
		// therefore a statement about that provisioning as well as about the
		// field.
		if info.StreamingUnsigned {
			t.Errorf("ServerInfo.StreamingUnsigned = true on a boot that generated its own "+
				"signing key into %s, want false", dataDir)
		}
		// Present rather than merely false, checked against the raw object
		// because the decoded struct reads a missing boolean as false too. The
		// contract makes the field required.
		var raw map[string]any
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Fatalf("decoding the server info as an object: %v", err)
		}
		if _, present := raw["streamingUnsigned"]; !present {
			t.Errorf("the info body is %v, want a streamingUnsigned key; the contract makes it "+
				"required, so an absent one is not an answer", raw)
		}

		// And the route is genuinely behind that token rather than open. Both
		// refusals matter: the first says a credential is demanded at all, and
		// the second says the demand is for the configured value rather than
		// for any bearer token that parses.
		if resp, body := request(t, server.addr, http.MethodGet, "/api/v1/admin/info", "", nil); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET /api/v1/admin/info with no credential = %d, want %d (body: %s)",
				resp.StatusCode, http.StatusUnauthorized, body)
		}
		// One character different from the configured token, so a comparison
		// that had degenerated into a length or a prefix test would still fail
		// here. Kept in step with adminToken by hand: an unrelated value here
		// still earns a 401, so drift would retire this check silently.
		if resp, body := request(t, server.addr, http.MethodGet, "/api/v1/admin/info",
			"0123456789abcdef0123456789abcdeF", nil); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET /api/v1/admin/info with a token the configuration never named = %d, "+
				"want %d (body: %s)", resp.StatusCode, http.StatusUnauthorized, body)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}

		// After shutdown, not before: the requests above carried the token on
		// every call through logRequest's Authorization header, which is the
		// leak vector this actually exercises — warnAboutConfiguration never
		// renders the token on any branch, and the short-token warning is not
		// even reached here (adminToken is 32 bytes, at minAdminTokenBytes).
		// The token travels in the clear on this LAN already (ADR 0006); a log
		// file it also reached would outlive every request that carried it.
		// Checked on both streams, since a future config dump could land on
		// either.
		if strings.Contains(server.stderr.String(), adminToken) {
			t.Error("the configured admin token appears on the stderr stream; the request log " +
				"must not record an Authorization header's value")
		}
		if strings.Contains(server.stdout.String(), adminToken) {
			t.Error("the configured admin token appears on the stdout stream; the request log " +
				"must not record an Authorization header's value")
		}
	})

	t.Run("a configured host name is answered and a public one is refused", func(t *testing.T) {
		// Attributes checked: the status of GET /healthz naming the configured
		// host, a public host, and a public host in an absolute-form request
		// line under an allowed Host header, then run's return value.
		t.Parallel()

		dataDir := filepath.Join(t.TempDir(), "data")
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(
			"http:\n  allowedHosts:\n    - media.fritz.box\n"), 0o600); err != nil {
			t.Fatalf("writing the configuration file: %v", err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", dataDir,
		)

		for _, tc := range []struct {
			name, requestLine, host string
			want                    int
		}{
			{name: "the configured name", requestLine: "GET /healthz", host: "media.fritz.box", want: http.StatusOK},
			{name: "the listening address", requestLine: "GET /healthz", host: server.addr.String(), want: http.StatusOK},
			{name: "a public name", requestLine: "GET /healthz", host: "evil.example", want: http.StatusMisdirectedRequest},
			{
				name:        "a public name in the request line",
				requestLine: "GET http://evil.example/healthz",
				host:        server.addr.String(),
				want:        http.StatusMisdirectedRequest,
			},
		} {
			conn := dialServer(t, server.addr)
			if _, err := conn.conn.Write([]byte(tc.requestLine + " HTTP/1.1\r\nHost: " + tc.host +
				"\r\nConnection: close\r\n\r\n")); err != nil {
				t.Fatalf("%s: writing the request: %v", tc.name, err)
			}
			resp, err := http.ReadResponse(conn.reader, nil)
			if err != nil {
				t.Fatalf("%s: reading the response: %v", tc.name, err)
			}
			resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Errorf("%s: GET /healthz = %d, want %d — the name a request carries is what "+
					"tells a household's own client from a page that rebound its name to this server",
					tc.name, resp.StatusCode, tc.want)
			}
		}

		// media.fritz.box sits under .box, a TLD anyone can register under,
		// so the household is told the name gives the protection back.
		if line := server.waitForLog(t, "top-level domain that exists in public DNS"); !strings.Contains(line, "media.fritz.box") {
			t.Errorf("the public-TLD warning does not name the entry it is about: %s", line)
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("the Home Assistant identity is believed only from a configured identity proxy", func(t *testing.T) {
		// Attributes checked: the status of GET /api/v1/movies carrying only
		// X-Remote-User-Id, the decoded MovieList when that status is 200, the
		// status of the same request without the header, and run's return value.
		t.Parallel()

		// The wiring is what is under test: internal/config reads both lists and
		// internal/api decides on api.Options.IdentityProxies, each on its own
		// tests, and only run joins them. The peer is this test's own loopback
		// connection, so listing 127.0.0.1 is listing the client. Dropping the
		// IdentityProxies line from run fails the first case; feeding it the
		// trusted proxies instead fails both.
		for _, tc := range []struct {
			// name says which list names the loopback peer.
			name string
			// httpYAML is the http section of the configuration file.
			httpYAML string
			// want is the status the identity alone earns.
			want int
		}{
			{
				name:     "listed under http.identityProxies",
				httpYAML: "http:\n  identityProxies:\n    - 127.0.0.1\n",
				want:     http.StatusOK,
			},
			{
				name:     "listed only under http.trustedProxies",
				httpYAML: "http:\n  trustedProxies:\n    - 127.0.0.1\n",
				want:     http.StatusUnauthorized,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				configPath := filepath.Join(t.TempDir(), "config.yaml")
				if err := os.WriteFile(configPath, []byte(tc.httpYAML), 0o600); err != nil {
					t.Fatalf("writing the configuration file: %v", err)
				}

				ctx, cancel := context.WithCancel(t.Context())
				server := startServer(t, ctx,
					"--config", configPath,
					"--http-addr", "127.0.0.1:0",
					"--data-dir", filepath.Join(t.TempDir(), "data"),
				)

				resp, body := getAsHomeAssistantUser(t, server.addr, "/api/v1/movies", homeAssistantUserID)
				if resp.StatusCode != tc.want {
					t.Errorf("GET /api/v1/movies carrying only %s from the loopback peer %s = %d, "+
						"want %d (body: %s)", homeAssistantUserIDHeader, tc.name, resp.StatusCode,
						tc.want, body)
				}
				if resp.StatusCode == http.StatusOK {
					// Decoded into the contract's own type, so a 200 that is not
					// the film listing — a fallback page, say — is not mistaken
					// for the device route answering.
					var movies gen.MovieList
					if err := json.Unmarshal(body, &movies); err != nil {
						t.Errorf("decoding the film listing the identity earned: %v (body: %s)", err, body)
					}
					if movies.Total != 0 || len(movies.Items) != 0 {
						t.Errorf("listMovies on a boot with no libraries = %+v, want an empty list", movies)
					}
				}

				// The route is behind a credential either way, so the status
				// above is the header's doing rather than an open route's.
				if resp, body := getAsHomeAssistantUser(t, server.addr, "/api/v1/movies", ""); resp.StatusCode != http.StatusUnauthorized {
					t.Errorf("GET /api/v1/movies with no identity header and no token = %d, want %d "+
						"(body: %s)", resp.StatusCode, http.StatusUnauthorized, body)
				}

				cancel()
				if err := <-server.done; err != nil {
					t.Errorf("run() = %v, want nil", err)
				}
			})
		}
	})
}

// TestStartStartupScan checks the arm of startStartupScan that run cannot
// reach: a Start the Scanner refuses. A Scanner that has been shut down is the
// one refusal a real index can be put into on purpose, and its ErrClosed text
// is what the warning has to carry for an operator to know why no scan ran.
func TestStartStartupScan(t *testing.T) {
	t.Parallel()

	t.Run("a refused start is logged as a warning carrying its cause", func(t *testing.T) {
		t.Parallel()
		// Attributes checked: the level and message of the line logged, that it
		// carries scanner.ErrClosed's text as its error, and that no line claims
		// the scan was started.
		ctx := context.Background()
		db := storagetest.Open(t)

		imageIDKey, err := library.DeriveImageIDKey([]byte("a signing key long enough to derive from"))
		if err != nil {
			t.Fatalf("library.DeriveImageIDKey() = %v", err)
		}
		scan, err := scanner.New(scanner.Options{
			DB:         db,
			Logger:     slog.New(slog.DiscardHandler),
			Extensions: []string{".mkv"},
			ImageIDKey: imageIDKey,
		})
		if err != nil {
			t.Fatalf("scanner.New() = %v", err)
		}
		if err := scan.Shutdown(ctx); err != nil {
			t.Fatalf("scan.Shutdown() = %v", err)
		}

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		startStartupScan(ctx, scan, logger)

		got := buf.String()
		if !strings.Contains(got, "level=WARN") ||
			!strings.Contains(got, `msg="the startup scan was not started"`) {
			t.Errorf("startStartupScan logged %q, want a WARN line saying the startup scan was not started", got)
		}
		if want := strconv.Quote(scanner.ErrClosed.Error()); !strings.Contains(got, "error="+want) {
			t.Errorf("startStartupScan logged %q, want it to carry error=%s", got, want)
		}
		if strings.Contains(got, "started the startup scan") {
			t.Errorf("startStartupScan logged %q, want no line claiming a refused scan was started", got)
		}
	})
}

// TestApplyMemoryLimit checks applyMemoryLimit's two paths directly: the zero
// case, which must call nothing, and a positive value, which must set the
// runtime's memory limit and log what it did.
//
// Deliberately not parallel, and the only other place in this package that
// touches debug.SetMemoryLimit besides TestRun's own dedicated subtest — see
// that subtest's comment for why the two never race each other.
func TestApplyMemoryLimit(t *testing.T) {
	t.Run("zero calls nothing", func(t *testing.T) {
		// Attributes checked: that the runtime's memory limit is left exactly
		// as it was, and that nothing is logged.
		before := debug.SetMemoryLimit(-1)
		// A no-op restore if applyMemoryLimit behaves; if it does not, this
		// keeps the failure from leaking a limit into every later test in the
		// binary on top of the one this subtest already reports.
		defer debug.SetMemoryLimit(before)

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		applyMemoryLimit(logger, 0)

		if got := debug.SetMemoryLimit(-1); got != before {
			t.Errorf("debug.SetMemoryLimit(-1) = %d, want %d unchanged — the default must leave "+
				"the runtime exactly as it was", got, before)
		}
		if got := buf.String(); got != "" {
			t.Errorf("applyMemoryLimit(logger, 0) logged %q, want nothing", got)
		}
	})

	t.Run("a positive value sets the runtime limit and logs it", func(t *testing.T) {
		// Attributes checked: that the runtime's memory limit reflects the
		// value passed, and that the log records it.
		//
		// A negative argument reads the current limit back rather than setting
		// one, and restoring it — rather than math.MaxInt64's "no limit" —
		// leaves an operator-set GOMEMLIMIT in the test process untouched.
		previous := debug.SetMemoryLimit(-1)
		defer debug.SetMemoryLimit(previous)

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		applyMemoryLimit(logger, 256)

		const wantBytes = 256 << 20
		if got := debug.SetMemoryLimit(-1); got != wantBytes {
			t.Errorf("debug.SetMemoryLimit(-1) = %d, want %d", got, wantBytes)
		}
		if got := buf.String(); !strings.Contains(got, "applied a Go runtime memory limit") ||
			!strings.Contains(got, "limitMiB=256") {
			t.Errorf("applyMemoryLimit(logger, 256) logged %q, want it to record limitMiB=256", got)
		}
	})

	t.Run("a stricter pre-existing limit is not widened", func(t *testing.T) {
		// Attributes checked: the runtime's memory limit stays at the
		// tighter, pre-existing value rather than being replaced by a looser
		// configured one, and the log still records both figures.
		//
		// #272: applyMemoryLimit used to call debug.SetMemoryLimit
		// unconditionally, so a configured value always won even over a
		// stricter operator-set GOMEMLIMIT. It now mirrors
		// internal/memlimit's clamp-never-widen precedent instead.
		previous := debug.SetMemoryLimit(-1)
		defer debug.SetMemoryLimit(previous)

		const strictMiB = 64
		debug.SetMemoryLimit(strictMiB << 20)

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		applyMemoryLimit(logger, 256)

		const wantBytes = strictMiB << 20
		if got := debug.SetMemoryLimit(-1); got != wantBytes {
			t.Errorf("debug.SetMemoryLimit(-1) = %d, want %d — a looser configured value must not "+
				"widen a stricter pre-existing limit", got, wantBytes)
		}
		if got := buf.String(); !strings.Contains(got, "limitMiB=256") ||
			!strings.Contains(got, "previousBytes=67108864") ||
			!strings.Contains(got, "appliedBytes=67108864") {
			t.Errorf("applyMemoryLimit(logger, 256) logged %q, want it to record the configured "+
				"limitMiB alongside the stricter previousBytes/appliedBytes it deferred to", got)
		}
	})

	t.Run("a looser pre-existing limit is tightened", func(t *testing.T) {
		// Attributes checked: the runtime's memory limit is set to the
		// stricter configured value when the pre-existing one is looser, the
		// direction applyMemoryLimit's other subtests already exercise
		// against an unset (unlimited) starting point — this pins it against
		// an explicit, looser-but-set starting limit instead.
		previous := debug.SetMemoryLimit(-1)
		defer debug.SetMemoryLimit(previous)

		debug.SetMemoryLimit(1024 << 20)

		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))

		applyMemoryLimit(logger, 256)

		const wantBytes = 256 << 20
		if got := debug.SetMemoryLimit(-1); got != wantBytes {
			t.Errorf("debug.SetMemoryLimit(-1) = %d, want %d — a stricter configured value must "+
				"still tighten a looser pre-existing limit", got, wantBytes)
		}
	})
}
