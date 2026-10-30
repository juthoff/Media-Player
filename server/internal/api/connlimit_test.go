// Tests for api.LimitConnections, the listener wrapper that bounds how many
// connections the server holds open in total, how many of those any one remote
// address may hold, and how many any one address group — an IPv6 /64, or an
// IPv4 address on its own — may hold between them.
//
// Placement note: this file is `package api_test`. Everything under test is
// reachable from outside — the constructor is exported and returns a
// net.Listener, and the connections it hands back are ordinary net.Conn values
// whose extra methods a caller finds by type assertion, exactly as net/http
// finds them. cmd/mediaserver wraps its listener with this and nothing else, so
// asserting from outside is asserting the surface that has a caller.
// connlimit_internal_test.go holds what cannot be reached from here: addrHost's
// and addrGroup's fallbacks, the logDue throttle behind logRefusal and
// logSaturation, and the per-address and per-group tables themselves —
// including what they hold after a refusal and after a connection is discarded
// on the shutdown path.
//
// Most scenarios drive a fake listener rather than a real socket, because the
// behaviour under test is about telling addresses apart and every connection to
// a loopback listener arrives from 127.0.0.1. The fake hands out net.Pipe
// connections carrying a remote address the scenario chose, which makes both
// halves observable: what Accept returned, and what happened to a connection it
// did not return. Scenario 13 is the counterweight — one pass over a real TCP
// listener, so nothing here rests on the fake being a faithful stand-in for the
// *net.TCPConn the server actually accepts.
//
// Scenarios:
//  1. no cap at all returns the listener unwrapped — checks, per case: that the
//     returned net.Listener is the same value that went in when all three
//     caps are zero or negative, and that it is not when only the group cap
//     is set
//  2. every connection up to the per-address cap is admitted — checks: the
//     RemoteAddr of each connection Accept returned, that each carries traffic
//     to the connection it was offered as, that none was closed, and that
//     nothing was logged
//  3. the connection past the per-address cap is refused while another address
//     is still admitted — checks: which connection Accept returned next, the
//     refused connection's close count, and that its peer reads EOF
//  4. closing an admitted connection frees that address's slot — checks: that
//     the connection offered after a close is admitted, and that the address is
//     at its cap again afterwards
//  5. closing twice frees only one slot — checks: Close's return value on both
//     calls, that 2*max close-and-reopen cycles each admit, and that the
//     connection past the cap is still refused at the end
//  6. the refusal names no address — checks: the record's level and message,
//     and the absence of the address and its source port from it
//  7. an error from the underlying listener is passed through — checks: the
//     error Accept returned, by errors.Is, and that no connection came with it
//  8. the total cap blocks rather than refusing, and a departure unblocks it —
//     checks: that a connection past the total cap is neither returned nor
//     closed while it waits, that it is admitted once a slot frees, and that a
//     per-address cap of zero refuses nothing however many one host holds
//  9. a per-address refusal never spends a slot in the shared total — checks:
//     that a connection from a second address is admitted immediately after a
//     first address's connection was refused, with the total cap set so that a
//     refusal costing a slot would have blocked it
//  10. Close unblocks an Accept parked on the total cap — checks: the error the
//     parked Accept returned, and that the connection it was holding was closed
//  11. Close is safe to call twice — checks: both return values, and that the
//     underlying listener saw both calls
//  12. a wrapped connection still forwards ReadFrom and CloseWrite — checks:
//     that ReadFrom reaches an underlying io.ReaderFrom rather than a generic
//     copy, the bytes and count it reports on both paths, and that CloseWrite
//     reports errors.ErrUnsupported when the underlying connection has none
//  13. a real TCP listener refuses a second connection from the same host —
//     checks: that the refused client's read returns EOF, that Accept did not
//     return it, the admitted connection's RemoteAddr, that CloseWrite reaches
//     the real connection, and that closing it lets the next one through
//  14. concurrent closes never free more than one slot each — checks: the
//     number of admissions after every admitted connection is closed twice from
//     its own goroutine, with all three caps set, and that the connection past
//     the cap is still refused
//  15. distinct addresses in one /64 are capped together while another /64 and
//     an IPv4 host are still admitted — checks: which connections Accept
//     returned and in what order, the refused connection's close count, and
//     that its peer reads EOF
//  16. a group refusal never spends a slot in the shared total — checks: that a
//     connection from an IPv4 host is admitted immediately after a group
//     refusal, with the total cap set so that a refusal costing a slot would
//     have blocked it, and the refused connection's close count
//  17. closing a connection in a group frees that group's slot — checks: that
//     the connection offered after a close is the one Accept returned, and
//     that the group is at its cap again afterwards
//  18. a group cap of zero disables only that cap — checks: that more
//     addresses from one /64 than any group cap would allow are all admitted,
//     and that the per-address cap still refuses a second connection from one
//     of them
//  19. a group refusal names no address and no group — checks: the record's
//     level and message, and the absence of the refused address, its /64 and
//     its source port from it
//  20. a connection parked on the total cap is logged without its address —
//     checks: that an admission with a slot free logs nothing, the record's
//     level and message once a connection is parked, that the message is not
//     the refusal's, the absence of the address and its source port from it,
//     and that the admission after the wait adds no second record
//  21. a connection with a slot free is admitted even after Close — checks:
//     that Accept returns the connection the underlying listener still had
//     queued when Close was called, that it carries traffic, and that nothing
//     was logged
//
// Out of scope:
//   - Which cap cmd/mediaserver configures from which setting, and that each
//     reaches a running server. cmd/mediaserver/main_test.go's subject, over a
//     real listener and a real HTTP round trip.
//   - Accept's behaviour when the caller stops calling it. net/http's Serve
//     loop is the only caller, and a listener nobody accepts from is a server
//     that is not running.
//   - Whether the kernel sendfile path is actually taken end to end. That is
//     net/http's decision about a concrete connection type; scenario 12 asserts
//     the forwarding that keeps it reachable, which is this wrapper's whole
//     share of it.
package api_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
)

// lockedBuffer is a log destination that is safe to read while a goroutine is
// still writing to it. Several scenarios accept from a goroutine, so a plain
// bytes.Buffer read by the test would be a data race rather than an assertion.
type lockedBuffer struct {
	// mu guards buf.
	mu sync.Mutex
	// buf holds every record written so far.
	buf bytes.Buffer
}

// Write appends to the buffer.
func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newTestLogger returns a logger writing JSON into a buffer the caller can
// read, at debug level so nothing a scenario asserts on is filtered out before
// it is written.
//
// The time attribute is dropped: the redaction scenarios search a record for a
// five-digit source port, and a nanosecond timestamp is a run of digits that
// would occasionally contain one and fail the search on a record that is fine.
func newTestLogger() (*slog.Logger, *lockedBuffer) {
	var recorded lockedBuffer
	handler := slog.NewJSONHandler(&recorded, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})
	return slog.New(handler), &recorded
}

