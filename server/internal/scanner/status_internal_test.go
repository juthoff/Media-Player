// Tests for Report.addUnmatched and Report.clone: the cap that stops a
// pathological root from handing a polling client an unbounded list, the
// per-entry bound that stops one of that list's own paths from doing the same
// thing by itself, and the copy that carries the verdict out to a client.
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
// #425 is the same shape one tier further down, without anyone attacking
// anything: the six lookalike reasons — naming's three and this package's
// Indexed variant of each — used to fall through to ordinary junk, so a pair of
// claimants that draw alike was pushed out of a full report by any five hundred
// unparseable files beside it. They now sit in tierLookalike, between
// operational trouble and junk, and the rows that cite #425 plant a lookalike
// behind a junk flood and assert it, and its pair, survive — and that a
// lookalike flood in turn cannot bury an operational entry.
//
// droppedByTier is what makes the rest of that visible rather than merely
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
//  5. the tier table names every reason the package declares, and every reason
//     internal/naming declares too — checks: the set of Reason* constant names
//     in reasons.go and in internal/naming's own reasons.go, and each one's
//     value, against the table scenario 4 runs
//  6. which tier a truncated report's losses are charged to — checks: the whole
//     of Report.droppedByTier, tier by tier, and Report.Truncated, for an
//     overflow dropped on arrival, for an eviction, for #262's flood, and for
//     tierLookalike's three ways of paying or charging for a slot (#425)
//  7. truncateUnmatchedPath on its own, at and around the boundary, including a
//     multi-byte rune straddling it — checks: the function's return, its rune
//     count against maxUnmatchedPathRunes, and that the result is valid UTF-8
//  8. a share of maximal-length, worst-case-escaping paths, offered past the
//     500-entry cap — checks: len(Report.Unmatched), every kept entry's Path
//     against maxUnmatchedPathRunes, and the whole list's marshaled JSON size
//     against a ceiling derived from maxReportUnmatched and
//     maxUnmatchedPathRunes (#224)
//  9. an exact rank tie between a full report's own worst-kept entry and a
//     new candidate — checks: that the incumbent's Reason, not the
//     candidate's, survives at the worst slot, pinning that the eviction
//     boundary compares with < rather than <=
//  10. a candidate offered ahead of every already-kept entry, and one offered
//     behind all of them (including a prior top-of-range insert) — checks:
//     the final Path order, exercising both ends of the range
//     slices.BinarySearchFunc places a new candidate within
//  11. an insert below the cap, an insert that reaches the cap exactly, an
//     eviction once full, and a rejected candidate, in sequence — checks:
//     len(ranks) == len(Unmatched) and that ranks stays sorted, after each
//     step rather than only at the end
//  12. a set of non-ASCII, German-language paths offered out of their eventual
//     order — checks: the kept Path order against Go's own byte-wise string
//     comparison, since the tie-break below rank is by path and this
//     server's library paths are not guaranteed to be ASCII
//  13. a clone taken, then the original written to again (an eviction) —
//     checks: the clone's length and its first and last kept Paths are
//     unchanged, the direction scenario 2 does not cover (which only checks
//     that writing through the clone does not reach the original)
//  14. clone() on a nil *Report — checks: the call returns nil rather than
//     panicking, the shape getScanStatus is in before any scan has run
//  15. a lookalike pair — each of the three base reasons beside its Indexed
//     variant — offered behind a junk flood in its own root and in a later
//     one (#425) — checks: the Path and Reason of the two leading entries, in
//     path order, len(Report.Unmatched), Report.Truncated, the whole of
//     Report.droppedByTier, and kept plus dropped against the number offered
//  16. each Indexed lookalike reason beside its internal/naming base (#430) —
//     checks: the Indexed value equals the base value plus "; this file is one
//     the library currently plays", word for word
//  17. each lookalike reason, base and Indexed, read by any number of
//     claimants (#475) — checks: neither value contains a phrase from
//     twoClaimantPhrases, which commit to exactly two claimants or to more than
//     two, since every claimant of a withheld slot, season or series group
//     carries it, a lone pair and a third plainly different one alike
//  18. lookalike groups at the cap, offered with the collisions that tag their
//     rows (#458): a pair straddling the cap inside tierLookalike, a later
//     root's operational entry evicting a pair at the tail, a three-claimant
//     slot that can buy only one slot, a folder pair whose first folder alone
//     outnumbers the cap, and a group of more claimants than the cap — checks:
//     that every group has none or all of its claimants in the report, the
//     ranks and Unmatched pairing, len(Report.Unmatched), Report.Truncated, the
//     whole of Report.droppedByTier, kept plus dropped against offered, and
//     named Paths present, absent and leading
//  19. the WARN log key per tier and the attributes built from them (#459) —
//     checks: tierLogKeys holds a non-empty key for every tier and no key
//     twice, and droppedByTierAttrs returns 2*tierCount elements alternating
//     each tier's tierLogKeys entry with its Report.droppedByTier count, in
//     tier order
//  20. each episode and season-folder lookalike reason, base and Indexed, read
//     by a winner naming withholds only because its title mixes writing
//     systems (#534) — checks: each value, lowercased, contains "mixes writing
//     systems", since #439 and #502 withhold the slot with no lookalike beside
//     it, and still contains "look the same" for the lookalike case it already
//     covered
//
// Out of scope:
//   - A true end-to-end scenario driving a real Scanner.Scan (rather than
//     addUnmatched directly) under cap pressure. offerRoot/offerRoots above
//     already build a report the documented way scanAll itself does — one
//     LibrarySummary appended, then that root's findings offered, per root,
//     in order — so scenarios 1, 3 and 6 already exercise the exact call
//     pattern a real scan makes; the only thing a real filesystem-backed scan
//     would add is the walk itself, which status_test.go's existing
//     TestStatus scenarios already prove separately, at a cost this file's
//     scenarios are deliberately built to avoid (see the file-level comment
//     above on why this is package scanner, not an end-to-end test).
//   - What a scan does with the capped report, which is status_test.go's
//     end-to-end scenario: the wire count against the wire list.
//   - Carrying Truncated onto the contract's ScanReport, which is
//     internal/api's convert.go and its handlers_test.go.
//   - Whether internal/naming's ordinary reasons — every one but
//     ReasonPathNotRelative, tiered explicitly since #263, and the three
//     lookalike reasons, tiered explicitly since #425 — deserve a tier of
//     their own: this package classifies them by falling through to
//     tierOrdinary rather than by naming them individually, and scenario 4
//     covers each one at that tier for exactly that reason. Scenario 5 only
//     checks that every one of them is *named* in the table, not that
//     tierOrdinary is the right tier for it — a judgment call scenario 4's
//     table still makes by hand, one reason at a time.
package scanner

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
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
	r.addUnmatched(files, nil)
}

