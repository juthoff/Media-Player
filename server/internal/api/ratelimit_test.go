// Tests for the pairing rate limit itself: the fixed window, the address it
// counts against, and the ceiling on how many addresses it will track.
//
// Placement note: this file is `package api` rather than `package api_test`,
// which is the exception in this repository and the same one middleware_test.go
// makes. pairing_test.go already drives the limit end to end over HTTP — a burst
// that trips a 429, a Retry-After that carries what remains of the window, one
// budget shared across the three pairing routes — and that is where the
// behaviour a client sees belongs. What is left over cannot be reached from
// outside at all:
//
//   - The address ceiling and what it evicts. Reaching it means a thousand and
//     one distinct source addresses in one window, and httptest writes a fixed
//     RemoteAddr; forcing it over HTTP would mean a thousand requests to assert
//     one line. Which bucket goes is not observable from a response at all —
//     scenario 5's two cases read limiter.buckets directly, which is the other
//     reason this file is in-package.
//   - A RemoteAddr with no port. It is what a Unix socket produces, and there is
//     no way to give net/http one through httptest.
//   - The window arithmetic at its exact boundary. Over HTTP the answer is
//     rounded to whole seconds by the Retry-After header, so the instant the
//     window reopens is not observable from a response.
//
// The clock is injected in every scenario. The window is a minute, and a test
// that waited one out would be a minute of nothing on every run.
//
// Scenarios:
//  1. a fresh address is admitted up to the burst and refused after it — checks:
//     the retryAfter reserve returns for each of the first pairingBurst requests
//     and for the one past it
//  2. the refusal carries what remains of the window — checks, per elapsed
//     instant: the exact retryAfter, including the first and last instants of the
//     window
//  3. the window reopens on its boundary and not before — checks: the retryAfter
//     one nanosecond before the window closes, at exactly the window, and past
//     it, plus the count carried into the next window
//  4. each address has its own budget — checks: the retryAfter for a second
//     address once the first is exhausted, and that the first stays refused
//  5. the address ceiling bounds the table without spending anyone else's
//     window, over three scenarios — "a sustained flood at the ceiling evicts
//     the oldest bucket and nothing else" fills the table faster than any window
//     can run out and checks that no bucket was reclaimable when the ceiling was
//     tripped, len(limiter.buckets) at the ceiling and after the request past
//     it, that the oldest key is the one missing afterwards, that the key which
//     tripped the ceiling is tracked, and the exact retryAfter for an address
//     that had spent its whole budget; "the ceiling reclaims every window that
//     has already run out, and only those" builds the table from a stale half
//     and a live one and checks len(limiter.buckets) after the trip and after
//     the request behind it, which of the stale and live keys are tracked at
//     each point, and the exact retryAfter for a live exhausted address; "a
//     window reopening at the ceiling evicts nobody" checks the retryAfter for a
//     tracked address whose window has run out, len(limiter.buckets) afterwards,
//     and that the oldest bucket survives
//  6. the limit counts a host rather than a connection — checks, per RemoteAddr:
//     the string clientAddr returns, for an IPv4 host and port, an IPv6 one, a
//     bare host, a socket path and an empty value
//  7. an IPv4 peer on a dual-stack listener is a dotted quad — checks: the
//     string clientAddr returns in a handler served from a [::] listener for a
//     request dialled to 127.0.0.1, which must be "127.0.0.1" and not
//     "::ffff:127.0.0.1" (ADR 0027); skipped on a host with no dual-stack socket
//  8. concurrent callers cannot exceed the burst between them — checks: the
//     number of admissions across parallel goroutines, and the bucket count left
//     behind
//  9. a forwarded-for client is believed only from a trusted proxy (issue #85)
//     — checks, per peer, X-Forwarded-For header lines and trusted prefixes:
//     the string forwardedClient returns. Rows cover no proxy trusted, one
//     forwarded client, a caller-prepended entry, a chain of trusted proxies
//     (including both edges of the trusted /23), several header lines read as
//     one list, no header, every entry trusted, an entry that is not an IP or
//     carries a port, surrounding whitespace, an IPv4-mapped entry returned
//     literally (ADR 0027), an IPv4-mapped peer and hop trusted through their
//     IPv4 prefix, a trailing comma and a leading comma before a trusted hop
//     (both the peer), IPv6 on both sides, and a peer outside every trusted
//     prefix. Since issue #765 it also checks the trusted hops: a peer that
//     is only a hop (plain and IPv4-mapped) is the peer whatever its header
//     says, a hop the trusted proxy appended is skipped to the client, a header
//     naming only a hop leaves the trusted peer, and hops with no proxy
//     trusted leave the header ignored
//
// Out of scope:
//   - The status code, Error.Code and Retry-After header a refused caller sees,
//     and that one budget covers all three pairing routes. pairing_test.go's
//     subject, over HTTP, where a client would see them.
//   - The burst and window values themselves. Twenty a minute is policy, and
//     asserting the constants would restate the lines that declare them; every
//     scenario below is written against the constants rather than against 20.
//   - The two caps on how many pairing attempts may be open at once — the
//     household's and one address group's. Both are internal/auth's, counted in
//     the index rather than in this map, and bound something else entirely: this
//     limiter bounds how fast one address may ask, and those bound how many
//     attempts it may be holding. internal/auth's service_test.go, scenarios 9,
//     9a and 9b.
//   - That the handlers attribute a request through forwardedClient, and what
//     that does to the rate limit and the #83 claim binding. pairing_test.go's
//     TestPairingBehindAProxy, over HTTP.
//   - An empty entry between two commas, and a bracketed IPv6 entry. The issue
//     states no rule for either, so neither is pinned here.
package api

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync"
	"testing"
	"time"
)

