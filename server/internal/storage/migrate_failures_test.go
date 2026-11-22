// Tests for the failure paths of internal/storage's migration runner: the ones
// that belong to a filesystem that will not answer, a schema_migration table
// that is not the one this build writes, and a transaction that will not
// commit.
//
// Placement note: this is in-package where migrate_test.go is external, and the
// split is by what each scenario can reach rather than by preference. Everything
// stated as "Migrate refuses X" is a claim about the exported runner and belongs
// outside; what is here is the three branches that have no route from outside at
// all — applyOne's BeginTx, its INSERT and its Commit each need the transaction
// staged in a way no fs.FS and no *sql.DB handed to Migrate can produce — plus
// the two of recordedMigrations that are cheaper to state directly than to reach
// through a runner doing four other things first. dsn and createSchemaMigration
// are unexported too, and both are needed to build a target with the pragmas
// production runs under.
//
// The databases are real files opened with the driver the server uses, for
// migrate_test.go's reason: what is under test is what SQLite does with a
// transaction around DDL, and a fake driver would confirm the fake. Where a
// scenario needs SQLite to be unable to answer, the state is staged in SQL —
// a table without the columns this build reads, a row holding NULL where it
// reads a string, a source that fails partway through being stepped — rather
// than by wrapping the driver.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  61. a migration directory that cannot be listed is reported — checks: the
//     error naming the listing step, that the reason survives in it, and that
//     nothing was applied
//  62. a migration that is listed and cannot be read is reported — checks: the
//     error naming the file and the reading step, that the reason survives in
//     it, and that nothing was recorded
//  63. an applied-migration table without the columns this build reads is
//     reported — checks: the error naming the reading step, that no migration
//     was applied behind it, and that the table it would have created does not
//     exist
//  64. an applied-migration row whose version is NULL is reported rather than
//     skipped — checks: the error naming the reading step and the column, and
//     that no partial map came back with it
//  65. a read that fails partway through the rows is reported rather than
//     truncated — checks: the error naming the reading step, and that the row
//     that was read successfully before it is not handed back as a complete
//     answer
//  66. applying one migration fails at each of its three steps — checks, per
//     step: the error naming that step and the migration, and the side effect
//     the transaction must have rolled back
//
// Out of scope:
//   - Everything migrate_test.go already covers: the name pattern, duplicate
//     numbers, a checksum that moved, an empty filesystem, a directory among the
//     files, a cancelled context, and a build whose set diverged. Those are all
//     reachable through the exported runner, and are asserted there.
//   - fs.ReadDir returning entries in an order Migrate then has to sort.
//     migrationNames sorts and says so; scenario 1 in migrate_test.go pins the
//     order against an fstest.MapFS, whose iteration order is deliberately not
//     the sorted one.
package storage

import (
	"database/sql"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// silentLogger is a logger that records nothing. Migrate requires one, and no
// scenario in this file is about what it says — the failures here all return
// before the "applied migration" record is reached.
func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// migrationDB opens an empty index with the pragmas the writer pool runs under,
// and closes it when the test ends.
//
// Through dsn rather than a bare file: URI, foreign_keys(on) is what makes
// scenario 66c possible at all — a deferred foreign key is the one way to make
// tx.Commit fail on a transaction whose statements all succeeded — and it is
// what production has, so a migration that commits here commits there.
//
// Closing twice is not an error for database/sql, so the cleanup is safe even
// for the scenario that closes the pool itself.
func migrationDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open(driverName, dsn(filepath.Join(t.TempDir(), "index.db"), false))
	if err != nil {
		t.Fatalf("opening the migration target: %v", err)
	}
	// One connection, matching the writer pool Migrate is given in production, so
	// that a statement waiting on a lock waits on the same single connection it
	// would there.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the migration target: %v", err)
		}
	})
	return db
}

// mustExec runs one statement against a target and fails the test if it does not
// take. It is staging rather than assertion: a scenario that could not set up its
// precondition has found nothing about the subject.
func mustExec(t *testing.T, db *sql.DB, statement string) {
	t.Helper()

	if _, err := db.ExecContext(t.Context(), statement); err != nil {
		t.Fatalf("staging %q: %v", statement, err)
	}
}

