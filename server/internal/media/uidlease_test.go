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
//     of two, both leased, the first released, the hook always failing. checks:
//     the hook's call count (maxReleaseAttempts), onQuarantine's calls (the
//     uid once), and that a lease, the other uid being held, times out with
//     context.DeadlineExceeded after exactly one more hook run (its retry of
//     the quarantined uid, which fails)
//  15. a lease with a free uid runs no helper — a range of three, the first
//     uid quarantined, the second released cleanly. checks: the leased UID (the
//     second) and the hook's call count (no retry)
//  16. recovery — a range of two, the first uid quarantined, the helper then
//     succeeding. checks: that the next lease returns the quarantined UID after
//     one retry, and that releasing it runs the hook once more
//  17. every uid quarantined fails fast — both uids quarantined, the helper
//     still failing. checks: the error (errors.Is ErrUIDRangeQuarantined), a
//     nil identity, a callable release, that it returned within a second, and
//     the hook's call count (each release's attempts plus one retry per uid)
//
// Out of scope:
//   - What the hook does: killuid_linux_test.go.
//   - A release whose hook panics: the hook the pool is built with logs its
//     failures and returns.
//   - How childCmd or any exec site uses a lease: nothing calls the pool yet.
//   - Fairness among several waiters: the spec promises only that a waiter
//     gets a freed uid, not which waiter gets it.
package media

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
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
	ctx, cancel := context.WithTimeout(context.Background(), leaseWait)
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
	ctx, cancel := context.WithTimeout(context.Background(), blockWindow)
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
	leased, release, err := p.lease(context.Background(), nil)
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

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
		// ctx returns the context the waiting lease runs under and the
		// function that ends it early, or a no-op when its deadline does.
		ctx func() (context.Context, context.CancelFunc)
		// endEarly reports whether the scenario calls the cancel func while
		// the lease waits, rather than letting the deadline pass.
		endEarly bool
		// want is the error the lease must wrap.
		want error
	}{
		{
			name:     "cancelled while waiting",
			ctx:      func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
			endEarly: true,
			want:     context.Canceled,
		},
		{
			name: "deadline passes while waiting",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), blockWindow)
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

			ctx, cancel := tt.ctx()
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
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
func (r *hookRecorder) record(uid, gid uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.calls)
	r.calls = append(r.calls, hookCall{uid: uid, gid: gid})
	return r.ok == nil || r.ok(n)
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
	p.beforeRelease = func(uid, gid uint32) bool {
		rec.record(uid, gid)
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
			_, release, err := p.lease(context.Background(), tt.runAs)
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
	rec := &hookRecorder{ok: func(n int) bool { return n >= maxReleaseAttempts }}
	p.beforeRelease = rec.record
	first, _, releaseFirst, releaseSecond := leaseBoth(t, p)
	defer releaseSecond()

	releaseFirst()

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
	rec := &hookRecorder{ok: failAlways}
	p.beforeRelease = rec.record
	_, _, releaseFirst, releaseSecond := leaseBoth(t, p)
	releaseFirst()
	releaseSecond()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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
