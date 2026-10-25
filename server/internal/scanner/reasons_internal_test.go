// Tests for truncateReason, the bound reasons.go puts on the one report reason
// this package does not write itself, for isSlotHeld, the predicate both
// slot-held caps count by, and for ReasonEpisodeSlotHeld's wording.
//
// Package scanner, not scanner_test, for the reason probe_internal_test.go and
// runtime_internal_test.go give: the function is unexported, and every public
// route to it runs through a real ffprobe refusal whose message internal/media
// composes — so a scenario driving it from outside would be asserting on how
// long a fake ffprobe's diagnostic happened to be, not on the bound.
//
// Every other reason this package stores is a constant well under the bound
// (see reasons.go's own list), so a rescan-driven scenario cannot reach the
// cutting half of this function at all. That is what left it the least-covered
// function in the package: the short-string passthrough is exercised by every
// scan in the suite, and the loop below it by nothing.
//
// The subject is a pure string function, so nothing here needs an index, a
// mount or a prober.
//
// Scenarios:
//  1. a reason at or under the bound is returned byte-for-byte — checks: the
//     returned string, for an empty reason, an ordinary ffprobe diagnostic and
//     one exactly maxReasonRunes long
//  2. a reason past the bound is cut to exactly maxReasonRunes — checks: the
//     returned string, its rune count against maxReasonRunes, and that it is a
//     prefix of what was handed in
//  3. a multi-byte rune straddling the bound is kept whole or dropped whole —
//     checks: the returned string's rune count, that it is valid UTF-8, and
//     that its byte length is the whole-rune one rather than a mid-rune cut
//  4. a reason carrying invalid UTF-8 is still cut on the bound the range loop
//     and utf8.RuneCountInString agree on — checks: the returned rune count and
//     that no more of the string was kept than the bound allows
//  5. isSlotHeld counts exactly the two findings the caps spend budget on —
//     checks: the returned bool for ReasonEpisodeSlotHeld and
//     ReasonEpisodeSlotHeldTruncated (true), and for
//     ReasonEpisodeSlotHeldRootTruncated, naming.ReasonDuplicateEpisode,
//     ReasonSeriesFolderTruncated and the empty string (false)
//  6. ReasonEpisodeSlotHeld's wording holds for a renumbering-cascade holder as
//     well as for one the scan never touched — checks: ReasonEpisodeSlotHeld
//     word for word
//
// Out of scope:
//   - truncateReason's bare `return reason` after its loop. It is
//     unreachable: control only arrives there having passed the guard the
//     function opens with, which means utf8.RuneCountInString(reason) >
//     maxReasonRunes, and `for offset := range reason` yields exactly one
//     iteration per rune counted the same way — the Go spec's
//     range-over-string yields one iteration per rune, with each byte of
//     invalid UTF-8 counted as one RuneError, which is the identical
//     accounting utf8.RuneCountInString performs. So the loop always reaches
//     an iteration where runes == maxReasonRunes and returns from inside. The
//     statement is there because Go requires the function to terminate, not
//     because any input reaches it. truncateUnmatchedPath's closing
//     `return path` is the same statement, unreachable for the identical
//     reason, and TestTruncateUnmatchedPath in status_internal_test.go leaves
//     it uncovered on the same grounds.
//   - Which reasons get truncated at all, and where the bounded string is
//     stored. classifyProbeFailure is the sole caller (probe.go), and
//     probe_internal_test.go asserts on the reason it produces.
//   - How the caps act on isSlotHeld's answer — the per-folder fold in
//     writeEpisodes and the per-root cap in reconcileSeries. Their own tests in
//     writeepisodes_internal_test.go and series_internal_test.go cover that;
//     scenario 5 pins only which reasons the predicate admits.
package scanner

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestTruncateReasonKeepsWhatFits covers scenario 1: the passthrough arm, at and
// below the boundary.
func TestTruncateReasonKeepsWhatFits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		reason string
	}{
		{
			// classifyProbeFailure never passes an empty string — an
			// unexplained refusal takes a constant instead — but the bound
			// must not depend on that staying true.
			name:   "an empty reason is returned unchanged",
			reason: "",
		},
		{
			// The shape internal/media actually composes out of ffprobe's
			// -show_error object, and the only string in this package that
			// reaches the function at all.
			name:   "a real ffprobe diagnostic is returned unchanged",
			reason: "ffprobe rejected the file: Invalid data found when processing input",
		},
		{
			// The boundary itself. A bound written with "<" instead of "<="
			// would cut this one rune short, which no ordinary message would
			// ever reveal.
			name:   "a reason exactly at the bound is returned unchanged",
			reason: strings.Repeat("a", maxReasonRunes),
		},
		{
			// The same boundary spelled in three-byte runes, so that a bound
			// mistakenly counting bytes would cut this to a third of itself.
			name:   "a multi-byte reason exactly at the bound is returned unchanged",
			reason: strings.Repeat("ü", maxReasonRunes),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned string, byte for byte.
			t.Parallel()

			if got := truncateReason(tc.reason); got != tc.reason {
				t.Errorf("truncateReason(%d runes) returned %d runes, want the string unchanged — "+
					"a reason that fits is stored as ffprobe wrote it",
					utf8.RuneCountInString(tc.reason), utf8.RuneCountInString(got))
			}
		})
	}
}

