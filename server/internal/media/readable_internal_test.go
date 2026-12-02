//go:build unix

// Tests for readableBy (#780): the kernel's own read-permission decision for a
// file, taken on the mode and ownership this package already fstat'd, for a
// child running as an Identity with no supplementary groups.
//
// Since #717 every ffprobe runs as Options.RunAs, and on linux the child's
// re-open of /dev/fd/3 is checked against the inode's mode as that identity.
// A file it cannot read used to come back as ErrProbeDescriptorUnusable, which
// internal/scanner reads as a broken deployment and stops the whole root for.
// readableBy is what lets Probe tell that one file apart before it forks.
//
// Package media, not media_test: readableBy is unexported. The FileInfo is a
// stub so that ownership can be any uid and gid without root; the unix build
// constraint is syscall.Stat_t's, whose Uid and Gid are uint32 on every unix
// this repository builds for.
//
// Scenarios:
//  1. the owner class decides for the file's owner — checks: the result for
//     an owner match with 0400 set (true), with no read bit at all (false),
//     and with only 0004 set (false: the kernel picks one class and does not
//     fall through to the next)
//  2. the group class decides for a non-owner in the file's group — checks:
//     the result with 0040 set (true) and without it, even with 0400 set
//     (false)
//  3. the other class decides for everyone else — checks: the result with
//     0004 set (true) and with only 0400 and 0040 set (false)
//  4. uid 0 reads anything — checks: the result for a 0000 file owned by
//     someone else (true)
//  5. a FileInfo whose Sys() is not a *syscall.Stat_t is assumed readable —
//     checks: the result for Sys() nil, even at mode 0000 (true): with no
//     ownership to compare there is nothing to refuse on, and the child's own
//     open still decides
//  6. readableByEveryUID judges a whole uid range (#1158) — checks: a single
//     uid, UIDCount 0 and UIDCount 1 agree with readableBy; a range where only
//     one uid (the first or the last) can read is refused; group or other bits
//     that admit every uid pass; uid 0 inside a range does not excuse the rest;
//     a range at the top of the uint32 space does not wrap to uid 0
//
// Out of scope:
//   - Supplementary groups and ACLs: childCmd gives the child no supplementary
//     groups, and an ACL is the kernel's to apply when the child opens the
//     file; readableBy decides only on the mode bits.
//   - What Probe does with the answer, which readable_test.go covers through
//     the exported surface.
package media

import (
	"io/fs"
	"syscall"
	"testing"
	"time"
)

// stubFileInfo is an fs.FileInfo whose mode and Sys() a scenario chooses, so
// ownership can be anything without a file on disk that root would have to
// chown.
type stubFileInfo struct {
	// mode is what Mode returns.
	mode fs.FileMode
	// sys is what Sys returns: a *syscall.Stat_t carrying the owner, or nil.
	sys any
}

// Name returns a fixed name; readableBy does not read it.
func (s stubFileInfo) Name() string { return "Das Boot.mp4" }

// Size returns zero; readableBy does not read it.
func (s stubFileInfo) Size() int64 { return 0 }

// Mode returns the scenario's chosen mode.
func (s stubFileInfo) Mode() fs.FileMode { return s.mode }

// ModTime returns the zero time; readableBy does not read it.
func (s stubFileInfo) ModTime() time.Time { return time.Time{} }

// IsDir reports false: every probed file is a regular file.
func (s stubFileInfo) IsDir() bool { return false }

// Sys returns the scenario's chosen underlying value.
func (s stubFileInfo) Sys() any { return s.sys }

// ownedBy is a *syscall.Stat_t naming uid and gid as the file's owner.
func ownedBy(uid, gid uint32) *syscall.Stat_t {
	return &syscall.Stat_t{Uid: uid, Gid: gid}
}

