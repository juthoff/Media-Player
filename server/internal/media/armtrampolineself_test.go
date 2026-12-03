// Tests for armTrampolineSelf, the one helper New, NewThumbnailer and
// NewSubtitleConverter call to resolve their trampoline and, when it is armed
// and the construction did not opt out, verify the memory ceiling through it
// before the trampoline is stored (issue #860).
//
// What these exist to pin is the gate between the two halves: resolution
// always happens, verification only when the resolved trampoline is armed and
// skipCheck is false, and a verification failure withdraws the trampoline
// rather than handing back one the ceiling was just shown not to work under.
// Since #1237 an armed trampoline also carries the RLIMIT_NPROC cap a child
// under a pool uid runs with, when the construction runs children under an
// identity (a non-nil runAs, #1251), and it carries the cap into verify, so the
// ceiling is proven under the same limits a real child gets.
//
// Package media, not media_test: armTrampolineSelf, trampoline,
// childProcessCap and discardLogger (selfcheck_test.go's copy) are all
// unexported, as are the trampoline fields scenario 5 reads.
//
// Scenarios:
//  1. a zero limit arms nothing and verifies nothing, whether or not a runAs
//     is given — checks: the returned trampoline equals trampoline{} (so
//     nproc is 0 too), err is nil, and verify's call count is 0
//  2. a nonzero limit whose verify passes returns the armed trampoline it
//     verified, with tr.nproc childProcessCap under a runAs and 0 without —
//     checks: err is nil, the returned trampoline is armed with
//     tr.limit equal to the limit passed in and tr.nproc as stated, verify's
//     call count is 1, the trampoline verify received carries that same
//     nproc, and it equals the one returned (self, limit and nproc)
//  3. a nonzero limit whose verify fails withdraws the trampoline — checks:
//     errors.Is(err, the sentinel verify returned), the returned trampoline
//     equals trampoline{}, verify's call count is 1, and verify received the
//     cap the runAs asked for
//  4. a nonzero limit with skipCheck set returns the armed trampoline
//     unverified, carrying the cap under a runAs and none without —
//     checks: err is nil, the returned trampoline is armed with tr.limit equal
//     to the limit passed in and tr.nproc as stated, and verify's call count
//     is 0
//  5. New, NewThumbnailer and NewSubtitleConverter ask for the cap exactly
//     when they run children under another identity — each built through its
//     *ForTest constructor (no self-check, so no child runs and this needs no
//     privilege) with a nonzero MemoryLimit, once with a RunAs and once
//     without. checks: the stored trampoline is armed, and its nproc is
//     childProcessCap with a RunAs and 0 without
//
// Out of scope:
//   - os.Executable failing, the degraded path that returns an unarmed
//     trampoline from a nonzero limit — it cannot be forced from a test, and
//     resolveTrampolineSelf's own handling of it is not what this helper adds.
//   - What the real verify functions check — memoryceilingselfcheck_test.go
//     owns verifyProbeMemoryCeiling, verifyExtractMemoryCeiling and
//     verifyConvertMemoryCeiling.
//   - That the cap actually lands on a child: memlimit's nproc_test.go proves
//     it unprivileged, and childprocesscap_linux_test.go under a pool uid as
//     root.
package media

import (
	"errors"
	"testing"
)

// errArmTrampolineVerifyFailed is the sentinel scenario 3's fake verify
// returns, so the test can prove armTrampolineSelf hands that error back
// unchanged rather than one of its own making.
var errArmTrampolineVerifyFailed = errors.New("fake memory-ceiling verify failed")

// recordingVerify is a fake verify callback that remembers every trampoline it
// was called with and answers each call with err.
type recordingVerify struct {
	// err is what every call returns.
	err error
	// calls holds the trampoline each call received, in call order.
	calls []trampoline
}

// verify is the func(trampoline) error armTrampolineSelf is handed: it records
// tr and returns r.err.
func (r *recordingVerify) verify(tr trampoline) error {
	r.calls = append(r.calls, tr)
	return r.err
}

