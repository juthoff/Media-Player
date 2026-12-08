package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/juthoff/Media-Player/server/migrations"
)

// defaultMaxReaders is how many concurrent readers the index serves.
//
// Four rather than one, because reads no longer queue behind the writer under
// WAL, and four rather than many, because the readers on this box are a handful
// of browser tabs on a home network.
//
// Every one of them is opened at startup rather than on demand — Open
// materialises the whole pool before sealing it, see sealedConnector — so the
// bound is also what the process pays from boot, not a ceiling it may never
// reach: per reader a connection and its page cache, a file handle on the index
// and one on the write-ahead log. Raising it costs that much more memory and two
// more descriptors per reader whether or not anybody reads.
const defaultMaxReaders = 4

// dataDirMode is the mode requested when the data directory is created.
//
// What the directory guards is the inventory of what is in it — the index and
// the stream-URL signing key — while what keeps each of those from being read
// is its own mode. The group is admitted deliberately: 0750 is read and
// traverse for the group and nothing at all for anyone else, which lets a
// backup or an operator account list the directory without being able to open
// the index or the credential inside it.
//
// It is only what os.MkdirAll is asked for, and asking is not enough — the mode
// is masked by the process umask and ignored outright on a directory that
// already exists. tightenDataDir is what enforces the floor.
const dataDirMode = 0o750

// dataDirRefuseMask is the set of bits that stops the boot rather than costing a
// warning: the two write bits, and nothing else.
//
// Narrower than what is cleared below, on purpose. The case that decides where
// the line goes is a /data owned by root at 0755 with this server running as
// somebody else — an ordinary mount, and one where nobody but root can put
// anything at these names. Refusing on dataDirTightenMask would stop that boot
// over an other-read bit: the chmod answers EPERM because this process does not
// own the directory, 0755 & 0o027 leaves 0o005 standing — other-read and
// other-execute — and a household loses its media server over two bits that let
// a neighbour list filenames and open one by name. Narrow more than you refuse
// for.
//
// Creating a name is the write bit and only the write bit, which is why the
// sticky bit is not an exemption. A sticky directory stops somebody unlinking a
// file that is not theirs; it does nothing about creating one, and
// index.db-journal is a name that normally does not exist for there to be
// anything to unlink.
//
// What the other-read bit leaves reachable is a smaller thing than the write
// bits and not nothing, which is worth stating rather than waving at
// indexFileMode. That mode is applied in one pass just after migrating, so it
// covers the index and whichever companions exist then. A rollback journal
// created afterwards is not one of them, and is not bare either: SQLite gives
// it the mode of the database file, which the pass has already narrowed. What
// is genuinely reachable is index.db itself, at SQLite's own 0644 less umask
// for the length of the migration — on a directory left searchable, a local
// read of index metadata: library roots, watch history, token hashes. A caller
// that sets a umask floor narrows that window too, and cmd/mediaserver sets
// one. Hashes rather than tokens, and no credential: the signing key is written
// 0600 by an explicit chmod that no umask can widen.
//
// Mode bits are the whole of the test, and that is complete on the deployment
// target and not everywhere. Under POSIX.1e ACLs — ext4, overlayfs, the Pi — the
// mask entry lives in the group bits, so a named-user write entry is only
// effective while group-write is set, which is a bit this catches and the chmod
// below revokes. Under NFSv4-style ACLs — darwin, an NFSv4 or ZFS volume, a CIFS
// mount with cifsacl — an access entry can grant another principal write with
// every mode bit clear, and neither this predicate nor the chmod the refusal
// recommends touches it.
//
// Mode bits also say nothing about who the owner is, and this mask is only
// sound while the owner is this process or root. The root-owned 0755 case above
// is fine because root can write anywhere regardless; a /data owned by a third,
// unprivileged uid — a host directory bind-mounted into a container whose server
// runs as root — keeps that uid's own write bit through any chmod, so it can
// still plant a journal however clean the mode is. foreignOwner refuses
// that owner separately, ahead of this test, much as cmd/mediaserver's
// openSigningKey refuses a key file it did not create.
const dataDirRefuseMask fs.FileMode = 0o022

// dataDirTightenMask is what tightenDataDir reports and clears: group-write,
// plus everything belonging to anyone else. It is dataDirMode read backwards,
// and it comes to 0o027.
//
// Written as the refusal mask plus the two bits that are deliberately not worth
// a boot, rather than as its own literal, because tightenDataDir's early return
// tests this mask and the refusal sits behind it: a bit that could refuse
// without also tightening would never be reached. Building the wider set out of
// the narrower one is what keeps that subset relation true by construction
// instead of by coincidence.
//
// It has a mirror in another package, which is worth knowing before editing it:
// cmd/mediaserver's processUmask is this value written out as a literal, so that
// the floor under everything the process creates and the repair applied here
// agree — a file created under that floor needs no repair from this one. Only
// the value is shared, not the constant: exporting an internal detail so one
// caller in another directory can read it is the worse trade, which is the
// argument signingkey.go spends a paragraph on for dataDirMode. So the two are
// held together by a test at each end rather than by the compiler, the way
// nonOwnerPermBits is, and both ends say so: see scenario 40 below, and
// TestApplyUmask's own pin in cmd/mediaserver.
const dataDirTightenMask fs.FileMode = dataDirRefuseMask | 0o005

// nonOwnerPermBits is every bit belonging to somebody other than the owner, and
// is the question tightenIndexFile asks of a file's mode: has anyone else got
// anything here at all?
//
// 0o077 where the directory above is checked against dataDirTightenMask's 0o027,
// and the gap between the two is the whole of the directory/file split. A data
// directory is 0750 on purpose — the group may look in and traverse, so
// group-read is not a finding there — while the index and the signing key beside
// it are owner-only, so group-read is exactly what has to be caught. Reading the
// two constants side by side is meant to make that legible without holding both
// call sites in your head.
//
// Named for the bits rather than for a subject, unlike dataDirTightenMask. That
// one is named for what it does because it is both the test mask and the clear
// mask for one directory; this only ever answers a question, and answers it
// about two different files in two packages, so the same name reads correctly at
// both sites.
const nonOwnerPermBits fs.FileMode = 0o077

// nonOwnerReadBits is the half of nonOwnerPermBits that is a past event:
// group-read and other-read.
//
// Named beside nonOwnerWriteBits so that the two halves the warning distinguishes
// are both spelled somewhere, rather than one being a constant and the other
// whatever is left over. What is left over is the execute pair, which is neither
// and which exposureAdvice answers separately.
const nonOwnerReadBits fs.FileMode = 0o044

// nonOwnerWriteBits is the half of nonOwnerPermBits that is a standing ability
// rather than a past event: group-write and other-write.
//
// Split out for the message and not for the test — tightenIndexFile still asks
// nonOwnerPermBits whether anyone else has anything here at all, and repairs the
// same way either way. What differs is what an operator has to do about it. A
// file somebody else could read is a leak that has already happened and the
// chmod is the whole of the repair; one somebody else could write is an ability
// to change what this server reads next, which the chmod ends without saying
// what was already changed.
//
// Numerically dataDirRefuseMask, and deliberately not that constant: that one is
// the set of bits worth stopping a boot over on a directory, and it is only
// coincidence that the bits which make a file untrustworthy are the same two.
// Naming them apart keeps a change to either from silently moving the other.
const nonOwnerWriteBits fs.FileMode = 0o022

// indexFileMode is the permission on the index and on the names SQLite uses
// beside it. Owner-only, which is narrower than the directory holding them:
// dataDirMode lets the group in on purpose, and being able to walk a directory
// is not the same as being able to read every page of what the household
// watched.
//
// It has to be applied after the fact rather than passed in. SQLite creates
// these files itself, at its own default of 0644 less the process umask, and
// no DSN option changes that.
const indexFileMode = 0o600

// Options configures Open.
//
// Two of the three are consumed by the call and one is not: Logger is kept on
// the returned DB and used for the life of the process, while Path is resolved
// to an absolute name and MaxReaders read into a pool bound, neither of which is
// retained. A caller that reuses an Options value can change Path or MaxReaders
// afterwards without affecting a handle already open; changing Logger reaches
// nothing, because the DB holds the pointer it was given.
type Options struct {
	// Path is the index file. Its parent directory is created if missing, and
	// narrowed if the rest of the machine can reach into it; see Open.
	Path string
	// Logger receives what happens during startup, principally which
	// migrations were applied. Required.
	Logger *slog.Logger
	// MaxReaders bounds the reader pool. Zero or negative selects
	// defaultMaxReaders.
	MaxReaders int
	// PriorState names the server's own state beside the index — the signing
	// key and the caches cmd/mediaserver keeps in the data directory. If any of
	// them is standing before Open, the start is not a first run even with every
	// index name absent, so a loose data directory is reported as exposed rather
	// than as new (#736): an index can be deleted while what sat beside it
	// survives. Optional; nil judges a first run by the index names alone.
	PriorState []string
}

// DB is an open index: two connection pools over one SQLite file, already
// migrated.
//
// It is safe for concurrent use. Both pools are *sql.DB, which is itself
// concurrency-safe, and the writer's single connection is what serialises
// writers against each other; readers do not queue behind them under WAL.
// One DB is opened per process and lives as long as it does.
//
// The repository accessors below return cheap values built on demand, not
// cached handles. Calling db.Movies() per request is the intended use — a
// repository holds nothing but this DB and there is nothing to reuse.
type DB struct {
	// writer is pinned to a single connection, matching SQLite's single-writer
	// model. Every write and every read-then-write goes through it.
	writer *sql.DB
	// reader is opened query_only, so a write mistakenly issued against it
	// fails rather than taking the write lock.
	reader *sql.DB
	// logger is retained for the repositories, which log nothing today but are
	// the layer where a slow query would eventually be reported.
	logger *slog.Logger
}

