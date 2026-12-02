package media

import (
	"io/fs"
	"math"
	"syscall"
)

// readableBy reports whether a process running as id, with no supplementary
// groups, would be allowed to open the file info describes for reading. It is
// the kernel's own mode check, restated so that Probe can refuse a file the
// child identity cannot read before it forks anything (#780).
//
// The order is the kernel's and is load-bearing: the owner class is decided by
// the owner bits alone, even when the other bits would allow what they deny, and
// the group class likewise. Groups are compared against id.GID only, because
// childCmd gives every child an explicit empty supplementary-group list.
//
// Two answers err towards letting ffprobe decide, which is what Probe did before
// this check existed. A uid of 0 is always readable, because the kernel lets a
// root child read whatever its mode says. An info without a *syscall.Stat_t —
// nothing openInRoot returns on the platforms this package builds for, but the
// assertion has to answer something — is readable too.
//
// What this cannot see is a POSIX ACL entry naming the child's uid, which could
// grant what the mode bits deny. Such a file is refused here though ffprobe
// could have read it. The cost of that is bounded: the scanner keeps the file's
// row and reports it, and the fix an operator applies — making the file
// readable by its mode — is the one ADR 0033 already asks for.
//
// Example: a 0640 file owned by 1000:2001 is readable by Identity{UID: 2001,
// GID: 2001} through its group bits, and not by Identity{UID: 1000, GID: 2001}
// if its owner bits were 0040 instead — the owner class wins.
func readableBy(info fs.FileInfo, id Identity) bool {
	if id.UID == 0 {
		return true
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	perm := info.Mode().Perm()
	switch {
	case st.Uid == id.UID:
		return perm&0o400 != 0
	case st.Gid == id.GID:
		return perm&0o040 != 0
	default:
		return perm&0o004 != 0
	}
}

// readableByEveryUID reports whether readableBy holds for every uid of the
// range id names: UID … UID+UIDCount-1 with id.GID, or the single uid UID when
// UIDCount is 0 or 1 (#1158).
//
// Probe judges against the whole range rather than the uid it happened to lease
// (#1111). Leasing is lowest-free-first, so a quiet scan always runs as the
// range's first uid and a busy one as a later one; a verdict that followed the
// leased uid would report the same 0600 file readable in one scan and unreadable
// in the next. A file only some uids can read is therefore refused for all runs.
//
// The loop runs in uint64 so that a range ending at the top of the uint32 space
// neither wraps back to uid 0 (always readable) nor loops forever; a uid past
// math.MaxUint32 is not a uid, and the range is cut off there.
//
// Example: a 0600 file owned by 2001 is readable by Identity{UID: 2001,
// GID: 2001, UIDCount: 1} and not by the same identity with UIDCount: 4, since
// 2002 falls through to the other bits.
func readableByEveryUID(info fs.FileInfo, id Identity) bool {
	count := max(uint64(id.UIDCount), 1)
	for u := uint64(id.UID); u < uint64(id.UID)+count && u <= math.MaxUint32; u++ {
		one := Identity{UID: uint32(u), GID: id.GID, UIDCount: 1}
		if !readableBy(info, one) {
			return false
		}
	}
	return true
}
