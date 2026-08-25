// Tests for sweepable, the three-clause rule that decides whether a finished
// run may delete anything from the thumbnail cache.
//
// Package scanner, not scanner_test, and — like runtime_internal_test.go — that
// is the exception rather than a slip. Two of the three inputs are reachable
// from outside: thumbnail_test.go drives the scoped-request arm through
// Request.LibraryIDs and the failed arm through an unreadable root, and both of
// those scenarios are worth having there because they assert on what survives
// on disk. The third is not reachable at all.
//
// That third one is the cancelled-but-clean combination: no failure recorded
// and a non-nil run error. Producing it needs a cancel() landing in the window
// between the last root's successful return and scanAll's own — after the loop
// has stopped appending failures and before the sweep is asked. From outside
// the package there is no way to hold a run there; Shutdown can only be called
// at some moment and hope. And it is the combination the clause exists for: a
// cancel arriving after the last root has already succeeded leaves no failure
// behind, so the run records completed and would otherwise sweep on its way out
// of a process that is shutting down, using an index a scan may have been
// halfway through reconciling.
//
// A table over all eight combinations rather than the three that are
// interesting, because the rule is a conjunction and the cheap way to break one
// is to drop a clause — which only ever shows up as a combination that used to
// be false turning true.
//
// Scenarios:
//  1. only a run that saw every root, failed nowhere and was not cancelled may
//     sweep — checks: the bool sweepable returns, over all eight combinations of
//     scanMode.everyRoot, a recorded failure and a run error
//  2. any run error at all stops the sweep, not only a cancellation — checks:
//     the bool sweepable returns for an error that is not context.Canceled
//
// Out of scope:
//   - What the sweep then does, which is sweepThumbnails and is driven end to
//     end from outside the package in thumbnail_test.go.
//   - Where the everyRoot flag comes from. resolveRoots computes it and
//     thumbnail_test.go's scope scenario asserts on both of its arms through a
//     real Request.
package scanner

import (
	"context"
	"errors"
	"testing"
)

// TestSweepable covers the precondition on the thumbnail sweep.
//
// See scenario 1 in the file header.
func TestSweepable(t *testing.T) {
	t.Parallel()

	// The two failure shapes a run can hand over. rootFailure builds the real
	// thing out of a library and an error; what sweepable reads is only whether
	// the slice is empty, so one entry with a plausible sentence in it is the
	// whole of what a row needs.
	rootFailed := []string{"the library \"Filme\" could not be scanned"}
	// The error a cancelled run carries. Shutdown cancels the Scanner's own
	// context, so this is literally what s.ctx.Err() returns on that path.
	cancelled := context.Canceled

	tests := []struct {
		name      string
		everyRoot bool
		failures  []string
		runErr    error
		want      bool
	}{
		{
			// The only true row, and the only state in which the referenced set
			// read from the rows is a complete statement about the whole library.
			name:      "a clean run over every root",
			everyRoot: true,
			want:      true,
		},
		{
			// A scoped scan says nothing about the roots it did not visit. Their
			// rows are in the index, so their images are in the referenced set
			// anyway — but a frame another run was in the middle of writing is not
			// yet in any row, and this clause is what keeps the rule statable in
			// one sentence rather than resting on that argument.
			name:     "a scan of some of the roots",
			failures: nil,
			want:     false,
		},
		{
			// A root that could not be read left its half of the library exactly
			// as the last scan wrote it, and one that failed between its thumbnail
			// pass and its title pass has frames on disk that no row names yet.
			name:      "a run over every root with one root failed",
			everyRoot: true,
			failures:  rootFailed,
			want:      false,
		},
		{
			// The unreachable one. Not implied by the other two clauses: the loop
			// records failureInterrupted only when it sees the cancellation, and a
			// cancel landing after the last root has already succeeded is seen by
			// nothing.
			name:      "a run over every root cancelled after the last root succeeded",
			everyRoot: true,
			runErr:    cancelled,
			want:      false,
		},
		{
			name:      "a run over every root both failed and cancelled",
			everyRoot: true,
			failures:  rootFailed,
			runErr:    cancelled,
			want:      false,
		},
		{
			name:     "a scoped scan with a failed root",
			failures: rootFailed,
			want:     false,
		},
		{
			name:   "a scoped scan that was cancelled",
			runErr: cancelled,
			want:   false,
		},
		{
			name:     "a scoped scan both failed and cancelled",
			failures: rootFailed,
			runErr:   cancelled,
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool sweepable returns for this
			// combination of scanMode.everyRoot, failures and run error.
			t.Parallel()

			// full and allowEmptyRoot are deliberately left at their zero values
			// and never varied: neither says anything about whether the library
			// was reconciled whole, and a rule that read either of them would be
			// deciding what to delete from how thoroughly files were re-probed.
			mode := scanMode{everyRoot: tc.everyRoot}

			if got := sweepable(mode, tc.failures, tc.runErr); got != tc.want {
				t.Errorf("sweepable(%+v, %v, %v) = %v, want %v — a true here that should be "+
					"false deletes frames the library still needs, and a false that should "+
					"be true only leaks disk",
					mode, tc.failures, tc.runErr, got, tc.want)
			}
		})
	}

	// Stated once rather than as a row: an error that is not a cancellation
	// still stops the sweep, so the clause is "no error" rather than "not
	// cancelled". Nothing else can currently reach s.ctx.Err(), which is exactly
	// why the rule must not be written against that one value.
	t.Run("any run error at all stops the sweep, not only a cancellation", func(t *testing.T) {
		// Attributes checked: the bool sweepable returns for a run error that is
		// not context.Canceled.
		t.Parallel()

		if sweepable(scanMode{everyRoot: true}, nil, errors.New("something else entirely")) {
			t.Error("sweepable() = true for a clean run over every root carrying an " +
				"unrecognised error; the clause is a nil check rather than a comparison " +
				"against context.Canceled, and it has to stay one")
		}
	})
}

