// Tests for translate, the funnel every error leaving this package by a read or
// a write is routed through, and the only place the two sentinels a caller is
// allowed to match on are minted.
//
// Placement note: this file is `package storage` rather than `package
// storage_test`, joining several others in the package for the same reason,
// and it is in-package for withoutpath_test.go's reason sharpened by one
// degree. The subject is unexported, so nothing outside can name it — but more
// than that, the two decisions inside it are *unreachable* from the exported
// surface of a listing.
// doc.go says so and errors.go's own comment repeats it: none of a listing's
// three exits is ever sql.ErrNoRows, and a SELECT violates no constraint, so
// translate hands back whatever it was given at every one of them. The eleven
// list methods that now route all three exits through it therefore cannot tell a
// test whether the funnel is there at all. Reaching translate directly is the
// only way to assert what the funnel does when something does arrive at it.
//
// The numbering restarts at 1 rather than continuing catalog_failures_test.go's,
// for withoutpath_test.go's reason: that sequence belongs to what the
// repositories answer, and this subject is the helper underneath all of them
// rather than a step in it.
//
// What is worth testing in fifteen lines is that each of the three answers is
// the right *shape*, because the shapes differ deliberately and a caller depends
// on the difference:
//
//   - sql.ErrNoRows is *replaced* by a bare ErrNotFound. Bare because it is the
//     one sentinel a handler may render as it stands, and replaced because the
//     driver's "sql: no rows in result set" says nothing ErrNotFound does not.
//     Scenario 1 is the row that reddens if this ever starts wrapping.
//   - A constraint violation is *wrapped* around ErrConflict, keeping the
//     driver's own text so an operator with three roots configured can tell
//     which one collided. Scenario 3 is the row that reddens if this ever starts
//     replacing, and scenario 6 the one that reddens if the wrap stops finding
//     the sentinel through a caller's own context.
//   - Everything else comes back *by identity*. Scenarios 5 and 7 are the rows
//     that redden if translate ever grows a third mapping, and between them they
//     are every error shape a listing's three exits can actually produce.
//
// Every *sqlite.Error here is staged through a real database rather than
// constructed, and not by choice: sqlite.Error's msg and code fields are
// unexported and the package exports no constructor, so a driver error can only
// be obtained by provoking one. That turns out to be the stronger form anyway —
// scenario 4 asserts the extended codes SQLite actually emits on this driver at
// this version, so a row there is evidence about the mask rather than about a
// number the test made up.
//
// migrationDB and mustExec are reused from migrate_failures_test.go rather than
// copied under a name of this file's own: the first opens an empty index with
// the writer pool's pragmas — foreign_keys among them, which scenario 4's
// foreign-key row needs — and the second is staging that fails the test rather
// than the subject. Neither is specific to migration.
//
// Scenarios:
//  1. sql.ErrNoRows becomes a bare ErrNotFound — checks: the returned error
//     against ErrNotFound by identity, and that errors.Is against sql.ErrNoRows
//     no longer holds
//  2. a wrapped sql.ErrNoRows is still the bare ErrNotFound — checks: the
//     returned error against ErrNotFound by identity, and that the caller's own
//     sentence is gone from the rendered text
//  3. a constraint violation wraps ErrConflict around the driver's error —
//     checks: errors.Is against ErrConflict, that errors.As still recovers the
//     *sqlite.Error, and that the result is not ErrConflict by identity
//  4. every extended constraint code masks to the same answer — checks: the
//     extended code SQLite emitted, its low byte against SQLITE_CONSTRAINT, and
//     errors.Is against ErrConflict, for each of six distinct violations
//  5. a driver error that is not a constraint comes back untouched — checks: the
//     returned error by identity, and against both sentinels, for SQLITE_ERROR
//     and for SQLITE_MISMATCH, whose primary code is SQLITE_CONSTRAINT's
//     neighbour
//  6. a constraint error the caller has already named is found through the wrap
//     — checks: errors.Is against ErrConflict, and that the caller's own text
//     survives into the result
//  7. an error the package does not recognise comes back unchanged — checks: the
//     returned error by identity and against both sentinels, for parseTime's own
//     error and for a plain errors.New
//  8. nil is returned as nil — checks: the returned error against nil
//  9. translating twice wraps ErrConflict twice — checks: errors.Is still holds,
//     and that the sentinel's sentence is rendered twice rather than once
//
// Out of scope:
//   - A bare SQLITE_CONSTRAINT, code 19 with no extension. It cannot be
//     constructed — sqlite.Error's fields are unexported and the package exports
//     no constructor — and no statement this driver runs emits one: every
//     violation SQLite raises carries an extension, which is what scenario 4's
//     six rows are. The row would in any case be the weaker evidence about the
//     mask, since 19&0xff == 19 is trivially true while 2067&0xff == 19 is the
//     thing that could break.
//   - Whether each of the thirty-three exits in the eleven list methods calls
//     translate. Not observable: translate is a pass-through for every error a
//     read can produce, so a listing that dropped the call would pass every test
//     in this package. The compiler and review are what hold that, and this file
//     is what makes the funnel's own behaviour worth funnelling into.
//   - The wrapped result being safe to render. It is not — ErrConflict's comment
//     says so and the driver text scenario 3 asserts survives is exactly why.
//     What a handler does with it belongs to internal/api.
//   - withoutPath, the other helper in errors.go, which withoutpath_test.go
//     covers.
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// driverError runs statements against an empty index and returns the
// *sqlite.Error the last of them produced.
//
// Every statement but the last is staging and must succeed; the last must fail,
// because the value this returns is the whole point of calling it. Both
// refusals are fatal rather than an assertion, for mustExec's reason: a scenario
// that could not provoke the error it is about has found nothing.
//
// A real database rather than a constructed value because there is no other way
// — see the file header. The consequence worth knowing is that this returns the
// code *this* SQLite emits, so a row asserting one is a characterisation that
// will redden if a driver upgrade renumbers a violation, which is precisely the
// event translate's mask exists to survive.
func driverError(t *testing.T, statements ...string) *sqlite.Error {
	t.Helper()

	if len(statements) == 0 {
		t.Fatal("driverError needs at least one statement: the one expected to fail")
	}

	db := migrationDB(t)
	last := len(statements) - 1
	for _, statement := range statements[:last] {
		mustExec(t, db, statement)
	}

	if _, err := db.ExecContext(t.Context(), statements[last]); err != nil {
		var sqliteErr *sqlite.Error
		if !errors.As(err, &sqliteErr) {
			t.Fatalf("staging %q: the driver answered %T (%v), want a *sqlite.Error — this "+
				"helper's whole purpose is the driver's own error value, and translate's "+
				"second branch matches on nothing else", statements[last], err, err)
		}
		return sqliteErr
	}
	t.Fatalf("staging %q: it succeeded, and this scenario is about the error it was "+
		"expected to produce", statements[last])
	return nil
}

