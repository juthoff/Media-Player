// Tests for the ways internal/storage.Open gives up, short of the three it
// refuses a boot over with a sentinel.
//
// The sentinels have files of their own — a planted link or pipe in
// linked_unix_test.go and nonregular_unix_test.go, a data directory that could
// not be narrowed in storage_unix_test.go and immutable_darwin_test.go. What is
// left, and what this file covers, is the ordinary faults: a path that cannot be
// resolved, a file at the index that is not a database, a start that was
// cancelled, and a migration step that refused. None of them carries a sentinel,
// so each is pinned by the step name Open wraps it in — which is the text
// cmd/mediaserver prints to stderr, and therefore text worth depending on.
//
// Two of them are staged by cancelling a context, and the second of those is the
// only interesting mechanism in the file. Open takes one context and uses it at
// three points that matter — the writer's first connection, the migration, and
// the reader's first connection — so cancelling before the call reaches only the
// first. Reaching the third needs the cancellation to happen *during* the call,
// and Options.Logger is the one thing Open holds that a test can put its own code
// behind: cancelOnMessage below is an slog.Handler that cancels when it sees the
// record Open emits after migrating. That is a seam this package already offers
// rather than one added for a test.
//
// Package storage_test: Open is the exported surface, and every scenario here is
// a claim about what a caller is handed, which is the assertion worth making from
// outside.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  56. a relative index path that cannot be resolved is reported — checks: the
//     error naming the resolution step, and that no handle came back with it.
//     Staged by removing the working directory, which is the only thing that
//     makes filepath.Abs fail
//  57. an ordinary file at the index that is not a database is reported —
//     checks: the error naming the opening step, that no handle came back with
//     it, and that the file's bytes are exactly as they were staged
//  58. a start cancelled before the first connection is reported — checks: that
//     the error unwraps to context.Canceled, that it names the opening step
//     rather than the reading one, that no handle came back, and that no index
//     file was created
//  59. an index recording a migration this build does not have refuses the start
//     — checks: the error naming every version the build lacks, that no handle
//     came back, that the row the other build wrote is still there, and that the
//     writer pool was closed rather than leaked
//  60. a start cancelled between migrating and opening the reader pool is
//     reported — checks: that the error unwraps to context.Canceled, that it
//     names the reading step and not the writing one, that no handle came back,
//     that the migration it had already applied is recorded, and that both pools
//     were closed
//  68. an index path under a working directory too deep to name is reported —
//     checks: the error naming the resolution step, that it names none of the
//     steps after it, and that no handle came back. It reaches the same branch as
//     scenario 56 by the route that survives darwin: 56 unlinks the working
//     directory, which Linux's getcwd notices and darwin's does not, while this
//     one makes the directory's own name longer than any getcwd buffer and then
//     seals the ancestor os.Getwd would otherwise walk back through
//  69. the driver this build pins leaves sql.Open nothing to fail on — checks:
//     the error sql.Open returns for a data source no driver here can have
//     validated, and whether the driver registered under that name implements
//     driver.DriverContext. It asserts the premise of the out-of-scope note
//     below rather than a branch of Open, so that a version bump which makes
//     those two branches reachable arrives as a red test
//
// Out of scope:
//   - sql.Open failing, for either pool: storage.go:304.16,306.3 for the writer
//     and storage.go:356.16,359.3 for the reader. Both are unreachable for as
//     long as the pinned modernc.org/sqlite has no OpenConnector, because without
//     driver.DriverContext database/sql's Open does nothing but look the driver
//     name up in a registry this package's own blank import has already
//     populated: it validates no data source, opens no file and takes no
//     connection, so there is no string that reaches an error there and no seam
//     to inject one without changing Open's signature. Scenario 69 reads that
//     premise back off the registered driver rather than out of its source, so
//     the note expires loudly instead of quietly.
//   - What Open does with a path that is planted or a directory that is open to
//     the machine. Those are the three sentinels, and they have four files of
//     their own; every scenario here stages a directory this process owns.
package storage_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/juthoff/Media-Player/server/internal/storage"
)

// notADatabase is what scenario 57 puts at the index path: enough bytes for
// SQLite to read a header out of, and none of them a header.
//
// Larger than the 100-byte header on purpose. A shorter file is a case SQLite
// treats differently — a zero-length one is simply a new empty database — and
// what this scenario is about is a file with content that is not a database,
// which is what a restored backup of the wrong thing looks like.
var notADatabase = []byte(strings.Repeat("this file is not a database\n", 128))

