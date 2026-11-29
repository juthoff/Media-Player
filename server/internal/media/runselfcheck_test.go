// Tests for runSelfCheck, the runner behind the argv half of selfcheck.go —
// verifyProbeArgv and verifyExtractArgv, the two checks #208 added so that an
// ffprobe or ffmpeg which rejects this package's own resource bounds is found at
// startup rather than once per file for the rest of the deployment's life.
//
// What is tested here is how a failed run is *reported*, which is the part an
// operator actually reads. There are three shapes and they are not
// interchangeable: a binary that printed a diagnostic gets to say which flag it
// did not recognise, a binary that failed silently is named by its exit status,
// and a binary that never answered is named by the timeout rather than by an
// exit code it never produced. Collapsing any two of them leaves an operator
// guessing between "pin a different ffmpeg build" and "the binary is wedged".
//
// media_test.go's TestNewArgvSelfCheck and thumbnail_test.go's
// TestNewThumbnailerArgvSelfCheck already cover the first shape through New and
// NewThumbnailer, which is where a caller meets it; this file is the other two,
// which no construction-time scenario reaches.
//
// Package media, not media_test: runSelfCheck is unexported. The fakes are
// selfcheck_test.go's — a #!/bin/sh script in t.TempDir(), for the reason that
// file's own header gives.
//
// Scenarios:
//  1. a binary that rejects the argv is reported with its own first line —
//     checks: that the error unwraps to the sentinel it was given, and that its
//     text carries both the binary's path and the diagnostic it printed
//  2. a binary that fails with nothing on stderr is reported by its exit status
//     — checks: the same unwrapping, that the text carries the binary's path,
//     and that it carries the exit status in place of a diagnostic there was
//     none of
//  3. a binary that never answers is reported as a timeout — checks: that the
//     error unwraps to both the sentinel and context.DeadlineExceeded, and that
//     its text is exactly "<sentinel>: <binary> did not answer a self-test run
//     within <selfCheckTimeout>: context deadline exceeded", naming the timeout
//     rather than a status (pinned byte for byte ahead of issue #1090)
//  4. a silent failure keeps the child's own error in the chain, for each of
//     the three checks that report one — runSelfCheck, verifyConvertArgv and
//     runTrampolineSelfCheck (issue #980) — checks: that the error unwraps to
//     the check's sentinel, that errors.As finds an *exec.ExitError in it, and
//     that the ExitError's ExitCode is the fake's own status. Formatting the
//     cause with %v rather than %w flattens it into text and fails this
//
// Out of scope:
//   - Which flags each check runs, which memoryceilingselfcheck_test.go's
//     scenario 6 and the two construction-time argv scenarios pin.
//   - runTrampolineSelfCheck and runDescriptorSelfCheck, the other two runners
//     in this file, which memoryceilingselfcheck_test.go and selfcheck_test.go
//     own — beyond scenario 4, which holds the three silent-failure paths to
//     one rule in one place.
package media

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestRunSelfCheckReportsAFailedRun covers scenarios 1 and 2 in the file header.
func TestRunSelfCheckReportsAFailedRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// stderr is what the fake prints, and exit its status.
		stderr string
		exit   int
		// wantInMessage is the text the reported error has to carry beyond the
		// binary's own path.
		wantInMessage string
	}{
		{
			// The shape #208 is actually about: an ffmpeg build too old for one
			// of probeArgs' three resource bounds says so, and there is no more
			// structured signal than this line to say which.
			// Worded without the apostrophes a real ffmpeg puts around the
			// flag name: exitingBinary interpolates this into a single-quoted
			// sh string with no escaping, so one here would break the fake
			// rather than fail the assertion.
			name:          "a rejected flag is quoted back",
			stderr:        "Unrecognized option max_alloc.\nError splitting the argument list.\n",
			exit:          1,
			wantInMessage: "Unrecognized option max_alloc.",
		},
		{
			// A build that fails without printing anything leaves the exit
			// status as the only fact there is. Reporting nothing at all here
			// would give an operator a sentinel and no reason for it.
			name:          "a silent failure is named by its exit status",
			stderr:        "",
			exit:          1,
			wantInMessage: "exit status 1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the error unwraps to the sentinel it was
			// given, and the two things its text has to carry — the binary's
			// path and whatever stands in for a reason.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffprobe", "", tc.stderr, tc.exit)

			err := runSelfCheck(t.Context(), binary, probeArgvSelfCheckArgs(), ErrProbeArgvRejected, discardLogger(), nil)

			if !errors.Is(err, ErrProbeArgvRejected) {
				t.Fatalf("runSelfCheck() = %v, want it to unwrap to the sentinel it was given — "+
					"New refuses to construct on exactly that", err)
			}
			if !strings.Contains(err.Error(), binary) {
				t.Errorf("runSelfCheck() = %v, want the message to name %q: a deployment with "+
					"more than one ffmpeg on it needs to know which was asked", err, binary)
			}
			if !strings.Contains(err.Error(), tc.wantInMessage) {
				t.Errorf("runSelfCheck() = %v, want the message to carry %q", err, tc.wantInMessage)
			}
		})
	}
}

