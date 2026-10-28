//go:build unix

// Tests for what a path planted after Open does to the index — the window issue
// #125 tracks, where refusePlantedIndex has run once at startup and a connection
// the pool opens later resolves the same names again.
//
// Placement note: package storage, for seal_test.go's reason, and unix-only
// because every plant here is a symlink(2) or a mkfifo(2).
//
// Scenarios:
//
//  180. every connection Open leaves has its write-ahead log open already —
//     checks: how many descriptors in this process point at the index, at its
//     write-ahead log and at its shared-memory file, matched by device and inode
//  181. a path planted after Open is not reached by any read — checks, for a
//     symbolic link at the index to another index, an unwritable named pipe at
//     the index, a named pipe at the rollback journal and an unwritable named
//     pipe at the write-ahead log: that holding every reader at once returns
//     within sealDeadline, that each reads the library root seeded before the
//     plant, and that the pool opened nothing to do it
//     181b. a plant that would stall the whole process does not — checks, for a
//     symbolic link at the index to another index whose shared-memory file is
//     an unwritable named pipe: the same as 181, and that an unrelated
//     database in the same process can still be opened afterwards
//  182. a sealed connector refuses without touching the path — checks, over an
//     unwritable named pipe, a symbolic link and nothing at all: the error
//     against ErrIndexReopenRefused, that it returns within sealDeadline, that
//     its text does not carry the path, that two refusals log one Error record
//     naming the path, and that the path and its companions are as they were;
//     and that the same connector unsealed connects
//  185. a pool asked for one connection more than Open gave it refuses that one
//     rather than opening it — checks: that every held reader answers within
//     sealDeadline, that exactly one of them is ErrIndexReopenRefused, and that
//     the rest read the seeded root, and that the pool's ceiling drops to the
//     connections it still holds
//  187. an index swapped inside Open, after the writer has opened it and before
//     the readers do, fails the open — checks, for a symbolic link to another
//     index and for another index renamed into place: the error, that it names
//     the path, and that no handle came back
//
// Out of scope:
//   - A plant inside Open itself, between refusePlantedIndex and the last
//     connection it opens. That window is refusePlantedIndex's to describe and
//     nothing here can stage it deterministically.
//   - A regular file swapped in at the index. No connection reads it, which is
//     what 181's first row shows for a link; the next boot reads it, and that
//     is the content gap ADR 0009 already records.
package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// descriptorScanLimit is the highest descriptor countDescriptors looks at. Far
// above anything a test binary opens, and cheap to walk: an fstat on a closed
// descriptor answers EBADF without touching a filesystem.
const descriptorScanLimit = 4096

// countDescriptors returns how many open descriptors in this process refer to the
// file at path, matching on device and inode.
//
// The inode rather than the name, because a descriptor has no name to compare and
// the point is to find the ones SQLite holds. Safe under parallel tests: every
// scenario's index is in a directory of its own, so no other test's descriptors
// can share an inode with it.
func countDescriptors(t *testing.T, path string) int {
	t.Helper()

	var want syscall.Stat_t
	if err := syscall.Stat(path, &want); err != nil {
		t.Fatalf("stat(%s): %v", path, err)
	}
	count := 0
	for fd := range descriptorScanLimit {
		var got syscall.Stat_t
		if syscall.Fstat(fd, &got) != nil {
			continue
		}
		if got.Dev == want.Dev && got.Ino == want.Ino {
			count++
		}
	}
	return count
}

// seedRoot writes one library row named name through the writer pool.
//
// A library row because it is the smallest thing the schema holds that a read can
// tell apart: two indexes seeded with different names answer a read differently,
// and that difference is the whole of what a redirected connection looks like
// from inside.
func seedRoot(t *testing.T, db *DB, name string) {
	t.Helper()

	const stamp = "2026-01-01T00:00:00Z"
	_, err := db.writer.ExecContext(t.Context(),
		"INSERT INTO library (id, name, type, path, created_at, updated_at) VALUES (?, ?, 'movie', ?, ?, ?)",
		name, name, "/media/"+name, stamp, stamp)
	if err != nil {
		t.Fatalf("seeding the library root %s: %v", name, err)
	}
}

