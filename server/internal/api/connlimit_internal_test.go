// Tests for the two things in connlimit.go that cannot be reached from outside
// the package: addrHost, the two lines that turn the address a connection
// arrived from into the key the per-address cap counts against, and the counts
// map itself, which no return value ever exposes.
//
// Placement note: this file is `package api` rather than `package api_test`,
// for image_internal_test.go's reason and ratelimit_test.go's — the latter
// reads limiter.buckets directly for exactly the reason scenario 6 below reads
// connLimiter.counts. addrHost's second branch cannot be reached from outside
// at all: the listener cmd/mediaserver wraps is always a TCP one, so every
// connection the exported surface can be handed carries a *net.TCPAddr. What a
// caller can see of the first branch — that two connections from one host share
// a bucket whatever ports they came from — is asserted from outside in
// connlimit_test.go.
//
// The fallback is worth a test even though nothing reaches it today, because
// what it does is not obvious: it keeps the port, so a hypothetical non-TCP
// listener would bucket per connection rather than per host and the cap would
// silently stop capping. That is the price of the type assertion, and it is
// written down here rather than left to be discovered.
//
// Scenarios:
//  1. an IPv4 address is reduced to its host — checks: the returned string, and
//     that it carries no port
//  2. an IPv6 address is reduced to its host — checks: the returned string,
//     including that the zone is dropped along with the port
//  3. a nil address answers rather than panicking — checks: the returned
//     string against the zero value
//  4. a TCP address with no IP at all still answers — checks: the returned
//     string for the zero *net.TCPAddr
//  5. an address that is not a TCP one falls back to its own string form —
//     checks, per address: the returned string for a Unix socket and for a UDP
//     address, the second of which keeps its port
//  6. two connections from one host on different ports share a key — checks:
//     that the two returned strings are equal and carry no port
//  7. the address table holds nothing once an address has no connections left —
//     checks: len(counts) and the count for the address after a connection is
//     admitted, after it is closed, and after a connection is discarded on the
//     shutdown path
//
// Out of scope:
//   - X-Forwarded-For and anything else a request header claims. This runs
//     before a request exists, on the connection itself, which is the only
//     address a client cannot choose for itself.
//   - Every admission and refusal decision, which connlimit_test.go drives
//     through the exported surface a caller actually has.
//   - logRefusal's CompareAndSwap losing a race to a concurrent refusal in the
//     same instant. Reaching it needs two goroutines calling logRefusal at
//     the same nanosecond, which is not a state a test can stage without
//     racing the function it is asserting on — the same shape as the
//     race-only branches image_test.go documents as out of scope for the same
//     reason. It is the whole of what keeps logRefusal short of 100% measured
//     statement coverage.
package api

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// queueListener is a net.Listener handing out connections a scenario queued, in
// the order it queued them, and reporting net.ErrClosed once the queue is shut
// — the same error a real listener answers with after it is closed.
//
// A second, smaller copy of connlimit_test.go's own fake, because that one
// lives in package api_test and this file cannot see it. It carries only what
// scenario 6 needs.
type queueListener struct {
	// incoming carries the queued connections.
	incoming chan net.Conn
	// closeOnce guards incoming, since the wrapper's Close forwards here and a
	// scenario may close it itself as well.
	closeOnce sync.Once
}

// Accept returns the next queued connection, or net.ErrClosed once the queue is
// shut.
func (l *queueListener) Accept() (net.Conn, error) {
	conn, ok := <-l.incoming
	if !ok {
		return nil, net.ErrClosed
	}
	return conn, nil
}

// Close shuts the queue.
func (l *queueListener) Close() error {
	l.closeOnce.Do(func() { close(l.incoming) })
	return nil
}

// Addr reports a plausible bound address; nothing under test reads it.
func (l *queueListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
}

// offer queues a connection arriving from host.
func (l *queueListener) offer(t *testing.T, host string) net.Conn {
	t.Helper()

	server, client := net.Pipe()
	t.Cleanup(func() {
		server.Close()
		client.Close()
	})

	conn := &pipeConn{Conn: server, remote: &net.TCPAddr{IP: net.ParseIP(host), Port: 51000}}
	l.incoming <- conn
	return conn
}