// Open opens the index at opts.Path, configures both pools, and applies every
// pending migration before returning. A DB it returns is ready to serve.
//
// Migrating here rather than in a separate call is what makes "migrations are
// applied before the server accepts a request" true by construction: there is
// no window in which a caller holds an un-migrated handle.
//
// Every connection either pool will ever hold is opened before Open returns —
// one writer and opts.MaxReaders readers, each with its write-ahead log already
// open — and both pools are then sealed, so nothing afterwards hands the driver
// the index path again; see sealedConnector. Two consequences reach the caller.
// A pool that loses a connection is never given another: the request that
// finds it short gets ErrIndexReopenRefused, the pool's ceiling drops to what it
// still holds so the requests after it wait instead, and a pool left with none
// refuses every request until the process restarts. And a
// statement whose context is cancelled runs to completion rather than being
// interrupted: database/sql still stops waiting for it and rolls back its
// transaction, but SQLite finishes the statement, because an interrupted
// connection would be discarded and could not be replaced.
//
// It also changes permissions on paths the caller supplied, which is a side
// effect worth stating rather than discovering. The parent directory loses
// group-write and every bit belonging to anyone else if it had them, and the
// index and whichever of the names SQLite uses beside it are there at the time
// are narrowed to owner-only. Both are reported rather than repaired in silence:
// at warn level for what was already there before this Open, and at info level
// for what this start created itself or, for the directory, on a first run with
// no index in it yet and nothing at Options.PriorState — see existingIndexPaths
// and anyPresent. The file tightening runs after migration, so an Open that
// fails leaves the files exactly as it found them.
// See the package documentation, under Permissions.
//
// The two are not symmetrical about what they may cost. A mode on the index that
// this process cannot change is somebody else's to fix and never fails the open.
// A directory that is still writable by somebody else once the chmod above has
// been tried does fail it, with ErrDataDirWritable — see tightenDataDir, and
// ErrDataDirWritable itself for why a directory's mode is worth a boot where a
// file's is not. Where the directory could be opened at all the narrowing is
// attempted before the refusal is decided, so a boot refused that way still
// leaves the directory as tight as this process could make it.
//
// What those same paths can fail the open for, before the index is created, is
// what is at them: a symbolic link at the index or at any of the three names
// SQLite uses beside it returns ErrIndexSymlink rather than a handle, anything
// at those names that is not an ordinary file at all — a named pipe, a
// directory, a device node — returns ErrIndexNotRegular, and a path that cannot
// be examined at all returns the reason it could not. See refusePlantedIndex
// for why what stands at these paths is worth a boot where a mode is not. An
// ordinary file at one of them with more than one hard link is logged as a
// warning and opened; see warnLinkedIndex.
//
// The directory is judged before any of those four names is looked at, so a host
// where the directory could not be narrowed answers ErrDataDirWritable and never
// the sentinel for whatever was planted in it. That is the order worth having:
// the open directory is the cause and the planted path is the symptom, and
// clearing the symptom on a directory that stays open buys exactly one boot.
// Where the narrowing succeeds — the ordinary case, including a directory that
// arrived wide open — there is nothing to refuse and the plant is what is
// reported.
func Open(ctx context.Context, opts Options) (*DB, error) {
	if opts.Logger == nil {
		return nil, errors.New("storage: a logger is required")
	}
	if opts.Path == "" {
		return nil, errors.New("storage: a database path is required")
	}

	path, err := filepath.Abs(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("resolving the index path: %w", err)
	}
	// INVARIANT: before the writer's first open below, which creates index.db and
	// its -wal/-shm, and before tightenDataDir, which reads it as firstRun. Taken
	// any later, every name looks pre-existing and a fresh install warns again.
	// Its own snapshot rather than the one the checks below read, which has to
	// be taken after tightenDataDir: no single moment meets both invariants.
	// PriorState is read at the same moment and for the same reason: before
	// anything this start creates could make it look present.
	existed := existingIndexPaths(statIndexPaths(path))
	firstRun := len(existed) == 0 && !anyPresent(opts.PriorState)
	// A fresh checkout has no data directory, and `make run` has to work in
	// one. On the add-on the directory already exists and this is a no-op.
	if err := os.MkdirAll(filepath.Dir(path), dataDirMode); err != nil {
		return nil, fmt.Errorf("creating the data directory: %w", err)
	}
	// After MkdirAll, never before: it is what makes "the directory is there" true
	// for the open inside, and so what leaves that open with only real faults to
	// report.
	if err := tightenDataDir(ctx, opts.Logger, filepath.Dir(path), firstRun); err != nil {
		// Unwrapped, unlike every other return in this function. What comes back is
		// already the whole instruction cmd/mediaserver prints to stderr, and a
		// step-name prefix in front of it would read as a fault report rather than
		// as the thing to go and do.
		return nil, err
	}

	// INVARIANT: after tightenDataDir has taken away the ability to plant at these
	// names, and before the first open(2). Building a connector and sql.OpenDB
	// over it open nothing; the first open is the writer connector's Connect,
	// reached through writer.PingContext below, so it is the ping this has to
	// precede rather than the constructors it sits above.
	//
	// "Before" is load-bearing for one of the two refusals rather than merely
	// tidy. A link the ping reaches has already been followed and there is
	// nothing left to refuse; a pipe the ping reaches is a call that may never
	// return at all, and there is nothing left to refuse it from. Running after
	// would not weaken this check, it would delete it.
	//
	// One snapshot feeds both this refusal and the link warning below, so the
	// two rule on the same files: a name swapped between them cannot pass the
	// one and escape the other (#798).
	snap := statIndexPaths(path)
	if err := refusePlantedIndex(snap); err != nil {
		return nil, err
	}
	// After the refusal, so it only ever reads ordinary files, and before the
	// writer's ping, so what it reports is what was standing there before this
	// start created anything. It warns and never fails the open; see
	// warnLinkedIndex for why a hard link is not a refusal.
	warnLinkedIndex(ctx, opts.Logger, snap)
	// After both checks above, so they only ever see what was standing before
	// this start, and before the writer's ping, which is the first open SQLite
	// makes. See createIndexOwnerOnly. Not under a context already cancelled: the
	// ping below notices that before the driver touches the file, and a start
	// cancelled that early leaves no index behind.
	if ctx.Err() == nil {
		createIndexOwnerOnly(path)
	}

	maxReaders := opts.MaxReaders
	if maxReaders <= 0 {
		maxReaders = defaultMaxReaders
	}

	writerConnector, err := newSealedConnector(path, false, opts.Logger)
	if err != nil {
		return nil, fmt.Errorf("opening the index: %w", err)
	}
	writer := sql.OpenDB(writerConnector)
	// One connection, because SQLite serialises writes anyway. Making that
	// explicit means a write transaction can never wait on a second connection
	// it would deadlock against.
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	// Connections are never recycled: once the pools are sealed a closed
	// connection is never replaced, so retiring one for idleness or age would
	// shrink the pool for good. There is one writer and Options.MaxReaders
	// readers, four by default — a bound rather than a fixed number, since that
	// field is the caller's.
	writer.SetConnMaxIdleTime(0)
	writer.SetConnMaxLifetime(0)

	// reader is declared ahead of the pool it will hold so that the cleanup below
	// can see it. It stays nil until the reader pool is opened after migrating.
	var reader *sql.DB
	// succeeded is set only on the way to the final return. Until then every
	// return closes what this Open has opened so far — the reader pool once it
	// exists, then the writer — and discards the close errors: the error being
	// returned is the one worth reporting.
	succeeded := false
	defer func() {
		if succeeded {
			return
		}
		if reader != nil {
			reader.Close()
		}
		writer.Close()
	}()

	if err := writer.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("opening the index: %w", err)
	}
	// The identity of the file the writer just opened, read back by name. On a
	// fresh install this is the first moment there is a file to read it from.
	// Compared again before the seal; see the check there.
	opened, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("opening the index: reading back %s: %w", path, withoutPath(err))
	}

	db := &DB{writer: writer, logger: opts.Logger}

	applied, err := Migrate(ctx, writer, migrations.FS, opts.Logger)
	if err != nil {
		return nil, err
	}
	if len(applied) > 0 {
		opts.Logger.InfoContext(ctx, "applied schema migrations", "count", len(applied))
	}
	// After migrating rather than before: the write-ahead log and its
	// shared-memory file are created by the first write, so this is the earliest
	// point at which they exist to be tightened. The rollback journal is a
	// different case and one pass cannot cover it — it exists only while a write
	// transaction is open, and by here the migration's own is long committed.
	tightenIndex(ctx, opts.Logger, path, existed)

	// The reader pool is opened only after migrating. Opening it earlier would
	// have query_only connections observing a schema mid-change, and would make
	// the failure path above have two handles to close instead of one.
	//
	// What keeps a plant out of the connections opened below is that they are
	// opened now, inside the same Open that ran refusePlantedIndex, that the
	// names are checked once more after them, and that nothing opens another once
	// Open returns. See sealedConnector.
	readerConnector, err := newSealedConnector(path, true, opts.Logger)
	if err != nil {
		return nil, fmt.Errorf("opening the index for reading: %w", err)
	}
	reader = sql.OpenDB(readerConnector)
	// INVARIANT: idle bound equal to the open bound and no lifetimes, here and on the writer.
	// Both pools are sealed below, so a connection retired for idleness or age is gone for good.
	reader.SetMaxOpenConns(maxReaders)
	reader.SetMaxIdleConns(maxReaders)
	reader.SetConnMaxIdleTime(0)
	reader.SetConnMaxLifetime(0)

	if err := materialiseReaders(ctx, reader, maxReaders); err != nil {
		return nil, fmt.Errorf("opening the index for reading: %w", err)
	}
	// Counted rather than trusted, because the seal below makes a shortfall
	// permanent: a pool sealed one connection short stays that way until restart.
	if open := writer.Stats().OpenConnections; open != 1 {
		return nil, fmt.Errorf("opening the index: the writer holds %d connections, want 1", open)
	}
	if open := reader.Stats().OpenConnections; open != maxReaders {
		return nil, fmt.Errorf("opening the index for reading: the reader holds %d connections, want %d",
			open, maxReaders)
	}
	// The readers above were opened by name, after a migration that can take as
	// long as the schema likes, and nothing since refusePlantedIndex has looked at
	// what that name points to. A link or another index put there in between would
	// leave the readers serving a file the writer never opened, and after the seal
	// that split would last until restart. So the names are checked again, and the
	// index has to be the very file the writer opened.
	//
	// Still two resolutions rather than one: a swap that lands after the readers
	// opened and is undone before this runs goes unseen. What it turns into a
	// refused boot is the swap that is still there, which is every one that was
	// not timed against this check. A fresh snapshot, because looking again is
	// the whole point of this one.
	if err := refusePlantedIndex(statIndexPaths(path)); err != nil {
		return nil, err
	}
	if now, err := os.Lstat(path); err != nil || !os.SameFile(opened, now) {
		return nil, fmt.Errorf("opening the index: %s was replaced while it was being opened; "+
			"restart to open whichever file is there now from the start", path)
	}
	db.reader = reader

	// Last, so that every connection above was opened while the connectors still
	// would. From here on the driver is never handed the index path again.
	writerConnector.seal(writer)
	readerConnector.seal(reader)
	succeeded = true
	return db, nil
}

// materialiseReaders opens every connection the reader pool is allowed, and
// leaves each with its write-ahead log open, before the pool is sealed.
//
// Held all at once, because a pool asked for one connection n times hands back
// the same one n times; only n held together are n connections. Each reads the
// schema, because a connection opens its write-ahead log on its first read and
// not before — and that first read is also where it would probe for a hot
// journal, by name. Done now, both happen while refusePlantedIndex's answer is
// still the current one.
//
// The pool keeps them afterwards because MaxIdleConns equals MaxOpenConns and
// neither lifetime is set: a connection released here goes back to idle and is
// never closed for age.
func materialiseReaders(ctx context.Context, reader *sql.DB, n int) error {
	conns := make([]*sql.Conn, 0, n)
	defer func() {
		for _, conn := range conns {
			// Hands the connection back to the pool rather than closing it. The only
			// error a *sql.Conn returns here is ErrConnDone, for one already
			// returned, which none of these has been.
			conn.Close()
		}
	}()
	for range n {
		conn, err := reader.Conn(ctx)
		if err != nil {
			return err
		}
		conns = append(conns, conn)
		var tables int
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
			return err
		}
	}
	return nil
}