// TestReadableBy covers scenarios 1 to 5 in the file header.
func TestReadableBy(t *testing.T) {
	t.Parallel()

	// child is the identity every case asks about, except the root one.
	child := Identity{UID: 2001, GID: 3001}

	tests := []struct {
		// name is the subtest's name.
		name string
		// info is the file as fstat'd.
		info fs.FileInfo
		// id is the child identity asked about.
		id Identity
		// want is whether that identity may read the file.
		want bool
	}{
		{
			name: "the owner reads a file with the owner read bit",
			info: stubFileInfo{mode: 0o400, sys: ownedBy(2001, 9999)},
			id:   child,
			want: true,
		},
		{
			name: "the owner cannot read a file with no read bit",
			info: stubFileInfo{mode: 0o200, sys: ownedBy(2001, 9999)},
			id:   child,
			want: false,
		},
		{
			// The kernel picks the owner class and stops there: an owner
			// denied by 0400's absence is denied, whatever the other bits
			// would allow anyone else.
			name: "the owner cannot read a file only others may read",
			info: stubFileInfo{mode: 0o004, sys: ownedBy(2001, 3001)},
			id:   child,
			want: false,
		},
		{
			name: "a group member reads a file with the group read bit",
			info: stubFileInfo{mode: 0o040, sys: ownedBy(9999, 3001)},
			id:   child,
			want: true,
		},
		{
			name: "a group member cannot read a file only its owner and others may read",
			info: stubFileInfo{mode: 0o404, sys: ownedBy(9999, 3001)},
			id:   child,
			want: false,
		},
		{
			name: "anyone else reads a file with the other read bit",
			info: stubFileInfo{mode: 0o004, sys: ownedBy(9999, 9999)},
			id:   child,
			want: true,
		},
		{
			// The add-on's case: a 0600 or 0640 library file the server can
			// read and nobody cannot.
			name: "anyone else cannot read a file only its owner and group may read",
			info: stubFileInfo{mode: 0o640, sys: ownedBy(9999, 9999)},
			id:   child,
			want: false,
		},
		{
			name: "uid 0 reads a file with no permission bits at all",
			info: stubFileInfo{mode: 0o000, sys: ownedBy(9999, 9999)},
			id:   Identity{UID: 0, GID: 0},
			want: true,
		},
		{
			name: "a FileInfo with no ownership to compare is assumed readable",
			info: stubFileInfo{mode: 0o000, sys: nil},
			id:   child,
			want: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: readableBy's return.
			t.Parallel()

			if got := readableBy(tc.info, tc.id); got != tc.want {
				t.Errorf("readableBy(mode %#o, owner %+v, id %+v) = %t, want %t",
					tc.info.Mode().Perm(), tc.info.Sys(), tc.id, got, tc.want)
			}
		})
	}
}

// TestReadableByEveryUID covers scenario 6 in the file header.
func TestReadableByEveryUID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's name.
		name string
		// info is the file as fstat'd.
		info fs.FileInfo
		// id is the configured range asked about.
		id Identity
		// want is whether every uid of the range may read the file.
		want bool
	}{
		{
			name: "a single uid that owns the file reads it",
			info: stubFileInfo{mode: 0o600, sys: ownedBy(2001, 9999)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 1},
			want: true,
		},
		{
			name: "UIDCount 0 is the single uid, so the owner reads a 0600 file",
			info: stubFileInfo{mode: 0o600, sys: ownedBy(2001, 9999)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 0},
			want: true,
		},
		{
			name: "UIDCount 0 refuses what the single uid cannot read",
			info: stubFileInfo{mode: 0o600, sys: ownedBy(9999, 9999)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 0},
			want: false,
		},
		{
			name: "UIDCount 1 refuses what the single uid cannot read",
			info: stubFileInfo{mode: 0o600, sys: ownedBy(9999, 9999)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 1},
			want: false,
		},
		{
			name: "a range where only the owner uid can read refuses",
			info: stubFileInfo{mode: 0o600, sys: ownedBy(2001, 9999)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 4},
			want: false,
		},
		{
			name: "a range whose last uid is the only one that can read refuses",
			info: stubFileInfo{mode: 0o600, sys: ownedBy(2004, 9999)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 4},
			want: false,
		},
		{
			name: "a range reads a file through the group bits",
			info: stubFileInfo{mode: 0o640, sys: ownedBy(9999, 3001)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 4},
			want: true,
		},
		{
			name: "a range reads a file through the other bits",
			info: stubFileInfo{mode: 0o604, sys: ownedBy(2001, 9999)},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 4},
			want: true,
		},
		{
			name: "a range containing uid 0 still judges its other uids",
			info: stubFileInfo{mode: 0o000, sys: ownedBy(9999, 9999)},
			id:   Identity{UID: 0, GID: 0, UIDCount: 2},
			want: false,
		},
		{
			name: "uid 0 alone reads any mode",
			info: stubFileInfo{mode: 0o000, sys: ownedBy(9999, 9999)},
			id:   Identity{UID: 0, GID: 0, UIDCount: 1},
			want: true,
		},
		{
			name: "a range at the top of the uid space does not wrap to uid 0",
			info: stubFileInfo{mode: 0o000, sys: ownedBy(9999, 9999)},
			id:   Identity{UID: 4294967295, GID: 1, UIDCount: 3},
			want: false,
		},
		{
			name: "a FileInfo with no ownership is readable across a range",
			info: stubFileInfo{mode: 0o000, sys: nil},
			id:   Identity{UID: 2001, GID: 3001, UIDCount: 4},
			want: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: readableByEveryUID's return.
			t.Parallel()

			if got := readableByEveryUID(tc.info, tc.id); got != tc.want {
				t.Errorf("readableByEveryUID(mode %#o, owner %+v, id %+v) = %t, want %t",
					tc.info.Mode().Perm(), tc.info.Sys(), tc.id, got, tc.want)
			}
		})
	}
}