// pipeConn is one end of a net.Pipe reporting the remote address a scenario
// chose, which is the only thing the per-address count is derived from.
type pipeConn struct {
	net.Conn
	// remote is the address the wrapper buckets this connection under.
	remote net.Addr
}

// RemoteAddr returns the address this connection is pretending to come from.
func (c *pipeConn) RemoteAddr() net.Addr { return c.remote }

// heldBy reports how many connections host currently holds and how many
// addresses the table is tracking, read under the lock that guards them.
func heldBy(cl *connLimiter, host string) (held, tracked int) {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	return cl.counts[host], len(cl.counts)
}

// TestAddrHost covers both branches of the key the per-address cap counts
// against. See the file header for the scenario list and for why this test is
// in-package.
func TestAddrHost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// why says what the row buys, since each is a different argument
		// rather than a different value.
		why  string
		addr net.Addr
		want string
	}{
		{
			name: "an IPv4 address is reduced to its host",
			why: "the bucket has to be the device, not the connection: a host that opened one " +
				"connection per port would otherwise never reach a cap keyed on both",
			addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 51314},
			want: "10.0.0.5",
		},
		{
			name: "an IPv6 address is reduced to its host, zone and all",
			why: "a link-local address carries a zone identifying the interface it was reached " +
				"on, and IP.String() drops it — so one host reaching the server over two " +
				"interfaces shares a single bucket, which is the conservative direction to err in",
			addr: &net.TCPAddr{IP: net.ParseIP("fe80::1"), Port: 51315, Zone: "en0"},
			want: "fe80::1",
		},
		{
			name: "a nil address answers rather than panicking",
			why: "not observed from a real TCP accept, but not provably impossible either — the " +
				"one goroutine that calls Accept is worth more than a precise bucket for an " +
				"address that should never arrive",
			addr: nil,
			want: "",
		},
		{
			name: "a TCP address with no IP at all still answers",
			why: "nothing in this server produces one, and a key of \"<nil>\" is still a key: the " +
				"alternative is a nil dereference on the accept loop, which would take the " +
				"listener down rather than bucket something oddly",
			addr: &net.TCPAddr{},
			want: "<nil>",
		},
		{
			name: "a Unix socket address falls back to its own string form",
			why: "the fallback is the same \"used as it stands\" policy clientAddr applies when " +
				"splitting a RemoteAddr fails; a socket path is a perfectly good bucket key, and " +
				"every connection over one shares it",
			addr: &net.UnixAddr{Name: "/run/mediaplayer.sock", Net: "unix"},
			want: "/run/mediaplayer.sock",
		},
		{
			name: "a UDP address falls back with its port attached",
			why: "the price of the type assertion, written down: an address this package does " +
				"not expect keeps its port, so a listener handing these back would bucket per " +
				"connection and the cap would stop capping. Nothing produces one today — the " +
				"listener is always net.Listen(\"tcp\", ...) — and this row is what a change to " +
				"that would have to face",
			addr: &net.UDPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 51316},
			want: "10.0.0.5:51316",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the string addrHost returned, and whether it
			// still carries the port.
			t.Parallel()

			if got := addrHost(tc.addr); got != tc.want {
				t.Errorf("addrHost(%v) = %q, want %q: %s", tc.addr, got, tc.want, tc.why)
			}
		})
	}

	t.Run("two connections from one host on different ports share a key", func(t *testing.T) {
		// Attributes checked: that the two returned strings are equal, and that
		// neither carries a port.
		t.Parallel()

		// The property the cap is built on, stated directly rather than
		// inferred from the rows above: a browser opening six connections to
		// one origin uses six source ports, and all six have to land in one
		// bucket or the cap counts nothing.
		first := addrHost(&net.TCPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 51314})
		second := addrHost(&net.TCPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 60122})

		if first != second {
			t.Errorf("addrHost() = %q and %q for two connections from one host, want one key", first, second)
		}
		if strings.ContainsRune(first, ':') {
			t.Errorf("addrHost() = %q, want no port in the key", first)
		}
	})
}

