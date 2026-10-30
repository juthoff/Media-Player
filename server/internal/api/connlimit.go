package api

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// refusalLogInterval bounds how often Accept logs a per-address or per-group
// refusal, and separately how often it logs a full total cap.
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
// connection than the connection itself already does. A flood that stays
// inside its per-address quota and meets a full total arrives at the same
// rate, so the saturation line is held to the same bound.
const refusalLogInterval = time.Second

// connLimiterClockStart anchors the logDue throttle behind logRefusal and
// logSaturation to a monotonic reading rather than the wall clock.
//
// A Pi 4 has no battery-backed RTC, so time.Now() can step — backwards as
// easily as forwards — the moment NTP first synchronises after boot or later
// corrects a drift. A throttle keyed on time.Now() stepped backwards would
// compare every later line against a counter that reads as being in the
// future, suppressing every refusal and saturation log until real time caught
// back up to it — silently disabling the one thing the throttle exists to
// guarantee.
// time.Since measures against this variable's monotonic reading, which a
// wall-clock step does not affect; see the "Monotonic Clocks" section of the
// time package's own doc.
var connLimiterClockStart = time.Now()

// ConnLimits is the set of caps LimitConnections enforces. Zero disables a
// cap; internal/config.Validate refuses a negative value for any of them.
//
// A struct rather than three positional ints because all three are the same
// type and mean nearly the same thing: transposing two of them at the one call
// site would compile, run, and quietly enforce the wrong bound.
type ConnLimits struct {
	// Total bounds the connections held open across every address combined.
	// A connection past it waits for a slot rather than being refused.
	Total int
	// PerAddress bounds the connections one remote address may hold, keyed
	// by addrHost. A connection past it is refused on the spot.
	PerAddress int
	// PerAddressGroup bounds the connections one address group may hold,
	// keyed by addrGroup — an IPv6 /64, or a single IPv4 address. A
	// connection past it is refused on the spot, like PerAddress.
	PerAddressGroup int
}

