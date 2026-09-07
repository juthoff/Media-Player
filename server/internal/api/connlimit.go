package api

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// refusalLogInterval bounds how often Accept logs a per-address refusal.
//
// A flood past the cap can arrive far faster than a legitimate refusal ever
// would — connect-then-refuse costs the caller two syscalls and nothing
// else, no header, no handler — and each log write is a formatted, mutex-
// serialised write to stderr that every other log record in the process
// shares. Logging one per refusal turns the defence into the amplifier
// issue #41 was filed to prevent, and on a blocked or slow log sink it can
// stall the one goroutine calling Accept, which would refuse the flood but
// admit nothing else either. One line per interval says the same thing an
// operator needs — this is happening — without costing more per flooded
// connection than the connection itself already does.
const refusalLogInterval = time.Second

// connLimiterClockStart anchors logRefusal's throttle to a monotonic reading
// rather than the wall clock.
//
// A Pi 4 has no battery-backed RTC, so time.Now() can step — backwards as
// easily as forwards — the moment NTP first synchronises after boot or later
// corrects a drift. A throttle keyed on time.Now() stepped backwards would
// compare every later refusal against a lastLogged that reads as being in
// the future, suppressing every refusal log until real time caught back up
// to it — silently disabling the one thing logRefusal exists to guarantee.
// time.Since measures against this variable's monotonic reading, which a
// wall-clock step does not affect; see the "Monotonic Clocks" section of the
// time package's own doc.
var connLimiterClockStart = time.Now()

// LimitConnections wraps l with an optional total connection cap and an
// optional per-address connection cap.
//
// Either bound is disabled by passing zero for it; passing zero for both
// returns l unchanged rather than a wrapper that would do nothing.
// cmd/mediaserver calls this once with both of internal/config's HTTP caps,
// which is what lets a deployment run either bound alone, both together, or
// neither — internal/config.Validate refuses a negative value for either, so
// this never sees one.
//
// This is issue #41: every route including /healthz is unauthenticated to a
// connection — authentication happens per request, once a handler runs — so
// nothing upstream of this bounds how many connections one LAN host can hold
// open, and a Pi's memory is finite. ratelimit.go's own doc comment names
// this as a concern separate from the pairing limiter it implements: a total
// cap alone bounds the aggregate, but a single misbehaving host could still
// claim every one of those connections for itself, denying the rest of the
// household the service the cap was meant to protect. The per-address bound
// is checked first for that reason: a connection over its own address's
// quota is refused before it can claim a slot in the shared total at all.
//
// This does not use golang.org/x/net/netutil.LimitListener for the total cap,
// and diverges from it in the one place order matters: that type acquires
// its semaphore slot before calling the wrapped Accept, so at capacity a
// waiting connection sits unaccepted in the kernel's own backlog. This type
// has to accept first, because the per-address decision needs RemoteAddr,
// which only the accepted connection carries — so a connection parked on the
// total cap here is already dequeued into userspace, past net/http's own
// ReadHeaderTimeout and idle timeout, holding its per-address slot until a
// total slot frees or the listener closes. That is the accepted cost of
// checking per-address first; see the doc above for why the order is chosen
// anyway. netutil.LimitListener wraps net.Conn without forwarding
// io.ReaderFrom, which silently defeats the kernel sendfile path streamMedia
// depends on: net/http decides whether to use it by asserting on the
// concrete connection Accept returned, and an interface embedding that hides
// no method still fails that assertion once anything is layered on top,
// wrapper or not. internal/api's own recorder.ReadFrom and
// internal/streaming's deadlineWriter.ReadFrom both exist to carry that same
// assertion through a wrapping layer for exactly this reason — see either's
// doc comment for the fuller argument. countedConn's ReadFrom below is the
// same forwarding one level lower, at the connection rather than the
// response writer, which is what let this stay in pure Go without widening
// the module graph for eighty lines' worth of semaphore.
//
// Lives here rather than in cmd/mediaserver because that package's own doc
// comment states its policy: as little logic of its own as it can hold,
// naming the few things that are its own exception. Deciding how a
// connection is admitted is not one of them, the same reasoning that already
// put the pairing limiter in this package rather than in main.go.
func LimitConnections(l net.Listener, maxTotal, maxPerAddress int, logger *slog.Logger) net.Listener {
	if maxTotal <= 0 && maxPerAddress <= 0 {
		return l
	}
	if logger == nil {
		// A nil logger would panic inside the one goroutine that calls
		// Accept, on the first refusal — under the very flood this type
		// exists to survive, rather than at construction where a caller
		// could see the mistake immediately. Discarding is the same
		// "prefer a quiet degradation to taking the accept loop down"
		// judgement logRefusal's own throttle makes about a slow log sink.
		logger = slog.New(slog.DiscardHandler)
	}

	cl := &connLimiter{
		Listener:      l,
		maxPerAddress: maxPerAddress,
		logger:        logger,
		counts:        make(map[string]int),
		done:          make(chan struct{}),
	}
	// lastLogged's zero value would read as "logged at connLimiterClockStart
	// itself", which is only safely far in the past if this constructor runs
	// at least refusalLogInterval after the package initialised — not
	// guaranteed, and false the moment a test constructs one early in a
	// process's life. Seeding it a full interval further back than any real
	// elapsed time can be makes the first refusal log unconditionally,
	// whatever connLimiterClockStart happens to be.
	cl.lastLogged.Store(-int64(refusalLogInterval))
	if maxTotal > 0 {
		// A buffered channel used as a counting semaphore: a send acquires a
		// slot, blocking once maxTotal are held, and a receive releases one.
		cl.sem = make(chan struct{}, maxTotal)
	}
	return cl
}