// storageDriverName is the name modernc.org/sqlite registers itself under, and
// the one storage.go's own driverName constant holds.
//
// Written out rather than exported across the package boundary, which is the
// trade tighten_immutable_darwin_test.go's ufImmutableFile records for a
// different value: this file is external, the constant is an internal detail,
// and exporting one so a single scenario can read it is the worse of the two.
// Nothing is lost by the duplication, because the name is the driver's and not
// this package's — a mismatch would mean storage.go had started opening a
// database through some other driver, which no scenario here could miss.
const storageDriverName = "sqlite"

// execDirect runs statements against an index file through a connection of the
// test's own, and closes it again before returning.
//
// Closing rather than leaving the handle open is the whole reason this is not
// openRaw: what it stages is the state Open is about to find, and a connection
// still holding the file would be a second thing for Open to contend with. It is
// how a scenario writes a row no repository in this package would ever produce —
// a migration from another build, a column with a value the schema forbids —
// which is the shape of most failure-mode staging in this package.
func execDirect(t *testing.T, path string, statements ...string) {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("opening %s to stage it: %v", path, err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the staging connection: %v", err)
		}
	}()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("staging %q: %v", statement, err)
		}
	}
}

// assertPoolsClosed checks that neither of SQLite's write-ahead log companions
// is left beside the index.
//
// It is how a scenario tells "Open closed the handle it had opened" from "Open
// returned and left a pool behind", without the package having to expose one.
// SQLite checkpoints and unlinks both names when the last connection to a
// database closes, so their absence is the observable form of that close — the
// lifecycle indexPaths documents and scenario 41 pins on its own.
func assertPoolsClosed(t *testing.T, path, why string) {
	t.Helper()

	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s%s is still there (stat: %v), want it gone: %s", path, suffix, err, why)
		}
	}
}

// cancelOnMessage is an slog.Handler that cancels a context the first time a
// record with a given message passes through it, then forwards the record.
//
// It is what lets scenario 60 reach a point inside Open that no argument can
// reach from outside: the window between the migration finishing and the reader
// pool taking its first connection. Open logs "applied schema migrations" in
// exactly that window, on any index with a pending migration — which a fresh one
// always has.
//
// WithAttrs and WithGroup are the embedded handler's, so a caller that derived a
// logger from this one would lose the cancellation. Open derives nothing; it
// calls InfoContext and WarnContext on the logger it was given, which is what
// makes the shortcut safe here and worth naming rather than leaving to be
// discovered.
type cancelOnMessage struct {
	slog.Handler
	// message is matched exactly. A prefix match would also fire on "applied
	// migration", which Migrate logs once per migration — before the window this
	// is aiming at rather than after it.
	message string
	// cancel is called at most usefully once; context.CancelFunc is documented to
	// be safe to call more than once, so no guard is needed.
	cancel context.CancelFunc
}

// Handle cancels when the awaited record arrives, and always forwards.
func (h *cancelOnMessage) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == h.message {
		h.cancel()
	}
	return h.Handler.Handle(ctx, record)
}

