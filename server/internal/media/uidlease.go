package media

import (
	"context"
	"errors"
	"sync"
)

// maxReleaseAttempts is how many times a range lease's release runs the
// before-release hook, one run after another, before it gives up and
// quarantines the uid (#1168). A helper fails for a reason a second run can
// fix (a timeout under load, a pid limit that cleared); one that fails three
// times running is more likely being defeated by a leftover of the uid.
const maxReleaseAttempts = 3

// ErrUIDRangeQuarantined is what a lease returns when every uid of the range is
// quarantined and its helper still fails (#1168): no run can safely be given a
// uid, so waiting for one would only last until the caller's context ends.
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
	// mu guards leased, quarantined and freed.
	mu sync.Mutex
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
	// before any lease; nil for a pool built by newUIDPool.
	beforeRelease func(uid, gid uint32) bool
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
// before-release hook once on each quarantined uid of the range, lowest first
// and at most once per call, and takes the first whose run succeeds: that run is
// what returns a uid to the pool. When every uid of the range is quarantined and
// none has recovered, lease returns ErrUIDRangeQuarantined rather than waiting.
// The hook runs outside p.mu.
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
		// Walked in uint64 so a range ending at the top of uint32 cannot wrap
		// the loop variable; config.Validate already refuses a range past
		// 4294967294. Lowest free first, so a server running one child at a
		// time stays on UID alone, as before ranges existed.
		for u := uint64(runAs.UID); u < uint64(runAs.UID)+uint64(runAs.UIDCount); u++ {
			uid := uint32(u) //nolint:gosec // u stays within UID … UID+UIDCount-1, which a caller holds to a uint32
			if _, isQuarantined := p.quarantined[uid]; isQuarantined {
				quarantined++
				if _, done := retried[uid]; !done && !claimed {
					claim, claimed = uid, true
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
			// Held as leased while its hook runs, so no other lease takes it and
			// none retries it at the same time.
			gid := p.quarantined[claim]
			delete(p.quarantined, claim)
			p.leased[claim] = struct{}{}
			p.mu.Unlock()
			retried[claim] = struct{}{}
			// INVARIANT: outside mu, like release's hook run, so a slow helper stalls
			// no other lease.
			if p.beforeRelease(claim, gid) {
				return &Identity{UID: claim, GID: runAs.GID, UIDCount: 1}, p.releaser(claim, runAs.GID), nil
			}
			p.quarantine(claim, gid, false)
			continue
		}
		if quarantined == int(runAs.UIDCount) {
			p.mu.Unlock()
			return nil, noop, ErrUIDRangeQuarantined
		}
		// Taken under mu: a release after Unlock closes this very channel, so no
		// wakeup between the scan and the select is lost.
		wait := p.freed
		p.mu.Unlock()
		// A channel rather than sync.Cond, so the wait can also end on ctx.
		select {
		case <-ctx.Done():
			return nil, noop, ctx.Err()
		case <-wait:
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
				if p.beforeRelease(uid, gid) {
					clean = true
					break
				}
			}
			if !clean {
				p.quarantine(uid, gid, true)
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

// quarantine takes a leased uid out of circulation until a hook run on it
// succeeds (#1168), and wakes every waiting lease, which may now find that its
// whole range is quarantined. gid is the gid its next helper run uses. announce
// is whether onQuarantine is told: true when a release quarantines the uid,
// false when a lease's failed retry puts a uid back, which is not news.
func (p *uidPool) quarantine(uid, gid uint32, announce bool) {
	p.mu.Lock()
	delete(p.leased, uid)
	p.quarantined[uid] = gid
	close(p.freed)
	p.freed = make(chan struct{})
	p.mu.Unlock()
	if announce && p.onQuarantine != nil {
		p.onQuarantine(uid)
	}
}
