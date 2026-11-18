// Tests for internal/storage.Open and Close, and the helpers the other
// external test files in this package share.
//
// SQLite is embedded, so every scenario here runs against a real database file
// in a t.TempDir() rather than a mock: the driver is the thing being relied on,
// and a fake one would prove that the fake behaves. Nothing is written into the
// working tree, and no test in this package needs a fixture file.
//
// Package storage_test: Open, Close and the repository accessors are the whole
// exported surface, and asserting from outside proves cmd/mediaserver can use
// them the way it does. The one exception is dsn_test.go, which explains itself.
//
// Scenarios:
//  1. a data directory that does not exist yet is created — checks: that the
//     index file exists afterwards, and that the directory it was created in is
//     not world-readable
//  2. a fresh index carries the schema and the household profile — checks: the
//     User returned by Users().Household(), its ID and Name, and the row count
//     in schema_migration
//  3. the file is left in WAL mode — checks: PRAGMA journal_mode read from an
//     independent connection after the DB is closed
//  4. re-opening an existing index changes nothing — checks: the rows in
//     schema_migration before and after, and that a library root written by the
//     first process is readable by the second
//  5. Close is safe to call twice — checks: the error from each call
//  6. Open refuses to run without what it needs — checks: the error for a
//     missing logger and for an empty path, and that neither creates a file
//  7. a data directory that cannot be created is reported — checks: the error,
//     and that Open returned no handle
//  8. the reader pool bound tolerates zero and negative values — checks: that
//     Open succeeds and that concurrent reads answer
//  41. the write-ahead log and its shared-memory file are gone once the last
//     connection closes — checks: that at least one companion was there while
//     the handle was open, that both names are absent afterwards, the error
//     Close returned, and that a second Open reads back the root seeded before
//     it. This is the lifecycle indexPaths states and the precondition
//     scenarios 18, 25 and 37 each stage against without asserting
//
// Out of scope:
//   - Migration behaviour, which migrate_test.go drives directly against
//     fstest.MapFS so that the failure paths need no broken SQL in the binary.
//   - The pragmas themselves; see dsn_test.go for why they are asserted from
//     inside the package.
package storage_test

import (
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	// The pure-Go SQLite driver, imported for its side effect: the scenarios
	// below open their own connection to the index to read back what the
	// package's own (unexported) pools did to it. internal/storage registers it
	// too, but depending on that transitively would make this file's behaviour
	// depend on another file's import list.
	_ "modernc.org/sqlite"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// discardLogger is a logger that records nothing. Open requires one, and most
// scenarios are not about what it says.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// indexPath returns a path for a fresh index inside the test's own temporary
// directory. Each call to t.TempDir gives a new directory, so two calls in one
// test yield two unrelated indexes.
func indexPath(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "index.db")
}

// openIndex opens a migrated, empty index and closes it when the test ends.
// Cleanup is registered with t.Cleanup rather than deferred by the caller,
// because this helper returns long before the test does.
func openIndex(t *testing.T) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   indexPath(t),
		Logger: discardLogger(),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db
}

// primeIndex opens the index at path once and closes it again, failing the test
// on either error (#799). What it leaves is a migrated index with no -wal or
// -shm beside it, since a clean Close checkpoints and unlinks both: the state a
// scenario that stages something between two starts needs to stage against.
// A scenario that seeds rows before that Close opens the index itself.
func primeIndex(t *testing.T, path string) {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("priming the index: Open() = %v, want nil", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("priming the index: Close() = %v, want nil", err)
	}
}

// openRaw opens an independent connection to an index file, with no pragmas
// beyond the driver's defaults. It is how a scenario reads back what the
// package's unexported pools left behind — schema_migration rows, the journal
// mode recorded in the file header — without the package having to expose a
// handle it has no other reason to expose.
func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("opening %s directly: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the direct connection: %v", err)
		}
	})
	return db
}

