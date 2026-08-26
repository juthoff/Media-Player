// Tests for Report.addUnmatched and Report.clone: the cap that stops a
// pathological root from handing a polling client an unbounded list, and the
// copy that carries its verdict out to that client.
//
// Package scanner, not scanner_test, and for the same reason
// probe_internal_test.go and sweep_internal_test.go are. Both addUnmatched and
// maxReportUnmatched are unexported, and from outside the package the cap is
// only reachable through a real scan of a real root holding more than five
// hundred unplaceable files. status_test.go does drive exactly that, because the
// end-to-end claim — the list stops at the cap while Counts.Unmatched stays the
// true total — is worth making against the real thing. What it cannot do is
// state the boundary as a boundary: a scan offers the whole of one root's
// findings in one call, so the arithmetic that matters here (a report already
// part-full, a root that crosses the cap partway through, a root arriving at a
// report with no room left, a root with nothing to offer at all) has no shape at
// that level. Every one of those is a separate branch in a method short enough
// to look obviously right, and each is one wrong comparison away from either
// dropping entries silently or flagging a complete list as partial.
//
// The table states each case as the sequence of per-root contributions the run
// makes, because that is what a multi-root scan is: scanAll calls addUnmatched
// once per root it walked, in a fixed order. A single-element sequence is a
// one-root library; a longer one is a scan whose cap is reached partway down the
// list of roots.
//
// Scenarios:
//  1. every contribution sequence in the table — checks: len(Report.Unmatched),
//     Report.Truncated, and the Path of every entry kept, which must be the
//     entries offered first and in the order they were offered
//  2. a clone carries the truncation verdict and its own list — checks:
//     Report.Truncated on the copy, len and Path of the copied Unmatched, and
//     that writing through the copy does not reach the original
//
// Out of scope:
//   - What a scan does with the capped report, which is status_test.go's
//     end-to-end scenario: the wire count against the wire list.
//   - Carrying Truncated onto the contract's ScanReport, which is
//     internal/api's convert.go and its handlers_test.go.
package scanner

