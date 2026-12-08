// Tests for the things in connlimit.go that cannot be reached from outside the
// package: addrHost and addrGroup, which turn the address a connection arrived
// from into the keys the per-address and per-address-group caps count against;
// the counts and groupCounts maps themselves, which no return value ever
// exposes; and the throttles behind logRefusal and logSaturation, whose second
// line inside an interval is an absence no black-box scenario can tell from a
// slow write.
//
// Placement note: this file is `package api` rather than `package api_test`,
// for image_internal_test.go's reason and ratelimit_test.go's — the latter
// reads limiter.buckets directly for exactly the reason scenarios 7 and 12 to
// 15 below read connLimiter.counts and connLimiter.groupCounts. addrHost's
// second branch cannot be reached from outside at all: the listener
// cmd/mediaserver wraps is always a TCP one, so every connection the exported
// surface can be handed carries a *net.TCPAddr. What a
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
//  8. an IPv6 address is reduced to its /64 — checks, per address: the returned
//     prefix string for a global address, a fully-populated host half, a
//     link-local address with a zone (dropped), and a unique-local address
//  9. an IPv4 address is its own group — checks, per form: the returned string
//     for the 4-byte form, the 16-byte form net.IPv4 builds, and an
//     IPv4-mapped IPv6 literal, none of which may come back as a /64
//  10. anything that is not a TCP IP groups exactly as addrHost keys it —
//     checks, per address: addrGroup's result for nil, the zero *net.TCPAddr,
//     a Unix socket and a UDP address, against the literal and against
//     addrHost's own answer
//  11. two addresses in one /64 share a group and the neighbouring /64 does not
//     — checks: equality of the two same-prefix keys, inequality of the
//     neighbour's key, and that the shared key differs from either host key
//  12. both tables are emptied when a group's last connection closes —
//     checks: the per-address and per-group counts and table sizes after an
//     admission and after the close, for an IPv6 host whose group key differs
//     from its address key
//  13. a connection discarded on the shutdown path gives back its group slot —
//     checks: the error the parked Accept returned, and both tables' counts and
//     sizes afterwards
//  14. a group refusal leaves the per-address table as it found it — checks:
//     the refused address's count, how many addresses are tracked, and the
//     group's count after the refusal
//  15. a per-address refusal leaves the group table as it found it — checks:
//     the group's count and how many groups are tracked after the refusal, and
//     the address's own count
//  16. a second refusal within the interval is not logged — checks: the number
//     of refusal records after two calls with nothing between them
//  17. a refusal after the interval has elapsed is logged again — checks: the
//     number of refusal records after a call, a backdated lastLogged, and a
//     second call
//  18. a nil logger is replaced rather than dereferenced later — checks: that
//     the constructed limiter's logger is non-nil, and that logRefusal and
//     logSaturation both run through it without panicking
//  19. a second saturation within the interval is not logged — checks: the
//     number of saturation records after two calls with nothing between them
//  20. a saturation after the interval has elapsed is logged again — checks:
//     the number of saturation records after a call, a backdated
//     lastSaturationLogged, and a second call
//  21. a refusal in the same interval does not suppress the saturation line —
//     checks: the number of refusal records and of saturation records after a
//     logRefusal immediately followed by a logSaturation
//
// Out of scope:
//   - X-Forwarded-For and anything else a request header claims. This runs
//     before a request exists, on the connection itself, which is the only
//     address a client cannot choose for itself.
//   - Every admission and refusal decision, which connlimit_test.go drives
//     through the exported surface a caller actually has.
//   - logDue's CompareAndSwap losing a race to a concurrent caller in the same
//     instant. Reaching it needs two goroutines calling logRefusal or
//     logSaturation at the same nanosecond, which is not a state a test can
//     stage without racing the function it is asserting on — the same shape as
//     the race-only branches image_test.go documents as out of scope for the
//     same reason. It is the whole of what keeps logDue short of 100% measured
//     statement coverage.
package api

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// queueListener is a net.Listener handing out connections a scenario queued, in
// the order it queued them, and reporting net.ErrClosed once the queue is shut
// — the same error a real listener answers with after it is closed.
//
// A second, smaller copy of connlimit_test.go's own fake, because that one
// lives in package api_test and this file cannot see it. It carries only what
// the table and throttle scenarios need.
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
// chose, which is the only thing the per-address and per-group counts are
// derived from.
type pipeConn struct {
	// Conn is the server's end of the pipe, answering everything this type
	// does not override.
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

// groupHeldBy is heldBy for the per-address-group table: how many connections
// group currently holds and how many groups are tracked, read under the same
// lock, since both tables have to move together.
func groupHeldBy(cl *connLimiter, group string) (held, tracked int) {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	return cl.groupCounts[group], len(cl.groupCounts)
}

// drain shuts raw and calls Accept once more, failing unless it reports
// net.ErrClosed. It is how a scenario turns "the connection offered last was
// refused, so Accept looped" into a return it can wait on: a refused
// connection is never handed back, so the only observable end is the closed
// queue behind it.
func drain(t *testing.T, raw *queueListener, cl *connLimiter) {
	t.Helper()

	raw.Close()
	if _, err := cl.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept() = %v after the queue was shut, want net.ErrClosed — the last "+
			"connection offered should have been refused rather than returned", err)
	}
}

