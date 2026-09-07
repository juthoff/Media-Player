// Tests for internal/storage's write transaction, and for what a repository's
// own wrapping is worth once it has been through it.
//
// writeTx is unexported and every write in the package goes through it, so it is
// reached here the way production reaches it: through a repository method.
// LibraryRepo.Sync is the one chosen because it is the smallest writer with a
// meaningful failure of its own — it wraps each root's error to name the root —
// which is what makes scenario 55 possible to state at all.
//
// Package storage_test rather than in-package, and that is the point of the file
// as much as a placement note. Two of the three scenarios stage a failure mode
// the twelve repository files will each need — a pool that has been closed, and a
// context that has already been cancelled — and both have to be reachable from
// outside, because that is where those tests live. closedIndex and
// cancelledContext below are written for them to share.
//
// The numbering continues the rest of the package rather than restarting.
//
// Scenarios:
//  53. a write against a closed index fails before the transaction begins —
//     checks: that Sync returns an error naming the reconciliation step, that
//     the error carries the closed pool's reason, and that no roots came back
//     with it
//  54. a write under a cancelled context fails before the transaction begins —
//     checks: that the error unwraps to context.Canceled, that it names the
//     reconciliation step, that no roots came back with it, and that the index
//     still holds exactly the roots it held before the call
//  55. a constraint violation inside the transaction answers ErrConflict, and
//     keeps the name of the root that caused it — checks: the error against
//     ErrConflict, that the whole of both roots is rolled back, and that the
//     message names the root whose write failed, which is what
//     LibraryRepo.Sync's own wrap exists for and which translate used to
//     discard by returning the bare sentinel instead of wrapping it
//  56. the driver's own constraint error stays recoverable through the wrap
//     — checks: errors.As finds the *sqlite.Error translate wrapped rather
//     than replaced, and its extended result code is the specific
//     SQLITE_CONSTRAINT_UNIQUE rather than only the masked primary code —
//     which is what a %w-downgrade to %v on translate's wrap, or a
//     regression back to the bare sentinel, would both break silently
//     without this
//
// Out of scope:
//   - Commit failing. tx.Commit's error goes through the same translate call the
//     body's does, on the same line's worth of behaviour, and staging one needs a
//     deferred foreign key inside a transaction this package's repositories never
//     open — scenario 66c stages exactly that against applyOne, which is the one
//     place in the package that commits by hand.
//   - Rollback failing. writeTx discards that error deliberately, with a
//     //nolint:errcheck saying so: a rollback after a successful commit is a
//     no-op, and a rollback after a failed body has nothing better to report than
//     the failure that caused it.
package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// closedIndex opens a migrated index and closes it, returning the handle.
//
// It is the package's cheapest way to make every statement a repository issues
// fail for a reason that is not the caller's fault, which is the branch each of
// them has and none of them can reach through ordinary use. database/sql answers
// a closed pool with sql.ErrConnDone at BeginTx and "sql: database is closed"
// from a query, neither of which is a sentinel this package translates, so what
// comes back is whatever the method wrapped it in.
//
// It registers no cleanup: the DB is already closed, and Close is documented to
// be safe to call twice, so a caller that closes it again is not doing anything
// this helper has to prevent.
func closedIndex(t *testing.T) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   indexPath(t),
		Logger: discardLogger(),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("closing the index to stage a closed pool: %v", err)
	}
	return db
}

