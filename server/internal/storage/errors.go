package storage

import (
	"database/sql"
	"errors"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	// ErrNotFound reports that the row a caller asked for does not exist.
	// Callers match on this rather than on sql.ErrNoRows, so that nothing above
	// this package has to import database/sql to tell a miss from a failure.
	ErrNotFound = errors.New("storage: not found")

	// ErrConflict reports that a write violated a constraint the schema
	// enforces: a duplicate natural key, or a reference to a row that is not
	// there. It is a distinct error because the caller's response differs — a
	// conflict is usually a condition in the library to report, not a fault.
	ErrConflict = errors.New("storage: constraint violated")

	// ErrIndexSymlink reports that the index, or one of the two files SQLite
	// keeps beside it, is a symbolic link. Open refuses to follow it and returns
	// this rather than a handle; see refuseLinkedIndex.
	//
	// Unlike the two above it belongs to startup and never to a request, so it
	// never reaches a client — the rule that only ErrNotFound and ErrConflict
	// are safe to render is unchanged by it, and the message that wraps it names
	// a filesystem path the contract forbids in a response body.
	//
	// Exported all the same, because the alternative is worse. The tests for
	// this live outside the package and would otherwise have to match the
	// message text, which is not an API; and for the two companion paths a test
	// asserting only that Open failed would pass without this check at all, on
	// the driver's own refusal, which arrives as an opaque "unable to open
	// database file" once the index has already been created. Matching the
	// sentinel is what tells the two apart.
	ErrIndexSymlink = errors.New("storage: the index path is a symbolic link")
)

// translate converts a driver error into one of this package's sentinels,
// leaving anything it does not recognise alone.
//
// Matching is on the SQLite result code, never on the message. Message text is
// not part of any API and changes between releases; the primary result code has
// been stable for the lifetime of the format. The low byte carries the primary
// code and the high bits an extended one, so masking is what turns
// SQLITE_CONSTRAINT_UNIQUE, _FOREIGNKEY, _CHECK and the rest into the single
// answer a caller acts on.
func translate(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}

	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_CONSTRAINT {
		return ErrConflict
	}
	return err
}