// connLimiter is the net.Listener LimitConnections returns.
//
// It is safe for concurrent use: net/http's Serve loop is Accept's only
// caller, but a connection Accept already returned releases its own slots
// from whatever goroutine ends up closing it, which runs concurrently with
// the next Accept.
type connLimiter struct {
	// Listener is the listener being wrapped. Addr and everything else this
	// type does not override are answered by it unchanged.
	net.Listener
	// maxPerAddress is the per-address ceiling. Zero means no per-address
	// cap; never negative, since LimitConnections' caller only ever passes
	// what internal/config.Validate has already refused to let go negative.
	maxPerAddress int
	// logger records a per-address refusal, at most once per
	// refusalLogInterval — see logRefusal. Never the address itself, on
	// ratelimit.go's own reasoning for the pairing limiter: on a home LAN it
	// identifies which household member's device made the connection, and a
	// rate limit is not a good enough reason to start.
	logger *slog.Logger
	// lastLogged is how many nanoseconds after connLimiterClockStart the last
	// refusal was actually logged, read and written without a lock: a
	// compare-and-swap race here costs at most one extra log line in the
	// same interval, which is the failure mode logRefusal already accepts in
	// exchange for never blocking Accept on the mutex above.
	lastLogged atomic.Int64

	// sem is the total-cap semaphore, nil when there is no total cap.
	sem chan struct{}

	// mu guards counts.
	mu sync.Mutex
	// counts is how many open connections each address currently holds. An
	// address absent from the map holds none, which is why release deletes a
	// key that reaches zero rather than leaving it there: an entry exists
	// only while that address has a live connection, so the map is bounded
	// by how many connections are open rather than by how many distinct
	// addresses have ever connected — unlike ratelimit.go's limiter, whose
	// buckets outlive the request that created them for a whole window and
	// so need the capacity ceiling and eviction this map does not.
	counts map[string]int

	// done is closed by Close, which is what unblocks an Accept parked
	// waiting for a semaphore slot when the listener is shutting down.
	done chan struct{}
	// closeOnce guards done, so a second Close does not close it twice.
	closeOnce sync.Once
}