// LimitConnections wraps l with an optional total connection cap, an
// optional per-address connection cap and an optional per-address-group
// connection cap.
//
// Each bound is disabled by passing zero for it; passing zero for all three
// returns l unchanged rather than a wrapper that would do nothing.
// cmd/mediaserver calls this once with internal/config's HTTP caps, which is
// what lets a deployment run any combination of them — internal/config.Validate
// refuses a negative value for each, so this never sees one.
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
// The group cap exists because one host is not limited to one address: a
// device on an IPv6 LAN can mint as many SLAAC addresses inside its /64 as it
// likes, each with a fresh per-address allowance, and so claim the whole
// total anyway (issue #365). It is a second cap rather than a new key for the
// per-address one because a home LAN usually sits in a single delegated /64
// — the same observation storage.OpenLimits' doc makes for pairing — so
// keying the tight per-address cap by /64 would make every IPv6 device in the
// household share one device's worth of connections. The group cap is set
// looser instead, bounding how much of the total any one /64 can take without
// pinching ordinary use. Checks run per-address, then per-group, then total.
//
// This does not use golang.org/x/net/netutil.LimitListener for the total cap,
// and diverges from it in the one place order matters: that type acquires
// its semaphore slot before calling the wrapped Accept, so at capacity a
// waiting connection sits unaccepted in the kernel's own backlog. This type
// has to accept first, because the per-address and per-group decisions need
// RemoteAddr, which only the accepted connection carries — so a connection
// parked on the total cap here is already dequeued into userspace, past
// net/http's own ReadHeaderTimeout and idle timeout, holding its per-address
// and per-group slots until a total slot frees or the listener closes. That is
// the accepted cost of checking those first; see the doc above for why the
// order is chosen anyway. netutil.LimitListener wraps net.Conn without forwarding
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
func LimitConnections(l net.Listener, limits ConnLimits, logger *slog.Logger) net.Listener {
	if limits.Total <= 0 && limits.PerAddress <= 0 && limits.PerAddressGroup <= 0 {
		return l
	}
	if logger == nil {
		// A nil logger would panic inside the one goroutine that calls
		// Accept, on the first refusal or the first full total — under the
		// very flood this type exists to survive, rather than at construction
		// where a caller could see the mistake immediately. Discarding is the
		// same "prefer a quiet degradation to taking the accept loop down"
		// judgement the log throttle makes about a slow log sink.
		logger = slog.New(slog.DiscardHandler)
	}

	cl := &connLimiter{
		Listener:           l,
		maxPerAddress:      limits.PerAddress,
		maxPerAddressGroup: limits.PerAddressGroup,
		logger:             logger,
		counts:             make(map[string]int),
		groupCounts:        make(map[string]int),
		done:               make(chan struct{}),
	}
	// The throttle counters' zero value would read as "logged at
	// connLimiterClockStart itself", which is only safely far in the past if
	// this constructor runs at least refusalLogInterval after the package
	// initialised — not guaranteed, and false the moment a test constructs
	// one early in a process's life. Seeding each a full interval further
	// back than any real elapsed time can be makes the first refusal and the
	// first saturation line log unconditionally, whatever
	// connLimiterClockStart happens to be.
	cl.lastLogged.Store(-int64(refusalLogInterval))
	cl.lastSaturationLogged.Store(-int64(refusalLogInterval))
	if limits.Total > 0 {
		// A buffered channel used as a counting semaphore: a send acquires a
		// slot, blocking once Total are held, and a receive releases one.
		cl.sem = make(chan struct{}, limits.Total)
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
	// maxPerAddressGroup is the per-address-group ceiling, on maxPerAddress'
	// own terms: zero means no group cap, and it is never negative.
	maxPerAddressGroup int
	// logger records a per-address or per-group refusal, and a connection
	// parked on a full total cap, each at most once per refusalLogInterval —
	// see logRefusal and logSaturation. Never the address itself, on
	// ratelimit.go's own reasoning for the pairing limiter: on a home LAN it
	// identifies which household member's device made the connection, and a
	// rate limit is not a good enough reason to start.
	logger *slog.Logger
	// lastLogged is how many nanoseconds after connLimiterClockStart the last
	// refusal was actually logged, read and written without a lock: a
	// compare-and-swap race here costs at most one extra log line in the
	// same interval, which is the failure mode logDue already accepts in
	// exchange for never blocking Accept on a mutex.
	lastLogged atomic.Int64
	// lastSaturationLogged is lastLogged for the total-cap line. A counter of
	// its own rather than a share of lastLogged because the two lines exist
	// to be told apart: one address flooding past its own cap would otherwise
	// spend the interval's single line on refusals, and the operator would
	// never learn that the total was full as well.
	lastSaturationLogged atomic.Int64

	// sem is the total-cap semaphore, nil when there is no total cap.
	sem chan struct{}

	// mu guards counts and groupCounts together, so a connection's two
	// reservations are taken or refused as one.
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
	// groupCounts is counts keyed by addrGroup instead of addrHost, kept to
	// the same rule: an entry exists only while its group holds a connection.
	groupCounts map[string]int

	// done is closed by Close, which is what unblocks an Accept parked
	// waiting for a semaphore slot when the listener is shutting down.
	done chan struct{}
	// closeOnce guards done, so a second Close does not close it twice.
	closeOnce sync.Once
}

// Accept returns the next connection admitted under every cap, closing and
// skipping anything one of them refuses.
//
// A connection refused for its address or its address group is closed and
// Accept loops rather than returning an error, so one flooding address never
// stops the caller's accept loop from reaching a connection behind it in the
// queue: closing a connection this deep, before net/http has read a byte from
// it, is cheap enough that a flood is drained at roughly the rate it arrives —
// the kernel's own accept backlog is FIFO, so draining it here delays the
// connections behind a flood but reorders none of them.
//
// A connection admitted past the per-address and per-group checks but still
// waiting on the total cap blocks on the semaphore send instead, unblocking
// only once an existing connection closes or the listener itself does. Unlike
// golang.org/x/net/netutil.LimitListener, that wait happens after this
// connection is already accepted rather than before — see LimitConnections'
// doc for why, and for the cost that ordering has. The wait is logged, at
// most once per refusalLogInterval and under a throttle of its own, so an
// operator can tell "the shared total is full" from "one address is over its
// own cap" from the logs alone; a connection that finds a slot free logs
// nothing. The free slot is tried first, which also means a connection
// arriving after Close with a slot still free is admitted rather than
// discarded — a single select over the slot and Close would pick between them
// at random — and http.Server's shutdown drains an admitted connection like
// any other.
func (l *connLimiter) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}

		remote := conn.RemoteAddr()
		host := addrHost(remote)
		// The group key costs an allocation per connection, so it is only
		// derived when the group cap will read it; admit and releaseAddress
		// never touch groupCounts with the cap off, so "" is never counted.
		var group string
		if l.maxPerAddressGroup > 0 {
			group = addrGroup(remote)
		}

		if !l.admit(host, group) {
			conn.Close()
			l.logRefusal()
			continue
		}

		if l.sem != nil {
			select {
			case l.sem <- struct{}{}:
			default:
				// Every slot is held. Say so before parking, because the
				// wait itself is the only evidence an operator gets that
				// the total cap — not an address's own — is what is
				// holding the household up; the connection is neither
				// refused nor answered until a slot frees.
				l.logSaturation()
				select {
				case l.sem <- struct{}{}:
				case <-l.done:
					// Shutting down. This connection already holds its
					// per-address and per-group slots from the admit call
					// above; give them back before discarding the
					// connection, then loop — the next call to the
					// underlying Accept reports the real close error,
					// which is what a caller needs to see rather than a
					// sentinel invented here.
					conn.Close()
					l.releaseAddress(host, group)
					continue
				}
			}
		}

		return &countedConn{Conn: conn, host: host, group: group, parent: l}, nil
	}
}