// TestOpenRefusesAnUnresolvablePath covers scenario 56, an index path Open
// cannot turn into an absolute one.
//
// A top-level test with no t.Parallel anywhere in it, which is not a style
// choice: it unlinks the process's working directory and seals its parent, and
// t.Chdir refuses to run in a parallel test for exactly that reason. Go runs
// every sequential top-level test to completion before releasing any parallel
// one, so nothing else in this package is running while that state is staged.
//
// It skips on darwin, and the skip is measured rather than assumed — see the
// staging check below. Scenario 68 covers the same branch by a route that
// survives there, so the skip costs no coverage on either platform; this one
// stays because it is the cheap staging, and because a getcwd that stops naming
// an unlinked directory is worth noticing on the platform CI runs.
func TestOpenRefusesAnUnresolvablePath(t *testing.T) {
	// Attributes checked: the error naming the resolution step, and the handle
	// returned alongside it.

	// filepath.Abs is pure string work on an absolute path and calls os.Getwd on a
	// relative one, so a relative Path is half the staging and a working directory
	// getcwd cannot name is the other half. Every deployment passes an absolute path
	// — cmd/mediaserver resolves --data-dir before it gets here — so this is a branch
	// reachable only by a caller using the package directly, which is precisely why
	// it should not answer with a nil error and a nil handle.
	root := t.TempDir()
	dir := filepath.Join(root, "working")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("staging the working directory: %v", err)
	}
	t.Chdir(dir)
	// Two routes, staged together because each closes a different one of getcwd's
	// steps: it names the working directory by walking up through .., which an
	// unlinked directory is no longer reachable through, and the walk needs search on
	// every ancestor on the way.
	if err := os.Remove(dir); err != nil {
		t.Skipf("removing the working directory %s: %v — this filesystem will not unlink a "+
			"directory that is in use", dir, err)
	}
	// Restored ahead of t.Chdir's own cleanup, which runs after this one because
	// cleanups are last-in-first-out, and ahead of t.TempDir's removal behind that.
	if err := os.Chmod(root, 0); err != nil {
		t.Fatalf("taking the search bit off the parent: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })

	// The staging read back, because on one of this repository's two development
	// platforms it does not take. Darwin's __getcwd answers out of the kernel's name
	// cache rather than by walking the tree, so it names an unlinked directory
	// happily, and a sealed parent does not stop it either — measured, both
	// separately and together, and it returned the path each time. Linux's getcwd
	// does walk, and answers ENOENT for the first and EACCES for the second.
	//
	// So this scenario covers storage.go's resolution failure on Linux, which is
	// where CI and the add-on run, and skips on darwin — the mirror image of what
	// scenario 67 does with the immutable flag, and stated here rather than behind a
	// build tag so that the reason is in front of whoever reads the skip.
	if _, err := os.Getwd(); err == nil {
		t.Skip("os.Getwd still names the working directory after it was unlinked and its parent " +
			"sealed, which is darwin's name-cache behaviour: there is no state left that makes " +
			"filepath.Abs fail on this platform, so the branch cannot be reached from here")
	}

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   "index.db",
		Logger: discardLogger(),
	})

	if err == nil {
		t.Fatalf("Open() with an unresolvable path = nil, want an error: a path that cannot be " +
			"made absolute is one this package cannot say anything about afterwards, including " +
			"which directory it was going to narrow")
	}
	if want := "resolving the index path"; !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want the message to carry %q: this error reaches stderr, and the "+
			"step it stopped at is the whole of the diagnosis", err, want)
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil", err)
		db.Close()
	}
}

// segmentLength is how long each level of scenario 68's working directory is.
// Comfortably under NAME_MAX, which is 255 on every filesystem this package is
// run on, so the depth rather than any single name is what does the work.
const segmentLength = 200

// unnameableLength is how long scenario 68's working directory has to get.
//
// Past PATH_MAX on both of this repository's platforms — 1024 on darwin, 4096 on
// Linux — because that is the buffer getcwd(2) is given and the whole of the
// staging is a path that will not fit in it. Written as one number rather than
// per-platform: the cost of overshooting is a few more mkdirs, and the cost of
// tracking two constants is a scenario that quietly stops staging anything on
// whichever platform the smaller one belongs to.
const unnameableLength = 5000