// TestAddrGroup covers the key the per-address-group cap counts against. See
// the file header for the scenario list and for why this test is in-package.
func TestAddrGroup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// why says what the row buys.
		why  string
		addr net.Addr
		want string
	}{
		{
			name: "a global IPv6 address is reduced to its /64",
			why: "a /64 is what one household's router is delegated and what one host can " +
				"draw privacy addresses from without limit, so it is the unit a per-host cap " +
				"has to count once the address itself is free to vary",
			addr: &net.TCPAddr{IP: net.ParseIP("2001:db8:1:2::abcd"), Port: 51320},
			want: "2001:db8:1:2::/64",
		},
		{
			name: "a fully-populated host half is masked away entirely",
			why: "every bit below the prefix is the host's own choice, so none of them may " +
				"survive into the key — a mask one bit short would split one /64 in two",
			addr: &net.TCPAddr{IP: net.ParseIP("2001:db8:1:2:ffff:ffff:ffff:ffff"), Port: 51321},
			want: "2001:db8:1:2::/64",
		},
		{
			name: "a link-local address drops its zone along with its host half",
			why: "addrHost's own reasoning: one host reached over two interfaces folds into one " +
				"bucket rather than two, the conservative direction for a cap to err in",
			addr: &net.TCPAddr{IP: net.ParseIP("fe80::1"), Port: 51322, Zone: "en0"},
			want: "fe80::/64",
		},
		{
			name: "a unique-local address is grouped like any other IPv6 one",
			why: "a household LAN is as likely to number itself from fd00::/8 as to be " +
				"delegated a global prefix, and nothing about the cap should depend on which",
			addr: &net.TCPAddr{IP: net.ParseIP("fd00::1"), Port: 51323},
			want: "fd00::/64",
		},
		{
			name: "a 4-byte IPv4 address is its own group",
			why: "an IPv4 host has one address, so there is nothing wider to group by on a " +
				"home LAN — a /24 would make the whole household one bucket",
			addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 5).To4(), Port: 51324},
			want: "10.0.0.5",
		},
		{
			name: "a 16-byte IPv4 address is still its own group, not a /64",
			why: "net.IPv4 builds the 16-byte mapped form, which is what a dual-stack listener " +
				"hands back; read as IPv6 it would mask to ::/64 and put every IPv4 " +
				"client in the house into one group",
			addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 51325},
			want: "10.0.0.5",
		},
		{
			name: "an IPv4-mapped IPv6 literal is unmapped before grouping",
			why: "the same failure as the row above, reached from the textual form a " +
				"dual-stack socket reports",
			addr: &net.TCPAddr{IP: net.ParseIP("::ffff:10.0.0.5"), Port: 51326},
			want: "10.0.0.5",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the string addrGroup returned.
			t.Parallel()

			if got := addrGroup(tc.addr); got != tc.want {
				t.Errorf("addrGroup(%v) = %q, want %q: %s", tc.addr, got, tc.want, tc.why)
			}
		})
	}

	fallbacks := []struct {
		name string
		addr net.Addr
		want string
	}{
		{name: "a nil address", addr: nil, want: ""},
		{name: "a TCP address with no IP at all", addr: &net.TCPAddr{}, want: "<nil>"},
		{
			name: "a Unix socket address",
			addr: &net.UnixAddr{Name: "/run/mediaplayer.sock", Net: "unix"},
			want: "/run/mediaplayer.sock",
		},
		{
			name: "a UDP address",
			addr: &net.UDPAddr{IP: net.IPv4(10, 0, 0, 5), Port: 51316},
			want: "10.0.0.5:51316",
		},
	}

	for _, tc := range fallbacks {
		t.Run(tc.name+" groups exactly as addrHost keys it", func(t *testing.T) {
			// Attributes checked: addrGroup's result against the literal and
			// against addrHost's own answer for the same address.
			t.Parallel()

			// Not a second fallback policy: anything addrGroup cannot read as an
			// IP takes addrHost's answer whole, so the two caps can never
			// disagree about an address neither of them understands.
			got := addrGroup(tc.addr)
			if got != tc.want {
				t.Errorf("addrGroup(%v) = %q, want %q", tc.addr, got, tc.want)
			}
			if host := addrHost(tc.addr); got != host {
				t.Errorf("addrGroup(%v) = %q but addrHost = %q, want the two identical", tc.addr, got, host)
			}
		})
	}

	t.Run("two addresses in one /64 share a group and the neighbouring /64 does not", func(t *testing.T) {
		// Attributes checked: equality of the two same-prefix keys, inequality
		// of the neighbour's, and that the shared key is not either host key.
		t.Parallel()

		// The property the cap is built on, stated directly: a host rotating
		// through privacy addresses inside its /64 stays in one group, and the
		// household next door — one /64 over — is not counted against it.
		first := addrGroup(&net.TCPAddr{IP: net.ParseIP("2001:db8:1:2::1"), Port: 51330})
		second := addrGroup(&net.TCPAddr{IP: net.ParseIP("2001:db8:1:2:aaaa:bbbb:cccc:dddd"), Port: 51331})
		neighbour := addrGroup(&net.TCPAddr{IP: net.ParseIP("2001:db8:1:3::a"), Port: 51332})

		if first != second {
			t.Errorf("addrGroup() = %q and %q for two addresses in one /64, want one key", first, second)
		}
		if first == neighbour {
			t.Errorf("addrGroup() = %q for both 2001:db8:1:2::/64 and 2001:db8:1:3::/64, want "+
				"neighbouring prefixes kept apart", first)
		}
		if first == addrHost(&net.TCPAddr{IP: net.ParseIP("2001:db8:1:2::1")}) {
			t.Errorf("addrGroup() = %q is the host key itself, want the /64 it belongs to", first)
		}
	})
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

