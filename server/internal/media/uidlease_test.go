// Tests for uidPool (#1156): the process-wide lease pool that hands each
// concurrent child its own uid out of the range an Identity names.
//
// An Identity with UIDCount 0 or 1 is the single uid every child shares, as
// before #1156. One with UIDCount N > 1 names the range [UID, UID+N-1], and a
// lease takes one uid of it for as long as its child runs, so no two children
// running at once can signal or ptrace each other. Nothing calls the pool yet.
//
// Package media, not media_test: uidPool, newUIDPool and childUIDs are
// unexported. Every scenario builds its own pool with newUIDPool so none of
// them shares state with the process-wide childUIDs or with each other.
//
// Scenarios:
//  1. a nil runAs leases nothing — checks: the leased identity (nil), the
//     error (nil) and that release is non-nil and callable twice
//  2. a single-uid identity is shared, never waited for — checks, for
//     UIDCount 0 and 1 with many leases outstanding and none released: each
//     error (nil, under a deadline a wait would hit), each leased UID, GID and
//     UIDCount (runAs's UID and GID, count 1), and that the leased pointer is
//     not runAs itself
//  3. leases of a range take the lowest free uid first — checks: the leased
//     UID of three leases in sequence (UID, UID+1, UID+2), each GID
//     (unchanged) and UIDCount (1), and the UID of a lease taken after the
//     middle one is released (UID+1)
//  4. a lease on an exhausted range waits for a release — checks: that no
//     result arrives within 100 ms, then, after one release, the result's
//     error (nil) and UID (the freed one)
//  5. a lease on an exhausted range gives up when its context ends — checks,
//     for a cancel during the wait and for a deadline passing: the error
//     (errors.Is the context's error), the leased identity (nil), that release
//     is non-nil and callable, that it returned within a second, and that a
//     uid released afterwards goes to the next lease rather than to the
//     abandoned one
//  6. release is idempotent — checks: after a uid is released, re-leased by
//     another holder and released a second time by its first holder, that a
//     further lease on the full range still times out with
//     context.DeadlineExceeded
//  7. a range at the top of uint32 does not overflow — checks: the UIDs of
//     four leases of UID 4294967291, UIDCount 4 (4294967291..4294967294) and
//     that a fifth times out with context.DeadlineExceeded
//  8. concurrent holders never share a uid — checks: across 32 goroutines
//     leasing, holding and releasing on a pool of 4, that no uid is held by
//     two goroutines at once, that every leased UID lies in the range, and
//     that every lease succeeds
//  9. the process-wide pool exists — checks: childUIDs is non-nil
//
// Scenarios 10 to 12 are the pool's beforeRelease hook (#1112), which the
// process-wide pool on linux sets to killUIDLeftovers, so whatever a run left
// under its uid is killed before another run can lease that uid. Each sets the
// hook on a pool of its own built with newUIDPool.
//
//  10. a range lease's release calls the hook before the uid is free — a range
//     of two, both leased, the hook blocked on a channel while the first is
//     released. checks: the hook's calls (exactly one, with the leased UID and
//     the range's GID), that a lease of the full range still times out with
//     context.DeadlineExceeded while the hook has not returned, that release
//     has not returned either, and, once the hook returns, that release
//     returns and the next lease gets the freed UID
//  11. a second release does not call the hook again — checks: the hook's
//     call count after two calls of the same release (1)
//  12. leases with nothing to free never call the hook — a nil runAs and
//     UIDCount 0 and 1, each released twice. checks: the hook's call count (0)
//
// Scenarios 13 to 17 are what a failing hook does (#1168): the hook reports
// whether it cleaned the uid, a failure is retried, and a uid whose helper
// keeps failing is quarantined, so a leftover that defeats the helper never
// meets a later run. Each uses a hookRecorder whose ok decides every call.
//
//  13. a failing hook is retried up to maxReleaseAttempts runs — 0, 1 and 2
//     failures then a success. checks: the hook's call count (failures + 1) and
//     that the released uid is leasable again
//  14. a hook that fails maxReleaseAttempts times quarantines the uid — a range
//     of two, both leased, the first released, the hook always failing, the
//     fake clock then moved past quarantineRetryInterval. checks: the hook's
//     call count (maxReleaseAttempts), onQuarantine's calls (the uid once), and
//     that a lease, the other uid being held, times out with
//     context.DeadlineExceeded after exactly one more hook run (its retry of
//     the quarantined uid, which fails)
//  15. a lease with a free uid runs no helper — a range of three, the first
//     uid quarantined, the second released cleanly, the fake clock past the
//     interval so the quarantined uid is due. checks: the leased UID (the
//     second) and the hook's call count (no retry)
//  16. recovery — a range of two, the first uid quarantined, the helper then
//     succeeding, the fake clock past the interval. checks: that the next lease
//     returns the quarantined UID after one retry, and that releasing it runs
//     the hook once more
//  17. every uid quarantined fails fast — both uids quarantined, the helper
//     still failing, the fake clock past the interval. checks: the error
//     (errors.Is ErrUIDRangeQuarantined), a nil identity, a callable release,
//     that it returned within a second, and the hook's call count (each
//     release's attempts plus one retry per uid)
//
// Scenarios 14 to 17 move a fake clock past quarantineRetryInterval before
// the lease that retries (#1206): a uid quarantined a moment ago is not due,
// so without the move no retry would run and the scenario would not reach the
// path it names.
//
// Scenarios 18 to 23 bound those retries (#1206): a retry runs the helper under
// the lease caller's ctx and stops with it, and each quarantined uid is retried
// at most once per quarantineRetryInterval of the pool's now, which every one
// of them replaces with a fakeClock. Each quarantines uids by releasing them
// through a failing hook.
//
//  18. a done ctx retries nothing — rows: cancelled with the first uid
//     quarantined and the second held, deadline passed with the same, and
//     cancelled with both quarantined; every quarantined uid due. checks: the
//     error (errors.Is the ctx's error), a nil identity, a callable release,
//     the hook's call count during the lease (0) and the quarantined uids
//     (unchanged)
//  19. a deadline passing while a retry's helper runs ends the lease — rows:
//     the second uid held, and both quarantined; a hook that, on a retry,
//     waits for its ctx or for 2 s. checks: the error
//     (context.DeadlineExceeded), a nil identity, that it returned within a
//     second (not one helper time per uid), the retries run (1) and that the
//     retry's ctx was done when the hook returned
//  20. with every uid quarantined, the rate limit decides whether lease runs a
//     helper at all — rows: no time passed, just inside the interval, past it.
//     checks: the error (errors.Is ErrUIDRangeQuarantined), a nil identity, a
//     callable release, that it returned within a second, the uids retried
//     (none, none, each once lowest first), the quarantined uids (unchanged)
//     and onQuarantine's calls (the two releases only)
//  21. the rate limit is per uid — the first uid quarantined, then the second
//     20 s later, then four leases in a row. checks, per lease: the error
//     (errors.Is ErrUIDRangeQuarantined) and the uids retried: the first alone
//     when only it is due, the second alone once a retry has re-armed the
//     first, none when neither is due, both once both are
//  22. a retry's outcome — a successful retry: the leased UID (the quarantined
//     one), the quarantined uids (none) and onQuarantine's calls (the release's
//     one); a failed retry, the second uid held: per lease, the error
//     (context.DeadlineExceeded), the retries run (1, then 0 right after and 0
//     just inside the interval since that retry, then 1 past it) and
//     onQuarantine's calls (still the release's one)
//  23. release runs the hook under a ctx that is not done — rows: the lease's
//     ctx still live, and ended before release; the hook always failing.
//     checks: the hook's call count (maxReleaseAttempts), each call's ctx error
//     (nil) and that the uid is quarantined
//  24. a waiting lease wakes when a quarantined uid's retry becomes due (#1228)
//     — the pool's after seam replaced by one the test fires, the fake clock
//     moved, a range of two with the first quarantined and the second held.
//     Rows: a lease waiting for a uid, then the timer fired past the interval;
//     a lease woken by a plain release with nothing quarantined. checks: the
//     wait the pool asked for (the time left until due), the leased UID (the
//     quarantined one, retried), no error, and that no timer is requested when
//     nothing is quarantined
//  25. a retry a caller cancels mid-run is rate-limited on its own (#1229) —
//     a range of two, the first quarantined, the second held, the fake clock
//     past quarantineRetryInterval, the helper blocking until its ctx ends and
//     every lease under a 50 ms deadline. checks, per lease: the error
//     (context.DeadlineExceeded) and the helper runs started so far: 1 for the
//     first lease, still 1 a second later, 2 once cancelledRetryInterval has
//     passed since the first run began (though the uid's last failed try is
//     long past: it is not held back for another quarantineRetryInterval), and
//     still 2 a second after that; and that the uid stays quarantined
//
// Out of scope:
//   - What the hook does: killuid_linux_test.go.
//   - A release whose hook panics: the hook the pool is built with logs its
//     failures and returns.
//   - How childCmd or any exec site uses a lease: nothing calls the pool yet.
//   - Fairness among several waiters: the spec promises only that a waiter
//     gets a freed uid, not which waiter gets it.
//   - A retry exactly quarantineRetryInterval after the last try: the spec says
//     only "within the interval", so the rows stay a second either side of it.
//   - That a recovered uid's rate-limit entry is dropped: nothing a lease or a
//     release returns differs whether the entry stays or goes, since the next
//     quarantine records a fresh time either way.
package media

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// leaseWait bounds a lease that is expected to succeed without blocking, or
// to time out because the range is full; short so the suite stays fast.
const leaseWait = 200 * time.Millisecond