// tightenDataDir reports a data directory the rest of the machine can get into,
// and then narrows it.
//
// os.MkdirAll cannot do this job, which is why this exists next to it. The mode
// it is given is masked by the process umask, and it is a no-op on a directory
// that already exists — and existing already is the normal case rather than the
// exception, because the add-on's /data is a mount this server never created. A
// directory that arrived world-readable would otherwise keep that mode for the
// life of the install while dataDirMode's comment claimed the opposite.
//
// Reporting comes before repairing, and is half the point. A directory that has
// been standing open since the install may have been read already, and the
// index is not the only thing in it — cmd/mediaserver keeps the stream-URL
// signing key there too. Whoever sees this line is the only one who can judge
// whether that key needs replacing.
//
// firstRun is true when none of the index names, and nothing at
// Options.PriorState, existed before Open, and then that report is made at info
// rather than warn: nothing of this server's was in the directory yet —
// cmd/mediaserver creates the signing key only after Open returns, and names it
// in PriorState so that a key surviving a deleted index still counts (#736) —
// and the add-on supervisor creates /data at 0755, so the
// warning would otherwise greet every install. It changes what is said and
// nothing else — the narrowing, the read-back and every refusal are the same.
//
// Bits are cleared rather than the mode being forced to dataDirMode. Forcing
// would widen a directory somebody deliberately left at 0700, and reporting a
// problem nobody has is worse than saying nothing.
//
// Which bits is dataDirMode's answer read backwards, and dataDirTightenMask is
// where it is written down: 0750, so the group may look in and may not write,
// and everyone else is out. Group *write* is in scope even though group read is
// not, and that is the load-bearing half — somebody who can write into this
// directory can plant a symbolic link, or a named pipe, where the write-ahead
// log or the signing key goes — which is the attack every O_NOFOLLOW and every
// O_NONBLOCK in this package and in cmd/mediaserver is there to survive.
// Narrowing the directory is what stops that attack being available at all.
//
// Which is why this function, alone among the three that touch a mode here, can
// fail the boot. It returns ErrDataDirWritable when the directory is writable by
// somebody other than its owner — dataDirRefuseMask, which is narrower than what
// is cleared and records why — and there are two routes to that answer, because
// there are two ways to end up holding a mode. The ordinary one is the mode that
// survived the chmod below. The other is the mode read over the path when the
// directory could not be opened to read one through a descriptor at all. Every
// other outcome returns nil, including a chmod that failed on a directory nobody
// but its owner can write to anyway.
//
// It also returns ErrDataDirWritable, before any of that, when the directory is
// owned by somebody other than this process and root, on either route: the mode
// cannot narrow an owner's own bits, so that owner can plant whatever the mode
// says. foreignOwner records the deployment that produces it.
//
// The mode that survived is what decides, never the chmod's own error, and the
// two differ in both directions. A chmod that fails with EPERM on a root-owned
// 0755 mount has left nothing dangerous behind. A chmod that *succeeds* on
// exFAT, or on a CIFS mount with a forced dmask, has changed nothing at all —
// those filesystems accept the call and keep the mode they were mounted with,
// and they are exactly the hosts most likely to be wide open. So the answer is
// read back rather than inferred, from the descriptor already held: re-opening
// the path to check would be the second resolution the top of this function
// refuses to make.
//
// The other ways out do not refuse, and each for its own reason rather than by a
// blanket rule. A failed chmod is warned about and decides nothing. A stat that
// fails before the chmod returns in silence, because nothing at that point has
// established the directory is open to anyone. A stat that fails after it is the
// exception in the other direction, and plantableAfterRepair is where that
// argument lives, next to the table that holds it to it.
//
// A directory that cannot be opened at all is the one that costs a second path
// resolution. The mode goes unread through the descriptor, and refusing every
// mode this process cannot read would refuse mostly directories that are fine —
// but leaving it there would be worse than untidy, because "unreadable" is a
// mode an attacker can choose. A directory at 0333 is create-and-traverse for
// everybody and readable by nobody, which fails the open while leaving every one
// of these four names plantable. So that branch lstats the path, which needs
// only search on the parent, and refuses if what it finds is plantable. It is
// admissible there and nowhere else in this function for one reason: it can add
// a refusal and can never remove one.
//
// What that costs, said plainly rather than left for a household to discover: a
// data directory whose mode nobody can change, or nobody can read, stops the
// server every time it starts, and behind the add-on supervisor that is a
// restart loop. Why that is a trade worth making is argued in the package
// documentation, under "Why either of these refuses a boot"; what bounds it is
// ADR 0009's Consequences — an add-on /data and
// a directory this server created are both outside the refusal, so what is left
// is the class of host where the index could not have been trusted anyway. The
// mechanism under that second bound is pinned by a test rather than by this
// sentence: plantableDataDir's table carries the 0700 row and says why.
//
// The way out needs no code and no flag: --data-dir, or MEDIAPLAYER_DATA_DIR,
// pointed at a directory this server owns, which the returned error says. Not a
// setting to proceed anyway — that would be one whose only function is to reopen
// this hole, and the household that would reach for it is the one that should
// not.
//
// The context is carried for the log records this function, tightenIndex and
// tightenIndexFile emit, and for nothing else. It cancels no syscall here, and
// that is not a quibble in this package: tightenIndexFile opens with O_NONBLOCK
// precisely because no context cancels an open(2) parked in the kernel, so a
// reader who took the parameter for a cancellation channel would have it exactly
// backwards. None of the three consults ctx.Err() either, and that is a decision
// rather than an omission — a boot cancelled half way through must not skip a
// chmod that closes a hole it has already reported.
//
// Threaded because log/slog ships the *Context forms for this, passing the
// context to the handler rather than treating it as a signal, and because the
// packages in this tree that log inside an operation use them. What it buys is
// prospective: the handlers cmd/mediaserver installs are the stdlib's JSON and
// text ones, which discard the context, so nothing is correlated today. It is
// what makes a handler that reads a boot or trace identifier a change in one
// place rather than in eight.
func tightenDataDir(ctx context.Context, logger *slog.Logger, dir string, firstRun bool) error {
	// Opened and then narrowed through the descriptor, so that the mode reported
	// below and the mode repaired are the same directory's; an os.Stat and an
	// os.Chmod over the path are two resolutions with a window between them.
	//
	// Without O_NOFOLLOW, unlike every other open in this package. A data
	// directory that is itself a symbolic link is an ordinary deployment — a
	// /data pointing at whichever volume the household actually has — and the
	// MkdirAll above has already followed it, as every later open of a file
	// inside it will. Refusing it here would leave the real directory loose
	// forever to defend a path this process trusts anyway. The links that are
	// refused are the ones *inside* it, where nothing legitimate puts one.
	// O_DIRECTORY is what keeps that concession to directories: it is the
	// difference between following a link to the volume the household chose and
	// following one to a file somebody else did.
	file, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY, 0) //nolint:gosec // the operator's configured data directory, never derived from a request
	if err != nil {
		// Reported rather than swallowed. MkdirAll has just succeeded on this
		// path, so "not there" is not among the reasons left — what is left is a
		// directory this process cannot open or a path that stopped being one,
		// and both mean the mode below went unchecked.
		logger.WarnContext(ctx, "the data directory could not be opened to check its "+
			"permissions; its mode has been left as it is", "path", dir, "error", withoutPath(err))
		// Why an unreadable directory is judged rather than warned about is this
		// function's doc comment, and the package's. What belongs here is which
		// call answers it and why this is the one place allowed to make it: the
		// mode is read over the path, which needs no more than search on the
		// parent and so answers where the open did not.
		//
		// That is the second resolution the top of this function is written to
		// avoid, and it is admissible on this branch alone because this branch can
		// refuse the boot and can never permit one. A name swapped between the
		// failed open and this stat can add a refusal that was not earned; it
		// cannot take one away.
		//
		// os.Stat and never os.Lstat, which is the one call in this function where
		// the difference decides a boot. The open above follows a symbolic link on
		// purpose — a /data pointing at whichever volume the household has is an
		// ordinary deployment — so this has to follow the same one, or it reads the
		// link instead of the directory. On Linux a link's own mode is lrwxrwxrwx
		// whatever the umask, so an lstat here would answer "plantable" for every
		// symlinked /data whose target this process cannot open, refuse a boot that
		// should have gone ahead, and advise a chmod that follows the link and so
		// can never change what an lstat reports. That is a restart loop on the
		// deployment target and nowhere else: darwin masks a link's mode down to
		// 0755, which this predicate does not catch, so it would never show up on
		// the machine the change was written on.
		found, statErr := os.Stat(dir)
		if statErr != nil || !found.IsDir() {
			// Two ways to decline, and the second one is worth naming: if the path
			// is no longer a directory, nothing can be planted beside an index in it
			// and the opens after this one will fail on their own terms. Refusing
			// here would report "writable by others" about something that is not a
			// directory, which sends an operator after the wrong fault.
			return nil
		}
		// The owner is judged on this branch for the same reason the mode is: it
		// can add a refusal and never remove one. Ahead of the mode test so a
		// foreign directory is told to chown rather than chmod, which cannot clear it.
		if uid, foreign := foreignOwner(found.Sys()); foreign {
			return refuseForeignDataDir(dir, uid)
		}
		if !plantableDataDir(found.Mode()) {
			return nil
		}
		return refuseWritableDataDir(dir, found.Mode())
	}
	defer file.Close()

	found, err := file.Stat()
	if err != nil {
		// Silent, as tightenIndexFile is: a stat that fails on a descriptor
		// already opened says nothing actionable. nil rather than a refusal —
		// nothing here has established that the directory is open to anyone, and
		// the post-chmod stat below is the one that answers differently.
		return nil
	}
	// Ahead of the clean-mode return and the chmod, because neither can help:
	// a directory at 0700 owned by a third uid is clean by its mode and still
	// plantable by its owner, and no chmod takes the owner's bits away.
	if uid, foreign := foreignOwner(found.Sys()); foreign {
		return refuseForeignDataDir(dir, uid)
	}
	// dataDirTightenMask is group-write plus everything for everyone else — the
	// complement of dataDirMode's 0750. Deliberately not whether the mode equals
	// dataDirMode exactly: a directory at 0700 is already private and churning it
	// toward 0750 would report a problem nobody has.
	//
	// INVARIANT: this return is the only way out for a clean directory, so the
	// refusal below sits behind it — which is sound only because
	// dataDirRefuseMask is a subset of dataDirTightenMask. Its declaration builds
	// the wider mask out of the narrower one to keep that true by construction;
	// break the relation and this line silently stops refusing.
	perm := found.Mode().Perm()
	if perm&dataDirTightenMask == 0 {
		return nil
	}
	// The level turns on firstRun; see the doc comment. A key or a cache left
	// behind by a deleted index makes this a warning (Options.PriorState). What
	// the first-run test still cannot see is a directory emptied of all of it: a
	// write bit is how somebody else could have removed every name and made this
	// look like a first run, and this line does not say so. The refusal below
	// still stops a write bit that survives.
	if firstRun {
		logger.InfoContext(ctx, "narrowing the data directory, which this server is setting up for "+
			"the first time; nothing of its own was in it yet",
			"path", dir, "mode", fmt.Sprintf("%#o", perm))
	} else {
		logger.WarnContext(ctx, "the data directory is open to the rest of this machine; "+
			"tightening it now, but "+
			"treat what is in it as exposed. It holds the index of what the household watches, and the "+
			"stream-URL signing key, which is a credential",
			"path", dir, "mode", fmt.Sprintf("%#o", perm))
	}
	// The setuid, setgid and sticky bits are carried across rather than dropped.
	// Perm() masks them off, so narrowing the permission bits alone would silently
	// un-setgid a directory an operator set up for group inheritance, or unstick a
	// shared one — a change nobody asked for, reported by a line that says only
	// that the mode was tightened.
	keep := found.Mode() & (os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if err := file.Chmod(keep | (perm &^ dataDirTightenMask)); err != nil {
		// Still reported, because the errno is what tells an operator whether this
		// is an ownership problem or a filesystem that has no modes to set. It
		// decides nothing, and there is deliberately no return here: the read-back
		// below is what decides, in both directions.
		logger.WarnContext(ctx, "tightening the data directory failed", "path", dir,
			"error", withoutPath(err))
	}

	survived, restatErr := file.Stat()
	// Zero when the read-back failed, and the guard is load-bearing rather than
	// tidy: every os.File.Stat in the standard library hands back a nil FileInfo
	// alongside its error, so survived.Mode() on that path is a panic on a boot
	// this function exists to let through. Passing zero is safe because the
	// judgement below does not read survived when restatErr is set — never
	// because zero happens not to be plantable.
	// Nothing exercises this branch: no test can make a live descriptor's fstat
	// fail, so scenario 38 stages restatErr for the callee and not for this.
	var survivedMode fs.FileMode
	if restatErr == nil {
		survivedMode = survived.Mode()
	}
	if mode, plantable := plantableAfterRepair(found.Mode(), survivedMode, restatErr); plantable {
		return refuseWritableDataDir(dir, mode)
	}
	return nil
}

