package media

import (
	"context"
	"sync"
)

// childUIDs is the one pool every child of this process leases its uid from
// (#1111). One pool rather than one per Prober or Thumbnailer: two pools over
// the same range would hand the same uid to a probe and a thumbnail running at
// once, which is exactly the sharing the range exists to prevent. On linux it
// kills whatever a run left under its uid before handing that uid on (#1112);
// see childUIDBeforeRelease.
var childUIDs = func() *uidPool {
	p := newUIDPool()
	p.beforeRelease = childUIDBeforeRelease
	return p
}()

// uidPool hands out the uids of an Identity's range, one per lease, so no two
// children running at the same time share a uid (#1111). A uid is either
// leased or free; nothing else is recorded, so leases of different ranges
// share the pool safely as long as the ranges themselves do not overlap.
type uidPool struct {
	// mu guards leased and freed.
	mu sync.Mutex
	// leased holds every uid currently out on a lease.
	leased map[uint32]struct{}
	// freed is closed, and replaced, whenever a uid is released, waking every
	// lease waiting for one; a waiter re-checks the range after it wakes.
	freed chan struct{}
	// beforeRelease, when set, runs on a range lease's release with the
	// leased uid and gid, before that uid goes back to the pool, so it still
	// belongs to the finished run alone (#1112). Set once, before any lease;
	// nil for a pool built by newUIDPool.
	beforeRelease func(uid, gid uint32)
}

// newUIDPool returns an empty pool.
func newUIDPool() *uidPool {
	return &uidPool{leased: map[uint32]struct{}{}, freed: make(chan struct{})}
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
// release is safe to call more than once: only the first call frees the uid,
// so a stray second call cannot free a uid another lease has since taken. On a
// range lease it runs p.beforeRelease first; a shared single uid never does,
// since killing what runs under it would hit the runs still sharing it.
func (p *uidPool) lease(ctx context.Context, runAs *Identity) (leased *Identity, release func(), err error) {
	noop := func() {}
	if runAs == nil {
		return nil, noop, nil
	}
	if runAs.UIDCount <= 1 {
		return &Identity{UID: runAs.UID, GID: runAs.GID, UIDCount: 1}, noop, nil
	}
	for {
		p.mu.Lock()
		// Walked in uint64 so a range ending at the top of uint32 cannot wrap
		// the loop variable; config.Validate already refuses a range past
		// 4294967294. Lowest free first, so a server running one child at a
		// time stays on UID alone, as before ranges existed.
		for u := uint64(runAs.UID); u < uint64(runAs.UID)+uint64(runAs.UIDCount); u++ {
			uid := uint32(u) //nolint:gosec // u stays within UID … UID+UIDCount-1, which a caller holds to a uint32
			if _, taken := p.leased[uid]; taken {
				continue
			}
			p.leased[uid] = struct{}{}
			p.mu.Unlock()
			// INVARIANT: UIDCount 1, so leasing this identity again returns at once;
			// Probe relies on that to confirm its descriptor while holding this uid.
			gid := runAs.GID
			return &Identity{UID: uid, GID: gid, UIDCount: 1}, sync.OnceFunc(func() {
				// INVARIANT: the hook runs before p.release and outside mu, so uid is still
				// leased (no new run is under it) and the hook's exec stalls no other lease.
				if p.beforeRelease != nil {
					p.beforeRelease(uid, gid)
				}
				p.release(uid)
			}), nil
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

// release returns uid to p and wakes every lease waiting for one.
func (p *uidPool) release(uid uint32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.leased, uid)
	close(p.freed)
	p.freed = make(chan struct{})
}
