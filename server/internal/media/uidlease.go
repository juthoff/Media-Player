package media

import (
	"context"
	"errors"
	"sync"
	"time"
)

// quarantineRetryInterval is how long a quarantined uid is left alone after its
// last helper run failed before a lease may run the helper on it again (#1206).
// Without it every lease of a range with no free uid ran the helper on each
// quarantined uid, up to UIDCount x killUIDTimeout per file of a scan, for a
// uid whose leftover was defeating the helper on purpose. A lease that finds
// every uid quarantined and none due fails at once with ErrUIDRangeQuarantined.
const quarantineRetryInterval = 30 * time.Second

// cancelledRetryInterval is the least time between two starts of the helper on
// one quarantined uid by leases, whatever became of the earlier run (#1229). A
// run the caller's ctx cut short keeps the uid's old last-try time, so that a
// uid is not held back by a retry it never finished, and without this a caller
// that always cancels mid-run could start the helper on the uid once per lease.
// Shorter than quarantineRetryInterval, which a run that finished and failed
// restarts, and about one helper run (killUIDTimeout).
const cancelledRetryInterval = 5 * time.Second

// maxReleaseAttempts is how many times a range lease's release runs the
// before-release hook, one run after another, before it gives up and
// quarantines the uid (#1168). A helper fails for a reason a second run can
// fix (a timeout under load, a pid limit that cleared); one that fails three
// times running is more likely being defeated by a leftover of the uid.
const maxReleaseAttempts = 3

// ErrUIDRangeQuarantined is what a lease returns when every uid of the range is
// quarantined and each is either still failing its helper or not yet due for a
// retry (#1168, #1206): no run can safely be given a uid, so waiting for one
// would only last until the caller's context ends.
var ErrUIDRangeQuarantined = errors.New("media: every child uid of the range is quarantined: the kill helper cannot clear what a finished run left under it")

// childUIDs is the one pool every child of this process leases its uid from
// (#1111). One pool rather than one per Prober or Thumbnailer: two pools over
// the same range would hand the same uid to a probe and a thumbnail running at
// once, which is exactly the sharing the range exists to prevent. On linux it
// kills whatever a run left under its uid before handing that uid on, and
// quarantines a uid whose kill keeps failing (#1112, #1168); see
// childUIDBeforeRelease.
var childUIDs = func() *uidPool {
	p := newUIDPool()
	p.beforeRelease = childUIDBeforeRelease
	p.onQuarantine = childUIDOnQuarantine
	return p
}()

// uidPool hands out the uids of an Identity's range, one per lease, so no two
// children running at the same time share a uid (#1111). A uid is leased, free
// or quarantined; leases of different ranges share the pool safely as long as
// the ranges themselves do not overlap.
type uidPool struct {
	// mu guards leased, quarantined, lastTried and freed.
	mu sync.Mutex
	// now is the clock the retry rate limit reads; a field only so a test can
	// drive it. newUIDPool sets it to time.Now.
	now func() time.Time
	// after returns a channel that receives once d has passed, as time.After
	// does; lease waits on it so a quarantined uid becoming due wakes a waiting
	// lease (#1228). A field only so a test can fire it by hand beside a fake now.
	// newUIDPool sets it to time.After.
	after func(d time.Duration) <-chan time.Time
	// lastTried maps each quarantined uid to when its before-release hook last
	// failed on it, whether in a release or in a lease's retry. A lease retries
	// it only quarantineRetryInterval after that (#1206). A uid with no entry is
	// due.
	lastTried map[uint32]time.Time
	// lastStarted maps a quarantined uid to when a lease last started its helper
	// run, finished or cut short. A lease starts another only
	// cancelledRetryInterval after that, which is what bounds a caller that
	// always cancels mid-run (#1229). A uid with no entry has not been retried.
	lastStarted map[uint32]time.Time
	// leased holds every uid currently out on a lease, including a quarantined
	// uid a lease has claimed to retry its helper.
	leased map[uint32]struct{}
	// quarantined maps every uid whose before-release hook kept failing to the
	// gid to run its helper under. No lease takes such a uid until one hook run
	// on it succeeds (#1168).
	quarantined map[uint32]uint32
	// freed is closed, and replaced, whenever a uid is released or quarantined,
	// waking every lease waiting for one; a waiter re-checks the range after it
	// wakes.
	freed chan struct{}
	// beforeRelease, when set, runs on a range lease's release with the
	// leased uid and gid, before that uid goes back to the pool, so it still
	// belongs to the finished run alone (#1112). It reports whether the uid is
	// clean, nothing of the run left under it; false makes release retry, up to
	// maxReleaseAttempts runs, and then quarantine the uid (#1168). Set once,
	// before any lease; nil for a pool built by newUIDPool. ctx bounds the run: a
	// release passes context.Background(), a lease's retry the caller's ctx
	// (#1206).
	beforeRelease func(ctx context.Context, uid, gid uint32) bool
	// onQuarantine, when set, is told each uid that has just been quarantined,
	// after the pool's lock is released; not told again when a lease's retry of it
	// fails. Set once, before any lease.
	onQuarantine func(uid uint32)
}

