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
//     warning on the stderr stream and the two lengths it carries, that no key
//     file was generated behind the configured one, that the key itself is
//     nowhere in the log, and that the server still answered a health probe
//  4. a signing key of exactly the minimum warns about nothing — checks: that
//     the too-short warning was not issued, that no key file was generated, and
//     that the server answered a health probe and stopped cleanly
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
//     is umask_test.go's subject; the wrapping and the exit are what no test in
//     this binary can observe, because nothing here runs main.
//   - Signal handling. run registers SIGINT and SIGTERM through
//     signal.NotifyContext; delivering a real signal to the test process would
//     be delivering it to the test runner, and the cancellation path it feeds
//     into is what scenario 1 already exercises.
//   - Every state the signing key file itself can be in — unreadable, empty,
//     too short, readable beyond its owner. signingkey_test.go drives
//     resolveSigningKey directly for those; the two scenarios here are about
//     the wiring, which is that the file the server writes is the key the
//     server signs with.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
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
// No scenario here does that today, but the coupling is invisible from the
// call site that would trip it, and answering the sentinel is free for every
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
		Device:    streaming.UnpairedDevice,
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

	var stdout, stderr syncBuffer
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)

	go func() {
		done <- run(ctx, args, noEnv, &stdout, &stderr, func(addr net.Addr) { ready <- addr })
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
		// stderr stream and the two lengths it carries, that no key file was
		// generated behind the configured one, that the configured key appears
		// nowhere in the log, and run's return value.
		t.Parallel()

		// A key below the floor is refused where it would be signed with, not
		// where it is read: the server boots, the library is still browsable,
		// and playback alone stops until the setting is replaced. Anything
		// stricter would turn one bad line in a settings form into a container
		// that will not come up.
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
			"bytes=" + strconv.Itoa(len(key)),
			"minimum=" + strconv.Itoa(streaming.MinSigningKeyBytes),
		}
		for _, want := range wants {
			if !strings.Contains(logged, want) {
				t.Errorf("the log is %s, want it to mention %q", logged, want)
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
		// stream, that no key file was generated, the status of GET /healthz, and
		// run's return value.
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
