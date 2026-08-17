// Tests for internal/storage.Migrate, the runner that applies the schema.
//
// Every scenario drives it against an fstest.MapFS rather than the embedded
// server/migrations tree. That is what Migrate takes an fs.FS for: the failure
// paths it exists to enforce — a misnamed file, two branches that both added an
// 0003, a migration edited after it ran, an index recording migrations the build
// does not have, one that fails halfway — can each be staged in three lines here,
// and none of them requires shipping broken SQL in the binary. The real embedded
// tree is exercised end to end by TestOpen, which is where "the schema this
// server actually ships applies cleanly" is asserted.
//
// The database is real: a file in a t.TempDir() opened with the same driver the
// server uses. Migrate's whole subject is what SQLite does with a transaction
// around DDL, and a mocked driver would only confirm the mock.
//
// Scenarios:
//  1. a fresh database applies everything, in order — checks: the Version of
//     each returned Applied and their order, the tables that now exist, and the
//     rows in schema_migration
//  2. a second run applies nothing — checks: the length of the returned slice,
//     and that the recorded applied_at timestamps did not move
//  3. a migration that depends on an earlier one is applied after it — checks:
//     the returned order, and the rows the dependent statements produced
//  4. a file that is not named NNNN_lowercase_description.sql is refused —
//     checks, per case: the error naming the file, and that nothing was applied
//  5. two migrations sharing a number are refused — checks: the error naming
//     both files, and that neither was applied
//  6. a migration edited after it ran is refused — checks: the error naming the
//     file, that it says to add a new migration instead, and that the second
//     migration behind it did not run
//  7. a migration that fails partway leaves no trace — checks: that the table
//     its first statement created does not exist, and that schema_migration has
//     no row for it
//  8. an empty filesystem is refused — checks: the error, which is the only
//     signal that a build shipped without its schema
//  9. directories are not mistaken for migrations — checks: that a directory
//     alongside the files is skipped rather than rejected by the name pattern
//  10. a cancelled context stops before anything is applied — checks: that the
//     error unwraps to context.Canceled, and that no migration ran
//  11. a migration recorded in the database but missing from the binary is
//     refused — checks: the error naming every version the build lacks rather
//     than the first, that it reports the mismatch without claiming a cause it
//     cannot tell apart, that the pending migration alongside it did not run,
//     and that the rows in schema_migration are left as the other build wrote
//     them
//
// Out of scope:
//   - The content of 0001_initial_schema.sql. Whether the shipped schema is the
//     right shape is asserted through the repositories in repository_test.go,
//     where a missing column or constraint surfaces as a failing write.
//   - Concurrent migration. Migrate runs on the writer pool before the server
//     binds a listener, so there is exactly one of it by construction.
package storage_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	_ "modernc.org/sqlite"

	"github.com/juthoff/Media-Player/server/internal/storage"
)

// migrationFS builds an in-memory migration set from filename/body pairs. The
// map is deliberately not ordered: the runner's promise is that it sorts.
func migrationFS(files map[string]string) fstest.MapFS {
	fsys := make(fstest.MapFS, len(files))
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

// migrationTarget opens an empty database for Migrate to run against, and
// closes it when the test ends. It is a bare *sql.DB rather than a storage.DB
// because Migrate takes the writer pool directly — which is what lets these
// scenarios drive it without going through Open.
func migrationTarget(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatalf("opening the target database: %v", err)
	}
	// One connection, matching the writer pool Migrate is given in production.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the target database: %v", err)
		}
	})
	return db
}

// tableExists reports whether the database has a table of that name. It is how
// a scenario tells "the migration's schema change survived" from "it was rolled
// back", without depending on what the statement inside it was.
func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()

	var count int
	err := db.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&count)
	if err != nil {
		t.Fatalf("looking for table %s: %v", name, err)
	}
	return count > 0
}

// recordedVersions reads the versions schema_migration holds, in sorted order.
// An error means the table itself is missing, which is a different failure and
// is reported as such.
func recordedVersions(t *testing.T, db *sql.DB) []string {
	t.Helper()

	rows, err := db.Query(`SELECT version FROM schema_migration ORDER BY version`)
	if err != nil {
		t.Fatalf("reading schema_migration: %v", err)
	}
	defer rows.Close()

	var versions []string
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			t.Fatalf("reading schema_migration: %v", err)
		}
		versions = append(versions, version)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading schema_migration: %v", err)
	}
	return versions
}