// seededElsewhere builds a second, unrelated index seeded with name, closes it,
// and returns its path. It is what a link planted at the index points to.
func seededElsewhere(t *testing.T, name string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "index.db")
	db, err := Open(t.Context(), Options{Path: path, Logger: sealTestLogger()})
	if err != nil {
		t.Fatalf("Open(%s) = %v, want a handle", path, err)
	}
	seedRoot(t, db, name)
	if err := db.Close(); err != nil {
		t.Fatalf("closing %s: %v", path, err)
	}
	return path
}

// moveAside renames path out of the way so that something can be planted at its
// name. The connections already open keep reading the file through their
// descriptors; only a new open would see the plant.
func moveAside(t *testing.T, path string) {
	t.Helper()

	if err := os.Rename(path, path+".aside"); err != nil {
		t.Fatalf("moving %s aside: %v", path, err)
	}
}

// plantPipe stages a named pipe at path in the given mode, and arranges for
// whatever ends up parked on it to be released when the test ends.
//
// The explicit chmod is stagePipe's: mkfifo's mode is masked by the umask.
func plantPipe(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()

	if err := syscall.Mkfifo(path, uint32(mode)); err != nil {
		t.Fatalf("staging a named pipe at %s: %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("setting the staged pipe to %#o: %v", mode, err)
	}
	t.Cleanup(func() { unblockPipe(path) })
}

// unblockAttempts and unblockInterval bound how long unblockPipe keeps offering a
// writer. A handful of rounds, because a pool that parked several opens may wake
// them in more than one wave — one waiting on SQLite's own mutex behind another
// that is parked on the pipe.
const (
	unblockAttempts = 40
	unblockInterval = 50 * time.Millisecond
)

// unblockPipe releases any open(2) parked on the named pipe at path, by becoming
// the writer it is waiting for.
//
// A read-only open of a pipe blocks until somebody opens the other end, and
// nothing else returns it: not a cancelled context, not an unlink. A non-blocking
// write-open is the other end. It answers ENXIO when nobody is waiting to read,
// which is the green case and ends the loop at once; otherwise it succeeds, the
// parked opens return, and closing it again hands them end-of-file.
//
// The chmod first, because a pipe staged 0444 refuses this uid a writer too —
// which is the very thing that sent the driver to its blocking retry.
func unblockPipe(path string) {
	_ = os.Chmod(path, 0o666)
	for range unblockAttempts {
		f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return
		}
		f.Close()
		time.Sleep(unblockInterval)
	}
}

// readResult is what one held reader saw.
type readResult struct {
	// name is the library root the reader read, empty if it failed.
	name string
	// err is why it failed, nil if it did not.
	err error
}

// readWhileHolding checks out n connections of pool at once, reads the library
// root on each, and returns what they read. It fails the test if any of them has
// not answered within sealDeadline.
//
// Every connection is held until the test ends, so the pool cannot satisfy the
// next checkout with one it has just been given back: n checkouts are n
// connections, and any the pool did not already have it must open. That is the
// open #125 is about.
//
// A checkout parked in the kernel cannot be retrieved, so on the timeout path its
// goroutine is left behind; plantPipe's cleanup is what releases it.
func readWhileHolding(t *testing.T, pool *sql.DB, n int) []readResult {
	t.Helper()

	results := make(chan readResult, n)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	for range n {
		go func() {
			conn, err := pool.Conn(t.Context())
			if err != nil {
				results <- readResult{err: err}
				return
			}
			defer conn.Close()
			var name string
			err = conn.QueryRowContext(t.Context(), "SELECT name FROM library").Scan(&name)
			results <- readResult{name: name, err: err}
			<-release
		}()
	}

	var got []readResult
	timeout := time.After(sealDeadline)
	for range n {
		select {
		case r := <-results:
			got = append(got, r)
		case <-timeout:
			t.Errorf("only %d of %d held readers answered within %s: a connection opened after the plant "+
				"is parked in the kernel", len(got), n, sealDeadline)
			return got
		}
	}
	return got
}