// newUIDPool returns an empty pool.
func newUIDPool() *uidPool {
	return &uidPool{
		leased:      map[uint32]struct{}{},
		quarantined: map[uint32]uint32{},
		lastTried:   map[uint32]time.Time{},
		lastStarted: map[uint32]time.Time{},
		now:         time.Now,
		after:       time.After,
		freed:       make(chan struct{}),
	}
}

// lease returns the identity one child should run as, and the release that
// returns its uid to p once that child has finished.
//
// A nil runAs means the children run as this server does: lease returns nil
// and a no-op release. A runAs whose UIDCount is 0 or 1 is the single uid every
// run shares, as before ranges existed: lease returns a copy at once and never
// waits. Otherwise it takes the lowest free uid of UID … UID+UIDCount-1 and
// returns {UID: that uid, GID: runAs.GID, UIDCount: 1}, waiting while every uid
// of the range is leased. A ctx that ends first returns ctx.Err(), a nil
// identity and a no-op release; the abandoned wait takes no uid.
//
// A quarantined uid is never taken as free. When no uid is free, lease runs the
// before-release hook once on each quarantined uid of the range that is due,
// lowest first and at most once per call, and takes the first whose run
// succeeds: that run is what returns a uid to the pool. A uid is due once
// quarantineRetryInterval has passed since its hook last failed on it, so a
// range of uids a leftover keeps defeating costs a retry per uid per interval,
// not per lease (#1206). A retry the caller's ctx cuts short leaves that time
// alone, so the uid is not held back for a retry it never finished, but a lease
// starts no run on a uid less than cancelledRetryInterval after the last start,
// so a caller that always cancels cannot start the helper once per lease
// (#1229). The hook runs under ctx and stops with it, and lease
// returns ctx.Err() without running any when ctx is already done. When every uid
// of the range is quarantined and none has recovered or is due, lease returns
// ErrUIDRangeQuarantined rather than waiting. A lease that waits while some uids
// are leased and the rest quarantined but not yet due also wakes when the first
// of those becomes due, through p.after, and retries it then, so it does not
// wait out its context past a moment a retry was allowed (#1228). The hook runs
// outside p.mu.
//
// release is safe to call more than once: only the first call frees the uid,
// so a stray second call cannot free a uid another lease has since taken. On a
// range lease it runs p.beforeRelease first, and the uid goes back to the pool
// only if that reports it clean; a shared single uid never runs the hook, since
// killing what runs under it would hit the runs still sharing it.
func (p *uidPool) lease(ctx context.Context, runAs *Identity) (leased *Identity, release func(), err error) {
	noop := func() {}
	if runAs == nil {
		return nil, noop, nil
	}
	if runAs.UIDCount <= 1 {
		return &Identity{UID: runAs.UID, GID: runAs.GID, UIDCount: 1}, noop, nil
	}
	// retried holds the quarantined uids this call has already run the hook on,
	// so a failing one is not tried again in a loop.
	retried := map[uint32]struct{}{}
	for {
		p.mu.Lock()
		var claim uint32
		claimed, quarantined := false, 0
		// nextDue is the shortest time until a quarantined uid this call may still
		// retry becomes due, and haveDue whether there is one (#1228).
		var nextDue time.Duration
		haveDue := false
		// Walked in uint64 so a range ending at the top of uint32 cannot wrap
		// the loop variable; config.Validate already refuses a range past
		// 4294967294. Lowest free first, so a server running one child at a
		// time stays on UID alone, as before ranges existed.
		for u := uint64(runAs.UID); u < uint64(runAs.UID)+uint64(runAs.UIDCount); u++ {
			uid := uint32(u) //nolint:gosec // u stays within UID … UID+UIDCount-1, which a caller holds to a uint32
			if _, isQuarantined := p.quarantined[uid]; isQuarantined {
				quarantined++
				if _, done := retried[uid]; !done && !claimed {
					if p.retryDue(uid) {
						claim, claimed = uid, true
					} else if d := p.untilDue(uid); !haveDue || d < nextDue {
						nextDue, haveDue = d, true
					}
				}
				continue
			}
			if _, taken := p.leased[uid]; taken {
				continue
			}
			p.leased[uid] = struct{}{}
			p.mu.Unlock()
			// INVARIANT: UIDCount 1, so leasing this identity again returns at once;
			// Probe relies on that to confirm its descriptor while holding this uid.
			return &Identity{UID: uid, GID: runAs.GID, UIDCount: 1}, p.releaser(uid, runAs.GID), nil
		}
		if claimed {
			// Before the claim, so a caller that has stopped waiting touches
			// nothing and costs no helper run (#1206).
			if err := ctx.Err(); err != nil {
				p.mu.Unlock()
				return nil, noop, err
			}
			// Held as leased while its hook runs, so no other lease takes it and
			// none retries it at the same time.
			gid := p.quarantined[claim]
			tried := p.lastTried[claim]
			delete(p.quarantined, claim)
			p.leased[claim] = struct{}{}
			// Recorded at the start, not the end, so a run the caller cuts short
			// still counts against cancelledRetryInterval (#1229).
			p.lastStarted[claim] = p.now()
			p.mu.Unlock()
			retried[claim] = struct{}{}
			// INVARIANT: outside mu, like release's hook run, so a slow helper stalls
			// no other lease.
			if p.beforeRelease(ctx, claim, gid) {
				p.mu.Lock()
				delete(p.lastTried, claim)
				delete(p.lastStarted, claim)
				p.mu.Unlock()
				return &Identity{UID: claim, GID: runAs.GID, UIDCount: 1}, p.releaser(claim, runAs.GID), nil
			}
			if err := ctx.Err(); err != nil {
				// The caller stopped waiting mid-run: that says nothing of the uid,
				// so it goes back with its old last-try time rather than a new one
				// that would hold it back for another interval.
				p.quarantine(claim, gid, false, tried)
				return nil, noop, err
			}
			p.quarantine(claim, gid, false, p.now())
			continue
		}
		if quarantined == int(runAs.UIDCount) {
			p.mu.Unlock()
			return nil, noop, ErrUIDRangeQuarantined
		}
		// Taken under mu: a release after Unlock closes this very channel, so no
		// wakeup between the scan and the select is lost.
		wait := p.freed
		// A quarantined uid not yet due wakes this wait when it becomes due, since
		// nothing else would: no release or quarantine need happen, and the lease
		// would wait out its context although a retry is allowed by then (#1228).
		// Nil, which blocks for ever, when there is none.
		var due <-chan time.Time
		if haveDue {
			due = p.after(nextDue)
		}
		p.mu.Unlock()
		// A channel rather than sync.Cond, so the wait can also end on ctx.
		select {
		case <-ctx.Done():
			return nil, noop, ctx.Err()
		case <-wait:
		case <-due:
		}
	}
}

