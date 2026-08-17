package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"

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

// dataDirMode is the permission on the directory holding the index. The index
// records what the household watches, so it is not world-readable.
const dataDirMode = 0o750

// Options configures Open.
type Options struct {
	// Path is the index file. Its parent directory is created if missing.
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