// cancelledContext returns a context that is already done.
//
// The other half of the pair above, and the one that reaches a different branch:
// a closed pool fails inside the driver, while a cancelled context fails in
// database/sql before a connection is taken out of the pool at all. Both are
// deterministic — a select over a closed channel with a default case takes the
// channel, because default is only chosen when nothing else can proceed — so
// neither scenario depends on a scheduler.
func cancelledContext(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

// configuredRoots is what scenarios 54 and 55 start from: two roots that differ
// in name, path and type, so that a swap between them collides on name alone.
func configuredRoots() []library.Library {
	return []library.Library{
		{Name: "Filme", Type: library.TypeMovie, Path: "/media/filme"},
		{Name: "Serien", Type: library.TypeSeries, Path: "/media/serien"},
	}
}

// TestWriteTransaction covers the three ways a write can fail around the
// transaction writeTx opens. See the file header for the scenario list.
func TestWriteTransaction(t *testing.T) {
	t.Parallel()

	t.Run("a write against a closed index fails before the transaction begins",
		func(t *testing.T) {
			// Attributes checked: the error naming the reconciliation step, the closed
			// pool's reason inside it, and the roots Sync returned alongside it.
			t.Parallel()

			db := closedIndex(t)

			synced, err := db.Libraries().Sync(t.Context(), configuredRoots())

			if err == nil {
				t.Fatalf("Sync() against a closed index = nil, want an error: the pool is gone, and "+
					"a caller told the roots were reconciled would go on to scan against an index "+
					"that recorded nothing; it returned %v", synced)
			}
			// The step name rather than a sentinel, because there is none: writeTx hands
			// BeginTx's error to translate, which recognises neither sql.ErrNoRows nor a
			// SQLite result code in it and passes it through untouched. What the caller
			// is left with is Sync's own prefix, so that is what is pinned.
			if want := "reconciling library roots"; !strings.Contains(err.Error(), want) {
				t.Errorf("Sync() = %v, want the message to carry %q: this error surfaces at "+
					"startup, where the step that failed is the whole of the diagnosis", err, want)
			}
			if want := "closed"; !strings.Contains(err.Error(), want) {
				t.Errorf("Sync() = %v, want the message to say the pool was %q rather than "+
					"reporting it as a constraint or a missing row", err, want)
			}
			if synced != nil {
				t.Errorf("Sync() returned %v alongside %v, want no roots: a failed reconciliation "+
					"must not hand back a list that looks like it was stored", synced, err)
			}
		})

	t.Run("a write under a cancelled context fails before the transaction begins",
		func(t *testing.T) {
			// Attributes checked: the error against context.Canceled, the reconciliation
			// step in the message, the roots Sync returned, and the roots the index holds
			// afterwards.
			t.Parallel()

			db := openIndex(t)
			// Seeded through a live context first, so that the assertion below is about
			// the cancelled call having written nothing rather than about an index that
			// was empty either way.
			if _, err := db.Libraries().Sync(t.Context(), configuredRoots()); err != nil {
				t.Fatalf("seeding the configured roots: %v", err)
			}

			synced, err := db.Libraries().Sync(cancelledContext(t), []library.Library{
				{Name: "Musik", Type: library.TypeMovie, Path: "/media/musik"},
			})

			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Sync() under a cancelled context = %v, want it to unwrap to "+
					"context.Canceled: a shutdown racing a startup reconciliation has to be "+
					"distinguishable from an index that rejected the write", err)
			}
			if want := "reconciling library roots"; !strings.Contains(err.Error(), want) {
				t.Errorf("Sync() = %v, want the message to carry %q", err, want)
			}
			if synced != nil {
				t.Errorf("Sync() returned %v alongside %v, want no roots", synced, err)
			}
			// The side effect, or rather its absence: BeginTx never returned, so there was
			// no transaction to roll back and the third root must not be there.
			listed, err := db.Libraries().List(t.Context())
			if err != nil {
				t.Fatalf("listing the roots afterwards: %v", err)
			}
			if got, want := len(listed), len(configuredRoots()); got != want {
				t.Errorf("the index holds %d roots afterwards, want the %d it held before the "+
					"cancelled call: %v", got, want, listed)
			}
		})

	t.Run("a constraint violation answers ErrConflict, and keeps the root that caused it",
		func(t *testing.T) {
			// Attributes checked: the error against ErrConflict, the roots the index holds
			// afterwards, and whether the message names the root whose write failed.
			t.Parallel()

			db := openIndex(t)
			if _, err := db.Libraries().Sync(t.Context(), configuredRoots()); err != nil {
				t.Fatalf("seeding the configured roots: %v", err)
			}

			// The two names swapped between the two paths, which is what an operator does
			// by editing the add-on options and nothing else. Reconciling the first of them
			// renames the row at /media/filme to "Serien" while the row at /media/serien is
			// still holding that name, and library_name_unique refuses it.
			swapped := []library.Library{
				{Name: "Serien", Type: library.TypeSeries, Path: "/media/filme"},
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/serien"},
			}

			synced, err := db.Libraries().Sync(t.Context(), swapped)

			if !errors.Is(err, storage.ErrConflict) {
				t.Fatalf("Sync() with two roots swapping names = %v, want ErrConflict: a unique "+
					"index refusing a write is a condition in the configuration to report, not a "+
					"fault in the index", err)
			}
			if synced != nil {
				t.Errorf("Sync() returned %v alongside %v, want no roots", synced, err)
			}
			// The rollback, asserted on the whole pair rather than on the row that failed:
			// the first root's UPDATE is what was refused, and the second was never
			// attempted, so both names must still be where they started.
			// A name of its own rather than reusing err, which is not style: the last
			// assertion in this scenario reads the error Sync returned, and a := that
			// rebound err here would leave it nil by then.
			listed, listErr := db.Libraries().List(t.Context())
			if listErr != nil {
				t.Fatalf("listing the roots afterwards: %v", listErr)
			}
			byPath := make(map[string]string, len(listed))
			for _, root := range listed {
				byPath[root.Path] = root.Name
			}
			for path, want := range map[string]string{
				"/media/filme":  "Filme",
				"/media/serien": "Serien",
			} {
				if got := byPath[path]; got != want {
					t.Errorf("the root at %s is named %q afterwards, want %q: a refused swap must "+
						"leave both rows as they were", path, got, want)
				}
			}

			// LibraryRepo.Sync wraps each root's failure as `library %q: %w`, with a
			// comment saying why: this error surfaces at startup, and "storage:
			// constraint violated" with three roots configured says nothing about which
			// one to go and look at. translate now wraps rather than replaces on a
			// SQLITE_CONSTRAINT (fmt.Errorf("%w: %w", ErrConflict, err)), so that wrap
			// survives through writeTx and errors.Is above still finds ErrConflict
			// through it. This used to be a characterisation of the opposite: translate
			// returned the bare sentinel and discarded everything underneath, so an
			// operator saw only "reconciling library roots: storage: constraint
			// violated" with no indication of which of several configured roots
			// collided.
			if !strings.Contains(err.Error(), `"Serien"`) {
				t.Errorf("Sync() = %v, want the message to name the root that failed (%q)", err, "Serien")
			}
		})

	t.Run("the driver's own constraint error stays recoverable through the wrap",
		func(t *testing.T) {
			// Attributes checked: errors.As recovers the *sqlite.Error translate
			// wrapped, and its extended result code is the specific constraint that
			// fired rather than only the masked primary code.
			//
			// This is the one property scenario 55 cannot pin: it asserts on the
			// rendered message, which a %w-to-%v downgrade on translate's wrap would
			// leave untouched. Only errors.As distinguishes "the driver error is
			// still live in the chain" from "its text was copied into a new one".
			t.Parallel()

			db := openIndex(t)
			if _, err := db.Libraries().Sync(t.Context(), configuredRoots()); err != nil {
				t.Fatalf("seeding the configured roots: %v", err)
			}
			swapped := []library.Library{
				{Name: "Serien", Type: library.TypeSeries, Path: "/media/filme"},
				{Name: "Filme", Type: library.TypeMovie, Path: "/media/serien"},
			}

			_, err := db.Libraries().Sync(t.Context(), swapped)
			if !errors.Is(err, storage.ErrConflict) {
				t.Fatalf("Sync() with two roots swapping names = %v, want ErrConflict", err)
			}

			var sqliteErr *sqlite.Error
			if !errors.As(err, &sqliteErr) {
				t.Fatalf("errors.As(%v, &sqliteErr) = false, want the driver's own error still "+
					"recoverable through the wrap", err)
			}
			if got := sqliteErr.Code() & 0xff; got != sqlite3.SQLITE_CONSTRAINT {
				t.Errorf("sqliteErr.Code()&0xff = %d, want SQLITE_CONSTRAINT (%d)",
					got, sqlite3.SQLITE_CONSTRAINT)
			}
			if got := sqliteErr.Code(); got != sqlite3.SQLITE_CONSTRAINT_UNIQUE {
				t.Errorf("sqliteErr.Code() = %d, want the specific SQLITE_CONSTRAINT_UNIQUE (%d), "+
					"not only the masked primary code — a wrong extended code proves the mask "+
					"matched something other than the unique-index refusal this scenario stages",
					got, sqlite3.SQLITE_CONSTRAINT_UNIQUE)
			}
		})
}
