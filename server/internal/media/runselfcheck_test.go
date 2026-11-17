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
//     its text says the binary did not answer rather than naming a status
//
// Out of scope:
//   - Which flags each check runs, which memoryceilingselfcheck_test.go's
//     scenario 6 and the two construction-time argv scenarios pin.
//   - runTrampolineSelfCheck and runDescriptorSelfCheck, the other two runners
//     in this file, which memoryceilingselfcheck_test.go and selfcheck_test.go
//     own.
package media

import (
	"context"
	"errors"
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

			err := runSelfCheck(t.Context(), binary, probeArgvSelfCheckArgs(), ErrProbeArgvRejected, nil)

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
	// context.DeadlineExceeded, and that its text says the binary never
	// answered.
	//
	// The caller's own deadline is what fires: runSelfCheck derives its ceiling
	// from the context it is given, so a short one here reaches the same branch
	// selfCheckTimeout would after ten seconds without spending them — the
	// pattern selfcheck_test.go's own timeout scenarios use.
	t.Parallel()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	binary := unresponsiveBinary(t, "ffprobe")

	err := runSelfCheck(ctx, binary, probeArgvSelfCheckArgs(), ErrProbeArgvRejected, nil)

	if !errors.Is(err, ErrProbeArgvRejected) {
		t.Fatalf("runSelfCheck() = %v, want it to unwrap to ErrProbeArgvRejected: a wedged binary "+
			"must fail construction fast rather than hang main forever", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("runSelfCheck() = %v, want it to also unwrap to context.DeadlineExceeded, which "+
			"is what tells a binary that never answered from one that rejected the argv", err)
	}
	if !strings.Contains(err.Error(), "did not answer a self-test run within") {
		t.Errorf("runSelfCheck() = %v, want the message to say the binary never answered rather "+
			"than naming an exit status it never produced", err)
	}
}
