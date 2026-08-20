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
	"syscall"

	// The pure-Go SQLite driver, registered as "sqlite". It is not the cgo one
	// on purpose: this binary cross-compiles to a static linux/arm64 executable
	// and must build with CGO_ENABLED=0.
	_ "modernc.org/sqlite"

	"github.com/juthoff/Media-Player/server/migrations"
)

// driverName is the name modernc.org/sqlite registers itself under. It differs
// from the cgo driver's "sqlite3", which is the whole point: a dependency that
// reintroduced cgo would fail to find this name rather than silently working.
const driverName = "sqlite"

// defaultMaxReaders is how many concurrent readers the index serves.
//
// Four rather than one, because reads no longer queue behind the writer under
// WAL, and four rather than many, because the readers on this box are a handful
// of browser tabs on a home network and each connection costs a file handle and
// a page cache.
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
// It also changes permissions on paths the caller supplied, which is a side
// effect worth stating rather than discovering. The parent directory loses
// group-write and every bit belonging to anyone else if it had them, and the
// index and whichever of the names SQLite uses beside it are there at the time
// are narrowed to owner-only. Both are reported at warn level rather than
// repaired in silence, and neither can fail the open — a mode this process
// cannot change is somebody else's to fix. The file tightening runs after
// migration, so an Open that fails leaves the files exactly as it found them.
// See the package documentation.
//
// What those same paths can fail the open for, before the index is created, is
// what is at them: a symbolic link at the index or at any of the three names
// SQLite uses beside it returns ErrIndexSymlink rather than a handle, anything
// at those names that is not an ordinary file at all — a named pipe, a
// directory, a device node — returns ErrIndexNotRegular, and a path that cannot
// be examined at all returns the reason it could not. See refusePlantedIndex
// for why what stands at these paths is worth a boot where a mode is not.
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
	// A fresh checkout has no data directory, and `make run` has to work in
	// one. On the add-on the directory already exists and this is a no-op.
	if err := os.MkdirAll(filepath.Dir(path), dataDirMode); err != nil {
		return nil, fmt.Errorf("creating the data directory: %w", err)
	}
	// After MkdirAll, never before: it is what makes "the directory is there" true
	// for the open inside, and so what leaves that open with only real faults to
	// report.
	tightenDataDir(opts.Logger, filepath.Dir(path))

	// INVARIANT: after tightenDataDir has taken away the ability to plant at these
	// names, and before the first open(2) — which sql.Open defers to the
	// PingContext below, so it is the ping this has to precede rather than the
	// sql.Open it sits above.
	//
	// "Before" is load-bearing for one of the two refusals rather than merely
	// tidy. A link the ping reaches has already been followed and there is
	// nothing left to refuse; a pipe the ping reaches is a call that may never
	// return at all, and there is nothing left to refuse it from. Running after
	// would not weaken this check, it would delete it.
	if err := refusePlantedIndex(path); err != nil {
		return nil, err
	}

	maxReaders := opts.MaxReaders
	if maxReaders <= 0 {
		maxReaders = defaultMaxReaders
	}

	writer, err := sql.Open(driverName, dsn(path, false))
	if err != nil {
		return nil, fmt.Errorf("opening the index: %w", err)
	}
	// One connection, because SQLite serialises writes anyway. Making that
	// explicit means a write transaction can never wait on a second connection
	// it would deadlock against.
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	// Connections are never recycled: every one of them has to run the pragma
	// set on the way up, so a closed idle connection is work to redo for
	// nothing. There are at most five of them.
	writer.SetConnMaxIdleTime(0)
	writer.SetConnMaxLifetime(0)

	if err := writer.PingContext(ctx); err != nil {
		writer.Close()
		return nil, fmt.Errorf("opening the index: %w", err)
	}

	db := &DB{writer: writer, logger: opts.Logger}

	applied, err := Migrate(ctx, writer, migrations.FS, opts.Logger)
	if err != nil {
		writer.Close()
		return nil, err
	}
	if len(applied) > 0 {
		opts.Logger.Info("applied schema migrations", "count", len(applied))
	}
	// After migrating rather than before: the write-ahead log and its
	// shared-memory file are created by the first write, so this is the earliest
	// point at which they exist to be tightened. The rollback journal is a
	// different case and one pass cannot cover it — it exists only while a write
	// transaction is open, and by here the migration's own is long committed.
	tightenIndex(opts.Logger, path)

	// The reader pool is opened only after migrating. Opening it earlier would
	// have query_only connections observing a schema mid-change, and would make
	// the failure path above have two handles to close instead of one.
	//
	// refusePlantedIndex is deliberately not repeated here, and repeating it would
	// not buy what it looks like it buys. Every connection this pool opens later
	// resolves the same name again — SetMaxOpenConns is four and the ping below
	// materialises one — so the guarantee this package can make is about the name
	// as it stood at startup, not about every open for the life of the process.
	// A second call here would narrow one window of several while implying an
	// atomicity a path-taking driver cannot have. See refusePlantedIndex, "What
	// this does not close".
	reader, err := sql.Open(driverName, dsn(path, true))
	if err != nil {
		writer.Close()
		return nil, fmt.Errorf("opening the index for reading: %w", err)
	}
	reader.SetMaxOpenConns(maxReaders)
	reader.SetMaxIdleConns(maxReaders)
	reader.SetConnMaxIdleTime(0)
	reader.SetConnMaxLifetime(0)

	if err := reader.PingContext(ctx); err != nil {
		reader.Close()
		writer.Close()
		return nil, fmt.Errorf("opening the index for reading: %w", err)
	}
	db.reader = reader

	return db, nil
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
// Bits are cleared rather than the mode being forced to dataDirMode. Forcing
// would widen a directory somebody deliberately left at 0700, and reporting a
// problem nobody has is worse than saying nothing.
//
// Which bits is dataDirMode's answer read backwards: it is 0750, so the group
// may look in and may not write, and everyone else is out. Group *write* is in
// scope even though group read is not, and that is the load-bearing half —
// somebody who can write into this directory can plant a symbolic link, or a
// named pipe, where the write-ahead log or the signing key goes — which is the
// attack every O_NOFOLLOW and every O_NONBLOCK in this package and in
// cmd/mediaserver is there to survive. Narrowing the directory is what stops
// that attack being available at all.
//
// Nothing here fails the boot. A directory this process cannot open or chmod is
// almost always one owned by somebody else, which is a fault for a person to fix
// and not a reason to leave a household without a media server.
func tightenDataDir(logger *slog.Logger, dir string) {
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
	file, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		// Reported rather than swallowed. MkdirAll has just succeeded on this
		// path, so "not there" is not among the reasons left — what is left is a
		// directory this process cannot open or a path that stopped being one,
		// and both mean the mode below went unchecked.
		logger.Warn("the data directory could not be opened to check its permissions; its mode has "+
			"been left as it is", "path", dir, "error", err)
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		// Silent, as tightenIndexFile is: a stat that fails on a descriptor
		// already opened says nothing actionable.
		return
	}
	// 0o027 is group-write plus everything for everyone else — the complement of
	// dataDirMode's 0750. Deliberately not whether the mode equals dataDirMode
	// exactly: a directory at 0700 is already private and churning it toward 0750
	// would report a problem nobody has.
	perm := info.Mode().Perm()
	if perm&0o027 == 0 {
		return
	}
	logger.Warn("the data directory is open to the rest of this machine; tightening it now, but "+
		"treat what is in it as exposed. It holds the index of what the household watches, and the "+
		"stream-URL signing key, which is a credential",
		"path", dir, "mode", fmt.Sprintf("%#o", perm))
	// The setgid and sticky bits are carried across rather than dropped. Perm()
	// masks them off, so narrowing the permission bits alone would silently
	// un-setgid a directory an operator set up for group inheritance, or unstick a
	// shared one — a change nobody asked for, reported by a line that says only
	// that the mode was tightened.
	keep := info.Mode() & (os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if err := file.Chmod(keep | (perm &^ 0o027)); err != nil {
		logger.Warn("tightening the data directory failed", "path", dir, "error", err)
	}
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
// and that is a by-product rather than a second purpose. It does not close
// issue #118: the tightening pass walks this list once, just after migrating,
// and a journal exists only while a write transaction is open, so that pass will
// normally find nothing to narrow. Only a umask floor covers a file created
// after it.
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
// These are the two states in this package deliberately worth stopping a boot
// for, and the asymmetry with the tightening below is the point. A mode this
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
// That probe runs once per connection rather than once per boot, which matters
// for the window described below. It is guarded on the pager having no
// write-ahead log open yet, and a connection's first read transaction is the
// only time that holds — but the pools open connections lazily, so the reader
// created for a request hours from now runs it too.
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
// matters. The driver takes a DSN and opens the path whenever it likes, with
// flags belonging to the version go.mod pins, so a check that runs before it is
// the only place the file type can be read at all.
//
// Not filepath.EvalSymlinks either. It resolves every component, and only the
// last one is in question here: a /data that is itself a link to whichever
// volume the household has is an ordinary deployment that tightenDataDir
// documents and follows on purpose. On darwin it would also rewrite every path
// under t.TempDir, which lives below /var — a link to /private/var.
//
// # What this does not close
//
// The check and the open behind it are two resolutions of the same name with a
// window between them, and nothing here can make them one: the driver takes a
// path. What it converts is the shape of the exposure — from a link planted
// once and followed by every boot after it, to a window an attacker has to hit.
//
// Nor is that window only the boot. Both pools open connections lazily, so a
// reader connection created hours later resolves index.db again, and this check
// has long since run. What this function guarantees is the state of the name at
// startup; holding a descriptor open across the process would be the only way
// to say more, and the driver has nowhere to put one.
//
// The control that removes the attack rather than narrowing it is
// tightenDataDir, which clears group-write so that nobody but the owner can put
// anything at these names. That control is allowed to fail quietly: a directory
// owned by somebody else — an add-on /data that is a mount this server never
// made, which is the normal case — answers EPERM to the chmod, and it warns and
// carries on rather than refusing to start. On such a host the directory stays
// writable and this race stays winnable. This function is defence behind that
// warning line, not a reason to stop reading it.
//
// Two other things it does not tell apart: a hard link, and a regular file
// another user planted and owns. Neither differs from the index by file type,
// which is all this reads, and no owner check is made here the way
// cmd/mediaserver makes one for the signing key — an index restored under the
// wrong uid is a plausible ordinary state, where a key under the wrong uid is
// not. That is a weaker argument than it sounds, and worth saying so rather
// than leaving a reader to assume the gap was measured: everything above this
// package trusts what the index says, including which filesystem root a library
// lives at, so a planted index is not merely a stale one.
func refusePlantedIndex(path string) error {
	for _, p := range indexPaths(path) {
		info, err := os.Lstat(p)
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
			// p and not path: for a companion the two differ, and the file somebody
			// has to deal with is the one beside the index rather than the one that
			// was configured. Reporting the configured path would send an operator
			// to a file that is perfectly fine.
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
			// there, and the two have different fixes. p and not path, for the
			// reason the branch above gives.
			return fmt.Errorf("%w: %s is %s — nothing here creates anything but an ordinary file "+
				"at that path, and SQLite opens whatever the name resolves to: a directory "+
				"answers opaquely once the start is already under way, and a named pipe may not "+
				"answer at all, suspending the boot in the kernel where the supervisor sees only "+
				"a container that never comes up. The mode above says which of them this is; move "+
				"it aside and one will be created, or point the index at a path that is free",
				ErrIndexNotRegular, p, info.Mode())
		}
	}
	return nil
}

