package api

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// pairingWindow is the span the pairing rate limit counts over.
	pairingWindow = time.Minute

	// pairingBurst is how many pairing requests one address may make per window.
	//
	// An honest device spends one on startPairing and then polls every
	// pollIntervalSeconds — five, as internal/auth reports it — which is eleven
	// more inside a minute, so twelve is what a correct client needs and twelve is
	// therefore the wrong number. A fixed window has no credit to carry, so
	// anything on top of the ideal case tips a real pairing into a 429 at the one
	// moment somebody is standing in front of the device: a retried claim, a
	// second attempt after an expiry, jitter across the window boundary, or two
	// clients behind one address.
	//
	// Twenty leaves that headroom and still bounds what it is here to bound. What
	// the limit defends is a forty-bit code against being guessed, and the
	// difference between twelve tries a minute and twenty is not a difference an
	// attacker can use.
	pairingBurst = 20

	// limiterCapacity bounds how many addresses are tracked at once.
	//
	// The map is keyed by something a caller chooses, so it needs a ceiling: on a
	// LAN one machine can help itself to as many source addresses as it likes,
	// and a limiter that grew a bucket for each would be a way to exhaust a Pi's
	// memory through the very endpoint it protects. Reaching the ceiling makes
	// room rather than dropping the whole table — see evictOldest.
	limiterCapacity = 1024
)

// limiter is a fixed-window rate limit over the pairing operations, keyed by
// client address.
//
// Fixed-window rather than a token bucket, because what it defends is a code
// with forty bits of entropy against being guessed: the difference between the
// two shapes is whether a caller can briefly exceed the average, and at these
// rates neither lets anyone near a code the household has not already read
// aloud. The simpler one is the one whose behaviour a test can state exactly.
//
// It is not a general-purpose limiter and is not applied to any other route.
// That includes the unauthenticated getImage. The package doc's "What
// authenticates, and where" explains why that route is left unlimited (#683).
// Capping connections on the listener as a whole — in total, per address and
// per address group — is a separate concern and sits a layer below this one,
// bounding connections at accept time rather than requests at a route:
// LimitConnections in connlimit.go, which cmd/mediaserver hands all three
// connection caps to in one call (issues #41 and #365). Nothing here consults
// that count, or the other way round — a caller within its connection
// allowance is still rate limited on the routes in limitedPatterns.
//
// It is safe for concurrent use.
type limiter struct {
	// mu guards buckets.
	mu sync.Mutex
	// buckets maps a client address to its window.
	buckets map[string]*window
	// now is the clock, injected so a test can assert a limit without sleeping
	// through one.
	now func() time.Time
}

// window is one address's count within one span.
type window struct {
	// startedAt is when this window opened.
	startedAt time.Time
	// count is how many requests have been admitted since.
	count int
}

// newLimiter returns an empty limiter reading time from now.
func newLimiter(now func() time.Time) *limiter {
	return &limiter{buckets: make(map[string]*window), now: now}
}

// reserve admits one request from key, or reports how long the caller should
// wait.
//
// The returned duration is zero when the request was admitted. When it was not,
// it is what remains of the current window, which is what the Retry-After header
// carries.
func (l *limiter) reserve(key string) (retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()

	bucket, tracked := l.buckets[key]
	if !tracked || now.Sub(bucket.startedAt) >= pairingWindow {
		// Only a genuinely new key can grow the map past its ceiling — an
		// expiring window is replacing its own entry, not adding one — so the
		// check and the eviction it can trigger are gated on !tracked.
		if !tracked && len(l.buckets) >= limiterCapacity {
			l.evictOldest()
		}
		l.buckets[key] = &window{startedAt: now, count: 1}
		return 0
	}

	if bucket.count >= pairingBurst {
		return pairingWindow - now.Sub(bucket.startedAt)
	}
	bucket.count++
	return 0
}