// fixedClock is a clock a scenario moves by hand, so a window can be waited out
// without waiting.
//
// A pointer to a time.Time behind a closure would do the same job; this exists
// so the moving is a method call and reads as one at the call site.
type fixedClock struct {
	// at is the instant the clock currently reports.
	at time.Time
}

// now returns the instant the clock is set to, in the shape newLimiter wants.
func (c *fixedClock) now() time.Time { return c.at }

// advance moves the clock forward by d.
func (c *fixedClock) advance(d time.Duration) { c.at = c.at.Add(d) }

// newTestLimiter returns a limiter reading a clock the caller can move, started
// at a fixed instant.
//
// The instant is arbitrary but not the zero time: time.Time{} is far enough in
// the past that a window subtraction against it would still look plausible if
// the arithmetic were wrong, and a real clock reading would make scenario 2's
// exact comparisons impossible.
func newTestLimiter() (*limiter, *fixedClock) {
	clock := &fixedClock{at: time.Date(2026, 3, 14, 21, 30, 0, 0, time.UTC)}
	return newLimiter(clock.now), clock
}

// exhaust spends the whole burst for key, failing the test if any of it was
// refused.
func exhaust(t *testing.T, l *limiter, key string) {
	t.Helper()

	for i := range pairingBurst {
		if retryAfter := l.reserve(key); retryAfter != 0 {
			t.Fatalf("reserve(%q) refused request %d of the burst after %s, want it admitted",
				key, i+1, retryAfter)
		}
	}
}

