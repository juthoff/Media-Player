package storage

import (
	"database/sql"
	"errors"
	"io/fs"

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

	// ErrDataDirWritable reports that the directory the index lives in is one
	// somebody other than its owner can create a name in, and that Open could
	// not narrow it. Open returns this rather than a handle; see tightenDataDir.
	//
	// Worth a boot where a mode on the index itself is not, and the asymmetry is
	// integrity against confidentiality. An index readable beyond its owner is a
	// leak that has already happened: refusing to start does not un-read it, and
	// narrowing the file is the whole of the repair, which is why tightenIndexFile
	// spends a warning on it and carries on. A directory writable beyond its owner
	// is not a past event but a standing capability over everything under it — the
	// index, the write-ahead log, the rollback journal, and the stream-URL signing
	// key cmd/mediaserver keeps in the same directory. Nothing this process does
	// afterwards makes what it then reads its own to vouch for.
	//
	// The rollback journal is what makes that concrete rather than theoretical,
	// and it is why this refusal exists at all. SQLite probes for a hot journal at
	// the top of every connection's first read transaction — before the
	// write-ahead log is opened, so before the journal mode is even known. A
	// regular file at index.db-journal shaped like a hot journal is played back
	// into index.db and then unlinked: attacker-chosen pages, written by this
	// server's own uid, with the evidence deleting itself. refusePlantedIndex
	// cannot tell that file from the empty one an unclean shutdown leaves behind,
	// because they differ in content and not in type, and refusing the name
	// outright would turn one power cut on a mount without shared memory into a
	// server that never starts again. Removing the ability to put the file there
	// is the control that works.
	//
	// What decides it is a mode read back, never a chmod's own error. Ordinarily
	// that is the mode which survived the repair: a filesystem that cannot carry a
	// Unix mode — exFAT, a CIFS mount with a forced dmask — accepts the call and
	// changes nothing, and that is precisely the host most likely to be wide open
	// in the first place. Where the directory could not be opened to read a mode
	// through at all, it is the mode found over the path, with no repair attempted
	// — because "this process cannot read the directory" is itself a mode somebody
	// can choose, and 0333 leaves every one of these names plantable.
	//
	// Like the two above it belongs to startup and never to a request, so it never
	// reaches a client — more emphatically than they do, because its message names
	// a filesystem path, a file mode and a shell command, none of which the
	// contract permits in a response body.
	//
	// Exported for their reason. The tests that stage this live outside the
	// package and match on this sentinel; without it, a test asserting only that
	// Open failed would be satisfied by half a dozen unrelated startup faults.
	// The two routes cost very different things to stage, which is why there are
	// two tests: a directory this process cannot read is one chmod away on any
	// host, while one it may open and may not chmod needs a second uid or an
	// owner-settable immutable flag. The test files record which is which.
	ErrDataDirWritable = errors.New("storage: the data directory is writable by others")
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

// withoutPath returns a filesystem error without the path it carries, so that a
// log line naming the path in its own attribute does not render it twice.
//
// An *fs.PathError renders as "open /data/index.db-wal: too many levels of
// symbolic links", and every call site here already logs "path" beside it. What
// an operator needs from the error is the errno; the copy of the path in front
// of it is noise.
//
// A type assertion and deliberately not errors.As, which is the tempting one and
// the wrong one. errors.As finds an *fs.PathError at any depth and would return
// its Err, discarding every wrapping layer in between — and in this tree those
// layers carry the most diagnostic part of the message, as
// cmd/mediaserver's writeSigningKey shows with "creating the signing key file:
// %w". Stripping only where the error *is* a PathError leaves a wrapped one
// alone, so the fix belongs at the wrap for those and here for the rest.
//
// What survives is what callers match on: Err is the bare syscall.Errno, so
// errors.Is against fs.ErrNotExist and fs.ErrPermission still holds. What is
// given up is the Op — "open", "chmod" — and every message that logs one of
// these already says what was being attempted.
func withoutPath(err error) error {
	if pathErr, ok := err.(*fs.PathError); ok {
		return pathErr.Err
	}
	return err
}