// TestConnLimiterCounts checks the address table nothing outside the package
// can see: that it holds an entry only while that address has a live
// connection. See the file header for why this test is in-package.
func TestConnLimiterCounts(t *testing.T) {
	t.Parallel()

	const host = "10.0.0.42"

	// Discarded rather than captured: nothing here asserts on a log line, and
	// the refusal record has its own scenario in connlimit_test.go.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("an address leaves no entry behind when its last connection closes", func(t *testing.T) {
		// Attributes checked: the count for the address and the number of
		// addresses tracked, after one connection is admitted, after a second
		// is, and after both are closed.
		t.Parallel()

		// The map is bounded by how many connections are open rather than by
		// how many addresses have ever connected, which is the whole reason it
		// needs neither the capacity ceiling nor the eviction ratelimit.go's
		// buckets do. A key left at zero would turn a household's DHCP churn
		// into a map that only grows.
		raw := &queueListener{incoming: make(chan net.Conn, 8)}
		limited := newLimitedListener(raw, 0, 2, logger)

		raw.offer(t, host)
		first, err := limited.Accept()
		if err != nil {
			t.Fatalf("Accept() = %v, want a connection", err)
		}
		if held, tracked := heldBy(limited, host); held != 1 || tracked != 1 {
			t.Fatalf("after one admission the address holds %d connection(s) and %d address(es) "+
				"are tracked, want 1 and 1", held, tracked)
		}

		raw.offer(t, host)
		second, err := limited.Accept()
		if err != nil {
			t.Fatalf("Accept() = %v, want a connection", err)
		}
		if held, tracked := heldBy(limited, host); held != 2 || tracked != 1 {
			t.Fatalf("after two admissions the address holds %d connection(s) and %d address(es) "+
				"are tracked, want 2 and 1", held, tracked)
		}

		// One close leaves the entry, because the address still holds a
		// connection; the second takes the entry away with it.
		if err := first.Close(); err != nil {
			t.Fatalf("closing the first connection: %v", err)
		}
		if held, tracked := heldBy(limited, host); held != 1 || tracked != 1 {
			t.Fatalf("after one close the address holds %d connection(s) and %d address(es) are "+
				"tracked, want 1 and 1", held, tracked)
		}
		if err := second.Close(); err != nil {
			t.Fatalf("closing the second connection: %v", err)
		}
		if held, tracked := heldBy(limited, host); held != 0 || tracked != 0 {
			t.Errorf("after the last close the address holds %d connection(s) and %d address(es) "+
				"are tracked, want 0 and 0 — an address that connects once and leaves must cost "+
				"the table nothing", held, tracked)
		}
	})

	t.Run("a connection discarded on the shutdown path gives back its slot", func(t *testing.T) {
		// Attributes checked: the error the parked Accept returned, and the
		// count for the address afterwards.
		t.Parallel()

		// The one release no return value exposes. An Accept parked on the
		// total cap has already taken a per-address slot, and the shutdown
		// path discards the connection it was holding — a path that forgot to
		// give the slot back would leave that address one connection poorer
		// for the rest of the listener's life, on every shutdown that raced an
		// incoming connection.
		raw := &queueListener{incoming: make(chan net.Conn, 8)}
		limited := newLimitedListener(raw, 1, 2, logger)

		raw.offer(t, host)
		open, err := limited.Accept()
		if err != nil {
			t.Fatalf("Accept() = %v, want a connection", err)
		}

		raw.offer(t, host)
		parked := make(chan error, 1)
		go func() {
			_, err := limited.Accept()
			parked <- err
		}()

		// The parked Accept has taken its per-address slot and is waiting on
		// the total cap, which the connection above holds. Polling rather than
		// sleeping a fixed time: the goroutine may not have run yet.
		deadline := time.Now().Add(10 * time.Second)
		for {
			if count, _ := heldBy(limited, host); count == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the second connection never took a per-address slot; it should be " +
					"waiting on the total cap with one in hand")
			}
			time.Sleep(time.Millisecond)
		}

		if err := limited.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}
		select {
		case err := <-parked:
			if !errors.Is(err, net.ErrClosed) {
				t.Errorf("the parked Accept() = %v, want net.ErrClosed", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the parked Accept() did not return within 10s of Close()")
		}

		if count, tracked := heldBy(limited, host); count != 1 || tracked != 1 {
			t.Errorf("after the shutdown the address holds %d connection(s) and %d address(es) "+
				"are tracked, want 1 and 1: the discarded connection's slot must come back, and "+
				"the one still open must not", count, tracked)
		}
		open.Close()
	})
}