// appliedVersions reads schema_migration through an independent connection, in
// the order the migrations were applied, each paired with the timestamp it was
// recorded at. A second Open must not change either.
func appliedVersions(t *testing.T, path string) []string {
	t.Helper()

	rows, err := openRaw(t, path).Query(
		`SELECT version || ' @ ' || applied_at FROM schema_migration ORDER BY version`)
	if err != nil {
		t.Fatalf("reading schema_migration: %v", err)
	}
	defer rows.Close()

	var applied []string
	for rows.Next() {
		var entry string
		if err := rows.Scan(&entry); err != nil {
			t.Fatalf("reading schema_migration: %v", err)
		}
		applied = append(applied, entry)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading schema_migration: %v", err)
	}
	return applied
}

// TestOpen checks opening, migrating and closing the index. See the file header
// for the scenario list.
func TestOpen(t *testing.T) {
	t.Parallel()

	t.Run("a data directory that does not exist yet is created", func(t *testing.T) {
		// Attributes checked: the existence of the index file, and the permission
		// bits on the directory that was created for it.
		t.Parallel()

		// A fresh checkout has no data directory and `make run` has to work in one.
		// Two levels deep, because MkdirAll's behaviour differs from Mkdir's here
		// and only one of them is correct.
		path := filepath.Join(t.TempDir(), "var", "mediaplayer", "index.db")

		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		defer db.Close()

		if _, err := os.Stat(path); err != nil {
			t.Fatalf("os.Stat(%s) = %v, want the index to exist", path, err)
		}

		info, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatalf("os.Stat on the data directory: %v", err)
		}
		// The index records what the household watches. The exact mode depends on
		// the process umask, so what is asserted is the part that must hold
		// regardless: no access for anyone else on the machine.
		if mode := info.Mode().Perm(); mode&0o007 != 0 {
			t.Errorf("the data directory is mode %o, want no permissions for others", mode)
		}
	})

	t.Run("a fresh index carries the schema and the household profile", func(t *testing.T) {
		// Attributes checked: User.ID and User.Name from Users().Household(), and
		// the versions recorded in schema_migration.
		t.Parallel()

		path := indexPath(t)
		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		defer db.Close()

		// Migrating inside Open is what makes "the schema is applied before the
		// server accepts a request" true by construction. The household profile is
		// the observable proof: it is inserted by the first migration precisely so
		// that progress has a referent before any code runs.
		user, err := db.Users().Household(t.Context())
		if err != nil {
			t.Fatalf("Users().Household() = %v, want the profile the first migration inserts", err)
		}
		if got, want := user.ID, library.HouseholdUserID; got != want {
			t.Errorf("User.ID = %q, want %q", got, want)
		}
		if user.Name == "" {
			t.Error("User.Name is empty; the profile is what a scan report and a future " +
				"profile picker name")
		}
		if user.CreatedAt.IsZero() {
			t.Error("User.CreatedAt is the zero time; the migration stamps it with strftime")
		}

		if applied := appliedVersions(t, path); len(applied) == 0 {
			t.Error("schema_migration is empty after Open; the embedded migrations were not applied")
		}
	})

	t.Run("the file is left in WAL mode", func(t *testing.T) {
		// Attributes checked: PRAGMA journal_mode, read from an independent
		// connection that sets no pragmas of its own.
		t.Parallel()

		// The journal mode lives in the file header rather than on a connection,
		// which is what makes it observable from outside at all — and what makes
		// it worth asserting here as well as in dsn_test.go: this is the mode a
		// backup tool, or the next process to open the file, will find.
		path := indexPath(t)
		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}

		var mode string
		if err := openRaw(t, path).QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
			t.Fatalf("reading PRAGMA journal_mode: %v", err)
		}
		if want := "wal"; mode != want {
			t.Errorf("PRAGMA journal_mode = %q, want %q — without it a scan blocks every read "+
				"for as long as it runs", mode, want)
		}
	})

	t.Run("re-opening an existing index changes nothing", func(t *testing.T) {
		// Attributes checked: the rows in schema_migration before and after the
		// second Open, and the library root the first process wrote.
		t.Parallel()

		path := indexPath(t)
		first, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("the first Open() = %v, want nil", err)
		}
		// Registered before the seeding below, which can Fatalf: the explicit Close
		// underneath is the one that matters — this scenario's subject is what the
		// second Open finds, so the first handle has to be gone before it runs — but
		// a failed Sync would otherwise leave both pools open while t.TempDir unlinks
		// the files under them. Closing twice is harmless; not closing at all is the
		// one path here that leaks a handle.
		t.Cleanup(func() { _ = first.Close() })
		if _, err := first.Libraries().Sync(t.Context(), []library.Library{
			{Name: "Filme", Type: library.TypeMovie, Path: "/media/filme"},
		}); err != nil {
			t.Fatalf("seeding a library root: %v", err)
		}
		if err := first.Close(); err != nil {
			t.Fatalf("closing the first handle: %v", err)
		}

		before := appliedVersions(t, path)

		second, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("the second Open() = %v, want nil — every restart takes this path", err)
		}
		defer second.Close()

		// Re-applying a migration on the second start would rewrite the schema
		// under the data, and the recorded timestamps are what would show it.
		if after := appliedVersions(t, path); len(after) != len(before) ||
			(len(before) > 0 && after[0] != before[0]) {
			t.Errorf("schema_migration went from %v to %v across a restart", before, after)
		}

		roots, err := second.Libraries().List(t.Context())
		if err != nil {
			t.Fatalf("listing library roots after the restart: %v", err)
		}
		if len(roots) != 1 || roots[0].Path != "/media/filme" {
			t.Errorf("after the restart the index holds %v, want the root the first process wrote", roots)
		}
	})

	t.Run("Close is safe to call twice", func(t *testing.T) {
		// Attributes checked: the error returned by each Close.
		t.Parallel()

		// cmd/mediaserver closes the index from a deferred function, and a test or
		// a future error path may close it earlier. A second Close must not be a
		// reason for the process to report a failure on the way out.
		db, err := storage.Open(t.Context(), storage.Options{Path: indexPath(t), Logger: discardLogger()})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		if err := db.Close(); err != nil {
			t.Errorf("the first Close() = %v, want nil", err)
		}
		if err := db.Close(); err != nil {
			t.Errorf("the second Close() = %v, want nil", err)
		}
	})

	t.Run("Open refuses to run without what it needs", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			opts storage.Options
			want string
		}{
			{
				name: "no logger, which would silence the migration record",
				opts: storage.Options{Path: "unused.db"},
				want: "logger",
			},
			{
				name: "no path, which would otherwise open something relative to the working directory",
				opts: storage.Options{Logger: discardLogger()},
				want: "path",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error and its message, and that no
				// handle came back with it.
				t.Parallel()

				db, err := storage.Open(t.Context(), tc.opts)
				if err == nil {
					db.Close()
					t.Fatal("Open() = nil, want an error")
				}
				if db != nil {
					t.Error("Open() returned a handle alongside the error")
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("Open() = %v, want the message to mention %q", err, tc.want)
				}
			})
		}
	})

	t.Run("a data directory that cannot be created is reported", func(t *testing.T) {
		// Attributes checked: that Open returns an error unwrapping to a permission
		// failure, and that it returns no handle.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can write into a directory with no write bit")
		}

		// The realistic version of this is a data directory on a volume the add-on
		// was not given write access to. Refusing to start beats starting with an
		// index nothing can be written to.
		parent := filepath.Join(t.TempDir(), "read-only")
		if err := os.Mkdir(parent, 0o500); err != nil {
			t.Fatalf("staging a read-only directory: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up whatever the
			// scenario did inside it.
			_ = os.Chmod(parent, 0o700)
		})

		db, err := storage.Open(t.Context(), storage.Options{
			Path:   filepath.Join(parent, "data", "index.db"),
			Logger: discardLogger(),
		})
		if err == nil {
			db.Close()
			t.Fatal("Open() = nil, want the unwritable data directory reported")
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("Open() = %v, want an error that unwraps to fs.ErrPermission", err)
		}
	})

	t.Run("the reader pool bound tolerates zero and negative values", func(t *testing.T) {
		t.Parallel()

		for _, maxReaders := range []int{0, -1, 1} {
			t.Run(readersName(maxReaders), func(t *testing.T) {
				// Attributes checked: that Open succeeds, and that several concurrent
				// reads all answer.
				t.Parallel()

				db, err := storage.Open(t.Context(), storage.Options{
					Path:       indexPath(t),
					Logger:     discardLogger(),
					MaxReaders: maxReaders,
				})
				if err != nil {
					t.Fatalf("Open() with MaxReaders %d = %v, want nil", maxReaders, err)
				}
				defer db.Close()

				// A bound of zero or less has to select the default rather than a
				// pool that can never hand out a connection — which would not fail at
				// Open, only on the first read.
				var wg sync.WaitGroup
				errs := make(chan error, 8)
				for range 8 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						if _, err := db.Users().Household(t.Context()); err != nil {
							errs <- err
						}
					}()
				}
				wg.Wait()
				close(errs)
				for err := range errs {
					t.Errorf("a concurrent read failed: %v", err)
				}
			})
		}
	})
}

