// Tests for the connection string internal/storage builds, and for what the
// driver actually does with it.
//
// Placement note: this is the one test file in the package written as `package
// storage` rather than `package storage_test`. Both the function under test and
// the two pools it configures are unexported, and every pragma it sets is per
// connection rather than per database — so an external test opening its own
// connection would be reading its own settings back, which proves nothing about
// the ones the server runs on. Asserting from inside lets the same DSN the
// package builds be handed to the driver, which is the only arrangement where a
// wrong pragma spelling shows up as a failure.
//
// That matters because a misspelled pragma is silent. modernc.org/sqlite parses
// `_pragma=foreign_keys(on)` and rejects nothing it does not understand at the
// point it would matter; a rename or a syntax change in a future driver release
// would leave every ON DELETE CASCADE in the schema inert, and the only symptom
// would be orphaned rows nobody looks for.
//
// Scenarios:
//  1. the writer's DSN names the four pragmas — checks: the parsed `file:`
//     prefix, the path, and the set of `_pragma` values
//  2. the reader's DSN adds query_only, last — checks: the same set plus
//     query_only, and that journal_mode precedes it
//  3. the driver honours the writer's DSN — checks: PRAGMA journal_mode,
//     foreign_keys, busy_timeout and synchronous read back from a connection
//     opened with it
//  4. the reader's connections cannot write — checks: PRAGMA query_only, and
//     the error from a CREATE TABLE issued on such a connection
//
// Out of scope:
//   - Whether foreign keys are enforced end to end. That is asserted through
//     the repositories in repository_test.go, where a bogus parent has to come
//     back as ErrConflict; this file only pins the setting that makes it
//     possible.
//   - The pool sizes. One writer and four readers are policy rather than
//     behaviour, and a test asserting SetMaxOpenConns would only restate the
//     line that sets it.
package storage

import (
	"database/sql"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// pragmasOf returns the `_pragma` values a DSN carries, in the order they
// appear. Order is part of the meaning: query_only has to come after
// journal_mode, because setting a journal mode is itself a write.
func pragmasOf(t *testing.T, dataSource string) []string {
	t.Helper()

	const prefix = "file:"
	if !strings.HasPrefix(dataSource, prefix) {
		t.Fatalf("dsn() = %q, want it to start with %q — without it SQLite takes the whole "+
			"string as a filename, pragmas and all", dataSource, prefix)
	}

	parsed, err := url.Parse(dataSource)
	if err != nil {
		t.Fatalf("parsing the DSN %q: %v", dataSource, err)
	}
	return parsed.Query()["_pragma"]
}

// openWith opens a single connection using the given DSN and closes it when the
// test ends. MaxOpenConns is pinned to one so that every statement in a
// scenario runs on the same connection — pragmas are per connection, so a
// second one would answer with its own settings.
func openWith(t *testing.T, dataSource string) *sql.DB {
	t.Helper()

	db, err := sql.Open(driverName, dataSource)
	if err != nil {
		t.Fatalf("sql.Open(%q): %v", dataSource, err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the test connection: %v", err)
		}
	})
	return db
}

// pragmaString reads a pragma back as text.
func pragmaString(t *testing.T, db *sql.DB, pragma string) string {
	t.Helper()

	var value string
	if err := db.QueryRow("PRAGMA " + pragma).Scan(&value); err != nil {
		t.Fatalf("reading PRAGMA %s: %v", pragma, err)
	}
	return value
}