// blockWindow is how long a lease must go unanswered before a scenario takes
// it as blocked.
const blockWindow = 100 * time.Millisecond

// leaseResult is what one call to uidPool.lease returned, carried over a
// channel from the goroutine that made it.
type leaseResult struct {
	// leased is the identity lease returned.
	leased *Identity
	// release is the release func lease returned.
	release func()
	// err is the error lease returned.
	err error
}

// mustLease leases runAs from p under a leaseWait deadline and fails the test
// unless it succeeds with a non-nil identity and release.
func mustLease(t *testing.T, p *uidPool, runAs *Identity) (*Identity, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), leaseWait)
	defer cancel()
	leased, release, err := p.lease(ctx, runAs)
	if err != nil {
		t.Fatalf("lease(%+v) error = %v, want nil", *runAs, err)
	}
	if leased == nil {
		t.Fatalf("lease(%+v) identity = nil, want one", *runAs)
	}
	if release == nil {
		t.Fatalf("lease(%+v) release = nil, want a func", *runAs)
	}
	return leased, release
}

// expectFull asserts that a lease of runAs from p times out with
// context.DeadlineExceeded, which is how a scenario proves every uid of the
// range is held.
func expectFull(t *testing.T, p *uidPool, runAs *Identity) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), blockWindow)
	defer cancel()
	leased, release, err := p.lease(ctx, runAs)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lease on a full range error = %v, want context.DeadlineExceeded", err)
	}
	if leased != nil {
		t.Errorf("lease on a full range identity = %+v, want nil", *leased)
	}
	if release == nil {
		t.Fatal("lease on a full range release = nil, want a no-op func")
	}
	release()
}

// TestUIDPoolNilRunAs is scenario 1: no identity to run as means nothing to
// lease, and a release the caller can defer unconditionally.
func TestUIDPoolNilRunAs(t *testing.T) {
	p := newUIDPool()
	leased, release, err := p.lease(t.Context(), nil)
	if err != nil {
		t.Errorf("lease(nil) error = %v, want nil", err)
	}
	if leased != nil {
		t.Errorf("lease(nil) identity = %+v, want nil", *leased)
	}
	if release == nil {
		t.Fatal("lease(nil) release = nil, want a no-op func")
	}
	release()
	release()
}

// TestUIDPoolSingleUIDShared is scenario 2: UIDCount 0 and 1 both mean the one
// uid every child shares, so a lease never waits however many are out.
func TestUIDPoolSingleUIDShared(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// count is the UIDCount of the identity leased.
		count uint32
	}{
		{name: "UIDCount 0", count: 0},
		{name: "UIDCount 1", count: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newUIDPool()
			runAs := &Identity{UID: 1500, GID: 1600, UIDCount: tt.count}
			for i := 0; i < 16; i++ {
				leased, release := mustLease(t, p, runAs)
				defer release()
				want := Identity{UID: 1500, GID: 1600, UIDCount: 1}
				if *leased != want {
					t.Errorf("lease %d identity = %+v, want %+v", i, *leased, want)
				}
				if leased == runAs {
					t.Errorf("lease %d returned runAs itself, want a copy", i)
				}
			}
			if runAs.UIDCount != tt.count {
				t.Errorf("runAs.UIDCount after leasing = %d, want %d (unchanged)", runAs.UIDCount, tt.count)
			}
		})
	}
}

// TestUIDPoolLowestFreeFirst is scenario 3: a range hands out its uids in
// order, and a released uid below the others is the next one handed out.
func TestUIDPoolLowestFreeFirst(t *testing.T) {
	p := newUIDPool()
	runAs := &Identity{UID: 2000, GID: 2100, UIDCount: 3}
	releases := make([]func(), 3)
	for i := 0; i < 3; i++ {
		leased, release := mustLease(t, p, runAs)
		releases[i] = release
		want := Identity{UID: 2000 + uint32(i), GID: 2100, UIDCount: 1}
		if *leased != want {
			t.Errorf("lease %d identity = %+v, want %+v", i, *leased, want)
		}
	}
	releases[1]()
	leased, release := mustLease(t, p, runAs)
	if leased.UID != 2001 {
		t.Errorf("lease after releasing 2001 UID = %d, want 2001", leased.UID)
	}
	release()
	releases[0]()
	releases[2]()
}

