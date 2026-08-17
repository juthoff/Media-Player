package api

import (
	"net"
	"net/http"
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
	// memory through the very endpoint it protects. Reaching the ceiling drops
	// the whole table rather than evicting cleverly — see reserve.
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
// It is not a general-purpose limiter and is not applied to any other route. A
// connection cap and a per-address limit on the listener as a whole is a
// separate concern, tracked as issue #41.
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
		// Dropping the whole table rather than evicting the least recently used
		// one: an LRU here would be a data structure to maintain, and the only
		// cost of forgetting everything is that a handful of addresses get a
		// fresh window early. Reaching this at all takes a thousand distinct
		// addresses, which on a home LAN is an attack rather than a Sunday
		// evening — and an attacker who forces it gains one window's worth of
		// attempts against a code they still cannot guess.
		if len(l.buckets) >= limiterCapacity {
			clear(l.buckets)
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
	// INVARIANT: one budget across all three pairing operations, not one each.
	// A caller working through device codes would otherwise get a fresh
	// allowance by switching endpoint, which is the whole point of the bound.
	retryAfter := s.pairingLimit.reserve(clientAddr(r))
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

// clientAddr is what the pairing limit counts against.
//
// The host alone, without the ephemeral port, since a caller gets a new port per
// connection and counting those would be counting nothing. There is no
// X-Forwarded-For here on purpose: the server is reached directly on the LAN, so
// a forwarded-for header is something a caller can write rather than something a
// proxy vouches for, and honouring it would hand every address in the limiter to
// whoever wanted one.
//
// A RemoteAddr with no port — which httptest and a Unix socket both produce — is
// used as it stands rather than dropped, so a limit still applies where the
// split fails.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