// plantableAfterRepair reports the mode that stops the boot, and whether one
// does, once the chmod above has been attempted.
//
// Its own function because it is the one decision in tightenDataDir that no
// portable test could reach: refusing on the mode that survived needs a chmod
// that fails on a directory this process can still read, which nothing but
// darwin's immutable flag lets a test stage. tighten_unix_test.go's
// out-of-scope notes record the three routes to that state and why the other
// two are closed to a test. Over two modes and an error it is a table instead,
// and scenario 38 there is that table.
//
// survived is read only when restatErr is nil; the caller passes a zero mode
// with a non-nil one, having no mode to pass. A repair whose result cannot be
// seen is not a repair, so what answers then is the mode already found wanting —
// re-tested rather than refused outright, because reaching here means only that
// the wider mask was dirty, and a root-owned 0755 mount trips that without ever
// having been plantable.
//
// It is the mode that stands that decides, never the one that was found, and
// that matters in both directions. A chmod that took some of the bits and not
// all of them has to be named at what is left, because the message tells an
// operator what to chmod. A directory another process widened between the chmod
// and the read-back has to be refused at what it was widened to, even though
// what this function found was not plantable at all.
//
// The whole fs.FileMode is carried through rather than Perm(), because
// refuseWritableDataDir prints dtrwxrwxrwx where a plain directory prints
// drwxrwxrwx, and dataDirRefuseMask spends a paragraph on why the sticky bit is
// not an exemption.
//
// The fallback higher up does not come through here, and the boundary is worth
// naming. That one judges a mode read over the path with no repair attempted,
// so where its stat fails there is no mode to fall back on and it declines
// instead of refusing — the opposite polarity. Two questions, and folding them
// together would cost the asymmetry both are written to keep.
func plantableAfterRepair(found, survived fs.FileMode, restatErr error) (fs.FileMode, bool) {
	// Initialised from found and overwritten, rather than the other way round, so
	// that survived is never named on the path where the caller had no mode to
	// give. The guard here mirrors the one at the call site, which is what keeps
	// the two from drifting apart.
	judged := found
	if restatErr == nil {
		judged = survived
	}
	if plantableDataDir(judged) {
		return judged, true
	}
	return 0, false
}

// plantableDataDir reports whether mode leaves the data directory open for
// somebody other than its owner to create a name in it — which is the
// precondition for every planted path refusePlantedIndex exists to refuse.
//
// It takes a whole fs.FileMode and masks it itself, because that is what its
// callers hold: every one of them has just come from a Stat or an Lstat, and
// asking each to spell Perm() at the call site would put the same expression in
// three places to no end. Nothing turns on the masking — Go's type bits sit far
// above 0o022 and could not reach the answer — so it is a convenience and not a
// guard, which is worth saying because the sticky bit looks like it ought to
// matter here and does not. dataDirRefuseMask records why.
//
// "Somebody other than its owner" is the whole of its question: an owner who is
// neither this process nor root is foreignOwner's to refuse, not this.
func plantableDataDir(mode fs.FileMode) bool {
	return mode.Perm()&dataDirRefuseMask != 0
}

// foreignOwner reports the uid owning the data directory or one of the index
// files, and whether that owner is somebody other than this process and root.
//
// tightenDataDir asks it of the data directory and refusePlantedIndex of each
// index file (#706), with the same answer for root, so the rule is one
// function rather than two.
//
// The half of the refusal mode bits cannot answer. plantableDataDir asks
// whether anyone *besides the owner* can create a name here, and narrowing the
// group and other bits never touches the owner's own — so when the owner is a
// third, unprivileged uid, that uid keeps create-and-unlink whatever the mode,
// and can plant the hot index.db-journal the refusal exists to keep out. The
// shape is a /data bind-mounted from a host directory an ordinary host account
// owns, with this server running as root inside the container. Root and this
// process are the two owners whose write bit is no wider than this server's
// own: root can write anywhere regardless, and this process is the one being
// protected.
//
// sys is fs.FileInfo.Sys(), taken as such so the decision is a table and not a
// second uid. It fails closed, as openSigningKey's owner check does in
// cmd/mediaserver: an owner that cannot be read is not an owner that is fine,
// and on the two platforms this builds for the assertion always holds, so the
// closed branch costs nobody a boot. The uid returned with a failed assertion
// is zero and means nothing.
//
// What it costs is a boot on hosts where the owner only looks foreign: an NFS
// export with root_squash, where root's mkdir comes back owned by the overflow
// uid, or a user-namespaced container showing a host uid as that same overflow
// uid. Behind the add-on supervisor that is a restart loop, and it is the same
// trade the mode refusal makes — the index on such a directory could not be
// vouched for either. The add-on's own /data is root-owned and outside it.
func foreignOwner(sys any) (uid uint32, foreign bool) {
	stat, ok := sys.(*syscall.Stat_t)
	if !ok || stat == nil {
		return 0, true
	}
	// Root passes here and not in openSigningKey: root may provision /data, and a
	// root-owned index file grants root nothing it lacks (#706) — root can write it
	// whoever owns it — while a root-owned key is still not this server's.
	return stat.Uid, stat.Uid != 0 && int(stat.Uid) != os.Geteuid()
}

// createIndexOwnerOnly creates an empty index.db at indexFileMode when nothing
// stands at path, so SQLite opens a file that was never wider than that.
//
// Left to SQLite, a fresh index.db arrives at 0644 less the umask, and its -wal
// and -shm copy the database file's mode when SQLite creates them. tightenIndex
// narrows all three, but only after migrating, and dataDirMode leaves group
// search on the directory: a member of the server's group could open the index
// in that window and keep the descriptor past the fchmod (#737). An empty file
// is a valid empty database to SQLite, so creating it first changes nothing
// else.
//
// O_EXCL makes it a no-op on an index that already exists, and with O_CREAT it
// never follows a link standing at path; O_NOFOLLOW says so as well. Every error
// is ignored: an existing file is the ordinary case, and any other failure to
// create here is one the writer's own open meets a moment later and reports
// through Open's usual path, so reporting it here too would only change which
// step gets the blame.
func createIndexOwnerOnly(path string) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, indexFileMode) //nolint:gosec // index.db under the configured data directory, never derived from a request
	if err == nil {
		file.Close()
	}
}

// ownedByThisProcess reports whether the file whose fs.FileInfo.Sys() is sys
// belongs to this process's effective uid.
//
// Unlike foreignOwner, root is not exempt: the supervisor may create
// /data as root, but nothing but this server creates an index file, so a
// root-owned one is not this start's own. It fails closed the same way — an
// owner that cannot be read (a nil Sys(), a nil *syscall.Stat_t, or any other
// type) is not this process.
func ownedByThisProcess(sys any) bool {
	stat, ok := sys.(*syscall.Stat_t)
	return ok && stat != nil && int(stat.Uid) == os.Geteuid()
}

// refuseForeignDataDir builds the error that stops the boot over a data
// directory owned by somebody other than this server and root.
//
// ErrDataDirWritable and not a sentinel of its own: the directory is writable
// by somebody other than this server — its owner — which is exactly what that
// error reports, and a caller that already handles the one refusal handles
// this. The message is what differs, because the repair does. A chmod changes
// nothing here; the owner's write bit is the problem and no mode removes the
// owner. What clears it is a chown to the uid this server runs as, or another
// data directory.
func refuseForeignDataDir(dir string, uid uint32) error {
	euid := os.Geteuid()
	// Quoted for a shell, as refuseWritableDataDir's chmod is and for its reason.
	return fmt.Errorf("%w: %s is owned by uid %d, which is neither root nor the user this server "+
		"runs as (uid %d) — its owner can create a name in it whatever its mode, and a rollback "+
		"journal planted at index.db-journal is played back into the index on the next start, so "+
		"what the index says about the household, its devices and where its library lives stops "+
		"being this server's to vouch for. Run `chown %d %s` as root, or point --data-dir "+
		"(MEDIAPLAYER_DATA_DIR) at a directory this server owns",
		ErrDataDirWritable, dir, uid, euid, euid, shellQuote(dir))
}