// unlistableFS is a migration filesystem whose every Open fails, so that
// fs.ReadDir cannot list it.
//
// It implements nothing but fs.FS on purpose. fs.ReadDir prefers a ReadDirFS and
// falls back to opening the name and asserting it is a directory, so declining
// the optimisation is what routes the listing through Open and into the error
// below. What it stands for in production is an embedded filesystem that is not
// there, which is a build fault rather than a deployment one — errNoMigrations
// covers the empty case, and this covers the unreadable one.
type unlistableFS struct{}

// Open refuses every name, with a reason a message can be matched on.
func (unlistableFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
}

// listedEntry is one fs.DirEntry naming a file that cannot be opened. It carries
// nothing but a name, because migrationNames reads nothing but the name and
// whether the entry is a directory.
type listedEntry struct {
	name string
}

// Name returns the filename the listing advertises.
func (e listedEntry) Name() string { return e.name }

// IsDir reports false: migrationNames skips directories, and this entry is meant
// to be taken for a migration.
func (e listedEntry) IsDir() bool { return false }

// Type returns the zero mode, which is what an ordinary file's type bits are.
func (e listedEntry) Type() fs.FileMode { return 0 }

// Info is never called by migrationNames, and answers with the same refusal the
// Open below does rather than with a nil FileInfo and a nil error.
func (e listedEntry) Info() (fs.FileInfo, error) {
	return nil, &fs.PathError{Op: "stat", Path: e.name, Err: fs.ErrPermission}
}

// unreadableFS is a migration filesystem that lists one well-named migration and
// refuses to open it.
//
// The pairing is the point: a set whose listing is fine and whose contents are
// not is what a truncated image or a filesystem going away mid-start looks like,
// and Migrate has to name the file rather than reporting an empty set. It
// implements ReadDirFS so the listing succeeds and deliberately not ReadFileFS,
// so fs.ReadFile falls back to Open and meets the refusal.
type unreadableFS struct {
	name string
}

// Open refuses the migration it just advertised.
func (f unreadableFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
}

// ReadDir advertises exactly one migration, correctly named so that the name
// pattern is not what stops the run.
func (f unreadableFS) ReadDir(string) ([]fs.DirEntry, error) {
	// A conversion, as staticcheck's S1016 asks: the two types hold the same
	// single name field, so a field added to either one stops this compiling.
	return []fs.DirEntry{listedEntry(f)}, nil
}

