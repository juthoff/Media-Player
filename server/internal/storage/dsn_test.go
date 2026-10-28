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
//  2. the reader's DSN adds query_only, and the driver applies it after
//     journal_mode — checks: the same set plus query_only, that neither is
//     hoisted by the driver's busy_timeout rule, and that journal_mode sorts
//     ahead of it under the key the driver actually orders by
//  3. the driver honours the writer's DSN — checks: PRAGMA journal_mode,
//     foreign_keys, busy_timeout and synchronous read back from a connection
//     opened with it
//  4. the reader's connections cannot write — checks: PRAGMA query_only, and
//     the error from a CREATE TABLE issued on such a connection
//  5. the configured path survives the connection string — checks: the filename
//     parsed back out of the DSN, for each of the three characters that are
//     special to a URI, and for two controls that have to keep round-tripping
//  6. the driver opens the file the path names, with the pragmas intact —
//     checks, against a real directory staged per special character: that the
//     index is created at the path that was asked for, and that journal_mode
//     reads back as WAL. os.Stat is the oracle rather than a URI parser,
//     because SQLite's parser is the thing under test
//  7. whichever pool closes last is the one that checkpoints — checks: that the
//     write-ahead log and its shared-memory file survive the first close and go
//     on the second, for both orders, including the one where a query_only
//     connection is the last one open
//
// Out of scope:
//   - Whether foreign keys are enforced end to end. That is asserted through
//     the repositories in repository_test.go, where a bogus parent has to come
//     back as ErrConflict; this file only pins the setting that makes it
//     possible.
//   - The pool bounds as configuration. One writer and four readers are policy
//     rather than behaviour, and a test asserting SetMaxOpenConns would only
//     restate the line that sets it. That every connection within those bounds
//     is already open when Open returns is behaviour, and seal_test.go pins it.
package storage

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// driverName is the name modernc.org/sqlite registers itself under, for the
// tests in this package that open a connection of their own through the
// registry. It differs from the cgo driver's "sqlite3", so a dependency that
// reintroduced cgo would fail to find it rather than silently working.
//
// Here and not in storage.go because Open no longer goes through the registry:
// its pools are built from sqlite.NewConnector, in connector.go.
const driverName = "sqlite"

// pragmasOf returns the `_pragma` values a DSN carries, in the order they appear
// in the query string.
//
// That order is not the order they are applied in, and nothing should assert on
// it as though it were: the driver sorts these values before running them. See
// driverSortKey, and scenario 2 for the property that does hold.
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

// pathOf returns the filename a DSN carries, decoded.
//
// url.Parse undoes the percent-encoding dsn applies, so this is the name SQLite
// is being asked to open rather than the escaped form it travels as.
func pathOf(t *testing.T, dataSource string) string {
	t.Helper()

	parsed, err := url.Parse(dataSource)
	if err != nil {
		t.Fatalf("parsing the DSN %q: %v", dataSource, err)
	}
	if parsed.Host != "" {
		t.Errorf("the DSN %q carries the authority %q: a path that renders as one is a path SQLite "+
			"refuses outright", dataSource, parsed.Host)
	}
	// Opaque and Path are alternatives, and a DSN built the old way fills the one
	// this function does not read. Without this the failure would be an empty
	// filename, which points at the parsing rather than at the construction that
	// actually regressed.
	if parsed.Opaque != "" {
		t.Fatalf("the DSN %q carries an opaque body %q rather than a path: url.URL writes Opaque "+
			"verbatim, so nothing in it is escaped", dataSource, parsed.Opaque)
	}
	return parsed.Path
}

// driverSortKey is the key modernc.org/sqlite orders the `_pragma` values by
// before applying them: the value trimmed and lowercased.
//
// Duplicated from the driver rather than imported, because it is unexported
// there. That makes this a copy that can go stale, which is the trade — the
// alternative is asserting nothing about application order at all, which is what
// scenario 2 used to do. The rest of the rule, that a busy_timeout prefix is
// hoisted ahead of everything, is asserted in the scenario rather than
// reimplemented here: one comparison is worth mirroring, a sort is not.
func driverSortKey(pragma string) string {
	return strings.TrimSpace(strings.ToLower(pragma))
}

