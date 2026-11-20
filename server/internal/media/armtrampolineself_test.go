// Tests for armTrampolineSelf, the one helper New, NewThumbnailer and
// NewSubtitleConverter call to resolve their trampoline and, when it is armed
// and the construction did not opt out, verify the memory ceiling through it
// before the trampoline is stored (issue #860).
//
// What these exist to pin is the gate between the two halves: resolution
// always happens, verification only when the resolved trampoline is armed and
// skipCheck is false, and a verification failure withdraws the trampoline
// rather than handing back one the ceiling was just shown not to work under.
//
// Package media, not media_test: armTrampolineSelf, trampoline and
// discardLogger (selfcheck_test.go's copy) are all unexported.
//
// Scenarios:
//  1. a zero limit arms nothing and verifies nothing — checks: the returned
//     trampoline equals trampoline{}, err is nil, and verify's call count is 0
//  2. a nonzero limit whose verify passes returns the armed trampoline it
//     verified — checks: err is nil, the returned trampoline is armed with
//     tr.limit equal to the limit passed in, verify's call count is 1, and the
//     trampoline verify received equals the one returned (self and limit)
//  3. a nonzero limit whose verify fails withdraws the trampoline — checks:
//     errors.Is(err, the sentinel verify returned), the returned trampoline
//     equals trampoline{}, and verify's call count is 1
//  4. a nonzero limit with skipCheck set returns the armed trampoline
//     unverified — checks: err is nil, the returned trampoline is armed with
//     tr.limit equal to the limit passed in, and verify's call count is 0
//
// Out of scope:
//   - os.Executable failing, the degraded path that returns an unarmed
//     trampoline from a nonzero limit — it cannot be forced from a test, and
//     resolveTrampolineSelf's own handling of it is not what this helper adds.
//   - What the real verify functions check — memoryceilingselfcheck_test.go
//     owns verifyProbeMemoryCeiling, verifyExtractMemoryCeiling and
//     verifyConvertMemoryCeiling.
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
	// armed() and limit), the returned error (nil or errors.Is the sentinel),
	// the number of times verify was called, and, when it was, that the
	// trampoline it received is the one returned.
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// limitBytes is the ceiling passed to armTrampolineSelf.
		limitBytes uint64
		// skipCheck is the skipCheck passed to armTrampolineSelf.
		skipCheck bool
		// verifyErr is what the fake verify returns.
		verifyErr error
		// wantArmed is whether the returned trampoline must be armed; when
		// false it must be the zero trampoline.
		wantArmed bool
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
			name:            "a nonzero limit whose verify passes returns the trampoline it verified",
			limitBytes:      testCeiling,
			wantArmed:       true,
			wantVerifyCalls: 1,
		},
		{
			name:            "a nonzero limit whose verify fails returns that error and no trampoline",
			limitBytes:      testCeiling,
			verifyErr:       errArmTrampolineVerifyFailed,
			wantArmed:       false,
			wantErr:         errArmTrampolineVerifyFailed,
			wantVerifyCalls: 1,
		},
		{
			name:            "a nonzero limit with skipCheck set returns the armed trampoline unverified",
			limitBytes:      testCeiling,
			skipCheck:       true,
			wantArmed:       true,
			wantVerifyCalls: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &recordingVerify{err: tc.verifyErr}
			tr, err := armTrampolineSelf(tc.limitBytes, discardLogger(), "test", tc.skipCheck, fake.verify)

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
			if tc.wantArmed && fake.calls[0] != tr {
				t.Errorf("verify received %+v, want the trampoline armTrampolineSelf returned, %+v",
					fake.calls[0], tr)
			}
		})
	}
}
