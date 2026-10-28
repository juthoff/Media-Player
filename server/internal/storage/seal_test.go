// Tests for what Open leaves in its two pools, and for what a cancelled request
// costs them.
//
// Placement note: package storage, for dsn_test.go's reason. The pools are
// unexported, and what these scenarios count is physical connections — a number
// nothing outside the package can see, and the only one that says whether a
// later request will make the driver resolve the index path again.
//
// Scenarios:
//
//  179. every connection either pool will ever hold is open when Open returns —
//     checks: OpenConnections and Idle on the writer and on the reader, for the
//     default bound and for two explicit ones
//  183. a statement whose context is cancelled while it runs keeps its
//     connection — checks: OpenConnections before and after, on the reader,
//     on the writer, and on the writer inside a transaction, and that checking
//     out the whole pool afterwards still succeeds
//  184. the wrapper that keeps a cancelled context from the driver offers
//     exactly what the driver's own connection and statement offer — checks:
//     each database/sql/driver interface a connection or a statement can
//     implement, on the driver's value and on the wrapper's
//  186. the driver accepts every connection string dsn builds, so building a
//     pool's connector has nothing to fail on — checks: the error
//     newSealedConnector returns, for both pools, over the paths scenario 5 in
//     dsn_test.go stages. It pins the premise behind Open's two connector
//     branches being covered by nothing, so that a driver release which starts
//     rejecting one of these strings arrives as a red test
//
// Out of scope:
//   - What a planted path does to a later open. That is the unix-only half, in
//     seal_unix_test.go, because staging one needs symlink(2) and mkfifo(2).
package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// sealDeadline bounds every wait in these scenarios that a regression would turn
// into a wait forever: a pool checkout that has to open a connection, a statement
// parked in parkFunction. Generous for openDeadline's reason — it separates
// "returned" from "never returns", not fast from slow.
const sealDeadline = 10 * time.Second

// cancelSettle is how long scenario 183 waits between cancelling a context and
// letting the parked statement finish.
//
// The driver's interrupt is issued from a goroutine of its own that is already
// waiting on the context, so the cancel reaches SQLite within microseconds; the
// pause only has to be long enough that the interrupt lands while the statement is
// still running, which is the case the scenario is about. Green does not depend on
// it at all: a pool that never hands the driver a cancellable context has no
// interrupt to race.
const cancelSettle = 100 * time.Millisecond

// parkFunction is the SQL name of a scalar function that blocks the statement
// calling it until the test releases it. It takes one argument, the key of the
// gate it waits at; see newParkGate.
//
// Registered once for the whole test binary, because the driver only offers
// registration process-wide and applies it to connections opened afterwards. The
// name is prefixed so that nothing in a migration could ever collide with it.
const parkFunction = "storage_test_park"

// parkGates maps the key a statement passes to parkFunction to the gate that
// statement waits at. A map rather than one gate, so that parallel scenarios each
// park on their own.
var parkGates sync.Map

// parkGate is one statement's rendezvous with the test driving it.
type parkGate struct {
	// started is closed by parkFunction once the statement is running inside it.
	started chan struct{}
	// release is closed by open to let parkFunction return.
	release chan struct{}
	// opened makes open safe to call from both the scenario and its cleanup.
	opened sync.Once
}

// open lets the statement parked at the gate return. Calling it again is a no-op.
func (g *parkGate) open() {
	g.opened.Do(func() { close(g.release) })
}

// init registers parkFunction with the driver before any test opens a
// connection.
func init() {
	park := func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		key, _ := args[0].(string)
		value, ok := parkGates.Load(key)
		if !ok {
			return nil, fmt.Errorf("no park gate registered under %q", key)
		}
		gate := value.(*parkGate)
		// INVARIANT: one statement per key; a second park on the same gate closes started twice and panics.
		close(gate.started)
		<-gate.release
		return int64(1), nil
	}
	if err := sqlite.RegisterScalarFunction(parkFunction, 1, park); err != nil {
		panic(fmt.Sprintf("registering %s: %v", parkFunction, err))
	}
}

// newParkGate registers a gate under key and removes it when the test ends. The
// release channel is closed in cleanup too if the test has not done it already,
// so a scenario that fails half-way leaves no statement parked behind it.
func newParkGate(t *testing.T, key string) *parkGate {
	t.Helper()

	gate := &parkGate{started: make(chan struct{}), release: make(chan struct{})}
	parkGates.Store(key, gate)
	t.Cleanup(func() {
		gate.open()
		parkGates.Delete(key)
	})
	return gate
}