// TestTranslate covers each shape of error the package's three translation
// boundaries can hand the funnel. See the file header for the scenario list, for
// why this test is in-package, and for why every driver error here is provoked
// rather than built.
func TestTranslate(t *testing.T) {
	t.Parallel()

	t.Run("sql.ErrNoRows becomes a bare ErrNotFound", func(t *testing.T) {
		// Attributes checked: the returned error against ErrNotFound by identity, and
		// errors.Is against sql.ErrNoRows afterwards.
		t.Parallel()

		got := translate(sql.ErrNoRows)

		// Identity rather than errors.Is, which a wrapper around the sentinel would
		// also satisfy. ErrNotFound is documented as the one sentinel a handler may
		// render as it stands, and "storage: not found" is only the whole message if
		// nothing was wrapped around it.
		if got != ErrNotFound {
			t.Errorf("translate(sql.ErrNoRows) = %v, want ErrNotFound itself: this is the one "+
				"sentinel safe to render bare, and anything wrapped around it would reach a "+
				"client as part of the message", got)
		}
		if errors.Is(got, sql.ErrNoRows) {
			t.Errorf("translate(sql.ErrNoRows) = %v, want the driver's error not to survive: "+
				"this branch replaces rather than wraps, so that nothing above this package "+
				"has to import database/sql to tell a miss from a failure", got)
		}
	})

	t.Run("a wrapped sql.ErrNoRows is still the bare ErrNotFound", func(t *testing.T) {
		// Attributes checked: the returned error against ErrNotFound by identity, and
		// the caller's own sentence against the rendered text.
		t.Parallel()

		// No call site wraps a sql.ErrNoRows before translate — LibraryRepo.Get
		// translates the raw scan error and prefixes its own context afterwards,
		// and findRoot absorbs the one ErrNoRows that could otherwise reach a
		// wrap. This scenario stages the wrap-before shape anyway, to prove
		// errors.Is still finds sql.ErrNoRows through a caller's context in front
		// of it, and that the context is then discarded rather than kept.
		const prefixed = "reading a library root"
		got := translate(fmt.Errorf(prefixed+": %w", sql.ErrNoRows))

		if got != ErrNotFound {
			t.Errorf("translate(a wrapped sql.ErrNoRows) = %v, want ErrNotFound itself: the "+
				"branch matches with errors.Is, so a caller's context in front of the sentinel "+
				"must not stop it being found", got)
		}
		if strings.Contains(got.Error(), prefixed) {
			t.Errorf("translate(a wrapped sql.ErrNoRows) = %v, want the caller's own %q gone: "+
				"every caller prefixes its context again after this returns, and a message "+
				"carrying it twice is the shape errors.go's comment argues against", got, prefixed)
		}
	})

	t.Run("a constraint violation wraps ErrConflict around the driver's error",
		func(t *testing.T) {
			// Attributes checked: errors.Is against ErrConflict, errors.As recovering the
			// *sqlite.Error, and the result against ErrConflict by identity.
			t.Parallel()

			refused := driverError(t,
				`CREATE TABLE root (path TEXT NOT NULL UNIQUE)`,
				`INSERT INTO root (path) VALUES ('/media/filme')`,
				`INSERT INTO root (path) VALUES ('/media/filme')`)

			got := translate(refused)

			if !errors.Is(got, ErrConflict) {
				t.Fatalf("translate(a unique-index refusal) = %v, want ErrConflict: a constraint "+
					"the schema enforced is the one condition a caller answers differently from a "+
					"fault", got)
			}
			// The half that distinguishes wrapping from replacing. A %w-to-%v downgrade,
			// or a branch that returned the bare sentinel, would leave errors.Is above
			// satisfied and only this assertion red.
			var sqliteErr *sqlite.Error
			if !errors.As(got, &sqliteErr) {
				t.Errorf("errors.As(%v, &sqliteErr) = false, want the driver's own error still "+
					"live in the chain: its text names the table or column that collided, and "+
					"with three roots configured that is the whole of the diagnosis", got)
			}
			if got == ErrConflict {
				t.Errorf("translate(a unique-index refusal) = ErrConflict itself, want a wrap " +
					"around it: ErrConflict's own comment forbids matching by equality, and a " +
					"bare sentinel here would make the two indistinguishable")
			}
		})

	t.Run("every extended constraint code masks to the same answer", func(t *testing.T) {
		// Attributes checked: the extended code SQLite emitted, its low byte against
		// SQLITE_CONSTRAINT, and errors.Is against ErrConflict.
		t.Parallel()

		cases := []struct {
			name string
			// why says what this violation stands for in the real schema, so that a
			// failure names something more useful than a number.
			why string
			// stage is staging up to the last statement, which must be the one that
			// fails.
			stage []string
			// want is the extended code, asserted rather than derived: the mask is
			// what is under test, and a row that only checked the masked value would
			// pass whatever the driver emitted.
			want int
		}{
			{
				name: "a unique index refused",
				why:  "library_name_unique, which findRoot exists to keep Sync away from",
				stage: []string{
					`CREATE TABLE root (path TEXT NOT NULL UNIQUE)`,
					`INSERT INTO root (path) VALUES ('/media/filme')`,
					`INSERT INTO root (path) VALUES ('/media/filme')`,
				},
				want: sqlite3.SQLITE_CONSTRAINT_UNIQUE,
			},
			{
				name: "a foreign key with nothing behind it",
				why:  "a media_file written under a library_id no root carries",
				stage: []string{
					`CREATE TABLE parent (id TEXT NOT NULL PRIMARY KEY)`,
					`CREATE TABLE child (id TEXT NOT NULL PRIMARY KEY,
					   parent_id TEXT NOT NULL REFERENCES parent(id))`,
					`INSERT INTO child (id, parent_id) VALUES ('ch_1', 'absent')`,
				},
				want: sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY,
			},
			{
				name: "a check the value fails",
				why:  "a season number the schema requires to be positive",
				stage: []string{
					`CREATE TABLE season (number INTEGER NOT NULL CHECK (number >= 0))`,
					`INSERT INTO season (number) VALUES (-1)`,
				},
				want: sqlite3.SQLITE_CONSTRAINT_CHECK,
			},
			{
				name: "a NULL in a column declared NOT NULL",
				why:  "a title the scanner could not derive",
				stage: []string{
					`CREATE TABLE movie (title TEXT NOT NULL)`,
					`INSERT INTO movie (title) VALUES (NULL)`,
				},
				want: sqlite3.SQLITE_CONSTRAINT_NOTNULL,
			},
			{
				name: "a trigger that aborts",
				why: "the device the schema stops from being issued twice, and the shape " +
					"the failure suites stage a refusal with",
				stage: []string{
					`CREATE TABLE device (id TEXT NOT NULL)`,
					`CREATE TRIGGER refuse_the_device BEFORE INSERT ON device
					 BEGIN SELECT RAISE(ABORT, 'staged: the device cannot be inserted'); END`,
					`INSERT INTO device (id) VALUES ('dv_1')`,
				},
				want: sqlite3.SQLITE_CONSTRAINT_TRIGGER,
			},
			{
				name: "a value of the wrong type in a STRICT table",
				why:  "the whole schema is STRICT, so this is reachable on every table it has",
				stage: []string{
					`CREATE TABLE episode (number INTEGER NOT NULL) STRICT`,
					`INSERT INTO episode (number) VALUES ('not a number')`,
				},
				want: sqlite3.SQLITE_CONSTRAINT_DATATYPE,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the extended code, its low byte, and errors.Is
				// against ErrConflict.
				t.Parallel()

				refused := driverError(t, tc.stage...)

				if got := refused.Code(); got != tc.want {
					t.Fatalf("SQLite answered %s with code %d, want %d (%s): translate's mask is "+
						"written against the codes this driver emits, and a renumbering is the "+
						"event it has to be rechecked against", tc.name, got, tc.want, tc.why)
				}
				// The mask, stated on its own. Six different high bytes reaching one low
				// byte is the whole argument for masking rather than listing codes.
				if got := refused.Code() & 0xff; got != sqlite3.SQLITE_CONSTRAINT {
					t.Errorf("code %d masks to %d, want SQLITE_CONSTRAINT (%d)",
						refused.Code(), got, sqlite3.SQLITE_CONSTRAINT)
				}
				if got := translate(refused); !errors.Is(got, ErrConflict) {
					t.Errorf("translate(%s) = %v, want ErrConflict: %s, and a caller told this was "+
						"an unrecognised fault would report a condition in the library as a broken "+
						"index", tc.name, got, tc.why)
				}
			})
		}
	})

	t.Run("a driver error that is not a constraint comes back untouched", func(t *testing.T) {
		// Attributes checked: the returned error by identity, and against ErrConflict
		// and ErrNotFound.
		t.Parallel()

		cases := []struct {
			name string
			// why says what this driver error stands for, same role as the table above.
			why string
			// stage is staging up to the last statement, which must be the one that fails.
			stage []string
			// want is the primary result code, masked the same way translate's own
			// constraint check is, to prove the two arms of the mask disagree.
			want int
		}{
			{
				name: "a statement naming a table the schema no longer has",
				why: "what the failure suites' renamed-away table produces, and what a " +
					"listing's QueryContext hands the funnel",
				stage: []string{`SELECT 1 FROM no_such_table`},
				want:  sqlite3.SQLITE_ERROR,
			},
			{
				name: "a value the rowid cannot take",
				why: "SQLITE_MISMATCH is 20, SQLITE_CONSTRAINT's own neighbour, so this is " +
					"the row an off-by-one in the mask reddens",
				stage: []string{
					`CREATE TABLE root (id INTEGER PRIMARY KEY)`,
					`INSERT INTO root (id) VALUES ('not a number')`,
				},
				want: sqlite3.SQLITE_MISMATCH,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error by identity, and against both
				// sentinels.
				t.Parallel()

				failed := driverError(t, tc.stage...)
				if got := failed.Code(); got != tc.want {
					t.Fatalf("SQLite answered %s with code %d, want %d (%s)",
						tc.name, got, tc.want, tc.why)
				}

				got := translate(failed)

				// Identity, because "unchanged" is the claim. errors.Is would be
				// satisfied by a wrap, which is exactly the behaviour this row denies.
				if got != error(failed) {
					t.Errorf("translate(%s) = %v, want the same value back: %s", tc.name, got, tc.why)
				}
				if errors.Is(got, ErrConflict) {
					t.Errorf("translate(%s) = %v, want it not to answer ErrConflict: code %d "+
						"establishes nothing about a constraint, and a caller reading a conflict "+
						"would report a broken index as a condition in the library",
						tc.name, got, tc.want)
				}
				if errors.Is(got, ErrNotFound) {
					t.Errorf("translate(%s) = %v, want it not to answer ErrNotFound: this is the "+
						"answer that turns a failed listing into a silently empty page",
						tc.name, got)
				}
			})
		}
	})

	t.Run("a constraint error the caller has already named is found through the wrap",
		func(t *testing.T) {
			// Attributes checked: errors.Is against ErrConflict, and the caller's own
			// text against the rendered message.
			t.Parallel()

			// LibraryRepo.Sync's own wrap, spelled out. It is applied inside the
			// transaction, before writeTx hands the result to translate, so the sentinel
			// has to be found under a layer this package put there rather than beside it.
			const named = `library "Serien"`
			refused := driverError(t,
				`CREATE TABLE root (name TEXT NOT NULL UNIQUE)`,
				`INSERT INTO root (name) VALUES ('Serien')`,
				`INSERT INTO root (name) VALUES ('Serien')`)

			got := translate(fmt.Errorf(named+": %w", refused))

			if !errors.Is(got, ErrConflict) {
				t.Fatalf("translate(a named constraint refusal) = %v, want ErrConflict: the branch "+
					"matches with errors.As, which finds the driver's error at any depth", got)
			}
			if !strings.Contains(got.Error(), named) {
				t.Errorf("translate(a named constraint refusal) = %v, want the message to keep %q: "+
					"an operator with several roots configured has no other way of telling which "+
					"one collided, which is the reason this branch wraps rather than replaces",
					got, named)
			}
		})

	t.Run("an error the package does not recognise comes back unchanged", func(t *testing.T) {
		// Attributes checked: the returned error by identity, and against both
		// sentinels.
		t.Parallel()

		// parseTime's own error, not a stand-in for it. It is what eight of the eleven
		// list methods hand the funnel at their Scan exit, so this row is that exit's
		// pass-through stated once rather than eight times.
		_, parseErr := parseTime("not-a-timestamp")
		if parseErr == nil {
			t.Fatal("parseTime(\"not-a-timestamp\") = nil, want an error: this scenario is about " +
				"the value it returns")
		}

		cases := []struct {
			name string
			// why says what shape of unrecognised error this stands for.
			why string
			// err is handed to translate as-is; nothing here is a driver error.
			err error
		}{
			{
				name: "a timestamp the index stored and parseTime refuses",
				why:  "the error every listing's Scan exit produces when a row is damaged",
				err:  parseErr,
			},
			{
				name: "an error from nowhere in particular",
				why:  "the default arm, which is what keeps translate from claiming anything",
				err:  errors.New("storage: something this package has no sentinel for"),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error by identity, and against both
				// sentinels.
				t.Parallel()

				got := translate(tc.err)

				if got != tc.err {
					t.Errorf("translate(%s) = %v, want the same value back: %s", tc.name, got, tc.why)
				}
				if errors.Is(got, ErrNotFound) || errors.Is(got, ErrConflict) {
					t.Errorf("translate(%s) = %v, want neither sentinel: neither a miss nor a "+
						"collision has been established, and both are answers a handler renders",
						tc.name, got)
				}
			})
		}
	})

	t.Run("nil is returned as nil", func(t *testing.T) {
		// Attributes checked: the returned error against nil.
		t.Parallel()

		// The guard every call site depends on: writeTx and each listing exit call
		// translate on the way out whether or not anything failed.
		if got := translate(nil); got != nil {
			t.Errorf("translate(nil) = %v, want nil: every boundary calls this on its success "+
				"path too, and an error minted here would fail every write in the package", got)
		}
	})

	t.Run("translating twice wraps ErrConflict twice", func(t *testing.T) {
		// Attributes checked: errors.Is against ErrConflict, and how many times the
		// sentinel's own sentence is rendered.
		t.Parallel()

		refused := driverError(t,
			`CREATE TABLE root (path TEXT NOT NULL UNIQUE)`,
			`INSERT INTO root (path) VALUES ('/media/filme')`,
			`INSERT INTO root (path) VALUES ('/media/filme')`)

		once := translate(refused)
		twice := translate(once)

		if !errors.Is(twice, ErrConflict) {
			t.Fatalf("translate(translate(a refusal)) = %v, want ErrConflict still", twice)
		}
		// The characterisation errors.go's comment states in words. It is not a bug
		// today — every error passes through exactly once — but there are three
		// boundaries that can do the passing, and a listing run inside a writeTx
		// closure would be translated at both. This row is what makes that arrive as
		// a failing test rather than as a doubled sentence in an operator's log.
		if got, want := strings.Count(twice.Error(), ErrConflict.Error()), 2; got != want {
			t.Errorf("translate applied twice renders %q %d times, want %d: translate is "+
				"documented as not idempotent, and a change making it so — or one adding a "+
				"nested boundary — has to be a deliberate edit to this row rather than a "+
				"silent one", ErrConflict.Error(), got, want)
		}
		if once.Error() == twice.Error() {
			t.Errorf("translate applied once and twice both render %q, want them to differ: "+
				"this row exists to keep the non-idempotence visible, and two equal messages "+
				"mean it has stopped being observable here", once)
		}
	})
}