// readersName renders a MaxReaders value as a subtest name that says what the
// value means rather than repeating the number.
func readersName(maxReaders int) string {
	switch {
	case maxReaders == 0:
		return "zero selects the default"
	case maxReaders < 0:
		return "a negative bound selects the default"
	default:
		return "a single reader is honoured"
	}
}

// TestCloseUnlinksCompanions covers what Close leaves on disk. See scenario 41
// in the file header.
//
// Untagged, unlike most of what asserts on these two names: it stages no mode,
// no link and no named pipe, so none of the reasons the other files carry a
// build constraint apply here.
func TestCloseUnlinksCompanions(t *testing.T) {
	// Attributes checked: how many of the two companions existed while the handle
	// was open, that neither exists afterwards, the error from Close, and the
	// library root read back through a second Open.
	t.Parallel()

	path := indexPath(t)
	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open() = %v, want nil", err)
	}
	// Registered before the seeding, which can Fatalf: the explicit Close below is
	// the one this scenario is about, but a seedRoot that ends the test would
	// otherwise leave both pools open while t.TempDir unlinks the files under them.
	t.Cleanup(func() { _ = db.Close() })
	seeded := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

	// Which of the two the driver has materialised by now is its business, and a
	// loop that tolerates both being absent asserts nothing at all — the same hole
	// scenario 10 closes from the other side with its examined count. One of them
	// has to have been there for "gone afterwards" to mean anything.
	companions := []string{path + "-wal", path + "-shm"}
	present := 0
	for _, companion := range companions {
		if _, err := os.Lstat(companion); err == nil {
			present++
		}
	}
	if present == 0 {
		t.Fatal("neither index.db-wal nor index.db-shm was there while the connection was open, so " +
			"the assertions below would pass against a driver that never created either")
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}

	// The claim itself. indexPaths says the two WAL companions live only while a
	// connection is open and are unlinked when the last one closes, and three
	// scenarios stage plants at these names on the strength of it — 18 puts
	// leftovers back by hand, 25 and 37 plant against a name they need absent. None
	// of them asserts it. A driver that stopped unlinking would surface there as
	// stagePipe failing EEXIST, which reports a staging fault rather than the
	// finding; here it reports the finding.
	for _, companion := range companions {
		if _, err := os.Lstat(companion); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("os.Lstat(%s) = %v, want it not to be there: the last connection closing is "+
				"what checkpoints the write-ahead log and unlinks both companions", companion, err)
		}
	}

	// And the pages went into the index rather than away with the log. Checkpointing
	// is the half of that sentence a missing file cannot show.
	second, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("the second Open() = %v, want nil", err)
	}
	defer second.Close()

	roots, err := second.Libraries().List(t.Context())
	if err != nil {
		t.Fatalf("listing the library roots = %v, want the index to answer", err)
	}
	if len(roots) != 1 || roots[0].ID != seeded.ID || roots[0].Name != seeded.Name {
		t.Errorf("the index holds %v, want the %q root seeded before the close: the checkpoint has "+
			"to land the pages in index.db, not lose them with the log it unlinked", roots, seeded.Name)
	}
}