// releaser returns the release func for a lease of uid, which runs the
// before-release hook, retrying a failure, and then frees the uid or, if the
// hook never succeeded, quarantines it.
func (p *uidPool) releaser(uid, gid uint32) func() {
	return sync.OnceFunc(func() {
		// INVARIANT: the hook runs before p.release and outside mu, so uid is still
		// leased (no new run is under it) and the hook's exec stalls no other lease.
		if p.beforeRelease != nil {
			clean := false
			for range maxReleaseAttempts {
				if p.beforeRelease(context.Background(), uid, gid) {
					clean = true
					break
				}
			}
			if !clean {
				p.quarantine(uid, gid, true, p.now())
				return
			}
		}
		p.release(uid)
	})
}

// release returns uid to p and wakes every lease waiting for one.
func (p *uidPool) release(uid uint32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.leased, uid)
	close(p.freed)
	p.freed = make(chan struct{})
}

// retryDue reports whether a lease may run the hook on the quarantined uid: its
// last failed run is at least quarantineRetryInterval old, or there is none
// (#1206), and no lease started a run on it within cancelledRetryInterval
// (#1229). The caller holds p.mu.
func (p *uidPool) retryDue(uid uint32) bool {
	return p.untilDue(uid) == 0
}

// untilDue returns how long until the quarantined uid is due for a retry, never
// negative: the later of the rest of quarantineRetryInterval since its last
// failed run and the rest of cancelledRetryInterval since a lease last started
// a run on it. The caller holds p.mu.
func (p *uidPool) untilDue(uid uint32) time.Duration {
	var wait time.Duration
	if tried, ok := p.lastTried[uid]; ok {
		wait = max(wait, quarantineRetryInterval-p.now().Sub(tried))
	}
	if started, ok := p.lastStarted[uid]; ok {
		wait = max(wait, cancelledRetryInterval-p.now().Sub(started))
	}
	return wait
}

// quarantine takes a leased uid out of circulation until a hook run on it
// succeeds (#1168), and wakes every waiting lease, which may now find that its
// whole range is quarantined. gid is the gid its next helper run uses. announce
// is whether onQuarantine is told: true when a release quarantines the uid,
// false when a lease's failed retry puts a uid back, which is not news. tried is
// when the hook last failed on it, which starts its retry interval (#1206).
func (p *uidPool) quarantine(uid, gid uint32, announce bool, tried time.Time) {
	p.mu.Lock()
	delete(p.leased, uid)
	p.quarantined[uid] = gid
	p.lastTried[uid] = tried
	close(p.freed)
	p.freed = make(chan struct{})
	p.mu.Unlock()
	if announce && p.onQuarantine != nil {
		p.onQuarantine(uid)
	}
}
