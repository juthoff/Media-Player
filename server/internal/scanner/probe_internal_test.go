// Tests for classifyProbeFailure's abortRoot branch: the one place a single
// probe failure stops a scan root instead of costing one file's row.
//
// Package scanner, not scanner_test, for the same reason runtime_internal_test.go
// is: classifyProbeFailure and disposition are both unexported, and no public
// entry point (New, Start, Status) exposes the disposition a given error
// classifies to directly — only its downstream effect on the index, which would
// make a wrong classification here indistinguishable from an unrelated bug in
// the removal pass.
//
// Scenarios:
//  1. media.ErrProbeInterrupted, media.ErrMalformedOutput and
//     media.ErrProbeMemoryLimitFailed each classify as abortRoot, with no report
//     reason — checks: the disposition and reason returned, for all three. They
//     share one switch case in probe.go on the same reasoning (a machine fault,
//     not a file fault), and #212 added the third to a case that previously held
//     only the first two; this is the test that would have caught it landing on
//     dropFile or keepFile instead, which is not obvious from reading the switch
//     alone since every other case in it does exactly that.
//
// Out of scope:
//   - Every other classifyProbeFailure case (dropFile, keepFile, forgetFile) —
//     pre-existing and untested before this file, and outside #212's scope to
//     add here now.
package scanner

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/media"
)

func TestClassifyProbeFailureAbortsRootOnMachineFault(t *testing.T) {
	// Attributes checked: disposition and reason, for each of the three errors
	// probe.go's abortRoot case groups together. A disposition value prints as a
	// bare int, so failures below name abortRoot explicitly rather than relying
	// on %v to say what was expected.
	t.Parallel()

	for _, err := range []error{
		media.ErrProbeInterrupted,
		media.ErrMalformedOutput,
		media.ErrProbeMemoryLimitFailed,
	} {
		disposition, reason := classifyProbeFailure(err, "/library/Movies/Example.mp4")
		if disposition != abortRoot {
			t.Errorf("classifyProbeFailure(%v, ...) disposition = %d, want abortRoot (%d): a machine "+
				"fault must stop the scan root, not be read as a file's own refusal", err, disposition, abortRoot)
		}
		if reason != "" {
			t.Errorf("classifyProbeFailure(%v, ...) reason = %q, want empty: abortRoot carries no "+
				"report entry", err, reason)
		}
	}
}