// rootOffer is one root's findings: a flood of entries at Extras/%05d.txt paths
// continuing from wherever the previous root's left off, and then at most one
// planted entry, offered last and named so that it sorts last too.
//
// Shared by the priority table and the droppedByTier one, because both describe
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
				report.addUnmatched(batch, nil)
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
	report.addUnmatched(unmatchedBatch(&next, maxReportUnmatched+1), nil)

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
	// plantedLookalike is one claimant of a slot, season or series another
	// claimant draws exactly like — the explanation a household needs for why
	// a title stopped changing, and since #425 ranked above bulk junk but
	// below plantedUnreadable's operational trouble.
	plantedLookalike = "Extras/zz-planted-lookalike.mkv"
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
			// of, and it is the junk that pays for the rescue. The other two
			// tiers join them in the five-tier row further down.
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
			// #425 in its smallest shape: a report filled with junk by an
			// earlier root, and a lookalike — a name that draws like another
			// claimant of its episode slot — arriving from a later one. Until
			// the lookalike reasons had a tier of their own they fell through to
			// junk and lost to it on (root, path); now the lookalike outranks
			// the flood and evicts one of it, the way a probe refusal does
			// above.
			name: "a lookalike from a later root evicts an earlier root's junk",
			roots: []rootOffer{
				{junk: limit},
				{reason: naming.ReasonConfusableEpisode, path: plantedLookalike},
			},
			wantLeading:   []string{plantedLookalike, "Extras/00000.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// The bound on #425 from above: a lookalike series folder yields
			// one row per file beneath it, so the tier sits below
			// tierOperational rather than in it. A flood of lookalike rows
			// from an earlier root must still give way to an unreadable
			// subtree from a later one — otherwise a decomposed folder name
			// could bury the trace of a wedged mount.
			name: "a lookalike flood from an earlier root cannot bury a later root's operational entry",
			roots: []rootOffer{
				{junk: limit, junkReason: naming.ReasonConfusableSeriesFolder},
				{reason: ReasonSubtreeUnreadable, path: plantedUnreadable},
			},
			wantLeading:   []string{plantedUnreadable, "Extras/00000.txt"},
			wantKept:      []string{"Extras/00498.txt"},
			wantDropped:   []string{"Extras/00499.txt"},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// The counterpoint that keeps #425 as narrow as #262: inside the
			// lookalike tier the six reasons compete only against each other,
			// on (root, path). An Indexed variant ranks with its base reason —
			// it says which claimant the library plays, not that the row is
			// worth more — so a later root's Indexed row does not reopen a
			// report already full of lookalikes.
			name: "an indexed lookalike does not evict an earlier root's lookalikes",
			roots: []rootOffer{
				{junk: limit, junkReason: naming.ReasonConfusableEpisode},
				{reason: ReasonConfusableEpisodeIndexed, path: plantedLookalike},
			},
			wantLeading:   []string{"Extras/00000.txt", "Extras/00001.txt"},
			wantKept:      []string{"Extras/00499.txt"},
			wantDropped:   []string{plantedLookalike},
			wantLen:       limit,
			wantTruncated: true,
		},
		{
			// All five tiers in one report, one per root after the first, each
			// arriving at a report that is already full or fills with it. The
			// order of the five leading entries is the whole of what
			// unmatchedPriority decides — the lookalike between operational
			// trouble and the junk since #425 — and it is junk, the only tier
			// nobody needs to read, that pays for the last arrival.
			name: "the five tiers lead the report in order",
			roots: []rootOffer{
				{junk: limit - 3, reason: ReasonProbeRefusalUnexplained, path: plantedProbeCeiling},
				{reason: naming.ReasonConfusableEpisode, path: plantedLookalike},
				{reason: ReasonSubtreeUnreadable, path: plantedUnreadable},
				{reason: ReasonNotRegularFile, path: plantedLink},
			},
			wantLeading: []string{
				plantedLink, plantedProbeCeiling, plantedUnreadable, plantedLookalike, "Extras/00000.txt",
			},
			wantKept:      []string{"Extras/00495.txt"},
			wantDropped:   []string{"Extras/00496.txt"},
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

// showDropped renders a droppedByTier array against tierLogKeys, so a row that
// fails says which tier was charged rather than printing five bare numbers
// whose positions the reader has to count.
func showDropped(dropped [tierCount]int) string {
	parts := make([]string, 0, tierCount)
	for tier, count := range dropped {
		parts = append(parts, fmt.Sprintf("%s %d", tierLogKeys[tier], count))
	}
	return strings.Join(parts, ", ")
}

// TestTierLogKeys covers the WARN log key each tier's dropped count is logged
// under, and the attribute list droppedByTierAttrs builds from them. See
// scenario 19 in the file header.
func TestTierLogKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// check is the subtest's assertion, run against the package's own
		// tierLogKeys rather than against literal key strings, so renaming a
		// key is a change to status.go alone.
		check func(t *testing.T)
	}{
		{
			// A tier with an empty key would log its count under "" — present
			// in the line, unreadable to anyone searching for it.
			name: "every tier has a non-empty key",
			check: func(t *testing.T) {
				// Attributes checked: tierLogKeys[tier] for every tier
				for tier := range tierCount {
					if tierLogKeys[tier] == "" {
						t.Errorf("tierLogKeys[%d] is empty — every tier needs a log key", tier)
					}
				}
			},
		},
		{
			// Two tiers sharing a key would make the second overwrite or
			// shadow the first in any handler that reads attributes by key.
			name: "no two tiers share a key",
			check: func(t *testing.T) {
				// Attributes checked: the set of tierLogKeys values
				seen := make(map[string]int, tierCount)
				for tier := range tierCount {
					key := tierLogKeys[tier]
					if first, ok := seen[key]; ok {
						t.Errorf("tierLogKeys[%d] = %q, the same key as tierLogKeys[%d]",
							tier, key, first)
						continue
					}
					seen[key] = tier
				}
			},
		},
		{
			// Distinct counts per tier, so a pairing that shifted one tier
			// over would put the wrong number beside a key and fail.
			name: "droppedByTierAttrs pairs each key with its own tier's count, in tier order",
			check: func(t *testing.T) {
				// Attributes checked: len of the result, each even element's
				// string value against tierLogKeys[tier], each odd element's
				// int value against Report.droppedByTier[tier]
				var report Report
				for tier := range tierCount {
					report.droppedByTier[tier] = 10*tier + 7
				}

				attrs := report.droppedByTierAttrs()

				if len(attrs) != 2*tierCount {
					t.Fatalf("len(droppedByTierAttrs()) = %d, want %d (a key and a count per tier)",
						len(attrs), 2*tierCount)
				}
				for tier := range tierCount {
					key, ok := attrs[2*tier].(string)
					if !ok {
						t.Errorf("droppedByTierAttrs()[%d] = %#v (%T), want the string key for tier %d",
							2*tier, attrs[2*tier], attrs[2*tier], tier)
					} else if key != tierLogKeys[tier] {
						t.Errorf("droppedByTierAttrs()[%d] = %q, want tierLogKeys[%d] = %q",
							2*tier, key, tier, tierLogKeys[tier])
					}
					count, ok := attrs[2*tier+1].(int)
					if !ok {
						t.Errorf("droppedByTierAttrs()[%d] = %#v (%T), want the int count for tier %d",
							2*tier+1, attrs[2*tier+1], attrs[2*tier+1], tier)
					} else if count != report.droppedByTier[tier] {
						t.Errorf("droppedByTierAttrs()[%d] = %d, want droppedByTier[%d] = %d",
							2*tier+1, count, tier, report.droppedByTier[tier])
					}
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.check(t)
		})
	}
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
		// wantDropped is the whole of Report.droppedByTier afterwards, written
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
		{
			// #425's bound from above, read through the counter: the
			// operational entry is kept, so the lookalike it displaced is what
			// was lost, and the operational tier pays nothing.
			name: "a lookalike evicted by an operational entry is charged to the lookalike tier",
			roots: []rootOffer{
				{junk: limit, junkReason: naming.ReasonConfusableEpisode},
				{reason: ReasonSubtreeUnreadable, path: plantedUnreadable},
			},
			wantDropped:   [tierCount]int{tierLookalike: 1},
			wantTruncated: true,
		},
		{
			// The loss the tier cannot prevent and the counter makes visible:
			// one pair's flood still crowds another pair's row out within the
			// tier, which status.go accepts the way #291 accepts it one tier up.
			name: "a lookalike turned away by a full report of lookalikes is counted as one",
			roots: []rootOffer{
				{junk: limit, junkReason: naming.ReasonConfusableSeasonFolder},
				{reason: ReasonConfusableSeasonFolderIndexed, path: plantedLookalike},
			},
			wantDropped:   [tierCount]int{tierLookalike: 1},
			wantTruncated: true,
		},
		{
			// #425 itself: the lookalike is kept, so the junk it displaced is
			// what was lost and the lookalike tier pays nothing.
			name: "a lookalike that evicts junk is charged to ordinary junk",
			roots: []rootOffer{
				{junk: limit},
				{reason: naming.ReasonConfusableSeriesFolder, path: plantedLookalike},
			},
			wantDropped:   [tierCount]int{tierOrdinary: 1},
			wantTruncated: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every element of Report.droppedByTier,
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

			if report.droppedByTier != tc.wantDropped {
				t.Errorf("Report.droppedByTier = [%s], want [%s] — the count says which tier "+
					"paid for a full report, and a household reading a truncated one has "+
					"nothing else to tell it whether anything worth reading was lost",
					showDropped(report.droppedByTier), showDropped(tc.wantDropped))
			}
			if report.Truncated != tc.wantTruncated {
				t.Errorf("Report.Truncated = %t, want %t", report.Truncated, tc.wantTruncated)
			}

			// The two have to agree in both directions: a count with nothing in
			// it beside a report flagged as partial, or the reverse, means one
			// of the two branches in addUnmatched updated only half of what it
			// owes.
			dropped := 0
			for _, count := range report.droppedByTier {
				dropped += count
			}
			if (dropped > 0) != report.Truncated {
				t.Errorf("Report.droppedByTier totals %d while Report.Truncated = %t — the flag "+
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
// constant is the identifier the reason is declared under in this package's own
// reasons.go, empty for a reason declared elsewhere or nowhere. namingConstant
// is the same for internal/naming's reasons.go. At most one of the two is ever
// set — a reason belongs to one package's Reason* set or the other's, never
// both — and TestUnmatchedPriorityNamesEveryReason holds each against what its
// own source actually declares.
type unmatchedPriorityCase struct {
	name           string
	constant       string
	namingConstant string
	reason         string
	want           int
}

// unmatchedPriorityCases is every reason reasons.go declares, every reason
// internal/naming's reasons.go declares, plus reasons from outside both, each
// with the tier a full report is required to rank it by.
//
// A package-level variable rather than a table inside the test because two
// tests read it: one asserts the tiers, the other asserts that this list still
// names every constant either package has. Adding a Reason to either
// reasons.go without adding it here fails the second one, which is the whole
// mechanism by which a new reason gets classified deliberately rather than by
// default.
var unmatchedPriorityCases = []unmatchedPriorityCase{
	{
		// The reason #222 is about: the scanner's only visible sign of a
		// symlink or other non-regular entry standing in for a file. Shared
		// its tier with the two probe-ceiling reasons below until #262, which
		// found that sharing meant a flood of those could evict it on (root,
		// path) alone; shares it now with naming.ReasonPathNotRelative below,
		// the other root-escape-shaped signal, since #263.
		name:     "a non-regular file is worth keeping over anything else",
		constant: "ReasonNotRegularFile",
		reason:   ReasonNotRegularFile,
		want:     0,
	},
	{
		// #263: internal/naming's own root-escape-shaped signal — a path that
		// is empty, absolute, or climbs out of the library root. Not known to
		// be reachable from an ordinary share write today (naming.go's own
		// path cleaning and the walk's root confinement both stand in front of
		// it), but classified alongside ReasonNotRegularFile rather than left
		// to fall through to tierOrdinary with the rest of internal/naming's
		// reasons, since a latent root-escape signal is still one.
		name:           "internal/naming's own root-escape signal ranks with the scanner's",
		namingConstant: "ReasonPathNotRelative",
		reason:         naming.ReasonPathNotRelative,
		want:           0,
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
		// #741: ffprobe running out of the memory ceiling this server set. As
		// cheap to provoke in bulk as the two above — a file that needs more
		// address space than the ceiling allows — so it ranks with them in
		// tierProbeCeiling rather than with operational trouble.
		name:     "a probe that ran out of its memory ceiling ranks in the same tier",
		constant: "ReasonProbeMemoryCeiling",
		reason:   ReasonProbeMemoryCeiling,
		want:     1,
	},
	{
		name:     "a file that could not be read is operational trouble",
		constant: "ReasonUnreadableFile",
		reason:   ReasonUnreadableFile,
		want:     2,
	},
	{
		// #780: a library file the media tools' own unprivileged identity
		// cannot read. The same kind of trouble as ReasonUnreadableFile beside
		// it — a permission on the mount, fixed by the operator, saying
		// nothing about the title — so it ranks with it.
		name:     "a file the media tools' account cannot read is operational trouble",
		constant: "ReasonNotReadableByChild",
		reason:   ReasonNotReadableByChild,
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
		// #270: the aggregate stand-in for every ReasonNotRegularFile finding
		// the walk could not afford to keep making past maxWalkedIrregular. It
		// ranks with ReasonWalkTruncated and ReasonPruneBudgetExhausted rather
		// than with the individual ReasonNotRegularFile findings that already
		// hold tierRootEscape above — it is a record of the walk's own
		// reporting cap having been spent, not itself a crafted-looking entry,
		// so it must not buy a root's flood a second slot in a full report at
		// tierRootEscape's price.
		name:     "an irregular-entry reporting cap that ran out is operational trouble",
		constant: "ReasonIrregularEntriesTruncated",
		reason:   ReasonIrregularEntriesTruncated,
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
		// #298: the aggregate stand-in for every ReasonEpisodeSlotHeld finding
		// one series folder's writeEpisodes call could not afford to keep
		// making past maxEpisodeSlotHeldFindings. It ranks with
		// ReasonEpisodeSlotHeld itself rather than at a different tier,
		// since it is only a report-shape cap on the same already-operational
		// condition, so it must not buy a folder's dot-rename-armed flood a
		// second tier's slot at another one's price.
		name:     "a per-folder episode-slot-held reporting cap that ran out is operational trouble",
		constant: "ReasonEpisodeSlotHeldTruncated",
		reason:   ReasonEpisodeSlotHeldTruncated,
		want:     2,
	},
	{
		// #464: the stand-in for every slot-held entry — individual or
		// per-folder aggregate — one library root's reconcileSeries call could
		// not afford to keep past maxRootEpisodeSlotHeldFindings. It ranks with
		// the two reasons it stands in for, for the same reason
		// ReasonEpisodeSlotHeldTruncated does: it is a report-shape cap on an
		// already-operational condition, so it must not buy a root's cascade a
		// slot at another tier's price.
		name:     "a per-root episode-slot-held reporting cap that ran out is operational trouble",
		constant: "ReasonEpisodeSlotHeldRootTruncated",
		reason:   ReasonEpisodeSlotHeldRootTruncated,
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
		// #425: a season folder withheld because its name draws like another
		// claimant of the same season number. Ordinary junk until #425, which
		// found a flood of unparseable files beside the pair pushed both rows
		// out of a full report — and these rows are the only thing that tells a
		// household why a season stopped changing. Above tierOrdinary for that,
		// below tierOperational because a lookalike folder yields one row per
		// file beneath it, uncapped by design.
		name:           "folders claiming a season number under lookalike names outrank junk",
		namingConstant: "ReasonConfusableSeasonFolder",
		reason:         naming.ReasonConfusableSeasonFolder,
		want:           3,
	},
	{
		// #419's withholding one level down, tiered with its season-folder
		// counterpart since #425.
		name:           "files claiming an episode slot under lookalike names outrank junk",
		namingConstant: "ReasonConfusableEpisode",
		reason:         naming.ReasonConfusableEpisode,
		want:           3,
	},
	{
		// #414's withholding one level up, for a series folder whose name
		// renders like another's — the one that can freeze an indexed series
		// outright (#443), tiered with its counterparts since #425.
		name:           "series folders under lookalike names outrank junk",
		namingConstant: "ReasonConfusableSeriesFolder",
		reason:         naming.ReasonConfusableSeriesFolder,
		want:           3,
	},
	{
		// #424: the scanner's variant of naming.ReasonConfusableSeasonFolder for
		// a claimant the library already plays. Ranks with its base reason
		// (#425) — it marks which row of the pair is which, it does not make
		// the row worth more, so a pair stays ordered by path.
		name:     "a lookalike season folder's indexed claimant ranks with its base reason",
		constant: "ReasonConfusableSeasonFolderIndexed",
		reason:   ReasonConfusableSeasonFolderIndexed,
		want:     3,
	},
	{
		// #424: the same variant one level down, for the episode slot, ranked
		// with its base reason (#425).
		name:     "a lookalike episode slot's indexed claimant ranks with its base reason",
		constant: "ReasonConfusableEpisodeIndexed",
		reason:   ReasonConfusableEpisodeIndexed,
		want:     3,
	},
	{
		// #414: the scanner's variant of naming.ReasonConfusableSeriesFolder for
		// a file the library already plays, ranked with its base reason (#425).
		name:     "a lookalike series folder's indexed claimant ranks with its base reason",
		constant: "ReasonConfusableSeriesFolderIndexed",
		reason:   ReasonConfusableSeriesFolderIndexed,
		want:     3,
	},
	{
		// #601: the series-folder withholding for a series keyed by the show
		// its files embed, tiered with its folder counterpart.
		name:           "shows under lookalike names outrank junk",
		namingConstant: "ReasonConfusableShow",
		reason:         naming.ReasonConfusableShow,
		want:           3,
	},
	{
		name:     "a lookalike show's indexed claimant ranks with its base reason",
		constant: "ReasonConfusableShowIndexed",
		reason:   ReasonConfusableShowIndexed,
		want:     3,
	},
	{
		// The bulk of a pathological Extras tree, and so the entries the cap
		// exists to drop first.
		name:     "an extension this server does not play is ordinary junk",
		constant: "ReasonUnplayableExtension",
		reason:   ReasonUnplayableExtension,
		want:     4,
	},
	{
		// The rest of internal/naming's reasons, ReasonPathNotRelative and the
		// three lookalike reasons above excepted, all land here by the same
		// fallthrough — the files a household's own naming produced that
		// simply did not parse. Each gets
		// its own row rather than one stand-in, because
		// TestUnmatchedPriorityNamesEveryReason now requires every constant
		// naming's reasons.go declares to be named here, so a future addition
		// on that side has to be tiered by hand rather than inherit this tier
		// silently.
		name:           "a filename with nothing left once its extension and punctuation are stripped is ordinary junk",
		namingConstant: "ReasonNoTitle",
		reason:         naming.ReasonNoTitle,
		want:           4,
	},
	{
		name:           "a file not exactly one season folder below its series is ordinary junk",
		namingConstant: "ReasonNoSeasonFolder",
		reason:         naming.ReasonNoSeasonFolder,
		want:           4,
	},
	{
		// #613: the opt-in's refusal of a bare folder beside word-form ones is
		// the same household-naming outcome as ReasonNoSeasonFolder, which is
		// what it would have been without the opt-in.
		name:           "a bare-number folder beside word-form season folders is ordinary junk",
		namingConstant: "ReasonBareSeasonBesideExplicit",
		reason:         naming.ReasonBareSeasonBesideExplicit,
		want:           4,
	},
	{
		// #613: a bare season withheld because the series could not be read in
		// full. Ordinary, like its sibling above: the folder-level truncation
		// row that explains it is already ranked in tierOperational.
		name:           "a bare-number folder withheld for an incomplete series is ordinary junk",
		namingConstant: "ReasonBareSeasonIncomplete",
		reason:         naming.ReasonBareSeasonIncomplete,
		want:           4,
	},
	{
		name:           "a filename with no leading episode number is ordinary junk",
		namingConstant: "ReasonNoEpisodeNumber",
		reason:         naming.ReasonNoEpisodeNumber,
		want:           4,
	},
	{
		name:           "a leading episode number of zero is ordinary junk",
		namingConstant: "ReasonEpisodeNumberZero",
		reason:         naming.ReasonEpisodeNumberZero,
		want:           4,
	},
	{
		name:           "a leading number too large to be an episode number is ordinary junk",
		namingConstant: "ReasonEpisodeNumberTooLarge",
		reason:         naming.ReasonEpisodeNumberTooLarge,
		want:           4,
	},
	{
		name:           "a second file claiming an episode slot another already took is ordinary junk",
		namingConstant: "ReasonDuplicateEpisode",
		reason:         naming.ReasonDuplicateEpisode,
		want:           4,
	},
	{
		name:           "a second folder claiming a season number another already took is ordinary junk",
		namingConstant: "ReasonDuplicateSeasonFolder",
		reason:         naming.ReasonDuplicateSeasonFolder,
		want:           4,
	},
	{
		// A reason from a build that classified something this one has never
		// heard of, or a future constant nobody sorted. Ranking it as junk is
		// the safe default: it can be pushed out of a full report, but only by
		// entries already known to be worth more.
		name:   "a reason this build has never heard of is ordinary junk",
		reason: "a reason from some later version of this scanner",
		want:   4,
	},
	{
		name:   "an empty reason is ordinary junk",
		reason: "",
		want:   4,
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
// constants each package actually declares — this one's own reasons.go, and,
// since #263, internal/naming's. See scenario 5 in the file header.
func TestUnmatchedPriorityNamesEveryReason(t *testing.T) {
	// Attributes checked: the set of Reason* constant names declared in
	// reasons.go and in internal/naming's own reasons.go, and each one's value,
	// against unmatchedPriorityCases.
	t.Parallel()

	// Read out of the two sources rather than listed here, so that this is a
	// question about the two packages rather than a second list to keep in step
	// with the first. unmatchedPriority names the reasons of its four upper
	// tiers explicitly and classifies everything else by fallthrough: a
	// constant added and never thought about is silently ordinary junk, which
	// for the next reason as security-relevant as ReasonNotRegularFile would
	// reopen #222 (naming.ReasonPathNotRelative was exactly that gap, closed by
	// #263), and for the next one as explanatory as the lookalike reasons would
	// reopen #425, without changing a line of status.go. This is the failure
	// that stops that, and updating this table is how a maintainer says which
	// tier the new reason belongs in — explicitly, even when the answer is "the
	// same fallthrough tier as its siblings".
	scannerTabled := make(map[string]string, len(unmatchedPriorityCases))
	namingTabled := make(map[string]string, len(unmatchedPriorityCases))
	for _, tc := range unmatchedPriorityCases {
		switch {
		case tc.constant != "":
			scannerTabled[tc.constant] = tc.reason
		case tc.namingConstant != "":
			namingTabled[tc.namingConstant] = tc.reason
		}
	}

	checkReasonsTabled(t, "reasons.go", declaredReasons(t, "reasons.go"), scannerTabled)
	checkReasonsTabled(t, "internal/naming's reasons.go",
		declaredReasons(t, "../naming/reasons.go"), namingTabled)
}

// checkReasonsTabled fails the test for every name declared holds that tabled
// does not classify, for every name tabled classifies with a value that has
// drifted from what declared says for it, and for every name tabled
// classifies that declared does not hold at all — the three ways an
// unmatchedPriorityCases subset and the source it is meant to mirror can fall
// out of step. label names that source, for the failure messages only.
func checkReasonsTabled(t *testing.T, label string, declared, tabled map[string]string) {
	t.Helper()

	for _, name := range slices.Sorted(maps.Keys(declared)) {
		value, ok := tabled[name]
		if !ok {
			t.Errorf("%s declares %s and unmatchedPriorityCases does not rank it — a "+
				"reason nobody classified is ordinary junk by default, which a report under "+
				"pressure drops first", label, name)
			continue
		}
		if value != declared[name] {
			t.Errorf("unmatchedPriorityCases ranks %s as %q, but %s declares it as %q "+
				"— the row is ranking a different reason than it names",
				name, value, label, declared[name])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tabled)) {
		if _, ok := declared[name]; !ok {
			t.Errorf("unmatchedPriorityCases names %s as a reason declared by %s, but it "+
				"declares no such constant", name, label)
		}
	}
}

// declaredReasons is every Reason* constant source declares, by identifier,
// with its string value. source is a path to a reasons.go, this package's own
// or internal/naming's, relative to this package's directory — where go test
// sets the working directory, which is what lets "../naming/reasons.go" reach
// the other package's file without a module-aware loader.
//
// Parsed rather than reflected over because a Go constant leaves nothing behind
// to reflect on: the names are gone by the time the test runs, and the names are
// exactly what is being checked.
func declaredReasons(t *testing.T, source string) map[string]string {
	t.Helper()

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

// TestTruncateUnmatchedPath covers the boundary maxUnmatchedPathRunes enforces
// on its own, independent of addUnmatched's cap on entry count. See scenario 7
// in the file header.
func TestTruncateUnmatchedPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "an empty path is returned unchanged",
			path: "",
			want: "",
		},
		{
			name: "an ordinary path well under the bound is returned unchanged",
			path: "Inspector Morse/Extras/behind-the-scenes.mp4",
			want: "Inspector Morse/Extras/behind-the-scenes.mp4",
		},
		{
			name: "a path exactly at the bound is returned unchanged",
			path: strings.Repeat("a", maxUnmatchedPathRunes),
			want: strings.Repeat("a", maxUnmatchedPathRunes),
		},
		{
			name: "a path one rune past the bound loses exactly that rune",
			path: strings.Repeat("a", maxUnmatchedPathRunes+1),
			want: strings.Repeat("a", maxUnmatchedPathRunes),
		},
		{
			// A nested share deep and long enough to spell many times the bound in
			// one path — the shape #224 is about — is still cut to exactly the
			// bound, not merely reduced.
			name: "a path far past the bound is cut to exactly the bound",
			path: strings.Repeat("a", 10*maxUnmatchedPathRunes),
			want: strings.Repeat("a", maxUnmatchedPathRunes),
		},
		{
			// "€" is three bytes in UTF-8. Cutting mid-rune would split it into
			// invalid UTF-8, the same failure truncateReason's own doc guards
			// against for Reason.
			name: "a multi-byte rune straddling the bound is kept whole or dropped whole",
			path: strings.Repeat("€", maxUnmatchedPathRunes+5),
			want: strings.Repeat("€", maxUnmatchedPathRunes),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: truncateUnmatchedPath's return, its rune count
			// against maxUnmatchedPathRunes, and that the result is valid UTF-8.
			t.Parallel()

			got := truncateUnmatchedPath(tc.path)
			if got != tc.want {
				t.Errorf("truncateUnmatchedPath(%d runes) returned %d runes, want %d",
					utf8.RuneCountInString(tc.path), utf8.RuneCountInString(got),
					utf8.RuneCountInString(tc.want))
			}
			if n := utf8.RuneCountInString(got); n > maxUnmatchedPathRunes {
				t.Errorf("truncateUnmatchedPath returned %d runes, want at most %d — the bound "+
					"this function exists to enforce", n, maxUnmatchedPathRunes)
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateUnmatchedPath returned invalid UTF-8: %q", got)
			}
		})
	}
}

// TestReportAddUnmatchedBoundsResponseSize proves that maxUnmatchedPathRunes
// keeps a pathological share's report inside a defined ceiling even at
// maxReportUnmatched's own 500-entry cap — the scenario #224 was opened for,
// flagged during review of #27. See scenario 8 in the file header, and
// maxUnmatchedPathRunes' own doc for the arithmetic this asserts.
func TestReportAddUnmatchedBoundsResponseSize(t *testing.T) {
	t.Parallel()

	// A crafted path built entirely from a control character: every rune
	// encoding/json must escape as \u00XX, six bytes each, rather than pass
	// through as one byte the way an ordinary filename would — the worst case
	// #224 itself names ("JSON-escaped control characters"), and a legal
	// filename on this server's target filesystems, which forbid only "/" and
	// NUL. Four times the bound, so the offer is genuinely long before
	// truncateUnmatchedPath ever sees it, not merely equal to what it must cut
	// to.
	craftedPath := strings.Repeat("\x01", 4*maxUnmatchedPathRunes)

	var report Report
	report.Libraries = append(report.Libraries, LibrarySummary{Name: "Crafted Share", Type: library.TypeMovie})

	// Past the entry cap too, so this asserts the worst case a real scan could
	// offer: every one of the 500 kept entries is one of the maximal-length
	// candidates, not diluted by shorter ones.
	files := make([]library.UnmatchedFile, maxReportUnmatched+50)
	for i := range files {
		files[i] = library.UnmatchedFile{Path: craftedPath, Reason: ReasonUnplayableExtension}
	}
	report.addUnmatched(files, nil)

	if got := len(report.Unmatched); got != maxReportUnmatched {
		t.Fatalf("the report holds %d entries, want %d — the entry cap is what the byte ceiling "+
			"below assumes", got, maxReportUnmatched)
	}

	for i, f := range report.Unmatched {
		if n := utf8.RuneCountInString(f.Path); n > maxUnmatchedPathRunes {
			t.Errorf("report.Unmatched[%d].Path is %d runes, want at most %d — every kept entry "+
				"has to respect the bound, not merely the list as a whole", i, n, maxUnmatchedPathRunes)
		}
	}

	body, err := json.Marshal(report.Unmatched)
	if err != nil {
		t.Fatalf("json.Marshal(report.Unmatched): %v", err)
	}

	// Six bytes is \uXXXX's own worst case per rune, and 256 bytes is a
	// generous allowance per entry for the JSON structure and Reason around
	// each Path — far more than ReasonUnplayableExtension's actual length —
	// so the ceiling is a statement about Path's bound rather than an
	// assumption about Reason's.
	const perEntryOverheadBytes = 256
	ceiling := maxReportUnmatched * (maxUnmatchedPathRunes*6 + perEntryOverheadBytes)
	if len(body) > ceiling {
		t.Errorf("a pathological report's unmatched list marshals to %d bytes, want at most %d — "+
			"maxUnmatchedPathRunes is supposed to keep a getScanStatus response bounded even at "+
			"the 500-entry cap (#224)", len(body), ceiling)
	}
}

// unmatchedPaths is a formatting helper for a failed assertion's error
// message: the Path of every entry a report currently keeps, in order.
func unmatchedPaths(files []library.UnmatchedFile) []string {
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	return paths
}

// TestReportAddUnmatchedRankTieKeepsIncumbent proves the eviction boundary in
// addUnmatched compares with < rather than <=: a candidate whose rank exactly
// ties the current worst-kept entry must not displace it, or a rescan of an
// unchanged, already-capped library would churn the tail of an otherwise
// stable report on every run. See scenario 9 in the file header.
func TestReportAddUnmatchedRankTieKeepsIncumbent(t *testing.T) {
	t.Parallel()

	next := 0
	var report Report
	report.addUnmatched(unmatchedBatch(&next, maxReportUnmatched), nil)
	if report.Truncated {
		t.Fatalf("the report is already truncated at exactly maxReportUnmatched entries")
	}

	worstPath := report.Unmatched[maxReportUnmatched-1].Path

	// currentRoot() is unchanged (no further LibrarySummary is appended), so
	// this candidate's root matches the incumbent's. Its Path matches too, so
	// only priority and root and path — the three fields unmatchedRank
	// actually compares — need to tie; Reason plays no part in rank, which is
	// what makes the two entries distinguishable below without changing their
	// rank.
	const tieReason = "a tied candidate, distinguishable only by this Reason"
	report.addUnmatched([]library.UnmatchedFile{{Path: worstPath, Reason: tieReason}}, nil)

	if got := len(report.Unmatched); got != maxReportUnmatched {
		t.Fatalf("len(report.Unmatched) = %d after a tied offer, want %d — a tie must not grow the "+
			"list", got, maxReportUnmatched)
	}
	if got := report.Unmatched[maxReportUnmatched-1].Reason; got == tieReason {
		t.Errorf("the tied candidate replaced the incumbent at the worst slot — addUnmatched's "+
			"eviction boundary is comparing with <= rather than <, so a rank tie would churn an "+
			"already-stable report's tail on every rescan; got Reason %q", got)
	}
}

// TestReportAddUnmatchedInsertsAtBothRangeEnds proves the binary search that
// places a new candidate among an already-kept, sorted set lands correctly at
// both extremes of slices.BinarySearchFunc's return range — index 0, when the
// candidate belongs ahead of everything kept, and len(ranks), when it belongs
// behind everything kept — as opposed to the middle-of-the-list insertions
// this file's other scenarios already exercise incidentally. See scenario 10
// in the file header.
func TestReportAddUnmatchedInsertsAtBothRangeEnds(t *testing.T) {
	t.Parallel()

	var report Report
	report.addUnmatched([]library.UnmatchedFile{
		{Path: "Extras/m1.txt", Reason: ReasonUnplayableExtension},
		{Path: "Extras/m2.txt", Reason: ReasonUnplayableExtension},
		{Path: "Extras/m3.txt", Reason: ReasonUnplayableExtension},
	}, nil)

	// Sorts ahead of every kept entry: the binary search must return index 0.
	report.addUnmatched([]library.UnmatchedFile{{Path: "Extras/a-first.txt", Reason: ReasonUnplayableExtension}}, nil)
	// Sorts behind every kept entry, including the one just inserted at index
	// 0: the binary search must return len(ranks).
	report.addUnmatched([]library.UnmatchedFile{{Path: "Extras/z-last.txt", Reason: ReasonUnplayableExtension}}, nil)

	want := []string{"Extras/a-first.txt", "Extras/m1.txt", "Extras/m2.txt", "Extras/m3.txt", "Extras/z-last.txt"}
	if got := unmatchedPaths(report.Unmatched); !slices.Equal(got, want) {
		t.Errorf("report.Unmatched paths = %v, want %v", got, want)
	}
}

// checkRanksPairWithUnmatched asserts the invariant addUnmatched's own
// comment states: ranks[i] describes Unmatched[i] for every i, both slices
// the same length, and ranks itself still sorted. Callers must offer only
// paths short enough that truncateUnmatchedPath leaves untouched — ranks[i]
// records a path before truncation, Unmatched[i].Path after, so the two would
// legitimately differ on a truncated entry without the invariant being
// broken.
func checkRanksPairWithUnmatched(t *testing.T, label string, r *Report) {
	t.Helper()

	if len(r.ranks) != len(r.Unmatched) {
		t.Fatalf("%s: len(ranks) = %d, len(Unmatched) = %d, want equal", label, len(r.ranks), len(r.Unmatched))
	}
	for i := range r.ranks {
		if r.ranks[i].path != r.Unmatched[i].Path {
			t.Errorf("%s: ranks[%d].path = %q, Unmatched[%d].Path = %q, want the same path",
				label, i, r.ranks[i].path, i, r.Unmatched[i].Path)
		}
		if i > 0 && r.ranks[i-1].compare(r.ranks[i]) > 0 {
			t.Errorf("%s: ranks[%d] sorts after ranks[%d] — the kept list is no longer in rank order",
				label, i-1, i)
		}
	}
}

// TestReportRanksStayPairedWithUnmatched drives Report.addUnmatched through
// every path that touches ranks and Unmatched together — an insert below the
// cap, an insert that reaches the cap exactly, an eviction once full, and a
// rejected candidate that changes neither slice — checking the invariant
// addUnmatched's own comment states after each step rather than only at a
// final assertion. See scenario 11 in the file header.
func TestReportRanksStayPairedWithUnmatched(t *testing.T) {
	t.Parallel()

	var report Report

	report.addUnmatched([]library.UnmatchedFile{{Path: "Extras/b.txt", Reason: ReasonUnplayableExtension}}, nil)
	checkRanksPairWithUnmatched(t, "after the first insert", &report)

	report.addUnmatched([]library.UnmatchedFile{{Path: "Extras/d.txt", Reason: ReasonUnplayableExtension}}, nil)
	checkRanksPairWithUnmatched(t, "after a second insert", &report)

	next := 0
	report.addUnmatched(unmatchedBatchOf(&next, maxReportUnmatched-2, ReasonUnplayableExtension), nil)
	checkRanksPairWithUnmatched(t, "after filling to the cap", &report)
	if report.Truncated {
		t.Fatalf("the report is truncated at exactly the cap")
	}

	// Evict: tierRootEscape outranks tierOrdinary regardless of path, so this
	// beats every entry filled above it, including the current worst.
	report.addUnmatched([]library.UnmatchedFile{{Path: "Extras/planted.mkv", Reason: ReasonNotRegularFile}}, nil)
	checkRanksPairWithUnmatched(t, "after an eviction", &report)
	if !report.Truncated {
		t.Fatalf("the report is not truncated after an eviction past the cap")
	}

	// Reject: "zzz" sorts behind every path offered above (the numeric flood,
	// "b.txt", and "planted.mkv" outranks by tier rather than by path), so
	// this candidate ranks behind the current worst entry and neither slice
	// should change shape.
	beforeLen := len(report.Unmatched)
	report.addUnmatched([]library.UnmatchedFile{{Path: "Extras/zzz-reject.txt", Reason: ReasonUnplayableExtension}}, nil)
	checkRanksPairWithUnmatched(t, "after a rejected candidate", &report)
	if len(report.Unmatched) != beforeLen {
		t.Fatalf("len(report.Unmatched) changed from %d to %d on a rejected candidate",
			beforeLen, len(report.Unmatched))
	}
}

// TestReportAddUnmatchedOrdersNonASCIIPaths proves the path tie-break sorts a
// non-ASCII path the same way Go's own string comparison would. This package
// makes no claim to locale-aware collation; the point is only that a German
// path with umlauts and an eszett behaves the same as an ASCII one — neither
// crashing nor silently dropped — since this server's library paths are not
// guaranteed to be ASCII. See scenario 12 in the file header.
func TestReportAddUnmatchedOrdersNonASCIIPaths(t *testing.T) {
	t.Parallel()

	// Offered out of their eventual sort order, so a report that merely kept
	// offer order would pass this test by accident.
	files := []library.UnmatchedFile{
		{Path: "Extras/Zebra.txt", Reason: ReasonUnplayableExtension},
		{Path: "Extras/Übersicht.txt", Reason: ReasonUnplayableExtension},
		{Path: "Extras/äpfel.txt", Reason: ReasonUnplayableExtension},
		{Path: "Extras/Äpfel.txt", Reason: ReasonUnplayableExtension},
		{Path: "Extras/Straße.txt", Reason: ReasonUnplayableExtension},
	}
	var report Report
	report.addUnmatched(files, nil)

	want := unmatchedPaths(files)
	slices.Sort(want)

	if got := unmatchedPaths(report.Unmatched); !slices.Equal(got, want) {
		t.Errorf("report.Unmatched paths = %v, want %v (Go's own byte-wise string order)", got, want)
	}
}

// TestReportCloneIsIndependentAfterFurtherWrites proves clone() isolation in
// the direction TestReportCloneCarriesTruncated does not cover: a caller who
// took a clone and then watches the scanner keep mutating the original (an
// eviction, in particular, which reslices Unmatched and reuses spare
// capacity) must still see the report exactly as it stood at the moment of
// the clone. See scenario 13 in the file header.
func TestReportCloneIsIndependentAfterFurtherWrites(t *testing.T) {
	t.Parallel()

	next := 0
	var report Report
	report.addUnmatched(unmatchedBatch(&next, maxReportUnmatched), nil)

	copied := report.clone()
	wantLen := len(copied.Unmatched)
	wantFirst := copied.Unmatched[0].Path
	wantLast := copied.Unmatched[wantLen-1].Path

	// An eviction on the original, past the clone: evictTail reslices
	// report.Unmatched shorter and slices.Insert then reuses that spare
	// capacity rather than allocate, which is exactly the case worth pinning explicitly
	// rather than trusting slices.Clone's own independence by inference.
	report.addUnmatched([]library.UnmatchedFile{{Path: "Extras/zz-after-clone.txt", Reason: ReasonNotRegularFile}}, nil)

	if got := len(copied.Unmatched); got != wantLen {
		t.Errorf("len(copied.Unmatched) = %d after a further write to the original, want %d unchanged",
			got, wantLen)
	}
	if got := copied.Unmatched[0].Path; got != wantFirst {
		t.Errorf("copied.Unmatched[0].Path = %q after a further write to the original, want %q unchanged",
			got, wantFirst)
	}
	if got := copied.Unmatched[wantLen-1].Path; got != wantLast {
		t.Errorf("copied.Unmatched[%d].Path = %q after a further write to the original, want %q unchanged",
			wantLen-1, got, wantLast)
	}
}

// TestReportCloneNil proves clone() on a nil *Report returns nil rather than
// panicking — the shape getScanStatus is in before any scan has ever run. See
// scenario 14 in the file header.
func TestReportCloneNil(t *testing.T) {
	t.Parallel()

	var report *Report
	if got := report.clone(); got != nil {
		t.Errorf("(*Report)(nil).clone() = %+v, want nil", got)
	}
}

// Paths for the two claimants TestReportAddUnmatchedKeepsLookalikePair
// plants behind a junk flood.
//
// The Indexed claimant is given the earlier-sorting name on purpose: the pair
// is ordered by path within its tier, not by which reason it carries, so a
// report that put the base reason first would be ranking the Indexed variant
// below its base — the very thing status.go's tierLookalike doc says it must
// not do.
const (
	// lookalikeIndexedPath is the claimant the library already plays, which
	// carries the Indexed variant of the pair's reason.
	lookalikeIndexedPath = "Extras/zz-lookalike-indexed.mkv"
	// lookalikeTwinPath is the claimant withheld for drawing like it, which
	// carries the pair's base reason.
	lookalikeTwinPath = "Extras/zz-lookalike-twin.mkv"
)

// lookalikeReasonPairs is every lookalike reason internal/naming declares
// beside this package's Indexed variant of it — the three pairs
// TestReportAddUnmatchedKeepsLookalikePair plants behind a junk flood,
// TestLookalikeIndexedReasonsExtendBase holds in step with one another,
// TestLookalikeReasonsHoldForAnyClaimantCount reads for a count of claimants
// and TestLookalikeReasonsCoverMixedScriptWinner reads for a winner withheld
// for mixing scripts. All four run in parallel over this one slice, so none may
// reorder or append to it.
var lookalikeReasonPairs = []struct {
	// name labels the pair in the subtest name.
	name string
	// base is the reason internal/naming records for the withheld twin.
	base string
	// indexed is this package's variant of base for the claimant the
	// library already plays.
	indexed string
	// scriptRule records whether internal/naming also withholds this reason's
	// slot for a winner whose title mixes scripts beyond UTS #39 Highly
	// Restrictive with no lookalike claimant beside it (#439, #502), so the
	// reason must explain that case as well as a lookalike.
	scriptRule bool
}{
	{name: "episode", base: naming.ReasonConfusableEpisode, indexed: ReasonConfusableEpisodeIndexed, scriptRule: true},
	{name: "season folder", base: naming.ReasonConfusableSeasonFolder, indexed: ReasonConfusableSeasonFolderIndexed, scriptRule: true},
	// False by decision, not omission: naming applies no script rule to series
	// folders, which have no slot to yield (#503; naming's doc.go).
	{name: "series folder", base: naming.ReasonConfusableSeriesFolder, indexed: ReasonConfusableSeriesFolderIndexed, scriptRule: false},
}

// indexedReasonSuffix is the clause every Indexed lookalike reason in
// reasons.go appends to its internal/naming base, stated once here so
// TestLookalikeIndexedReasonsExtendBase checks each literal against it.
const indexedReasonSuffix = "; this file is one the library currently plays"

// TestLookalikeIndexedReasonsExtendBase covers #430: each Indexed lookalike
// reason in reasons.go is a hand-copied literal of its internal/naming base
// plus indexedReasonSuffix, so rewording a base reason without its Indexed
// variant would leave the two claimants of one pair explaining themselves in
// different words. See scenario 16 in the file header.
func TestLookalikeIndexedReasonsExtendBase(t *testing.T) {
	t.Parallel()

	for _, pair := range lookalikeReasonPairs {
		t.Run(pair.name, func(t *testing.T) {
			// Attributes checked: the Indexed reason's value against its
			// naming base plus indexedReasonSuffix.
			t.Parallel()

			if want := pair.base + indexedReasonSuffix; pair.indexed != want {
				t.Errorf("Indexed reason = %q, want %q — the Indexed variant must be its naming "+
					"base reason word for word, plus %q (#430)", pair.indexed, want, indexedReasonSuffix)
			}
		})
	}
}

// twoClaimantPhrases are the phrases a lookalike reason would use if it
// assumed its slot, season or series group had exactly two claimants — the
// wording #475 replaced — or more than two, which a plain lookalike pair
// would read as false. Each is matched against the reason lowercased.
var twoClaimantPhrases = []string{
	// No bare "two": the current wording's "at least two of their names" names
	// no count of claimants and must keep passing.
	"two files",
	"two folders",
	"two series folders",
	"the two",
	"both",
	"pair",
	"either",
	// The trailing space lets the plural "the others" through, which names no count.
	"the other ",
	// "Several" reads as three or more, false for the common case of a pair.
	"several",
}

// TestLookalikeReasonsHoldForAnyClaimantCount covers #475: every claimant of a
// withheld slot or season carries its lookalike reason, a third plainly
// different file or folder beside a lookalike pair included, and every folder
// of a three-way series group carries the series one. A reason that says "two
// files" is therefore false for the third claimant, so neither the naming base
// nor this package's Indexed variant may commit to a count of two. See
// scenario 17 in the file header.
func TestLookalikeReasonsHoldForAnyClaimantCount(t *testing.T) {
	t.Parallel()

	for _, pair := range lookalikeReasonPairs {
		t.Run(pair.name, func(t *testing.T) {
			// Attributes checked: the base and Indexed reasons' values against
			// every phrase in twoClaimantPhrases.
			t.Parallel()

			for _, reason := range []string{pair.base, pair.indexed} {
				lower := strings.ToLower(reason)
				for _, phrase := range twoClaimantPhrases {
					if strings.Contains(lower, phrase) {
						t.Errorf("reason %q contains %q — every claimant of a withheld slot, season or "+
							"series group carries this reason, a third one included, so it must not "+
							"commit to two claimants (#475)", reason, phrase)
					}
				}
			}
		})
	}
}

// TestLookalikeReasonsCoverMixedScriptWinner covers #534: since #439 and #502
// internal/naming withholds an episode or season number also when the winning
// title merely mixes writing systems beyond UTS #39 Highly Restrictive, with no
// lookalike claimant beside it. A reason that speaks only of names looking the
// same is then false for that winner, so every pair with scriptRule set must
// name the mixed-script case in both its naming base and its Indexed variant,
// and must still name the lookalike case it already covered. A pair without
// scriptRule must not name it, since no such winner reaches that reason. See
// scenario 20 in the file header.
func TestLookalikeReasonsCoverMixedScriptWinner(t *testing.T) {
	t.Parallel()

	for _, pair := range lookalikeReasonPairs {
		t.Run(pair.name, func(t *testing.T) {
			// Attributes checked: the base and Indexed reasons' values,
			// lowercased, against "mixes writing systems" and "look the same".
			t.Parallel()

			for _, reason := range []string{pair.base, pair.indexed} {
				lower := strings.ToLower(reason)
				if !pair.scriptRule {
					if strings.Contains(lower, "mixes writing systems") {
						t.Errorf("reason %q contains %q, but naming applies no script rule to this "+
							"level (#503, #534)", reason, "mixes writing systems")
					}
					continue
				}
				if !strings.Contains(lower, "mixes writing systems") {
					t.Errorf("reason %q does not contain %q — naming withholds a winner whose title "+
						"mixes writing systems with no lookalike beside it, so the reason must say "+
						"so (#502, #534)", reason, "mixes writing systems")
				}
				if !strings.Contains(lower, "look the same") {
					t.Errorf("reason %q does not contain %q — the lookalike case this reason already "+
						"covered must stay named beside the mixed-script one (#534)", reason, "look the same")
				}
			}
		})
	}
}

// TestReportAddUnmatchedKeepsLookalikePair covers #425 for each of the three
// lookalike pairs: both claimants survive a report full of junk, whether the
// junk shares their root or an earlier one filled the report first. See
// scenario 15 in the file header.
func TestReportAddUnmatchedKeepsLookalikePair(t *testing.T) {
	t.Parallel()

	// Stated as maxReportUnmatched for the reason the tables above state it
	// that way.
	const limit = maxReportUnmatched

	pairs := lookalikeReasonPairs

	layouts := []struct {
		// name labels the layout in the subtest name.
		name string
		// offer plays the junk and the pair into report, returning how many
		// files it offered in all.
		offer func(report *Report, pair []library.UnmatchedFile) int
		// wantDropped is how many junk entries the report must have lost.
		wantDropped int
	}{
		{
			// One root holding both the flood and the pair, the flood well past
			// the cap on its own: an Extras tree beside a season with a
			// lookalike episode in it.
			name: "behind a flood in its own root",
			offer: func(report *Report, pair []library.UnmatchedFile) int {
				next := 0
				batch := append(unmatchedBatch(&next, limit+100), pair...)
				offerRoot(report, "Library 0", batch)
				return len(batch)
			},
			wantDropped: 100 + 2,
		},
		{
			// An earlier root filling the report exactly, so the pair arrives at
			// a report with no spare room and has to evict to land at all.
			name: "from a later root than the flood",
			offer: func(report *Report, pair []library.UnmatchedFile) int {
				next := 0
				offerRoot(report, "Library 0", unmatchedBatch(&next, limit))
				offerRoot(report, "Library 1", pair)
				return limit + len(pair)
			},
			wantDropped: 2,
		},
	}

	for _, pair := range pairs {
		for _, layout := range layouts {
			t.Run(pair.name+" "+layout.name, func(t *testing.T) {
				// Attributes checked: the Path and Reason of Report.Unmatched[0]
				// and [1], len(Report.Unmatched), Report.Truncated, the whole of
				// Report.droppedByTier, and kept plus dropped against offered.
				t.Parallel()

				// Offered twin first, the reverse of the order the report must
				// end in, so a report that kept offer order fails here.
				offered := []library.UnmatchedFile{
					{Path: lookalikeTwinPath, Reason: pair.base},
					{Path: lookalikeIndexedPath, Reason: pair.indexed},
				}

				var report Report
				total := layout.offer(&report, offered)

				if got := len(report.Unmatched); got != limit {
					t.Fatalf("the report holds %d entries, want %d", got, limit)
				}
				if !report.Truncated {
					t.Error("Report.Truncated = false, want true — junk was dropped to make room")
				}

				// INVARIANT: both "zz-" paths sort after every Extras/%05d.txt junk
				// path, so only the tier, never path order, can put the pair first.
				want := []library.UnmatchedFile{
					{Path: lookalikeIndexedPath, Reason: pair.indexed},
					{Path: lookalikeTwinPath, Reason: pair.base},
				}
				for i, w := range want {
					got := report.Unmatched[i]
					if got.Path != w.Path || got.Reason != w.Reason {
						t.Errorf("Report.Unmatched[%d] = %q (%q), want %q (%q) — both claimants of a "+
							"lookalike pair lead a report of junk, in path order, each with its own "+
							"reason (#425)", i, got.Path, got.Reason, w.Path, w.Reason)
					}
				}
				if got, want := report.Unmatched[2].Reason, ReasonUnplayableExtension; got != want {
					t.Errorf("Report.Unmatched[2].Reason = %q, want %q — the pair and nothing else "+
						"ranks ahead of the junk", got, want)
				}

				wantDropped := [tierCount]int{tierOrdinary: layout.wantDropped}
				if report.droppedByTier != wantDropped {
					t.Errorf("Report.droppedByTier = [%s], want [%s] — the junk pays for the pair, "+
						"and the lookalike tier loses nothing",
						showDropped(report.droppedByTier), showDropped(wantDropped))
				}

				dropped := 0
				for _, count := range report.droppedByTier {
					dropped += count
				}
				if kept := len(report.Unmatched); kept+dropped != total {
					t.Errorf("the report keeps %d entries and counts %d dropped, want them to sum to "+
						"the %d offered", kept, dropped, total)
				}
			})
		}
	}
}

// lookalikeBatch is one root's findings beside the collisions scanRoot hands
// back with them, keyed by the Path of each lookalike row the way scanRoot
// keys them.
type lookalikeBatch struct {
	// files are the root's findings, in whatever order a case builds them;
	// TestReportAddUnmatchedKeepsLookalikeClaimantsTogether sorts them by path
	// before offering, as dedupeFindings would.
	files []library.UnmatchedFile
	// collisions tags every row of files that belongs to a lookalike group.
	// Nil for a root with none, which is what scanRoot returns for one.
	collisions map[string]naming.Collision
}

// add appends one finding, tagged with collision unless collision is zero.
func (b *lookalikeBatch) add(path, reason string, collision naming.Collision) {
	b.files = append(b.files, library.UnmatchedFile{Path: path, Reason: reason})
	if collision == (naming.Collision{}) {
		return
	}
	if b.collisions == nil {
		b.collisions = make(map[string]naming.Collision)
	}
	b.collisions[path] = collision
}

// claimant appends n rows of reason for one claimant of group, each at the
// path format spells for a counter starting at zero.
func (b *lookalikeBatch) claimant(group, claimant, format string, n int, reason string) {
	for i := range n {
		b.add(fmt.Sprintf(format, i), reason, naming.Collision{Group: group, Claimant: claimant})
	}
}

// filler appends n untagged rows of reason, each at the path format spells
// for a counter starting at zero.
func (b *lookalikeBatch) filler(format string, n int, reason string) {
	for i := range n {
		b.add(fmt.Sprintf(format, i), reason, naming.Collision{})
	}
}

// checkLookalikeGroupsWhole fails the test for every group in collisions of
// which the report holds some claimants but not all — the half of a pair #458
// is about, a row naming a lookalike with nothing beside it to compare. A
// claimant counts as present when at least one of its rows is kept.
func checkLookalikeGroupsWhole(t *testing.T, r *Report, collisions map[string]naming.Collision) {
	t.Helper()

	// present maps each group to each of its claimants, and that to whether
	// the report holds any row of it.
	present := make(map[string]map[string]bool)
	for _, collision := range collisions {
		if present[collision.Group] == nil {
			present[collision.Group] = make(map[string]bool)
		}
		present[collision.Group][collision.Claimant] = false
	}
	for _, entry := range r.Unmatched {
		if collision, ok := collisions[entry.Path]; ok {
			present[collision.Group][collision.Claimant] = true
		}
	}

	for _, group := range slices.Sorted(maps.Keys(present)) {
		var kept, lost []string
		for _, claimant := range slices.Sorted(maps.Keys(present[group])) {
			if present[group][claimant] {
				kept = append(kept, claimant)
			} else {
				lost = append(lost, claimant)
			}
		}
		if len(kept) > 0 && len(lost) > 0 {
			t.Errorf("lookalike group %q keeps claimants %q and drops %q — a household shown one "+
				"claimant of a group has nothing to tell it apart from (#458)", group, kept, lost)
		}
	}
}

// TestReportAddUnmatchedKeepsLookalikeClaimantsTogether covers #458: a full
// report admits or drops a lookalike group's claimants together. See scenario
// 18 in the file header.
func TestReportAddUnmatchedKeepsLookalikeClaimantsTogether(t *testing.T) {
	t.Parallel()

	// Stated as maxReportUnmatched for the reason the tables above state it
	// that way.
	const limit = maxReportUnmatched

	// episodeGroup tags a claimant of the episode slot whose first claimant
	// is first, the way naming tags a withheld slot's rows.
	episodeGroup := func(first, claimant string) naming.Collision {
		return naming.Collision{Group: first, Claimant: claimant}
	}

	tests := []struct {
		name string
		// roots builds what each root in turn offers.
		roots func() []lookalikeBatch
		// wantLen is how many entries the report holds afterwards.
		wantLen int
		// wantDropped is the whole of Report.droppedByTier afterwards.
		wantDropped [tierCount]int
		// wantLeading is the Path of each entry at the head of the report.
		wantLeading []string
		// wantPresent and wantAbsent are Paths that must be, and must not be,
		// in the report afterwards.
		wantPresent []string
		wantAbsent  []string
	}{
		{
			// The bug as reported. The flood is a series-folder pair whose
			// rows sort between the two claimants of an episode slot, so a
			// cap applied row by row keeps a- and drops z-, and the household
			// reads a lookalike warning with no twin beside it. Kept whole,
			// the pair costs the flood one row of its tail.
			name: "a pair straddling the cap inside the lookalike tier",
			roots: func() []lookalikeBatch {
				var b lookalikeBatch
				b.add("a-lookalike.mkv", ReasonConfusableEpisodeIndexed,
					episodeGroup("a-lookalike.mkv", "a-lookalike.mkv"))
				b.claimant("m/x", "m/x", "m/x/%05d.mp4", limit-2, naming.ReasonConfusableSeriesFolder)
				b.claimant("m/x", "m/y", "m/y/%05d.mp4", 1, naming.ReasonConfusableSeriesFolder)
				b.add("z-lookalike.mkv", naming.ReasonConfusableEpisode,
					episodeGroup("a-lookalike.mkv", "z-lookalike.mkv"))
				return []lookalikeBatch{b}
			},
			wantLen:     limit,
			wantDropped: [tierCount]int{tierLookalike: 1},
			wantPresent: []string{"a-lookalike.mkv", "z-lookalike.mkv", "m/x/00000.mp4", "m/y/00000.mp4", "m/x/00496.mp4"},
			wantAbsent:  []string{"m/x/00497.mp4"},
		},
		{
			// An operational entry needs one slot and the pair at the tail is
			// one unit of two, so both claimants go and one slot stays empty
			// rather than a lone claimant staying in it.
			name: "a later root's operational entry evicts a tail pair whole",
			roots: func() []lookalikeBatch {
				var first lookalikeBatch
				first.filler("Extras/%05d.txt", limit-2, ReasonSubtreeUnreadable)
				first.add("Extras/zz-a.mkv", ReasonConfusableEpisodeIndexed,
					episodeGroup("Extras/zz-a.mkv", "Extras/zz-a.mkv"))
				first.add("Extras/zz-b.mkv", naming.ReasonConfusableEpisode,
					episodeGroup("Extras/zz-a.mkv", "Extras/zz-b.mkv"))
				var second lookalikeBatch
				second.add(plantedUnreadable, ReasonSubtreeUnreadable, naming.Collision{})
				return []lookalikeBatch{first, second}
			},
			wantLen:     limit - 1,
			wantDropped: [tierCount]int{tierLookalike: 2},
			wantPresent: []string{plantedUnreadable, "Extras/00000.txt", "Extras/00497.txt"},
			wantAbsent:  []string{"Extras/zz-a.mkv", "Extras/zz-b.mkv"},
		},
		{
			// The slot the evicted pair left empty is not up for grabs by
			// anything ranking behind that pair: the report keeps the best
			// rows offered, so junk taking it would show an operator ordinary
			// files kept while lookalike rows were counted as dropped.
			name: "the slot a tail pair's eviction frees does not go to junk",
			roots: func() []lookalikeBatch {
				var first lookalikeBatch
				first.filler("Extras/%05d.txt", limit-2, ReasonSubtreeUnreadable)
				first.add("Extras/zz-a.mkv", ReasonConfusableEpisodeIndexed,
					episodeGroup("Extras/zz-a.mkv", "Extras/zz-a.mkv"))
				first.add("Extras/zz-b.mkv", naming.ReasonConfusableEpisode,
					episodeGroup("Extras/zz-a.mkv", "Extras/zz-b.mkv"))
				var second lookalikeBatch
				second.add(plantedUnreadable, ReasonSubtreeUnreadable, naming.Collision{})
				var third lookalikeBatch
				third.add("Extras/junk.txt", ReasonUnplayableExtension, naming.Collision{})
				return []lookalikeBatch{first, second, third}
			},
			wantLen:     limit - 1,
			wantDropped: [tierCount]int{tierLookalike: 2, tierOrdinary: 1},
			wantPresent: []string{plantedUnreadable},
			wantAbsent:  []string{"Extras/zz-a.mkv", "Extras/zz-b.mkv", "Extras/junk.txt"},
		},
		{
			// A full report with one junk entry below the lookalike tier can
			// make room for one claimant, not three. Admitting the first
			// alone would be the half-group again, so the group is refused
			// and the junk entry keeps its slot.
			name: "a three-claimant slot that can buy only one slot is refused whole",
			roots: func() []lookalikeBatch {
				var first lookalikeBatch
				first.filler("Extras/%05d.txt", limit-1, ReasonSubtreeUnreadable)
				first.add("Extras/zz-junk.txt", ReasonUnplayableExtension, naming.Collision{})
				var second lookalikeBatch
				const head = "Dark/Season 01/02 - a.mp4"
				for _, claimant := range []string{head, "Dark/Season 01/02 - b.mp4", "Dark/Season 01/02 - c.mp4"} {
					second.add(claimant, naming.ReasonConfusableEpisode, episodeGroup(head, claimant))
				}
				return []lookalikeBatch{first, second}
			},
			wantLen:     limit,
			wantDropped: [tierCount]int{tierLookalike: 3},
			wantPresent: []string{"Extras/zz-junk.txt"},
			wantAbsent:  []string{"Dark/Season 01/02 - a.mp4", "Dark/Season 01/02 - b.mp4", "Dark/Season 01/02 - c.mp4"},
		},
		{
			// A decomposed folder of hundreds of files beside its one-file
			// twin: each folder's first row is admitted together, ahead of
			// the rest of the first folder's, so both folders are shown and
			// it is the big folder's tail that pays.
			name: "a folder pair whose first folder alone outnumbers the cap",
			roots: func() []lookalikeBatch {
				var b lookalikeBatch
				b.claimant("F1", "F1", "F1/%05d.mp4", 600, naming.ReasonConfusableSeriesFolder)
				b.claimant("F1", "F2", "F2/%05d.mp4", 1, naming.ReasonConfusableSeriesFolder)
				return []lookalikeBatch{b}
			},
			wantLen:     limit,
			wantDropped: [tierCount]int{tierLookalike: 101},
			wantLeading: []string{"F1/00000.mp4", "F2/00000.mp4", "F1/00001.mp4"},
			wantPresent: []string{"F1/00498.mp4"},
			wantAbsent:  []string{"F1/00499.mp4", "F1/00599.mp4"},
		},
		{
			// More claimants than the report can hold at all. No subset of
			// them is the group, so none is shown and every one is counted.
			name: "a group of more claimants than the cap is absent entirely",
			roots: func() []lookalikeBatch {
				var b lookalikeBatch
				const head = "Extras/c00000.mkv"
				for i := range limit + 1 {
					claimant := fmt.Sprintf("Extras/c%05d.mkv", i)
					b.add(claimant, naming.ReasonConfusableEpisode, episodeGroup(head, claimant))
				}
				return []lookalikeBatch{b}
			},
			wantLen:     0,
			wantDropped: [tierCount]int{tierLookalike: limit + 1},
			wantAbsent:  []string{"Extras/c00000.mkv", "Extras/c00500.mkv"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every group's claimants all present or all
			// absent, the pairing of ranks with Unmatched, len(Report.Unmatched),
			// Report.Truncated, the whole of Report.droppedByTier, kept plus
			// dropped against offered, and the leading, present and absent Paths.
			t.Parallel()

			var report Report
			offered := 0
			collisions := make(map[string]naming.Collision)
			for i, batch := range tc.roots() {
				slices.SortFunc(batch.files, func(a, b library.UnmatchedFile) int {
					return strings.Compare(a.Path, b.Path)
				})
				offered += len(batch.files)
				maps.Copy(collisions, batch.collisions)
				report.Libraries = append(report.Libraries,
					LibrarySummary{Name: fmt.Sprintf("Library %d", i), Type: library.TypeSeries})
				report.addUnmatched(batch.files, batch.collisions)
			}

			checkRanksPairWithUnmatched(t, tc.name, &report)
			checkLookalikeGroupsWhole(t, &report, collisions)

			if got := len(report.Unmatched); got != tc.wantLen {
				t.Errorf("the report holds %d entries, want %d", got, tc.wantLen)
			}
			// Every row here offers more than the report can hold.
			if !report.Truncated {
				t.Error("Report.Truncated = false, want true — something offered was left out")
			}
			if report.droppedByTier != tc.wantDropped {
				t.Errorf("Report.droppedByTier = [%s], want [%s] — a group refused or evicted whole "+
					"is counted row by row in its own tier",
					showDropped(report.droppedByTier), showDropped(tc.wantDropped))
			}
			dropped := 0
			for _, count := range report.droppedByTier {
				dropped += count
			}
			if kept := len(report.Unmatched); kept+dropped != offered {
				t.Errorf("the report keeps %d entries and counts %d dropped, want them to sum to the "+
					"%d offered", kept, dropped, offered)
			}

			for i, want := range tc.wantLeading {
				if i >= len(report.Unmatched) {
					t.Errorf("Report.Unmatched has no entry %d, want %q", i, want)
					continue
				}
				if got := report.Unmatched[i].Path; got != want {
					t.Errorf("Report.Unmatched[%d].Path = %q, want %q — a group's claimants are "+
						"ranked together, ahead of the rest of their rows", i, got, want)
				}
			}

			kept := make(map[string]bool, len(report.Unmatched))
			for _, entry := range report.Unmatched {
				kept[entry.Path] = true
			}
			for _, want := range tc.wantPresent {
				if !kept[want] {
					t.Errorf("%q is not in the report, and should be", want)
				}
			}
			for _, notWant := range tc.wantAbsent {
				if kept[notWant] {
					t.Errorf("%q is in the report, and should not be", notWant)
				}
			}
		})
	}
}