// assertReadOriginal fails the test unless every result read want.
func assertReadOriginal(t *testing.T, results []readResult, want string) {
	t.Helper()

	for i, r := range results {
		switch {
		case r.err != nil:
			t.Errorf("held reader %d failed: %v, want it to read %q from the index Open vetted", i+1, r.err, want)
		case r.name != want:
			t.Errorf("held reader %d read %q, want %q: the connection followed what was planted after Open",
				i+1, r.name, want)
		}
	}
}

// TestOpenLeavesEveryConnectionsLogOpen covers the descriptors Open leaves
// behind. See scenario 180 in the file header.
func TestOpenLeavesEveryConnectionsLogOpen(t *testing.T) {
	// Attributes checked: descriptors on the index, the write-ahead log and the
	// shared-memory file.
	t.Parallel()

	tests := []struct {
		name       string
		maxReaders int
	}{
		{name: "the default bound", maxReaders: defaultMaxReaders},
		{name: "a single reader", maxReaders: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, path := openPooled(t, tt.maxReaders)
			connections := 1 + tt.maxReaders

			if got := countDescriptors(t, path); got != connections {
				t.Errorf("%d descriptors on the index, want %d: one per connection, all opened by Open",
					got, connections)
			}
			// The log as well as the index, because a connection that has not read yet
			// has not opened it, and its first read would — and would probe for a hot
			// journal by name on the way.
			if got := countDescriptors(t, path+"-wal"); got != connections {
				t.Errorf("%d descriptors on the write-ahead log, want %d: a connection without one opens it "+
					"by name on its first read", got, connections)
			}
			if got := countDescriptors(t, path+"-shm"); got != 1 {
				t.Errorf("%d descriptors on the shared-memory file, want 1: SQLite shares it per inode", got)
			}
		})
	}
}

// TestPlantAfterOpenIsNotFollowed reproduces issue #125. See scenario 181 in the
// file header.
func TestPlantAfterOpenIsNotFollowed(t *testing.T) {
	// Attributes checked: that every held reader answers in time, what each read,
	// and the reader pool's OpenConnections before and after.
	t.Parallel()

	tests := []struct {
		name  string
		plant func(t *testing.T, path string)
	}{
		{
			name: "a symbolic link at the index",
			plant: func(t *testing.T, path string) {
				elsewhere := seededElsewhere(t, "Fremd")
				moveAside(t, path)
				if err := os.Symlink(elsewhere, path); err != nil {
					t.Fatalf("planting a link at %s: %v", path, err)
				}
			},
		},
		{
			name: "an unwritable named pipe at the index",
			plant: func(t *testing.T, path string) {
				moveAside(t, path)
				plantPipe(t, path, 0o444)
			},
		},
		{
			// Writable on purpose, unlike the other pipes: the hot-journal probe opens this name
			// read-only outright, so any pipe parks it. See refusePlantedIndex.
			name:  "a named pipe at the rollback journal",
			plant: func(t *testing.T, path string) { plantPipe(t, path+"-journal", 0o666) },
		},
		{
			name: "an unwritable named pipe at the write-ahead log",
			plant: func(t *testing.T, path string) {
				moveAside(t, path+"-wal")
				plantPipe(t, path+"-wal", 0o444)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, path := openPooled(t, defaultMaxReaders)
			seedRoot(t, db, "Filme")
			before := db.reader.Stats().OpenConnections

			tt.plant(t, path)
			results := readWhileHolding(t, db.reader, defaultMaxReaders)

			assertReadOriginal(t, results, "Filme")
			if after := db.reader.Stats().OpenConnections; after != before {
				t.Errorf("reader pool has %d connections after the plant, want the %d it had: each one it "+
					"added resolved the index path again", after, before)
			}
		})
	}
}