// TestUIDPoolBlocksUntilRelease is scenario 4: with every uid of the range
// held, a lease waits, and the uid a release frees is the one it gets.
func TestUIDPoolBlocksUntilRelease(t *testing.T) {
	p := newUIDPool()
	runAs := &Identity{UID: 3000, GID: 3000, UIDCount: 2}
	_, releaseFirst := mustLease(t, p, runAs)
	_, releaseSecond := mustLease(t, p, runAs)
	defer releaseSecond()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results := make(chan leaseResult, 1)
	go func() {
		leased, release, err := p.lease(ctx, runAs)
		results <- leaseResult{leased: leased, release: release, err: err}
	}()

	select {
	case r := <-results:
		t.Fatalf("lease on a full range returned (%+v, %v) without waiting for a release", r.leased, r.err)
	case <-time.After(blockWindow):
	}

	releaseFirst()
	select {
	case r := <-results:
		if r.err != nil {
			t.Fatalf("lease after a release error = %v, want nil", r.err)
		}
		if r.leased == nil || r.leased.UID != 3000 {
			t.Fatalf("lease after releasing 3000 identity = %+v, want UID 3000", r.leased)
		}
		r.release()
	case <-time.After(2 * time.Second):
		t.Fatal("lease still waiting 2s after a uid was released")
	}
}

// TestUIDPoolContextEnds is scenario 5: a waiting lease whose context ends
// gives up with the context's error and leaves no claim on the range behind.
func TestUIDPoolContextEnds(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// ctx returns the context the waiting lease runs under, derived from
		// the subtest's own, and the function that ends it early, or a no-op
		// when its deadline does.
		ctx func(parent context.Context) (context.Context, context.CancelFunc)
		// endEarly reports whether the scenario calls the cancel func while
		// the lease waits, rather than letting the deadline pass.
		endEarly bool
		// want is the error the lease must wrap.
		want error
	}{
		{
			name:     "cancelled while waiting",
			ctx:      context.WithCancel,
			endEarly: true,
			want:     context.Canceled,
		},
		{
			name: "deadline passes while waiting",
			ctx: func(parent context.Context) (context.Context, context.CancelFunc) {
				return context.WithTimeout(parent, blockWindow)
			},
			want: context.DeadlineExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newUIDPool()
			runAs := &Identity{UID: 4000, GID: 4000, UIDCount: 2}
			_, releaseFirst := mustLease(t, p, runAs)
			_, releaseSecond := mustLease(t, p, runAs)
			defer releaseSecond()

			ctx, cancel := tt.ctx(t.Context())
			defer cancel()
			results := make(chan leaseResult, 1)
			started := time.Now()
			go func() {
				leased, release, err := p.lease(ctx, runAs)
				results <- leaseResult{leased: leased, release: release, err: err}
			}()
			if tt.endEarly {
				time.Sleep(blockWindow / 2)
				cancel()
			}

			var r leaseResult
			select {
			case r = <-results:
			case <-time.After(2 * time.Second):
				t.Fatal("lease still waiting 2s after its context ended")
			}
			if elapsed := time.Since(started); elapsed > time.Second {
				t.Errorf("lease returned %v after it started, want well under a second", elapsed)
			}
			if !errors.Is(r.err, tt.want) {
				t.Errorf("lease error = %v, want errors.Is %v", r.err, tt.want)
			}
			if r.leased != nil {
				t.Errorf("lease identity = %+v, want nil", *r.leased)
			}
			if r.release == nil {
				t.Fatal("lease release = nil, want a no-op func")
			}
			r.release()

			releaseFirst()
			leased, release := mustLease(t, p, runAs)
			defer release()
			if leased.UID != 4000 {
				t.Errorf("lease after the abandoned one UID = %d, want 4000 (the freed uid)", leased.UID)
			}
		})
	}
}

// TestUIDPoolReleaseIdempotent is scenario 6: a second release by a holder
// that has already let go must not free the uid another holder now has.
func TestUIDPoolReleaseIdempotent(t *testing.T) {
	p := newUIDPool()
	runAs := &Identity{UID: 5000, GID: 5000, UIDCount: 2}
	first, releaseFirst := mustLease(t, p, runAs)
	_, releaseSecond := mustLease(t, p, runAs)
	defer releaseSecond()

	releaseFirst()
	third, releaseThird := mustLease(t, p, runAs)
	defer releaseThird()
	if third.UID != first.UID {
		t.Fatalf("lease after a release UID = %d, want the freed %d", third.UID, first.UID)
	}

	releaseFirst()
	expectFull(t, p, runAs)
}

// TestUIDPoolTopOfRange is scenario 7: a range ending one below the largest
// uint32 is handed out whole, with no wrap to uid 0.
func TestUIDPoolTopOfRange(t *testing.T) {
	p := newUIDPool()
	runAs := &Identity{UID: 4294967291, GID: 7, UIDCount: 4}
	wants := []uint32{4294967291, 4294967292, 4294967293, 4294967294}
	for i, want := range wants {
		leased, release := mustLease(t, p, runAs)
		defer release()
		if leased.UID != want {
			t.Errorf("lease %d UID = %d, want %d", i, leased.UID, want)
		}
	}
	expectFull(t, p, runAs)
}

// TestUIDPoolConcurrentHoldersDistinct is scenario 8: many goroutines leasing
// one small range at once never hold the same uid at the same time.
func TestUIDPoolConcurrentHoldersDistinct(t *testing.T) {
	p := newUIDPool()
	runAs := &Identity{UID: 6000, GID: 6000, UIDCount: 4}

	// mu guards holders.
	var mu sync.Mutex
	// holders maps each uid currently leased to the goroutine holding it.
	holders := make(map[uint32]int)

	var wg sync.WaitGroup
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			// The test's own context is still live here: wg.Wait below keeps
			// the test from returning before every goroutine has.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			leased, release, err := p.lease(ctx, runAs)
			if err != nil {
				t.Errorf("goroutine %d lease error = %v, want nil", g, err)
				return
			}
			uid := leased.UID
			if uid < 6000 || uid > 6003 {
				t.Errorf("goroutine %d leased UID %d, want one in 6000..6003", g, uid)
			}
			mu.Lock()
			if other, held := holders[uid]; held {
				t.Errorf("goroutine %d leased UID %d while goroutine %d still holds it", g, uid, other)
			}
			holders[uid] = g
			mu.Unlock()

			time.Sleep(2 * time.Millisecond)

			mu.Lock()
			delete(holders, uid)
			mu.Unlock()
			release()
		}(g)
	}
	wg.Wait()
}

// TestChildUIDsIsSet is scenario 9: the process-wide pool every exec site will
// lease from is built at package init.
func TestChildUIDsIsSet(t *testing.T) {
	if childUIDs == nil {
		t.Fatal("childUIDs = nil, want the process-wide pool")
	}
}

// hookCall is one call a pool made to its beforeRelease hook.
type hookCall struct {
	// uid is the uid the hook was called with.
	uid uint32
	// gid is the gid the hook was called with.
	gid uint32
	// ctxErr is the hook's ctx.Err() as the call began: nil for a release,
	// whose hook runs under a ctx no finished run can have ended (#1206).
	ctxErr error
}