// TestArmTrampolineSelf covers scenarios 1 to 4 in the file comment.
func TestArmTrampolineSelf(t *testing.T) {
	// Attributes checked: scenarios 1 to 4. The returned trampoline (whole, or
	// armed(), limit and nproc), the returned error (nil or errors.Is the
	// sentinel), the number of times verify was called, and, when it was, the
	// limit and nproc of the trampoline it received and that it is the one
	// returned.
	t.Parallel()

	// runAs is a configured child identity; armTrampolineSelf only reads
	// whether one is given, and nothing here starts a child under it.
	runAs := &Identity{UID: 2001, GID: 2001}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// limitBytes is the ceiling passed to armTrampolineSelf.
		limitBytes uint64
		// runAs is the child identity passed to armTrampolineSelf; nil for a
		// construction that runs children as the server's own uid.
		runAs *Identity
		// skipCheck is the skipCheck passed to armTrampolineSelf.
		skipCheck bool
		// verifyErr is what the fake verify returns.
		verifyErr error
		// wantArmed is whether the returned trampoline must be armed; when
		// false it must be the zero trampoline.
		wantArmed bool
		// wantNproc is the RLIMIT_NPROC cap an armed trampoline must carry,
		// both the one returned (when wantArmed) and the one verify received
		// (when it was called).
		wantNproc uint64
		// wantErr is the sentinel the returned error must unwrap to; nil
		// means the error must be nil.
		wantErr error
		// wantVerifyCalls is how many times verify must have been called.
		wantVerifyCalls int
	}{
		{
			name:            "a zero limit arms nothing and never verifies",
			limitBytes:      0,
			wantArmed:       false,
			wantVerifyCalls: 0,
		},
		{
			name:            "a zero limit arms nothing even when the process cap is asked for",
			limitBytes:      0,
			runAs:           runAs,
			wantArmed:       false,
			wantVerifyCalls: 0,
		},
		{
			name:            "a nonzero limit whose verify passes returns the trampoline it verified",
			limitBytes:      testCeiling,
			wantArmed:       true,
			wantNproc:       0,
			wantVerifyCalls: 1,
		},
		{
			name:            "a nonzero limit with the process cap asked for verifies and returns it capped",
			limitBytes:      testCeiling,
			runAs:           runAs,
			wantArmed:       true,
			wantNproc:       childProcessCap,
			wantVerifyCalls: 1,
		},
		{
			name:            "a nonzero limit whose verify fails returns that error and no trampoline",
			limitBytes:      testCeiling,
			runAs:           runAs,
			verifyErr:       errArmTrampolineVerifyFailed,
			wantArmed:       false,
			wantNproc:       childProcessCap,
			wantErr:         errArmTrampolineVerifyFailed,
			wantVerifyCalls: 1,
		},
		{
			name:            "a nonzero limit with skipCheck set returns the armed trampoline unverified",
			limitBytes:      testCeiling,
			skipCheck:       true,
			wantArmed:       true,
			wantNproc:       0,
			wantVerifyCalls: 0,
		},
		{
			name:            "a nonzero limit with skipCheck set still carries the process cap asked for",
			limitBytes:      testCeiling,
			runAs:           runAs,
			skipCheck:       true,
			wantArmed:       true,
			wantNproc:       childProcessCap,
			wantVerifyCalls: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &recordingVerify{err: tc.verifyErr}
			tr, err := armTrampolineSelf(tc.limitBytes, discardLogger(), "test", tc.runAs, tc.skipCheck, fake.verify)

			if tc.wantErr == nil {
				if err != nil {
					t.Errorf("armTrampolineSelf() error = %v, want nil", err)
				}
			} else if !errors.Is(err, tc.wantErr) {
				t.Errorf("armTrampolineSelf() error = %v, want it to unwrap to %v", err, tc.wantErr)
			}

			if tc.wantArmed {
				if !tr.armed() {
					t.Errorf("armTrampolineSelf() = %+v, want an armed trampoline", tr)
				}
				if tr.limit != tc.limitBytes {
					t.Errorf("armTrampolineSelf().limit = %d, want the limit passed in, %d", tr.limit, tc.limitBytes)
				}
				if tr.nproc != tc.wantNproc {
					t.Errorf("armTrampolineSelf(runAs=%+v).nproc = %d, want %d", tc.runAs, tr.nproc, tc.wantNproc)
				}
			} else if tr != (trampoline{}) {
				t.Errorf("armTrampolineSelf() = %+v, want the zero trampoline", tr)
			}

			if got := len(fake.calls); got != tc.wantVerifyCalls {
				t.Fatalf("verify was called %d times, want %d", got, tc.wantVerifyCalls)
			}
			if tc.wantVerifyCalls == 0 {
				return
			}
			// verify only ever runs on an armed trampoline carrying the limit
			// passed in, whether or not it then passes.
			if got := fake.calls[0]; !got.armed() || got.limit != tc.limitBytes {
				t.Errorf("verify received %+v, want an armed trampoline with limit %d", got, tc.limitBytes)
			}
			// The cap is set before verify runs, so the ceiling is proven under
			// the limits a real child gets (#1237).
			if got := fake.calls[0].nproc; got != tc.wantNproc {
				t.Errorf("verify received nproc %d, want %d: the self-check must run under the same "+
					"process cap as a real child", got, tc.wantNproc)
			}
			if tc.wantArmed && fake.calls[0] != tr {
				t.Errorf("verify received %+v, want the trampoline armTrampolineSelf returned, %+v",
					fake.calls[0], tr)
			}
		})
	}
}