// TestPlantAfterOpenDoesNotStallTheProcess covers the plant whose open would hold
// the driver's process-wide mutex while it waits. See scenario 181b in the file
// header.
//
// Not parallel, deliberately. While the bug stands, the parked open holds a mutex
// every SQLite open and close in the binary takes, so it would stall whichever
// parallel test happened to be running; run alone, it stalls only itself, and its
// cleanup releases the mutex before the parallel tests resume.
func TestPlantAfterOpenDoesNotStallTheProcess(t *testing.T) {
	// Attributes checked: the same as scenario 181, and that an unrelated database
	// can still be opened in this process afterwards.
	db, path := openPooled(t, defaultMaxReaders)
	seedRoot(t, db, "Filme")
	before := db.reader.Stats().OpenConnections

	elsewhere := seededElsewhere(t, "Fremd")
	plantPipe(t, elsewhere+"-shm", 0o444)
	moveAside(t, path)
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Fatalf("planting a link at %s: %v", path, err)
	}

	results := readWhileHolding(t, db.reader, defaultMaxReaders)
	assertReadOriginal(t, results, "Filme")
	if after := db.reader.Stats().OpenConnections; after != before {
		t.Errorf("reader pool has %d connections after the plant, want the %d it had", after, before)
	}

	unrelated := filepath.Join(t.TempDir(), "unrelated.db")
	pinged := make(chan error, 1)
	go func() {
		other, err := sql.Open(driverName, dsn(unrelated, false))
		if err != nil {
			pinged <- err
			return
		}
		defer other.Close()
		pinged <- other.PingContext(t.Context())
	}()
	select {
	case err := <-pinged:
		if err != nil {
			t.Errorf("opening an unrelated database afterwards: %v", err)
		}
	case <-time.After(sealDeadline):
		t.Errorf("an unrelated database could not be opened within %s: a parked open of the "+
			"shared-memory file holds the driver's process-wide mutex", sealDeadline)
	}
}

// connectWithin calls Connect on its own goroutine and fails the test if it has
// not returned within sealDeadline — the shape a refusal that reached the
// filesystem after all would take over a named pipe.
func connectWithin(t *testing.T, c *sealedConnector) (driver.Conn, error) {
	t.Helper()

	type outcome struct {
		conn driver.Conn
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		conn, err := c.Connect(t.Context())
		done <- outcome{conn: conn, err: err}
	}()
	select {
	case got := <-done:
		return got.conn, got.err
	case <-time.After(sealDeadline):
		t.Fatalf("Connect had not returned after %s: the sealed connector opened the path", sealDeadline)
		return nil, nil
	}
}

// lstatMode returns the file type and permission bits at path, or fs.ModeIrregular
// as a stand-in for "nothing there" so that a missing path compares like any
// other.
func lstatMode(t *testing.T, path string) fs.FileMode {
	t.Helper()

	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fs.ModeIrregular
	}
	if err != nil {
		t.Fatalf("os.Lstat(%s): %v", path, err)
	}
	return info.Mode()
}

// recordingHandler is a slog.Handler that keeps every record it is given, so a
// scenario can assert on levels and attributes rather than on a handler's text
// format.
type recordingHandler struct {
	// mu guards records; a connector may log from any goroutine.
	mu sync.Mutex
	// records is every record handled, in order.
	records []slog.Record
}

// Enabled accepts every level.
func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle keeps a copy of the record.
func (h *recordingHandler) Handle(_ context.Context, record slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, record.Clone())
	return nil
}

// WithAttrs returns the handler unchanged; nothing here logs through With.
func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup returns the handler unchanged; nothing here logs through a group.
func (h *recordingHandler) WithGroup(string) slog.Handler { return h }

// atLevel returns the records handled at exactly level.
func (h *recordingHandler) atLevel(level slog.Level) []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	var matched []slog.Record
	for _, record := range h.records {
		if record.Level == level {
			matched = append(matched, record)
		}
	}
	return matched
}

// attrString returns the string value of the record's attribute named key, or
// the empty string if it has none.
func attrString(record slog.Record, key string) string {
	var value string
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == key {
			value = attr.Value.String()
			return false
		}
		return true
	})
	return value
}