// hookRecorder records a pool's beforeRelease calls from whichever goroutine
// releases.
type hookRecorder struct {
	// mu guards calls.
	mu sync.Mutex
	// calls is every call so far, in order.
	calls []hookCall
	// ok, when set, decides from a call's zero-based index whether the hook
	// succeeds on it; nil means every call succeeds. Set before any lease.
	ok func(n int) bool
}

// record appends one call and reports whether the hook succeeded: true unless
// ok says otherwise for this call's zero-based index.
func (r *hookRecorder) record(ctx context.Context, uid, gid uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.calls)
	r.calls = append(r.calls, hookCall{uid: uid, gid: gid, ctxErr: ctx.Err()})
	return r.ok == nil || r.ok(n)
}

// uidsOf returns the uid of each call, in order.
func uidsOf(calls []hookCall) []uint32 {
	uids := make([]uint32, 0, len(calls))
	for _, c := range calls {
		uids = append(uids, c.uid)
	}
	return uids
}

// recorded returns a copy of every call so far.
func (r *hookRecorder) recorded() []hookCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hookCall(nil), r.calls...)
}

// TestUIDPoolReleaseRunsTheHookFirst is scenario 10: the uid a run held is
// not leasable again until the hook that kills its leftovers has returned.
func TestUIDPoolReleaseRunsTheHookFirst(t *testing.T) {
	p := newUIDPool()
	rec := &hookRecorder{}
	entered := make(chan struct{}, 1)
	unblock := make(chan struct{})
	p.beforeRelease = func(ctx context.Context, uid, gid uint32) bool {
		rec.record(ctx, uid, gid)
		// Non-blocking: the deferred releases below run the hook again once
		// nobody reads entered, and must not hang on it.
		select {
		case entered <- struct{}{}:
		default:
		}
		<-unblock
		return true
	}
	runAs := &Identity{UID: 7000, GID: 7100, UIDCount: 2}
	first, releaseFirst := mustLease(t, p, runAs)
	_, releaseSecond := mustLease(t, p, runAs)
	defer releaseSecond()

	released := make(chan struct{})
	go func() {
		defer close(released)
		releaseFirst()
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(unblock)
		t.Fatal("release had not called beforeRelease 2s after it started, want it called once per range lease")
	}

	// The hook is still running: the uid it is cleaning up must not be handed
	// out yet, or a new run could start under it before the old run's leftovers
	// are dead.
	expectFull(t, p, runAs)
	select {
	case <-released:
		t.Error("release returned while beforeRelease was still running, want it to wait for the hook")
	default:
	}

	close(unblock)
	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("release had not returned 2s after beforeRelease did")
	}
	if got, want := rec.recorded(), []hookCall{{uid: first.UID, gid: 7100}}; !slices.Equal(got, want) {
		t.Errorf("beforeRelease calls = %v, want %v: the leased uid and the range's gid, once", got, want)
	}
	leased, release := mustLease(t, p, runAs)
	defer release()
	if leased.UID != first.UID {
		t.Errorf("lease after the hook returned UID = %d, want the freed %d", leased.UID, first.UID)
	}
}

// TestUIDPoolSecondReleaseSkipsTheHook is scenario 11: a stray second release
// must not run the kill again, which would by then reach whatever run has
// leased the uid since.
func TestUIDPoolSecondReleaseSkipsTheHook(t *testing.T) {
	p := newUIDPool()
	rec := &hookRecorder{}
	p.beforeRelease = rec.record
	_, release := mustLease(t, p, &Identity{UID: 7200, GID: 7200, UIDCount: 2})

	release()
	release()

	if got := len(rec.recorded()); got != 1 {
		t.Errorf("beforeRelease ran %d times after two calls of one release, want 1", got)
	}
}

// TestUIDPoolSharedLeasesSkipTheHook is scenario 12: a uid every run shares,
// or none at all, has no single run's leftovers to kill, and killing under a
// shared uid would reach a concurrent sibling run.
func TestUIDPoolSharedLeasesSkipTheHook(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// runAs is the identity leased, nil for none.
		runAs *Identity
	}{
		{name: "nil runAs", runAs: nil},
		{name: "UIDCount 0", runAs: &Identity{UID: 7300, GID: 7300, UIDCount: 0}},
		{name: "UIDCount 1", runAs: &Identity{UID: 7300, GID: 7300, UIDCount: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newUIDPool()
			rec := &hookRecorder{}
			p.beforeRelease = rec.record
			_, release, err := p.lease(t.Context(), tt.runAs)
			if err != nil {
				t.Fatalf("lease error = %v, want nil", err)
			}

			release()
			release()

			if got := rec.recorded(); len(got) != 0 {
				t.Errorf("beforeRelease calls = %v, want none", got)
			}
		})
	}
}

// quarantineRange is the two-uid range scenarios 13 to 17 lease from.
var quarantineRange = Identity{UID: 7400, GID: 7400, UIDCount: 2}

// failAlways is a hookRecorder.ok under which the hook never succeeds.
func failAlways(int) bool { return false }

// pastRetryInterval is how far a scenario moves its fake clock to make a
// quarantined uid due again: a second past quarantineRetryInterval, clear of
// whichever side of the boundary itself the pool counts as due.
const pastRetryInterval = quarantineRetryInterval + time.Second

// fakeClock is the time a scenario installs as a pool's now, so the retry rate
// limit (#1206) runs on time the scenario moves rather than on the wall clock.
type fakeClock struct {
	// mu guards at: the pool reads now from whichever goroutine leases.
	mu sync.Mutex
	// at is what now returns.
	at time.Time
}

// installFakeClock returns a fakeClock at a fixed instant, installed as p's
// now. Called before any uid of p is quarantined, so every try is recorded on
// it.
func installFakeClock(p *uidPool) *fakeClock {
	c := &fakeClock{at: time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)}
	p.now = c.now
	return c
}

// now returns the clock's current time.
func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

// advance moves the clock forward by d.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// quarantinedUIDs returns the uids p holds in quarantine, lowest first.
func quarantinedUIDs(p *uidPool) []uint32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	uids := make([]uint32, 0, len(p.quarantined))
	for uid := range p.quarantined {
		uids = append(uids, uid)
	}
	slices.Sort(uids)
	return uids
}

// announcements records a pool's onQuarantine calls from whichever goroutine
// releases.
type announcements struct {
	// mu guards uids.
	mu sync.Mutex
	// uids is every uid announced so far, in order.
	uids []uint32
}

// record is an onQuarantine: it appends uid.
func (a *announcements) record(uid uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.uids = append(a.uids, uid)
}

// recorded returns a copy of every uid announced so far.
func (a *announcements) recorded() []uint32 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]uint32(nil), a.uids...)
}

// leaseBoth leases both uids of quarantineRange from p and returns them in
// order.
func leaseBoth(t *testing.T, p *uidPool) (first, second *Identity, releaseFirst, releaseSecond func()) {
	t.Helper()
	first, releaseFirst = mustLease(t, p, &quarantineRange)
	second, releaseSecond = mustLease(t, p, &quarantineRange)
	return first, second, releaseFirst, releaseSecond
}