// onlyWithPrefix returns the single `_pragma` value whose name is prefix,
// failing the test if there is not exactly one.
//
// By prefix rather than by whole value so that a scenario asserting where a
// pragma is applied does not also have to know what it is set to — and so that
// changing journal_mode(WAL) to journal_mode(wal) does not silently stop
// matching, leaving the ordering unasserted.
func onlyWithPrefix(t *testing.T, pragmas []string, prefix string) string {
	t.Helper()

	var found []string
	for _, p := range pragmas {
		if strings.HasPrefix(driverSortKey(p), prefix) {
			found = append(found, p)
		}
	}
	if len(found) != 1 {
		t.Fatalf("the DSN carries %d values named %s among %v, want exactly one", len(found), prefix, pragmas)
	}
	return found[0]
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

	t.Run("the reader's connection string adds query_only, applied after journal_mode", func(t *testing.T) {
		// Attributes checked: the presence of query_only among the _pragma values,
		// that neither it nor journal_mode is hoisted by the driver's busy_timeout
		// rule, and that journal_mode sorts ahead of it under the driver's key.
		t.Parallel()

		got := pragmasOf(t, dsn("/var/lib/mediaplayer/index.db", true))

		journal := onlyWithPrefix(t, got, "journal_mode")
		readOnly := onlyWithPrefix(t, got, "query_only")

		// Setting a journal mode is itself a write, so a connection made read-only
		// first could not apply it. What used to be asserted here was the order
		// these two appear in the DSN, which decides nothing: the driver sorts the
		// values before it runs them, so appending query_only last does not make it
		// run last, and the assertion stayed green whatever order the driver then
		// chose. The two halves below are the sort rule itself, and between them
		// they are what actually holds the ordering up.
		//
		// The hoist first. A value whose name begins busy_timeout jumps the queue
		// whatever else is in the list, so a pragma renamed into that prefix would
		// reverse the pair without touching either of these lines.
		for _, v := range []string{journal, readOnly} {
			if strings.HasPrefix(driverSortKey(v), "busy_timeout") {
				t.Errorf("dsn(..., true) carries %q, which the driver hoists to the front of the "+
					"pragma list: the order between journal_mode and query_only is then no longer "+
					"the alphabetical one this scenario relies on", v)
			}
		}

		// Then the alphabet, which is the whole of the rest of the rule. This is a
		// coincidence that happens to be true rather than something the DSN builder
		// arranges — storage.go says so — and it is why it is asserted here rather
		// than assumed there.
		if driverSortKey(readOnly) < driverSortKey(journal) {
			t.Errorf("the driver applies %q before %q: it sorts the _pragma values case-"+
				"insensitively, and under that key these two are the wrong way round. Setting a "+
				"journal mode is a write, so a connection already made read-only cannot apply it",
				readOnly, journal)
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

// TestDSNPath covers the filename half of the connection string, which is
// separate from the pragmas and was for a long time asserted by nothing at all.
// See scenarios 5 and 6 in the file header.
func TestDSNPath(t *testing.T) {
	t.Parallel()

	t.Run("the configured path survives the connection string", func(t *testing.T) {
		// Attributes checked: the filename parsed back out of the DSN, one row per
		// character that means something to a URI.
		t.Parallel()

		// Each row is a character with its own way of going wrong rather than a
		// different spelling of the same one: ? ends the filename and starts a
		// query, # ends it and starts a fragment, and % introduces an escape that
		// decodes to something else entirely. The plain row is what says the
		// escaping costs nothing when there is nothing to escape.
		tests := []struct {
			name string
			path string
			why  string
		}{
			{
				name: "plain",
				path: "/var/lib/mediaplayer/index.db",
				why:  "the ordinary case, which has to render exactly as it did before any escaping was added",
			},
			{
				name: "question-mark",
				path: "/var/lib/what?now/index.db",
				why:  "the driver splits the DSN at the first ?, so an unescaped one truncates the filename and turns the rest of the path into query text",
			},
			{
				name: "hash",
				path: "/var/lib/tag#1/index.db",
				why:  "# starts a URI fragment, which SQLite discards along with everything after it",
			},
			{
				name: "percent",
				path: "/var/lib/100%discount/index.db",
				why:  "a bare % introduces an escape sequence, so the name that reaches the filesystem is not the one that was configured",
			},
			{
				name: "space-and-non-ascii",
				path: "/Volumes/Filme Über/index.db",
				why:  "a control, not a hazard: a space and a non-ASCII name round-trip under either construction, and this row is here to say the escaping does not break an ordinary mount name on the household's NAS",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				if got := pathOf(t, dsn(tt.path, false)); got != tt.path {
					t.Errorf("dsn(%q) names %q, want %q — %s", tt.path, got, tt.path, tt.why)
				}
			})
		}
	})

	t.Run("the driver opens the file the path names, with the pragmas intact", func(t *testing.T) {
		// Attributes checked, per row: that the index is created at the path that
		// was asked for, and that journal_mode reads back as WAL.
		t.Parallel()

		// A real directory per row, and os.Stat as the oracle. Scenario 5 asks
		// net/url whether net/url agrees with itself, which is worth having and is
		// not evidence about the component that has to undo the escaping: SQLite's
		// own URI parser is the only thing that decodes %XX before open(2), and it
		// is a different implementation with its own rules — it strips a # fragment
		// itself, which nothing on the Go side does. So the two characters whose
		// handling lives entirely inside SQLite are exactly the two a round-trip
		// test would never exercise.
		tests := []struct {
			name string
			dir  string
			why  string
		}{
			{
				name: "question-mark",
				dir:  "what?now",
				why:  "the only one that costs both things at once: SQLite ends the filename here, and the driver's own split at the same ? swallows the first _pragma value, which is journal_mode",
			},
			{
				name: "hash",
				dir:  "tag#1",
				why:  "SQLite strips a fragment before it opens anything, and nothing on the Go side would have noticed",
			},
			{
				name: "percent",
				dir:  "100%discount",
				why:  "a control end to end rather than a hazard: %di is not a valid escape, so SQLite leaves it alone even unescaped, and this row is here to say the escaping does not break the common case. The literal-escape row below is the half that bites",
			},
			{
				name: "literal-escape",
				dir:  "%2Fnot-a-slash",
				why:  "a directory whose name really is those four characters: escaping has to render %252F so SQLite decodes back to %2F, and not to the separator it would otherwise become",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				dir := filepath.Join(t.TempDir(), tt.dir)
				if err := os.MkdirAll(dir, 0o750); err != nil {
					t.Fatalf("staging %s: %v", tt.dir, err)
				}
				path := filepath.Join(dir, "index.db")

				db := openWith(t, dsn(path, false))
				if _, err := db.ExecContext(t.Context(), `CREATE TABLE probe (id INTEGER PRIMARY KEY)`); err != nil {
					t.Fatalf("creating a table through the writer's DSN: %v", err)
				}

				if _, err := os.Stat(path); err != nil {
					t.Errorf("os.Stat(%s) = %v, want the index at the path the DSN named — %s",
						path, err, tt.why)
				}

				var mode string
				if err := db.QueryRowContext(t.Context(), `PRAGMA journal_mode`).Scan(&mode); err != nil {
					t.Fatalf("reading journal_mode back: %v", err)
				}
				if mode != "wal" {
					t.Errorf("journal_mode is %q, want \"wal\": a mangled query swallows the first "+
						"_pragma value, and journal_mode is the one appended first", mode)
				}
			})
		}
	})
}

// TestCloseCheckpointsOnTheLastConnection covers which of the two pools does the
// checkpointing, which DB.Close's doc comment rests on. See scenario 7 in the
// file header.
//
// Here rather than beside DB.Close, because the pools are unexported and the
// question is about closing them in an order DB.Close does not offer. Opening
// two of them through dsn is what makes the order a parameter.
func TestCloseCheckpointsOnTheLastConnection(t *testing.T) {
	t.Parallel()

	t.Run("whichever pool closes last is the one that checkpoints", func(t *testing.T) {
		// Attributes checked, per order: that both companions are there while both
		// pools are open, that they survive the first close, and that they are gone
		// after the second.
		t.Parallel()

		// Both orders, because the claim being pinned is that neither is required.
		// The reader-last row is the one that earns the scenario: it is a query_only
		// connection, and query_only is easy to read as "this connection cannot
		// write, so it cannot checkpoint either". It bounds what may be executed on
		// the connection, not what SQLite does closing it.
		tests := []struct {
			name        string
			readerFirst bool
			why         string
		}{
			{
				name:        "reader-first",
				readerFirst: true,
				why:         "the order DB.Close uses today, so the writer is last",
			},
			{
				name:        "writer-first",
				readerFirst: false,
				why:         "the reverse, so a query_only connection is the last one open and has to checkpoint anyway",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				path := filepath.Join(t.TempDir(), "index.db")
				writer := openUnmanaged(t, dsn(path, false))
				if _, err := writer.ExecContext(t.Context(),
					`CREATE TABLE probe (id INTEGER PRIMARY KEY)`); err != nil {
					t.Fatalf("writing through the writer's DSN: %v", err)
				}
				reader := openUnmanaged(t, dsn(path, true))
				var n int
				if err := reader.QueryRowContext(t.Context(),
					`SELECT count(*) FROM probe`).Scan(&n); err != nil {
					t.Fatalf("reading through the reader's DSN: %v", err)
				}

				first, second := reader, writer
				if !tt.readerFirst {
					first, second = writer, reader
				}

				assertCompanions(t, path, true, "both pools are open")
				if err := first.Close(); err != nil {
					t.Fatalf("closing the first pool: %v", err)
				}
				assertCompanions(t, path, true, "one pool is still open, so this is not the last connection — "+tt.why)
				if err := second.Close(); err != nil {
					t.Fatalf("closing the second pool: %v", err)
				}
				assertCompanions(t, path, false, "the last connection has gone — "+tt.why)
			})
		}
	})
}

// openUnmanaged opens a pool the caller closes itself.
//
// Not openWith, whose whole point is a t.Cleanup that closes for you: this
// scenario's subject is when the close happens, so it has to own it. The cleanup
// here is the belt for a path that ends early, and discards its error because by
// then the test is already failing for its own reason.
func openUnmanaged(t *testing.T, dataSource string) *sql.DB {
	t.Helper()

	db, err := sql.Open(driverName, dataSource)
	if err != nil {
		t.Fatalf("sql.Open(%q): %v", dataSource, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// assertCompanions checks whether the write-ahead log and its shared-memory file
// are both present or both absent, saying which state was expected and why.
func assertCompanions(t *testing.T, path string, want bool, why string) {
	t.Helper()

	for _, suffix := range []string{"-wal", "-shm"} {
		companion := path + suffix
		_, err := os.Lstat(companion)
		if got := err == nil; got != want {
			t.Errorf("%s present = %t, want %t: %s", filepath.Base(companion), got, want, why)
		}
	}
}
