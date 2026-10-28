package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	// The pure-Go SQLite driver. It is not the cgo one on purpose: this binary
	// cross-compiles to a static linux/arm64 executable and must build with
	// CGO_ENABLED=0.
	"modernc.org/sqlite"
)

// sealedConnector opens the driver's connections for one pool until Open seals
// it, and refuses every connection asked of it afterwards.
//
// The driver takes a path and never a descriptor, so each connection it opens
// resolves index.db and the names beside it again — the symlink at that name and
// the pipe that parks the open are exactly what refusePlantedIndex looked for
// once, at startup. Open therefore opens every connection either pool will ever
// hold before it returns, and seals both connectors behind them; after that,
// nothing in this process hands the driver those names again. A pool that later
// wants a connection it lost gets ErrIndexReopenRefused instead, and the refusal
// lowers that pool's ceiling to the connections it still holds — so that the
// requests after it queue for one of those rather than each asking here again
// and failing.
//
// Refusing rather than checking again first, because a check before the open is
// still two resolutions of one name, and the open behind it is the one that
// parks on a pipe — on the shared-memory file, while holding a mutex the driver
// takes for every open and close in the process. A fresh connection would also
// run the hot-journal probe again. A pool short of a connection is the cheaper
// failure: loud, logged, and mended by the restart that re-runs every check.
type sealedConnector struct {
	// base is the driver's own connector for this pool's DSN.
	base driver.Connector
	// pool names the pool in the refusal log: "writer" or "reader".
	pool string
	// path is the index path, for the refusal log only. It never reaches the
	// error, which can reach a request.
	path string
	// logger receives the refusal, once.
	logger *slog.Logger
	// sealed is set by seal; after it, Connect refuses.
	sealed atomic.Bool
	// db is the pool this connector feeds, recorded by seal so that a refusal can
	// lower its ceiling. Written before sealed is set and read only after sealed
	// is seen, so the atomic is what orders the two.
	db *sql.DB
	// refusalLogged makes the refusal log once per pool rather than once per
	// checkout: the first says the pool has started shrinking, and a pool that
	// has lost its last connection would otherwise log on every request.
	refusalLogged sync.Once
}

// newSealedConnector returns an unsealed connector for the index at path, with
// the reader's DSN if readOnly and the writer's otherwise.
//
// sqlite.NewConnector only fails on a DSN whose query does not parse or names
// conflicting VFSes, and dsn builds neither; the error is returned all the same
// rather than assumed away.
func newSealedConnector(path string, readOnly bool, logger *slog.Logger) (*sealedConnector, error) {
	base, err := sqlite.NewConnector(dsn(path, readOnly))
	if err != nil {
		return nil, err
	}
	pool := "writer"
	if readOnly {
		pool = "reader"
	}
	return &sealedConnector{base: base, pool: pool, path: path, logger: logger}, nil
}

// Connect opens a connection through the driver while the connector is unsealed,
// and refuses with ErrIndexReopenRefused once it is sealed, without touching the
// filesystem. The first refusal on this connector is logged at Error, naming
// the pool and the index path; later ones return the same error silently.
//
// The refusal deliberately does not wrap driver.ErrBadConn. database/sql retries
// a checkout that fails with it, and the retry would only be refused again.
//
// Every refusal also lowers the pool's ceiling to what it still holds. Without
// that, database/sql goes on believing it may open up to the bound it was given,
// and answers every request that arrives while the survivors are busy by asking
// here again — an immediate failure where waiting a moment would have served it.
func (c *sealedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if c.sealed.Load() {
		c.refusalLogged.Do(func() {
			c.logger.ErrorContext(ctx, "refused to reopen the index after startup; the pool is one "+
				"connection short until the server restarts and re-runs the startup checks",
				"pool", c.pool, "path", c.path)
		})
		c.lowerCeiling()
		return nil, fmt.Errorf("%w (%s pool)", ErrIndexReopenRefused, c.pool)
	}
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return wrapConn(conn)
}

