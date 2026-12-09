package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	// ErrNotFound reports that the row a caller asked for does not exist.
	// Callers match on this rather than on sql.ErrNoRows, so that nothing above
	// this package has to import database/sql to tell a miss from a failure.
	//
	// That meaning belongs to a single-row read. A listing passes through the
	// same translate and could in principle produce this sentinel too, but an
	// empty listing is an empty slice, never a miss — so no caller should ever
	// match ErrNotFound against the result of a List or a ListBy..., or against
	// a Count, whose empty answer is a zero and not a miss either. Doing so
	// would read a driver failure mid-iteration as "nothing here" instead of
	// the fault it actually is. See this package's doc comment, under Errors,
	// for why the sentinel reaches those exits at all despite never
	// legitimately firing there.
	ErrNotFound = errors.New("storage: not found")

	// ErrConflict reports that a write violated a constraint the schema
	// enforces: a duplicate natural key, or a reference to a row that is not
	// there. It is a distinct error because the caller's response differs — a
	// conflict is usually a condition in the library to report, not a fault.
	//
	// Match with errors.Is, never by equality: a violation the driver reports
	// arrives wrapped around the driver's own message and whatever the caller
	// had already named the write as — see translate — while one a repository
	// raises by hand, such as PairingRepo.Approve on an attempt already
	// resolved, arrives bare. The sentinel is safe to match on; the message is
	// not safe to render, because the wrapped half may name a table, a column
	// or an index the schema defines.
	ErrConflict = errors.New("storage: constraint violated")

	// ErrWrittenAtRange reports that ProgressRepo.Upsert was handed a
	// WrittenAt before MinWrittenAt, 1970 (#1399). No device's clock reads
	// that, and progress.written_at is ordered as fixed-width text, which is
	// time order only while every stored year has four digits; a time before
	// year 1 would break the width. Nothing is written. It is the caller's
	// value that is at fault, not the index: the API refuses the same range
	// with a 400 before it reaches storage.
	ErrWrittenAtRange = errors.New("storage: writtenAt is before 1970")

	// ErrIndexSymlink reports that the index, or one of the names SQLite uses
	// beside it, is a symbolic link. Open refuses to follow it and returns this
	// rather than a handle; see refusePlantedIndex.
	//
	// Unlike the two above it belongs to startup and never to a request, so it
	// never reaches a client — the rule that only ErrNotFound is safe to render
	// bare, and ErrConflict only by matching it, is unchanged by it, and the
	// message that wraps it names a filesystem path the contract forbids in a
	// response body.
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

	// ErrIndexForeignOwner reports that the index, or one of the names SQLite
	// uses beside it, is an ordinary file owned by a uid that is neither this
	// process nor root. Open refuses to hand it to SQLite and returns this rather
	// than a handle; see refusePlantedIndex (#706).
	//
	// A mode cannot answer it, which is why it is a refusal and not one more
	// warning from tightenIndexFile: that function's fchmod fails on a file this
	// process does not own, and even where it succeeds it never takes the owner's
	// own bits away. The owner can widen the file again and rewrite its pages
	// whenever it likes, so what the index says stops being this server's to
	// vouch for — the same reasoning that refuses a foreign-owned data directory
	// with ErrDataDirWritable and a foreign-owned signing key in cmd/mediaserver.
	//
	// Like ErrIndexSymlink it belongs to startup and never to a request, so it
	// never reaches a client, and the message that wraps it names a filesystem
	// path, two uids and a shell command the contract forbids in a response body.
	// Exported for ErrIndexSymlink's reason: the refusal is this package's own
	// guarantee and has to be assertable without matching message text.
	ErrIndexForeignOwner = errors.New("storage: an index file is owned by somebody else")

	// ErrDataDirWritable reports that the directory the index lives in is one
	// somebody other than its owner can create a name in, and that Open could
	// not narrow it — or that its owner is neither this process nor root, which
	// no narrowing reaches. Open returns this rather than a handle; see
	// tightenDataDir.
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

	// ErrIndexReopenRefused reports that a pool needed a connection Open did not
	// leave it, and that this package refused to open one. Every connection
	// either pool will ever hold is opened inside Open, between
	// refusePlantedIndex and the seal; see sealedConnector for why a later one is
	// refused rather than opened.
	//
	// Unlike the four startup sentinels above it can reach a request: the one
	// that first finds a pool short of a connection gets it — after which the
	// pool's ceiling drops to what it holds and later requests wait instead — and
	// so does every request to a pool that has lost all of its connections.
	// translate passes it through unchanged, so a handler sees a fault and
	// answers 500. That is why its text names no path and no mode — the operator
	// learns which index from the Error record the refusal logs, once per pool,
	// not from the response.
	//
	// The way out is a restart, which runs every startup check again before
	// anything is opened.
	ErrIndexReopenRefused = errors.New("storage: refusing to reopen the index after startup")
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
//
// The constraint case wraps err rather than replacing it: a caller several
// frames up may have already named what the write was about (a library root,
// a series, an episode slot) before handing the error to writeTx, and that
// context is the only way an operator with several of something configured
// can tell which one collided. errors.Is(result, ErrConflict) still finds the
// sentinel through the wrap; only a caller matching on identity rather than
// Is would notice, and no caller in this tree does. What the wrap carries
// alongside the sentinel is the driver's own text, which names a table or
// column — see ErrConflict's own comment for why that makes the result safe
// to match on and not safe to render.
//
// Not idempotent: err stays live in the chain, so calling translate a second
// time on an already-translated constraint error re-matches the same
// *sqlite.Error and wraps ErrConflict again. Every error still passes through
// exactly once today, but there is more than one place it can pass through,
// and that is what a change here has to be checked against: writeTx
// translates a write on the way out, a single-row read translates its own
// scan, a listing on the reader pool translates every exit its query can
// take — the initial QueryContext, each row's scan, and rows.Err once its
// loop has ended, where the scan's error is usually the driver's but, for a
// listing whose scan is a per-table helper, may instead be parseTime's on a
// timestamp the helper could not read — and EpisodeRepo.UpsertMany translates
// a row's error itself because that one is recorded in a result rather than
// returned to writeTx. A listing that can run inside a transaction, such as
// attemptsByUserCode, hands its own errors back untranslated on purpose: inside
// one writeTx translates them, and a caller on the reader pool
// (PreviewByUserCode) translates them itself.
//
// So what would break the rule is a nesting rather than another call site: a
// method that read through another repository from inside its own writeTx
// closure and returned what it got would have it translated there and again
// on the way out.
func translate(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		// Bare, unlike the constraint case below: sql.ErrNoRows carries no
		// detail worth keeping — "sql: no rows in result set" says nothing
		// ErrNotFound does not — and every caller already prefixes its own
		// "reading a ...: %w" context before this reaches them.
		//
		// A listing's QueryContext, Scan and rows.Err all pass through here
		// too, and none of them ever produces sql.ErrNoRows: an empty result
		// set is an empty slice, not a miss, and modernc.org/sqlite's Next
		// never returns it. So this branch is unreachable from a list method
		// today, but the sentinel it would return is still ErrNotFound —
		// which means a caller must never read a listing's ErrNotFound as
		// "no such row" the way it would a single-row Get's. Match it on a
		// list result and a future driver quirk turns an iteration failure
		// into a silent empty page instead of the 500 it should be.
		return ErrNotFound
	}

	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_CONSTRAINT {
		return fmt.Errorf("%w: %w", ErrConflict, err)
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
	if pathErr, ok := err.(*fs.PathError); ok { //nolint:errorlint // bare only, see above
		return pathErr.Err
	}
	return err
}

// requireAffected answers whether a conditional write found its row: nil when
// the statement affected at least one, miss when it affected none, and
// RowsAffected's own error, unchanged, when the count could not be read.
//
// The error is checked before the count because a failing RowsAffected may
// still report zero, and reading that zero first would turn a fault into a
// miss. This driver never fails the call — see affected_internal_test.go — so
// the branch is held there rather than through an index.
//
// miss comes back bare; each caller wraps or translates it with its own context.
func requireAffected(result sql.Result, miss error) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return miss
	}
	return nil
}