// tightenIndex narrows the index and the names SQLite uses beside it, reporting
// any that were readable beyond their owner.
//
// A path that is not there is skipped in silence, for the reason indexPaths
// gives: three of the four are usually absent, and the rollback journal is
// absent even on the boot where it matters — see the call site for why one pass
// cannot be what covers it.
func tightenIndex(logger *slog.Logger, path string) {
	for _, p := range indexPaths(path) {
		tightenIndexFile(logger, p)
	}
}

// tightenIndexFile reports one index file readable beyond its owner, and then
// narrows it.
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
// Nothing here fails the boot, for the reason tightenDataDir gives.
func tightenIndexFile(logger *slog.Logger, path string) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		// Absent is expected at all three names beside the index — the WAL
		// companions outside an open connection, the rollback journal outside a
		// write transaction — and is not worth a line.
		// Anything else is: a refused open here is either the symbolic link this
		// call is built to refuse, or a file this process no longer owns, and both
		// mean the mode below went unchecked.
		if !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("the index could not be opened to check its permissions; its mode has been "+
				"left as it is", "path", path, "error", err)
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
	// Whether anyone but the owner can read it, deliberately not whether the mode
	// equals indexFileMode exactly, for the reason tightenDataDir records.
	perm := info.Mode().Perm()
	if perm&0o077 == 0 {
		return
	}
	logger.Warn("the index is readable beyond its owner; tightening it now, but treat what the "+
		"household has watched as having been readable for as long as the file has been there",
		"path", path, "mode", fmt.Sprintf("%#o", perm))
	// Forced to indexFileMode, where tightenDataDir only clears bits. The
	// asymmetry is deliberate: a directory at 0700 is a choice an operator can
	// sensibly have made and this package has no business widening it, while an
	// index narrower than 0600 is one SQLite cannot write to — there is no
	// setting below this worth preserving. The non-permission bits are carried
	// across anyway, for the reason tightenDataDir gives.
	keep := info.Mode() & (os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if err := file.Chmod(keep | indexFileMode); err != nil {
		logger.Warn("tightening the index failed", "path", path, "error", err)
	}
}