// fakeConn is one end of a net.Pipe, reporting whatever remote address the
// scenario that created it asked for.
//
// The pipe is what makes a refusal observable without reaching into the
// wrapper: a connection the listener closed is one whose peer reads EOF, and a
// connection Accept returned is one the test can write through and read at the
// far end. It deliberately implements neither io.ReaderFrom nor CloseWrite —
// scenario 12 needs a connection on each side of both assertions, and this is
// the side without them.
type fakeConn struct {
	// Conn is the test's end of the pipe, answering everything this type does
	// not override.
	net.Conn
	// remote is the address the wrapper buckets this connection under.
	remote net.Addr
	// peer is the other end of the pipe, held by the test.
	peer net.Conn
	// closes counts how many times Close reached the underlying connection,
	// which is the count sync.Once has to hold at one.
	closes atomic.Int64
}

// RemoteAddr returns the address this connection is pretending to come from.
func (c *fakeConn) RemoteAddr() net.Addr { return c.remote }

// Close records the call and closes the pipe end.
func (c *fakeConn) Close() error {
	c.closes.Add(1)
	return c.Conn.Close()
}

// sendfileConn is a fakeConn that also implements io.ReaderFrom, standing in
// for the *net.TCPConn whose own ReadFrom is the kernel sendfile path
// streamMedia depends on. Scenario 12 uses it to tell forwarding apart from a
// generic copy, which no assertion on the bytes alone can do.
type sendfileConn struct {
	// fakeConn supplies the pipe, the remote address and the close count;
	// this type adds only ReadFrom on top.
	*fakeConn
	// received is everything ReadFrom was given, so the test can assert the
	// forwarding carried the whole source rather than merely being called.
	received bytes.Buffer
	// calls counts how many times ReadFrom was reached.
	calls atomic.Int64
}

// ReadFrom records the call and drains src, standing in for a connection that
// hands the copy to the kernel.
func (c *sendfileConn) ReadFrom(src io.Reader) (int64, error) {
	c.calls.Add(1)
	return c.received.ReadFrom(src)
}

// fakeListener hands out connections a scenario queued, in the order it queued
// them, and reports an error once the queue is shut.
type fakeListener struct {
	// incoming carries the queued connections. Closing it is how a scenario,
	// or the wrapper's own Close, makes Accept fail.
	incoming chan net.Conn
	// closeOnce guards incoming, since Close is called more than once by
	// design in scenario 11.
	closeOnce sync.Once
	// closes counts the Close calls that reached this listener.
	closes atomic.Int64
}

// newFakeListener returns a listener with room for the connections a scenario
// queues up front, so offering one never blocks the test goroutine.
func newFakeListener() *fakeListener {
	return &fakeListener{incoming: make(chan net.Conn, 64)}
}

// Accept returns the next queued connection, or net.ErrClosed once the queue is
// shut — the same error a real listener answers with after it is closed.
func (l *fakeListener) Accept() (net.Conn, error) {
	conn, ok := <-l.incoming
	if !ok {
		return nil, net.ErrClosed
	}
	return conn, nil
}

// Close shuts the queue, so every later Accept reports net.ErrClosed.
func (l *fakeListener) Close() error {
	l.closes.Add(1)
	l.closeOnce.Do(func() { close(l.incoming) })
	return nil
}

// Addr reports a plausible bound address. Nothing under test reads it; the
// wrapper embeds this listener so that callers of the wrapper can.
func (l *fakeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
}

// offer queues a connection arriving from host and returns it, so the scenario
// can watch what the wrapper did with it.
//
// The port differs on every call, because two connections from one address are
// exactly the case under test and a bucket keyed on host and port would look
// correct if they shared one.
func (l *fakeListener) offer(t *testing.T, host string) *fakeConn {
	t.Helper()

	conn := newFakeConn(t, host)
	l.incoming <- conn
	return conn
}

// newFakeConn builds one pipe-backed connection from host, cleaned up with the
// test.
func newFakeConn(t *testing.T, host string) *fakeConn {
	t.Helper()

	server, client := net.Pipe()
	conn := &fakeConn{
		Conn:   server,
		remote: &net.TCPAddr{IP: net.ParseIP(host), Port: 40000 + int(nextToken.Add(1)%20000)},
		peer:   client,
	}
	t.Cleanup(func() {
		conn.Conn.Close()
		client.Close()
	})
	return conn
}

// nextToken hands out the source ports and the payloads that have to differ
// between connections. Package-level because scenarios run in parallel and each
// one's connections still have to differ from the others' only in ways that do
// not matter.
var nextToken atomic.Int32

// acceptResult is one return from Accept, carried off the goroutine that made
// the call.
type acceptResult struct {
	// conn is the connection Accept returned, nil whenever err is set.
	conn net.Conn
	// err is the error Accept returned, nil when a connection was admitted.
	err error
}

// acceptAsync starts an Accept and returns the channel its result will arrive
// on, so a scenario can assert that it blocked as well as what it returned.
func acceptAsync(l net.Listener) <-chan acceptResult {
	got := make(chan acceptResult, 1)
	go func() {
		conn, err := l.Accept()
		got <- acceptResult{conn: conn, err: err}
	}()
	return got
}

// admitted waits for an Accept to return a connection, failing the test if it
// errors or never returns — which is what the wrapper does when every remaining
// candidate was refused, and is a hang rather than a failure without a
// deadline.
func admitted(t *testing.T, got <-chan acceptResult) net.Conn {
	t.Helper()

	select {
	case r := <-got:
		if r.err != nil {
			t.Fatalf("Accept() = %v, want a connection", r.err)
		}
		return r.conn
	case <-time.After(10 * time.Second):
		t.Fatal("Accept() did not return within 10s, want the next admitted connection")
	}
	return nil
}

// accept is the common case: start an Accept and wait for the connection it
// admits.
func accept(t *testing.T, l net.Listener) net.Conn {
	t.Helper()
	return admitted(t, acceptAsync(l))
}

// stillWaiting asserts that an Accept has not returned yet, which is the whole
// difference between the total cap (which blocks) and the per-address and
// per-group ones (which refuse). why goes into the failure message, since each
// caller is making a different argument.
func stillWaiting(t *testing.T, got <-chan acceptResult, why string) {
	t.Helper()

	select {
	case r := <-got:
		t.Fatalf("Accept() returned (%v, %v) instead of waiting: %s", r.conn, r.err, why)
	case <-time.After(250 * time.Millisecond):
	}
}

