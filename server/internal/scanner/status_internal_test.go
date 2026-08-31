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
// The priority table below is the same method under the other pressure #222
// named. A cap that keeps whichever entries were offered first is a cap whoever
// can write to the share decides the contents of: five hundred ordinary junk
// files with earlier names, in that root or in one walked before it, and the one
// entry that says a symlink turned up where a file was expected never reaches
// the report at all. Those rows plant exactly that — a security-relevant reason
// behind a flood of junk that outsorts and outnumbers it — and assert it
// survives, that junk was evicted to make room for it, and that entries of equal
// interest still fall in the order they always did.
//
// #262 is the same attack one tier up, and the rows that name it are the
// regression for it. Ranking by tier only protects an entry from a flood of a
// *lower* tier: within one tier unmatchedRank.compare falls back to (root,
// path), the very ordering #222 removed between tiers. ReasonProbeOutputTooLarge
// and ReasonProbeRefusalUnexplained used to share tier 0 with
// ReasonNotRegularFile, and both are cheaply reproducible by whoever can write to
// the share, so five hundred of them in an alphabetically-early root evicted a
// genuine non-regular-file finding from a later one — a flood dressed as the
// thing the cap exists to protect. Those rows offer exactly that flood and assert
// the planted entry still lands at the head of the report, which it can only do
// because the two reasons now sit in a tier of their own below it.
//
// DroppedByTier is what makes the rest of that visible rather than merely
// asserted: Truncated is one bool for a whole run, so it says a report is short
// without saying which tier paid. The rows for it check the count is charged to
// the entry actually lost — the candidate when the candidate is turned away, the
// incumbent when an eviction is what made room — and that #262's own flood leaves
// the root-escape tier's count at zero.
//
// Scenarios:
//  1. every contribution sequence in the table — checks: len(Report.Unmatched),
//     Report.Truncated, and the Path of every entry kept, which must be the
//     entries offered first and in the order they were offered
//  2. a clone carries the truncation verdict and its own list — checks:
//     Report.Truncated on the copy, len and Path of the copied Unmatched, and
//     that writing through the copy does not reach the original
//  3. every mixed-reason contribution sequence in the priority table — checks:
//     the leading Paths of Report.Unmatched in order, which planted Paths
//     survived, which flood Paths were evicted, len(Report.Unmatched),
//     Report.Truncated, and that the entries of the row's own flood reason are
//     still in path order relative to one another
//  4. every reason constant's tier — checks: unmatchedPriority's return for
//     each of reasons.go's Reason* constants and for reasons it has never heard
//     of
//  5. the tier table names every reason the package declares — checks: the set
//     of Reason* constant names in reasons.go, and each one's value, against
//     the table scenario 4 runs
//  6. which tier a truncated report's losses are charged to — checks: the whole
//     of Report.DroppedByTier, tier by tier, and Report.Truncated, for an
//     overflow dropped on arrival, for an eviction, and for #262's flood
//
// Out of scope:
//   - What a scan does with the capped report, which is status_test.go's
//     end-to-end scenario: the wire count against the wire list.
//   - Carrying Truncated onto the contract's ScanReport, which is
//     internal/api's convert.go and its handlers_test.go.
//   - internal/naming's own reasons as constants: this package classifies them
//     by falling through to tier 2 rather than by naming them, and importing
//     them here to prove that would be the coupling unmatchedPriority's comment
//     exists to avoid. Scenario 4 offers one of their values as a literal
//     instead.
package scanner

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"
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
	return unmatchedBatchOf(next, n, ReasonUnplayableExtension)
}

// unmatchedBatchOf is unmatchedBatch with the flood's reason chosen by the
// caller, for the rows where what the flood is made of is the point.
//
// #222's flood is ordinary junk, which is what unmatchedBatch defaults to and
// what every row written before #262 wants. #262's flood is
// ReasonProbeRefusalUnexplained or ReasonProbeOutputTooLarge instead: reasons
// that once shared a tier with the entry they were burying, and so a flood the
// tier comparison alone could not tell apart from what it was protecting.
func unmatchedBatchOf(next *int, n int, reason string) []library.UnmatchedFile {
	if n == 0 {
		return nil
	}

	files := make([]library.UnmatchedFile, 0, n)
	for range n {
		files = append(files, library.UnmatchedFile{
			Path:   fmt.Sprintf("Extras/%05d.txt", *next),
			Reason: reason,
		})
		*next++
	}
	return files
}