// TestUIDPoolReleaseRetriesTheHook is scenario 13: a hook that fails is run
// again, up to maxReleaseAttempts runs in all, and the uid goes back to the
// pool as soon as one succeeds.
func TestUIDPoolReleaseRetriesTheHook(t *testing.T) {
	for failures := range maxReleaseAttempts {
		t.Run(strconv.Itoa(failures)+" failures then success", func(t *testing.T) {
			p := newUIDPool()
			rec := &hookRecorder{ok: func(n int) bool { return n >= failures }}
			p.beforeRelease = rec.record
			first, _, releaseFirst, releaseSecond := leaseBoth(t, p)
			defer releaseSecond()

			releaseFirst()

			if got := len(rec.recorded()); got != failures+1 {
				t.Errorf("hook ran %d times, want %d: one run per failure, then the one that succeeded", got, failures+1)
			}
			leased, release := mustLease(t, p, &quarantineRange)
			defer release()
			if leased.UID != first.UID {
				t.Errorf("lease after a successful retry UID = %d, want the released %d", leased.UID, first.UID)
			}
		})
	}
}

// TestUIDPoolNeverLeasesAQuarantinedUID is scenario 14: a hook that fails
// maxReleaseAttempts times quarantines the uid (and says so through
// onQuarantine), and with the other uid held a lease finds it still failing its
// helper and waits rather than taking it.
func TestUIDPoolNeverLeasesAQuarantinedUID(t *testing.T) {
	p := newUIDPool()
	clock := installFakeClock(p)
	rec := &hookRecorder{ok: failAlways}
	p.beforeRelease = rec.record
	var quarantined []uint32
	p.onQuarantine = func(uid uint32) { quarantined = append(quarantined, uid) }
	first, _, releaseFirst, releaseSecond := leaseBoth(t, p)
	defer releaseSecond()

	releaseFirst()

	if got := len(rec.recorded()); got != maxReleaseAttempts {
		t.Errorf("hook ran %d times for the release, want maxReleaseAttempts = %d", got, maxReleaseAttempts)
	}
	if !slices.Equal(quarantined, []uint32{first.UID}) {
		t.Errorf("onQuarantine calls = %v, want exactly [%d]", quarantined, first.UID)
	}
	clock.advance(pastRetryInterval)
	expectFull(t, p, &quarantineRange)
	if got, want := len(rec.recorded()), maxReleaseAttempts+1; got != want {
		t.Errorf("hook ran %d times after the lease, want %d: the lease retries the quarantined uid once", got, want)
	}
}

// TestUIDPoolPrefersAFreeUIDToARetry is scenario 15: a quarantined uid is
// retried only when no free uid is left, so a lease with a free uid runs no
// helper.
func TestUIDPoolPrefersAFreeUIDToARetry(t *testing.T) {
	p := newUIDPool()
	clock := installFakeClock(p)
	// The first maxReleaseAttempts runs fail, which quarantines the first uid
	// released; every later run succeeds.
	rec := &hookRecorder{ok: func(n int) bool { return n >= maxReleaseAttempts }}
	p.beforeRelease = rec.record
	runAs := &Identity{UID: 7500, GID: 7500, UIDCount: 3}
	first, releaseFirst := mustLease(t, p, runAs)
	second, releaseSecond := mustLease(t, p, runAs)
	_, releaseThird := mustLease(t, p, runAs)
	defer releaseThird()

	releaseFirst()
	releaseSecond()
	// Due, so only the free uid stands between the lease and a retry.
	clock.advance(pastRetryInterval)
	leased, release := mustLease(t, p, runAs)
	defer release()

	if leased.UID != second.UID {
		t.Errorf("lease UID = %d, want the cleanly released %d and not the quarantined %d", leased.UID, second.UID, first.UID)
	}
	if got, want := len(rec.recorded()), maxReleaseAttempts+1; got != want {
		t.Errorf("hook ran %d times, want %d: the lease had a free uid and must not retry the quarantined one", got, want)
	}
}

// TestUIDPoolRetriesAQuarantinedUIDWhenNoneIsFree is scenario 16: the recovery
// path. A quarantined uid returns to the pool through the first helper run that
// succeeds, run by the next lease that finds nothing else free.
func TestUIDPoolRetriesAQuarantinedUIDWhenNoneIsFree(t *testing.T) {
	p := newUIDPool()
	clock := installFakeClock(p)
	rec := &hookRecorder{ok: func(n int) bool { return n >= maxReleaseAttempts }}
	p.beforeRelease = rec.record
	first, _, releaseFirst, releaseSecond := leaseBoth(t, p)
	defer releaseSecond()

	releaseFirst()
	clock.advance(pastRetryInterval)

	leased, release := mustLease(t, p, &quarantineRange)
	if leased.UID != first.UID {
		t.Errorf("lease after the helper recovered UID = %d, want the quarantined %d", leased.UID, first.UID)
	}
	if got, want := len(rec.recorded()), maxReleaseAttempts+1; got != want {
		t.Errorf("hook ran %d times, want %d: %d failing releases and the lease's one successful retry",
			got, want, maxReleaseAttempts)
	}
	release()
	if got, want := len(rec.recorded()), maxReleaseAttempts+2; got != want {
		t.Errorf("hook ran %d times after the recovered lease was released, want %d: a recovered uid is "+
			"cleaned on release like any other", got, want)
	}
}

// TestUIDPoolFailsFastWhenEveryUIDIsQuarantined is scenario 17: a range whose
// every uid is quarantined and still failing returns ErrUIDRangeQuarantined at
// once, where waiting would last until ctx ends.
func TestUIDPoolFailsFastWhenEveryUIDIsQuarantined(t *testing.T) {
	p := newUIDPool()
	clock := installFakeClock(p)
	rec := &hookRecorder{ok: failAlways}
	p.beforeRelease = rec.record
	_, _, releaseFirst, releaseSecond := leaseBoth(t, p)
	releaseFirst()
	releaseSecond()
	clock.advance(pastRetryInterval)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	start := time.Now()
	leased, release, err := p.lease(ctx, &quarantineRange)

	if !errors.Is(err, ErrUIDRangeQuarantined) {
		t.Errorf("lease error = %v, want ErrUIDRangeQuarantined", err)
	}
	if leased != nil {
		t.Errorf("lease identity = %+v, want nil", *leased)
	}
	if release == nil {
		t.Fatal("lease release = nil, want a no-op func")
	}
	release()
	if took := time.Since(start); took > time.Second {
		t.Errorf("lease took %v, want it to fail fast rather than wait for ctx", took)
	}
	if got, want := len(rec.recorded()), 2*maxReleaseAttempts+2; got != want {
		t.Errorf("hook ran %d times, want %d: %d per release and one retry per quarantined uid",
			got, want, maxReleaseAttempts)
	}
}