import (
	"fmt"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// unmatchedBatch builds n report entries with paths no other batch shares, so
// that a scenario asserting on which entries survived the cap can name them.
//
// next is advanced rather than reset per batch, and the paths are zero-padded,
// so the concatenation of every batch in a sequence reads in both offer order
// and lexicographic order at once. A scan produces the second (dedupeFindings
// sorts by path); this test asserts on the first, which is what addUnmatched
// actually controls.
//
// A zero-length batch comes back nil rather than empty, because that is what a
// root with nothing to report hands over.
func unmatchedBatch(next *int, n int) []library.UnmatchedFile {
	if n == 0 {
		return nil
	}

	files := make([]library.UnmatchedFile, 0, n)
	for range n {
		files = append(files, library.UnmatchedFile{
			Path:   fmt.Sprintf("Extras/%05d.txt", *next),
			Reason: ReasonUnplayableExtension,
		})
		*next++
	}
	return files
}

// TestReportAddUnmatched covers the cap on the report's unmatched list. See
// scenario 1 in the file header.
func TestReportAddUnmatched(t *testing.T) {
	t.Parallel()

	// The bound is restated here as an expression of maxReportUnmatched rather
	// than as the literal 500, because these rows are about the arithmetic around
	// the boundary and not about where the boundary sits. status_test.go pins the
	// number itself, from outside the package, against the contract's maxItems.
	//
	// Named limit rather than cap, which is a builtin these rows would shadow.
	const limit = maxReportUnmatched

	tests := []struct {
		name string
		// contributions is how many entries each root in turn offers, in the order
		// scanAll would offer them.
		contributions []int
		// wantKept is how many entries the report holds afterwards.
		wantKept int
		// wantTruncated is whether anything was left out.
		wantTruncated bool
	}{
		{
			name:          "a root with nothing to report leaves an empty report untruncated",
			contributions: []int{0},
			wantKept:      0,
			wantTruncated: false,
		},
		{
			name:          "one unplaceable file is reported",
			contributions: []int{1},
			wantKept:      1,
			wantTruncated: false,
		},
		{
			name:          "an ordinary root is reported whole",
			contributions: []int{3},
			wantKept:      3,
			wantTruncated: false,
		},
		{
			// One below the boundary, so that the cap is the contract's and not an
			// off-by-one of its own.
			name:          "a root one file short of the cap is reported whole",
			contributions: []int{limit - 1},
			wantKept:      limit - 1,
			wantTruncated: false,
		},
		{
			// Nothing was left out, so nothing was truncated. A report that filled
			// exactly and flagged itself would tell a household to distrust a
			// complete list.
			name:          "a root that fills the report exactly is not truncated",
			contributions: []int{limit},
			wantKept:      limit,
			wantTruncated: false,
		},
		{
			name:          "a root one file past the cap keeps the first 500 and says so",
			contributions: []int{limit + 1},
			wantKept:      limit,
			wantTruncated: true,
		},
		{
			// The Extras tree #27 was opened for: thousands of entries where a
			// normal library produces none, on the endpoint clients are told to
			// poll repeatedly.
			name:          "a root far past the cap still holds exactly 500",
			contributions: []int{4 * limit},
			wantKept:      limit,
			wantTruncated: true,
		},
		{
			name:          "several roots summing under the cap are all reported",
			contributions: []int{200, 200, 99},
			wantKept:      499,
			wantTruncated: false,
		},
		{
			name:          "several roots summing exactly to the cap are all reported",
			contributions: []int{250, 250},
			wantKept:      limit,
			wantTruncated: false,
		},
		{
			// The split case the single-call rows cannot express: the room left is
			// smaller than the root's contribution, so part of one root's findings
			// land and the rest do not.
			name:          "a later root crossing the cap contributes what fits",
			contributions: []int{400, 200},
			wantKept:      limit,
			wantTruncated: true,
		},
		{
			name:          "a root arriving at a report with no room left is left out entirely",
			contributions: []int{limit, 1},
			wantKept:      limit,
			wantTruncated: true,
		},
		{
			// A full report is not a truncated one until something is actually left
			// out of it. A root that walked cleanly contributes nothing, and must
			// not be what makes the household distrust the list.
			name:          "a root with nothing to report leaves a full report untruncated",
			contributions: []int{limit, 0},
			wantKept:      limit,
			wantTruncated: false,
		},
		{
			name:          "nothing more is taken once the report is truncated",
			contributions: []int{limit + 1, 10, 10},
			wantKept:      limit,
			wantTruncated: true,
		},
		{
			name:          "a root with nothing to report does not clear the truncation",
			contributions: []int{limit + 1, 0},
			wantKept:      limit,
			wantTruncated: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: len(Report.Unmatched), Report.Truncated, and the
			// Path of every entry kept.
			t.Parallel()

			next := 0
			var report Report
			// offered is every entry the sequence handed over, in the order it did.
			// The entries the report keeps have to be its first wantKept: dropping
			// from the front, or reordering, would make two scans of an unchanged
			// library disagree about which files they could not place.
			var offered []library.UnmatchedFile

			for _, size := range tc.contributions {
				batch := unmatchedBatch(&next, size)
				offered = append(offered, batch...)
				report.addUnmatched(batch)
			}

			if got := len(report.Unmatched); got != tc.wantKept {
				t.Fatalf("the report holds %d entries after contributions %v, want %d — this is "+
					"the list getScanStatus copies on every poll", got, tc.contributions, tc.wantKept)
			}
			if report.Truncated != tc.wantTruncated {
				t.Errorf("Report.Truncated = %t after contributions %v, want %t — the flag is the "+
					"only thing that tells a client the list it is reading is partial",
					report.Truncated, tc.contributions, tc.wantTruncated)
			}
			for i := range tc.wantKept {
				if got, want := report.Unmatched[i].Path, offered[i].Path; got != want {
					t.Errorf("Report.Unmatched[%d].Path = %q, want %q — the entries kept are the "+
						"ones offered first, in the order they were offered", i, got, want)
				}
			}
		})
	}
}

// TestReportCloneCarriesTruncated checks the copy a poll is handed. See scenario
// 2 in the file header.
func TestReportCloneCarriesTruncated(t *testing.T) {
	// Attributes checked: Report.Truncated on the copy, len and Path of the
	// copied Unmatched, and the original's entry after the copy is written to.
	t.Parallel()

	// clone is what every Status hands out, so a Truncated the copy dropped would
	// leave the flag true inside the scanner and false on every wire it reaches —
	// invisible to any test that only reads the report the scan built.
	next := 0
	var report Report
	report.addUnmatched(unmatchedBatch(&next, maxReportUnmatched+1))

	copied := report.clone()
	if copied == nil {
		t.Fatal("clone() = nil for a report that exists")
	}
	if !copied.Truncated {
		t.Error("the cloned report is not truncated though the original is — a poll would be " +
			"told the capped list is the whole of what the scan found")
	}
	if got := len(copied.Unmatched); got != maxReportUnmatched {
		t.Fatalf("the cloned report holds %d entries, want %d", got, maxReportUnmatched)
	}
	if got, want := copied.Unmatched[0].Path, report.Unmatched[0].Path; got != want {
		t.Errorf("the cloned report's first entry is %q, want %q", got, want)
	}

	// The slice is the caller's own, so a client holding a Status cannot reach
	// back into the report the next poll will be handed.
	original := report.Unmatched[0].Path
	copied.Unmatched[0].Path = "Extras/mutated.txt"
	if report.Unmatched[0].Path != original {
		t.Errorf("writing through the clone changed the original's first entry to %q, want %q",
			report.Unmatched[0].Path, original)
	}
}