// TestOpenRefusesAPathUnderAnUnnameableDirectory covers scenario 68, the same
// branch scenario 56 reaches and by the route that works on both platforms.
//
// Sequential and without t.Parallel anywhere in it, for scenario 56's reason: it
// moves the process's working directory and seals a temporary root, and Go runs
// every sequential top-level test to completion before it releases a parallel
// one, so nothing else in this package is running while that state stands.
//
// Two things are staged, and each closes one of os.Getwd's two answers. The
// working directory is made longer than any getcwd buffer, which is what defeats
// the syscall — on darwin that is the one that answers out of the kernel's name
// cache, so it is the step scenario 56 has no equivalent for. Then the root above
// it is sealed, which is what defeats the fallback behind that syscall: os.Getwd
// answers ENAMETOOLONG by walking back up through .. and reading each parent's
// entries, and it would otherwise rebuild the long name by hand and succeed.
func TestOpenRefusesAPathUnderAnUnnameableDirectory(t *testing.T) {
	// Attributes checked: the error naming the resolution step, the steps after it
	// that must not be named, and the handle returned alongside it.

	base := t.TempDir()
	t.Chdir(base)

	// Built one level at a time, descending as it goes, rather than with a single
	// MkdirAll: the finished tree is deeper than PATH_MAX and every path-taking
	// syscall refuses an argument that long. A name resolved against the working
	// directory is bounded by the name and not by the depth, which is what keeps
	// each of these calls legal while the path they add up to is not.
	depth := 0
	for length := len(base); length < unnameableLength; length += 1 + segmentLength {
		name := strings.Repeat("d", segmentLength)
		if err := os.Mkdir(name, 0o700); err != nil {
			// Skipped rather than failed, as scenario 67 is: a test that cannot stage
			// its precondition has found nothing about the subject.
			t.Skipf("creating level %d of the working directory: %v — this filesystem will not "+
				"take a %d-character name, or will not nest this deep", depth+1, err, segmentLength)
		}
		if err := os.Chdir(name); err != nil {
			t.Skipf("descending into level %d of the working directory: %v", depth+1, err)
		}
		depth++
	}
	// Registered before the first assertion and after t.TempDir's own cleanup, so
	// that it runs first: cleanups are last-in-first-out, and RemoveAll cannot take
	// a tree it has no search bit on.
	if err := os.Chmod(base, 0); err != nil {
		t.Fatalf("sealing the root above the working directory: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(base, 0o700) })

	// The staging read back rather than assumed, as scenario 56 does it. The one
	// runner this cannot be staged on is a root one, where a mode of 0 stops
	// nothing and os.Getwd walks back up as usual.
	if _, err := os.Getwd(); err == nil {
		t.Skipf("os.Getwd still names a working directory %d levels down whose root this process "+
			"cannot open, which is what a runner with the privilege to ignore a mode of 0 does: "+
			"there is no state left here that makes filepath.Abs fail", depth)
	}

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   "index.db",
		Logger: discardLogger(),
	})

	if err == nil {
		t.Fatalf("Open() below a working directory that cannot be named = nil, want an error: a " +
			"relative path this package cannot make absolute is one it cannot say anything about " +
			"afterwards, including which directory it was going to narrow")
	}
	if want := "resolving the index path"; !strings.Contains(err.Error(), want) {
		t.Errorf("Open() = %v, want the message to carry %q: this error reaches stderr, and the "+
			"step it stopped at is the whole of the diagnosis", err, want)
	}
	// The steps that must not appear, which is the half that says the resolution is
	// where it gave up rather than somewhere further along that happens to mention
	// a path. MkdirAll and the first connection both sit after it, and neither has
	// anything to work with until the path is absolute.
	for _, later := range []string{"creating the data directory", "opening the index"} {
		if strings.Contains(err.Error(), later) {
			t.Errorf("Open() = %v, want the message not to carry %q: the resolution is the first "+
				"thing Open does, and a message naming a later step would mean it had gone on to "+
				"create or open something under a name it could not resolve", err, later)
		}
	}
	if db != nil {
		t.Errorf("Open() returned a handle alongside %v, want nil", err)
		db.Close()
	}
}

