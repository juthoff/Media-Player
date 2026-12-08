//go:build unix

// Tests for ForeignOwner, the owner rule internal/scanner holds a cache
// directory to before it writes or sweeps, internal/api before it serves from
// one, and internal/storage holds the data directory and the index files to
// before it boots.
//
// Build-tagged because the predicate's input is a *syscall.Stat_t, which only
// unix has: a row for it in an untagged file would not compile on Windows, and
// an owner decides nothing there anyway.
//
// A table over Sys() values rather than staged directories. A directory owned
// by a third uid is exactly what a test process cannot create, and a root
// runner would ignore one, so the only way to put that row in front of the
// predicate at all is to hand it the *syscall.Stat_t a stat of one would have
// returned. The same goes for the fail-closed rows, which no stat on any unix
// hands back.
//
// Scenarios:
//  1. the predicate lets this process and root through and refuses anybody
//     else, failing closed on anything that is not a non-nil *syscall.Stat_t —
//     checks: the foreign flag for an owner that is this process's euid, root
//     and a third uid, the uid handed back for that third owner, and the
//     foreign flag for a nil Sys(), a value of another type, a Stat_t value
//     that is not a pointer, and a nil *syscall.Stat_t
//
// Out of scope:
//   - What each caller does with the answer: the scanner's warning and empty
//     pass, the handler's 500, and the boot refusal are tested where they are
//     made.
package cachefile_test

import (
	"os"
	"syscall"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/cachefile"
)

// otherUID returns a uid that is neither this process's euid nor root's, for
// the row that needs an owner who is somebody else.
//
// Derived from the euid rather than written as a literal, so the row built on
// it means the same thing on a root runner, where the euid is 0, as on a
// developer machine, where any fixed number might happen to be the account
// running the tests.
func otherUID() uint32 {
	euid := uint32(os.Geteuid())
	for _, candidate := range []uint32{euid + 1, euid + 2} {
		if candidate != 0 && candidate != euid {
			return candidate
		}
	}
	// Unreachable: neither candidate is the euid, and at most one of two
	// consecutive values can wrap to 0.
	return 1
}

// TestForeignOwner covers scenario 1 of the file header.
func TestForeignOwner(t *testing.T) {
	t.Parallel()

	euid := uint32(os.Geteuid())
	third := otherUID()

	tests := []struct {
		// name is the subtest's title.
		name string
		// sys is what fs.FileInfo.Sys() would hand the predicate.
		sys any
		// wantForeign is the verdict the row expects.
		wantForeign bool
		// checkUID says whether the returned uid is part of the row's contract.
		// It is only on the foreign row with a real owner: on the rows that are
		// let through the uid is read by nobody, and on the fail-closed rows
		// there is no owner to report.
		checkUID bool
		// wantUID is the owner the row expects back when checkUID is set.
		wantUID uint32
		// why says what the row buys for each caller, and goes into the failure
		// message.
		why string
	}{
		{
			name:        "an owner that is this process is not foreign",
			sys:         &syscall.Stat_t{Uid: euid},
			wantForeign: false,
			why: "the false-refusal guard. It is the directory this server's own MkdirAll " +
				"created: answering true leaves every install without thumbnails or subtitles, " +
				"serves none of them, and on the data directory is a restart loop on every install",
		},
		{
			name:        "an owner that is root is not foreign",
			sys:         &syscall.Stat_t{Uid: 0},
			wantForeign: false,
			why: "the add-on's /data is created by the supervisor as root, and root can replace " +
				"anything on the machine whoever owns the directory — refusing it buys nothing " +
				"and stops every add-on install from booting",
		},
		{
			name:        "an owner that is a third uid is foreign and names that uid",
			sys:         &syscall.Stat_t{Uid: third},
			wantForeign: true,
			checkUID:    true,
			wantUID:     third,
			why: "the case issues 138, 705 and 708 are about: whoever owns the directory can chmod " +
				"it back open after this server narrowed it, and can swap a cached file under its " +
				"id, so the mode check alone vouches for nothing. The uid goes into the scan's " +
				"warning, the handler's 500 record and the boot refusal so an operator knows whose " +
				"directory it is",
		},
		{
			name:        "a nil Sys value fails closed",
			sys:         nil,
			wantForeign: true,
			why: "an owner that could not be determined is not an owner that is fine — the same " +
				"stance openSigningKey takes for the key beside the index",
		},
		{
			name:        "a value that is not a Stat_t fails closed",
			sys:         "not a stat",
			wantForeign: true,
			why: "a filesystem or platform that hands back something else has told this server " +
				"nothing about the owner, and letting it through is the open branch the check exists " +
				"to remove",
		},
		{
			name:        "a Stat_t value rather than a pointer fails closed",
			sys:         syscall.Stat_t{Uid: euid},
			wantForeign: true,
			why: "carries this process's own uid, so a predicate that read the owner out of any " +
				"Stat_t-shaped value would let it through — what Sys() returns on unix is a pointer, " +
				"and the assertion is on exactly that type",
		},
		{
			name:        "a nil Stat_t pointer fails closed",
			sys:         (*syscall.Stat_t)(nil),
			wantForeign: true,
			why: "the right type with nothing behind it: a predicate that asserted the type and then " +
				"dereferenced would panic the scan or the handler, and one that treated it as uid 0 " +
				"would let it through",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the foreign flag ForeignOwner returns and, on
			// the row with a third owner, the uid it hands back.
			t.Parallel()

			uid, foreign := cachefile.ForeignOwner(tc.sys)

			if foreign != tc.wantForeign {
				t.Fatalf("ForeignOwner(%#v) = _, %t, want %t (euid %d): %s",
					tc.sys, foreign, tc.wantForeign, euid, tc.why)
			}
			if tc.checkUID && uid != tc.wantUID {
				t.Errorf("ForeignOwner(%#v) = %d, _, want %d: %s", tc.sys, uid, tc.wantUID, tc.why)
			}
		})
	}
}