// doneContext returns a context that has already ended with want, which is
// context.Canceled or context.DeadlineExceeded.
//
// Both are built on context.Background rather than t.Context on purpose. The
// context is done before it is returned, so the end of the test has nothing
// left to cancel, and what it ended with must not depend on the test's own
// context: a deadline set under a parent that is already cancelled reports
// context.Canceled, not the context.DeadlineExceeded the caller asked for.
func doneContext(t *testing.T, want error) context.Context {
	t.Helper()
	if errors.Is(want, context.DeadlineExceeded) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		t.Cleanup(cancel)
		return ctx
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// TestUIDPoolLeaseWithADoneContextRetriesNothing is scenario 18: a caller
// whose ctx has ended gets that ctx's error back before any helper runs, and
// the quarantine is left as it was (#1206).
func TestUIDPoolLeaseWithADoneContextRetriesNothing(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// want is the error the done ctx carries, and the one lease must wrap.
		want error
		// quarantineBoth is whether the second uid is quarantined too; false
		// leaves it held, so no uid is free either way.
		quarantineBoth bool
	}{
		{name: "cancelled with one uid quarantined and the other held", want: context.Canceled},
		{name: "deadline passed with one uid quarantined and the other held", want: context.DeadlineExceeded},
		{name: "cancelled with every uid quarantined", want: context.Canceled, quarantineBoth: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the error, the identity, release, the hook's
			// calls during the lease and the quarantined uids.
			p := newUIDPool()
			clock := installFakeClock(p)
			rec := &hookRecorder{ok: failAlways}
			p.beforeRelease = rec.record
			first, second, releaseFirst, releaseSecond := leaseBoth(t, p)
			releaseFirst()
			wantQuarantined := []uint32{first.UID}
			if tt.quarantineBoth {
				releaseSecond()
				wantQuarantined = append(wantQuarantined, second.UID)
			} else {
				defer releaseSecond()
			}
			// Due, so only the done ctx stands between the lease and a retry.
			clock.advance(pastRetryInterval)
			before := len(rec.recorded())

			leased, release, err := p.lease(doneContext(t, tt.want), &quarantineRange)

			if !errors.Is(err, tt.want) {
				t.Errorf("lease error = %v, want errors.Is %v: a caller whose ctx has ended is told so", err, tt.want)
			}
			if leased != nil {
				t.Errorf("lease identity = %+v, want nil", *leased)
			}
			if release == nil {
				t.Fatal("lease release = nil, want a no-op func")
			}
			release()
			if got := rec.recorded()[before:]; len(got) != 0 {
				t.Errorf("hook calls during the lease = %v, want none: a done ctx runs no helper", got)
			}
			if got := quarantinedUIDs(p); !slices.Equal(got, wantQuarantined) {
				t.Errorf("quarantined uids after the lease = %v, want %v (unchanged)", got, wantQuarantined)
			}
		})
	}
}

// TestUIDPoolRetryHookStopsWithTheLeaseContext is scenario 19: a retry's
// helper runs under the lease caller's ctx, so a deadline passing mid-run ends
// the lease within it, not one helper time per quarantined uid later (#1206).
func TestUIDPoolRetryHookStopsWithTheLeaseContext(t *testing.T) {
	// slowHelper is how long a retry's hook runs unless its ctx ends first: a
	// helper wedged until its own timeout.
	const slowHelper = 2 * time.Second

	tests := []struct {
		// name is the subtest name.
		name string
		// quarantineBoth is whether the second uid is quarantined too; false
		// leaves it held.
		quarantineBoth bool
	}{
		{name: "one uid quarantined and the other held"},
		{name: "every uid quarantined", quarantineBoth: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the error, the identity, the elapsed time, the
			// retries run and whether each retry's ctx was done when it returned.
			p := newUIDPool()
			clock := installFakeClock(p)
			// retrying is set while the lease under test runs; a release's hook
			// fails at once, so its uid is quarantined.
			var retrying atomic.Bool
			// mu guards sawDone.
			var mu sync.Mutex
			// sawDone holds, per retry, whether the hook's ctx ended before
			// slowHelper did.
			var sawDone []bool
			p.beforeRelease = func(ctx context.Context, _, _ uint32) bool {
				if !retrying.Load() {
					return false
				}
				done := false
				select {
				case <-ctx.Done():
					done = true
				case <-time.After(slowHelper):
				}
				mu.Lock()
				sawDone = append(sawDone, done)
				mu.Unlock()
				return false
			}
			_, _, releaseFirst, releaseSecond := leaseBoth(t, p)
			releaseFirst()
			if tt.quarantineBoth {
				releaseSecond()
			} else {
				defer releaseSecond()
			}
			clock.advance(pastRetryInterval)

			ctx, cancel := context.WithTimeout(t.Context(), blockWindow)
			defer cancel()
			retrying.Store(true)
			start := time.Now()
			leased, release, err := p.lease(ctx, &quarantineRange)
			took := time.Since(start)
			retrying.Store(false)

			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("lease error = %v, want context.DeadlineExceeded: the caller's deadline passed mid-retry", err)
			}
			if leased != nil {
				t.Errorf("lease identity = %+v, want nil", *leased)
			}
			if release != nil {
				release()
			}
			if took > time.Second {
				t.Errorf("lease took %v, want it back within a second of a %v deadline, not %v per quarantined uid",
					took, blockWindow, slowHelper)
			}
			mu.Lock()
			got := append([]bool(nil), sawDone...)
			mu.Unlock()
			if !slices.Equal(got, []bool{true}) {
				t.Errorf("retries (true where the hook's ctx ended first) = %v, want [true]: one retry, under "+
					"the lease's ctx, and no further retry once that ctx is done", got)
			}
		})
	}
}

// TestUIDPoolRateLimitsRetriesOfAWhollyQuarantinedRange is scenario 20: with
// every uid quarantined, a uid tried within quarantineRetryInterval is not
// tried again, so a range nothing has recovered fails at once with no helper
// run; past the interval each uid is retried once (#1206).
func TestUIDPoolRateLimitsRetriesOfAWhollyQuarantinedRange(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// advance is how far the clock moves after both releases.
		advance time.Duration
		// wantRetried is the uids the lease retries, in order, as offsets from
		// quarantineRange.UID.
		wantRetried []uint32
	}{
		{name: "no time passed", advance: 0, wantRetried: []uint32{}},
		{name: "just inside the interval", advance: quarantineRetryInterval - time.Second, wantRetried: []uint32{}},
		{name: "past the interval", advance: pastRetryInterval, wantRetried: []uint32{0, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the error, the identity, release, the elapsed
			// time, the uids retried, the quarantined uids and onQuarantine's calls.
			p := newUIDPool()
			clock := installFakeClock(p)
			rec := &hookRecorder{ok: failAlways}
			p.beforeRelease = rec.record
			announced := &announcements{}
			p.onQuarantine = announced.record
			first, second, releaseFirst, releaseSecond := leaseBoth(t, p)
			releaseFirst()
			releaseSecond()
			clock.advance(tt.advance)
			before := len(rec.recorded())

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			start := time.Now()
			leased, release, err := p.lease(ctx, &quarantineRange)
			took := time.Since(start)

			if !errors.Is(err, ErrUIDRangeQuarantined) {
				t.Errorf("lease error = %v, want ErrUIDRangeQuarantined", err)
			}
			if leased != nil {
				t.Errorf("lease identity = %+v, want nil", *leased)
			}
			if release == nil {
				t.Fatal("lease release = nil, want a no-op func")
			}
			release()
			if took > time.Second {
				t.Errorf("lease took %v, want it to fail fast rather than wait for ctx", took)
			}
			wantRetried := make([]uint32, 0, len(tt.wantRetried))
			for _, off := range tt.wantRetried {
				wantRetried = append(wantRetried, quarantineRange.UID+off)
			}
			if got := uidsOf(rec.recorded()[before:]); !slices.Equal(got, wantRetried) {
				t.Errorf("uids retried by the lease = %v, want %v", got, wantRetried)
			}
			if got, want := quarantinedUIDs(p), []uint32{first.UID, second.UID}; !slices.Equal(got, want) {
				t.Errorf("quarantined uids after the lease = %v, want %v", got, want)
			}
			if got, want := announced.recorded(), []uint32{first.UID, second.UID}; !slices.Equal(got, want) {
				t.Errorf("onQuarantine calls = %v, want %v: the releases only, never a failed retry", got, want)
			}
		})
	}
}