// logRefusal records a per-address or per-group refusal, at most once per
// refusalLogInterval. One line serves both: the throttle already collapses
// whatever mix of the two a flood produces, so telling them apart would only
// describe the first refusal of each interval.
//
// No context to attach this to — there is no request yet, only a connection
// — so Warn rather than WarnContext.
func (l *connLimiter) logRefusal() {
	if !logDue(&l.lastLogged) {
		return
	}
	l.logger.Warn("refused a connection: too many already open from one address or address group")
}

// logSaturation records that a connection is parked on a full total cap, at
// most once per refusalLogInterval and on a throttle separate from
// logRefusal's — see lastSaturationLogged for why. The cap's size goes with
// it under the setting's own name, since raising HTTP.MaxConnections is the
// operator's likely next move and the line should point at the number they
// are raising. Never the address: logger's doc has the reasoning.
//
// Only called with sem non-nil, which Accept guarantees by reaching the
// semaphore block at all; cap of a nil channel would read as zero.
func (l *connLimiter) logSaturation() {
	if !logDue(&l.lastSaturationLogged) {
		return
	}
	l.logger.Warn("a connection is waiting for a slot: the total connection cap is full",
		slog.Int("max_connections", cap(l.sem)))
}

// logDue reports whether a line throttled by last may be written now, and
// claims the interval if so: it returns true at most once per
// refusalLogInterval per counter. last holds nanoseconds elapsed since
// connLimiterClockStart, the monotonic reading that variable's doc argues for.
//
// A package function rather than a method because it reads nothing of the
// limiter but the counter it is handed, and each caller hands it a different
// one.
func logDue(last *atomic.Int64) bool {
	now := int64(time.Since(connLimiterClockStart))
	prev := last.Load()
	if now-prev < int64(refusalLogInterval) {
		return false
	}
	// A failed swap means another caller claimed this same instant first;
	// that one already said what this one would have.
	return last.CompareAndSwap(prev, now)
}