// TestSealedConnectorRefusesWithoutTouchingThePath covers a connector asked for a
// connection after Open has sealed it. See scenario 182 in the file header.
func TestSealedConnectorRefusesWithoutTouchingThePath(t *testing.T) {
	// Attributes checked: the error, how long it took, its text, the log, and the
	// path and its companions afterwards.
	t.Parallel()

	tests := []struct {
		name  string
		stage func(t *testing.T, path string)
	}{
		{
			name:  "an unwritable named pipe",
			stage: func(t *testing.T, path string) { plantPipe(t, path, 0o444) },
		},
		{
			name: "a symbolic link",
			stage: func(t *testing.T, path string) {
				if err := os.Symlink(seededElsewhere(t, "Fremd"), path); err != nil {
					t.Fatalf("planting a link at %s: %v", path, err)
				}
			},
		},
		{
			name:  "nothing at all",
			stage: func(*testing.T, string) {},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "index.db")
			tt.stage(t, path)
			staged := lstatMode(t, path)
			logs := &recordingHandler{}
			c, err := newSealedConnector(path, true, slog.New(logs))
			if err != nil {
				t.Fatalf("newSealedConnector(%s) = %v", path, err)
			}
			pool := sql.OpenDB(c)
			t.Cleanup(func() { pool.Close() })
			c.seal(pool)

			for attempt := range 2 {
				conn, err := connectWithin(t, c)
				if conn != nil {
					conn.Close()
					t.Errorf("attempt %d: Connect returned a connection, want none once sealed", attempt+1)
				}
				if !errors.Is(err, ErrIndexReopenRefused) {
					t.Errorf("attempt %d: Connect = %v, want ErrIndexReopenRefused", attempt+1, err)
				}
				if err != nil && strings.Contains(err.Error(), path) {
					t.Errorf("attempt %d: Connect = %v, want no path in it: this error can reach a request",
						attempt+1, err)
				}
			}

			errorRecords := logs.atLevel(slog.LevelError)
			if len(errorRecords) != 1 {
				t.Fatalf("%d Error records for two refusals, want 1: the first says the pool is shrinking, "+
					"the rest would only repeat it", len(errorRecords))
			}
			if got := attrString(errorRecords[0], "path"); got != path {
				t.Errorf("the refusal's path attribute is %q, want %s: the operator has to know which "+
					"index to restart", got, path)
			}
			if got := lstatMode(t, path); got != staged {
				t.Errorf("%s is %s afterwards, want the %s it was staged as", path, got, staged)
			}
			assertAbsent(t, path+"-wal", "a sealed connector hands the driver nothing")
			assertAbsent(t, path+"-shm", "a sealed connector hands the driver nothing")
		})
	}

	t.Run("unsealed", func(t *testing.T) {
		t.Parallel()

		path := seededElsewhere(t, "Filme")
		c, err := newSealedConnector(path, true, sealTestLogger())
		if err != nil {
			t.Fatalf("newSealedConnector(%s) = %v", path, err)
		}
		conn, err := connectWithin(t, c)
		if err != nil {
			t.Fatalf("Connect = %v, want a connection: nothing has sealed it yet", err)
		}
		conn.Close()
	})
}

// assertAbsent fails the test if anything is at path. The in-package twin of
// linked_unix_test.go's helper of the same purpose, which is on the other side of
// the package boundary.
func assertAbsent(t *testing.T, path, why string) {
	t.Helper()

	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Lstat(%s) = %v, want nothing there: %s", path, err, why)
	}
}