// refuseWritableDataDir builds the error that stops the boot over a data
// directory anyone can write to.
//
// Its own function because the message is long and there are two call sites, and
// long for a reason: cmd/mediaserver prints what Open returns to stderr rather
// than through the logger, so this sentence stands alone in front of whoever has
// to fix it. The warning above it names the mode as it was *found*, which is what
// says how long the exposure ran; this names the mode that is still there, which
// is what a chmod has to change.
func refuseWritableDataDir(dir string, mode fs.FileMode) error {
	// The whole mode rather than Perm(), matching refusePlantedIndex: dtrwxrwxrwx
	// and drwxrwxrwx are different findings, and the sticky one is the case
	// dataDirRefuseMask spends a paragraph explaining is not an exemption. An
	// operator shown a bare 0777 cannot tell that theirs was the case considered.
	//
	// The path is quoted in the command and bare in the sentence. Bare is right
	// for reading; quoted is right for the one string in this tree written to be
	// pasted into a shell, where a data directory under /Volumes/My Media would
	// otherwise chmod two paths that are not this one. shellQuote and not %q,
	// which quotes for Go and not for sh.
	//
	// Two of the three modes in here are formatted rather than spelled. dmask and
	// fmask name the bits a mount *removes*, so each is the complement of the mode
	// this server wants the filesystem to present — 0o777 &^ dataDirMode for the
	// directory, 0o777 &^ indexFileMode for the index — and building them from those
	// two constants is what stops the remount advice drifting away from what the
	// code goes on to enforce.
	//
	// Anchored on dataDirMode and not on dataDirTightenMask, which holds the same
	// 0o027 today and reads as the more obvious source. That equality is an
	// agreement between the two and not a definition: dataDirTightenMask is built as
	// dataDirRefuseMask | 0o005, so widening the refusal would move it, and the
	// remount would quietly stop describing the mode the directory is meant to end
	// up at. The complement of the target is what a mount option actually means.
	//
	// The third is still spelled out: g-w,o-w is dataDirRefuseMask written the way
	// chmod takes it, and nothing here turns 0o022 into that. Scenario 39 derives
	// it from the constant and matches it against this message, so moving the mask
	// without moving the text is a red build rather than a chmod that does not clear
	// the refusal it explains.
	//
	// The chmod and the remount name different masks on purpose. The command clears
	// dataDirRefuseMask alone — the two write bits a boot is refused over — while the
	// mount options describe dataDirMode, the wider floor this server narrows to
	// when it can. dataDirRefuseMask's declaration spends a paragraph on why the line
	// goes there; the gap between them is reasoned, not a mismatch to tidy up.
	return fmt.Errorf("%w: %s is %s and this server could not narrow it — a directory anyone on "+
		"this machine can create a name in is one where the index, and the stream-URL signing key "+
		"beside it, can be replaced under the server between one syscall and the next; a rollback "+
		"journal planted at index.db-journal is played back into the index on the next start and "+
		"then deletes itself, so what the index says about the household, its devices and where "+
		"its library lives stops being this server's to vouch for. Run `chmod g-w,o-w %s` as its "+
		"owner, or point --data-dir (MEDIAPLAYER_DATA_DIR) at a directory this server owns. On a "+
		"filesystem that carries no Unix mode — exFAT, or a CIFS mount — the chmod is accepted and "+
		"changes nothing: remount it with dmask=%04o,fmask=%04o, or put the data directory on a "+
		"filesystem that has modes. On a volume with NFSv4-style access control lists the mode is "+
		"not the whole story either, and an entry granting another user write has to go as well",
		ErrDataDirWritable, dir, mode, shellQuote(dir),
		0o777&^dataDirMode, 0o777&^indexFileMode)
}

// shellQuote wraps s so that a shell reading it sees one word, whatever is in
// it.
//
// Single quotes and not %q, which is the tempting one and the wrong one: %q
// quotes for Go, and what it produces is a double-quoted string in which $, a
// backtick and ! are all still live to a shell — so a data directory at
// /data/$USER/db would be pasted as a chmod of some other path entirely, which
// is the failure the quoting is here to stop. Inside single quotes sh treats
// every byte literally and the only character that needs handling is the single
// quote itself, closed and reopened around an escaped one in the usual way.
//
// It exists for the remediation commands in refuseWritableDataDir,
// refuseForeignDataDir and refuseForeignIndexFile, the only text this package
// writes to be pasted into a terminal. Nothing else here should grow a shell
// command without asking whether it belongs in a message at all.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// indexPaths returns the index and the three names SQLite may use beside it.
//
// More than one because the write-ahead log holds the same pages the database
// does, the shared-memory file indexes them, and the rollback journal holds
// them too on any mount that cannot give WAL its shared memory; acting on
// index.db alone would satisfy the sentence and none of the point. None of the
// three exists for long — the two WAL companions live only while a connection
// is open, and SQLite checkpoints and unlinks them when the last one closes,
// while the journal lives only for a write transaction — so a missing one is
// the ordinary case wherever this list is walked.
//
// That lifecycle belongs to the name and not to whatever stands at it, which is
// worth recording because it is the thing a scenario staged against these paths
// ends up measuring. A named pipe left at index.db-wal beside a database that
// already holds pages is opened as though it were the log and stands there: reads
// taken over the handle answer from the index behind it, every write fails with
// SQLITE_IOERR_WRITE because a log frame goes out through pwrite and a pipe is
// not seekable, and the name is unlinked at the same last close an ordinary
// companion is. What reaches that unlink is a checkpoint that finds nothing to
// copy — a pipe reports a size of zero, so no frame is ever read out of it, the
// passive checkpoint returns OK, and the delete behind it is taken. So a plant
// found gone after an open of a database holding pages is evidence that
// something closed the handle, not that the open removed it.
//
// What decides that is the page count, and the page count is the file size
// rounded up: an index.db of one byte already has a page. So the name is deleted
// during the open in exactly one case, a database of zero length — a first run,
// or a file left empty behind it. Everything larger takes the branch above,
// truncated or not. Where the delete is taken, a pipe planted at the name is
// replaced by an ordinary log with the handle still live and the writes above
// succeed.
//
// A pipe with a live writer behind it changes none of that, which is worth
// recording because it is the version of the plant that sounds dangerous. Fed a
// valid write-ahead log header, the name is still opened as the log, reads still
// answer from the index behind it, and the header is still sitting in the pipe
// afterwards — measured by priming it with exactly one header and reading the
// same bytes back with the handle still live. Nothing is consumed because
// nothing is read: the frame count comes from a size, and a pipe reports zero.
// So there is no route from a written pipe to a page in the index, which is the
// thing that would have made this worse than a nuisance, since everything above
// this package trusts what the index says.
//
// Measured on darwin with refusePlantedIndex's regular-file branch removed, so
// that the open is reached at all. That carries to the add-on's linux/arm64
// despite being a different translation of the driver: the two targets get
// separate files for the functions this rests on, and they differ only in the
// errno accessor and in which memcpy variant is called.
//
// One list rather than two literals, because the paths that are refused before
// the open and the paths that are narrowed after it have to be the same set. A
// path added to one and not the other would be a hole nobody could see from
// either site, and index.db-journal is the worked example: it was left out of
// this list on the argument that journal_mode=WAL makes it a name SQLite never
// uses, and that argument is wrong in a way neither site could show. The name
// is not reached through the journal mode at all. Every connection's first read
// transaction takes the pager's shared lock, and the first thing that lock does
// is probe for a hot journal — before it opens the write-ahead log, and so
// before it can know the database is in WAL mode at all. On a database that
// already holds pages the probe opens the name read-only, with no O_NONBLOCK,
// which is the syscall a named pipe never returns from. That made the journal
// the easiest of these paths to hang a boot with rather than the one that could
// be skipped, because the other three need a pipe that denies this uid a writer
// and this one needs any pipe at all.
//
// Adding it here narrows a rollback journal as well as refusing a planted one,
// and that is a by-product rather than a second purpose — a thin one, worth
// discounting rather than claiming. The tightening pass walks this list once,
// just after migrating, and a journal exists only while a write transaction is
// open, so that pass will normally find nothing at this name to narrow. One
// created after the pass is not left bare, though nothing here reaches it:
// SQLite creates a journal with the mode of the database file itself, so it
// carries whatever index.db carries by then — the 0600 the pass put there, or
// whatever the pass could not change.
//
// The suffixes are written out rather than named by a constant. They are
// SQLite's, not this package's, and a constant here would read as though this
// package got to choose them. The one name that cannot be written out is the
// master journal, whose suffix carries eight random characters — it is only
// ever created for a transaction spanning attached databases, and this package
// never issues ATTACH.
func indexPaths(path string) []string {
	return []string{path, path + "-wal", path + "-shm", path + "-journal"}
}

