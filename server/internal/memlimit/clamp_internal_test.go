// Tests for clampRequestedLimit, the arithmetic clampedRlimit's Getrlimit clamp
// runs against a real syscall.Rlimit, pulled out on its own so it can be
// driven directly rather than only by staging a real pre-existing rlimit on
// the test runner itself, and for clampedRlimit itself against this process's
// own limit (scenario 6).
//
// Package memlimit, not memlimit_test: both are unexported, and no exported
// entry point exercises clampRequestedLimit in isolation from a real Getrlimit —
// memlimit_test.go's own "Out of scope" note is why that file cannot cover
// this. #212's review caught a real bug here (the clamp could silently raise
// an operator's tighter pre-existing soft RLIMIT_AS back up to the requested
// ceiling) and it was verified fixed by hand, once, against a real linux/arm64
// container; this file is what makes that fix a repeatable, CI-checkable
// property instead of a claim resting on that one manual run.
//
// Scenarios:
//  1. neither the existing soft nor hard limit is tighter than requested —
//     checks: both returned values equal requested unchanged
//  2. the existing soft limit is tighter than requested, the hard limit is
//     not — checks: soft comes back at curSoft, hard still at requested. This
//     is the exact shape of #212's own bug: a naive clamp that only ever
//     narrowed hard, or that re-widened soft to requested regardless of
//     curSoft, would return requested for both here instead
//  3. the existing hard limit is tighter than requested, the soft limit is
//     not — checks: hard comes back at curHard, and soft is pulled down to
//     curHard too, even though curSoft alone never demanded it — proving the
//     second, cross clamp (soft against the now-final hard) actually runs,
//     not only the first one against curSoft
//  4. both existing limits are tighter than requested, and by different
//     amounts — checks: each returned value tracks its own tighter operand
//  5. #212's own manually-verified Docker scenario, reproduced as a table
//     case rather than left to a one-time run: a pre-existing 768 MiB soft
//     ulimit with no tighter hard limit, and a 512 MiB request, correctly
//     yields 512 MiB applied — checks: the returned pair equals requested
//     unchanged, since curSoft here is looser than requested rather than
//     tighter and neither clamp should touch it
//  6. clampedRlimit(RLIMIT_AS, n), the one Getrlimit-then-clamp sequence
//     Dispatch's RLIMIT_AS ceiling and setNprocCap share (#1250), is exactly
//     clampRequestedLimit(n, own soft, own hard) for this process's own
//     RLIMIT_AS, table-driven over a cap of 1, at and below the own soft
//     limit, at the own hard limit and unlimited — checks: the returned Cur
//     and Max. Read-only, so it runs on every GOOS: darwin answers Getrlimit
//     for RLIMIT_AS even though it refuses Setrlimit. The RLIMIT_NPROC side is
//     pinned on linux through nprocSoftCap (nproc_linux_internal_test.go)
package memlimit

import (
	"math"
	"syscall"
	"testing"
)

// TestClampRequestedLimit covers all four scenarios above in one table: each
// case names its own tighter-soft, tighter-hard, or neither/both shape, and
// the assertion is the same for all of them — the returned pair equals what
// the case says it should.
func TestClampRequestedLimit(t *testing.T) {
	t.Parallel()

	const unbounded = ^uint64(0) // RLIM_INFINITY, as Getrlimit reports it.

	tests := []struct {
		name                        string
		requested, curSoft, curHard uint64
		wantSoft, wantHard          uint64
	}{
		{
			name:      "neither existing limit is tighter",
			requested: 512 << 20, curSoft: unbounded, curHard: unbounded,
			wantSoft: 512 << 20, wantHard: 512 << 20,
		},
		{
			name:      "existing soft limit is tighter",
			requested: 512 << 20, curSoft: 256 << 20, curHard: unbounded,
			wantSoft: 256 << 20, wantHard: 512 << 20,
		},
		{
			name:      "existing hard limit is tighter, and pulls soft down with it",
			requested: 512 << 20, curSoft: unbounded, curHard: 256 << 20,
			wantSoft: 256 << 20, wantHard: 256 << 20,
		},
		{
			name:      "both existing limits are tighter, by different amounts",
			requested: 512 << 20, curSoft: 384 << 20, curHard: 256 << 20,
			wantSoft: 256 << 20, wantHard: 256 << 20,
		},
		{
			// #212's own verified-by-hand Docker scenario: a pre-existing 768
			// MiB soft ulimit, no tighter hard limit, and a 512 MiB request
			// correctly yields 512 MiB applied — soft is not tighter than
			// requested here, so neither clamp should touch it.
			name:      "existing soft limit looser than requested is left alone",
			requested: 512 << 20, curSoft: 768 << 20, curHard: unbounded,
			wantSoft: 512 << 20, wantHard: 512 << 20,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gotSoft, gotHard := clampRequestedLimit(tc.requested, tc.curSoft, tc.curHard)
			if gotSoft != tc.wantSoft || gotHard != tc.wantHard {
				t.Errorf("clampRequestedLimit(%d, %d, %d) = (%d, %d), want (%d, %d)",
					tc.requested, tc.curSoft, tc.curHard, gotSoft, gotHard, tc.wantSoft, tc.wantHard)
			}
		})
	}
}

// TestClampedRlimit covers scenario 6.
func TestClampedRlimit(t *testing.T) {
	t.Parallel()

	var own syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_AS, &own); err != nil {
		t.Fatalf("Getrlimit(RLIMIT_AS) = %v", err)
	}

	type row struct {
		// name is the subtest's plain-English scenario.
		name string
		// requested is the limit handed to clampedRlimit.
		requested uint64
	}
	tests := []row{
		{name: "a limit of 1 is kept", requested: 1},
		{name: "a limit at the own soft limit", requested: own.Cur},
		{name: "a limit at the own hard limit", requested: own.Max},
		{name: "an unlimited request", requested: math.MaxUint64},
	}
	if own.Cur >= 2 {
		tests = append(tests, row{name: "a limit one below the own soft limit", requested: own.Cur - 1})
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned Cur and Max.
			t.Parallel()

			wantSoft, wantHard := clampRequestedLimit(tc.requested, own.Cur, own.Max)
			got := clampedRlimit(syscall.RLIMIT_AS, tc.requested)
			if got.Cur != wantSoft || got.Max != wantHard {
				t.Errorf("clampedRlimit(RLIMIT_AS, %d) = {%d %d}, want {%d %d} under this process's own "+
					"RLIMIT_AS %d %d (soft hard)", tc.requested, got.Cur, got.Max, wantSoft, wantHard, own.Cur, own.Max)
			}
		})
	}
}