// TestTruncateReasonCutsWhatDoesNot covers scenarios 2, 3 and 4: the loop, which
// nothing else in the suite reaches.
func TestTruncateReasonCutsWhatDoesNot(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		reason string
		want   string
	}{
		{
			// One rune past. The off-by-one that matters: a loop comparing
			// with ">" rather than "==" would return the whole string here.
			name:   "a reason one rune past the bound loses exactly that rune",
			reason: strings.Repeat("a", maxReasonRunes+1),
			want:   strings.Repeat("a", maxReasonRunes),
		},
		{
			// A filename crafted to bloat a stored reason and the report that
			// serves it, which is what maxReasonRunes' own doc says the bound
			// exists against. Cut to exactly the bound, not merely reduced.
			name:   "a reason far past the bound is cut to exactly the bound",
			reason: strings.Repeat("a", 40*maxReasonRunes),
			want:   strings.Repeat("a", maxReasonRunes),
		},
		{
			// "€" is three bytes. A byte-indexed cut would split the rune
			// straddling the bound into invalid UTF-8 on its way into a
			// STRICT TEXT column, which is the failure this function exists
			// to prevent.
			name:   "a multi-byte reason past the bound is cut on a rune boundary",
			reason: strings.Repeat("€", maxReasonRunes+7),
			want:   strings.Repeat("€", maxReasonRunes),
		},
		{
			// The mixed case, where the rune sitting on the boundary is the
			// multi-byte one rather than every rune being the same width: the
			// bound falls one rune into the run of "€", so the cut has to
			// land between two of them.
			name:   "a reason whose boundary rune is multi-byte keeps it whole or drops it whole",
			reason: strings.Repeat("a", maxReasonRunes-1) + strings.Repeat("€", 4),
			want:   strings.Repeat("a", maxReasonRunes-1) + "€",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned string, its rune count against
			// maxReasonRunes, that it is valid UTF-8, and that it is a prefix
			// of the input rather than any other bounded string.
			t.Parallel()

			got := truncateReason(tc.reason)
			if got != tc.want {
				t.Errorf("truncateReason(%d runes) = %q (%d runes), want %d runes",
					utf8.RuneCountInString(tc.reason), got, utf8.RuneCountInString(got),
					utf8.RuneCountInString(tc.want))
			}
			if n := utf8.RuneCountInString(got); n > maxReasonRunes {
				t.Errorf("truncateReason returned %d runes, want at most %d — the bound this "+
					"function exists to enforce", n, maxReasonRunes)
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateReason returned invalid UTF-8: %q — the column it is stored "+
					"in is STRICT TEXT, and a mid-rune cut is what would poison it", got)
			}
			if !strings.HasPrefix(tc.reason, got) {
				t.Errorf("truncateReason returned %q, which is not a prefix of what it was "+
					"given — the cut must lose the tail and nothing else", got)
			}
		})
	}
}