// TestConstructorsCapProcessesUnderRunAs covers scenario 5 in the file
// comment.
func TestConstructorsCapProcessesUnderRunAs(t *testing.T) {
	// Attributes checked: the stored trampoline's armed() and nproc.
	t.Parallel()

	binary, _ := exitingBinary(t, "ffmpeg", "", "", 0)
	// runAs is never used to start a child here: every constructor below
	// skips its self-checks, so it needs no privilege.
	runAs := &Identity{UID: 2001, GID: 2001}

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// build constructs through the *ForTest constructor and returns the
		// trampoline it stored.
		build func(runAs *Identity) (trampoline, error)
		// runAs is the identity handed to the constructor.
		runAs *Identity
		// wantNproc is the cap the stored trampoline must carry.
		wantNproc uint64
	}{
		{
			name: "New under a RunAs caps the child's processes",
			build: func(runAs *Identity) (trampoline, error) {
				p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), MemoryLimit: testCeiling, RunAs: runAs})
				if err != nil {
					return trampoline{}, err
				}
				return p.trampoline, nil
			},
			runAs:     runAs,
			wantNproc: childProcessCap,
		},
		{
			name: "New without a RunAs leaves the process limit alone",
			build: func(runAs *Identity) (trampoline, error) {
				p, err := NewForTest(Options{Binary: binary, Logger: discardLogger(), MemoryLimit: testCeiling, RunAs: runAs})
				if err != nil {
					return trampoline{}, err
				}
				return p.trampoline, nil
			},
			runAs:     nil,
			wantNproc: 0,
		},
		{
			name: "NewThumbnailer under a RunAs caps the child's processes",
			build: func(runAs *Identity) (trampoline, error) {
				th, err := NewThumbnailerForTest(ThumbnailOptions{Binary: binary, Logger: discardLogger(), MemoryLimit: testCeiling, RunAs: runAs})
				if err != nil {
					return trampoline{}, err
				}
				return th.trampoline, nil
			},
			runAs:     runAs,
			wantNproc: childProcessCap,
		},
		{
			name: "NewThumbnailer without a RunAs leaves the process limit alone",
			build: func(runAs *Identity) (trampoline, error) {
				th, err := NewThumbnailerForTest(ThumbnailOptions{Binary: binary, Logger: discardLogger(), MemoryLimit: testCeiling, RunAs: runAs})
				if err != nil {
					return trampoline{}, err
				}
				return th.trampoline, nil
			},
			runAs:     nil,
			wantNproc: 0,
		},
		{
			name: "NewSubtitleConverter under a RunAs caps the child's processes",
			build: func(runAs *Identity) (trampoline, error) {
				c, err := NewSubtitleConverterForTest(SubtitleConverterOptions{Binary: binary, Logger: discardLogger(), MemoryLimit: testCeiling, RunAs: runAs})
				if err != nil {
					return trampoline{}, err
				}
				return c.trampoline, nil
			},
			runAs:     runAs,
			wantNproc: childProcessCap,
		},
		{
			name: "NewSubtitleConverter without a RunAs leaves the process limit alone",
			build: func(runAs *Identity) (trampoline, error) {
				c, err := NewSubtitleConverterForTest(SubtitleConverterOptions{Binary: binary, Logger: discardLogger(), MemoryLimit: testCeiling, RunAs: runAs})
				if err != nil {
					return trampoline{}, err
				}
				return c.trampoline, nil
			},
			runAs:     nil,
			wantNproc: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tr, err := tc.build(tc.runAs)
			if err != nil {
				t.Fatalf("constructor error = %v, want nil: no self-check runs", err)
			}

			if !tr.armed() {
				t.Fatalf("stored trampoline = %+v, want it armed by the nonzero MemoryLimit", tr)
			}
			if tr.nproc != tc.wantNproc {
				t.Errorf("stored trampoline nproc = %d, want %d: the cap applies exactly when children "+
					"run under another identity (#1237)", tr.nproc, tc.wantNproc)
			}
		})
	}
}