// TestUIDPoolRateLimitsEachQuarantinedUIDOnItsOwn is scenario 21: each
// quarantined uid keeps its own last-try time, so retrying one never holds
// back another that is due (#1206).
func TestUIDPoolRateLimitsEachQuarantinedUIDOnItsOwn(t *testing.T) {
	// Attributes checked, per lease: the error and the uids retried.
	p := newUIDPool()
	clock := installFakeClock(p)
	rec := &hookRecorder{ok: failAlways}
	p.beforeRelease = rec.record
	first, second, releaseFirst, releaseSecond := leaseBoth(t, p)
	releaseFirst()
	clock.advance(20 * time.Second)
	releaseSecond()

	steps := []struct {
		// name is the subtest name.
		name string
		// advance is how far the clock moves before this step's lease.
		advance time.Duration
		// wantRetried is the uids this step's lease retries, in order.
		wantRetried []uint32
	}{
		// 35 s since the first was quarantined, 15 s since the second.
		{name: "only the uid quarantined longer ago is due", advance: 15 * time.Second, wantRetried: []uint32{first.UID}},
		// 20 s since the first's retry, 35 s since the second's quarantine.
		{name: "a retry of the first does not hold back the second", advance: 20 * time.Second, wantRetried: []uint32{second.UID}},
		{name: "neither is due right after", advance: 0, wantRetried: []uint32{}},
		{name: "both are due again", advance: pastRetryInterval, wantRetried: []uint32{first.UID, second.UID}},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			clock.advance(step.advance)
			before := len(rec.recorded())
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			leased, release, err := p.lease(ctx, &quarantineRange)
			if release != nil {
				release()
			}

			if !errors.Is(err, ErrUIDRangeQuarantined) {
				t.Errorf("lease error = %v (identity %+v), want ErrUIDRangeQuarantined", err, leased)
			}
			if got := uidsOf(rec.recorded()[before:]); !slices.Equal(got, step.wantRetried) {
				t.Errorf("uids retried by the lease = %v, want %v", got, step.wantRetried)
			}
		})
	}
}

// fakeTimer is one wait a pool asked its after seam for, which a test fires by
// hand.
type fakeTimer struct {
	// d is how long the pool asked to wait.
	d time.Duration
	// fire is the channel the pool waits on; a send wakes it.
	fire chan time.Time
}

// installFakeTimers replaces p.after with one that hands every request to the
// returned channel instead of waiting, so a test sees how long the pool asked
// for and fires it when it chooses.
func installFakeTimers(p *uidPool) <-chan fakeTimer {
	requested := make(chan fakeTimer, 16)
	p.after = func(d time.Duration) <-chan time.Time {
		fire := make(chan time.Time, 1)
		requested <- fakeTimer{d: d, fire: fire}
		return fire
	}
	return requested
}

// leaseInBackground starts p.lease(ctx, quarantineRange) in a goroutine and
// returns the channel its result arrives on.
func leaseInBackground(ctx context.Context, p *uidPool) <-chan leaseResult {
	done := make(chan leaseResult, 1)
	go func() {
		leased, release, err := p.lease(ctx, &quarantineRange)
		done <- leaseResult{leased, release, err}
	}()
	return done
}

// TestUIDPoolWakesAWaitingLeaseWhenARetryBecomesDue is scenario 24: a lease
// waiting with one uid leased and the other quarantined but not yet due arms a
// timer for the moment the quarantined uid becomes due, and when it fires
// retries that uid and takes it, rather than waiting out its context (#1228).
func TestUIDPoolWakesAWaitingLeaseWhenARetryBecomesDue(t *testing.T) {
	t.Run("the timer wakes the lease, which retries and takes the uid", func(t *testing.T) {
		// Attributes checked: the wait the pool asked for, the uid leased and the
		// error.
		p := newUIDPool()
		clock := installFakeClock(p)
		timers := installFakeTimers(p)
		rec := &hookRecorder{ok: func(n int) bool { return n >= maxReleaseAttempts }}
		p.beforeRelease = rec.record
		first, _, releaseFirst, _ := leaseBoth(t, p)
		releaseFirst() // fails every attempt: first is quarantined, second stays leased
		clock.advance(10 * time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		done := leaseInBackground(ctx, p)

		var timer fakeTimer
		select {
		case timer = <-timers:
		case <-time.After(5 * time.Second):
			t.Fatal("the waiting lease armed no timer for the quarantined uid becoming due")
		}
		if want := quarantineRetryInterval - 10*time.Second; timer.d != want {
			t.Errorf("timer asked to wait %v, want %v: the time left until the uid is due", timer.d, want)
		}
		clock.advance(pastRetryInterval)
		timer.fire <- clock.now()
		select {
		case got := <-done:
			if got.err != nil {
				t.Fatalf("lease error = %v, want nil: the retry succeeds once the uid is due", got.err)
			}
			defer got.release()
			if got.leased.UID != first.UID {
				t.Errorf("leased uid %d, want the retried uid %d", got.leased.UID, first.UID)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the lease did not wake when its timer fired")
		}
	})

	t.Run("no timer is armed while nothing is quarantined", func(t *testing.T) {
		// Attributes checked: that a plain release wakes the lease and no timer
		// was requested.
		p := newUIDPool()
		timers := installFakeTimers(p)
		_, _, releaseFirst, _ := leaseBoth(t, p)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		done := leaseInBackground(ctx, p)
		releaseFirst()

		select {
		case got := <-done:
			if got.err != nil {
				t.Fatalf("lease error = %v, want nil after a release", got.err)
			}
			got.release()
		case <-time.After(5 * time.Second):
			t.Fatal("the lease did not wake on a release")
		}
		if len(timers) != 0 {
			t.Errorf("%d timers requested, want none: no uid was quarantined", len(timers))
		}
	})
}

// TestUIDPoolRateLimitsRetriesACallerCancelsMidRun is scenario 25: a retry the
// caller's ctx cuts short keeps the uid's old last-try time, so it is not held
// back for another quarantineRetryInterval, but it still starts the helper at
// most once per cancelledRetryInterval, so a caller that always cancels cannot
// start it on one uid once per lease (#1229).
func TestUIDPoolRateLimitsRetriesACallerCancelsMidRun(t *testing.T) {
	// Attributes checked, per lease: the error and the number of retries the
	// helper has been started for.
	p := newUIDPool()
	clock := installFakeClock(p)
	installFakeTimers(p)
	var retrying atomic.Bool
	var started atomic.Int32
	p.beforeRelease = func(ctx context.Context, _, _ uint32) bool {
		if !retrying.Load() {
			return false // the release's own attempts fail, which quarantines the uid
		}
		started.Add(1)
		<-ctx.Done() // a retry runs until the caller gives up
		return false
	}
	_, _, releaseFirst, releaseSecond := leaseBoth(t, p)
	// Retrying is switched off first: a release runs the hook under a ctx that
	// never ends, which a blocking hook would never leave.
	defer func() {
		retrying.Store(false)
		releaseSecond()
	}()
	releaseFirst()
	retrying.Store(true)
	clock.advance(pastRetryInterval)

	steps := []struct {
		// name is the subtest name.
		name string
		// advance is how far the clock moves before the lease.
		advance time.Duration
		// wantStarted is how many retries have started once the lease returns.
		wantStarted int32
	}{
		{name: "the first retry starts the helper", advance: 0, wantStarted: 1},
		{name: "a lease right after starts nothing", advance: time.Second, wantStarted: 1},
		{name: "a lease past the cancelled-retry interval starts it again, though the uid's last try is long past", advance: cancelledRetryInterval, wantStarted: 2},
		{name: "and right after starts nothing again", advance: time.Second, wantStarted: 2},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			clock.advance(step.advance)
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()

			leased, release, err := p.lease(ctx, &quarantineRange)
			if release != nil {
				release()
			}

			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("lease error = %v (identity %+v), want context.DeadlineExceeded: the caller gave up", err, leased)
			}
			if got := started.Load(); got != step.wantStarted {
				t.Errorf("helper retries started = %d, want %d", got, step.wantStarted)
			}
		})
	}
	if got := quarantinedUIDs(p); len(got) != 1 {
		t.Errorf("quarantined uids = %v, want the one uid still out of the pool", got)
	}
}