// TestConnLimiterCounts checks the per-address and per-group tables nothing
// outside the package can see: that each holds an entry only while that
// address or group has a live connection, and that a refusal by either cap
// leaves the other's table as it found it. See the file header for why this
// test is in-package.
func TestConnLimiterCounts(t *testing.T) {
	t.Parallel()

	const host = "10.0.0.42"

	// Discarded rather than captured: nothing here asserts on a log line, and
	// the refusal record has its own scenario in connlimit_test.go.
	logger := storagetest.DiscardLogger()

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
		limited := newLimitedListener(raw, ConnLimits{PerAddress: 2}, logger)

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
		limited := newLimitedListener(raw, ConnLimits{Total: 1, PerAddress: 2}, logger)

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

	// An IPv6 host, so its group key (the /64) differs from its address key and
	// an assertion on one table cannot be satisfied by reading the other.
	const v6host, v6group = "2001:db8:1:2::42", "2001:db8:1:2::/64"

	t.Run("both tables are emptied when a group's last connection closes", func(t *testing.T) {
		// Attributes checked: the per-address and per-group counts and table
		// sizes after one admission, and after that connection closes.
		t.Parallel()

		// The group table is bounded the same way the address table is — by
		// open connections, not by every prefix that ever connected — or a
		// network whose hosts rotate privacy addresses grows it without end.
		raw := &queueListener{incoming: make(chan net.Conn, 8)}
		limited := newLimitedListener(raw, ConnLimits{PerAddress: 2, PerAddressGroup: 4}, logger)

		raw.offer(t, v6host)
		conn, err := limited.Accept()
		if err != nil {
			t.Fatalf("Accept() = %v, want a connection", err)
		}
		if held, tracked := heldBy(limited, v6host); held != 1 || tracked != 1 {
			t.Fatalf("after one admission the address holds %d and %d address(es) are tracked, "+
				"want 1 and 1", held, tracked)
		}
		if held, tracked := groupHeldBy(limited, v6group); held != 1 || tracked != 1 {
			t.Fatalf("after one admission the group holds %d and %d group(s) are tracked, "+
				"want 1 and 1", held, tracked)
		}

		if err := conn.Close(); err != nil {
			t.Fatalf("closing the connection: %v", err)
		}
		if held, tracked := heldBy(limited, v6host); held != 0 || tracked != 0 {
			t.Errorf("after the close the address holds %d and %d address(es) are tracked, "+
				"want 0 and 0", held, tracked)
		}
		if held, tracked := groupHeldBy(limited, v6group); held != 0 || tracked != 0 {
			t.Errorf("after the close the group holds %d and %d group(s) are tracked, want 0 "+
				"and 0 — a group that connects once and leaves must cost the table nothing",
				held, tracked)
		}
	})

	t.Run("a connection discarded on the shutdown path gives back its group slot", func(t *testing.T) {
		// Attributes checked: the error the parked Accept returned, and both
		// tables' counts and sizes afterwards.
		t.Parallel()

		// The parked Accept has taken a slot in both tables before waiting on
		// the total cap; the shutdown path has to return both, or every
		// shutdown that raced an incoming connection leaves its /64 one
		// connection poorer.
		raw := &queueListener{incoming: make(chan net.Conn, 8)}
		limited := newLimitedListener(raw, ConnLimits{Total: 1, PerAddress: 2, PerAddressGroup: 4}, logger)

		raw.offer(t, v6host)
		open, err := limited.Accept()
		if err != nil {
			t.Fatalf("Accept() = %v, want a connection", err)
		}

		raw.offer(t, v6host)
		parked := make(chan error, 1)
		go func() {
			_, err := limited.Accept()
			parked <- err
		}()

		// Polling on the group table, the later of the two the parked Accept
		// reserves, so both are known taken before the listener closes.
		deadline := time.Now().Add(10 * time.Second)
		for {
			if count, _ := groupHeldBy(limited, v6group); count == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the second connection never took a group slot; it should be waiting " +
					"on the total cap with one in hand")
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

		if held, tracked := heldBy(limited, v6host); held != 1 || tracked != 1 {
			t.Errorf("after the shutdown the address holds %d and %d address(es) are tracked, "+
				"want 1 and 1", held, tracked)
		}
		if held, tracked := groupHeldBy(limited, v6group); held != 1 || tracked != 1 {
			t.Errorf("after the shutdown the group holds %d and %d group(s) are tracked, want 1 "+
				"and 1: the discarded connection's group slot must come back, and the open "+
				"one's must not", held, tracked)
		}
		open.Close()
	})

	t.Run("a group refusal leaves the per-address table as it found it", func(t *testing.T) {
		// Attributes checked: the refused address's count, how many addresses
		// are tracked, and the group's count after the refusal.
		t.Parallel()

		// The per-address check passes before the group says no, so an admit
		// that counted as it went would already have charged the refused
		// address. A refusal that kept that count would leave an address that
		// never got a connection holding a slot for the life of the listener.
		const admittedHost, refusedHost = "2001:db8:1:2::a", "2001:db8:1:2::b"
		raw := &queueListener{incoming: make(chan net.Conn, 8)}
		limited := newLimitedListener(raw, ConnLimits{PerAddress: 2, PerAddressGroup: 1}, logger)

		raw.offer(t, admittedHost)
		if _, err := limited.Accept(); err != nil {
			t.Fatalf("Accept() = %v, want a connection", err)
		}
		raw.offer(t, refusedHost)
		drain(t, raw, limited)

		if held, tracked := heldBy(limited, refusedHost); held != 0 || tracked != 1 {
			t.Errorf("after the group refused it the address holds %d and %d address(es) are "+
				"tracked, want 0 and 1 — only the admitted address may hold a slot", held, tracked)
		}
		if held, _ := groupHeldBy(limited, v6group); held != 1 {
			t.Errorf("after the refusal the group holds %d, want 1", held)
		}
	})

	t.Run("a per-address refusal leaves the group table as it found it", func(t *testing.T) {
		// Attributes checked: the group's count and how many groups are tracked
		// after the refusal, and the address's own count.
		t.Parallel()

		// The mirror of the case above: a connection refused for its own
		// address must not cost its whole /64 a slot on the way out, or one
		// host flooding past its cap would shut its neighbours out too.
		raw := &queueListener{incoming: make(chan net.Conn, 8)}
		limited := newLimitedListener(raw, ConnLimits{PerAddress: 1, PerAddressGroup: 4}, logger)

		raw.offer(t, v6host)
		if _, err := limited.Accept(); err != nil {
			t.Fatalf("Accept() = %v, want a connection", err)
		}
		raw.offer(t, v6host)
		drain(t, raw, limited)

		if held, tracked := groupHeldBy(limited, v6group); held != 1 || tracked != 1 {
			t.Errorf("after the per-address refusal the group holds %d and %d group(s) are "+
				"tracked, want 1 and 1", held, tracked)
		}
		if held, _ := heldBy(limited, v6host); held != 1 {
			t.Errorf("after the refusal the address holds %d, want 1", held)
		}
	})
}

