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
// Out of scope:
//   - How childCmd or any exec site uses a lease: nothing calls the pool yet.
//   - Fairness among several waiters: the spec promises only that a waiter
//     gets a freed uid, not which waiter gets it.
package media

import (
	"context"
	"errors"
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