// offerRoot makes one root's contribution to a report the way scanAll makes it:
// the root's LibrarySummary first, then its findings.
//
// The order is not decoration. addUnmatched attributes a batch to
// currentRoot(), which is len(Libraries)-1, so findings offered without a
// summary appended first are charged to the previous root — or, for the first
// batch, to root -1. Every scenario that turns on which root an entry arrived
// from has to build the report the way the run does, or it is asserting about a
// sequence of roots that all look like one.
//
// Only Name is filled in: nothing addUnmatched does reads the summary, which is
// the point — it counts, and the count is the root sequence number.
func offerRoot(r *Report, name string, files []library.UnmatchedFile) {
	r.Libraries = append(r.Libraries, LibrarySummary{Name: name, Type: library.TypeMovie})
	r.addUnmatched(files)
}

// rootOffer is one root's findings: a flood of entries at Extras/%05d.txt paths
// continuing from wherever the previous root's left off, and then at most one
// planted entry, offered last and named so that it sorts last too.
//
// Shared by the priority table and the DroppedByTier one, because both describe
// a run as the same thing — a sequence of roots, each offering bulk and at most
// one finding worth reading — and differ only in what they then assert about the
// report it produced.
type rootOffer struct {
	// junk is how many flood entries this root offers before its planted one.
	junk int
	// junkReason is the reason those flood entries carry. Empty means
	// ReasonUnplayableExtension, the ordinary junk of a pathological Extras
	// tree, which is what every row predating #262 wants; a row naming a
	// tierProbeCeiling reason here is a flood that used to rank level with the
	// entry it was burying.
	junkReason string
	// reason and path are the single planted entry offered after the junk. An
	// empty reason means this root offers junk alone, or nothing at all.
	reason string
	path   string
}

// floodReason is the reason this root's junk entries carry, defaulted.
func (o rootOffer) floodReason() string {
	if o.junkReason == "" {
		return ReasonUnplayableExtension
	}
	return o.junkReason
}