// TestOpenFailures covers the faults Open reports without a sentinel. See the
// file header for the scenario list.
func TestOpenFailures(t *testing.T) {
	t.Parallel()

	t.Run("the driver this build pins leaves sql.Open nothing to fail on", func(t *testing.T) {
		// Attributes checked: the error sql.Open returns for an empty data source, and
		// whether the driver registered under this package's name implements
		// driver.DriverContext.
		t.Parallel()

		// The one scenario in this file that stages nothing and asserts about no call
		// into this package. It is here because two of Open's branches — the writer's
		// sql.Open at storage.go:304 and the reader's at storage.go:356 — are covered
		// by nothing, and the reason they are covered by nothing is a property of the
		// driver rather than of this package. A note in the header saying so is worth
		// exactly as much as the day it was written on; this is the same claim in a
		// form that fails when it stops being true.
		//
		// The empty data source is what makes the property visible. database/sql calls
		// a driver at Open only when the driver is a DriverContext — that is the sole
		// interface with an error to return there — so a driver that could reject this
		// string would have to be one, and a driver that is not one cannot reject
		// anything at all.
		probe, err := sql.Open(storageDriverName, "")
		if err != nil {
			t.Fatalf("sql.Open(%q, \"\") = %v, want no error. The pinned driver has begun "+
				"validating a data source, which it can only do through driver.DriverContext — so "+
				"storage.go:304 and storage.go:356 are reachable now and the out-of-scope note in "+
				"this file's header has expired: write the two scenarios it was standing in for",
				storageDriverName, err)
		}
		t.Cleanup(func() {
			if err := probe.Close(); err != nil {
				t.Errorf("closing the probe handle: %v", err)
			}
		})

		if _, ok := probe.Driver().(driver.DriverContext); ok {
			t.Errorf("the driver registered as %q now implements driver.DriverContext, so "+
				"database/sql asks it to build a connector at sql.Open and it has an error to "+
				"answer with. storage.go:304 and storage.go:356 stopped being unreachable when "+
				"that happened: replace the out-of-scope note in this file's header with scenarios "+
				"that reach them", storageDriverName)
		}
	})

	t.Run("an ordinary file at the index that is not a database is reported", func(t *testing.T) {
		// Attributes checked: the error naming the opening step, the handle returned
		// alongside it, and the bytes of the staged file afterwards.
		t.Parallel()

		// A regular file, so refusePlantedIndex passes it through: what is in question
		// here is the driver's own verdict on the content, which arrives at the
		// writer's first connection rather than at sql.Open.
		path := indexPath(t)
		if err := os.WriteFile(path, notADatabase, 0o600); err != nil {
			t.Fatalf("staging a file that is not a database: %v", err)
		}

		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})

		if err == nil {
			t.Fatalf("Open() over a file that is not a database = nil, want an error")
		}
		if want := "opening the index"; !strings.Contains(err.Error(), want) {
			t.Errorf("Open() = %v, want the message to carry %q", err, want)
		}
		if db != nil {
			t.Errorf("Open() returned a handle alongside %v, want nil", err)
			db.Close()
		}
		// The side effect that matters is the one that must not have happened. Whatever
		// this file is — a restored backup of the wrong thing, a half-copied download —
		// a failed start has no business rewriting it, and an operator who fixes the
		// path needs it intact.
		after, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("reading the staged file back: %v", readErr)
		}
		if string(after) != string(notADatabase) {
			t.Errorf("the file at the index path is %d bytes afterwards, want the %d it was "+
				"staged with: a start that could not open the file must not have written to it",
				len(after), len(notADatabase))
		}
	})

	t.Run("a start cancelled before the first connection is reported", func(t *testing.T) {
		// Attributes checked: the error against context.Canceled, the step named in the
		// message, the handle returned alongside it, and whether an index file exists.
		t.Parallel()

		path := indexPath(t)

		db, err := storage.Open(cancelledContext(t), storage.Options{
			Path:   path,
			Logger: discardLogger(),
		})

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Open() under a cancelled context = %v, want it to unwrap to "+
				"context.Canceled: a shutdown racing a start has to be distinguishable from an "+
				"index that could not be opened", err)
		}
		// "opening the index" and not "opening the index for reading": the writer's
		// ping is the first use of the context, so a message naming the reader would
		// mean the cancellation was noticed several steps later than it was.
		if got, want := err.Error(), "opening the index for reading"; strings.Contains(got, want) {
			t.Errorf("Open() = %v, want the message not to carry %q — the writer pool is what "+
				"takes the first connection, so that is the step a cancellation stops at", err, want)
		}
		if want := "opening the index"; !strings.Contains(err.Error(), want) {
			t.Errorf("Open() = %v, want the message to carry %q", err, want)
		}
		if db != nil {
			t.Errorf("Open() returned a handle alongside %v, want nil", err)
			db.Close()
		}
		// database/sql checks the context before it takes a connection out of the pool,
		// and the driver only touches the file when it is asked for one — so a start
		// cancelled this early leaves nothing behind at all. The directory is another
		// matter: MkdirAll runs before any of this and is not undone.
		if _, statErr := os.Stat(path); !errors.Is(statErr, fs.ErrNotExist) {
			t.Errorf("%s exists after a cancelled start (stat: %v), want nothing there: the "+
				"cancellation is noticed before the driver is asked for a connection", path, statErr)
		}
	})

	t.Run("an index recording a migration this build does not have refuses the start",
		func(t *testing.T) {
			// Attributes checked: the version named in the error, the handle returned
			// alongside it, the rows schema_migration holds afterwards, and the write-ahead
			// log companions.
			t.Parallel()

			// A schema_migration table shaped exactly as this build creates it, holding a
			// version from a build that is not this one. That is the rollback case: an
			// older binary started against an index a newer one already migrated.
			const fromTheFuture = "9999_written_by_another_build.sql"
			path := indexPath(t)
			execDirect(t, path,
				`CREATE TABLE schema_migration (
				   version TEXT NOT NULL PRIMARY KEY,
				   checksum TEXT NOT NULL,
				   applied_at TEXT NOT NULL
				 ) STRICT`,
				`INSERT INTO schema_migration (version, checksum, applied_at)
				 VALUES ('`+fromTheFuture+`', 'whatever-that-build-hashed', '2026-01-01T00:00:00Z')`)

			db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})

			if err == nil {
				t.Fatalf("Open() over an index migrated by another build = nil, want an error")
			}
			if !strings.Contains(err.Error(), fromTheFuture) {
				t.Errorf("Open() = %v, want the message to name %q: an operator has to know which "+
					"build the index came from, and the fastest thing that makes this binary start "+
					"is deleting the index, which takes the watch progress with it", err, fromTheFuture)
			}
			if db != nil {
				t.Errorf("Open() returned a handle alongside %v, want nil", err)
				db.Close()
			}
			// Before anything else opens the file. The index is left in WAL mode, so any
			// connection this test takes to read the row back recreates both companions —
			// which would make the assertion below pass on a handle of the test's own and
			// prove nothing about Open's.
			assertPoolsClosed(t, path, "Open closes the writer pool on the migration failure, and a "+
				"write-ahead log left with nothing open to own it is the shape of a leaked handle")

			// The refusal must not have edited what it refused. The whole argument for
			// naming the version rather than repairing anything is that the other build's
			// row is the evidence.
			var recorded int
			row := openRaw(t, path).QueryRow(
				`SELECT count(*) FROM schema_migration WHERE version = ?`, fromTheFuture)
			if scanErr := row.Scan(&recorded); scanErr != nil {
				t.Fatalf("reading schema_migration back: %v", scanErr)
			}
			if recorded != 1 {
				t.Errorf("schema_migration holds %d rows for %s afterwards, want 1: the refusal "+
					"reports the divergence and repairs nothing", recorded, fromTheFuture)
			}
		})

	t.Run("a start cancelled between migrating and opening the reader pool is reported",
		func(t *testing.T) {
			// Attributes checked: the error against context.Canceled, the step named in the
			// message, the handle returned alongside it, the migrations recorded in the
			// file, and the write-ahead log companions.
			t.Parallel()

			// The cancellation is fired by the logger, from inside Open, when the record
			// that marks the end of migrating goes past. Nothing else in the call sequence
			// is observable from outside, and a timer would make the scenario a race.
			ctx, cancel := context.WithCancel(t.Context())
			logger := slog.New(&cancelOnMessage{
				Handler: slog.NewTextHandler(io.Discard, nil),
				message: "applied schema migrations",
				cancel:  cancel,
			})

			path := indexPath(t)
			db, err := storage.Open(ctx, storage.Options{Path: path, Logger: logger})

			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Open() cancelled after migrating = %v, want it to unwrap to "+
					"context.Canceled", err)
			}
			if want := "opening the index for reading"; !strings.Contains(err.Error(), want) {
				t.Errorf("Open() = %v, want the message to carry %q: the reader pool is opened "+
					"only after migrating, and an error naming the writer would mean the "+
					"cancellation was seen a step earlier than it was staged", err, want)
			}
			if db != nil {
				t.Errorf("Open() returned a handle alongside %v, want nil", err)
				db.Close()
			}
			// Before anything else opens the file, for scenario 59's reason: the index is
			// in WAL mode, so a connection of this test's own would recreate both
			// companions and the assertion would be about that connection.
			assertPoolsClosed(t, path, "the reader's failure closes both pools, and either one "+
				"left open would leave a write-ahead log behind with nothing to own it")

			// The migration did happen — that is what makes this the reader's failure and
			// not the writer's — so the index on disk is a migrated one that no caller was
			// ever handed.
			if got := appliedVersions(t, path); len(got) == 0 {
				t.Errorf("schema_migration is empty afterwards, want the migrations that ran " +
					"before the cancellation: the reader pool is opened after Migrate returns")
			}
		})
}