// Driver returns the driver behind the connector, as driver.Connector requires.
func (c *sealedConnector) Driver() driver.Driver {
	return c.base.Driver()
}

// seal makes every later Connect a refusal, and records db as the pool whose
// ceiling a refusal lowers. Open calls it once, after the last connection it
// means to open.
func (c *sealedConnector) seal(db *sql.DB) {
	c.db = db
	c.sealed.Store(true)
}

// lowerCeiling sets the pool's MaxOpenConns to the connections it still holds.
//
// database/sql counts a connection as open before it asks the connector for it,
// so the one being refused is still in OpenConnections here and is subtracted.
// Never below one: zero means "no limit" to SetMaxOpenConns, which would turn a
// pool that has lost everything into one that asks here on every request
// without bound — still refused, but at a rate nothing limits. Concurrent
// refusals may each set a slightly stale value; the next refusal corrects it,
// and none of them can raise the ceiling past the bound Open configured.
func (c *sealedConnector) lowerCeiling() {
	if c.db == nil {
		return
	}
	holding := c.db.Stats().OpenConnections - 1
	if holding < 1 {
		holding = 1
	}
	c.db.SetMaxOpenConns(holding)
}

// sqliteConn is the set of database/sql/driver interfaces the driver's
// connection implements and uninterruptibleConn forwards. Naming it as one type
// is what lets wrapConn check them all at once, and scenario 184 is what notices
// a driver release that adds one.
type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

// uninterruptibleConn is a driver connection that never sees a context it can be
// cancelled through.
//
// The driver answers a cancelled context by interrupting the statement, and an
// interrupted connection then reports itself invalid, so database/sql closes it
// on the way back into the pool. Under a sealed connector that connection cannot
// be replaced: a request abandoned mid-statement — a closed tab, or a client
// aborting on purpose, as often as it likes — would cost the pool a connection
// for good. So every context passed down is stripped of its cancellation with
// context.WithoutCancel. database/sql still honours the caller's context itself:
// a checkout still stops waiting, rows still close and a transaction still rolls
// back. What is given up is SQLite abandoning a statement already running: a
// cancelled request, a cancelled scan and a graceful shutdown now each wait for
// the statement in flight to finish — any lock wait inside it bounded by
// busy_timeout, plus however long the statement itself takes, which for a
// scan's sweep is not nothing. Less is lost than it sounds: the driver only ever
// interrupted a statement's first step, and rows.Next was never interruptible.
type uninterruptibleConn struct {
	// conn is the driver's connection.
	conn sqliteConn
}

// Compile-time checks that the wrapper keeps every interface it forwards.
var (
	_ driver.Conn               = (*uninterruptibleConn)(nil)
	_ driver.ConnBeginTx        = (*uninterruptibleConn)(nil)
	_ driver.ConnPrepareContext = (*uninterruptibleConn)(nil)
	_ driver.ExecerContext      = (*uninterruptibleConn)(nil)
	_ driver.QueryerContext     = (*uninterruptibleConn)(nil)
	_ driver.Pinger             = (*uninterruptibleConn)(nil)
	_ driver.SessionResetter    = (*uninterruptibleConn)(nil)
	_ driver.Validator          = (*uninterruptibleConn)(nil)
)

// wrapConn wraps a connection from the driver in uninterruptibleConn, closing it
// and failing if it does not implement everything the wrapper forwards — which
// would mean a driver release had dropped one, and database/sql would otherwise
// fall back to a path the wrapper does not cover.
func wrapConn(conn driver.Conn) (driver.Conn, error) {
	full, ok := conn.(sqliteConn)
	if !ok {
		conn.Close()
		return nil, fmt.Errorf("the SQLite driver's connection (%T) no longer implements every interface "+
			"the pool relies on", conn)
	}
	return &uninterruptibleConn{conn: full}, nil
}

