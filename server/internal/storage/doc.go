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
// # Errors
//
// Callers match on ErrNotFound and ErrConflict, never on a message and never on
// a driver type. Driver errors are translated by SQLite result code, because
// message text is not part of any API.
//
// Those two sentinels are the only errors safe to render to a client. Anything
// else that leaves this package may carry driver text, and SQLite's driver text
// names tables and columns ("no such column: title", "UNIQUE constraint failed:
// media_file.library_id"); Open's errors can carry the index path as well. The
// contract forbids an error body from disclosing a filesystem path or a
// database identifier, so an unrecognised error belongs in a log and a fixed
// message belongs in the response. Do not pass one through.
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