// TestSweepBlockedBy covers the reason a blocked run reports.
//
// See scenario 2 in the file header.
func TestSweepBlockedBy(t *testing.T) {
	t.Parallel()

	// The case the ordering exists for. A cancelled run does not merely carry a
	// context error — scanAll appends failureInterrupted to its failures on the
	// way out — so it arrives here looking exactly like a root that would not
	// read. Reported as one, it would send an operator hunting a broken mount
	// that does not exist.
	tests := []struct {
		name     string
		mode     scanMode
		failures []string
		runErr   error
		want     string
	}{
		{
			name:   "a cancelled run says so rather than blaming a root",
			mode:   scanMode{everyRoot: true},
			runErr: context.Canceled,
			want:   failureInterrupted,
		},
		{
			// The same run as scanAll actually produces: the context error and
			// the failure it recorded because of it.
			name:     "a cancelled run that recorded its own interruption",
			mode:     scanMode{everyRoot: true},
			failures: []string{failureInterrupted},
			runErr:   context.Canceled,
			want:     failureInterrupted,
		},
		{
			// And the shape that made the ordering necessary: the failure was
			// recorded, but the context has already been read as nil by the
			// caller — the interruption is knowable only from the slice.
			name:     "an interruption knowable only from the failures",
			mode:     scanMode{everyRoot: true},
			failures: []string{failureInterrupted},
			want:     failureInterrupted,
		},
		{
			name:     "a root that would not read, alongside an interruption",
			mode:     scanMode{everyRoot: true},
			failures: []string{"library root unreachable: Filme", failureInterrupted},
			want:     failureInterrupted,
		},
		{
			name:     "a root that would not read",
			mode:     scanMode{everyRoot: true},
			failures: []string{"library root unreachable: Filme"},
			want:     "a library root could not be scanned",
		},
		{
			name: "a scan of only some libraries",
			mode: scanMode{},
			want: "the scan covered only some of the configured libraries",
		},
		{
			// A scoped scan that also lost a root reports the scope, because that
			// is the half the operator chose and can unchoose.
			name:     "a scoped scan that also lost a root",
			mode:     scanMode{},
			failures: []string{"library root unreachable: Filme"},
			want:     "the scan covered only some of the configured libraries",
		},
		{
			// Unreachable through scanAll, which asks only when sweepable said
			// no. Answered rather than panicked over, because a log line is not
			// worth a crash.
			name: "a run that was not blocked at all",
			mode: scanMode{everyRoot: true},
			want: "unknown",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the reason string returned.
			t.Parallel()

			if got := sweepBlockedBy(tc.mode, tc.failures, tc.runErr); got != tc.want {
				t.Errorf("sweepBlockedBy() = %q, want %q", got, tc.want)
			}
		})
	}
}