// Prepare forwards to the driver and wraps the statement.
func (c *uninterruptibleConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

// Close forwards to the driver.
func (c *uninterruptibleConn) Close() error {
	return c.conn.Close()
}

// Begin forwards to the driver. database/sql never calls it, because BeginTx is
// there; driver.Conn requires it all the same.
func (c *uninterruptibleConn) Begin() (driver.Tx, error) {
	return c.conn.Begin()
}

// BeginTx forwards to the driver with the cancellation stripped.
func (c *uninterruptibleConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.conn.BeginTx(context.WithoutCancel(ctx), opts)
}

// PrepareContext forwards to the driver with the cancellation stripped, and
// wraps the statement so that executing it is stripped too.
func (c *uninterruptibleConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	stmt, err := c.conn.PrepareContext(context.WithoutCancel(ctx), query)
	if err != nil {
		return nil, err
	}
	full, ok := stmt.(sqliteStmt)
	if !ok {
		stmt.Close()
		return nil, fmt.Errorf("the SQLite driver's statement (%T) no longer implements every interface "+
			"the pool relies on", stmt)
	}
	return &uninterruptibleStmt{stmt: full}, nil
}

// ExecContext forwards to the driver with the cancellation stripped.
func (c *uninterruptibleConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.conn.ExecContext(context.WithoutCancel(ctx), query, args)
}

// QueryContext forwards to the driver with the cancellation stripped.
func (c *uninterruptibleConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.conn.QueryContext(context.WithoutCancel(ctx), query, args)
}

// Ping forwards to the driver with the cancellation stripped.
func (c *uninterruptibleConn) Ping(ctx context.Context) error {
	return c.conn.Ping(context.WithoutCancel(ctx))
}

// ResetSession forwards to the driver. Its context is left as it is: resetting
// runs no statement, so there is nothing for a cancellation to interrupt.
func (c *uninterruptibleConn) ResetSession(ctx context.Context) error {
	return c.conn.ResetSession(ctx)
}

// IsValid forwards to the driver. Paired with ResetSession, it is what lets
// database/sql keep a connection after rolling back a cancelled transaction
// instead of closing it.
func (c *uninterruptibleConn) IsValid() bool {
	return c.conn.IsValid()
}

// sqliteStmt is the set of database/sql/driver interfaces the driver's statement
// implements and uninterruptibleStmt forwards.
type sqliteStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

// uninterruptibleStmt is a prepared statement that never hands the driver a
// cancellable context, for uninterruptibleConn's reason. Nothing in this package
// prepares a statement explicitly, but database/sql prepares one itself when a
// direct query answers driver.ErrSkip, so the wrapper has to cover it.
type uninterruptibleStmt struct {
	// stmt is the driver's statement.
	stmt sqliteStmt
}

// Compile-time checks that the statement wrapper keeps every interface it
// forwards.
var (
	_ driver.Stmt             = (*uninterruptibleStmt)(nil)
	_ driver.StmtExecContext  = (*uninterruptibleStmt)(nil)
	_ driver.StmtQueryContext = (*uninterruptibleStmt)(nil)
)

// Close forwards to the driver.
func (s *uninterruptibleStmt) Close() error {
	return s.stmt.Close()
}

// NumInput forwards to the driver.
func (s *uninterruptibleStmt) NumInput() int {
	return s.stmt.NumInput()
}

// Exec forwards to the driver. database/sql calls ExecContext instead; driver.Stmt
// requires this all the same.
func (s *uninterruptibleStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.stmt.Exec(args)
}

// Query forwards to the driver. database/sql calls QueryContext instead;
// driver.Stmt requires this all the same.
func (s *uninterruptibleStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.stmt.Query(args)
}

// ExecContext forwards to the driver with the cancellation stripped.
func (s *uninterruptibleStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	return s.stmt.ExecContext(context.WithoutCancel(ctx), args)
}

// QueryContext forwards to the driver with the cancellation stripped.
func (s *uninterruptibleStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.stmt.QueryContext(context.WithoutCancel(ctx), args)
}
