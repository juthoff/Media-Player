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

// indexFileMode is the permission on the index and on the two files SQLite
// keeps beside it. Owner-only, which is narrower than the directory holding
// them: dataDirMode lets the group in on purpose, and being able to walk a
// directory is not the same as being able to read every page of what the
// household watched.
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
// index and the two files SQLite keeps beside it are narrowed to owner-only.
// Both are reported at warn level rather than repaired in silence, and neither
// can fail the open — a mode this process cannot change is somebody else's to
// fix. The file tightening runs after migration, so an Open that fails leaves
// the files exactly as it found them. See the package documentation.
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
	// point at which all three files exist to be tightened.
	tightenIndex(opts.Logger, path)

	// The reader pool is opened only after migrating. Opening it earlier would
	// have query_only connections observing a schema mid-change, and would make
	// the failure path above have two handles to close instead of one.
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
// somebody who can write into this directory can plant a symbolic link where
// the write-ahead log or the signing key goes, which is the attack every
// O_NOFOLLOW in this package and in cmd/mediaserver is there to survive.
// Narrowing the directory is what stops that attack being available at all.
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

// tightenIndex narrows the index and the two files SQLite keeps beside it under
// WAL, reporting any that were readable beyond their owner.
//
// Three paths rather than one because the write-ahead log holds the same pages
// the database does, and the shared-memory file indexes them; tightening only
// index.db would satisfy the sentence and none of the point. Both exist only
// while a connection is open — SQLite checkpoints and unlinks them when the last
// one closes — so a missing one is the ordinary case and is skipped in silence.
//
// The suffixes are written out rather than named by a constant. They are
// SQLite's, not this package's, and a constant here would read as though this
// package got to choose them.
func tightenIndex(logger *slog.Logger, path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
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
// warning, and the two companions are the easiest targets in the tree for that
// because they are usually absent. The mode is only ever narrowed on a regular
// file for the same reason: what the stat below describes is the descriptor,
// not the name.
//
// A symbolic link refused here is reported the same way any other failed open
// is, unlike cmd/mediaserver's key file, which gives one its own line. The
// difference is what the reader is meant to do about it: a planted key file is
// a forged signature and needs the operator to act, while a planted index costs
// this function nothing but the tightening it was going to do.
//
// Nothing here fails the boot, for the reason tightenDataDir gives.
func tightenIndexFile(logger *slog.Logger, path string) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		// Absent is expected for the two WAL companions and is not worth a line.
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