// Accept returns the next connection admitted under both caps, closing and
// skipping anything either one refuses.
//
// A connection refused for its address is closed and Accept loops rather
// than returning an error, so one flooding address never stops the caller's
// accept loop from reaching a connection behind it in the queue: closing a
// connection this deep, before net/http has read a byte from it, is cheap
// enough that a flood is drained at roughly the rate it arrives — the
// kernel's own accept backlog is FIFO, so draining it here delays the
// connections behind a flood but reorders none of them.
//
// A connection admitted past the per-address check but still waiting on the
// total cap blocks on the semaphore send below instead, unblocking only once
// an existing connection closes or the listener itself does. Unlike
// golang.org/x/net/netutil.LimitListener, that wait happens after this
// connection is already accepted rather than before — see LimitConnections'
// doc for why, and for the cost that ordering has.
func (l *connLimiter) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}

		host := addrHost(conn.RemoteAddr())

		if !l.admitPerAddress(host) {
			conn.Close()
			l.logRefusal()
			continue
		}

		if l.sem != nil {
			select {
			case l.sem <- struct{}{}:
			case <-l.done:
				// Shutting down. This connection already holds a
				// per-address slot from the admit call above; give it back
				// before discarding the connection, then loop — the next
				// call to the underlying Accept reports the real close
				// error, which is what a caller needs to see rather than a
				// sentinel invented here.
				conn.Close()
				l.releasePerAddress(host)
				continue
			}
		}

		return &countedConn{Conn: conn, host: host, parent: l}, nil
	}
}

// logRefusal records a per-address refusal, at most once per
// refusalLogInterval.
//
// No context to attach this to — there is no request yet, only a connection
// — so Warn rather than WarnContext.
func (l *connLimiter) logRefusal() {
	now := int64(time.Since(connLimiterClockStart))
	last := l.lastLogged.Load()
	if now-last < int64(refusalLogInterval) {
		return
	}
	if !l.lastLogged.CompareAndSwap(last, now) {
		// Lost the race to another refusal logging in the same instant;
		// that one already said what this one would have.
		return
	}
	l.logger.Warn("refused a connection: too many already open from one address")
}