// TestRunSelfCheckReportsATimeout covers scenario 3 in the file header.
func TestRunSelfCheckReportsATimeout(t *testing.T) {
	// Attributes checked: that the error unwraps to both the sentinel and
	// context.DeadlineExceeded, and that err.Error() equals, byte for byte,
	// the sentinel, the binary's path, the "did not answer a self-test run
	// within" wording, selfCheckTimeout and the deadline error — the text
	// issue #1090's shared helper must leave unchanged. selfCheckTimeout is
	// what the message names even though the caller's shorter deadline is the
	// one that fired.
	//
	// The caller's own deadline is what fires: runSelfCheck derives its ceiling
	// from the context it is given, so a short one here reaches the same branch
	// selfCheckTimeout would after ten seconds without spending them — the
	// pattern selfcheck_test.go's own timeout scenarios use.
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	binary := unresponsiveBinary(t, "ffprobe")

	err := runSelfCheck(ctx, binary, probeArgvSelfCheckArgs(), ErrProbeArgvRejected, discardLogger(), nil)

	if !errors.Is(err, ErrProbeArgvRejected) {
		t.Fatalf("runSelfCheck() = %v, want it to unwrap to ErrProbeArgvRejected: a wedged binary "+
			"must fail construction fast rather than hang main forever", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("runSelfCheck() = %v, want it to also unwrap to context.DeadlineExceeded, which "+
			"is what tells a binary that never answered from one that rejected the argv", err)
	}
	want := fmt.Sprintf("%v: %s did not answer a self-test run within %s: %v",
		ErrProbeArgvRejected, binary, selfCheckTimeout, context.DeadlineExceeded)
	if got := err.Error(); got != want {
		t.Errorf("runSelfCheck() message = %q, want exactly %q: it says the binary never answered "+
			"rather than naming an exit status it never produced, and issue #1090's shared helper "+
			"must keep it byte-identical", got, want)
	}
}

// silentFailureExit is the status scenario 4's fake exits with: neither 1, the
// status a shell reports for many of its own failures, nor one of
// memlimit.Failed's, so an ExitCode that matches it can only be the fake's.
const silentFailureExit = 3

// TestSelfCheckSilentFailureKeepsTheExitError covers scenario 4 in the file
// header.
func TestSelfCheckSilentFailureKeepsTheExitError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest's plain-English scenario.
		name string
		// sentinel is the error the check under test wraps every failure in.
		sentinel error
		// check runs the check under test against binary.
		check func(t *testing.T, binary string) error
	}{
		{
			name:     "runSelfCheck",
			sentinel: ErrProbeArgvRejected,
			check: func(t *testing.T, binary string) error {
				return runSelfCheck(t.Context(), binary, probeArgvSelfCheckArgs(), ErrProbeArgvRejected, discardLogger(), nil)
			},
		},
		{
			name:     "verifyConvertArgv",
			sentinel: ErrConvertArgvRejected,
			check: func(t *testing.T, binary string) error {
				return verifyConvertArgv(t.Context(), binary, discardLogger(), nil)
			},
		},
		{
			name:     "runTrampolineSelfCheck",
			sentinel: ErrProbeMemoryCeilingUnusable,
			check: func(t *testing.T, binary string) error {
				// Armed through this test binary, so the run crosses
				// memlimit.Dispatch, whose execve hands the fake's own status back.
				tr := resolveTrampolineForTest(t, testCeiling)
				return runTrampolineSelfCheck(t.Context(), tr, binary, probeArgvSelfCheckArgs(),
					ErrProbeMemoryCeilingUnusable, discardLogger(), nil)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: errors.Is against the sentinel, errors.As to an
			// *exec.ExitError, and that ExitError's ExitCode. Nothing goes to
			// stderr, so the run's own error is the only reason there is to report.
			t.Parallel()

			binary, _ := exitingBinary(t, "ffmpeg", "", "", silentFailureExit)

			err := tc.check(t, binary)

			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("%s() = %v, want it to unwrap to %v", tc.name, err, tc.sentinel)
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("%s() = %v, want errors.As to find the child's *exec.ExitError in it — "+
					"a cause formatted with %%v survives only as text, and a caller can no longer "+
					"ask it for the exit status", tc.name, err)
			}
			if got := exitErr.ExitCode(); got != silentFailureExit {
				t.Errorf("%s() wraps an ExitError with ExitCode %d, want the fake's own %d",
					tc.name, got, silentFailureExit)
			}
		})
	}
}