// TestUIDPoolRetryOutcomeUpdatesTheRateLimit is scenario 22: a successful
// retry hands the uid out and ends its quarantine; a failed one puts it back,
// re-armed from the time of that retry, and announces nothing (#1206).
func TestUIDPoolRetryOutcomeUpdatesTheRateLimit(t *testing.T) {
	t.Run("a successful retry returns the uid and ends its quarantine", func(t *testing.T) {
		// Attributes checked: the leased UID, the quarantined uids and
		// onQuarantine's calls.
		p := newUIDPool()
		clock := installFakeClock(p)
		rec := &hookRecorder{ok: func(n int) bool { return n >= maxReleaseAttempts }}
		p.beforeRelease = rec.record
		announced := &announcements{}
		p.onQuarantine = announced.record
		first, _, releaseFirst, releaseSecond := leaseBoth(t, p)
		defer releaseSecond()
		releaseFirst()
		clock.advance(pastRetryInterval)

		leased, release := mustLease(t, p, &quarantineRange)
		defer release()

		if leased.UID != first.UID {
			t.Errorf("lease after a successful retry UID = %d, want the recovered %d", leased.UID, first.UID)
		}
		if got := quarantinedUIDs(p); len(got) != 0 {
			t.Errorf("quarantined uids after the recovery = %v, want none", got)
		}
		if got, want := announced.recorded(), []uint32{first.UID}; !slices.Equal(got, want) {
			t.Errorf("onQuarantine calls = %v, want %v: the release's only", got, want)
		}
	})

	t.Run("a failed retry re-arms the uid without announcing it", func(t *testing.T) {
		// Attributes checked, per lease: the error and the retries run; then
		// onQuarantine's calls.
		p := newUIDPool()
		clock := installFakeClock(p)
		rec := &hookRecorder{ok: failAlways}
		p.beforeRelease = rec.record
		announced := &announcements{}
		p.onQuarantine = announced.record
		first, _, releaseFirst, releaseSecond := leaseBoth(t, p)
		defer releaseSecond()
		releaseFirst()

		steps := []struct {
			// name names the step in a failure message.
			name string
			// advance is how far the clock moves before this step's lease.
			advance time.Duration
			// wantRetries is how many times this step's lease runs the hook.
			wantRetries int
		}{
			{name: "due: retried once", advance: pastRetryInterval, wantRetries: 1},
			{name: "right after the failed retry: not retried", advance: 0, wantRetries: 0},
			{name: "just inside the interval since that retry: not retried", advance: quarantineRetryInterval - time.Second, wantRetries: 0},
			{name: "past the interval since that retry: retried once", advance: 2 * time.Second, wantRetries: 1},
		}
		for _, step := range steps {
			clock.advance(step.advance)
			before := len(rec.recorded())
			ctx, cancel := context.WithTimeout(t.Context(), blockWindow)
			leased, release, err := p.lease(ctx, &quarantineRange)
			cancel()
			if release != nil {
				release()
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: lease error = %v (identity %+v), want context.DeadlineExceeded: the other uid is held",
					step.name, err, leased)
			}
			if got := len(rec.recorded()) - before; got != step.wantRetries {
				t.Errorf("%s: hook ran %d times during the lease, want %d", step.name, got, step.wantRetries)
			}
		}
		if got, want := announced.recorded(), []uint32{first.UID}; !slices.Equal(got, want) {
			t.Errorf("onQuarantine calls = %v, want %v: a failed retry is not news", got, want)
		}
	})
}

// TestUIDPoolReleaseRunsTheHookUnderALiveContext is scenario 23: release is
// deferred past its run, whose ctx may have ended, so the hook it runs gets a
// ctx that is not done, every attempt (#1206).
func TestUIDPoolReleaseRunsTheHookUnderALiveContext(t *testing.T) {
	tests := []struct {
		// name is the subtest name.
		name string
		// endLease is whether the lease's ctx is cancelled before release.
		endLease bool
	}{
		{name: "the lease's ctx still live"},
		{name: "the lease's ctx ended before release", endLease: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the hook's call count, each call's ctx error and
			// the quarantined uids.
			p := newUIDPool()
			rec := &hookRecorder{ok: failAlways}
			p.beforeRelease = rec.record
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			leased, release, err := p.lease(ctx, &quarantineRange)
			if err != nil {
				t.Fatalf("lease error = %v, want nil", err)
			}
			if tt.endLease {
				cancel()
			}

			release()

			calls := rec.recorded()
			if len(calls) != maxReleaseAttempts {
				t.Errorf("hook ran %d times, want maxReleaseAttempts = %d", len(calls), maxReleaseAttempts)
			}
			for i, c := range calls {
				if c.ctxErr != nil {
					t.Errorf("hook call %d ran under a done ctx (%v), want a live one: a done ctx would "+
						"kill the helper before it starts", i, c.ctxErr)
				}
			}
			if got, want := quarantinedUIDs(p), []uint32{leased.UID}; !slices.Equal(got, want) {
				t.Errorf("quarantined uids after release = %v, want %v", got, want)
			}
		})
	}
}