// TestLimiter checks the fixed-window rate limit behind the pairing routes. See
// the file header for why this test is in-package.
func TestLimiter(t *testing.T) {
	t.Parallel()

	t.Run("a fresh address is admitted up to the burst and refused after it", func(t *testing.T) {
		// Attributes checked: the retryAfter reserve returns for each of the first
		// pairingBurst requests, and for the one past it.
		t.Parallel()

		// The burst sits above what an honest device needs — one startPairing and
		// eleven polls inside a minute — so that a retried claim or two clients
		// behind one address do not throttle a pairing somebody is standing in
		// front of. Admitting fewer than the burst is therefore a regression a
		// household would feel, and admitting more is one only an attacker would.
		l, _ := newTestLimiter()

		for i := range pairingBurst {
			if retryAfter := l.reserve("10.0.0.7"); retryAfter != 0 {
				t.Fatalf("request %d of the burst was refused for %s, want it admitted",
					i+1, retryAfter)
			}
		}

		retryAfter := l.reserve("10.0.0.7")
		if retryAfter <= 0 {
			t.Errorf("request %d = %s, want a positive wait — the bound is what keeps a "+
				"forty-bit code from being worked through", pairingBurst+1, retryAfter)
		}
		if retryAfter > pairingWindow {
			t.Errorf("request %d = %s, want no more than the window itself (%s)",
				pairingBurst+1, retryAfter, pairingWindow)
		}
	})

	t.Run("the refusal carries what remains of the window", func(t *testing.T) {
		t.Parallel()

		// This is what the Retry-After header carries, and a client told to back
		// off without being told for how long backs off by guessing. The elapsed
		// instants below are the ones where an off-by-one in the subtraction would
		// hide: the moment the window opened, and its very last nanosecond.
		tests := []struct {
			name    string
			elapsed time.Duration
			want    time.Duration
		}{
			{
				name:    "refused in the same instant the window opened",
				elapsed: 0,
				want:    pairingWindow,
			},
			{
				name:    "refused halfway through",
				elapsed: pairingWindow / 2,
				want:    pairingWindow / 2,
			},
			{
				name:    "refused on the window's last nanosecond",
				elapsed: pairingWindow - time.Nanosecond,
				want:    time.Nanosecond,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the exact retryAfter reserve returns.
				t.Parallel()

				l, clock := newTestLimiter()
				exhaust(t, l, "10.0.0.8")
				clock.advance(tc.elapsed)

				if got := l.reserve("10.0.0.8"); got != tc.want {
					t.Errorf("reserve() %s into the window = %s, want %s — the caller is told to "+
						"wait for what is left of it, not for a whole fresh one",
						tc.elapsed, got, tc.want)
				}
			})
		}
	})

	t.Run("the window reopens on its boundary and not before", func(t *testing.T) {
		// Attributes checked: the retryAfter one nanosecond before the window
		// closes, at exactly the window, and past it, and the budget carried into
		// the next window.
		t.Parallel()

		// A limit that never reopened would end pairing for that address for good,
		// and one that reopened early would be a limit an attacker could step
		// around by waiting slightly less than they were told to.
		l, clock := newTestLimiter()
		exhaust(t, l, "10.0.0.9")

		clock.advance(pairingWindow - time.Nanosecond)
		if got := l.reserve("10.0.0.9"); got != time.Nanosecond {
			t.Errorf("reserve() one nanosecond before the window closes = %s, want %s — the "+
				"comparison is on the elapsed span reaching the window, not passing it",
				got, time.Nanosecond)
		}

		clock.advance(time.Nanosecond)
		if got := l.reserve("10.0.0.9"); got != 0 {
			t.Fatalf("reserve() at exactly one window = %s, want it admitted", got)
		}

		// The admitted request above opened the new window and counts as its
		// first, so the rest of the burst has to fit inside it and the one after
		// must not.
		for i := 1; i < pairingBurst; i++ {
			if got := l.reserve("10.0.0.9"); got != 0 {
				t.Fatalf("request %d of the new window = %s, want it admitted — the request that "+
					"opened the window counts as one of its own", i+1, got)
			}
		}
		if got := l.reserve("10.0.0.9"); got != pairingWindow {
			t.Errorf("request %d of the new window = %s, want %s", pairingBurst+1, got, pairingWindow)
		}
	})

	t.Run("each address has its own budget", func(t *testing.T) {
		// Attributes checked: the retryAfter for a second address once the first is
		// exhausted, and the first address's retryAfter afterwards.
		t.Parallel()

		// A limit shared across addresses would let one busy device stop the rest
		// of the household pairing anything, which is the failure mode a limit is
		// not supposed to introduce.
		l, _ := newTestLimiter()
		exhaust(t, l, "10.0.0.10")

		if got := l.reserve("10.0.0.11"); got != 0 {
			t.Errorf("a second address = %s, want it admitted — one address exhausting its "+
				"budget must not close pairing for the rest of the house", got)
		}
		if got := l.reserve("10.0.0.10"); got != pairingWindow {
			t.Errorf("the exhausted address = %s, want %s — a second address's request must not "+
				"reopen the first's window", got, pairingWindow)
		}
	})

	t.Run("a sustained flood at the ceiling evicts the oldest bucket and nothing else", func(t *testing.T) {
		// Attributes checked: len(limiter.buckets) at the ceiling and after the
		// request past it, which key is missing from the table afterwards, that
		// the key that tripped the ceiling is in it, and the exact retryAfter for
		// an address that had exhausted its budget before the eviction.
		t.Parallel()

		// The map is keyed by something a caller chooses: on a LAN one machine can
		// help itself to as many source addresses as it likes, and a limiter that
		// grew a bucket for each would be a way to exhaust a Pi's memory through
		// the very endpoint that is meant to protect it.
		//
		// Dropping the whole table was the first answer and it was the wrong one:
		// a caller who could force the ceiling forced a fresh window on every
		// other address in the house at the same time, which is a thousand
		// addresses' worth of budget handed back at the moment somebody is
		// deliberately flooding.
		//
		// This is the fallback half of what replaced it. Every bucket in the
		// table below is still inside its own window, so the reclaim of elapsed
		// windows finds nothing to take and the ceiling comes down to a single
		// eviction. That is the sustained flood: a thousand addresses arriving
		// faster than any of their windows can run out.
		//
		// Every bucket opens on its own instant, one nanosecond apart, so "the
		// oldest" is a single unambiguous key rather than whichever of several
		// ties the map's iteration order reached first.
		l, clock := newTestLimiter()
		openedAt := clock.at

		// Opened first and never touched again, so it is the eviction's victim.
		const oldest = "10.0.0.11"
		if got := l.reserve(oldest); got != 0 {
			t.Fatalf("the first address = %s, want it admitted", got)
		}

		// Opened second and spent right down to its limit. It is what says the
		// eviction left the other windows alone: under a table-wide drop this
		// address would be admitted again, and here it must still be refused for
		// exactly what remains of the window it opened.
		clock.advance(time.Nanosecond)
		exhaustedOpenedAt := clock.at
		const exhausted = "10.0.0.12"
		exhaust(t, l, exhausted)
		if got := l.reserve(exhausted); got != pairingWindow {
			t.Fatalf("the address is not exhausted before the ceiling is approached: reserve() = %s", got)
		}

		// Two buckets are already taken by the addresses above, so the ceiling is
		// reached two addresses earlier than the capacity.
		for i := len(l.buckets); i < limiterCapacity; i++ {
			clock.advance(time.Nanosecond)
			if got := l.reserve("172.16.0." + strconv.Itoa(i)); got != 0 {
				t.Fatalf("filling the table: address %d = %s, want it admitted", i, got)
			}
		}
		if got := len(l.buckets); got != limiterCapacity {
			t.Fatalf("the table holds %d addresses, want exactly the capacity %d before the "+
				"request that trips it", got, limiterCapacity)
		}

		// The request that finds the table full.
		clock.advance(time.Nanosecond)
		const tripped = "192.168.9.9"
		if got := l.reserve(tripped); got != 0 {
			t.Fatalf("the address past the ceiling = %s, want it admitted", got)
		}

		// The precondition the whole scenario rests on, asserted rather than
		// assumed: the oldest bucket in the table opened less than a window ago,
		// so not one entry was reclaimable and the single eviction below is the
		// fallback path rather than a sweep that happened to take one row.
		if elapsed := clock.at.Sub(openedAt); elapsed >= pairingWindow {
			t.Fatalf("filling the table took %s, which is a whole window (%s) or more: the "+
				"oldest buckets expired on their own, so this scenario would be asserting the "+
				"reclaim of elapsed windows rather than the fallback it is about",
				elapsed, pairingWindow)
		}

		if got := len(l.buckets); got != limiterCapacity {
			t.Errorf("the table holds %d addresses after the ceiling was reached, want the "+
				"capacity %d — with nothing stale to reclaim, one bucket goes and one arrives, "+
				"so the map is bounded without anybody else's window being spent for them",
				got, limiterCapacity)
		}
		if _, tracked := l.buckets[oldest]; tracked {
			t.Errorf("%s is still tracked after the ceiling was reached, want it evicted — it "+
				"opened its window before every other bucket in the table", oldest)
		}
		if _, tracked := l.buckets[tripped]; !tracked {
			t.Errorf("%s is not tracked after the request that tripped the ceiling, want it in "+
				"the table — a request admitted without a bucket is one the next window cannot "+
				"count", tripped)
		}

		// The property the whole rewrite is for. Its window is still the one it
		// opened, to the nanosecond, which says the eviction touched neither its
		// startedAt nor its count.
		want := pairingWindow - clock.at.Sub(exhaustedOpenedAt)
		if got := l.reserve(exhausted); got != want {
			t.Errorf("the address that had exhausted its budget = %s, want %s — an eviction "+
				"elsewhere in the table must not reopen a window somebody else already spent, "+
				"which is exactly what dropping the whole table used to do", got, want)
		}
	})

	t.Run("the ceiling reclaims every window that has already run out, and only those", func(t *testing.T) {
		// Attributes checked: len(limiter.buckets) after the request that trips
		// the ceiling and after the one behind it, which of the stale and live
		// keys are tracked at each point, and the exact retryAfter for a live
		// address that had exhausted its budget.
		t.Parallel()

		// A bucket whose window has run out is dead weight: the next request from
		// that address opens a fresh window regardless, so keeping it costs
		// memory and buys nothing. Reclaiming all of them at the ceiling is what
		// stops the next several requests each paying for a scan of their own,
		// and the bound it must respect is that a live window is never one of
		// them — reclaiming one would hand a flooder back the budget it had
		// already spent.
		//
		// The table is built in two halves so both halves of that claim are
		// observable at once: a few keys opened a whole window ago, and the rest
		// opened just now.
		l, clock := newTestLimiter()

		const staleCount = 3
		staleKeys := make([]string, staleCount)
		for i := range staleKeys {
			staleKeys[i] = "10.1.0." + strconv.Itoa(i)
			clock.advance(time.Nanosecond)
			if got := l.reserve(staleKeys[i]); got != 0 {
				t.Fatalf("the stale address %d = %s, want it admitted", i, got)
			}
		}

		// Past every window opened above, so those buckets are reclaimable and
		// everything opened from here on is not.
		clock.advance(pairingWindow)

		// A live address that has spent its whole budget. It is the one the
		// reclaim must not touch: reopening it would give a caller that had been
		// refused a fresh twenty attempts at a pairing code.
		exhaustedOpenedAt := clock.at
		const exhausted = "10.1.1.1"
		exhaust(t, l, exhausted)
		if got := l.reserve(exhausted); got != pairingWindow {
			t.Fatalf("the live address is not exhausted before the ceiling is approached: "+
				"reserve() = %s", got)
		}

		for i := len(l.buckets); i < limiterCapacity; i++ {
			clock.advance(time.Nanosecond)
			if got := l.reserve("172.19.0." + strconv.Itoa(i)); got != 0 {
				t.Fatalf("filling the table: address %d = %s, want it admitted", i, got)
			}
		}
		if got := len(l.buckets); got != limiterCapacity {
			t.Fatalf("the table holds %d addresses, want exactly the capacity %d before the "+
				"request that trips it", got, limiterCapacity)
		}

		clock.advance(time.Nanosecond)
		const tripped = "192.168.9.9"
		if got := l.reserve(tripped); got != 0 {
			t.Fatalf("the address past the ceiling = %s, want it admitted", got)
		}

		// All three stale buckets and no others, which is the difference between
		// a reclaim and an eviction: evicting the single oldest would leave the
		// table at the capacity with two stale buckets still in it.
		if got, want := len(l.buckets), limiterCapacity-staleCount+1; got != want {
			t.Errorf("the table holds %d addresses after the ceiling was reached, want %d — "+
				"every one of the %d elapsed windows is reclaimed and the arriving address takes "+
				"one slot back, so a table still at the capacity means only the oldest went",
				got, want, staleCount)
		}
		for i, key := range staleKeys {
			if _, tracked := l.buckets[key]; tracked {
				t.Errorf("stale address %d (%s) is still tracked, want it reclaimed — its window "+
					"ran out a whole %s ago and the next request from it opens a fresh one "+
					"regardless", i, key, pairingWindow)
			}
		}
		if _, tracked := l.buckets[tripped]; !tracked {
			t.Errorf("%s is not tracked after the request that tripped the ceiling, want it in "+
				"the table", tripped)
		}

		// The bound on the reclaim. Its window is still the one it opened, to the
		// nanosecond, so neither its startedAt nor its count was touched.
		want := pairingWindow - clock.at.Sub(exhaustedOpenedAt)
		if want <= 0 {
			t.Fatalf("filling the table advanced the clock past a whole window, so %s expired "+
				"on its own and would be reclaimable rather than protected", exhausted)
		}
		if got := l.reserve(exhausted); got != want {
			t.Errorf("the live address that had exhausted its budget = %s, want %s — a reclaim "+
				"that reached a window still running hands a refused caller its whole burst back",
				got, want)
		}

		// The room the reclaim bought, which is the point of sweeping rather than
		// taking one: the next new address arrives without anybody being evicted
		// for it.
		before := len(l.buckets)
		if got := l.reserve("192.168.9.10"); got != 0 {
			t.Fatalf("the address behind the one that tripped the ceiling = %s, want it "+
				"admitted", got)
		}
		if got, want := len(l.buckets), before+1; got != want {
			t.Errorf("the table holds %d addresses after the next new address, want %d — the "+
				"reclaim left the table below the capacity, so this request had no ceiling to "+
				"trip and nothing to evict", got, want)
		}
	})

	t.Run("a window reopening at the ceiling evicts nobody", func(t *testing.T) {
		// Attributes checked: the retryAfter for a tracked address whose window
		// has expired, len(limiter.buckets) afterwards, and that the oldest
		// bucket is still tracked.
		t.Parallel()

		// A key already in the map replaces its own entry when its window
		// reopens, so it cannot grow the table and has no business making room it
		// does not need. The gate matters more since the reclaim went in, not
		// less: without it every reopening at a full table would sweep the whole
		// stale half of the map, so the very act of a household device polling
		// again would throw away a thousand buckets — the table-wide drop this
		// design replaced, arriving through a different door.
		l, clock := newTestLimiter()

		const oldest = "10.0.0.21"
		if got := l.reserve(oldest); got != 0 {
			t.Fatalf("the first address = %s, want it admitted", got)
		}

		clock.advance(time.Nanosecond)
		const reopening = "10.0.0.22"
		if got := l.reserve(reopening); got != 0 {
			t.Fatalf("the reopening address's first request = %s, want it admitted", got)
		}

		for i := len(l.buckets); i < limiterCapacity; i++ {
			clock.advance(time.Nanosecond)
			if got := l.reserve("172.17.0." + strconv.Itoa(i)); got != 0 {
				t.Fatalf("filling the table: address %d = %s, want it admitted", i, got)
			}
		}
		if got := len(l.buckets); got != limiterCapacity {
			t.Fatalf("the table holds %d addresses, want exactly the capacity %d", got, limiterCapacity)
		}

		// Past every window in the table, so the request below is a reopening
		// rather than a first sighting — and so every other bucket is now
		// reclaimable, which is what makes the assertions below discriminating.
		clock.advance(pairingWindow)
		if got := l.reserve(reopening); got != 0 {
			t.Fatalf("the reopening address = %s, want it admitted — its window has run out", got)
		}

		if got := len(l.buckets); got != limiterCapacity {
			t.Errorf("the table holds %d addresses after a tracked address reopened its window, "+
				"want the capacity %d — the address was already counted, so nothing had to be "+
				"made room for and nothing may be swept up on its behalf", got, limiterCapacity)
		}
		if _, tracked := l.buckets[oldest]; !tracked {
			t.Errorf("%s was dropped when %s reopened its own window, want it still tracked — a "+
				"reclaim that fires without the table growing spends other addresses' entries "+
				"on every poll an honest device makes", oldest, reopening)
		}
	})

	t.Run("the limit counts a host rather than a connection", func(t *testing.T) {
		t.Parallel()

		// The port is dropped because a caller gets a new one per connection, and
		// counting those would be counting nothing at all. There is no
		// X-Forwarded-For here on purpose: the server is reached directly on the
		// LAN, so a forwarded-for header is something a caller writes rather than
		// something a proxy vouches for.
		tests := []struct {
			name       string
			remoteAddr string
			want       string
		}{
			{
				name:       "an address and its ephemeral port",
				remoteAddr: "192.168.1.44:51234",
				want:       "192.168.1.44",
			},
			{
				name:       "the same host on a second connection is the same key",
				remoteAddr: "192.168.1.44:51235",
				want:       "192.168.1.44",
			},
			{
				name:       "a bracketed IPv6 address keeps its host and loses its port",
				remoteAddr: "[fe80::1cb2:4ff:fe12:3456]:51234",
				want:       "fe80::1cb2:4ff:fe12:3456",
			},
			{
				// A limit still applies where the split fails, rather than every
				// such caller sharing one empty key or none at all.
				name:       "a host with no port is used as it stands",
				remoteAddr: "192.168.1.44",
				want:       "192.168.1.44",
			},
			{
				name:       "a Unix socket path, which carries no port to drop",
				remoteAddr: "@",
				want:       "@",
			},
			{
				// net/http never produces this from a real connection, but if it
				// ever did, storage.PairingRepo.Open and Claim both refuse an empty
				// address rather than letting it become a pairing wildcard — see
				// 0005's migration comment.
				name:       "no remote address at all",
				remoteAddr: "",
				want:       "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the string clientAddr returns.
				t.Parallel()

				r := &http.Request{RemoteAddr: tc.remoteAddr}
				if got := clientAddr(r); got != tc.want {
					t.Errorf("clientAddr(%q) = %q, want %q", tc.remoteAddr, got, tc.want)
				}
			})
		}
	})

	t.Run("an IPv4 peer on a dual-stack listener is a dotted quad", func(t *testing.T) {
		// Attributes checked: the string clientAddr returns inside a handler served
		// from a [::] listener, for a request dialled to 127.0.0.1.
		t.Parallel()

		// ADR 0027 keeps binding a pairing claim to the literal address clientAddr
		// derives, and declines to unmap IPv4-mapped IPv6 addresses in it, on the
		// strength of this fact: net/http already reports an IPv4 peer on a
		// dual-stack listener as 127.0.0.1, never ::ffff:127.0.0.1. Were that to
		// change, a device that started pairing over one family and claimed over
		// the other would stop matching, and the ADR's reasoning would need
		// revisiting.
		listener, err := net.Listen("tcp", "[::]:0")
		if err != nil {
			t.Skipf("no IPv6 listener on this host, so no dual-stack socket to test: %v", err)
		}

		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, clientAddr(r))
		}))
		_ = srv.Listener.Close()
		srv.Listener = listener
		srv.Start()
		t.Cleanup(srv.Close)

		port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
		target := net.JoinHostPort("127.0.0.1", port)

		// A host whose [::] socket is IPv6-only refuses this dial; that host has no
		// dual-stack listener to characterise, which is a skip and not a failure.
		probe, err := net.Dial("tcp4", target)
		if err != nil {
			t.Skipf("the [::] listener does not accept IPv4 on this host: %v", err)
		}
		_ = probe.Close()

		resp, err := srv.Client().Get("http://" + target + "/")
		if err != nil {
			t.Fatalf("GET over IPv4 to the dual-stack listener: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("reading the handler's answer: %v", err)
		}
		if got, want := string(body), "127.0.0.1"; got != want {
			t.Errorf("clientAddr for an IPv4 peer on a [::] listener = %q, want %q — an "+
				"IPv4-mapped form here would split one device into two pairing addresses "+
				"(ADR 0027)", got, want)
		}
	})

	t.Run("concurrent callers cannot exceed the burst between them", func(t *testing.T) {
		// Attributes checked: the number of admissions across parallel goroutines,
		// and the number of buckets left behind.
		t.Parallel()

		// The limiter is documented as safe for concurrent use, and it has to be:
		// net/http runs a handler per goroutine, so the burst is contended by
		// construction. Run under -race, this is also what says the mutex covers
		// the read as well as the write.
		l, _ := newTestLimiter()

		const callers = 8
		const each = 10
		var (
			mu       sync.Mutex
			admitted int
			wg       sync.WaitGroup
		)
		for range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range each {
					if l.reserve("10.0.0.13") == 0 {
						mu.Lock()
						admitted++
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()

		if admitted != pairingBurst {
			t.Errorf("%d of %d concurrent requests were admitted, want exactly %d — a lost "+
				"update under contention is a bound that does not bind",
				admitted, callers*each, pairingBurst)
		}
		if got := len(l.buckets); got != 1 {
			t.Errorf("the table holds %d addresses, want 1 — every caller used one address", got)
		}
	})
}

// TestForwardedClient checks which address a request is attributed to once a
// reverse proxy may sit in front of the server (issue #85): scenario 9 in the
// file header.
//
// In-package because forwardedClient is the pure rule clientAddr applies, and
// its edges — a /23's first and last address, an IPv4-mapped literal, a
// header split over several lines — are cheaper and clearer as rows here than
// as a pairing run each over HTTP. pairing_test.go drives the same rule
// through the handlers.
func TestForwardedClient(t *testing.T) {
	t.Parallel()

	// The add-on's own supervisor network, which is where a Home Assistant
	// ingress proxy reaches the server from, plus a ULA range so IPv6 has a
	// trusted proxy too.
	trusted := []netip.Prefix{
		netip.MustParsePrefix("172.30.32.0/23"),
		netip.MustParsePrefix("fd00::/8"),
	}
	// proxy is a peer inside the trusted /23.
	const proxy = "172.30.32.1"

	// haProxy is the add-on's default trustedProxies since issue #765: the
	// Supervisor's ingress proxy alone.
	haProxy := []netip.Prefix{netip.MustParsePrefix("172.30.32.2/32")}
	// haHop is the add-on's default trustedHops: the Docker bridge gateway,
	// which a published-port caller also arrives from, so it is skipped in the
	// header but never believed as the peer.
	haHop := []netip.Prefix{netip.MustParsePrefix("172.30.32.1/32")}

	tests := []struct {
		name string
		// peer is RemoteAddr's host, as clientAddr has always derived it.
		peer string
		// xff are the X-Forwarded-For header lines, as r.Header.Values returns
		// them.
		xff     []string
		trusted []netip.Prefix
		// hops are the prefixes skipped as a hop in the header without being
		// trusted as the peer (issue #765); nil in every row that predates them.
		hops []netip.Prefix
		want string
	}{
		{
			// Today's behaviour, and the default: with nothing configured the
			// header is something any LAN caller can write.
			name:    "with no proxy trusted the header is ignored",
			peer:    "192.168.1.44",
			xff:     []string{"203.0.113.7"},
			trusted: nil,
			want:    "192.168.1.44",
		},
		{
			name:    "an empty trusted list is the same as none",
			peer:    proxy,
			xff:     []string{"203.0.113.7"},
			trusted: []netip.Prefix{},
			want:    proxy,
		},
		{
			name:    "a trusted proxy's one forwarded client is the client",
			peer:    proxy,
			xff:     []string{"203.0.113.7"},
			trusted: trusted,
			want:    "203.0.113.7",
		},
		{
			// The leftmost entry is whatever the caller sent the proxy; only the
			// entry the proxy appended is vouched for.
			name:    "an entry the caller prepended is not believed",
			peer:    proxy,
			xff:     []string{"198.51.100.1, 198.51.100.9"},
			trusted: trusted,
			want:    "198.51.100.9",
		},
		{
			name:    "a chain of trusted proxies is skipped to the client behind it",
			peer:    proxy,
			xff:     []string{"192.0.2.50, 172.30.32.1"},
			trusted: trusted,
			want:    "192.0.2.50",
		},
		{
			// The last address of the /23: an off-by-one in the containment test
			// would take the proxy for the client.
			name:    "the last address of a trusted prefix is still a proxy",
			peer:    proxy,
			xff:     []string{"192.0.2.50, 172.30.33.255"},
			trusted: trusted,
			want:    "192.0.2.50",
		},
		{
			// The first address past the /23 is somebody else.
			name:    "the first address past a trusted prefix is a client",
			peer:    proxy,
			xff:     []string{"192.0.2.50, 172.30.34.0"},
			trusted: trusted,
			want:    "172.30.34.0",
		},
		{
			// net/http keeps repeated header lines apart; a proxy appending a
			// line of its own rather than extending the last one is still one
			// list, read in order, so the last line's rightmost entry comes first.
			name:    "several header lines are one list, the last line's rightmost entry first",
			peer:    proxy,
			xff:     []string{"198.51.100.1", "198.51.100.9, 172.30.32.1"},
			trusted: trusted,
			want:    "198.51.100.9",
		},
		{
			name:    "the walk carries on into an earlier header line",
			peer:    proxy,
			xff:     []string{"198.51.100.1", "172.30.32.1"},
			trusted: trusted,
			want:    "198.51.100.1",
		},
		{
			name:    "a trusted peer with no header is the peer",
			peer:    proxy,
			xff:     nil,
			trusted: trusted,
			want:    proxy,
		},
		{
			name:    "a trusted peer with an empty header is the peer",
			peer:    proxy,
			xff:     []string{""},
			trusted: trusted,
			want:    proxy,
		},
		{
			// Nothing names a client, so attributing the request to one of the
			// proxies is as specific as the server can honestly be.
			name:    "every entry trusted leaves the peer",
			peer:    proxy,
			xff:     []string{"172.30.32.5, 172.30.33.1"},
			trusted: trusted,
			want:    proxy,
		},
		{
			// The entry that would be chosen is unusable, so the server falls
			// back rather than reaching further left into what the caller wrote.
			name:    "a rightmost untrusted entry that is not an IP leaves the peer",
			peer:    proxy,
			xff:     []string{"203.0.113.7, garbage"},
			trusted: trusted,
			want:    proxy,
		},
		{
			name:    "an entry carrying a port is not an IP and leaves the peer",
			peer:    proxy,
			xff:     []string{"203.0.113.7:4711"},
			trusted: trusted,
			want:    proxy,
		},
		{
			// The walk stops at the first untrusted entry, so what lies to its
			// left is never parsed.
			name:    "garbage left of the chosen entry is never read",
			peer:    proxy,
			xff:     []string{"garbage, 203.0.113.7"},
			trusted: trusted,
			want:    "203.0.113.7",
		},
		{
			name:    "whitespace around entries is trimmed",
			peer:    proxy,
			xff:     []string{"  203.0.113.7  ,   172.30.32.1  "},
			trusted: trusted,
			want:    "203.0.113.7",
		},
		{
			// ADR 0027: the literal is the key, with no unmapping, the same as
			// clientAddr does for RemoteAddr.
			name:    "an IPv4-mapped entry is returned as written",
			peer:    proxy,
			xff:     []string{"::ffff:203.0.113.7"},
			trusted: trusted,
			want:    "::ffff:203.0.113.7",
		},
		{
			// A dual-stack listener can report an IPv4 proxy in its mapped
			// form; trust is decided on the unmapped address, so the proxy is
			// still the proxy. A /32 rather than the /23 so the row fails if
			// the mapped peer were matched any other way.
			name:    "an IPv4-mapped peer of a trusted IPv4 proxy is trusted",
			peer:    "::ffff:172.30.32.2",
			xff:     []string{"203.0.113.7"},
			trusted: []netip.Prefix{netip.MustParsePrefix("172.30.32.2/32")},
			want:    "203.0.113.7",
		},
		{
			name:    "an IPv4-mapped hop of a trusted IPv4 proxy is skipped",
			peer:    "172.30.32.2",
			xff:     []string{"203.0.113.7, ::ffff:172.30.32.1"},
			trusted: []netip.Prefix{netip.MustParsePrefix("172.30.32.1/32"), netip.MustParsePrefix("172.30.32.2/32")},
			want:    "203.0.113.7",
		},
		{
			// The empty entry after the comma is the deciding one, and it is
			// not an address; the client to its left is not reached for.
			name:    "a trailing comma leaves the peer",
			peer:    proxy,
			xff:     []string{"203.0.113.7,"},
			trusted: trusted,
			want:    proxy,
		},
		{
			// The trusted hop is skipped and the empty entry left of it decides.
			name:    "a leading comma before a trusted hop leaves the peer",
			peer:    proxy,
			xff:     []string{",172.30.32.1"},
			trusted: trusted,
			want:    proxy,
		},
		{
			name:    "an IPv6 proxy forwards an IPv6 client",
			peer:    "fd00::1",
			xff:     []string{"2001:db8::7, fd00::2"},
			trusted: trusted,
			want:    "2001:db8::7",
		},
		{
			// The spoof the feature must not open: a LAN caller connecting
			// directly and naming somebody else.
			name:    "a peer outside every trusted prefix is the peer, header or not",
			peer:    "192.168.1.66",
			xff:     []string{"203.0.113.7"},
			trusted: trusted,
			want:    "192.168.1.66",
		},
		{
			name:    "a peer just past a trusted prefix is not a proxy",
			peer:    "172.30.34.1",
			xff:     []string{"203.0.113.7"},
			trusted: trusted,
			want:    "172.30.34.1",
		},
		{
			name:    "an untrusted IPv6 peer is the peer",
			peer:    "2001:db8::66",
			xff:     []string{"203.0.113.7"},
			trusted: trusted,
			want:    "2001:db8::66",
		},
		{
			// A Unix socket's RemoteAddr, which clientAddr passes through as it
			// stands, is no address and so no trusted proxy.
			name:    "a peer that is not an address is never a proxy",
			peer:    "@",
			xff:     []string{"203.0.113.7"},
			trusted: trusted,
			want:    "@",
		},
		{
			// Issue #765, the add-on's split: the supervisor's ingress proxy at
			// .2 is trusted, the Docker bridge gateway at .1 is only a hop. A
			// caller reaching the published port arrives from .1 and must not
			// be able to name anybody else.
			name:    "a peer that is only a hop is the peer, header or not",
			peer:    "172.30.32.1",
			xff:     []string{"203.0.113.7"},
			trusted: haProxy,
			hops:    haHop,
			want:    "172.30.32.1",
		},
		{
			name:    "a hop the trusted proxy appended is skipped to the client",
			peer:    "172.30.32.2",
			xff:     []string{"203.0.113.7, 172.30.32.1"},
			trusted: haProxy,
			hops:    haHop,
			want:    "203.0.113.7",
		},
		{
			name:    "a header naming only a hop leaves the trusted peer",
			peer:    "172.30.32.2",
			xff:     []string{"172.30.32.1"},
			trusted: haProxy,
			hops:    haHop,
			want:    "172.30.32.2",
		},
		{
			// The hop list does not make a mapped peer trusted either: being
			// skipped in the header is the only thing a hop earns.
			name:    "an IPv4-mapped peer that is only a hop is the peer",
			peer:    "::ffff:172.30.32.1",
			xff:     []string{"203.0.113.7"},
			trusted: haProxy,
			hops:    haHop,
			want:    "::ffff:172.30.32.1",
		},
		{
			name:    "hops with no proxy trusted leave the header ignored",
			peer:    "172.30.32.1",
			xff:     []string{"203.0.113.7"},
			trusted: nil,
			hops:    haHop,
			want:    "172.30.32.1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the string forwardedClient returns.
			t.Parallel()

			if got := forwardedClient(tc.peer, tc.xff, tc.trusted, tc.hops); got != tc.want {
				t.Errorf("forwardedClient(%q, %q, %v, %v) = %q, want %q",
					tc.peer, tc.xff, tc.trusted, tc.hops, got, tc.want)
			}
		})
	}
}
