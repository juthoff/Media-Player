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

	// ErrIndexSymlink reports that the index, or one of the names SQLite uses
	// beside it, is a symbolic link. Open refuses to follow it and returns this
	// rather than a handle; see refusePlantedIndex.
	//
	// Unlike the two above it belongs to startup and never to a request, so it
	// never reaches a client — the rule that only ErrNotFound and ErrConflict
	// are safe to render is unchanged by it, and the message that wraps it names
	// a filesystem path the contract forbids in a response body.
	//
	// Exported all the same, because the alternative is worse. The tests for
	// this live outside the package and would otherwise have to match the
	// message text, which is not an API; and for the paths beside the index a
	// test asserting only that Open failed would pass without this check at all, on
	// the driver's own refusal, which arrives as an opaque "unable to open
	// database file" once the index has already been created. Matching the
	// sentinel is what tells the two apart.
	//
	// A symbolic link is not a regular file either, so it is the order of the
	// two checks and nothing else that keeps this the specific answer rather
	// than ErrIndexNotRegular. refusePlantedIndex records why that order is the
	// one worth having.
	ErrIndexSymlink = errors.New("storage: the index path is a symbolic link")

	// ErrIndexNotRegular reports that the index, or one of the names SQLite uses
	// beside it, is something other than an ordinary file: a named pipe, a
	// directory, a socket, a device node. Open refuses to hand the path to
	// SQLite and returns this rather than a handle; see refusePlantedIndex.
	//
	// A sentinel of its own rather than one refusal covering both, although a
	// single regular-file test would absorb ErrIndexSymlink whole, because the
	// two failures are different to live with. A link is followed, and what it
	// costs is the household's index written into a file somebody else chose. A
	// pipe is followed nowhere: SQLite passes no O_NONBLOCK and no context
	// cancels a syscall parked in the kernel, so the boot stops inside an open(2)
	// that never returns, which behind the add-on supervisor is a container with
	// an empty log. Refusing it is what turns a hang into a sentence, and the
	// sentence has to say which of the two happened. Which open that is differs
	// by path — refusePlantedIndex records why the rollback journal reaches a
	// blocking one more cheaply than the index does.
	//
	// Like ErrIndexSymlink it belongs to startup and never to a request, so it
	// never reaches a client, and the message that wraps it names a filesystem
	// path and a file mode the contract forbids in a response body.
	//
	// Exported for ErrIndexSymlink's reason, which is sharper here. The tests
	// live outside the package, and a test asserting only that Open failed would
	// be weaker than it is there: for a directory it would pass on the driver's
	// opaque "unable to open database file", and for a named pipe it would not
	// fail at all — it would hang.
	ErrIndexNotRegular = errors.New("storage: the index path is not a regular file")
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