// openPooled opens an index in a fresh directory with the given reader bound and
// closes it when the test ends. It returns the handle and the index path.
func openPooled(t *testing.T, maxReaders int) (*DB, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "index.db")
	db, err := Open(t.Context(), Options{Path: path, Logger: sealTestLogger(), MaxReaders: maxReaders})
	if err != nil {
		t.Fatalf("Open(%s) = %v, want a handle", path, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db, path
}

// waitIdle waits until no connection of pool is checked out, and fails the test
// if that has not happened within sealDeadline.
//
// A transaction whose context is cancelled is rolled back by a goroutine
// database/sql runs for it, so the connection comes home some time after the
// caller has stopped looking. Counting before then would count a connection in
// flight, not one kept or discarded.
func waitIdle(t *testing.T, pool *sql.DB) {
	t.Helper()

	deadline := time.Now().Add(sealDeadline)
	for pool.Stats().InUse > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections still checked out after %s", pool.Stats().InUse, sealDeadline)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// checkOutAll holds n connections of pool at once, pinging each, and fails the
// test if any of them cannot be had within sealDeadline. Holding them together is
// the point: a pool that hands back the same connection n times proves nothing
// about how many it has.
func checkOutAll(t *testing.T, pool *sql.DB, n int) {
	t.Helper()

	errs := make(chan error, n)
	release := make(chan struct{})
	defer close(release)
	for range n {
		go func() {
			conn, err := pool.Conn(t.Context())
			if err != nil {
				errs <- err
				return
			}
			defer conn.Close()
			errs <- conn.PingContext(t.Context())
			<-release
		}()
	}

	timeout := time.After(sealDeadline)
	for i := range n {
		select {
		case err := <-errs:
			if err != nil {
				t.Errorf("checking out connection %d of %d: %v", i+1, n, err)
			}
		case <-timeout:
			t.Fatalf("only %d of %d connections could be checked out within %s", i, n, sealDeadline)
		}
	}
}

// TestOpenMaterialisesEveryConnection covers the pools as Open hands them over.
// See scenario 179 in the file header.
func TestOpenMaterialisesEveryConnection(t *testing.T) {
	// Attributes checked: OpenConnections and Idle on each pool.
	t.Parallel()

	tests := []struct {
		name       string
		maxReaders int
		wantReader int
	}{
		{name: "the default bound", maxReaders: 0, wantReader: defaultMaxReaders},
		{name: "a single reader", maxReaders: 1, wantReader: 1},
		{name: "four readers", maxReaders: 4, wantReader: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, _ := openPooled(t, tt.maxReaders)

			writer := db.writer.Stats()
			if writer.OpenConnections != 1 || writer.Idle != 1 {
				t.Errorf("writer has %d open, %d idle, want 1 and 1", writer.OpenConnections, writer.Idle)
			}
			reader := db.reader.Stats()
			if reader.OpenConnections != tt.wantReader || reader.Idle != tt.wantReader {
				t.Errorf("reader has %d open, %d idle, want %d and %d: a connection the pool opens later "+
					"resolves the index path again, long after refusePlantedIndex last looked at it",
					reader.OpenConnections, reader.Idle, tt.wantReader, tt.wantReader)
			}
		})
	}
}

// TestCancelledStatementKeepsItsConnection covers a request abandoned while its
// statement runs. See scenario 183 in the file header.
func TestCancelledStatementKeepsItsConnection(t *testing.T) {
	// Attributes checked: OpenConnections before and after, and a full checkout.
	t.Parallel()

	tests := []struct {
		name string
		pool func(*DB) *sql.DB
		inTx bool
	}{
		{name: "the reader", pool: func(db *DB) *sql.DB { return db.reader }},
		{name: "the writer", pool: func(db *DB) *sql.DB { return db.writer }},
		// Green even against a pool that hands the driver the request's context:
		// the ROLLBACK database/sql issues for a cancelled transaction is a fresh
		// statement, and starting one clears the interrupt the driver would
		// otherwise judge the connection by. Kept because writeTx is the only way
		// this package writes, so this row is the writer's real shape.
		{name: "the writer inside a transaction", pool: func(db *DB) *sql.DB { return db.writer }, inTx: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, _ := openPooled(t, 0)
			pool := tt.pool(db)
			before := pool.Stats().OpenConnections

			gate := newParkGate(t, t.Name())
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				query := "SELECT " + parkFunction + "(?)"
				var parked int64
				// Errors on this goroutine are discarded: the statement's outcome is not the
				// subject, the pool it leaves behind is.
				if !tt.inTx {
					_ = pool.QueryRowContext(ctx, query, t.Name()).Scan(&parked)
					return
				}
				tx, err := pool.BeginTx(ctx, nil)
				if err != nil {
					return
				}
				defer tx.Rollback() //nolint:errcheck // the context is cancelled; this is the cleanup path
				_ = tx.QueryRowContext(ctx, query, t.Name()).Scan(&parked)
			}()

			select {
			case <-gate.started:
			case <-time.After(sealDeadline):
				t.Fatalf("the statement never reached %s", parkFunction)
			}
			cancel()
			time.Sleep(cancelSettle)
			gate.open()
			select {
			case <-finished:
			case <-time.After(sealDeadline):
				t.Fatalf("the cancelled statement had not returned %s after it was released", sealDeadline)
			}
			waitIdle(t, pool)

			if after := pool.Stats().OpenConnections; after != before {
				t.Errorf("pool has %d connections after the cancelled statement, want the %d it had: a "+
					"connection the driver was told to interrupt is discarded, and the one that replaces "+
					"it is opened by path", after, before)
			}
			checkOutAll(t, pool, before)
		})
	}
}