// evictOldest makes room for one more key at the capacity ceiling.
//
// It reclaims every bucket whose window has already elapsed first, rather
// than the single oldest: reaching the ceiling at all means a burst of new
// keys arrived recently, and under that burst most of the table is usually
// stale rather than merely old, so a full sweep both frees this call's one
// slot and stops the very next several calls from paying the same O(n) scan
// again. A caller still being rate limited gets a fresh startedAt every
// pairingWindow, so nothing live is ever reclaimed this way. Only when
// nothing is stale — every tracked key opened its window within the last
// pairingWindow, so the flood is sustained rather than merely bursty — does
// it fall back to evicting the single oldest bucket: a window still being
// rate limited gets replaced wholesale when it reopens (above) rather than
// incrementally, so there is no separate last-access timestamp to track, and
// startedAt is already the correct proxy for how stale a live bucket is.
//
// That fallback is the worst case this leaves: a sustained flood of distinct
// live addresses, none of them ever stale, pays two full O(n) passes per
// admitted key rather than one. At limiterCapacity's size that is still a
// fraction of a millisecond under the one mutex every pairing request
// serializes on, which is the trade this function makes — it costs more per
// call than dropping the whole table did, in exchange for never dropping a
// caller's live window for a reason unrelated to it.
func (l *limiter) evictOldest() {
	now := l.now()
	for key, bucket := range l.buckets {
		if now.Sub(bucket.startedAt) >= pairingWindow {
			delete(l.buckets, key)
		}
	}
	if len(l.buckets) < limiterCapacity {
		return
	}

	var oldestKey string
	var oldestAt time.Time
	first := true
	for key, bucket := range l.buckets {
		if first || bucket.startedAt.Before(oldestAt) {
			oldestKey, oldestAt, first = key, bucket.startedAt, false
		}
	}
	delete(l.buckets, oldestKey)
}

// limitPairing admits one pairing request, or answers 429 and reports that it
// did.
//
// The caller checks the boolean and returns; the response is already written
// when it is false. That shape matches decodeBody, which the same handlers call
// immediately afterwards.
//
// The limit is applied before the body is read, so a caller working through
// codes is refused without the server decoding what they sent.
func (s *Server) limitPairing(w http.ResponseWriter, r *http.Request) bool {
	// INVARIANT: one budget across every route in limitedPatterns, not one each.
	// A caller working through device codes would otherwise get a fresh
	// allowance by switching endpoint, which is the whole point of the bound.
	retryAfter := s.pairingLimit.reserve(s.pairingAddr(r))
	if retryAfter == 0 {
		return true
	}

	// The address is not logged. internal/api records no remote address on any
	// request, deliberately — on a home LAN it identifies which household
	// member's device made a request — and a rate limit is not a good enough
	// reason to start.
	s.logger.WarnContext(r.Context(), "refused a pairing request: too many from one address",
		"path", redactPath(r))

	s.tooManyRequests(w, r, retryAfter, tooManyPairings)
	return false
}

// tooManyPairings is what every 429 on a pairing route says, whichever bound it
// was that refused the request.
//
// One sentence for the per-address limit and for the global cap on open
// attempts, because they are worth different things to a caller who can tell
// them apart: the first says only that this address is going too fast, and the
// second says the household is in the middle of pairing something, which is the
// moment an attacker would want to have an attempt of their own approved
// instead. The client's next move — wait, then try again — is the same either
// way.
const tooManyPairings = "too many pairing attempts; wait before trying again"

// pairingAddr is the address a pairing request is attributed to: what the
// pairing limit counts against, what the per-address-group cap on open
// attempts groups by, and, since issue #83, what a pairing attempt is bound
// to — startPairing records it and claimPairing must match it. All three need
// the same derivation, so a change made for one has to hold for the others:
// narrowing it for the limiter's sake would also narrow who may claim an
// attempt.
//
// With no trusted proxy configured it is clientAddr, the connection's own
// address. Behind one it is the client the proxy vouches for (ADR 0029, #85);
// see forwardedClient.
func (s *Server) pairingAddr(r *http.Request) string {
	return forwardedClient(clientAddr(r), r.Header.Values("X-Forwarded-For"), s.trustedProxies, s.trustedHops)
}