// offerRoots plays a whole sequence of rootOffers into a report the way scanAll
// plays a run's roots into it: one root at a time, in order, each one's summary
// appended before its findings are offered.
//
// The Extras/%05d.txt counter runs across the whole sequence rather than
// restarting per root, so every entry in a run has a path no other entry shares
// and a row can name the one that was evicted.
func offerRoots(r *Report, roots []rootOffer) {
	next := 0
	for i, offer := range roots {
		batch := unmatchedBatchOf(&next, offer.junk, offer.floodReason())
		if offer.reason != "" {
			batch = append(batch, library.UnmatchedFile{Path: offer.path, Reason: offer.reason})
		}
		offerRoot(r, fmt.Sprintf("Library %d", i), batch)
	}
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

// Paths for the entries the priority scenarios plant among the junk.
//
// Every one of them sorts after "Extras/00000.txt" and after every path above
// it, so a report that dropped by path alone would drop these first however
// many roots they arrive from — which is #222 written as a filename. A
// household cannot be stopped from naming its junk this way, so the report has
// to be the thing that does not care.
const (
	// plantedLink is the symlink-shaped finding a flood is trying to bury.
	plantedLink = "Extras/zz-planted-link.mkv"
	// plantedLinkEarlierName is a second one, from a root walked later but with
	// a path that sorts ahead of plantedLink's. Two entries of equal interest
	// are ordered by the root they came from, so this one has to come second
	// even though its name comes first.
	plantedLinkEarlierName = "Extras/zz-a-planted-link.mkv"
	// plantedUnreadable is ordinary operational trouble: worth an operator's
	// attention over bulk junk, not worth as much as plantedLink.
	plantedUnreadable = "Extras/zz-planted-unreadable"
	// plantedProbeCeiling is a file ffprobe refused in a way it would not
	// explain — indistinguishable here from a file crafted to hit its ceilings,
	// which is why #262 gives it a tier below plantedLink's rather than the
	// shared one it used to have.
	plantedProbeCeiling = "Extras/zz-planted-probe-ceiling.mkv"
)

// TestReportAddUnmatchedPriority covers what the cap keeps when the candidates
// are not all the same kind of finding. See scenario 3 in the file header.
func TestReportAddUnmatchedPriority(t *testing.T) {
	t.Parallel()

	// Stated as maxReportUnmatched for the reason TestReportAddUnmatched states
	// it that way: these rows are about what happens at the boundary, not about
	// where it sits.
	const limit = maxReportUnmatched

	tests := []struct {
		name string
		// roots is what each root in turn offers, in the order scanAll offers
		// it.
		roots []rootOffer
		// wantLeading is the Path of each entry at the head of the report, in
		// order. Stated as a prefix rather than the whole list because the tail
		// is hundreds of interchangeable junk entries; what the ordering rules
		// decide is which entries reach the front.
		wantLeading []string
		// wantKept and wantDropped are Paths that must be, and must not be, in
		// the report afterwards. wantDropped is how a row says an eviction
		// actually happened rather than the planted entry having landed in
		// spare room.
		wantKept    []string
		wantDropped []string
		// wantLen is how many entries the report holds afterwards, which the cap
		// bounds however many evictions took place.
		wantLen int
		// wantTruncated is whether anything was left out along the way.
		wantTruncated bool
	}{
		{
			// The issue's own scenario at its smallest: one root, the junk
			// filling the report exactly, and the finding worth reading offered
			// last and named last.
			name: "a non-regular file offered behind its own root's full flood of junk survives",
			roots: []rootOffer{
				{junk: limit, reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading:   []string{plantedLink, "Extras/00000.txt", "Extras/00001.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// The "or an earlier-visited root" half of the issue: by the time
			// this finding is offered, the report has been full since a
			// different root, and nothing in this root's own batch competes
			// with it.
			name: "a non-regular file from a later root evicts an earlier root's junk",
			roots: []rootOffer{
				{junk: limit},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading:   []string{plantedLink, "Extras/00000.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// tierOperational is not the tier #222 was opened about, but it
			// outranks bulk junk on the same rule, and a report that only
			// rescued tierRootEscape would leave a wedged mount invisible
			// behind an Extras tree.
			name: "an unreadable subtree from a later root also evicts an earlier root's junk",
			roots: []rootOffer{
				{junk: limit},
				{reason: ReasonSubtreeUnreadable, path: plantedUnreadable},
			},
			wantLeading:   []string{plantedUnreadable, "Extras/00000.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// The counterpoint that keeps the rule narrow: priority is the only
			// thing that reopens a full report. Ordinary junk from a later root
			// still loses to ordinary junk already kept, which is what makes two
			// scans of an unchanged library agree.
			name: "junk from a later root does not evict junk from an earlier one",
			roots: []rootOffer{
				{junk: limit},
				{junk: 1},
			},
			wantLeading:   []string{"Extras/00000.txt", "Extras/00001.txt"},
			wantKept:      []string{"Extras/00499.txt"},
			wantDropped:   []string{"Extras/00500.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// Two rescues in a row, from two roots, each costing one junk
			// entry — and the later root's finding is deliberately given the
			// earlier-sorting name, so the order of these two is proof the root
			// they arrived from broke the tie rather than their paths.
			name: "two non-regular files from two later roots both survive, in root order",
			roots: []rootOffer{
				{junk: limit},
				{reason: ReasonNotRegularFile, path: plantedLink},
				{reason: ReasonNotRegularFile, path: plantedLinkEarlierName},
			},
			wantLeading:   []string{plantedLink, plantedLinkEarlierName, "Extras/00000.txt"},
			wantKept:      []string{"Extras/00497.txt"},
			wantDropped:   []string{"Extras/00498.txt", "Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// Nothing was evicted here, and nothing needed to be. The ordering
			// is not something the cap switches on under pressure: an ordinary
			// household's report is sorted the same way, so the entry worth
			// reading is at the top of a four-line list as well as a
			// five-hundred-line one.
			name: "priority orders a report that is nowhere near the cap, and truncates nothing",
			roots: []rootOffer{
				{junk: 3, reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading: []string{
				plantedLink, "Extras/00000.txt", "Extras/00001.txt", "Extras/00002.txt",
			},
			wantLen:       4,
			wantTruncated: false,
		},
		{
			// The flood arriving after the finding rather than before it. This
			// is the case the old prefix cap already got right; it is here so
			// that keeping the new one does not cost it.
			name: "a non-regular file from an earlier root is never evicted by a later flood",
			roots: []rootOffer{
				{reason: ReasonNotRegularFile, path: plantedLink},
				{junk: limit + 100},
			},
			wantLeading:   []string{plantedLink, "Extras/00000.txt", "Extras/00001.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt", "Extras/00599.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// Three tiers in one report, filled to the cap by the first root:
			// the symlink from the second root goes to the front, the
			// permission problem stays ahead of the junk it was already ahead
			// of, and it is the junk that pays for the rescue. The fourth tier
			// joins them in the four-tier row further down.
			name: "a non-regular file outranks an unreadable subtree, which outranks the junk",
			roots: []rootOffer{
				{junk: limit - 1, reason: ReasonSubtreeUnreadable, path: plantedUnreadable},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading: []string{
				plantedLink, plantedUnreadable, "Extras/00000.txt", "Extras/00001.txt",
			},
			wantKept:      []string{"Extras/00497.txt"},
			wantDropped:   []string{"Extras/00498.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// Truncated means something was dropped at some point, not that the
			// list is currently a prefix of what was offered. A later root that
			// walked cleanly must not talk the household out of the warning an
			// eviction already earned.
			name: "a root with nothing to report does not clear a truncation an eviction caused",
			roots: []rootOffer{
				{junk: limit, reason: ReasonNotRegularFile, path: plantedLink},
				{},
			},
			wantLeading:   []string{plantedLink},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// #262 itself, in the shape the issue describes: the flood is not
			// ordinary junk but five hundred refusals ffprobe would not
			// explain, from a root walked first, and the entry it is burying
			// is the symlink finding #222 exists to protect. Both reasons sat
			// in one tier until #262, and a tie inside a tier is broken by
			// (root, path) — so the incumbent flood won on having been walked
			// first, and the planted entry was dropped on arrival without ever
			// reaching the report. Against the split tiers it outranks the
			// flood outright and evicts one of it, exactly as it does against
			// junk two rows up.
			name: "a probe-refusal flood from an earlier root cannot bury a later root's non-regular file",
			roots: []rootOffer{
				{junk: limit, junkReason: ReasonProbeRefusalUnexplained},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading:   []string{plantedLink, "Extras/00000.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// The other half of the tier #262 split off. Both reasons are
			// reachable by writing one file to the share, so a fix that only
			// moved one of them would leave the same eviction available
			// through the other.
			name: "an oversized-probe flood from an earlier root cannot bury a later root's non-regular file",
			roots: []rootOffer{
				{junk: limit, junkReason: ReasonProbeOutputTooLarge},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading:   []string{plantedLink, "Extras/00000.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// The split demoted these two; it did not demote them to junk.
			// A file ffprobe refused unexplained is still worth an operator's
			// attention over an Extras tree, and still reopens a full report
			// that holds nothing but junk.
			name: "a probe refusal from a later root still evicts an earlier root's junk",
			roots: []rootOffer{
				{junk: limit},
				{reason: ReasonProbeRefusalUnexplained, path: plantedProbeCeiling},
			},
			wantLeading:   []string{plantedProbeCeiling, "Extras/00000.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// The counterpoint that keeps #262's fix as narrow as #222's:
			// inside the new tier the two reasons still compete only against
			// each other, on (root, path), the way ordinary junk always has.
			// A later root's refusal does not reopen a report already full of
			// refusals — otherwise the split would have bought the flood a
			// second way in rather than shutting one down.
			name: "a probe refusal does not evict an earlier root's probe refusals",
			roots: []rootOffer{
				{junk: limit, junkReason: ReasonProbeOutputTooLarge},
				{reason: ReasonProbeRefusalUnexplained, path: plantedProbeCeiling},
			},
			wantLeading:   []string{"Extras/00000.txt", "Extras/00001.txt"},
			wantKept:      []string{"Extras/00499.txt"},
			wantDropped:   []string{plantedProbeCeiling},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// All four tiers in one report, one per root after the first, each
			// arriving at a report that is already full or fills with it. The
			// order of the four leading entries is the whole of what
			// unmatchedPriority decides, and it is junk — the only tier nobody
			// needs to read — that pays for the last arrival.
			name: "the four tiers lead the report in order",
			roots: []rootOffer{
				{junk: limit - 2, reason: ReasonProbeRefusalUnexplained, path: plantedProbeCeiling},
				{reason: ReasonSubtreeUnreadable, path: plantedUnreadable},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading: []string{
				plantedLink, plantedProbeCeiling, plantedUnreadable, "Extras/00000.txt",
			},
			wantKept:      []string{"Extras/00496.txt"},
			wantDropped:   []string{"Extras/00497.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the leading Paths of Report.Unmatched in
			// order, the presence and absence of named Paths,
			// len(Report.Unmatched), Report.Truncated, and the relative path
			// order of the entries carrying the row's own flood reason.
			t.Parallel()

			var report Report
			offerRoots(&report, tc.roots)

			if got := len(report.Unmatched); got != tc.wantLen {
				t.Fatalf("the report holds %d entries, want %d — the cap bounds the list "+
					"however many entries were evicted to make room for a better one",
					got, tc.wantLen)
			}
			if report.Truncated != tc.wantTruncated {
				t.Errorf("Report.Truncated = %t, want %t — the flag means something offered "+
					"was left out, whether it was dropped on arrival or evicted later",
					report.Truncated, tc.wantTruncated)
			}

			for i, want := range tc.wantLeading {
				if got := report.Unmatched[i].Path; got != want {
					t.Errorf("Report.Unmatched[%d].Path = %q, want %q — the report is ordered "+
						"by reason first, then by the root walked, then by path", i, got, want)
				}
			}

			kept := make(map[string]bool, len(report.Unmatched))
			for _, entry := range report.Unmatched {
				kept[entry.Path] = true
			}
			for _, want := range tc.wantKept {
				if !kept[want] {
					t.Errorf("%q is not in the report, and should be — the rescue cost more "+
						"entries than it was supposed to", want)
				}
			}
			for _, notWant := range tc.wantDropped {
				if kept[notWant] {
					t.Errorf("%q is in the report, and should not be — nothing was evicted, so "+
						"whatever survived did so in spare room rather than on its merits",
						notWant)
				}
			}

			// The guarantee TestReportAddUnmatched makes for a uniform report,
			// restated for a mixed one: sorting by reason must not disturb how
			// entries of one reason sit relative to each other, or a household
			// comparing two scans of an unchanged Extras tree sees the list
			// shuffle for no reason.
			//
			// Asserted over the row's own flood, whatever reason it carries,
			// rather than over ReasonUnplayableExtension alone — #262's rows
			// flood with a probe-ceiling reason instead, and a check pinned to
			// junk would pass over them without looking at anything. Only the
			// flood: the planted entries are deliberately out of path order
			// where two of them share a tier, since the root they arrived from
			// is what breaks that tie.
			flood := ReasonUnplayableExtension
			for _, offer := range tc.roots {
				if offer.junk > 0 {
					flood = offer.floodReason()
					break
				}
			}
			previous := ""
			for i, entry := range report.Unmatched {
				if entry.Reason != flood {
					continue
				}
				if previous != "" && entry.Path <= previous {
					t.Errorf("Report.Unmatched[%d].Path = %q follows %q — entries of one reason "+
						"are still ordered by path", i, entry.Path, previous)
				}
				previous = entry.Path
			}
		})
	}
}

// tierNames labels each tier for a failure message, indexed the way
// Report.DroppedByTier is, so a row that fails says which tier was charged
// rather than printing four bare numbers whose positions the reader has to
// count.
var tierNames = [tierCount]string{
	tierRootEscape:   "root escape",
	tierProbeCeiling: "probe ceiling",
	tierOperational:  "operational",
	tierOrdinary:     "ordinary junk",
}

// showDropped renders a DroppedByTier array against tierNames.
func showDropped(dropped [tierCount]int) string {
	parts := make([]string, 0, tierCount)
	for tier, count := range dropped {
		parts = append(parts, fmt.Sprintf("%s %d", tierNames[tier], count))
	}
	return strings.Join(parts, ", ")
}

// TestReportAddUnmatchedDroppedByTier covers which tier a truncated report's
// losses are charged to. See scenario 6 in the file header.
func TestReportAddUnmatchedDroppedByTier(t *testing.T) {
	t.Parallel()

	// Stated as maxReportUnmatched for the reason the two tables above state it
	// that way: these rows are about the arithmetic at the boundary rather than
	// about where the boundary sits.
	const limit = maxReportUnmatched

	tests := []struct {
		name string
		// roots is what each root in turn offers, in the order scanAll offers
		// it.
		roots []rootOffer
		// wantDropped is the whole of Report.DroppedByTier afterwards, written
		// with indexed keys so that a row names the tier it charges and leaves
		// every other one at zero explicitly.
		wantDropped [tierCount]int
		// wantTruncated is whether anything was left out along the way, which
		// has to agree with wantDropped having anything in it at all.
		wantTruncated bool
	}{
		{
			// The whole report fits, so nothing was lost and no tier is
			// charged. A count that climbed here would have an operator
			// hunting for entries that are all present.
			name: "a report that fits charges nothing",
			roots: []rootOffer{
				{junk: limit - 1, reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantTruncated: false,
		},
		{
			// The plain overflow, the same shape as "a root one file past the
			// cap keeps the first 500 and says so" one table up: the 501st junk
			// entry sorts last, so it is the candidate that is turned away and
			// the candidate's own tier that pays.
			name:          "one junk file past the cap is charged to ordinary junk",
			roots:         []rootOffer{{junk: limit + 1}},
			wantDropped:   [tierCount]int{tierOrdinary: 1},
			wantTruncated: true,
		},
		{
			// Once per file, not once per full report. A single increment for a
			// root that offered three hundred would make the count useless for
			// the one thing it is for — saying how much was lost.
			name:          "every junk file a full report turns away is counted",
			roots:         []rootOffer{{junk: limit}, {junk: 3}},
			wantDropped:   [tierCount]int{tierOrdinary: 3},
			wantTruncated: true,
		},
		{
			// The eviction case, and the direction it is charged in: the
			// symlink finding arrived and was kept, so what was lost is the
			// junk entry it displaced. Charging this to the candidate's tier
			// would report a root escape as lost in the very run that rescued
			// it.
			name: "an eviction is charged to the entry evicted, not the one that arrived",
			roots: []rootOffer{
				{junk: limit},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantDropped:   [tierCount]int{tierOrdinary: 1},
			wantTruncated: true,
		},
		{
			// The same, one tier up, so that the charge follows the incumbent
			// wherever it sits rather than always landing on junk.
			name: "an operational entry evicted by a root escape is charged to its own tier",
			roots: []rootOffer{
				{junk: limit, junkReason: ReasonSubtreeUnreadable},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantDropped:   [tierCount]int{tierOperational: 1},
			wantTruncated: true,
		},
		{
			// #262's own attack, read through the counter. The flood pays for
			// the rescue and the root-escape tier pays nothing — which is the
			// most direct statement available that the symlink finding reached
			// the report. Under the shared tier this row read the other way
			// round: root escape 1, probe ceiling 0, and a Truncated bool with
			// nothing to say about which of the two it meant.
			name: "a probe-ceiling flood pays for the rescue and the root escape pays nothing",
			roots: []rootOffer{
				{junk: limit, junkReason: ReasonProbeRefusalUnexplained},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantDropped:   [tierCount]int{tierProbeCeiling: 1},
			wantTruncated: true,
		},
		{
			// The loss the counter exists to make visible, since splitting the
			// tier cannot prevent it: a flood of the top tier itself still
			// crowds out a later root's entry of that same tier, on (root,
			// path) as it always has. Truncated says only that the report is
			// short; this says a root escape is what went missing, which is the
			// difference between an operator ignoring the warning and reading
			// the log.
			name: "a root escape turned away by a full report of its own kind is counted as one",
			roots: []rootOffer{
				{junk: limit, junkReason: ReasonNotRegularFile},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantDropped:   [tierCount]int{tierRootEscape: 1},
			wantTruncated: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every element of Report.DroppedByTier,
			// Report.Truncated, and len(Report.Unmatched) plus the dropped
			// counts against the number of files offered.
			t.Parallel()

			offered := 0
			for _, offer := range tc.roots {
				offered += offer.junk
				if offer.reason != "" {
					offered++
				}
			}

			var report Report
			offerRoots(&report, tc.roots)

			if report.DroppedByTier != tc.wantDropped {
				t.Errorf("Report.DroppedByTier = [%s], want [%s] — the count says which tier "+
					"paid for a full report, and a household reading a truncated one has "+
					"nothing else to tell it whether anything worth reading was lost",
					showDropped(report.DroppedByTier), showDropped(tc.wantDropped))
			}
			if report.Truncated != tc.wantTruncated {
				t.Errorf("Report.Truncated = %t, want %t", report.Truncated, tc.wantTruncated)
			}

			// The two have to agree in both directions: a count with nothing in
			// it beside a report flagged as partial, or the reverse, means one
			// of the two branches in addUnmatched updated only half of what it
			// owes.
			dropped := 0
			for _, count := range report.DroppedByTier {
				dropped += count
			}
			if (dropped > 0) != report.Truncated {
				t.Errorf("Report.DroppedByTier totals %d while Report.Truncated = %t — the flag "+
					"and the counts describe the same event and are set together",
					dropped, report.Truncated)
			}

			// Nothing is lost silently: every file offered is either in the
			// list or counted in the tier that lost it. This is the arithmetic
			// the whole of #262 turns on.
			if kept := len(report.Unmatched); kept+dropped != offered {
				t.Errorf("the report keeps %d entries and counts %d dropped, want them to sum "+
					"to the %d offered — a file that is in neither place has gone from the "+
					"report without appearing in any count", kept, dropped, offered)
			}
		})
	}
}

// unmatchedPriorityCase is one reason and the tier unmatchedPriority has to put
// it in.
//
// constant is the identifier the reason is declared under, empty for a reason
// this package does not declare, so that TestUnmatchedPriorityNamesEveryReason
// can hold this table against what reasons.go actually says.
type unmatchedPriorityCase struct {
	name     string
	constant string
	reason   string
	want     int
}

// unmatchedPriorityCases is every reason reasons.go declares, plus reasons from
// outside it, each with the tier a full report is required to rank it by.
//
// A package-level variable rather than a table inside the test because two
// tests read it: one asserts the tiers, the other asserts that this list still
// names every constant the package has. Adding a Reason without adding it here
// fails the second one, which is the whole mechanism by which a new reason gets
// classified deliberately rather than by default.
var unmatchedPriorityCases = []unmatchedPriorityCase{
	{
		// The reason #222 is about: the scanner's only visible sign of a
		// symlink or other non-regular entry standing in for a file. Alone in
		// its tier since #262 — it shared one with the two probe-ceiling
		// reasons below, and sharing meant a flood of those could evict it on
		// (root, path) alone.
		name:     "a non-regular file is worth keeping over anything else",
		constant: "ReasonNotRegularFile",
		reason:   ReasonNotRegularFile,
		want:     0,
	},
	{
		// Documented where it is declared as indistinguishable from a crafted
		// file built to hit ffprobe's ceilings, which keeps it above
		// operational trouble — but in a tier of its own one below
		// ReasonNotRegularFile, not level with it: it is cheap to produce in
		// bulk, and #262 is what a bulk production of it used to buy.
		name:     "a probe output too large to read ranks just below it",
		constant: "ReasonProbeOutputTooLarge",
		reason:   ReasonProbeOutputTooLarge,
		want:     1,
	},
	{
		// The other reason in that tier, and the one #262's own flood is made
		// of. It ranks with ReasonProbeOutputTooLarge and below
		// ReasonNotRegularFile.
		name:     "a refusal ffprobe would not explain ranks in the same tier",
		constant: "ReasonProbeRefusalUnexplained",
		reason:   ReasonProbeRefusalUnexplained,
		want:     1,
	},
	{
		name:     "a file that could not be read is operational trouble",
		constant: "ReasonUnreadableFile",
		reason:   ReasonUnreadableFile,
		want:     2,
	},
	{
		name:     "a probe that timed out is operational trouble",
		constant: "ReasonProbeTimedOut",
		reason:   ReasonProbeTimedOut,
		want:     2,
	},
	{
		name:     "a truncated walk is operational trouble",
		constant: "ReasonWalkTruncated",
		reason:   ReasonWalkTruncated,
		want:     2,
	},
	{
		// The removal-skip #283 added: a scan that spent maxPrunedBytes
		// declines to reconcile the root at all rather than trust a skippedSet
		// it knows may be incomplete. That is a record of the scanner's own
		// defensive behaviour, the same thing ReasonWalkTruncated above is, so
		// it ranks with it rather than falling to ordinary junk — a report
		// under pressure must not drop the one entry saying why nothing was
		// removed.
		name:     "a pruned-byte sub-budget that ran out is operational trouble",
		constant: "ReasonPruneBudgetExhausted",
		reason:   ReasonPruneBudgetExhausted,
		want:     2,
	},
	{
		name:     "a truncated series folder is operational trouble",
		constant: "ReasonSeriesFolderTruncated",
		reason:   ReasonSeriesFolderTruncated,
		want:     2,
	},
	{
		name:     "an episode slot held by an excluded file is operational trouble",
		constant: "ReasonEpisodeSlotHeld",
		reason:   ReasonEpisodeSlotHeld,
		want:     2,
	},
	{
		name:     "an unreadable subtree is operational trouble",
		constant: "ReasonSubtreeUnreadable",
		reason:   ReasonSubtreeUnreadable,
		want:     2,
	},
	{
		name:     "a subtree too deep to walk is operational trouble",
		constant: "ReasonSubtreeTooDeep",
		reason:   ReasonSubtreeTooDeep,
		want:     2,
	},
	{
		name:     "a directory that looks renamed is operational trouble",
		constant: "ReasonDirectoryRenamed",
		reason:   ReasonDirectoryRenamed,
		want:     2,
	},
	{
		// The bulk of a pathological Extras tree, and so the entries the cap
		// exists to drop first.
		name:     "an extension this server does not play is ordinary junk",
		constant: "ReasonUnplayableExtension",
		reason:   ReasonUnplayableExtension,
		want:     3,
	},
	{
		// internal/naming's ReasonNoEpisodeNumber, as a literal: the whole point
		// of classifying by fallthrough is that this package does not import
		// naming to know about it, so the test does not either. If that string
		// ever changes, this row keeps passing and should — the claim is about
		// the tier a reason from outside lands in, not about naming's wording.
		name:   "a reason internal/naming records is ordinary junk",
		reason: "no leading episode number",
		want:   3,
	},
	{
		// A reason from a build that classified something this one has never
		// heard of, or a future constant nobody sorted. Ranking it as junk is
		// the safe default: it can be pushed out of a full report, but only by
		// entries already known to be worth more.
		name:   "a reason this build has never heard of is ordinary junk",
		reason: "a reason from some later version of this scanner",
		want:   3,
	},
	{
		name:   "an empty reason is ordinary junk",
		reason: "",
		want:   3,
	},
}

// TestUnmatchedPriority covers the tier each reason is ranked in. See scenario 4
// in the file header.
func TestUnmatchedPriority(t *testing.T) {
	t.Parallel()

	for _, tc := range unmatchedPriorityCases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: unmatchedPriority's return for one reason.
			t.Parallel()

			if got := unmatchedPriority(tc.reason); got != tc.want {
				t.Errorf("unmatchedPriority(%q) = %d, want %d — the tier decides what a full "+
					"report drops first", tc.reason, got, tc.want)
			}
		})
	}
}

// TestUnmatchedPriorityNamesEveryReason checks the tier table against the
// constants the package actually declares. See scenario 5 in the file header.
func TestUnmatchedPriorityNamesEveryReason(t *testing.T) {
	// Attributes checked: the set of Reason* constant names declared in
	// reasons.go and each one's value, against unmatchedPriorityCases.
	t.Parallel()

	// Read out of the source rather than listed here, so that this is a
	// question about the package rather than a second list to keep in step with
	// the first. unmatchedPriority classifies by fallthrough: a constant added
	// and never thought about is silently ordinary junk, which for the next
	// reason as security-relevant as ReasonNotRegularFile would reopen #222
	// without changing a line of status.go. This is the failure that stops
	// that, and updating this table is how a maintainer says which tier the new
	// reason belongs in.
	declared := declaredReasons(t)

	tabled := make(map[string]string, len(unmatchedPriorityCases))
	for _, tc := range unmatchedPriorityCases {
		if tc.constant == "" {
			continue
		}
		tabled[tc.constant] = tc.reason
	}

	for _, name := range slices.Sorted(maps.Keys(declared)) {
		value, ok := tabled[name]
		if !ok {
			t.Errorf("reasons.go declares %s and unmatchedPriorityCases does not rank it — a "+
				"reason nobody classified is ordinary junk by default, which a report under "+
				"pressure drops first", name)
			continue
		}
		if value != declared[name] {
			t.Errorf("unmatchedPriorityCases ranks %s as %q, but reasons.go declares it as %q "+
				"— the row is ranking a different reason than it names",
				name, value, declared[name])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tabled)) {
		if _, ok := declared[name]; !ok {
			t.Errorf("unmatchedPriorityCases names %s as a declared reason, but reasons.go "+
				"declares no such constant", name)
		}
	}
}

// declaredReasons is every Reason* constant reasons.go declares, by identifier,
// with its string value.
//
// Parsed rather than reflected over because a Go constant leaves nothing behind
// to reflect on: the names are gone by the time the test runs, and the names are
// exactly what is being checked.
func declaredReasons(t *testing.T) map[string]string {
	t.Helper()

	const source = "reasons.go"
	file, err := parser.ParseFile(token.NewFileSet(), source, nil, 0)
	if err != nil {
		t.Fatalf("%s could not be parsed: %v", source, err)
	}

	reasons := make(map[string]string)
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.CONST {
			continue
		}
		for _, spec := range genDecl.Specs {
			valueSpec, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range valueSpec.Names {
				if !strings.HasPrefix(name.Name, "Reason") || i >= len(valueSpec.Values) {
					continue
				}
				lit, ok := valueSpec.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s declares %s as something other than a string literal, which "+
						"this test cannot read", source, name.Name)
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("%s's %s could not be unquoted: %v", source, name.Name, err)
				}
				reasons[name.Name] = value
			}
		}
	}

	if len(reasons) == 0 {
		t.Fatalf("%s declares no Reason constants, which cannot be right — the parse found "+
			"nothing and every check below would pass vacuously", source)
	}
	return reasons
}