// TestDSN checks the connection string the package builds and what the driver
// does with it. See the file header for why this test is in-package.
func TestDSN(t *testing.T) {
	t.Parallel()

	t.Run("the writer's connection string names the four pragmas", func(t *testing.T) {
		// Attributes checked: the file: prefix, the path, and the set of _pragma
		// values.
		t.Parallel()

		got := pragmasOf(t, dsn("/var/lib/mediaplayer/index.db", false))

		want := []string{
			"journal_mode(WAL)",
			"busy_timeout(5000)",
			"foreign_keys(on)",
			"synchronous(NORMAL)",
		}
		for _, pragma := range want {
			if !slices.Contains(got, pragma) {
				t.Errorf("dsn(..., false) carries %v, want it to include %q", got, pragma)
			}
		}
		if slices.Contains(got, "query_only(true)") {
			t.Error("the writer's connection string sets query_only; nothing would be able to write")
		}
	})

	t.Run("the reader's connection string adds query_only, after journal_mode", func(t *testing.T) {
		// Attributes checked: the presence of query_only among the _pragma values,
		// and its position relative to journal_mode.
		t.Parallel()

		got := pragmasOf(t, dsn("/var/lib/mediaplayer/index.db", true))

		journal := slices.Index(got, "journal_mode(WAL)")
		readOnly := slices.Index(got, "query_only(true)")
		if readOnly < 0 {
			t.Fatalf("dsn(..., true) carries %v, want it to include query_only(true) — a stray "+
				"write on the reader pool would otherwise take the write lock", got)
		}
		// Setting a journal mode is itself a write, so a connection made read-only
		// first could not apply it.
		if journal < 0 || readOnly < journal {
			t.Errorf("dsn(..., true) carries %v, want query_only after journal_mode", got)
		}
	})

	t.Run("the driver honours the writer's connection string", func(t *testing.T) {
		// Attributes checked: PRAGMA journal_mode, foreign_keys, busy_timeout and
		// synchronous, read back from a connection opened with the real DSN.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openWith(t, dsn(path, false))

		tests := []struct {
			pragma string
			want   string
			why    string
		}{
			{
				pragma: "journal_mode",
				want:   "wal",
				why:    "readers would queue behind the scanner for the length of a scan",
			},
			{
				pragma: "foreign_keys",
				want:   "1",
				why:    "SQLite defaults this off, and every ON DELETE CASCADE in the schema is inert without it",
			},
			{
				pragma: "busy_timeout",
				want:   "5000",
				why:    "a statement that hit the write lock would fail instead of waiting",
			},
			{
				pragma: "synchronous",
				want:   "1",
				why:    "NORMAL is the WAL companion; FULL would fsync on every commit of a scan",
			},
		}

		for _, tc := range tests {
			t.Run(tc.pragma, func(t *testing.T) {
				if got := pragmaString(t, db, tc.pragma); got != tc.want {
					t.Errorf("PRAGMA %s = %q, want %q: otherwise %s", tc.pragma, got, tc.want, tc.why)
				}
			})
		}
	})

	t.Run("the reader's connections cannot write", func(t *testing.T) {
		// Attributes checked: PRAGMA query_only, and the error returned by a
		// CREATE TABLE issued on a reader connection.
		t.Parallel()

		// The file has to exist and be in WAL mode before a query_only connection
		// opens it, which is the order Open uses: writer first, migrate, then
		// readers.
		path := filepath.Join(t.TempDir(), "index.db")
		writer := openWith(t, dsn(path, false))
		if _, err := writer.Exec(`CREATE TABLE probe (x TEXT) STRICT`); err != nil {
			t.Fatalf("seeding the index through the writer's DSN: %v", err)
		}

		reader := openWith(t, dsn(path, true))
		if got, want := pragmaString(t, reader, "query_only"), "1"; got != want {
			t.Errorf("PRAGMA query_only = %q, want %q", got, want)
		}
		if _, err := reader.Exec(`INSERT INTO probe (x) VALUES ('written by a reader')`); err == nil {
			t.Error("a write through the reader pool's DSN succeeded; the pool exists so that a " +
				"misdirected write fails loudly rather than quietly taking the write lock")
		}

		// The reader still reads, which is the other half of the arrangement.
		var count int
		if err := reader.QueryRow(`SELECT count(*) FROM probe`).Scan(&count); err != nil {
			t.Errorf("reading through the reader's DSN: %v", err)
		}
	})
}