// awaitLogged returns the log once it contains want, failing the test if it
// never does. For a line written by the accept goroutine, which the test can
// observe but not wait on directly.
func awaitLogged(t *testing.T, logged *lockedBuffer, want string) string {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if record := logged.String(); strings.Contains(record, want) {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("the log is %q after 10s, want it to contain %s", logged.String(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// peerRead returns the error a read at conn's far end reports, which is io.EOF
// once the listener has closed conn.
//
// The read runs on its own goroutine rather than under a deadline: net.Pipe
// refuses to set one on either end once either end is closed, which is exactly
// the state a refused connection is in by the time a scenario asks.
func peerRead(t *testing.T, conn *fakeConn) error {
	t.Helper()

	got := make(chan error, 1)
	go func() {
		_, err := conn.peer.Read(make([]byte, 1))
		got <- err
	}()

	select {
	case err := <-got:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the connection's peer neither read anything nor saw the connection close within 5s")
	}
	return nil
}

// carries reports whether conn is the wrapper's view of want, by writing a
// token through it and reading that token at want's own peer.
//
// Identity rather than similarity: two connections offered from one address
// differ in nothing an assertion on RemoteAddr could see, and "the refused one
// was never returned" is precisely a claim about which of them came back.
func carries(t *testing.T, conn net.Conn, want *fakeConn) bool {
	t.Helper()

	token := fmt.Sprintf("token-%d\n", nextToken.Add(1))
	read := make(chan string, 1)
	go func() {
		buf := make([]byte, len(token))
		if _, err := io.ReadFull(want.peer, buf); err != nil {
			read <- ""
			return
		}
		read <- string(buf)
	}()

	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("setting a write deadline on an admitted connection: %v", err)
	}
	if _, err := conn.Write([]byte(token)); err != nil {
		// A write to the wrong pipe has no reader and times out, which is one
		// of the two ways this answers "no".
		return false
	}

	select {
	case got := <-read:
		return got == token
	case <-time.After(5 * time.Second):
		return false
	}
}

// TestLimitConnections checks all three connection caps — total, per address
// and per address group — and how they combine. See the file header for the
// scenario list and for why the listener is usually a fake.
func TestLimitConnections(t *testing.T) {
	t.Parallel()

	// Two is the smallest per-address cap that still has an inside: one
	// connection below it, one at it, and one past it. Every scenario is
	// written against this constant rather than against the number, so the cap
	// can move without the assertions changing meaning.
	const maxPerAddress = 2

	t.Run("no cap at all returns the listener unwrapped", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			limits api.ConnLimits
		}{
			{name: "all three zero, which is what a household that disabled them gets", limits: api.ConnLimits{}},
			{
				// internal/config.Validate refuses a negative value for
				// any of them, so this is the defensive reading rather than
				// a reachable configuration — and it is the reading the caps
				// share with every other numeric setting.
				name:   "all three negative, which no configuration can produce",
				limits: api.ConnLimits{Total: -1, PerAddress: -1, PerAddressGroup: -1},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that the returned net.Listener is the
				// same value that went in.
				t.Parallel()

				// A wrapper that admitted everything would still cost a
				// mutex, a map and an allocation per connection on a Pi, and
				// would still hide the concrete listener type from anything
				// that asserts on it. Handing the listener straight back is
				// cheaper than being careful.
				logger, _ := newTestLogger()
				raw := newFakeListener()

				if got := api.LimitConnections(raw, tc.limits, logger); got != net.Listener(raw) {
					t.Errorf("LimitConnections(l, %+v) = %T, want the listener it was given",
						tc.limits, got)
				}
			})
		}

		t.Run("a group cap alone still wraps the listener", func(t *testing.T) {
			// Attributes checked: that the returned net.Listener is not the
			// value that went in.
			t.Parallel()

			// The counterweight to the rows above: an "all zero" check that
			// forgot the third field would hand back the bare listener for a
			// deployment that turned the other two off and kept this one, and
			// the group cap would silently stop existing.
			logger, _ := newTestLogger()
			raw := newFakeListener()

			if got := api.LimitConnections(raw, api.ConnLimits{PerAddressGroup: 4}, logger); got == net.Listener(raw) {
				t.Error("LimitConnections(l, {PerAddressGroup: 4}) returned the listener unwrapped, " +
					"want a wrapper enforcing the group cap")
			}
		})
	})

	t.Run("every connection up to the per-address cap is admitted", func(t *testing.T) {
		// Attributes checked: the RemoteAddr of each connection Accept
		// returned, that each carries traffic to the connection it was offered
		// as, each fakeConn's close count, and that nothing was logged.
		t.Parallel()

		const host = "10.0.0.5"
		logger, logged := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: maxPerAddress}, logger)

		offered := make([]*fakeConn, 0, maxPerAddress)
		for range maxPerAddress {
			offered = append(offered, raw.offer(t, host))
		}

		for i, want := range offered {
			conn := accept(t, limited)
			if got := conn.RemoteAddr().(*net.TCPAddr).IP.String(); got != host {
				t.Errorf("connection %d: RemoteAddr = %s, want the address it arrived from, %s",
					i+1, got, host)
			}
			if !carries(t, conn, want) {
				t.Errorf("connection %d is not the one offered %d places into the queue; the "+
					"wrapper must hand back the connections it admitted, in order", i+1, i+1)
			}
			if got := want.closes.Load(); got != 0 {
				t.Errorf("connection %d was closed %d time(s) on the way through; an admitted "+
					"connection is handed to the caller open", i+1, got)
			}
		}
		// A cap that refused something below itself would be a household
		// finding half its devices unable to load a page.
		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: no connection was refused", got)
		}
	})

	t.Run("the connection past the per-address cap is refused while another address is still admitted", func(t *testing.T) {
		// Attributes checked: which connection Accept returned next, the
		// refused connection's close count, and that its peer reads EOF.
		t.Parallel()

		// The whole point of counting per address rather than in aggregate: a
		// flood from one LAN host must not cost the rest of the household the
		// service the cap exists to protect. So the refusal and the admission
		// are asserted together, from one queue, in the order they arrived.
		const flooding, quiet = "10.0.0.5", "10.0.0.6"
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: maxPerAddress}, logger)

		for range maxPerAddress {
			raw.offer(t, flooding)
		}
		refused := raw.offer(t, flooding)
		quietConn := raw.offer(t, quiet)

		for range maxPerAddress {
			accept(t, limited)
		}

		next := accept(t, limited)
		if !carries(t, next, quietConn) {
			t.Fatal("Accept() returned the connection past the flooding address's cap, or a " +
				"connection that is not the quiet address's; the refused one must be skipped " +
				"rather than handed to net/http")
		}
		if got := next.RemoteAddr().(*net.TCPAddr).IP.String(); got != quiet {
			t.Errorf("Accept().RemoteAddr() = %s, want the quiet address %s", got, quiet)
		}
		if got := refused.closes.Load(); got != 1 {
			t.Errorf("the refused connection was closed %d time(s), want exactly 1 — a refusal "+
				"that leaves the socket open is a file descriptor a flood can still spend", got)
		}
		// Closed immediately rather than left to a read timeout: the client
		// has to learn it was refused now, before it has sent a request.
		if err := peerRead(t, refused); !errors.Is(err, io.EOF) {
			t.Errorf("reading at the refused connection's peer = %v, want io.EOF", err)
		}
	})

	t.Run("closing an admitted connection frees that address's slot", func(t *testing.T) {
		// Attributes checked: that the connection offered after a close is the
		// one Accept returned, and that the address is at its cap again
		// afterwards — the connection behind it is refused and closed.
		t.Parallel()

		const host = "10.0.0.7"
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: maxPerAddress}, logger)

		for range maxPerAddress {
			raw.offer(t, host)
		}
		held := make([]net.Conn, 0, maxPerAddress)
		for range maxPerAddress {
			held = append(held, accept(t, limited))
		}

		if err := held[0].Close(); err != nil {
			t.Fatalf("closing an admitted connection: %v", err)
		}

		replacement := raw.offer(t, host)
		behind := raw.offer(t, host)

		if next := accept(t, limited); !carries(t, next, replacement) {
			t.Fatal("the connection offered after a close was not the one Accept returned; a " +
				"slot released by a departing device has to be usable by the next one")
		}
		// And only one slot: the address is back at its cap, so the connection
		// behind the replacement is refused exactly as the first flood was.
		// Shutting the queue is what turns "refused, so Accept loops" into an
		// observable return rather than a wait.
		raw.Close()
		if _, err := limited.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("Accept() = %v after the queue was shut, want net.ErrClosed — the connection "+
				"behind the replacement should have been refused rather than returned", err)
		}
		if got := behind.closes.Load(); got != 1 {
			t.Errorf("the connection behind the replacement was closed %d time(s), want 1: one "+
				"close must free one slot, not two", got)
		}
	})

	t.Run("closing twice frees only one slot", func(t *testing.T) {
		// Attributes checked: Close's return value on both calls, that every
		// one of 2*max close-and-reopen cycles is admitted, and that the
		// connection past the cap is still refused at the end.
		t.Parallel()

		// net/http closes a connection itself on some error paths on top of
		// whatever the caller did — http.Server.Close, which cmd/mediaserver
		// defers, closes every tracked connection while that connection's own
		// serve goroutine may be closing it too — so a doubled Close is a real
		// state rather than a hypothetical one. Releasing twice would drive
		// the count below zero, and the address would then be handed more
		// connections than the cap allows for the rest of the listener's life,
		// which is why the cycles below run twice the cap and end on a refusal.
		const host = "10.0.0.8"
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: maxPerAddress}, logger)

		for range maxPerAddress {
			raw.offer(t, host)
		}
		held := make([]net.Conn, 0, maxPerAddress)
		for range maxPerAddress {
			held = append(held, accept(t, limited))
		}

		for cycle := range 2 * maxPerAddress {
			victim := held[cycle%maxPerAddress]
			if err := victim.Close(); err != nil {
				t.Fatalf("cycle %d: first Close() = %v, want nil", cycle, err)
			}
			// The second call must be as quiet as the first: it is the same
			// connection value net/http holds, and an error out of a repeat
			// close would surface as a spurious log line on a teardown that
			// went exactly as it should.
			if err := victim.Close(); err != nil {
				t.Errorf("cycle %d: second Close() = %v, want the first call's result repeated, nil",
					cycle, err)
			}

			replacement := raw.offer(t, host)
			conn := accept(t, limited)
			if !carries(t, conn, replacement) {
				t.Fatalf("cycle %d: the connection offered after a doubled close was not admitted", cycle)
			}
			held[cycle%maxPerAddress] = conn
		}

		// The count is still exactly the cap after four doubled closes, which
		// a double release would have left at zero or below.
		past := raw.offer(t, host)
		raw.Close()
		if _, err := limited.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("Accept() = %v, want net.ErrClosed: after %d doubled closes the address is "+
				"still at its cap, so this connection must be refused", err, 2*maxPerAddress)
		}
		if got := past.closes.Load(); got != 1 {
			t.Errorf("the connection past the cap was closed %d time(s), want 1 — a doubled Close "+
				"released a slot twice and widened the cap", got)
		}
	})

	t.Run("the refusal names no address", func(t *testing.T) {
		// Attributes checked: the log record's level and message, and the
		// absence of the refused address and its source port from the record.
		t.Parallel()

		// On a home LAN an address identifies which household member's device
		// made the connection. A connection cap is not a good enough reason to
		// start recording that, which is the same judgement ratelimit.go's
		// pairing limiter makes about the address it counts against.
		const host = "192.0.2.77"
		logger, logged := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: maxPerAddress}, logger)

		for range maxPerAddress {
			raw.offer(t, host)
		}
		refused := raw.offer(t, host)
		for range maxPerAddress {
			accept(t, limited)
		}
		raw.Close()
		if _, err := limited.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept() = %v, want net.ErrClosed once the queue is shut", err)
		}

		record := logged.String()
		// The refusal is recorded — an operator watching a device fail to
		// connect has to be able to see that the server refused it on purpose,
		// and at a level that shows up in the add-on's log pane.
		for _, want := range []string{`"level":"WARN"`, "refused a connection", "one address"} {
			if !strings.Contains(record, want) {
				t.Errorf("the log record is %s, want it to contain %s", record, want)
			}
		}
		if strings.Contains(record, host) {
			t.Errorf("the log record carries the refused address: %s", record)
		}
		port := fmt.Sprint(refused.RemoteAddr().(*net.TCPAddr).Port)
		if strings.Contains(record, port) {
			t.Errorf("the log record carries the refused connection's source port, which "+
				"identifies the device as surely as the address does: %s", record)
		}
	})

	t.Run("an error from the underlying listener is passed through", func(t *testing.T) {
		// Attributes checked: the error Accept returned, by errors.Is, and the
		// connection it returned alongside it.
		t.Parallel()

		// A listener that has failed permanently — closed under the server, or
		// out of file descriptors — must stop net/http's accept loop rather
		// than be swallowed into another turn of it, which is what the refusal
		// path does with a connection it will not admit.
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: 4, PerAddress: maxPerAddress}, logger)
		raw.Close()

		conn, err := limited.Accept()
		if !errors.Is(err, net.ErrClosed) {
			t.Errorf("Accept() = %v, want the underlying listener's error", err)
		}
		if conn != nil {
			t.Errorf("Accept() returned %v alongside the error, want no connection", conn)
		}
	})

	t.Run("the total cap blocks rather than refusing, and a departure unblocks it", func(t *testing.T) {
		// Attributes checked: that a connection past the total cap is neither
		// returned nor closed while it waits, that it is admitted once a slot
		// frees, and that a per-address cap of zero refuses nothing.
		t.Parallel()

		// The total cap answers differently from the other two on purpose. A
		// connection past the shared total waits for a slot, so a brief burst
		// above the cap still drains rather than failing; a connection past
		// one address's or one group's own quota is refused outright, because
		// it has already had its share. Every connection here comes from one
		// host with the per-address cap disabled, which is also what says a
		// zero per-address cap counts nothing.
		const host = "10.0.0.10"
		const maxTotal = 2
		logger, logged := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: maxTotal}, logger)

		for range maxTotal {
			raw.offer(t, host)
		}
		held := make([]net.Conn, 0, maxTotal)
		for range maxTotal {
			held = append(held, accept(t, limited))
		}

		waiting := raw.offer(t, host)
		pending := acceptAsync(limited)
		stillWaiting(t, pending, "a connection past the total cap waits for a slot rather than "+
			"being handed over or refused")
		if got := waiting.closes.Load(); got != 0 {
			t.Errorf("the waiting connection was closed %d time(s), want 0 — the total cap holds "+
				"a connection until a slot frees, it does not refuse it", got)
		}

		if err := held[0].Close(); err != nil {
			t.Fatalf("closing an admitted connection: %v", err)
		}
		if conn := admitted(t, pending); !carries(t, conn, waiting) {
			t.Error("the connection admitted once a slot freed was not the one that had been waiting")
		}

		// Three connections from one host, none refused: a per-address cap of
		// zero is no cap at all, so no refusal was logged. The wait itself is
		// logged, which is scenario 20's subject rather than this one's.
		if got := logged.String(); strings.Contains(got, "refused a connection") {
			t.Errorf("the log is %s, want no refusal: a per-address cap of zero refuses nothing, "+
				"however many connections one host holds", got)
		}
	})

	t.Run("a per-address refusal never spends a slot in the shared total", func(t *testing.T) {
		// Attributes checked: that a connection from a second address is
		// admitted immediately after a first address's connection was refused,
		// and the refused connection's close count.
		t.Parallel()

		// The reason the per-address check runs first. With the total cap set
		// to exactly the number of connections that will be admitted, a
		// refusal that had taken a slot on its way out would leave the second
		// address's connection waiting for one that is never coming back —
		// which is the flood-denies-the-household failure the caps exist to
		// prevent, reintroduced by the wrapper meant to stop it.
		const flooding, quiet = "10.0.0.11", "10.0.0.12"
		const maxTotal = 2
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: maxTotal, PerAddress: 1}, logger)

		raw.offer(t, flooding)
		refused := raw.offer(t, flooding)
		quietConn := raw.offer(t, quiet)

		accept(t, limited)
		next := accept(t, limited)

		if !carries(t, next, quietConn) {
			t.Fatal("the connection admitted after a refusal was not the quiet address's")
		}
		if got := refused.closes.Load(); got != 1 {
			t.Errorf("the refused connection was closed %d time(s), want 1", got)
		}
	})

	t.Run("Close unblocks an Accept parked on the total cap", func(t *testing.T) {
		// Attributes checked: the error the parked Accept returned, and that
		// the connection it was holding was closed.
		t.Parallel()

		// Without this, a server whose connections are all in use would hang
		// in Accept until one of them ended, and http.Server.Shutdown would be
		// waiting on a goroutine that is waiting on a connection nobody is
		// going to close.
		const host = "10.0.0.13"
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: 1}, logger)

		raw.offer(t, host)
		accept(t, limited)

		parked := raw.offer(t, host)
		pending := acceptAsync(limited)
		stillWaiting(t, pending, "the only slot is held, so this Accept has nothing to return yet")

		if err := limited.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}

		select {
		case r := <-pending:
			// The underlying listener's own error rather than a sentinel
			// invented here: net/http's accept loop decides what to do about a
			// dead listener by looking at exactly this value.
			if !errors.Is(r.err, net.ErrClosed) {
				t.Errorf("the parked Accept() = (%v, %v), want net.ErrClosed", r.conn, r.err)
			}
			if r.conn != nil {
				t.Errorf("the parked Accept() returned %v alongside the error, want no connection", r.conn)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the parked Accept() did not return within 10s of Close()")
		}

		if got := parked.closes.Load(); got != 1 {
			t.Errorf("the connection the parked Accept was holding was closed %d time(s), want 1 — "+
				"a shutdown that drops it unclosed leaks the socket", got)
		}
	})

	t.Run("Close is safe to call twice", func(t *testing.T) {
		// Attributes checked: both Close return values, and the number of
		// closes the underlying listener saw.
		t.Parallel()

		// http.Server.Close closes the listener, and cmd/mediaserver defers
		// srv.Close on top of a Shutdown that already did. A second Close that
		// closed the done channel again would panic on the accept goroutine's
		// own path rather than on the caller's, which is the worst place for
		// it.
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: 4, PerAddress: maxPerAddress}, logger)

		if err := limited.Close(); err != nil {
			t.Errorf("first Close() = %v, want nil", err)
		}
		if err := limited.Close(); err != nil {
			t.Errorf("second Close() = %v, want nil", err)
		}
		// Forwarded every time rather than swallowed after the first: the
		// underlying listener owns the file descriptor, and whether closing it
		// twice is an error is its answer to give.
		if got := raw.closes.Load(); got != 2 {
			t.Errorf("the underlying listener saw %d Close call(s), want 2", got)
		}
	})

	t.Run("a wrapped connection still forwards ReadFrom and CloseWrite", func(t *testing.T) {
		t.Parallel()

		// net/http picks the kernel sendfile path, and its half-close-then-
		// wait teardown, by asserting on the connection Accept returned. A
		// wrapper that hides either method silently costs streamMedia the
		// sendfile path it was built around — which is why the wrapper
		// forwards both rather than relying on embedding, and why both are
		// asserted here on a connection that has them and one that does not.
		const host = "10.0.0.14"
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: maxPerAddress}, logger)

		t.Run("ReadFrom reaches an underlying io.ReaderFrom", func(t *testing.T) {
			// Attributes checked: the number of times the underlying
			// ReadFrom was called, the count it returned, and the bytes it
			// received.
			underlying := &sendfileConn{fakeConn: newFakeConn(t, host)}
			raw.incoming <- underlying

			conn := accept(t, limited)
			rf, ok := conn.(io.ReaderFrom)
			if !ok {
				t.Fatalf("the admitted connection (%T) is not an io.ReaderFrom; net/http asserts "+
					"on exactly this to reach the kernel sendfile path", conn)
			}

			const payload = "a frame of a film somebody is halfway through"
			n, err := rf.ReadFrom(strings.NewReader(payload))
			if err != nil {
				t.Fatalf("ReadFrom() = %v, want nil", err)
			}
			if n != int64(len(payload)) {
				t.Errorf("ReadFrom() = %d bytes, want %d", n, len(payload))
			}
			if got := underlying.calls.Load(); got != 1 {
				t.Errorf("the underlying ReadFrom was called %d time(s), want 1 — a generic copy "+
					"here is the sendfile path quietly lost", got)
			}
			if got := underlying.received.String(); got != payload {
				t.Errorf("the underlying connection received %q, want %q", got, payload)
			}
			conn.Close()
		})

		t.Run("ReadFrom falls back to a copy when the connection has none", func(t *testing.T) {
			// Attributes checked: the count ReadFrom returned and the bytes
			// that arrived at the connection's peer.
			underlying := raw.offer(t, host)

			conn := accept(t, limited)
			rf, ok := conn.(io.ReaderFrom)
			if !ok {
				t.Fatalf("the admitted connection (%T) is not an io.ReaderFrom", conn)
			}

			// A pipe has no reader until something reads, so the copy and the
			// read have to run at once.
			const payload = "a response written the ordinary way"
			read := make(chan string, 1)
			go func() {
				buf := make([]byte, len(payload))
				if _, err := io.ReadFull(underlying.peer, buf); err != nil {
					read <- ""
					return
				}
				read <- string(buf)
			}()

			n, err := rf.ReadFrom(strings.NewReader(payload))
			if err != nil {
				t.Fatalf("ReadFrom() = %v, want nil", err)
			}
			if n != int64(len(payload)) {
				t.Errorf("ReadFrom() = %d bytes, want %d", n, len(payload))
			}
			select {
			case got := <-read:
				if got != payload {
					t.Errorf("the peer read %q, want %q — the fallback must copy into the wrapped "+
						"connection rather than into the wrapper, which would recurse", got, payload)
				}
			case <-time.After(5 * time.Second):
				t.Error("nothing reached the connection's peer within 5s")
			}
			conn.Close()
		})

		t.Run("CloseWrite reports ErrUnsupported when the connection has none", func(t *testing.T) {
			// Attributes checked: that the admitted connection offers
			// CloseWrite at all, and the error it returns.
			raw.offer(t, host)

			conn := accept(t, limited)
			cw, ok := conn.(interface{ CloseWrite() error })
			if !ok {
				t.Fatalf("the admitted connection (%T) has no CloseWrite; net/http's own "+
					"closeWriteAndWait finds it by exactly this assertion", conn)
			}

			// Not net.ErrClosed: the connection is alive and well, it is this
			// operation on it that is unavailable, and a caller told otherwise
			// would stop writing a response it could still finish.
			err := cw.CloseWrite()
			if !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("CloseWrite() = %v, want errors.ErrUnsupported", err)
			}
			if errors.Is(err, net.ErrClosed) {
				t.Errorf("CloseWrite() = %v, want an error that does not claim the connection is gone", err)
			}
			conn.Close()
		})
	})

	t.Run("a real TCP listener refuses a second connection from the same host", func(t *testing.T) {
		// Attributes checked: that the refused client's read returns EOF, that
		// Accept did not return it, the admitted connection's RemoteAddr, that
		// CloseWrite reaches the real connection, and that closing it lets the
		// next one through.
		t.Parallel()

		// The counterweight to the fake above: real *net.TCPConn values, a
		// real *net.TCPAddr for addrHost to read, and a real accept queue
		// behind it. A cap of one is what makes a loopback listener able to
		// show this at all — every client here shares the host 127.0.0.1,
		// which is exactly the bucketing the wrapper does.
		raw, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listening on loopback: %v", err)
		}
		t.Cleanup(func() { raw.Close() })

		logger, logged := newTestLogger()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: 1}, logger)

		first, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatalf("dialling the wrapped listener: %v", err)
		}
		t.Cleanup(func() { first.Close() })

		conn := accept(t, limited)
		if got, ok := conn.RemoteAddr().(*net.TCPAddr); !ok || !got.IP.IsLoopback() {
			t.Errorf("Accept().RemoteAddr() = %v, want a loopback *net.TCPAddr", conn.RemoteAddr())
		}
		// The real half of scenario 12: a *net.TCPConn has CloseWrite, so the
		// wrapper's forwarding has to find it rather than report it missing.
		if cw, ok := conn.(interface{ CloseWrite() error }); !ok {
			t.Errorf("the admitted connection (%T) has no CloseWrite", conn)
		} else if err := cw.CloseWrite(); err != nil {
			t.Errorf("CloseWrite() on a real TCP connection = %v, want nil", err)
		}

		// Dialled while the host is already at its cap. The dial itself
		// succeeds — the kernel completes the handshake before anything in
		// this process sees it — so what the client observes is the close.
		second, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatalf("dialling a second time: %v", err)
		}
		t.Cleanup(func() { second.Close() })

		pending := acceptAsync(limited)

		if err := second.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			t.Fatalf("setting a read deadline on the refused connection: %v", err)
		}
		if n, err := second.Read(make([]byte, 1)); err == nil {
			t.Fatalf("the refused connection read %d byte(s), want it closed by the server", n)
		}
		stillWaiting(t, pending, "the refused connection must never reach net/http")

		// One departure, one slot: the third client is admitted where the
		// second was not, and it is the parked Accept above that returns it.
		if err := conn.Close(); err != nil {
			t.Fatalf("closing the admitted connection: %v", err)
		}
		third, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatalf("dialling after a slot was freed: %v", err)
		}
		t.Cleanup(func() { third.Close() })

		admitted(t, pending).Close()

		if want := "refused a connection"; !strings.Contains(logged.String(), want) {
			t.Errorf("the log is %s, want it to record %q", logged.String(), want)
		}
		if strings.Contains(logged.String(), "127.0.0.1") {
			t.Errorf("the log record carries the client's address: %s", logged.String())
		}
	})

	t.Run("concurrent closes never free more than one slot each", func(t *testing.T) {
		// Attributes checked: that every one of max fresh connections is
		// admitted after max connections are each closed twice from their own
		// goroutines, and that the connection past the cap is still refused.
		t.Parallel()

		// The state this guards is shared: Accept runs on net/http's accept
		// loop while a connection it already returned releases its own slots
		// from whatever goroutine closed it. Run this with -race — a missing
		// lock, or a release outside sync.Once, shows up here and nowhere
		// else. All three caps are set, so each close gives back an entry in
		// both maps and a semaphore slot in the same call.
		const host = "10.0.0.9"
		const width = 8
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: width, PerAddress: width, PerAddressGroup: width}, logger)

		for range width {
			raw.offer(t, host)
		}
		held := make([]net.Conn, 0, width)
		for range width {
			held = append(held, accept(t, limited))
		}

		var wg sync.WaitGroup
		for _, conn := range held {
			wg.Add(2)
			for range 2 {
				go func() {
					defer wg.Done()
					if err := conn.Close(); err != nil {
						t.Errorf("Close() = %v, want nil from either caller", err)
					}
				}()
			}
		}
		wg.Wait()

		for i := range width {
			raw.offer(t, host)
			if conn := accept(t, limited); conn == nil {
				t.Fatalf("connection %d of %d was not admitted after every slot was released", i+1, width)
			}
		}

		past := raw.offer(t, host)
		raw.Close()
		if _, err := limited.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("Accept() = %v, want net.ErrClosed: the address is at its cap again, so this "+
				"connection must be refused", err)
		}
		if got := past.closes.Load(); got != 1 {
			t.Errorf("the connection past the cap was closed %d time(s), want 1 — concurrent "+
				"doubled closes released more slots than there were connections", got)
		}
	})

	t.Run("distinct addresses in one /64 are capped together while another /64 and an IPv4 host are still admitted", func(t *testing.T) {
		// Attributes checked: which connections Accept returned and in what
		// order, the refused connection's close count, and that its peer reads
		// EOF.
		t.Parallel()

		// This is issue #365: an IPv6 host can draw as many addresses from its
		// /64 as it likes, so a per-address cap alone counts one host many
		// times over. Every address below holds a single connection — well
		// under the per-address cap — so the refusal can only be the group's.
		// The neighbouring /64 and the IPv4 host behind it are what say the
		// group is the /64 and nothing wider.
		const maxPerGroup = 3
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw,
			api.ConnLimits{PerAddress: maxPerAddress, PerAddressGroup: maxPerGroup}, logger)

		inGroup := make([]*fakeConn, 0, maxPerGroup)
		for i := range maxPerGroup {
			inGroup = append(inGroup, raw.offer(t, fmt.Sprintf("2001:db8:1:2::%x", i+1)))
		}
		refused := raw.offer(t, "2001:db8:1:2::ff")
		neighbour := raw.offer(t, "2001:db8:1:3::a")
		v4 := raw.offer(t, "10.0.0.20")

		for i, want := range inGroup {
			if conn := accept(t, limited); !carries(t, conn, want) {
				t.Fatalf("connection %d in the group was not admitted in order; the group cap "+
					"must admit up to itself", i+1)
			}
		}
		if conn := accept(t, limited); !carries(t, conn, neighbour) {
			t.Fatal("Accept() did not return the neighbouring /64's connection next; the one " +
				"past the group cap must be skipped, and a different /64 is a different group")
		}
		if conn := accept(t, limited); !carries(t, conn, v4) {
			t.Fatal("Accept() did not return the IPv4 host's connection; an IPv4 address is " +
				"its own group and shares nothing with any /64")
		}
		if got := refused.closes.Load(); got != 1 {
			t.Errorf("the connection past the group cap was closed %d time(s), want exactly 1", got)
		}
		if err := peerRead(t, refused); !errors.Is(err, io.EOF) {
			t.Errorf("reading at the refused connection's peer = %v, want io.EOF", err)
		}
	})

	t.Run("a group refusal never spends a slot in the shared total", func(t *testing.T) {
		// Attributes checked: that a connection from an IPv4 host is admitted
		// immediately after a group refusal, and the refused connection's close
		// count.
		t.Parallel()

		// Scenario 9's argument for the group: the total cap is exactly the
		// number of connections that will be admitted, so a group refusal that
		// took a total slot on its way out would leave the IPv4 host waiting
		// for a slot that never comes back.
		const maxTotal = 2
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw,
			api.ConnLimits{Total: maxTotal, PerAddress: maxPerAddress, PerAddressGroup: 1}, logger)

		raw.offer(t, "2001:db8:1:2::a")
		refused := raw.offer(t, "2001:db8:1:2::b")
		quiet := raw.offer(t, "10.0.0.21")

		accept(t, limited)
		if next := accept(t, limited); !carries(t, next, quiet) {
			t.Fatal("the connection admitted after a group refusal was not the IPv4 host's")
		}
		if got := refused.closes.Load(); got != 1 {
			t.Errorf("the connection refused by the group cap was closed %d time(s), want 1 — "+
				"closed at once rather than parked on the total cap", got)
		}
	})

	t.Run("closing a connection in a group frees that group's slot", func(t *testing.T) {
		// Attributes checked: that the connection offered after a close is the
		// one Accept returned, and that the group is at its cap again
		// afterwards — the connection behind it is refused and closed.
		t.Parallel()

		// The group cap alone, with the per-address one off, so nothing but the
		// group table decides admission here.
		const maxPerGroup = 2
		logger, _ := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddressGroup: maxPerGroup}, logger)

		raw.offer(t, "2001:db8:1:2::1")
		raw.offer(t, "2001:db8:1:2::2")
		first := accept(t, limited)
		accept(t, limited)

		if err := first.Close(); err != nil {
			t.Fatalf("closing an admitted connection: %v", err)
		}

		replacement := raw.offer(t, "2001:db8:1:2::3")
		behind := raw.offer(t, "2001:db8:1:2::4")

		if next := accept(t, limited); !carries(t, next, replacement) {
			t.Fatal("the connection offered after a close was not the one Accept returned; a " +
				"group slot released by a departing connection has to be usable by the next one")
		}
		raw.Close()
		if _, err := limited.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("Accept() = %v after the queue was shut, want net.ErrClosed — the connection "+
				"behind the replacement should have been refused rather than returned", err)
		}
		if got := behind.closes.Load(); got != 1 {
			t.Errorf("the connection behind the replacement was closed %d time(s), want 1", got)
		}
	})

	t.Run("a group cap of zero disables only that cap", func(t *testing.T) {
		// Attributes checked: that more addresses from one /64 than the default
		// group cap would hold are all admitted, and that the per-address cap
		// still refuses a second connection from one of them.
		t.Parallel()

		// Zero is the documented "off" for every cap, and it has to mean off
		// for this one alone: a zero group cap that also disabled the
		// per-address check, or that read as "a group of zero connections",
		// would each be a different deployment from the one configured.
		const addresses = 8
		logger, logged := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddress: 1}, logger)

		for i := range addresses {
			want := raw.offer(t, fmt.Sprintf("2001:db8:1:2::%x", i+1))
			if conn := accept(t, limited); !carries(t, conn, want) {
				t.Fatalf("address %d of %d in one /64 was not admitted with the group cap off", i+1, addresses)
			}
		}

		past := raw.offer(t, "2001:db8:1:2::1")
		raw.Close()
		if _, err := limited.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("Accept() = %v, want net.ErrClosed: a second connection from one address is "+
				"past the per-address cap of 1, whatever the group cap says", err)
		}
		if got := past.closes.Load(); got != 1 {
			t.Errorf("the connection past the per-address cap was closed %d time(s), want 1", got)
		}
		if !strings.Contains(logged.String(), "refused a connection") {
			t.Errorf("the log is %s, want the per-address refusal recorded", logged.String())
		}
	})

	t.Run("a group refusal names no address and no group", func(t *testing.T) {
		// Attributes checked: the log record's level and message, and the
		// absence of the refused address, its /64 and its source port from it.
		t.Parallel()

		// The per-address refusal's reasoning (scenario 6) applies with more
		// force here: a /64 is a household's own delegated prefix, and naming it
		// in a log identifies the household rather than merely the device.
		const admittedHost, refusedHost = "2001:db8:1:2::a", "2001:db8:1:2::b"
		logger, logged := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{PerAddressGroup: 1}, logger)

		raw.offer(t, admittedHost)
		refused := raw.offer(t, refusedHost)
		accept(t, limited)
		raw.Close()
		if _, err := limited.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept() = %v, want net.ErrClosed once the queue is shut", err)
		}

		record := logged.String()
		for _, want := range []string{`"level":"WARN"`, "refused a connection"} {
			if !strings.Contains(record, want) {
				t.Errorf("the log record is %s, want it to contain %s", record, want)
			}
		}
		for _, leak := range []string{refusedHost, "2001:db8", "/64"} {
			if strings.Contains(record, leak) {
				t.Errorf("the log record carries %s, which identifies the household: %s", leak, record)
			}
		}
		port := fmt.Sprint(refused.RemoteAddr().(*net.TCPAddr).Port)
		if strings.Contains(record, port) {
			t.Errorf("the log record carries the refused connection's source port: %s", record)
		}
	})

	t.Run("a connection parked on the total cap is logged without its address", func(t *testing.T) {
		// Attributes checked: that an admission with a slot free logs nothing,
		// the record's level and message once a connection is parked, that the
		// message is not the refusal's, the absence of the address and its
		// source port from it, and that the admission after the wait adds no
		// second record.
		t.Parallel()

		// An operator reading "the household can't reach the server" needs to
		// tell a full total cap from one address over its own quota, and the
		// log is the only thing they have. The total cap refuses nothing, so
		// without a line of its own it was the one cap that left no trace.
		const host = "10.0.0.30"
		const saturated = "a connection is waiting for a slot: the total connection cap is full"
		logger, logged := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: 1}, logger)

		raw.offer(t, host)
		held := accept(t, limited)
		if got := logged.String(); got != "" {
			t.Fatalf("the log is %s after an admission with a slot free, want nothing", got)
		}

		waiting := raw.offer(t, host)
		pending := acceptAsync(limited)
		stillWaiting(t, pending, "the only slot is held, so this Accept has nothing to return yet")

		// Accept writes the line before it parks, but nothing signals that it
		// has, so the line is waited for rather than read off the back of
		// stillWaiting's grace period — which proves Accept has not returned,
		// not that it has reached the log call.
		record := awaitLogged(t, logged, saturated)
		for _, want := range []string{`"level":"WARN"`, saturated} {
			if !strings.Contains(record, want) {
				t.Errorf("the log record is %s, want it to contain %s", record, want)
			}
		}
		if got := strings.Count(record, saturated); got != 1 {
			t.Errorf("the saturation line was written %d time(s) for one parked connection, want 1", got)
		}
		// Not the refusal's words: the two lines exist to be told apart.
		if strings.Contains(record, "refused a connection") {
			t.Errorf("the log record reads as a refusal, want the total-cap line instead: %s", record)
		}
		if strings.Contains(record, host) {
			t.Errorf("the log record carries the parked connection's address: %s", record)
		}
		port := fmt.Sprint(waiting.RemoteAddr().(*net.TCPAddr).Port)
		if strings.Contains(record, port) {
			t.Errorf("the log record carries the parked connection's source port: %s", record)
		}

		if err := held.Close(); err != nil {
			t.Fatalf("closing the admitted connection: %v", err)
		}
		if conn := admitted(t, pending); !carries(t, conn, waiting) {
			t.Error("the connection admitted once a slot freed was not the one that had been waiting")
		}
		if got := strings.Count(logged.String(), saturated); got != 1 {
			t.Errorf("the saturation line was written %d time(s) by the time the parked connection "+
				"was admitted, want 1: the admission itself is not news", got)
		}
	})

	t.Run("a connection with a slot free is admitted even after Close", func(t *testing.T) {
		// Attributes checked: that Accept returns the connection the
		// underlying listener still had queued when Close was called, that it
		// carries traffic, and that nothing was logged.
		t.Parallel()

		// Close races the accept loop by design: http.Server.Shutdown closes
		// the listener while Serve may be mid-Accept. A connection that has
		// already been dequeued and finds a slot free is admitted rather than
		// discarded, so that Shutdown drains it like any other; only a
		// connection that would have to wait is turned back. The fake queue
		// hands out what it held before it was shut, which is exactly the
		// dequeued-then-closed ordering a real listener can produce.
		const host = "10.0.0.31"
		logger, logged := newTestLogger()
		raw := newFakeListener()
		limited := api.LimitConnections(raw, api.ConnLimits{Total: 1}, logger)

		queued := raw.offer(t, host)
		if err := limited.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}

		if conn := accept(t, limited); !carries(t, conn, queued) {
			t.Error("the connection admitted after Close was not the one that had been queued")
		}
		if got := queued.closes.Load(); got != 0 {
			t.Errorf("the queued connection was closed %d time(s), want 0: a free slot admits it", got)
		}
		if got := logged.String(); got != "" {
			t.Errorf("the log is %s, want nothing: a slot was free, so nothing waited", got)
		}
	})
}
