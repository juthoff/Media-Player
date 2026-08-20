// Package storage owns the SQLite index: opening it, migrating it, and reading
// and writing it through one repository per table.
//
// Nothing above this package sees a database handle, a SQL string or a driver
// error. Repositories take a context and return the domain types from
// internal/library, so the layers above are written against what the index
// holds rather than against how it is stored.
//
// # Two pools over one file
//
// SQLite has a single writer. The obvious arrangement — one *sql.DB pinned to a
// single connection — serialises reads behind writes as well, which is fine
// while nothing writes and wrong the moment a scan does: a multi-second write
// transaction would stall every metadata read behind it, and the library page
// would hang for as long as the scan's longest transaction.
//
// Under WAL a reader does not need the write lock at all. So there are two
// pools over the same file: a writer limited to one connection, and a small
// reader pool opened query_only. The pragma is what makes the split a mechanism
// rather than a convention — a write issued on the reader fails immediately,
// during a test, instead of quietly taking the write lock in production.
//
// Every read goes through DB.reader; every write, and every read-then-write,
// goes through DB.writeTx.
//
// # Permissions
//
// The index records what the household watches, so neither it nor the
// directory holding it is left open to the rest of the machine. Neither
// guarantee can be made by creating them: os.MkdirAll's mode is masked by the
// process umask and is a no-op on a directory that already exists — which is
// the normal case, since the add-on's /data is a mount this server never made —
// and SQLite creates the database, its write-ahead log, its shared-memory file
// and, where a mount cannot give WAL that shared memory, its rollback journal
// itself, at its own 0644 less that same umask, with no DSN option to say
// otherwise.
//
// So Open narrows what it finds instead. The directory is done on every start;
// the index and the names beside it only after migrating, which is the earliest
// point at which the write-ahead log and its shared-memory file exist. Bits are
// cleared rather than modes forced, because forcing dataDirMode onto a directory
// somebody deliberately left at 0700 would widen it. What the directory loses is
// everything belonging to anyone else, plus group-write — dataDirMode grants the
// group read and traverse and no more, and group-write is the precondition for
// everything the rest of this package refuses to open — a link to follow, and a
// pipe to wait on. The files are
// narrowed to indexFileMode, stricter than the directory on purpose: walking
// the directory is not reading the history. The WAL companions exist only while
// a connection is open, and the rollback journal only while a write transaction
// is, so a missing one is expected rather than reported — and the journal is
// normally missing even here, which is why a single pass is not what protects
// it.
//
// Everything is narrowed through the descriptor it was opened on, never through
// its path: os.Stat and os.Chmod each resolve the name again, so the pair is
// both a symbolic link to follow and a window between the mode reported and the
// mode repaired. The files are opened O_NOFOLLOW, because nothing legitimate
// puts a link where the index goes. The directory is not — a /data that is a
// symbolic link to whichever volume the household has is an ordinary
// deployment, and SQLite has followed it already. cmd/mediaserver holds the
// stream-URL signing key in the same directory to the same rules.
//
// None of the tightening can fail the boot. A directory or an index this
// process cannot chmod is almost always one owned by somebody else — a fault
// for a person to fix, and not a reason to leave a household without a media
// server — so a failure that says something actionable is a warning naming the
// mode it found, and startup carries on.
//
// # A planted index
//
// What is on those same paths does stop the boot. Before the first open, Open
// lstats the index and the three names SQLite uses beside it: a symbolic link at
// any of them returns ErrIndexSymlink instead of a handle, and anything else
// there that is not an ordinary file — a named pipe, a directory, a socket, a
// device node — returns ErrIndexNotRegular. The rollback journal is on that list
// although every connection asks for WAL, because the probe that looks for a
// hot journal runs before WAL is opened and so cannot be called off by it. The
// asymmetry with the paragraph above is deliberate: a mode this process cannot
// change costs a warning, while what is planted at one of these names costs the
// whole of the start.
//
// The two refusals are one lstat and two sentinels, because they cost different
// things. Following a link means writing the household's index into a file
// somebody else chose, as this server's uid, on every boot from then on. A pipe
// is followed nowhere at all: SQLite passes no O_NONBLOCK and has no
// regular-file gate, so an open that reaches a pipe read-only waits for a writer
// that never comes, and no context cancels a syscall parked in the kernel. At
// the index that takes a pipe denying this uid a writer, so that the driver's
// first O_RDWR open fails and it retries read-only; at the rollback journal the
// hot-journal probe opens read-only outright and any pipe will do. That is the
// sharper half of the two — a boot that stops is at least a boot that says so,
// while a boot that hangs is a container the supervisor never brings up and an
// empty log to explain it. Refusing before the open is what turns the second
// into the first.
//
// The check is taken here rather than left to the driver, which appears to do
// it and does not. modernc.org/sqlite passes O_NOFOLLOW on every file it opens,
// the journal's read-only probe included, but it resolves the main database's
// name element by element first, so the flag is applied to the link's target;
// the names beside it are derived from that resolved name and do reach a refused
// open, which surfaces as "unable to open database file" after the index has
// already been created. The database is followed, the names beside it are
// refused opaquely, and both behaviours belong to the driver version go.mod pins
// rather than to this package. Nor does the driver have a regular-file gate of
// its own, and what it does with a pipe is not to refuse it but to wait on it.
//
// It narrows the exposure without closing it, and the difference is worth
// knowing. The driver takes a path and never a descriptor, so the check and the
// open are two resolutions of one name — something planted once and met by
// every boot becomes a window an attacker has to hit. What removes the attack
// instead of narrowing it is the group-write the directory loses above, and
// that is the control allowed to fail quietly: on a /data owned by somebody
// else the chmod answers EPERM, Open warns and carries on, and the directory
// stays plantable for the life of the install. The warning is the line that
// says this defence is all that is left.
//
// # Errors
//
// Callers match on ErrNotFound and ErrConflict, never on a message and never on
// a driver type. Driver errors are translated by SQLite result code, because
// message text is not part of any API.
//
// ErrIndexSymlink and ErrIndexNotRegular are the third and fourth sentinels and
// are neither of those two. Both belong to startup rather than to a request, so
// nothing above this package matches on either in a handler; they are exported
// because the refusals they name are this package's own guarantee and have to
// be assertable as such from outside. Two rather than one because a link and a
// pipe are not the same thing to be told about — see the paragraph above.
//
// ErrNotFound and ErrConflict are the only errors safe to render to a client.
// Anything else that leaves this package may carry driver text, and SQLite's
// driver text names tables and columns ("no such column: title", "UNIQUE
// constraint failed: media_file.library_id"); Open's errors, the two index
// sentinels' among them, can carry the index path and the file mode found at it
// as well. The contract forbids an error body from disclosing a filesystem path
// or a database identifier, so an unrecognised error belongs in a log and a
// fixed message belongs in the response. Do not pass one through.
//
// # Time
//
// Timestamps are stored as RFC 3339 in UTC, which sorts lexicographically and
// is the form the API emits, so nothing converts on the way out. Values are
// truncated to the second: the contract's date-time fields carry no sub-second
// precision, and storing more than is read back makes a round-tripped value
// compare unequal to itself.
//
// The one exception is media_file.mtime_unix_nano, an integer of nanoseconds.
// It is never rendered, only compared: it is half of the pair that decides
// whether a file needs re-probing, and truncating it would hide an edit made
// within the same second as the last scan.
package storage