// admitPerAddress reserves one of host's slots against maxPerAddress,
// reporting whether one was available. A disabled per-address cap always
// admits.
func (l *connLimiter) admitPerAddress(host string) bool {
	if l.maxPerAddress <= 0 {
		return true
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.counts[host] >= l.maxPerAddress {
		return false
	}
	l.counts[host]++
	return true
}

// releasePerAddress gives back one of host's reserved slots, forgetting the
// address entirely once none are left. A disabled per-address cap does
// nothing, matching admitPerAddress always admitting in that case.
func (l *connLimiter) releasePerAddress(host string) {
	if l.maxPerAddress <= 0 {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.counts[host]--
	// <= 0 rather than == 0: a decrement of an absent key lands at -1, which
	// would otherwise stay in the map and buy that address an extra
	// connection it never released correctly for.
	if l.counts[host] <= 0 {
		delete(l.counts, host)
	}
}

// release gives back everything a connection held: its per-address slot, and
// its total-cap slot if there is one. Called once, from countedConn.Close.
func (l *connLimiter) release(host string) {
	l.releasePerAddress(host)
	if l.sem != nil {
		<-l.sem
	}
}

// Close closes the underlying listener and unblocks any Accept call parked
// waiting for a total-cap slot, the same shape
// golang.org/x/net/netutil.LimitListener's own Close uses.
//
// It does not close connections already accepted through this listener —
// http.Server.Shutdown is what drains those, and each releases its own slots
// as it goes, through countedConn.Close.
func (l *connLimiter) Close() error {
	err := l.Listener.Close()
	l.closeOnce.Do(func() { close(l.done) })
	return err
}

// addrHost returns the host a is reached at, without its port or its zone.
//
// A type assertion to *net.TCPAddr rather than a round trip through
// net.SplitHostPort(a.String()): every listener this wraps is a TCP one
// (cmd/mediaserver calls net.Listen("tcp", ...)), so the concrete type is
// already known and reading its IP field costs no string parsing. This is
// not quite clientAddr's own policy: that function keeps whatever
// net.SplitHostPort(r.RemoteAddr) returns, zone included, because a request
// already carries one address to reason about. Dropping the zone here folds
// a link-local address reachable through two different interfaces into one
// bucket rather than two — the conservative direction for a connection cap
// to err in, since it can only make the cap bind tighter than an attacker's
// real address diversity would otherwise allow, never looser.
//
// A nil a — not observed from a real TCP accept, but not provably impossible
// either — falls back to the zero string rather than panicking the one
// goroutine that calls Accept: an admission wrongly shared across every such
// caller is a narrower failure than the accept loop going down. Anything
// else — a type this package does not expect to see here — falls back to
// the address's own string form taken whole, the same "used as it stands"
// policy clientAddr applies when splitting a request's RemoteAddr fails.
func addrHost(a net.Addr) string {
	if a == nil {
		return ""
	}
	if tcpAddr, ok := a.(*net.TCPAddr); ok {
		return tcpAddr.IP.String()
	}
	return a.String()
}

// countedConn is the net.Conn Accept returns: an ordinary connection whose
// Close also releases whatever slots it holds in the parent listener, and
// whose ReadFrom and CloseWrite forward to the wrapped connection so that
// wrapping it costs net/http nothing.
type countedConn struct {
	// Conn is the accepted connection. Everything this type does not
	// override is answered by it unchanged, so a handler reading and writing
	// this sees no difference from an unwrapped one.
	net.Conn
	// host is the key Accept counted this connection against, kept rather
	// than re-derived from RemoteAddr at close time: a closed net.Conn
	// reports a nil address, so re-deriving would release a key nobody
	// incremented and leave this address's real count stuck one above the
	// truth for the life of the process.
	host string
	// parent is the listener holding the slots to release.
	parent *connLimiter

	// closeOnce runs the whole close body once — both the underlying Close
	// and the release, which must not be separated: see Close.
	closeOnce sync.Once
	// closeErr is the first close's result, replayed to every later caller
	// so that a second Close reports what actually happened rather than a
	// nil it did not earn.
	closeErr error
}

// ReadFrom forwards a whole-connection copy to the wrapped connection when it
// supports one, preserving the kernel sendfile path net/http would otherwise
// use — see LimitConnections' doc for why this matters here — and falls back
// to a plain copy into the wrapped connection when it does not.
//
// The fallback copies into c.Conn rather than into c itself, on
// recorder.ReadFrom's own reasoning in middleware.go: io.Copy checks its
// destination for a ReadFrom method too, and c has one — this one — so
// passing c would find it again and recurse. Copying into the unwrapped
// connection sidesteps that without needing a type built solely to hide the
// method, since c.Conn is already known not to have one in this branch.
func (c *countedConn) ReadFrom(src io.Reader) (int64, error) {
	if rf, ok := c.Conn.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(c.Conn, src)
}

// CloseWrite forwards a half-close to the wrapped connection when it
// supports one, and reports errors.ErrUnsupported otherwise — never
// net.ErrClosed, which would claim the connection itself is gone rather than
// merely that this operation on it is not available.
//
// net/http's closeWriteAndWait sends a FIN and pauses briefly before the
// final full close, specifically to give a client time to read a response
// that is still in flight rather than see it reset out from under it
// (golang.org/issue/3595). It reaches that behaviour through the same kind
// of type assertion ReadFrom above exists to survive, on the same
// connection, so it needs the identical forwarding treatment. In practice
// this always finds one: cmd/mediaserver only ever hands this listener a TCP
// one, and *net.TCPConn implements CloseWrite unconditionally. The fallback
// exists for a listener type this package does not expect to see here.
func (c *countedConn) CloseWrite() error {
	type closeWriter interface{ CloseWrite() error }
	cw, ok := c.Conn.(closeWriter)
	if !ok {
		return errors.ErrUnsupported
	}
	return cw.CloseWrite()
}

// Close closes the underlying connection and releases its counted slots
// exactly once, however many times a caller invokes it — net/http can close
// a connection itself on top of a caller's own Close in some error paths
// (http.Server.Close, which cmd/mediaserver defers, closes every tracked
// connection while that connection's own serve goroutine may be closing it
// too), and releasing twice would let one connection's departure free two
// slots.
func (c *countedConn) Close() error {
	c.closeOnce.Do(func() {
		c.closeErr = c.Conn.Close()
		c.parent.release(c.host)
	})
	return c.closeErr
}