// TestMigrateFailures covers the migration runner's unreachable-from-outside
// failure paths. See the file header for the scenario list.
func TestMigrateFailures(t *testing.T) {
	t.Parallel()

	t.Run("a migration directory that cannot be listed is reported", func(t *testing.T) {
		// Attributes checked: the error naming the listing step, the reason inside it,
		// and the migrations Migrate reported as applied.
		t.Parallel()

		applied, err := Migrate(t.Context(), migrationDB(t), unlistableFS{}, silentLogger())

		if err == nil {
			t.Fatalf("Migrate() over a filesystem that cannot be listed = nil, want an error: a "+
				"build that cannot read its own schema must not start on an empty database and "+
				"report itself healthy; it applied %v", applied)
		}
		if want := "reading the migrations directory"; !strings.Contains(err.Error(), want) {
			t.Errorf("Migrate() = %v, want the message to carry %q: an empty set and an "+
				"unreadable one are different faults, and errNoMigrations covers the first",
				err, want)
		}
		if want := fs.ErrPermission.Error(); !strings.Contains(err.Error(), want) {
			t.Errorf("Migrate() = %v, want the underlying reason %q to survive the wrap", err, want)
		}
		if applied != nil {
			t.Errorf("Migrate() reported %v applied alongside %v, want none", applied, err)
		}
	})

	t.Run("a migration that is listed and cannot be read is reported", func(t *testing.T) {
		// Attributes checked: the error naming the file and the reading step, the reason
		// inside it, and the rows schema_migration holds afterwards.
		t.Parallel()

		const name = "0001_listed_but_unreadable.sql"
		db := migrationDB(t)

		applied, err := Migrate(t.Context(), db, unreadableFS{name: name}, silentLogger())

		if err == nil {
			t.Fatalf("Migrate() over a migration it cannot read = nil, want an error; it applied %v",
				applied)
		}
		if want := "reading migration " + name; !strings.Contains(err.Error(), want) {
			t.Errorf("Migrate() = %v, want the message to carry %q: the file is the whole of the "+
				"diagnosis, and a set that listed cleanly gives no other clue", err, want)
		}
		if want := fs.ErrPermission.Error(); !strings.Contains(err.Error(), want) {
			t.Errorf("Migrate() = %v, want the underlying reason %q to survive the wrap", err, want)
		}
		if applied != nil {
			t.Errorf("Migrate() reported %v applied alongside %v, want none", applied, err)
		}
		// The table Migrate creates before it reads anything is there; what must not be
		// there is a row claiming the unreadable migration ran.
		recorded, readErr := recordedMigrations(t.Context(), db)
		if readErr != nil {
			t.Fatalf("reading schema_migration back: %v", readErr)
		}
		if len(recorded) != 0 {
			t.Errorf("schema_migration holds %v afterwards, want nothing: a migration whose body "+
				"was never read cannot have been applied", recorded)
		}
	})

	t.Run("an applied-migration table without the columns this build reads is reported",
		func(t *testing.T) {
			// Attributes checked: the error naming the reading step, the migrations
			// reported as applied, and whether the pending migration's table exists.
			t.Parallel()

			// CREATE TABLE IF NOT EXISTS compares a name and never a shape, so a
			// schema_migration left by something other than this build passes the runner's
			// first statement and fails at the first read. That is the branch: Migrate has
			// to report the read rather than carry on with an empty set, which would apply
			// every migration a second time.
			db := migrationDB(t)
			mustExec(t, db, `CREATE TABLE schema_migration (version TEXT NOT NULL PRIMARY KEY) STRICT`)

			applied, err := Migrate(t.Context(), db, pendingMigration(), silentLogger())

			if err == nil {
				t.Fatalf("Migrate() over a schema_migration missing a column = nil, want an error: "+
					"treating an unreadable history as an empty one re-applies every migration over "+
					"live data; it applied %v", applied)
			}
			if want := "reading applied migrations"; !strings.Contains(err.Error(), want) {
				t.Errorf("Migrate() = %v, want the message to carry %q", err, want)
			}
			if applied != nil {
				t.Errorf("Migrate() reported %v applied alongside %v, want none", applied, err)
			}
			// The reconciliation happens before anything is applied, so the pending
			// migration's own table must not exist.
			var count int
			row := db.QueryRowContext(t.Context(),
				`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'pending'`)
			if scanErr := row.Scan(&count); scanErr != nil {
				t.Fatalf("looking for the pending migration's table: %v", scanErr)
			}
			if count != 0 {
				t.Errorf("the table 'pending' exists afterwards, want nothing applied: the history " +
					"is read before the first migration runs, precisely so that a build whose set " +
					"diverged writes nothing")
			}
		})

	t.Run("an applied-migration row whose version is NULL is reported rather than skipped",
		func(t *testing.T) {
			// Attributes checked: the error naming the reading step and the column, and the
			// map returned alongside it.
			t.Parallel()

			// A schema_migration this build did not write, holding a NULL where it reads a
			// string. The runner's own table is STRICT and NOT NULL, so this is a table
			// somebody else made — the same class of state as scenario 63 and a different
			// branch: there the query fails, here it succeeds and a row will not scan.
			db := migrationDB(t)
			mustExec(t, db, `CREATE TABLE schema_migration (version TEXT, checksum TEXT)`)
			mustExec(t, db, `INSERT INTO schema_migration (version, checksum) VALUES (NULL, 'aa')`)

			recorded, err := recordedMigrations(t.Context(), db)

			if err == nil {
				t.Fatalf("recordedMigrations() over a NULL version = nil, want an error: a row that "+
					"will not scan is history this build cannot read, and skipping it would let a "+
					"migration be applied twice; it returned %v", recorded)
			}
			if want := "reading applied migrations"; !strings.Contains(err.Error(), want) {
				t.Errorf("recordedMigrations() = %v, want the message to carry %q", err, want)
			}
			// The column, which database/sql names in the error it wraps. It is what tells
			// a scan failure from the query failure of scenario 63, which carries the same
			// prefix and is a different fault to go and look at.
			if want := "version"; !strings.Contains(err.Error(), want) {
				t.Errorf("recordedMigrations() = %v, want the message to name the %q column: the "+
					"step name alone does not tell this apart from a query that never ran", err, want)
			}
			if recorded != nil {
				t.Errorf("recordedMigrations() returned %v alongside %v, want no map", recorded, err)
			}
		})

	t.Run("a read that fails partway through the rows is reported rather than truncated",
		func(t *testing.T) {
			// Attributes checked: the error naming the reading step, and the map returned
			// alongside it after one row had already been scanned successfully.
			t.Parallel()

			// A view rather than a table, because what has to fail is the stepping and not
			// the preparing: a value SQLite computes per row, legal for the first and an
			// error for the second. abs() of the most negative integer is that value, and
			// it comes out of a table so the planner cannot fold it away.
			//
			// No ORDER BY, which is not an omission. A sort makes SQLite materialise the
			// whole result on the first step, and the driver takes that first step while
			// answering the query — so an ordered version of this view fails at
			// QueryContext, which is scenario 63's branch and not this one. Unordered, the
			// scan streams: the first step yields the good row, and the failure arrives at
			// the second, which is where rows.Err is the only thing that can report it.
			//
			// That is the branch rows.Err() exists for, and the only one where the runner
			// could plausibly hand back a short answer: the first row scanned, the loop
			// ended, and without the check a caller would be told the history is one
			// migration long.
			db := migrationDB(t)
			mustExec(t, db, `CREATE TABLE seed (n INTEGER NOT NULL)`)
			mustExec(t, db, `INSERT INTO seed (n) VALUES (1), (-9223372036854775807 - 1)`)
			mustExec(t, db, `CREATE VIEW schema_migration (version, checksum) AS
			                  SELECT '000' || rowid || '_readable.sql', abs(n) FROM seed`)

			recorded, err := recordedMigrations(t.Context(), db)

			if err == nil {
				t.Fatalf("recordedMigrations() over a read that fails partway = nil, want an "+
					"error; it returned %v", recorded)
			}
			if want := "reading applied migrations"; !strings.Contains(err.Error(), want) {
				t.Errorf("recordedMigrations() = %v, want the message to carry %q", err, want)
			}
			// The whole point of the branch. One row was read before the failure, and
			// handing it back would be a history that looks complete and is not.
			if recorded != nil {
				t.Errorf("recordedMigrations() returned %v alongside %v, want no map: a partial "+
					"read must not be presented as the set of applied migrations", recorded, err)
			}
		})

	t.Run("applying one migration fails at each of its three steps", func(t *testing.T) {
		// Attributes checked, per step: the error naming that step and the migration, and
		// the side effect the transaction must have rolled back.
		t.Parallel()

		const name = "0001_worked_example.sql"
		const checksum = "0f0f0f"

		t.Run("the transaction cannot be begun", func(t *testing.T) {
			// Attributes checked: the error naming the applying step and the migration, and
			// the pool's own reason inside it.
			t.Parallel()

			// A pool that has been closed, which is the one state that makes BeginTx fail
			// without the context being involved. There is no route to it through Migrate:
			// the runner's first statement is an Exec against the same pool, and a closed
			// one fails there instead.
			db := migrationDB(t)
			if err := db.Close(); err != nil {
				t.Fatalf("closing the target to stage a closed pool: %v", err)
			}

			err := applyOne(t.Context(), db, name, `CREATE TABLE unreachable (a TEXT)`, checksum)

			if err == nil {
				t.Fatalf("applyOne() against a closed pool = nil, want an error")
			}
			if want := "applying migration " + name; !strings.Contains(err.Error(), want) {
				t.Errorf("applyOne() = %v, want the message to carry %q", err, want)
			}
			if want := "closed"; !strings.Contains(err.Error(), want) {
				t.Errorf("applyOne() = %v, want the message to say the pool was %q", err, want)
			}
		})

		t.Run("the migration runs and cannot be recorded", func(t *testing.T) {
			// Attributes checked: the error naming the recording step and the migration, and
			// whether the table the body created survived.
			t.Parallel()

			// No schema_migration at all, which is applyOne called out of order rather than
			// a state Migrate can reach — the runner creates the table first. What it
			// stages is the half of the transaction that matters: the body succeeded, the
			// bookkeeping did not, and applied must not diverge from recorded.
			db := migrationDB(t)

			err := applyOne(t.Context(), db, name, `CREATE TABLE half_applied (a TEXT)`, checksum)

			if err == nil {
				t.Fatalf("applyOne() with nowhere to record the migration = nil, want an error")
			}
			if want := "recording migration " + name; !strings.Contains(err.Error(), want) {
				t.Errorf("applyOne() = %v, want the message to carry %q: applying and recording "+
					"are different failures, and only one of them means the schema moved", err, want)
			}
			// The side effect that is not there, which is the whole argument for sharing one
			// transaction: the CREATE TABLE succeeded and has to be gone, or the next start
			// would find a table no migration is recorded as having created.
			var count int
			row := db.QueryRowContext(t.Context(),
				`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'half_applied'`)
			if scanErr := row.Scan(&count); scanErr != nil {
				t.Fatalf("looking for the rolled-back table: %v", scanErr)
			}
			if count != 0 {
				t.Errorf("the table 'half_applied' exists afterwards, want it rolled back with the " +
					"row that could not be written: SQLite's DDL is transactional precisely so " +
					"that applied cannot diverge from recorded")
			}
		})

		t.Run("the migration runs, is recorded, and will not commit", func(t *testing.T) {
			// Attributes checked: the error naming the committing step and the migration, the
			// rows schema_migration holds afterwards, and whether the body's tables survived.
			t.Parallel()

			// A foreign key declared DEFERRABLE INITIALLY DEFERRED is checked at COMMIT and
			// nowhere earlier, so every statement in the body succeeds, the tracking row is
			// written, and the commit is what refuses. It is the only way to reach this
			// branch without taking the pool or the context away, and it needs
			// foreign_keys(on) — which is why migrationDB goes through dsn.
			db := migrationDB(t)
			mustExec(t, db, createSchemaMigration)

			body := `CREATE TABLE parent (id TEXT NOT NULL PRIMARY KEY) STRICT;
			         CREATE TABLE child (
			           id        TEXT NOT NULL PRIMARY KEY,
			           parent_id TEXT NOT NULL
			             REFERENCES parent (id) DEFERRABLE INITIALLY DEFERRED
			         ) STRICT;
			         INSERT INTO child (id, parent_id) VALUES ('c1', 'no-such-parent');`

			err := applyOne(t.Context(), db, name, body, checksum)

			if err == nil {
				t.Fatalf("applyOne() over a migration that will not commit = nil, want an error")
			}
			if want := "committing migration " + name; !strings.Contains(err.Error(), want) {
				t.Errorf("applyOne() = %v, want the message to carry %q: a body that ran and a "+
					"commit that refused are the same migration and different things to fix",
					err, want)
			}
			// Nothing survives, which is what the shared transaction buys: no tracking row,
			// and none of the tables the body created.
			recorded, readErr := recordedMigrations(t.Context(), db)
			if readErr != nil {
				t.Fatalf("reading schema_migration back: %v", readErr)
			}
			if len(recorded) != 0 {
				t.Errorf("schema_migration holds %v afterwards, want nothing: the INSERT succeeded "+
					"inside the transaction the commit then refused", recorded)
			}
			for _, table := range []string{"parent", "child"} {
				var count int
				row := db.QueryRowContext(t.Context(),
					`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table)
				if scanErr := row.Scan(&count); scanErr != nil {
					t.Fatalf("looking for the table %s: %v", table, scanErr)
				}
				if count != 0 {
					t.Errorf("the table %s exists afterwards, want it rolled back with the commit",
						table)
				}
			}
		})
	})
}

// pendingMigration is the one migration scenario 63 needs behind its broken
// history: correctly named, so the run reaches the history read rather than
// stopping at the name pattern, and creating a table whose absence afterwards is
// what says nothing was applied.
func pendingMigration() fs.FS {
	return fstest.MapFS{
		"0001_pending.sql": &fstest.MapFile{
			Data: []byte(`CREATE TABLE pending (id TEXT NOT NULL PRIMARY KEY) STRICT`),
		},
	}
}