// versionsOf lists the Version of each Applied, so a scenario can compare the
// runner's report against what it expected without writing a loop each time.
func versionsOf(applied []storage.Applied) []string {
	versions := make([]string, 0, len(applied))
	for _, one := range applied {
		versions = append(versions, one.Version)
	}
	return versions
}

// TestMigrate checks the migration runner against in-memory migration sets. See
// the file header for the scenario list.
func TestMigrate(t *testing.T) {
	t.Parallel()

	t.Run("a fresh database applies everything, in order", func(t *testing.T) {
		// Attributes checked: the Version of each returned Applied and their order,
		// the tables that exist afterwards, and the rows in schema_migration.
		t.Parallel()

		db := migrationTarget(t)
		fsys := migrationFS(map[string]string{
			"0001_first.sql":  `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"0002_second.sql": `CREATE TABLE second (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})

		applied, err := storage.Migrate(t.Context(), db, fsys, discardLogger())
		if err != nil {
			t.Fatalf("Migrate() = %v, want nil", err)
		}

		want := []string{"0001_first.sql", "0002_second.sql"}
		if got := versionsOf(applied); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("Migrate() applied %v, want %v", got, want)
		}
		for _, table := range []string{"first", "second"} {
			if !tableExists(t, db, table) {
				t.Errorf("table %s does not exist after Migrate", table)
			}
		}
		if got := recordedVersions(t, db); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("schema_migration holds %v, want %v", got, want)
		}
		// A duration is reported so a slow migration on the Pi can be seen in the
		// log. Zero is legal for a fast one; a negative value would not be.
		for _, one := range applied {
			if one.Duration < 0 {
				t.Errorf("Applied{%s}.Duration = %v, want a non-negative duration", one.Version, one.Duration)
			}
		}
	})

	t.Run("a second run applies nothing", func(t *testing.T) {
		// Attributes checked: the length of the second run's returned slice, and
		// the applied_at timestamps before and after it.
		t.Parallel()

		// This is the path every restart after the first takes, and a runner that
		// re-applied its migrations would rewrite the schema under live data.
		db := migrationTarget(t)
		fsys := migrationFS(map[string]string{
			"0001_first.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})

		if _, err := storage.Migrate(t.Context(), db, fsys, discardLogger()); err != nil {
			t.Fatalf("the first Migrate() = %v, want nil", err)
		}
		var firstStamp string
		if err := db.QueryRow(`SELECT applied_at FROM schema_migration`).Scan(&firstStamp); err != nil {
			t.Fatalf("reading applied_at: %v", err)
		}

		applied, err := storage.Migrate(t.Context(), db, fsys, discardLogger())
		if err != nil {
			t.Fatalf("the second Migrate() = %v, want nil", err)
		}
		if len(applied) != 0 {
			t.Errorf("the second Migrate() applied %v, want nothing", versionsOf(applied))
		}

		var secondStamp string
		if err := db.QueryRow(`SELECT applied_at FROM schema_migration`).Scan(&secondStamp); err != nil {
			t.Fatalf("reading applied_at after the second run: %v", err)
		}
		if secondStamp != firstStamp {
			t.Errorf("applied_at moved from %q to %q; the migration ran again", firstStamp, secondStamp)
		}
	})

	t.Run("a migration that depends on an earlier one is applied after it", func(t *testing.T) {
		// Attributes checked: the returned order, and the rows the dependent
		// statements inserted.
		t.Parallel()

		// fs.ReadDir already returns entries sorted, so this does not catch a map's
		// iteration order — nothing could. What it pins is the promise: the second
		// and third migrations here cannot run before the first without failing, so
		// dropping the sort or walking the set some other way fails loudly rather
		// than working by luck on one filesystem and not another.
		db := migrationTarget(t)
		fsys := migrationFS(map[string]string{
			"0003_third.sql":  `INSERT INTO steps (step) VALUES ('third');`,
			"0001_first.sql":  `CREATE TABLE steps (step TEXT NOT NULL) STRICT;`,
			"0002_second.sql": `INSERT INTO steps (step) VALUES ('second');`,
		})

		applied, err := storage.Migrate(t.Context(), db, fsys, discardLogger())
		if err != nil {
			t.Fatalf("Migrate() = %v, want nil — an out-of-order run cannot insert into a "+
				"table that does not exist yet", err)
		}

		want := "0001_first.sql,0002_second.sql,0003_third.sql"
		if got := strings.Join(versionsOf(applied), ","); got != want {
			t.Errorf("Migrate() applied %s, want %s", got, want)
		}

		rows, err := db.Query(`SELECT step FROM steps ORDER BY rowid`)
		if err != nil {
			t.Fatalf("reading the steps table: %v", err)
		}
		defer rows.Close()
		var steps []string
		for rows.Next() {
			var step string
			if err := rows.Scan(&step); err != nil {
				t.Fatalf("reading the steps table: %v", err)
			}
			steps = append(steps, step)
		}
		if got := strings.Join(steps, ","); got != "second,third" {
			t.Errorf("the steps table holds %q, want %q", got, "second,third")
		}
	})

	t.Run("a file that is not named for a migration is refused", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// files is the whole staged set, including the well-formed migration
			// that must not be applied when a sibling is malformed.
			files map[string]string
			// want are substrings the error must carry.
			want []string
		}{
			{
				name: "an editor's backup left beside the original",
				files: map[string]string{
					"0001_first.sql":     `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
					"0001_first.sql.bak": `CREATE TABLE oops (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
				},
				want: []string{"0001_first.sql.bak"},
			},
			{
				name: "a hyphen where the convention has an underscore, which sorts differently",
				files: map[string]string{
					"0002-second.sql": `CREATE TABLE second (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
				},
				want: []string{"0002-second.sql", "NNNN_lowercase_description.sql"},
			},
			{
				name: "a number with too few digits, which sorts before 0010 and after 0009",
				files: map[string]string{
					"1_first.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
				},
				want: []string{"1_first.sql"},
			},
			{
				name: "an uppercase description",
				files: map[string]string{
					"0001_InitialSchema.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
				},
				want: []string{"0001_InitialSchema.sql"},
			},
			{
				name: "a file that is not SQL at all",
				files: map[string]string{
					"0001_first.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
					"README.md":      `Migrations live here.`,
				},
				want: []string{"README.md"},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error naming the offending file, and that
				// schema_migration is empty afterwards.
				t.Parallel()

				db := migrationTarget(t)

				applied, err := storage.Migrate(t.Context(), db, migrationFS(tc.files), discardLogger())
				if err == nil {
					t.Fatalf("Migrate() applied %v and returned nil; want the malformed name refused",
						versionsOf(applied))
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Migrate() = %v, want it to mention %q", err, want)
					}
				}
				// The set is checked before anything runs, so a bad name anywhere in
				// it stops the whole run rather than half of it.
				if got := recordedVersions(t, db); len(got) != 0 {
					t.Errorf("schema_migration holds %v, want nothing applied", got)
				}
			})
		}
	})

	t.Run("two migrations sharing a number are refused", func(t *testing.T) {
		// Attributes checked: the error naming both files, and that neither was
		// applied.
		t.Parallel()

		// Two branches each adding an 0003 is the realistic merge accident.
		// Filename order would resolve it silently, applying one and leaving the
		// other pending forever — on one machine, in one order, and differently on
		// the next.
		db := migrationTarget(t)
		fsys := migrationFS(map[string]string{
			"0001_first.sql":          `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"0002_add_thumbnails.sql": `CREATE TABLE thumbnails (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"0002_add_tokens.sql":     `CREATE TABLE tokens (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})

		applied, err := storage.Migrate(t.Context(), db, fsys, discardLogger())
		if err == nil {
			t.Fatalf("Migrate() applied %v and returned nil; want the shared number refused",
				versionsOf(applied))
		}
		for _, want := range []string{"0002_add_thumbnails.sql", "0002_add_tokens.sql", "renumber"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Migrate() = %v, want it to mention %q", err, want)
			}
		}
		if got := recordedVersions(t, db); len(got) != 0 {
			t.Errorf("schema_migration holds %v, want nothing applied", got)
		}
	})

	t.Run("a migration edited after it ran is refused", func(t *testing.T) {
		// Attributes checked: the error naming the changed file and the advice it
		// carries, and that the migration queued behind it did not run.
		t.Parallel()

		// The alternative is a database in a state no version of the code expects,
		// with no history to reconcile it against. The advice matters as much as
		// the refusal: the obvious workaround — delete the index and rescan — is
		// the one that destroys the watch progress a rescan cannot rebuild.
		db := migrationTarget(t)
		before := migrationFS(map[string]string{
			"0001_first.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})
		if _, err := storage.Migrate(t.Context(), db, before, discardLogger()); err != nil {
			t.Fatalf("the first Migrate() = %v, want nil", err)
		}

		after := migrationFS(map[string]string{
			"0001_first.sql":  `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY, extra TEXT) STRICT;`,
			"0002_second.sql": `CREATE TABLE second (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})
		applied, err := storage.Migrate(t.Context(), db, after, discardLogger())
		if err == nil {
			t.Fatalf("Migrate() applied %v and returned nil; want the edited migration refused",
				versionsOf(applied))
		}
		for _, want := range []string{"0001_first.sql", "has changed", "add a new migration"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Migrate() = %v, want it to mention %q", err, want)
			}
		}
		// The run stops at the changed file rather than skipping past it, so the
		// migration behind it stays pending.
		if tableExists(t, db, "second") {
			t.Error("the migration after the changed one was applied; the run must stop at the " +
				"first thing it cannot reconcile")
		}
	})

	t.Run("a migration that fails partway leaves no trace", func(t *testing.T) {
		// Attributes checked: the error naming the migration, the absence of the
		// table its first statement created, and the absence of its tracking row.
		t.Parallel()

		// Both halves of applying a migration share one transaction, and SQLite's
		// DDL is transactional — which together mean "applied" cannot diverge from
		// "recorded". This is the scenario that holds that true, and it is why the
		// migrations themselves never use CREATE TABLE IF NOT EXISTS: that would
		// make a half-applied migration look like a success on the next start.
		db := migrationTarget(t)
		fsys := migrationFS(map[string]string{
			"0001_first.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"0002_broken.sql": `
				CREATE TABLE half_applied (id TEXT NOT NULL PRIMARY KEY) STRICT;
				INSERT INTO no_such_table (id) VALUES ('x');`,
		})

		applied, err := storage.Migrate(t.Context(), db, fsys, discardLogger())
		if err == nil {
			t.Fatalf("Migrate() applied %v and returned nil; want the broken migration reported",
				versionsOf(applied))
		}
		if !strings.Contains(err.Error(), "0002_broken.sql") {
			t.Errorf("Migrate() = %v, want it to name the migration that failed", err)
		}

		if tableExists(t, db, "half_applied") {
			t.Error("the failed migration's first statement survived; its transaction did not roll back")
		}
		// The one before it committed on its own, which is what makes a fixed
		// migration re-runnable without redoing the whole schema.
		if !tableExists(t, db, "first") {
			t.Error("the migration before the broken one was rolled back too; each one commits " +
				"on its own")
		}
		if got := strings.Join(recordedVersions(t, db), ","); got != "0001_first.sql" {
			t.Errorf("schema_migration holds %q, want only the migration that succeeded", got)
		}
	})

	t.Run("an empty filesystem is refused", func(t *testing.T) {
		// Attributes checked: the returned error and its message.
		t.Parallel()

		// Every caller in this server passes the embedded filesystem, so an empty
		// one means a build shipped without its schema. Starting on an empty
		// database and reporting itself healthy is the failure mode this prevents.
		//
		// The sentinel behind it is unexported, so the message is all there is to
		// match on; nothing above this package branches on the condition, and the
		// day something does, the sentinel is what should be exported rather than
		// this assertion loosened.
		db := migrationTarget(t)

		_, err := storage.Migrate(t.Context(), db, migrationFS(nil), discardLogger())
		if err == nil {
			t.Fatal("Migrate() = nil for an empty filesystem, want a build without its schema refused")
		}
		if !strings.Contains(err.Error(), "no migrations") {
			t.Errorf("Migrate() = %v, want it to say that no migrations were found", err)
		}
	})

	t.Run("directories are not mistaken for migrations", func(t *testing.T) {
		// Attributes checked: the applied versions, and that a directory alongside
		// the files did not trip the name pattern.
		t.Parallel()

		db := migrationTarget(t)
		fsys := migrationFS(map[string]string{
			"0001_first.sql":       `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"archive/0000_old.sql": `CREATE TABLE old (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})

		applied, err := storage.Migrate(t.Context(), db, fsys, discardLogger())
		if err != nil {
			t.Fatalf("Migrate() = %v, want nil — a directory is skipped rather than named", err)
		}
		if got := strings.Join(versionsOf(applied), ","); got != "0001_first.sql" {
			t.Errorf("Migrate() applied %q, want only the file at the top level", got)
		}
		// Only the top level is read, so nothing nested is applied either.
		if tableExists(t, db, "old") {
			t.Error("a migration inside a subdirectory was applied; only the top level is read")
		}
	})

	t.Run("a cancelled context stops before anything is applied", func(t *testing.T) {
		// Attributes checked: that the error unwraps to context.Canceled, and that
		// no migration ran.
		t.Parallel()

		// Startup is cancellable: a container stopped while migrating must not
		// leave a half-migrated index behind.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		db := migrationTarget(t)
		fsys := migrationFS(map[string]string{
			"0001_first.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})

		_, err := storage.Migrate(ctx, db, fsys, discardLogger())
		if err == nil {
			t.Fatal("Migrate() = nil for a cancelled context, want the cancellation reported")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Migrate() = %v, want an error that unwraps to context.Canceled", err)
		}
		if tableExists(t, db, "first") {
			t.Error("a migration ran under a cancelled context")
		}
	})

	t.Run("a migration recorded in the database but missing from the binary is refused", func(t *testing.T) {
		// Attributes checked: the error naming both missing versions and how it
		// reports the mismatch, that the pending migration did not run, and the
		// rows in schema_migration afterwards.
		t.Parallel()

		// The mirror of the edited-migration case: there the file moved under the
		// index, here it is absent from the build entirely. The usual cause is a
		// rollback — an older binary started against an index a newer one already
		// migrated — and it is the quieter of the two, because every migration this
		// build does know about is recorded and its checksum matches, so without
		// the guard it starts cleanly and the disagreement surfaces later, inside a
		// request, against a column that is not there.
		//
		// Staged as the diverged branch rather than a plain rollback: the second
		// set carries a 0004 of its own, which is what makes the placement of the
		// check observable. A build that merely lagged would apply nothing either
		// way and the ordering would not show.
		db := migrationTarget(t)
		newer := migrationFS(map[string]string{
			"0001_first.sql":  `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"0002_second.sql": `CREATE TABLE second (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"0003_third.sql":  `CREATE TABLE third (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})
		if _, err := storage.Migrate(t.Context(), db, newer, discardLogger()); err != nil {
			t.Fatalf("the first Migrate() = %v, want nil", err)
		}

		// 0001 is byte-identical, so its checksum still matches and the checksum
		// check cannot be what refuses this run.
		older := migrationFS(map[string]string{
			"0001_first.sql": `CREATE TABLE first (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
			"0004_local.sql": `CREATE TABLE local (id TEXT NOT NULL PRIMARY KEY) STRICT;`,
		})
		applied, err := storage.Migrate(t.Context(), db, older, discardLogger())
		if err == nil {
			t.Fatalf("Migrate() applied %v and returned nil; want the unknown migrations refused",
				versionsOf(applied))
		}
		// Both versions, not just the first one found: naming the whole set is what
		// tells an operator which build the index came from. The message reports
		// what it observed rather than naming a cause — a rollback, a diverged
		// branch and a renamed file all reach here indistinguishable.
		for _, want := range []string{
			"0002_second.sql", "0003_third.sql", "does not have", "a different set"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Migrate() = %v, want it to mention %q", err, want)
			}
		}
		// The refusal comes before the apply loop, so this build's own migration
		// never touches a schema from a lineage it knows nothing about.
		if tableExists(t, db, "local") {
			t.Error("a pending migration was applied against an index from another build; the run " +
				"must stop before applying anything")
		}
		want := "0001_first.sql,0002_second.sql,0003_third.sql"
		if got := strings.Join(recordedVersions(t, db), ","); got != want {
			t.Errorf("schema_migration holds %q, want %q — the other build's history is left alone",
				got, want)
		}
	})
}