// TestTruncateReasonOnInvalidUTF8 covers scenario 4 on its own, because the
// accounting it rests on is the whole reason truncateReason's final return is
// unreachable.
//
// ffprobe's own -show_error string is not guaranteed to be valid UTF-8 — it is
// whatever libavutil rendered from a file this household did not necessarily
// write — so this is a shape the one live caller can genuinely receive.
func TestTruncateReasonOnInvalidUTF8(t *testing.T) {
	// Attributes checked: the returned string's rune count as
	// utf8.RuneCountInString sees it, and that the result is a prefix of the
	// input.
	t.Parallel()

	// 0xff is not a legal UTF-8 lead byte, so both the range loop and
	// utf8.RuneCountInString read each one as a single RuneError. That
	// agreement is what guarantees the loop always returns from inside.
	reason := strings.Repeat("\xff", maxReasonRunes+10)

	got := truncateReason(reason)
	if n := utf8.RuneCountInString(got); n != maxReasonRunes {
		t.Errorf("truncateReason on invalid UTF-8 returned %d runes, want exactly %d — the "+
			"range loop and utf8.RuneCountInString have to agree on what a rune is, or the "+
			"loop can run off the end of the string it is cutting", n, maxReasonRunes)
	}
	if !strings.HasPrefix(reason, got) {
		t.Errorf("truncateReason returned %q, which is not a prefix of what it was given", got)
	}
}

// TestIsSlotHeld covers scenario 5: the one predicate writeEpisodes' per-folder
// cap and reconcileSeries' per-root cap both count by, so a reason it admits or
// refuses wrongly would skew both caps the same way at once.
func TestIsSlotHeld(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		reason string
		want   bool
	}{
		{
			name:   "an individual slot-held finding is counted",
			reason: ReasonEpisodeSlotHeld,
			want:   true,
		},
		{
			// A folder's cap folds its individual findings into this one, and
			// the per-root cap must still spend a unit on it, or crafted
			// folders that each hit the per-folder cap would get past the
			// per-root one (#464).
			name:   "a folder's folded slot-held finding is counted",
			reason: ReasonEpisodeSlotHeldTruncated,
			want:   true,
		},
		{
			// The per-root cap's own overflow marker, appended after the cap has
			// counted. If it were counted, the cap would be counting itself.
			name:   "the per-root overflow marker is not counted",
			reason: ReasonEpisodeSlotHeldRootTruncated,
			want:   false,
		},
		{
			// A same-scan rival the parser rejected.
			// ReasonEpisodeSlotHeldTruncated's own doc says this one is
			// unaffected by the cap, so the fold must keep it.
			name:   "a same-scan duplicate is not counted",
			reason: naming.ReasonDuplicateEpisode,
			want:   false,
		},
		{
			// Like ReasonEpisodeSlotHeldTruncated, a folder-named aggregate. It
			// is in the same report as the slot-held findings but is not one of
			// them.
			name:   "an unrelated folder-level reason is not counted",
			reason: ReasonSeriesFolderTruncated,
			want:   false,
		},
		{
			name:   "an empty reason is not counted",
			reason: "",
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bool.
			t.Parallel()

			if got := isSlotHeld(tc.reason); got != tc.want {
				t.Errorf("isSlotHeld(%q) = %t, want %t", tc.reason, got, tc.want)
			}
		})
	}
}

// TestReasonEpisodeSlotHeldWording covers scenario 6. Since #427 the row
// holding a blocked file's slot can belong to a renumbering-cascade sibling: a
// file writeEpisodes queued and tried to move, whose own move was blocked in
// turn, so its old row still sits at the slot (see
// maxRootEpisodeSlotHeldFindings' doc in series.go). The reason is API text
// served as UnmatchedFile.reason, so it has to be true of that holder as well
// as of one the scan never handed to the parser (#468).
func TestReasonEpisodeSlotHeldWording(t *testing.T) {
	// Attributes checked: ReasonEpisodeSlotHeld's text, word for word.
	t.Parallel()

	// Pinned whole, because the reason is persisted in unmatched_file.reason
	// and a rewording leaves older rows reading differently — reasons.go's own
	// rule for keeping the set visible. The pin also keeps out the falsehood
	// #468 is about: the old text called the holder untouched, which tells the
	// household the scan never looked at a cascade sibling it queued and tried.
	const want = "the file's resolved episode number is still assigned to another file, " +
		"which this scan did not or could not renumber"
	if ReasonEpisodeSlotHeld != want {
		t.Errorf("ReasonEpisodeSlotHeld = %q, want %q — the text must be true of a holder the "+
			"scan never renumbered and of a cascade sibling whose own renumber was blocked",
			ReasonEpisodeSlotHeld, want)
	}
}