// Close closes both pools, always attempting both so that a failure on one
// handle cannot leak the other, and returns whatever went wrong joined into a
// single error.
//
// Closing is what checkpoints the write-ahead log, so the returned error is
// worth reporting even on a path that is about to exit.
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

	query := make(url.Values, len(pragmas))
	for _, p := range pragmas {
		query.Add("_pragma", p)
	}

	// The driver applies the pragmas in sorted order rather than the order they
	// appear here, so appending query_only last does not make it run last. The
	// intended sequence survives by alphabet, not by construction — worth
	// checking if a pragma is ever added that has to precede another.
	//
	// Built through url.URL rather than concatenated: the file: scheme makes
	// SQLite parse the query string at all, and it also makes SQLite
	// percent-decode the path, so a data directory containing %, ? or # would
	// otherwise open the wrong file or truncate the pragmas. Opaque is the
	// right field because the path is already absolute and must not acquire a
	// host component.
	u := url.URL{Scheme: "file", Opaque: path, RawQuery: query.Encode()}
	return u.String()
}

// Libraries returns the repository for configured library roots.
func (db *DB) Libraries() *LibraryRepo { return &LibraryRepo{db: db} }

// MediaFiles returns the repository for indexed files.
func (db *DB) MediaFiles() *MediaFileRepo { return &MediaFileRepo{db: db} }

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

// PairingAttempts returns the repository for pairings in flight.
func (db *DB) PairingAttempts() *PairingRepo { return &PairingRepo{db: db} }