// TestSealedPoolShrinksRatherThanReopens covers a pool that wants a connection
// Open never gave it. See scenario 185 in the file header.
//
// SetMaxOpenConns is how the scenario asks for that connection; in production the
// same need comes from database/sql discarding one. Either way the pool must not
// go to the path for it, and the plant is what would make doing so visible: a
// pipe the replacement would park on for good.
func TestSealedPoolShrinksRatherThanReopens(t *testing.T) {
	// Attributes checked: answers in time, one refusal, the rest reading the root.
	t.Parallel()

	db, path := openPooled(t, defaultMaxReaders)
	seedRoot(t, db, "Filme")
	moveAside(t, path)
	plantPipe(t, path, 0o444)
	db.reader.SetMaxOpenConns(defaultMaxReaders + 1)

	results := readWhileHolding(t, db.reader, defaultMaxReaders+1)

	var refused, read []readResult
	for _, r := range results {
		if errors.Is(r.err, ErrIndexReopenRefused) {
			refused = append(refused, r)
		} else {
			read = append(read, r)
		}
	}
	if len(refused) != 1 {
		t.Errorf("%d checkouts refused, want exactly the 1 Open never opened: %+v", len(refused), results)
	}
	assertReadOriginal(t, read, "Filme")
	// The refusal lowers the ceiling to what the pool still holds, so that the next
	// request over it waits for a connection instead of asking the connector again
	// and failing — database/sql only queues a caller once the pool is at its bound.
	if got := db.reader.Stats().MaxOpenConnections; got != defaultMaxReaders {
		t.Errorf("reader pool's ceiling is %d after the refusal, want the %d connections it still holds",
			got, defaultMaxReaders)
	}
}

// swapOnMessage is a slog.Handler that runs swap the first time a record with
// the given message is handled, and discards every record.
//
// It is how scenario 187 reaches inside Open: the migration log line is written
// after the writer has opened the index and before the reader pool exists, which
// is the window a swap during startup has to land in.
type swapOnMessage struct {
	// message is the record that triggers the swap.
	message string
	// swap is what is done to the index path.
	swap func()
	// once keeps a second matching record from swapping again.
	once sync.Once
}

// Enabled accepts every level, so the trigger cannot be filtered out.
func (h *swapOnMessage) Enabled(context.Context, slog.Level) bool { return true }

// Handle runs swap on the first matching record.
func (h *swapOnMessage) Handle(_ context.Context, record slog.Record) error {
	if record.Message == h.message {
		h.once.Do(h.swap)
	}
	return nil
}

// WithAttrs returns the handler unchanged; attributes do not decide the trigger.
func (h *swapOnMessage) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup returns the handler unchanged; groups do not decide the trigger.
func (h *swapOnMessage) WithGroup(string) slog.Handler { return h }

// TestOpenRefusesAnIndexSwappedDuringStartup covers a plant that lands inside
// Open, after the writer has opened the index and before the readers do. See
// scenario 187 in the file header.
func TestOpenRefusesAnIndexSwappedDuringStartup(t *testing.T) {
	// Attributes checked: the error, that it names the path, and that no handle
	// came back.
	t.Parallel()

	tests := []struct {
		name string
		swap func(t *testing.T, path, elsewhere string)
	}{
		{
			name: "a symbolic link to another index",
			swap: func(t *testing.T, path, elsewhere string) {
				moveAside(t, path)
				if err := os.Symlink(elsewhere, path); err != nil {
					t.Errorf("planting a link at %s: %v", path, err)
				}
			},
		},
		{
			name: "another index renamed into place",
			swap: func(t *testing.T, path, elsewhere string) {
				moveAside(t, path)
				if err := os.Rename(elsewhere, path); err != nil {
					t.Errorf("renaming %s into place: %v", elsewhere, err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "index.db")
			elsewhere := seededElsewhere(t, "Fremd")
			handler := &swapOnMessage{
				message: "applied schema migrations",
				swap:    func() { tt.swap(t, path, elsewhere) },
			}

			db, err := Open(t.Context(), Options{Path: path, Logger: slog.New(handler)})

			if db != nil {
				db.Close()
				t.Fatalf("Open() returned a handle over an index swapped while it was opening, want an " +
					"error: its readers would be serving a file the writer never opened")
			}
			if err == nil {
				t.Fatalf("Open() = nil error, want the swap refused")
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("Open() = %v, want the message to name %s", err, path)
			}
		})
	}
}