// TestLogRefusal checks the throttle connlimit_test.go's black-box scenario
// cannot: that a second refusal inside refusalLogInterval of the first is not
// logged, and that one past the interval is. It also holds the nil-logger
// case for both log lines, since LimitConnections substitutes the one logger
// they share. See the file header for why this test is in-package.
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
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, ConnLimits{PerAddress: 1}, logger)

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
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, ConnLimits{PerAddress: 1}, logger)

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
		// is non-nil, and that calling logRefusal and logSaturation through it
		// does not panic.
		t.Parallel()

		// A nil logger would panic inside the one goroutine that calls
		// Accept, on the first refusal or the first full total — under the
		// very flood this type exists to survive, rather than at construction
		// where a caller could see the mistake immediately. Checked directly
		// against the field rather than by racing a real refusal through
		// Accept, which would only prove the same thing indirectly and more
		// slowly. Total is set because logSaturation reads the semaphore's
		// size, and there is no semaphore without a total cap.
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, ConnLimits{Total: 1, PerAddress: 1}, nil)
		if cl.logger == nil {
			t.Fatal("connLimiter.logger is nil, want LimitConnections to have substituted one")
		}
		cl.logRefusal()
		cl.logSaturation()
	})
}

// TestLogSaturation checks the total-cap line's throttle the way TestLogRefusal
// checks the refusal's, and that the two throttles are independent — the point
// of the line is to be visible when a refusal flood is already using the other
// one up. See the file header for why this test is in-package.
func TestLogSaturation(t *testing.T) {
	t.Parallel()

	const saturated = "total connection cap is full"

	t.Run("a second saturation within the interval is not logged", func(t *testing.T) {
		// Attributes checked: the number of log records after two calls to
		// logSaturation with nothing between them.
		t.Parallel()

		// Every connection admitted past the per-address checks while the
		// total is full reaches this line, at whatever rate the flood arrives,
		// so the same bound refusalLogInterval's doc argues for applies here.
		var logged bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logged, nil))
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, ConnLimits{Total: 1, PerAddress: 1}, logger)

		cl.logSaturation()
		cl.logSaturation()

		if got := strings.Count(logged.String(), saturated); got != 1 {
			t.Errorf("logSaturation() twice in immediate succession wrote %d record(s), want 1", got)
		}
	})

	t.Run("a saturation after the interval has elapsed is logged again", func(t *testing.T) {
		// Attributes checked: the number of log records after a call to
		// logSaturation, a manually-expired lastSaturationLogged, and a second
		// call.
		t.Parallel()

		var logged bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logged, nil))
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, ConnLimits{Total: 1, PerAddress: 1}, logger)

		cl.logSaturation()
		// Backdated rather than slept past, for TestLogRefusal's reason; the
		// value is on the same monotonic clock logDue reads.
		cl.lastSaturationLogged.Store(int64(time.Since(connLimiterClockStart) - 2*refusalLogInterval))
		cl.logSaturation()

		if got := strings.Count(logged.String(), saturated); got != 2 {
			t.Errorf("logSaturation() before and after the interval elapsed wrote %d record(s), want 2",
				got)
		}
	})

	t.Run("a refusal in the same interval does not suppress the saturation line", func(t *testing.T) {
		// Attributes checked: the number of refusal records and the number of
		// saturation records after a logRefusal immediately followed by a
		// logSaturation.
		t.Parallel()

		// One shared throttle would let an address flooding past its own cap
		// consume the single line per interval, and the operator would never
		// learn that the total was full as well — the harder of the two to
		// diagnose without it.
		var logged bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logged, nil))
		cl := newLimitedListener(&queueListener{incoming: make(chan net.Conn)}, ConnLimits{Total: 1, PerAddress: 1}, logger)

		cl.logRefusal()
		cl.logSaturation()

		if got := strings.Count(logged.String(), "refused a connection"); got != 1 {
			t.Errorf("logRefusal() wrote %d record(s), want 1", got)
		}
		if got := strings.Count(logged.String(), saturated); got != 1 {
			t.Errorf("logSaturation() right after logRefusal() wrote %d record(s), want 1: the two "+
				"throttles are independent", got)
		}
	})
}

// newLimitedListener is LimitConnections with its concrete type kept, so a
// scenario can read the address and group tables the exported signature hides
// behind a net.Listener.
//
// A type assertion at each call site would do the same job; this exists so the
// assertion is made once and a change to the constructor's return type fails
// here rather than in every scenario that builds one.
func newLimitedListener(l net.Listener, limits ConnLimits, logger *slog.Logger) *connLimiter {
	return LimitConnections(l, limits, logger).(*connLimiter)
}