// admit reserves one slot for host against maxPerAddress and one for group
// against maxPerAddressGroup, reporting whether both were available. A
// disabled cap always admits.
//
// Both checks run before either count moves, under one lock: a connection
// refused by the group cap must not keep the per-address slot it would have
// taken, or every refusal would leak one and the address would end up locked
// out by connections it never held.
func (l *connLimiter) admit(host, group string) bool {
	if l.maxPerAddress <= 0 && l.maxPerAddressGroup <= 0 {
		return true
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.maxPerAddress > 0 && l.counts[host] >= l.maxPerAddress {
		return false
	}
	if l.maxPerAddressGroup > 0 && l.groupCounts[group] >= l.maxPerAddressGroup {
		return false
	}
	if l.maxPerAddress > 0 {
		l.counts[host]++
	}
	if l.maxPerAddressGroup > 0 {
		l.groupCounts[group]++
	}
	return true
}

// releaseAddress gives back the per-address and per-group slots admit
// reserved for host and group. A disabled cap does nothing, matching admit
// never counting against it.
func (l *connLimiter) releaseAddress(host, group string) {
	if l.maxPerAddress <= 0 && l.maxPerAddressGroup <= 0 {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.maxPerAddress > 0 {
		releaseKey(l.counts, host)
	}
	if l.maxPerAddressGroup > 0 {
		releaseKey(l.groupCounts, group)
	}
}

// releaseKey decrements counts[key], forgetting the key entirely once it
// holds nothing. The caller holds connLimiter.mu.
func releaseKey(counts map[string]int, key string) {
	counts[key]--
	// <= 0 rather than == 0: a decrement of an absent key lands at -1, which
	// would otherwise stay in the map and buy that key an extra connection it
	// never released correctly for.
	if counts[key] <= 0 {
		delete(counts, key)
	}
}

// release gives back everything a connection held: its per-address and
// per-group slots, and its total-cap slot if there is one. Called once, from
// countedConn.Close.
func (l *connLimiter) release(host, group string) {
	l.releaseAddress(host, group)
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
// It is the per-address cap's key; addrGroup is the group cap's.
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

// addrGroup returns the key the per-address-group cap counts a by: the /64
// an IPv6 address sits in, and addrHost's answer for everything else.
//
// /64 because that is the unit a host is handed: SLAAC and privacy
// extensions let one device take any number of addresses inside its /64, but
// not outside it. IPv4 is left ungrouped — a home LAN's addresses are one
// per device, and grouping by any shorter prefix would just merge the
// household. Unmap comes first because net.IP carries IPv4 in 16-byte mapped
// form as often as not, which would otherwise read as IPv6 and fold every
// IPv4 host into ::ffff:0:0/64. Link-local fe80:: addresses are grouped like
// any other, zone dropped by Prefix, since a host can mint those just as
// freely and exempting them would reopen the hole this cap closes.
//
// This is storage.addrGroup's rule for the pairing limiter, copied rather
// than imported: the listener has no business depending on the database
// package, and that helper parses a string where this already holds a
// net.IP. A change to one rule should be made to both.
func addrGroup(a net.Addr) string {
	tcpAddr, ok := a.(*net.TCPAddr)
	if !ok {
		return addrHost(a)
	}
	ip, ok := netip.AddrFromSlice(tcpAddr.IP)
	if !ok {
		return addrHost(a)
	}
	ip = ip.Unmap()
	if !ip.Is6() {
		return addrHost(a)
	}
	prefix, err := ip.Prefix(64)
	if err != nil {
		// Unreachable for an IPv6 address, which always has 64 bits to keep;
		// falling back to the bare address keeps the cap working rather than
		// sharing one empty key across every caller.
		return addrHost(a)
	}
	return prefix.String()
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
	// group is the key Accept counted this connection against for the group
	// cap, kept for host's own reason.
	group string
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
		c.parent.release(c.host, c.group)
	})
	return c.closeErr
}