// refusePlantedIndex fails the open if the index, or any of the names SQLite
// uses beside it, is anything but an ordinary file: a symbolic link, or a named
// pipe, a directory, a socket, a device node.
//
// These are two of the three states in this package deliberately worth stopping
// a boot for — the third is the data directory itself, above — and the asymmetry
// with the file tightening below is the point. A mode on the index that this
// process cannot change is somebody else's to fix and no reason to leave a
// household without a media server. Neither of these is anybody's accident —
// nothing in this tree ever creates one at these names — and there is no
// degraded mode worth having for either.
//
// They are worth stopping for differently, which is why they answer with
// different sentinels. A link is followed, and the boot then goes on writing
// the household's index into a file somebody else chose, as this server's uid,
// every time from now on. A pipe is followed nowhere: the boot stops inside
// open(2) waiting for a writer that never comes, and no context cancels a
// syscall parked in the kernel. The pipe is the harder of the two to be on the
// receiving end of, because it produces no evidence at all — behind the add-on
// supervisor it is a container that hangs with an empty log, where the link at
// least leaves a file to find.
//
// How easily a pipe reaches that open is not the same at all four names, and
// the difference is worth carrying rather than generalising away. At the index
// and at both WAL companions the driver opens O_RDWR first, which a FIFO
// answers immediately, so only a pipe denying this uid a writer of its own
// reaches the read-only retry that blocks. The rollback journal has no such
// step: the hot-journal probe opens that name read-only outright, so a pipe
// anybody can write to is enough — provided the database already holds pages,
// because beside a zero-page one the probe deletes the journal rather than
// opening it. The name whose absence from this list was argued hardest turned
// out to be the cheapest of the four to hang a boot with.
//
// That probe runs once per connection rather than once per boot, which is why
// it matters where connections are created. It is guarded on the pager having
// no write-ahead log open yet, and a connection's first read transaction is the
// only time that holds. Every connection either pool holds is created inside
// Open, and materialiseReaders gives each reader its first read there, so the
// probe runs only inside Open, in the window described below, and never for a
// request.
//
// A path that cannot be checked at all fails the open as well, but as an
// ordinary fault: the error is wrapped rather than carrying either sentinel, so
// a caller can tell a planted path from a directory this process cannot search.
//
// It has to happen here rather than being left to the driver, which looks like
// it already does the job and does not. modernc.org/sqlite passes O_NOFOLLOW on
// every file it opens, the journal's read-only probe included, but it
// canonicalises the main database's name first — its unixFullPathname readlinks
// every element of the path, the last one included — so the flag lands on the
// link's target and the link is followed. The names beside it are derived from
// that resolved name and do reach an open that refuses them, which arrives as
// "unable to open database file" once index.db has been created. So the database
// is followed, the rest are refused opaquely, and both facts belong to the
// driver version go.mod pins rather than to this package. Taking the check here
// makes the guarantee this package's own and the message an operator's. The
// driver has no regular-file gate either, and what it does with a pipe is worse
// than what it does with a link: it does not refuse it, it waits on it.
//
// os.Lstat rather than the O_NOFOLLOW open tightenIndexFile uses, which is not
// the inconsistency it looks like. That function opens because it fchmods what
// it opened: the descriptor is what keeps the file it checked and the file it
// changed the same one. This function changes nothing and hands onward a path,
// because database/sql and this driver accept a DSN and never a descriptor — so
// an open would buy nothing, while costing an errno table to read the answer
// out of (ELOOP on Linux and Darwin, EMLINK on the BSDs, and an unrecognised
// errno falling into whichever branch is the default).
//
// It is also the cheapest way to reach the second refusal, though not the only
// one — tightenIndexFile meets a FIFO without waiting on it, so the claim to
// avoid is that lstat is the only thing that can. lstat(2) resolves every
// component but the last and reads that last one's own inode; it never opens
// the file, so a FIFO with no writer answers as quickly as a regular file does.
// An open would have to pass O_NONBLOCK and then fstat what it got, because a
// non-blocking open of a FIFO succeeds rather than refusing and the descriptor
// is the only thing left to ask about the file type — strictly more machinery
// for the same answer. It would also open a device node this function only
// wants to identify, and opening one is not free of consequence.
//
// What this package genuinely cannot do is ask for O_NONBLOCK on the open that
// matters. The driver takes a DSN and opens the path itself, with flags
// belonging to the version go.mod pins, so a check that runs before it is the
// only place the file type can be read at all.
//
// Not filepath.EvalSymlinks either. It resolves every component, and only the
// last one is in question here: a /data that is itself a link to whichever
// volume the household has is an ordinary deployment that tightenDataDir
// documents and follows on purpose. On darwin it would also rewrite every path
// under t.TempDir, which lives below /var — a link to /private/var.
//
// # Why this refusal is worth a boot
//
// Refusing here is a deliberate exception to a rule internal/config states and
// most of this tree follows: the add-on supervisor restarts a container that
// exits, so refusing to start over a bad input turns one wrong value into a
// restart loop. The package documentation makes the case for departing from it
// under "Why either of these refuses a boot", naming the other places that
// follow the rule and the availability the two exceptions spend; ADR 0009 behind
// it records the alternatives that were rejected. tightenDataDir is the other
// exception and records its own half.
//
// What belongs to this function rather than to that argument is what booting
// instead of refusing actually did. The server came up on the plant, answered
// reads from the index behind it, could not write at all, and unlinked what it
// had been running on when its last connection closed — indexPaths records that
// sequence and the measurements behind it. What it leaves an operator is the
// argument for this branch: a server that looked healthy, could not scan, and
// destroyed the evidence on the way out.
//
// The way out is to take away what was planted, or to point --data-dir
// (MEDIAPLAYER_DATA_DIR) at a directory that has none. There is no mode to
// repair here, unlike tightenDataDir's refusal — what stands at these names is
// not this server's to delete.
//
// # What this does not close
//
// The check and the open behind it are two resolutions of the same name with a
// window between them, and nothing here can make them one: the driver takes a
// path. What it converts is the shape of the exposure — from a link planted
// once and followed by every boot after it, to a window an attacker has to hit.
//
// That window is Open itself, not the life of the process. Every connection
// either pool will hold is opened inside Open, between this check and the seal,
// and once Open returns nothing in the process resolves these four names to
// open them again — see sealedConnector. Inside the window a plant still lands.
// A symbolic link swapped in at index.db while the writer migrates would put
// the readers opened after it onto another file than the writer's. A
// non-regular plant still parks open(2) as described above, and at -shm — or at
// the -shm beside a link's target, which is derived from the resolved name — it
// parks while holding the driver's process-wide unix mutex, which every SQLite
// open and close in the process takes. That is a stall of the whole service,
// not of one connection: nothing else in the binary can open or close a
// database until the pipe gets a writer.
//
// After Open, what SQLite still does by name is lookups and unlinks, not opens.
// The writer stats index.db to notice a database moved under it, so a link or
// file swapped in there after boot makes its next write answer
// SQLITE_READONLY_DBMOVED — a loud failure rather than a redirect. And the last
// close at shutdown unlinks -wal and -shm by name. Neither reads a page from
// whatever stands at those names.
//
// The seal has a price, and it is availability. A connection either pool loses
// — closed by database/sql as bad, or wanted beyond what Open gave it — is never
// replaced, so until the process restarts the pool is that much smaller. The
// request that finds it short gets ErrIndexReopenRefused rather than a
// connection opened by a name this process can no longer vouch for, and the
// pool's ceiling drops so that the ones after it queue for what is left. The
// restart that mends it runs this check again first.
//
// The control that removes the attack rather than narrowing it is
// tightenDataDir, which clears group-write so that nobody but the owner can put
// anything at these names, and refuses the boot with ErrDataDirWritable on a
// directory still writable by somebody else once it has tried. This function is
// defence behind that refusal rather than the last line in front of a warning.
//
// What is left over once that control holds is worth naming, because it is not
// nothing — and because this function covers only part of it. A mode widened
// after the directory was narrowed, by its owner or by root, arrives inside the
// window above, or after it, where all it reaches is the lookups and unlinks
// described there. An attacker running as this server's own uid is excluded by no
// directory mode anywhere: for them these four names are as writable as any
// other file this process owns. On a volume with NFSv4-style access control
// lists an entry can grant write with no mode bit set, which the control above
// does not read. In each of those the file type is what this function still
// answers — and file type is all it answers, so an ordinary file planted at
// index.db-journal passes here and is played back into the index. That one is
// not this function's to catch and never was.
//
// And one that sits above all of it rather than beside it: the directory chain
// over the one this package judges. Open creates the data directory with
// MkdirAll, which makes every missing ancestor at the same mode, and then hands
// tightenDataDir the leaf alone. No ancestor is inspected — neither the ones
// MkdirAll created nor the ones that were already there. Somebody who can write
// one of them has no use for these four names at all: they can move the leaf
// aside and leave their own directory where it stood, index and companions
// together, and from the leaf inward the result is exactly what a legitimate
// data directory looks like. What bounds that is the deployment rather than any
// check here — an add-on /data is a supervisor-created volume under a root-owned
// chain — and what is done about it is this paragraph. Walking the chain would
// need an answer for where to stop walking, and a mount point, a container
// boundary and a home directory each give a different one.
//
// A hard link is the one thing it does not tell apart: it does not differ from
// the index by file type or by owner, so it is reported rather than refused,
// by warnLinkedIndex, which Open calls right after this.
//
// # Whose file it is
//
// A regular file owned by somebody other than this process and root is refused
// as well, with ErrIndexForeignOwner (#706), by foreignOwner's rule and
// after the two type checks. Its owner can widen it and rewrite its pages
// whatever tightenIndexFile sets its mode to, and everything above this package
// trusts what the index says, including which filesystem root a library lives
// at — so it is refused the way cmd/mediaserver refuses a signing key under the
// wrong uid. The cost is a boot where an index was restored under the wrong
// uid, which is an ordinary mistake rather than an attack; the message names
// the chown that mends it. A root-owned file passes, because root can write it
// whoever owns it, and reaches tightenIndexFile's warning instead.
//
// It rules on snap, statIndexPaths' answer, rather than resolving the names
// itself, so that warnLinkedIndex can read the very same answer; Open says
// when each snapshot is taken.
func refusePlantedIndex(snap []indexPathStat) error {
	for _, e := range snap {
		p, info, err := e.path, e.info, e.err
		if err != nil {
			// Absent is the ordinary case and the common one: all four paths on a
			// first run, and every name beside the index on every start after a clean
			// shutdown. continue rather than returning early on a missing index,
			// which is the tempting shortcut and the wrong one — a first run is
			// exactly when a planted companion is easiest to leave behind, because
			// there is nothing there yet for it to displace.
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			// No sentinel on this branch, so scenario 19 in linked_unix_test.go pins
			// it by matching "checking the index path": the step name is text a test
			// depends on, which the two branches below are spared by having one.
			//
			// Everything else fails the open. MkdirAll has just succeeded on the
			// parent, so what is left is a directory this process cannot search or a
			// path that stopped being one — states SQLite's own open does not survive
			// either, and a message naming the path it stopped on beats the driver's
			// "unable to open database file".
			return fmt.Errorf("checking the index path: %w", err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			// p, this entry's own name, and not the configured index path: for a
			// companion the two differ, and the file somebody has to deal with is the
			// one beside the index rather than the one that was configured. Reporting
			// the configured path would send an operator to a file that is perfectly
			// fine.
			return fmt.Errorf("%w: %s — nothing here creates a link at that path, and following it "+
				"would put the index somewhere this server was not asked to write; replace it with "+
				"the index itself, or delete it and one will be created", ErrIndexSymlink, p)
		}
		if !info.Mode().IsRegular() {
			// INVARIANT: after the symlink branch rather than before it, and that
			// order is the whole of it: a link is not a regular file either, so this
			// test placed first would answer every planted link with this sentinel
			// and quietly retire ErrIndexSymlink. What an operator does about a link
			// is not what they do about a pipe, so the specific answer is the one
			// checked first. Reversing the two takes scenario 16 in
			// linked_unix_test.go red, and scenarios 21 and 23 in
			// nonregular_unix_test.go pin the same order from the other side.
			//
			// The mode goes in the message because the file type is the whole
			// diagnosis and nothing else reports it: drwxr-xr-x says a directory
			// stands where the index goes, prw-rw-rw- says somebody left a pipe
			// there, and the two have different fixes. p and not the configured
			// index path, for the reason the branch above gives.
			return fmt.Errorf("%w: %s is %s — nothing here creates anything but an ordinary file "+
				"at that path, and SQLite opens whatever the name resolves to: a directory "+
				"answers opaquely once the start is already under way, and a named pipe may not "+
				"answer at all, suspending the boot in the kernel where the supervisor sees only "+
				"a container that never comes up. The mode above says which of them this is; move "+
				"it aside and one will be created, or point the index at a path that is free",
				ErrIndexNotRegular, p, info.Mode())
		}
		// INVARIANT: after both type checks, so that a link or a pipe somebody
		// else owns is still told about as what it is — the type decides the
		// repair, and a chown advised for a link would be followed to its target.
		// foreignOwner's rule and not ownedByThisProcess', so root is
		// exempt as it is for the directory; Whose file it is, above, says why.
		if uid, foreign := foreignOwner(info.Sys()); foreign {
			return refuseForeignIndexFile(p, uid)
		}
	}
	return nil
}

// refuseForeignIndexFile builds the error that stops the boot over an index
// file owned by somebody other than this server and root (#706).
//
// path is the entry's own name, for the reason refusePlantedIndex gives its
// other two refusals: for a companion it is the file that needs the chown. The
// remedy is a chown, never a chmod, because no mode takes the owner's bits
// away; quoted for a shell as refuseForeignDataDir quotes its own.
//
// uid is 0 and meaningless when foreignOwner could not read an owner at
// all, which cannot happen on the two platforms this builds for.
func refuseForeignIndexFile(path string, uid uint32) error {
	euid := os.Geteuid()
	return fmt.Errorf("%w: %s — owned by uid %d, which is neither root nor the user this server "+
		"runs as (uid %d). Its owner can widen it and rewrite its pages whatever this server sets "+
		"its mode to, so what the index says about the household, its devices and where its library "+
		"lives stops being this server's to vouch for. Run `chown %d %s` as root if the file is "+
		"this server's own index restored under the wrong uid, or delete it and one will be created",
		ErrIndexForeignOwner, path, uid, euid, euid, shellQuote(path))
}

// warnLinkedIndex logs a warning for each of the index and the names SQLite
// uses beside it that is a regular file with more than one hard link (#127).
//
// A hard link is a regular file in every field refusePlantedIndex reads, so it
// passes that check. Linked to a file elsewhere, it has this server write the
// index into that file, as this server's uid: the same primitive as a symbolic
// link. It is warned about rather than refused because a second link is also
// what an ordinary backup can leave: a hard-link snapshot of the data
// directory on the same filesystem, such as cp -al, links every live file into
// the snapshot. Refusing that would break a reasonable backup strategy. Linux's
// fs.protected_hardlinks (on by default) already stops an unprivileged user
// linking a file they neither own nor can both read and write, which makes this
// narrower than the symlink case.
//
// Each warning names the file that is linked, which is a companion's own path
// rather than the configured index path when it is the companion that is
// linked. A path that cannot be read, is absent, or is not a regular file is
// skipped in silence: refusePlantedIndex has already ruled on all three. So has
// a platform whose FileInfo carries no *syscall.Stat_t, which neither platform
// this builds for is. Nlink is widened to uint64 because its width varies by
// platform: uint16 on darwin, uint32 on linux/arm64, uint64 on linux/amd64.
//
// Example: an index.db with a second link from a backup directory logs one
// WARN with path=/data/index.db and links=2, and Open goes on to open it.
//
// It reads snap, the same statIndexPaths answer Open handed refusePlantedIndex,
// rather than resolving the names again, so the file warned about is the file
// that was ruled ordinary.
func warnLinkedIndex(ctx context.Context, logger *slog.Logger, snap []indexPathStat) {
	for _, e := range snap {
		if e.err != nil || !e.info.Mode().IsRegular() {
			continue
		}
		if stat, ok := e.info.Sys().(*syscall.Stat_t); ok && stat != nil && stat.Nlink > 1 {
			// "more than one hard link" is the text scenarios 244 to 246 and 249 in
			// linked_unix_test.go find this record by; see hardLinkWarningText.
			logger.WarnContext(ctx, "an index file has more than one hard link; if nothing here made "+
				"the other, such as a link-based backup, it may be a file somebody else wants this "+
				"server to write into. Check what else shares it, or copy the index to a fresh file",
				"path", e.path, "links", uint64(stat.Nlink))
		}
	}
}

// tightenIndex narrows the index and the names SQLite uses beside it, reporting
// any that were readable beyond their owner.
//
// existed is existingIndexPaths' answer, taken before Open created anything,
// and decides per name whether a loose mode is warned about or only noted. A
// name missing from it is one this start created.
//
// A path that is not there is skipped in silence, for the reason indexPaths
// gives: three of the four are usually absent, and the rollback journal is
// absent even on the boot where it matters. One pass cannot be what covers that
// name — this runs once, just after migrating, and a journal exists only while a
// write transaction is open, so by the time this walks the list the migration's
// own is long committed. What protects that name is the directory mode, not this
// function.
//
// The context reaches tightenIndexFile's log records and nothing else; see
// tightenDataDir for why it is threaded and what it does not do.
func tightenIndex(ctx context.Context, logger *slog.Logger, path string, existed map[string]bool) {
	for _, p := range indexPaths(path) {
		tightenIndexFile(ctx, logger, p, existed[p])
	}
}

// existingIndexPaths reports which of the names in snap were already standing
// before this Open put anything there, keyed by the name.
//
// It is what tells a loose mode this start made from one it found. SQLite
// creates the index and its write-ahead companions at its own 0644 less the
// process umask, which under cmd/mediaserver's 0o027 floor is 0640, and the
// tightening pass narrows them a moment later. Warning that such a file had
// "been readable for as long as it has been there" is a false alarm about a
// file nothing of the household's had been written to, which nobody outside
// this server's group could reach — tightenIndexFile says what that leaves to
// the group. The package documentation, under Permissions, says why a false
// alarm on every first start costs more than it looks. See #734.
//
// Taken before the first open — the writer's, which is what creates these
// names — so that the answer is about what an earlier run, a restore or
// somebody else left behind and never about what this Open created. Open calls
// it ahead of os.MkdirAll too, which creates none of them, so that both
// tightening passes read one answer.
//
// Lstat rather than Stat: a symbolic link at one of these names is something
// standing there, which refusePlantedIndex goes on to refuse, and following it
// would answer about the target instead. An error other than "not there" — a
// parent this process cannot search, say — counts as present, because an
// unanswered question has to fall to the side that still warns.
//
// It reads snap, a statIndexPaths answer Open takes for it alone; see Open for
// why this one cannot be shared with the checks after tightenDataDir.
func existingIndexPaths(snap []indexPathStat) map[string]bool {
	existed := make(map[string]bool)
	for _, e := range snap {
		if !errors.Is(e.err, fs.ErrNotExist) {
			existed[e.path] = true
		}
	}
	return existed
}

// anyPresent reports whether anything stands at any of paths, which Open reads
// from Options.PriorState so that a key or a cache surviving a deleted index
// keeps the start from passing as a first run (#736).
//
// The same rule as existingIndexPaths, for the same reasons: Lstat, so a
// symbolic link counts as standing there even when its target does not, and an
// error other than "not there" counts as present, so a question left unanswered
// falls to the side that still warns.
//
// Example: anyPresent([]string{"/data/stream-signing.key"}) is true when a key
// survived the index, and false on a clean install or for a nil slice.
func anyPresent(paths []string) bool {
	for _, p := range paths {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// indexPathStat is what one os.Lstat said about one of indexPaths' names.
//
// Exactly one of info and err is set, as os.Lstat returns them.
type indexPathStat struct {
	// path is the name that was examined: the index or a companion beside it.
	path string
	// info is the name's own inode, never a link's target; nil when err is set.
	info fs.FileInfo
	// err is why the name could not be examined, fs.ErrNotExist included.
	err error
}

// statIndexPaths takes one snapshot of indexPaths(path): one os.Lstat per name,
// in that order, so a check reading it reports the first bad name the way a
// walk of indexPaths would.
//
// It exists so that checks meant to rule on the same files read the same
// answer instead of each resolving the names again (#798). Lstat for the
// reasons refusePlantedIndex and existingIndexPaths give.
//
// Example: on a first run statIndexPaths("/data/index.db") returns four
// entries, each with err matching fs.ErrNotExist.
func statIndexPaths(path string) []indexPathStat {
	names := indexPaths(path)
	snap := make([]indexPathStat, 0, len(names))
	for _, p := range names {
		info, err := os.Lstat(p)
		snap = append(snap, indexPathStat{path: p, info: info, err: err})
	}
	return snap
}

// exposureAdvice returns what an operator has to assume about an index found at
// perm, which is not the same sentence for every mode the tightening fires on.
//
// nonOwnerPermBits asks whether anyone else had anything at all, and that is the
// right question for whether to repair. It is the wrong question for what to say
// about it: the warning used to answer every mode with "readable", which is
// false of 0620 and worse than useless of any mode carrying a write bit, because
// it tells an operator to worry about disclosure when what they have is an index
// whose contents nobody can vouch for.
//
// A pure function over the mode, so the sentence can be tabled rather than
// staged — scenario 38 makes the same split for plantableAfterRepair, and for
// the same reason: a decision reached through a filesystem is a decision only
// one test can reach.
func exposureAdvice(perm fs.FileMode) string {
	const readable = "treat what the household has watched as having been readable for as long as " +
		"the file has been there"
	const writable = "treat what the index says as having been open to change for as long as the " +
		"file has been there — everything above this package trusts it, including which filesystem " +
		"root a library lives at"

	readBits := perm&nonOwnerReadBits != 0
	writeBits := perm&nonOwnerWriteBits != 0

	switch {
	case readBits && writeBits:
		return readable + ", and " + writable
	case writeBits:
		return writable
	case readBits:
		return readable
	default:
		// Neither, which the mask still fires on: the execute pair is in
		// nonOwnerPermBits and in neither half above. Nothing was reachable through
		// it — an execute bit on a database file grants no read and no write — so
		// there is nothing for an operator to assume, and saying either of the
		// sentences above would invent an exposure to explain a bit that carries
		// none. The repair still happens, because a bit belonging to somebody else
		// has no business being there whether or not it does anything.
		return "nothing was readable or writable through the bits that were set, so this is a " +
			"tidy-up rather than a disclosure"
	}
}

// tightenIndexFile reports one index file reachable by somebody other than its
// owner, and then narrows it.
//
// Through a descriptor rather than through its path, which is the whole reason
// this is not two lines of os.Stat and os.Chmod. Both of those resolve the path
// again and both follow symbolic links, so on a data directory that arrived
// world-writable a link planted at index.db-wal would have this function relax
// a file of somebody else's choosing — and the gap between the stat and the
// chmod is a second window on the same trick. O_NOFOLLOW refuses the link
// outright, and an fchmod cannot be pointed at anything but what was opened.
//
// O_NONBLOCK is what bounds the call. open(2) on a named pipe waits for a
// writer, and no context cancels a syscall parked in the kernel — so a FIFO
// left where the write-ahead log goes would hang the boot rather than cost a
// warning, and the names beside the index are the easiest targets in the tree
// for that because they are usually absent. The mode is only ever narrowed on a regular
// file for the same reason: what the stat below describes is the descriptor,
// not the name.
//
// A symbolic link refused here is reported the same way any other failed open
// is, unlike cmd/mediaserver's key file, which gives one its own line. The
// difference is what the reader is meant to do about it: a planted key file is
// a forged signature and needs the operator to act, while a planted index costs
// this function nothing but the tightening it was going to do.
//
// Both guards stay even though refusePlantedIndex has already turned anything
// at these four paths that is not a regular file into a failed Open. They are not
// redundant: the earlier check and the opens between it and here are separate
// resolutions of the same names, so anything that arrives in between reaches
// this function — O_NOFOLLOW is what keeps an fchmod off a file this server
// never read, and O_NONBLOCK is what keeps this function from becoming the
// place the boot parks instead.
//
// Nothing here fails the boot, and the reason is this function's own rather than
// tightenDataDir's, which does fail it. An index readable beyond its owner is a
// leak that has already happened, and refusing to start does not un-read a page
// anybody has had access to for as long as the file has been there. See
// ErrDataDirWritable for the other half of the asymmetry.
//
// That reasoning covers the read half of the mask and not the write half, which
// is worth admitting rather than leaving a reader to notice. A mode carrying
// group- or other-write is a standing ability rather than a past event, which is
// the shape tightenDataDir refuses a boot over. What makes it a warning here is
// that the fchmod below ordinarily ends it in the same breath — and where the
// fchmod fails, on a file this process does not own, what is left is a warning
// about a capability that still stands. exposureAdvice says so to the operator;
// nothing in this package acts on it, and the control that would is the
// directory mode rather than anything reachable from here.
//
// existedBefore says whether the file was standing before this Open created
// anything. A loose file that was is warned about with exposureAdvice; one this
// start created is narrowed the same way and logged at info, because nothing
// of the household's had been written to it and nobody outside this server's
// group could reach it. That is narrower than "nobody": dataDirMode leaves the
// group search on the directory, the umask floor leaves group-read on the file
// until this pass, and a descriptor a group member opens in that window
// survives the fchmod. Since createIndexOwnerOnly (#737) index.db, and with it
// -wal and -shm, start at indexFileMode, so on a fresh install this branch is
// reached only when that creation failed. A file this process does not own is never treated as
// its own, whatever the snapshot says. A failed open or chmod warns either
// way: those are faults, not exposures.
//
// A file owned by a third uid has already failed the boot in refusePlantedIndex
// (#706), so what reaches the not-owned branch here is a root-owned file, or one
// planted after that check — inside the window it documents.
//
// The context is the log records', not the syscalls'. O_NONBLOCK above is what
// bounds this call; see tightenDataDir.
func tightenIndexFile(ctx context.Context, logger *slog.Logger, path string, existedBefore bool) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // index.db or a companion under the configured data directory, never derived from a request
	if err != nil {
		// Absent is expected at all three names beside the index — the WAL
		// companions outside an open connection, the rollback journal outside a
		// write transaction — and is not worth a line.
		// Anything else is: a refused open here is either the symbolic link this
		// call is built to refuse, or a file this process no longer owns, and both
		// mean the mode below went unchecked.
		if !errors.Is(err, fs.ErrNotExist) {
			logger.WarnContext(ctx, "the index could not be opened to check its permissions; "+
				"its mode has been left as it is", "path", path, "error", withoutPath(err))
		}
		return
	}
	defer file.Close()

	// Silent on both counts, as cmd/mediaserver's tightenSigningKey is: a stat
	// that fails on a descriptor already opened says nothing actionable, and a
	// pipe or a device node here has no mode worth repairing.
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	// A mask and not an equality test, so a file already narrower than
	// indexFileMode is left alone. tightenDataDir tests the same way, but do not
	// read the rest of its reasoning across: it goes on to clear rather than force
	// precisely so that it never widens what it finds, and this function forces.
	// What the two share is the test, not what follows it. Which bits are asked
	// about is nonOwnerPermBits' to say.
	perm := info.Mode().Perm()
	if perm&nonOwnerPermBits == 0 {
		return
	}
	// Which level is the doc comment's to say. Absent from the snapshot is not
	// enough on its own to call a file this start's: a name planted between that
	// lstat and the directory's narrowing is missing from it too. What this start
	// created is owned by this process, so a file owned by anybody else — which a
	// server running as root can still fchmod below — is warned about as found;
	// ownedByThisProcess says who counts as somebody else.
	treatAsFound := existedBefore || !ownedByThisProcess(info.Sys())
	if treatAsFound {
		logger.WarnContext(ctx, "the index was reachable by somebody other than its owner; tightening "+
			"it now, but "+exposureAdvice(perm), "path", path, "mode", fmt.Sprintf("%#o", perm))
	} else {
		logger.InfoContext(ctx, "narrowing an index file this start created to owner-only; nothing "+
			"had been written to it before", "path", path, "mode", fmt.Sprintf("%#o", perm))
	}
	// Forced to indexFileMode, where tightenDataDir only clears bits. The
	// asymmetry is deliberate: a directory at 0700 is a choice an operator can
	// sensibly have made and this package has no business widening it, while what
	// reaches this line is a file somebody other than its owner can get at, and
	// there is no arrangement of those bits worth keeping.
	//
	// Note what that does and does not say. It is not "nothing below 0600 is worth
	// preserving" — an index at 0400 or 0200 never arrives here at all, because the
	// mask guard above returns on any mode with no non-owner bits set, and this
	// function is not in the business of widening a file nobody else can reach.
	// What the force does reach is a mixed mode like 0044 or 0466, where clearing
	// the non-owner bits alone would leave the owner without the read or write
	// SQLite needs. The owner half moving is the point of forcing rather than a
	// side effect of it.
	//
	// The non-permission bits are carried across anyway, for the reason
	// tightenDataDir gives.
	keep := info.Mode() & (os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if err := file.Chmod(keep | indexFileMode); err != nil {
		logger.WarnContext(ctx, "tightening the index failed", "path", path,
			"error", withoutPath(err))
	}
}

// Close closes both pools, always attempting both so that a failure on one
// handle cannot leak the other, and returns whatever went wrong joined into a
// single error.
//
// Closing is what checkpoints the write-ahead log, so the returned error is
// worth reporting even on a path that is about to exit.
//
// "Closing" means both pools, and that is the second reason to attempt both
// rather than only the first. The checkpoint belongs to the last connection to
// go, not to either pool in particular — measured in both orders, and a
// query_only reader closing last checkpoints exactly as the writer does, since
// query_only bounds what a connection may execute and not what SQLite does on
// its way out. So the order below decides nothing and is not load-bearing; what
// would be load-bearing is closing only one of them, which is what leaves a
// write-ahead log on disk with nothing left open to own it. Scenario 7 in
// dsn_test.go pins the pair, and scenario 41 the outcome.
func (db *DB) Close() error {
	var readerErr error
	if db.reader != nil {
		readerErr = db.reader.Close()
	}
	var writerErr error
	if db.writer != nil {
		writerErr = db.writer.Close()
	}
	return errors.Join(readerErr, writerErr)
}

// dsn builds the connection string for one pool.
//
// The pragmas are per connection rather than per database, so they belong in
// the DSN where every new connection picks them up:
//
//   - journal_mode=WAL lets readers proceed while the scanner writes. It is
//     recorded in the file header, so it survives beyond the connection that
//     set it.
//   - busy_timeout gives a blocked statement five seconds to acquire the lock
//     instead of failing immediately. No transaction in this package is
//     anywhere near that long.
//   - foreign_keys is OFF by default in SQLite, and every ON DELETE CASCADE in
//     the schema is inert without it.
//   - synchronous=NORMAL is the usual WAL companion: durable against a process
//     crash, and able to lose the last few transactions on a power cut. On a Pi
//     with no UPS that is a few seconds of playback position, weighed against
//     an fsync per commit on the SSD a scan is already saturating.
//
// readOnly adds query_only, which is what stops a stray write on the reader
// pool from quietly taking the write lock.
func dsn(path string, readOnly bool) string {
	pragmas := []string{
		"journal_mode(WAL)",
		"busy_timeout(5000)",
		"foreign_keys(on)",
		"synchronous(NORMAL)",
	}
	if readOnly {
		pragmas = append(pragmas, "query_only(true)")
	}

	query := url.Values{"_pragma": pragmas}

	// The driver applies the pragmas in sorted order rather than the order they
	// appear here, so appending query_only last does not make it run last. The
	// intended sequence survives by alphabet, not by construction — worth
	// checking if a pragma is ever added that has to precede another.
	//
	// Path rather than Opaque, which is the whole of the escaping. String writes
	// Opaque verbatim; Path goes through EscapedPath, which is what turns a %, ?
	// or # in the data directory into %25, %3F or %23. SQLite decodes them again
	// before it opens the file, so what lands on disk is the name that was
	// configured. This used to be Opaque with a comment claiming the escaping
	// happened anyway, which is the version of the mistake that stops anyone
	// looking.
	//
	// The ? is the sharper of the three, and it costs two things at two different
	// layers — worth separating, because chasing either one in the wrong place
	// finds nothing. The driver reads everything after the first ? as the pragma
	// query, and then, because the string begins file:, hands the whole of it to
	// SQLite untouched. SQLite does its own split at that same ?, and that is what
	// ends the filename early. So the path's ? costs the name below and the
	// pragmas above, and neither component does both.
	//
	// Measured against a directory named what?now: the index is created one level
	// up under the truncated name, and journal_mode(WAL) never applies — the
	// mangled query's first key is a fragment of the path rather than _pragma, and
	// journal_mode is the first value appended, so it is the one absorbed. The
	// database is left in delete mode with the reader pool above it built on the
	// assumption that it is not.
	//
	// OmitHost so that a relative path renders file:index.db and not
	// file://index.db, where index.db would be read as the authority and SQLite
	// would refuse it. It also keeps the rendering byte-identical to what Opaque
	// produced for an absolute path, which is what makes this a fix with no
	// deployment visible to it. Open resolves with filepath.Abs before it gets
	// here, so nothing reaches the relative case today. What OmitHost does not
	// cover is a path that begins // — that still renders an authority and SQLite
	// still refuses it — but filepath.Clean collapses those to one slash, so that
	// one is Abs's to prevent rather than this field's.
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: query.Encode()}
	return u.String()
}

// Libraries returns the repository for configured library roots.
func (db *DB) Libraries() *LibraryRepo { return &LibraryRepo{db: db} }

// MediaFiles returns the repository for indexed files.
func (db *DB) MediaFiles() *MediaFileRepo { return &MediaFileRepo{db: db} }

// SidecarSubtitles returns the repository for the subtitle files found beside
// indexed files.
func (db *DB) SidecarSubtitles() *SidecarSubtitleRepo { return &SidecarSubtitleRepo{db: db} }

// SubtitleTracks returns the repository the WebVTT conversion reads a root's
// embedded subtitle tracks through and names their cached files with.
func (db *DB) SubtitleTracks() *SubtitleTrackRepo { return &SubtitleTrackRepo{db: db} }

// WebVTTs returns the repository for the cached subtitles the index refers to.
//
// Like Images, an accessor whose repository is not a table's; see WebVTTRepo.
func (db *DB) WebVTTs() *WebVTTRepo { return &WebVTTRepo{db: db} }

// Movies returns the repository for films.
func (db *DB) Movies() *MovieRepo { return &MovieRepo{db: db} }

// Series returns the repository for series.
func (db *DB) Series() *SeriesRepo { return &SeriesRepo{db: db} }

// Seasons returns the repository for seasons.
func (db *DB) Seasons() *SeasonRepo { return &SeasonRepo{db: db} }

// Episodes returns the repository for episodes.
func (db *DB) Episodes() *EpisodeRepo { return &EpisodeRepo{db: db} }

// Users returns the repository for profiles.
func (db *DB) Users() *UserRepo { return &UserRepo{db: db} }

// Progress returns the repository for playback positions.
func (db *DB) Progress() *ProgressRepo { return &ProgressRepo{db: db} }

// UnmatchedFiles returns the repository for files the scanner could not place.
func (db *DB) UnmatchedFiles() *UnmatchedFileRepo { return &UnmatchedFileRepo{db: db} }

// Devices returns the repository for the devices holding a token.
func (db *DB) Devices() *DeviceRepo { return &DeviceRepo{db: db} }

// Images returns the repository for the thumbnails the index refers to.
//
// One of the two accessors here whose repository is not a table's, WebVTTs
// being the other; see ImageRepo for why the thumbnail cache has none.
func (db *DB) Images() *ImageRepo { return &ImageRepo{db: db} }

// PairingAttempts returns the repository for pairings in flight.
func (db *DB) PairingAttempts() *PairingRepo { return &PairingRepo{db: db} }