// implements reports whether a value satisfies one database/sql/driver
// interface. One per interface, because a type parameter cannot be a table row.
type implements func(any) bool

// is returns the implements check for the interface I.
func is[I any]() implements {
	return func(v any) bool {
		_, ok := v.(I)
		return ok
	}
}

// TestUninterruptibleConnMatchesTheDriver covers the wrapper's surface against
// the driver's. See scenario 184 in the file header.
//
// database/sql decides what to call by type assertion, so the set of interfaces
// a connection satisfies is behaviour. One the wrapper drops is a path
// database/sql quietly stops taking — without SessionResetter and Validator
// beside each other a cancelled transaction discards its connection on rollback —
// and one the wrapper claims that the driver lacks is a method with nothing
// behind it. A driver upgrade that changes the set fails here rather than in
// production.
//
// The deprecated context-free interfaces (Execer, Queryer, ColumnConverter) are
// left out on purpose: database/sql only reaches them when the context-taking
// one is missing, and the wrapper has every context-taking one the driver has.
func TestUninterruptibleConnMatchesTheDriver(t *testing.T) {
	// Attributes checked: each listed interface, driver value against wrapper.
	t.Parallel()

	base, err := sqlite.NewConnector(dsn(filepath.Join(t.TempDir(), "index.db"), false))
	if err != nil {
		t.Fatalf("sqlite.NewConnector: %v", err)
	}
	raw, err := base.Connect(t.Context())
	if err != nil {
		t.Fatalf("connecting: %v", err)
	}
	t.Cleanup(func() { raw.Close() })
	wrapped, err := wrapConn(raw)
	if err != nil {
		t.Fatalf("wrapConn: %v", err)
	}

	const query = "SELECT 1"
	rawStmt, err := raw.Prepare(query)
	if err != nil {
		t.Fatalf("preparing on the driver's connection: %v", err)
	}
	t.Cleanup(func() { rawStmt.Close() })
	wrappedStmt, err := wrapped.Prepare(query)
	if err != nil {
		t.Fatalf("preparing on the wrapper: %v", err)
	}
	t.Cleanup(func() { wrappedStmt.Close() })

	tests := []struct {
		name    string
		check   implements
		raw     any
		wrapped any
	}{
		{"conn ConnBeginTx", is[driver.ConnBeginTx](), raw, wrapped},
		{"conn ConnPrepareContext", is[driver.ConnPrepareContext](), raw, wrapped},
		{"conn ExecerContext", is[driver.ExecerContext](), raw, wrapped},
		{"conn QueryerContext", is[driver.QueryerContext](), raw, wrapped},
		{"conn Pinger", is[driver.Pinger](), raw, wrapped},
		{"conn SessionResetter", is[driver.SessionResetter](), raw, wrapped},
		{"conn Validator", is[driver.Validator](), raw, wrapped},
		{"conn NamedValueChecker", is[driver.NamedValueChecker](), raw, wrapped},
		{"stmt StmtExecContext", is[driver.StmtExecContext](), rawStmt, wrappedStmt},
		{"stmt StmtQueryContext", is[driver.StmtQueryContext](), rawStmt, wrappedStmt},
		{"stmt NamedValueChecker", is[driver.NamedValueChecker](), rawStmt, wrappedStmt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got, want := tt.check(tt.wrapped), tt.check(tt.raw); got != want {
				t.Errorf("wrapper implements it: %t, driver implements it: %t, want the same answer", got, want)
			}
		})
	}
}

// TestNewSealedConnectorAcceptsEveryDSN covers the one way building a pool can
// fail before anything is opened. See scenario 186 in the file header.
//
// The driver checks a connection string at that point only as far as it can
// without opening anything: a query that does not parse, or two VFSes named at
// once. dsn escapes the path and writes a fixed query, so neither should be
// reachable — and Open's error branches after newSealedConnector are therefore
// covered by nothing else. This is that claim in a form that fails when it stops
// being true.
func TestNewSealedConnectorAcceptsEveryDSN(t *testing.T) {
	// Attributes checked: newSealedConnector's error, per path and pool.
	t.Parallel()

	// Copied by hand from scenario 5's rows in dsn_test.go — one per character a file: URL
	// treats specially — so a row added there belongs here too.
	paths := []string{
		"/var/lib/mediaplayer/index.db",
		"/var/lib/what?now/index.db",
		"/var/lib/tag#1/index.db",
		"/var/lib/100%discount/index.db",
		"/Volumes/Filme Über/index.db",
	}
	for _, path := range paths {
		for _, readOnly := range []bool{false, true} {
			if _, err := newSealedConnector(path, readOnly, sealTestLogger()); err != nil {
				t.Errorf("newSealedConnector(%q, readOnly %t) = %v, want nil: the driver has started "+
					"rejecting a connection string dsn builds, so Open's connector branches are reachable "+
					"and want scenarios of their own", path, readOnly, err)
			}
		}
	}
}

// sealTestLogger returns a logger that writes nowhere, for the scenarios in this
// file that are not about what is logged. storage_test.go's discardLogger is the
// same thing on the other side of the package boundary.
func sealTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