// forwardedClient is the client a request from peer is attributed to, given
// the X-Forwarded-For header lines it carried, the proxies trusted to have
// written them, and the hops trusted only to appear in them.
//
// The header is believed only when peer is inside one of proxies; from
// anywhere else it is something the caller wrote, and peer is the answer. A
// peer inside hops alone is in that "anywhere else" (#765): Home Assistant
// Core appears in the Supervisor's header, but the gateway address it shows
// up as is shared by everything in the host's network namespace, so a
// connection from it vouches for nothing. Once believed, the header is read
// as one list across every line, in order, and walked from the right,
// skipping entries inside proxies or hops: each proxy appends the address it
// received the request from, so the first untrusted entry from the right is
// the last address any trusted proxy saw, and everything to its left is
// whatever the client sent, which it can forge.
//
// Every doubtful case falls back to peer rather than to some other entry: no
// header, every entry trusted, or the deciding entry not parsing as an address
// (which covers an empty entry and one carrying a port). Falling back puts the
// request in the proxy's one shared bucket, which costs fairness; taking the
// next entry left instead would hand the choice to the caller.
//
// The chosen entry is returned as the literal, trimmed string, with no
// unmapping or other folding, on ADR 0027's terms. Trust is decided on the
// unmapped address, so an IPv4-mapped peer of a trusted IPv4 proxy still
// counts as that proxy.
func forwardedClient(peer string, xff []string, proxies, hops []netip.Prefix) string {
	// INVARIANT: hops are deliberately not consulted here, only in the walk
	// below; a connection from a hop is never believed (#765).
	if !inPrefixes(peer, proxies) {
		return peer
	}
	// Each line is cut from the right in place rather than split: the caller
	// writes everything left of what the proxy appended, up to the header
	// limit, and a split would allocate a slice of all of it on every request.
	for _, line := range slices.Backward(xff) {
		for {
			// comma is -1 on the line's last entry, so comma+1 is 0 and the
			// whole remaining line is that entry; the check below then ends it.
			comma := strings.LastIndexByte(line, ',')
			entry := strings.TrimSpace(line[comma+1:])
			if _, err := netip.ParseAddr(entry); err != nil {
				return peer
			}
			if !inPrefixes(entry, proxies) && !inPrefixes(entry, hops) {
				return entry
			}
			if comma < 0 {
				break
			}
			line = line[:comma]
		}
	}
	return peer
}

// inPrefixes reports whether addr, a literal address, is inside one of the
// trusted prefixes — the proxies or the hops, whichever list is passed. A string that does not parse as an address, such as the
// RemoteAddr of a Unix socket, is never trusted.
func inPrefixes(addr string, trusted []netip.Prefix) bool {
	parsed, err := netip.ParseAddr(addr)
	if err != nil {
		return false
	}
	parsed = parsed.Unmap()
	return slices.ContainsFunc(trusted, func(prefix netip.Prefix) bool { return prefix.Contains(parsed) })
}

// clientAddr is the host half of the connection's RemoteAddr: what a pairing
// request is attributed to when no trusted proxy stands in front of the
// server, and the peer forwardedClient decides whether to believe.
//
// The literal host, with no folding of address families, IPv6 prefixes or
// IPv4-mapped forms, is deliberate: a device whose dual-stack connections
// switch family or IPv6 source address between startPairing and claimPairing
// starts pairing over. Widening the key to its /64 would absorb only the IPv6
// half of that, and would admit every host on the LAN's shared /64. See
// docs/decisions/0027.
//
// The host alone, without the ephemeral port, since a caller gets a new port per
// connection and counting those would be counting nothing. There is no
// X-Forwarded-For here on purpose: from a peer that is not a configured proxy, a
// forwarded-for header is something a caller can write rather than something a
// proxy vouches for, and honouring it would hand every address in the limiter to
// whoever wanted one. pairingAddr reads it only from a trusted proxy.
//
// A RemoteAddr with no port — which a Unix socket produces — is used as it
// stands rather than dropped, so a limit still applies where the split fails.
// That fallback value is also what gets persisted and compared for pairing:
// an empty RemoteAddr would produce "", which storage.PairingRepo refuses on
// both sides of the comparison rather than letting it become a wildcard match
// against a pre-migration row — see 0005's migration comment.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