// TestLogRefusal checks the throttle connlimit_test.go's black-box scenario
// cannot: that a second refusal inside refusalLogInterval of the first is not
// logged, and that one past the interval is. See the file header for why this
// test is in-package.
func TestLogRefusal(t *testing.T) {
	t.Parallel()

	t.Run("a second refusal within the interval is not logged", func(t *testing.T) {
		// Attributes checked: the number of log records after two calls to
		// logRefusal with nothing between them.
		t.Parallel()

		// A flood past the cap can arrive far faster than this interval, and
		// each refusal this loop is not supposed to log is a formatted write
		// to the same handler every other log record shares — see
		// refusalLogInterval's own doc for the harm a naive one-per-refusal
		// line would cause.
		var logged bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logged, nil))
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, 0, 1, logger)

		cl.logRefusal()
		cl.logRefusal()

		if got := strings.Count(logged.String(), "refused a connection"); got != 1 {
			t.Errorf("logRefusal() twice in immediate succession wrote %d record(s), want 1", got)
		}
	})

	t.Run("a refusal after the interval has elapsed is logged again", func(t *testing.T) {
		// Attributes checked: the number of log records after a call to
		// logRefusal, a manually-expired lastLogged, and a second call.
		t.Parallel()

		var logged bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logged, nil))
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, 0, 1, logger)

		cl.logRefusal()
		// Backdated rather than slept past: refusalLogInterval is a second,
		// and a test that waited one out to prove this branch would be the
		// slowest thing in the package for one line of coverage. The value
		// is elapsed nanoseconds since connLimiterClockStart, the same
		// clock logRefusal itself reads — not a wall-clock timestamp.
		cl.lastLogged.Store(int64(time.Since(connLimiterClockStart) - 2*refusalLogInterval))
		cl.logRefusal()

		if got := strings.Count(logged.String(), "refused a connection"); got != 2 {
			t.Errorf("logRefusal() before and after the interval elapsed wrote %d record(s), want 2",
				got)
		}
	})

	t.Run("a nil logger is replaced rather than dereferenced later", func(t *testing.T) {
		// Attributes checked: that the constructed connLimiter's logger field
		// is non-nil, and that calling logRefusal through it does not panic.
		t.Parallel()

		// A nil logger would panic inside the one goroutine that calls
		// Accept, on the first refusal — under the very flood this type
		// exists to survive, rather than at construction where a caller
		// could see the mistake immediately. Checked directly against the
		// field rather than by racing a real refusal through Accept, which
		// would only prove the same thing indirectly and more slowly.
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, 0, 1, nil)
		if cl.logger == nil {
			t.Fatal("connLimiter.logger is nil, want LimitConnections to have substituted one")
		}
		cl.logRefusal()
	})
}

// newLimitedListener is LimitConnections with its concrete type kept, so a
// scenario can read the address table the exported signature hides behind a
// net.Listener.
//
// A type assertion at each call site would do the same job; this exists so the
// assertion is made once and a change to the constructor's return type fails
// here rather than in three places.
func newLimitedListener(l net.Listener, maxTotal, maxPerAddress int, logger *slog.Logger) *connLimiter {
	return LimitConnections(l, maxTotal, maxPerAddress, logger).(*connLimiter)
}
