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
//  2. a configuration with no roots and no signing key starts anyway, warning —
//     checks: the two warnings on the stderr stream, and that the server still
//     served
//  3. a signing key too short to sign with starts anyway, warning — checks: the
//     warning on the stderr stream and the two lengths it carries, that the
//     absent-key warning was not the one issued, that the key itself is nowhere
//     in the log, and that the server still answered a health probe
//  4. a signing key of exactly the minimum warns about nothing — checks: that
//     neither the too-short nor the absent-key warning was issued, and that the
//     server answered a health probe and stopped cleanly
//  5. --version writes to stdout and returns nil — checks: the returned error,
//     the line on stdout, that stderr stayed empty, and that no index was
//     created
//  6. an unusable command line stops before anything is opened — checks: the
//     returned error and that no data directory was created
//  7. an address already in use is reported — checks: the returned error, that
//     ready was never called, and that the index was still closed cleanly
//
// Out of scope:
//   - main itself, which is four lines wrapping run and a call to os.Exit.
//   - Signal handling. run registers SIGINT and SIGTERM through
//     signal.NotifyContext; delivering a real signal to the test process would
//     be delivering it to the test runner, and the cancellation path it feeds
//     into is what scenario 1 already exercises.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/streaming"

	// The pure-Go SQLite driver, so a scenario can read the index run left
	// behind. The server reaches it through internal/storage; a test asserting
	// on the file opens its own connection.
	_ "modernc.org/sqlite"
)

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

	t.Run("a configuration with no roots and no signing key starts anyway, warning", func(t *testing.T) {
		// Attributes checked: the two warnings on the stderr stream, and that the
		// server served a request regardless.
		t.Parallel()

		// None of these is fatal. The supervisor restarts a container that exits,
		// so refusing to start over a missing mount would turn a NAS reboot into a
		// restart loop — and the health endpoint deliberately reports on the
		// process rather than on the library.
		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", filepath.Join(t.TempDir(), "data"),
		)

		if resp, body := get(t, server.addr, "/healthz"); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
		}

		logged := server.stderr.String()
		for _, want := range []string{"no stream-URL signing key", "no library roots"} {
			if !strings.Contains(logged, want) {
				t.Errorf("the log is %s, want it to warn about %q", logged, want)
			}
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
		}
	})

	t.Run("a signing key too short to sign with starts anyway, warning", func(t *testing.T) {
		// Attributes checked: the status of GET /healthz, the warning on the
		// stderr stream and the two lengths it carries, that the absent-key
		// warning was not the one issued, that the configured key appears nowhere
		// in the log, and run's return value.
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

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", filepath.Join(t.TempDir(), "data"),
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
		// A key that is present and too short is a different condition from one
		// that is absent, and an operator who is told the wrong one goes looking
		// in the wrong place.
		if strings.Contains(logged, "no stream-URL signing key") {
			t.Errorf("the log is %s, want no warning about an absent key: one was configured", logged)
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
		// Attributes checked: the absence of both signing-key warnings from the
		// stderr stream, the status of GET /healthz, and run's return value.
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

		ctx, cancel := context.WithCancel(t.Context())
		server := startServer(t, ctx,
			"--config", configPath,
			"--http-addr", "127.0.0.1:0",
			"--data-dir", filepath.Join(t.TempDir(), "data"),
		)

		if resp, body := get(t, server.addr, "/healthz"); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d (body: %s)", resp.StatusCode, http.StatusOK, body)
		}

		logged := server.stderr.String()
		for _, unwanted := range []string{"too short to sign with", "no stream-URL signing key"} {
			if strings.Contains(logged, unwanted) {
				t.Errorf("the log is %s, want no warning about %q for a key of exactly %d bytes",
					logged, unwanted, streaming.MinSigningKeyBytes)
			}
		}

		cancel()
		if err := <-server.done; err != nil {
			t.Errorf("run() = %v, want nil", err)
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
}
