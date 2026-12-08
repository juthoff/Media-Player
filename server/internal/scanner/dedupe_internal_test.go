// Tests for dedupeFindings' collapse of one scan run's findings for a root to
// at most one entry per raw path, and for the form it writes each surviving
// path and reason in: a path escaped, never scrubbed, and a reason scrubbed.
//
// Package scanner, not scanner_test, for the same reason probe_internal_test.go
// gives about its own subject: dedupeFindings is unexported, and reaching its
// empty-path collapse from outside the package would mean engineering a walk
// that produces two of the three pathless findings — a path that was not
// relative, the walk's own truncation, or a root whose pruned-byte budget cost
// it its removal pass — on the same run, which the walk cannot be driven to do
// deterministically from a black-box test. What is worth asserting directly is
// the precedence itself: unmatched_file is unique on (library_id, path), so two
// pathless entries reaching ReplaceForLibrary's single transaction would take
// the whole root's report down, and dedupeFindings is the only thing standing
// between that and a scan that merely under-reports.
//
// Scenarios:
//  1. two findings sharing a real path collapse to the first — checks: the
//     returned slice's length and which reason survived.
//  2. distinct paths all survive, in path order rather than argument order —
//     checks: the returned slice's order.
//  3. two pathless findings collapse the same as any other repeated path —
//     checks: the returned slice's length and which reason survived, using
//     ReasonPathNotRelative and ReasonWalkTruncated, the two pathless reasons
//     a single walk can plausibly produce together.
//  4. a bidi-formatting override is escaped in a surviving path and a control
//     character stripped from a surviving reason — checks: the
//     returned finding's path, which spells U+202E as \u{202E}, and its
//     reason, which has the C0 control character removed (#310, #488).
//  5. two distinct raw paths that differ only in a character scenario 4
//     escapes keep a row each, sorted on the escaped paths — checks: the
//     returned slice's length, each path and each reason. A scrub would have
//     made the two one key; the escape keeps them apart, so ReplaceForLibrary
//     never meets the collision (#488).
//  6. a lookalike pair differing only by a zero-width space keeps two rows,
//     the twin's path escaped as \u{200B} rather than stripped (#424) —
//     checks: the returned slice's length, each path and each reason.
//  7. the same zero-width space under an ordinary reason is escaped as
//     \u{200B} too, not stripped — checks: the returned finding's path.
//  8. an ordinary finding whose raw name spells a lookalike finding's escaped
//     path keeps a row of its own beside it, its backslash written as \u{5C},
//     whichever comes first; one raw path under an ordinary and a lookalike
//     reason keeps one row, the first reason and the ordinary escape; and a
//     backslash in any ordinary path is escaped — checks: each returned path
//     and reason.
//  9. the scanner's own *Indexed lookalike reasons are escaped too, and a
//     lookalike row with nothing to escape keeps its path as written —
//     checks: each returned finding's path and reason.
//  10. escapesPath answers true for the six lookalike reasons — episode,
//     season folder and series folder (#414), each with its Indexed variant —
//     and false for every other — checks: the returned bool.
//  11. a decomposed series folder's rows are escaped beside its composed
//     twin's (#414) — checks: each returned finding's path, reason and order.
//  12. an ordinary row listed first whose raw path is a lookalike row's plus
//     a U+200E LEFT-TO-RIGHT MARK, or with an invalid byte where the
//     lookalike row has a genuine U+FFFD, no longer scrubs into the lookalike
//     row's path and takes its place: both keep a row (#488) — checks: the
//     returned slice's length, each path, each reason and their order.
//  13. a ReasonSeriesFolderTruncated row whose folder this scan withheld as a
//     lookalike takes the lookalike escape, so two capped twins no longer
//     draw alike (#444) — a composed folder beside its decomposed twin, the
//     same with a backslash in the name, which is written once as \u{5C}
//     rather than doubled, and a zero-width-space twin, which the ordinary
//     escape already told apart; an ordinary root file literally named like
//     the twin's escaped path keeps a row of its own beside it; and the limits
//     of the rule — a capped folder nobody withheld, and a withheld folder's
//     name under a reason other than truncation, both keep the ordinary
//     escape when no lookalike row they draw like is beside them (scenario 20
//     is the same row beside one) — checks: the returned slice's length, each
//     path, each reason and their order.
//  14. escapesAsLookalike answers true for a lookalike reason whatever is withheld,
//     and for a truncation row only when its folder is withheld; false for a
//     truncation row whose folder is not, under a nil set, for a withheld
//     folder's name under ReasonSubtreeUnreadable, and for an ordinary reason
//     — checks: the returned bool.
//  15. a zero-width-space twin's ReasonEpisodeSlotHeldTruncated row, queued
//     ahead of the renamed-directory findings, no longer suppresses the
//     ReasonDirectoryRenamed row of the folder whose scrubbed path it shares
//     (#471 route 1, fixed in #488) — checks: the returned slice's length,
//     each path, each reason and their order.
//  16. an earlier finding whose raw path scrubs to the overflow folder's no
//     longer suppresses that folder's ReasonEpisodeSlotHeldRootTruncated
//     stand-in, whether the earlier row is a ReasonNotRegularFile or a
//     naming.ReasonNoSeasonFolder (#471 route 2, fixed in #488) — checks: the
//     returned slice's length, each path, each reason and their order.
//  17. an ordinary ReasonNotRegularFile row whose raw path is a lookalike
//     claimant's plus a U+FE0F VARIATION SELECTOR-16 before the extension is
//     written in the lookalike form, \u{FE0F}, so the two rows no longer draw
//     identically (#494), whichever of the two is queued first — checks: the
//     returned slice's length, each path, each reason and their order.
//  18. the other spellings the ordinary form leaves raw take the lookalike
//     form beside the claimant too: a zero-width joiner, a combining grapheme
//     joiner, a decomposed "ü", a Hangul filler before the dot, a space at the
//     end of a directory segment and a space before the dot — checks: the
//     returned slice's length, each path, each reason and their order.
//  19. the limits of the rule: the U+FE0F row stays raw in a batch with no
//     lookalike row, beside only an unrelated lookalike row, and beside a
//     lookalike finding that lost first-wins on the claimant's raw path to an
//     ordinary one; two ordinary rows that draw alike each other, with no
//     lookalike row, both stay raw; and an ordinary row literally named with
//     the text \u{FE0F} keeps its backslash written as \u{5C} beside the
//     claimant — checks: the returned slice's length, each path, each reason
//     and their order.
//  20. a decomposed withheld folder's ReasonSubtreeUnreadable row, queued ahead
//     of its composed twin's ReasonSeriesFolderTruncated row, is written in the
//     lookalike form, since the truncation row is a surviving lookalike row it
//     draws like — checks: the returned slice's length, each path, each
//     reason and their order.
//  21. with nothing withheld and no lookalike row beside them, ordinary rows
//     whose paths are wholly Cyrillic or wholly Greek keep their paths as
//     written, the ordinary form, never the lookalike form that spells every
//     such letter out (#533) — the invariant a movie root's walk charges its
//     file paths by, the ordinary width (#547) — checks: the returned slice's
//     length, each path, each reason and their order.
//  22. a reason holding a tab, a newline, U+2028 LINE SEPARATOR and U+2029
//     PARAGRAPH SEPARATOR between its words, plus leading, trailing and
//     doubled spaces, is written single-spaced and trimmed, since
//     textsafe.StripControlAndBidi keeps whitespace controls for its caller to
//     collapse (#371) — checks: the returned finding's reason.
//  23. a path holding a leading space, a tab and a U+2028 is written with the
//     tab and the separator escaped as \u{9} and \u{2028} and the space raw,
//     since the ordinary escape writes out every whitespace rune but U+0020
//     (#664), while the same row's whitespace reason is collapsed: the
//     collapse is the reason's alone, never the path's, which is the row's
//     key (#371) — checks: the returned finding's path and reason.
//  24. a bidi override directly beside a tab in a reason is stripped and the
//     tab collapsed to one space, not left as a raw tab (#371) — checks: the
//     returned finding's reason.
package scanner

import (
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// bidiOverride is U+202E RIGHT-TO-LEFT OVERRIDE, which reorders how
// everything after it renders wherever the string is shown — the same
// character internal/naming's own tests use for the identical class of
// nuisance in a parsed title.
const bidiOverride = string(rune(0x202E))

// controlChar is U+0007 BEL, an ordinary C0 control character with no
// display meaning of its own.
const controlChar = string(rune(0x0007))

// zeroWidthSpace is U+200B ZERO WIDTH SPACE, category Cf: it draws nothing, so
// a file name carrying it looks like the one without. StripControlAndBidi
// removes it, which is why both path forms write it out instead (#424, #488).
const zeroWidthSpace = string(rune(0x200B))

// combiningDiaeresis is U+0308 COMBINING DIAERESIS, which after a plain "u"
// draws as the precomposed "ü" — the decomposed spelling a Mac writes.
const combiningDiaeresis = string(rune(0x0308))

// leftToRightMark is U+200E LEFT-TO-RIGHT MARK, a bidi-formatting character of
// category Cf: in the middle of a Latin name it draws nothing and moves
// nothing, so a file named with one looks exactly like the one without (#488).
const leftToRightMark = string(rune(0x200E))

// replacementChar is U+FFFD REPLACEMENT CHARACTER, valid UTF-8 that draws
// itself — and the rune a scrub decodes an invalid byte to, which is what once
// let a path with a stray byte meet one with a genuine U+FFFD (#488).
const replacementChar = string(rune(0xFFFD))

// variationSelector16 is U+FE0F VARIATION SELECTOR-16: it draws nothing of its
// own after a plain letter, and the ordinary form leaves it raw, so a file
// named with one draws like the one without (#494).
const variationSelector16 = string(rune(0xFE0F))

// zeroWidthJoiner is U+200D ZERO WIDTH JOINER, category Cf but kept by the
// ordinary form as content of scripts that need it; in a Latin name it draws
// nothing.
const zeroWidthJoiner = string(rune(0x200D))

// combiningGraphemeJoiner is U+034F COMBINING GRAPHEME JOINER, a
// default-ignorable mark that draws nothing and that the ordinary form leaves
// raw.
const combiningGraphemeJoiner = string(rune(0x034F))

// hangulFiller is U+3164 HANGUL FILLER, which most fonts draw as a blank: a
// stem ending in one draws like the stem without it once the edge is trimmed.
const hangulFiller = string(rune(0x3164))

// lineSeparator is U+2028 LINE SEPARATOR, category Zl: whitespace that is
// neither a control nor a format character, so textsafe.StripControlAndBidi
// keeps it (#371), while the ordinary path escape writes it out as whitespace
// other than U+0020 (#664).
const lineSeparator = string(rune(0x2028))

// paragraphSeparator is U+2029 PARAGRAPH SEPARATOR, category Zp, kept by
// textsafe.StripControlAndBidi for the same reason as lineSeparator (#371).
const paragraphSeparator = string(rune(0x2029))

// lugenClaimant is the lookalike claimant every #494 case sets a raw
// ordinary row beside: a precomposed "ü", nothing to escape.
const lugenClaimant = "Dark/Season 01/02 - Lügen.mp4"

// composedSeriesFolder is "Die Anfänge" as most clients write it, with the
// precomposed U+00E4. series_internal_test.go's capped-lookalike scenario uses
// it too.
const composedSeriesFolder = "Die Anfänge"

// decomposedSeriesFolder is composedSeriesFolder as a Mac writes it over SMB:
// a plain "a" followed by combiningDiaeresis. It draws exactly like
// composedSeriesFolder, and a plain "a" sorting below the lead byte of "ä"
// puts it first.
const decomposedSeriesFolder = "Die Anfa" + combiningDiaeresis + "nge"

// decomposedSeriesFolderEscaped is decomposedSeriesFolder as
// textsafe.EscapeLookalikePath writes it, the diaeresis spelled out. A raw
// string, so the backslash is the one a household reads.
const decomposedSeriesFolderEscaped = `Die Anfa\u{308}nge`

// TestLookalikePath pins which findings escapesAsLookalike sends to
// textsafe.EscapeLookalikePath on their own merits: every lookalike reason, and a
// truncation row only when its folder was withheld. An ordinary finding that
// draws like a surviving lookalike row takes that form too, but through
// dedupeFindings' rendering check rather than this one, so a false here does
// not mean the row stays ordinary; scenarios 17 to 20 cover that side. See
// scenario 14 in the file header.
func TestLookalikePath(t *testing.T) {
	t.Parallel()

	// bothSpellings is the set planSeries records for the #444 pair.
	bothSpellings := map[string]struct{}{composedSeriesFolder: {}, decomposedSeriesFolder: {}}

	tests := []struct {
		name string
		// item is the finding asked about, its path still raw.
		item finding
		// withheld is the scan's set of lookalike series folders, as
		// seriesPlan.withheldFolders hands it over; nil for a root that
		// withheld none.
		withheld map[string]struct{}
		// want is whether item's path takes the lookalike escape.
		want bool
	}{
		{
			name:     "a lookalike reason needs nothing withheld",
			item:     finding{path: decomposedSeriesFolder + "/Season 01/01 - Pilot.mp4", reason: naming.ReasonConfusableSeriesFolder},
			withheld: nil,
			want:     true,
		},
		{
			name:     "a truncation row whose folder is withheld",
			item:     finding{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			withheld: bothSpellings,
			want:     true,
		},
		{
			name:     "a truncation row whose folder is not withheld",
			item:     finding{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			withheld: map[string]struct{}{"Dark": {}, "Dark" + zeroWidthSpace: {}},
			want:     false,
		},
		{
			name:     "a truncation row under a nil set",
			item:     finding{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			withheld: nil,
			want:     false,
		},
		{
			// A subtree the walk could not read can share a withheld folder's
			// name; it is not a lookalike claim, so membership alone must not
			// move it to the lookalike form.
			name:     "a withheld folder's name under ReasonSubtreeUnreadable",
			item:     finding{path: decomposedSeriesFolder, reason: ReasonSubtreeUnreadable},
			withheld: bothSpellings,
			want:     false,
		},
		{
			name:     "an ordinary reason under a nil set",
			item:     finding{path: "Filme/Beispiel.mp4", reason: ReasonUnplayableExtension},
			withheld: nil,
			want:     false,
		},
		{
			name:     "an ordinary reason on a withheld folder's name",
			item:     finding{path: decomposedSeriesFolder, reason: naming.ReasonNoSeasonFolder},
			withheld: bothSpellings,
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: escapesAsLookalike's returned bool.
			t.Parallel()

			if got := escapesAsLookalike(tc.item, tc.withheld); got != tc.want {
				t.Errorf("escapesAsLookalike(%v, %v) = %t, want %t — a capped twin given the ordinary "+
					"escape draws just like the other spelling's row, and an unrelated row given "+
					"the lookalike escape becomes needlessly unreadable", tc.item, tc.withheld, got, tc.want)
			}
		})
	}
}

// TestEscapesPath pins which reasons have their path written through
// textsafe.EscapeLookalikePath rather than textsafe.EscapeControlAndBidi. See
// scenario 10 in the file header.
func TestEscapesPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// reason is the finding reason asked about, which also names the
		// subtest.
		reason string
		// want is whether a path under reason takes the lookalike escape.
		want bool
	}{
		{reason: naming.ReasonConfusableEpisode, want: true},
		{reason: naming.ReasonConfusableSeasonFolder, want: true},
		{reason: ReasonConfusableEpisodeIndexed, want: true},
		{reason: ReasonConfusableSeasonFolderIndexed, want: true},
		{reason: naming.ReasonConfusableSeriesFolder, want: true},
		{reason: ReasonConfusableSeriesFolderIndexed, want: true},
		{reason: naming.ReasonDuplicateEpisode, want: false},
		{reason: naming.ReasonDuplicateSeasonFolder, want: false},
		{reason: ReasonUnplayableExtension, want: false},
		{reason: "", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.reason, func(t *testing.T) {
			// Attributes checked: escapesPath's returned bool.
			t.Parallel()

			if got := escapesPath(tc.reason); got != tc.want {
				t.Errorf("escapesPath(%q) = %t, want %t — a lookalike row given the ordinary escape "+
					"can still draw just like its twin, and an ordinary row given the lookalike "+
					"escape becomes needlessly unreadable", tc.reason, got, tc.want)
			}
		})
	}
}

// TestDedupeFindings pins the collapse, the reason scrub, both path escapes
// and the lookalike precedence table-wise. See scenarios 1 to 9, 11 to 13 and
// 15 to 24 in the file header.
func TestDedupeFindings(t *testing.T) {
	// Attributes checked: the returned slice's length, order and which
	// reason survived a collapse.
	t.Parallel()

	// bothSpellings is the set planSeries records for the #444 pair.
	bothSpellings := map[string]struct{}{composedSeriesFolder: {}, decomposedSeriesFolder: {}}

	tests := []struct {
		name string
		// in is the run's findings with raw paths, in the accumulation order
		// whose first entry per path wins.
		in []finding
		// withheld is the scan's set of lookalike series folders, as
		// seriesPlan.withheldFolders hands it over; nil for every row about
		// anything but a capped folder, since nothing else consults it.
		withheld map[string]struct{}
		// want is what dedupeFindings returns: one finding per raw path, its
		// path escaped and its reason scrubbed, sorted on the escaped path.
		want []finding
	}{
		{
			name: "a repeated path keeps only the first reason",
			in: []finding{
				{path: "Filme/Beispiel.mp4", reason: "first seen"},
				{path: "Filme/Beispiel.mp4", reason: "second seen"},
			},
			want: []finding{{path: "Filme/Beispiel.mp4", reason: "first seen"}},
		},
		{
			name: "distinct paths all survive, ordered by path",
			in: []finding{
				{path: "Filme/Zwei.mp4", reason: "z"},
				{path: "Filme/Eins.mp4", reason: "e"},
			},
			want: []finding{
				{path: "Filme/Eins.mp4", reason: "e"},
				{path: "Filme/Zwei.mp4", reason: "z"},
			},
		},
		{
			name: "two pathless findings collapse like any other repeated path",
			// The order walkRoot appends them in: a walk can only record a
			// non-relative path before it stops at its own bound, never after,
			// so the non-relative finding is queued first and the truncation
			// notice is the one dropped here.
			in: []finding{
				{path: "", reason: naming.ReasonPathNotRelative},
				{path: "", reason: ReasonWalkTruncated},
			},
			want: []finding{{path: "", reason: naming.ReasonPathNotRelative}},
		},
		{
			// bidiOverride is U+202E RIGHT-TO-LEFT OVERRIDE — the character
			// this repository's own security review names as the concrete
			// exploit for #52, reused here for its sibling gap. controlChar
			// is U+0007 BEL, an ordinary C0 control with no display meaning
			// of its own, standing in for the non-bidi half of what
			// textsafe.StripControlAndBidi removes. The path is the row's key, so
			// the override is written out rather than removed; the reason is
			// display text only, so it is still scrubbed.
			name: "a bidi override is escaped in a surviving path and a control character stripped from its reason",
			in: []finding{
				{
					path:   "Filme/Blade " + bidiOverride + "Runner (1982).mkv",
					reason: "ffprobe: could not open " + controlChar + "Blade Runner (1982).mkv",
				},
			},
			want: []finding{
				{
					path:   `Filme/Blade \u{202E}Runner (1982).mkv`,
					reason: "ffprobe: could not open Blade Runner (1982).mkv",
				},
			},
		},
		{
			// Two on-disk paths that are byte-distinct only by the bidi
			// override sitting in the middle of the second one. Scrubbed, both
			// became one key and the second row was dropped; escaped, they stay
			// two keys, so neither hides the other and unmatched_file's
			// (library_id, path) unique index never sees them collide. A
			// backslash (0x5C) sorts below "s", so the escaped path comes first.
			name: "two raw paths that differ only in an escaped character keep a row each",
			in: []finding{
				{path: "Filme/Beispiel.mp4", reason: "first seen"},
				{path: "Filme/Bei" + bidiOverride + "spiel.mp4", reason: "second seen"},
			},
			want: []finding{
				{path: `Filme/Bei\u{202E}spiel.mp4`, reason: "second seen"},
				{path: "Filme/Beispiel.mp4", reason: "first seen"},
			},
		},
		{
			// The #424 case: a scrub would turn the twin's path into the
			// original's and drop one row as a repeat. Escaped instead, the two
			// keep a row each, and "." sorting below "\" puts the original first.
			name: "a lookalike pair differing by a zero-width space keeps two rows",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4", reason: naming.ReasonConfusableEpisode},
				{path: "Dark/Season 01/02 - Lügen.mp4", reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: "Dark/Season 01/02 - Lügen.mp4", reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{200B}.mp4`, reason: naming.ReasonConfusableEpisode},
			},
		},
		{
			// An ordinary row escapes what a scrub would drop, so a zero-width
			// space is written out here too — the only escape the two forms
			// share for this path (#488).
			name: "a zero-width space under an ordinary reason is escaped",
			in: []finding{
				{path: "Filme/Bei" + zeroWidthSpace + "spiel.mp4", reason: "first seen"},
			},
			want: []finding{{path: `Filme/Bei\u{200B}spiel.mp4`, reason: "first seen"}},
		},
		{
			// An ordinary row listed first whose raw name literally spells the
			// escape the lookalike row's path becomes. Its backslash is written
			// as \u{5C}, so neither row can take the other's place — a symlink
			// named this way can no longer hide the twin, nor the twin it.
			name: "an ordinary row listed first cannot spell the lookalike row's escaped path",
			in: []finding{
				{path: `Dark/Season 01/02 - Lügen\u{200B}.mp4`, reason: "an ordinary reason"},
				{path: "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4", reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: `Dark/Season 01/02 - Lügen\u{200B}.mp4`, reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{5C}u{200B}.mp4`, reason: "an ordinary reason"},
			},
		},
		{
			name: "an ordinary row listed second cannot spell the lookalike row's escaped path",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4", reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{200B}.mp4`, reason: "an ordinary reason"},
			},
			want: []finding{
				{path: `Dark/Season 01/02 - Lügen\u{200B}.mp4`, reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{5C}u{200B}.mp4`, reason: "an ordinary reason"},
			},
		},
		{
			// One file reported twice — a probe failure that kept its row, then
			// a lookalike claim on it — keeps one row and its first reason,
			// even though the two forms are applied per reason. The kept row
			// takes the ordinary form, since the ordinary reason came first.
			name: "one raw path under an ordinary and a lookalike reason keeps the first",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4", reason: ReasonProbeTimedOut},
				{path: "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4", reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: `Dark/Season 01/02 - Lügen\u{200B}.mp4`, reason: ReasonProbeTimedOut},
			},
		},
		{
			name: "a backslash in an ordinary path is written as an escape",
			in: []finding{
				{path: `Filme/Back\slash.mp4`, reason: "first seen"},
			},
			want: []finding{{path: `Filme/Back\u{5C}slash.mp4`, reason: "first seen"}},
		},
		{
			// The Indexed variants are lookalike rows too, so their paths take the
			// lookalike escape, which writes out the decomposed "u" and the leading
			// space the ordinary escape leaves raw; and an extension twin, whose
			// difference is drawn, has nothing to escape.
			name: "the Indexed lookalike reasons are escaped too",
			in: []finding{
				{path: "Dark/Season 01/02 - Lu" + combiningDiaeresis + "gen.mp4", reason: ReasonConfusableEpisodeIndexed},
				{path: "Dark/ Season 01/01 - Kopie.mp4", reason: ReasonConfusableSeasonFolderIndexed},
				{path: "Dark/Season 01/02 - Lügen.m4v", reason: naming.ReasonConfusableEpisode},
				{path: "Dark/ Season 02/01 - Kopie.mp4", reason: naming.ReasonConfusableSeasonFolder},
			},
			// Sorted on the escaped paths: a backslash (0x5C) sorts after "S", so
			// both escaped-folder rows come last.
			want: []finding{
				{path: "Dark/Season 01/02 - Lu" + `\u{308}` + "gen.mp4", reason: ReasonConfusableEpisodeIndexed},
				{path: "Dark/Season 01/02 - Lügen.m4v", reason: naming.ReasonConfusableEpisode},
				{path: `Dark/\u{20}Season 01/01 - Kopie.mp4`, reason: ReasonConfusableSeasonFolderIndexed},
				{path: `Dark/\u{20}Season 02/01 - Kopie.mp4`, reason: naming.ReasonConfusableSeasonFolder},
			},
		},
		{
			// #414: a decomposed series folder beside its composed twin. Under the
			// ordinary escape the two would still be two rows — it leaves decomposed
			// text raw — but would draw identically; under the lookalike escape the
			// decomposed spelling reads apart, and a plain "a" sorting below the lead
			// byte of "ä" puts it first.
			name: "a lookalike series folder's paths are escaped",
			in: []finding{
				{path: "Die Anfänge/Season 01/01 - Pilot.mp4", reason: ReasonConfusableSeriesFolderIndexed},
				{path: "Die Anfa" + combiningDiaeresis + "nge/Season 01/01 - Pilot.mp4", reason: naming.ReasonConfusableSeriesFolder},
			},
			want: []finding{
				{path: "Die Anfa" + `\u{308}` + "nge/Season 01/01 - Pilot.mp4", reason: naming.ReasonConfusableSeriesFolder},
				{path: "Die Anfänge/Season 01/01 - Pilot.mp4", reason: ReasonConfusableSeriesFolderIndexed},
			},
		},
		{
			// #488: a symlink named like the claimant plus a left-to-right mark,
			// listed first. Scrubbed, its path became the claimant's, and the
			// claimant's own row was dropped as a repeat — the lookalike report
			// row hidden behind an ordinary one. Escaped, the mark is written
			// out and the claimant, with nothing to escape, keeps its row. A
			// backslash (0x5C) sorts below "g", so the ordinary row comes first.
			name: "an ordinary row with a left-to-right mark cannot take a lookalike row's place",
			in: []finding{
				{path: "Dark/Season 01/02 - Lü" + leftToRightMark + "gen.mp4", reason: ReasonNotRegularFile},
				{path: "Dark/Season 01/02 - Lügen.mp4", reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: `Dark/Season 01/02 - Lü\u{200E}gen.mp4`, reason: ReasonNotRegularFile},
				{path: "Dark/Season 01/02 - Lügen.mp4", reason: naming.ReasonConfusableEpisode},
			},
		},
		{
			// The same collision through an invalid byte: a scrub decoded it to
			// U+FFFD, the very rune the claimant's name genuinely holds. The
			// ordinary form writes the byte as \x{FF}; the lookalike form leaves
			// a genuine U+FFFD raw, since it draws itself. A backslash sorts below
			// U+FFFD's lead byte 0xEF, so the ordinary row comes first.
			name: "an ordinary row with an invalid byte cannot take a lookalike row's place",
			in: []finding{
				{path: "Dark/Season 01/02 - Lu\xFFgen.mp4", reason: ReasonNotRegularFile},
				{path: "Dark/Season 01/02 - Lu" + replacementChar + "gen.mp4", reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: `Dark/Season 01/02 - Lu\x{FF}gen.mp4`, reason: ReasonNotRegularFile},
				{path: "Dark/Season 01/02 - Lu" + replacementChar + "gen.mp4", reason: naming.ReasonConfusableEpisode},
			},
		},
		{
			// #444: both spellings past the cap, so each earns one folder-named
			// truncation row. Under the ordinary escape the decomposed one stays
			// raw and the two rows draw identically; withheld, it takes the
			// lookalike escape like the files below it.
			name: "two capped lookalike folders' truncation rows are told apart",
			in: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
				{path: composedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
			withheld: bothSpellings,
			want: []finding{
				{path: decomposedSeriesFolderEscaped, reason: ReasonSeriesFolderTruncated},
				{path: composedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
		},
		{
			// The lookalike escape writes a backslash as \u{5C} exactly once,
			// never as the ordinary escape's output escaped again. A plain "u"
			// sorting below the lead byte of "ü" puts the decomposed spelling first.
			name: "a backslash in a capped lookalike folder is escaped once",
			in: []finding{
				{path: `Lü\gen`, reason: ReasonSeriesFolderTruncated},
				{path: "Lu" + combiningDiaeresis + `\gen`, reason: ReasonSeriesFolderTruncated},
			},
			withheld: map[string]struct{}{`Lü\gen`: {}, "Lu" + combiningDiaeresis + `\gen`: {}},
			want: []finding{
				{path: `Lu\u{308}\u{5C}gen`, reason: ReasonSeriesFolderTruncated},
				{path: `Lü\u{5C}gen`, reason: ReasonSeriesFolderTruncated},
			},
		},
		{
			// A file lying directly in the series root, literally named like the
			// twin's escaped truncation row. Its backslash is written as \u{5C},
			// so the two forms still meet on no stored path, and a "3" sorting
			// below a "5" puts the truncation row first.
			name: "a root file named like a capped twin's escaped row keeps its own row",
			in: []finding{
				{path: decomposedSeriesFolderEscaped, reason: naming.ReasonNoSeasonFolder},
				{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
			withheld: bothSpellings,
			want: []finding{
				{path: decomposedSeriesFolderEscaped, reason: ReasonSeriesFolderTruncated},
				{path: `Die Anfa\u{5C}u{308}nge`, reason: naming.ReasonNoSeasonFolder},
			},
		},
		{
			// Already apart before #444: the ordinary escape writes a zero-width
			// space out as well, and the two forms spell it the same.
			name: "two capped zero-width-space twins' truncation rows are told apart",
			in: []finding{
				{path: "Dark" + zeroWidthSpace, reason: ReasonSeriesFolderTruncated},
				{path: "Dark", reason: ReasonSeriesFolderTruncated},
			},
			withheld: map[string]struct{}{"Dark": {}, "Dark" + zeroWidthSpace: {}},
			want: []finding{
				{path: "Dark", reason: ReasonSeriesFolderTruncated},
				{path: `Dark\u{200B}`, reason: ReasonSeriesFolderTruncated},
			},
		},
		{
			// A lone capped folder has no twin to be told apart from, so its
			// truncation row keeps the ordinary escape, which leaves decomposed
			// text as written.
			name: "a capped folder nobody withheld keeps the ordinary escape",
			in: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
			withheld: nil,
			want: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
		},
		{
			name: "a capped folder beside an unrelated withheld pair keeps the ordinary escape",
			in: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
			withheld: map[string]struct{}{"Dark": {}, "Dark" + zeroWidthSpace: {}},
			want: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
		},
		{
			// Membership is consulted for truncation rows alone: an unreadable
			// subtree that happens to share a withheld folder's name is not a
			// lookalike claim.
			name: "a withheld folder's name under another reason keeps the ordinary escape",
			in: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSubtreeUnreadable},
			},
			withheld: bothSpellings,
			want: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSubtreeUnreadable},
			},
		},
		{
			// #471 route 1: reconcile.go concatenates the walk, probe and parse
			// findings ahead of renameFindings, so the twin's aggregate row is
			// seen first. When the seen-set keyed on the scrubbed path, the twin
			// scrubbed to "Dark" and the dot-renamed folder's row was dropped as
			// a repeat — the one row that explains why its titles were left as
			// they were. Keyed on the raw path, both keep a row (#488), and
			// "Dark" being a prefix of the escaped twin puts it first.
			name: "a zero-width-space twin's aggregate row no longer suppresses a dot-renamed folder's row",
			in: []finding{
				{path: "Dark" + zeroWidthSpace, reason: ReasonEpisodeSlotHeldTruncated},
				{path: "Dark", reason: ReasonDirectoryRenamed},
			},
			want: []finding{
				{path: "Dark", reason: ReasonDirectoryRenamed},
				{path: `Dark\u{200B}`, reason: ReasonEpisodeSlotHeldTruncated},
			},
		},
		{
			// #471 route 2: the root stand-in is appended after the folders'
			// own findings, so when the seen-set keyed on the scrubbed path any
			// earlier row whose raw path scrubbed to the overflow folder's took
			// its key, and the report lost the one row saying it had stopped
			// naming slot-held files. Keyed on the raw path, both keep a row
			// (#488), and "Foo" being a prefix of the escaped row puts it first.
			name: "an earlier not-a-regular-file row sharing the overflow folder's scrubbed path no longer suppresses the root stand-in",
			in: []finding{
				{path: "Foo" + zeroWidthSpace, reason: ReasonNotRegularFile},
				{path: "Foo", reason: ReasonEpisodeSlotHeldRootTruncated},
			},
			want: []finding{
				{path: "Foo", reason: ReasonEpisodeSlotHeldRootTruncated},
				{path: `Foo\u{200B}`, reason: ReasonNotRegularFile},
			},
		},
		{
			// The same route through a parse finding: a file lying directly in
			// the series root is a naming.ReasonNoSeasonFolder row, queued just
			// as early.
			name: "an earlier no-season-folder row sharing the overflow folder's scrubbed path no longer suppresses the root stand-in",
			in: []finding{
				{path: "Foo" + zeroWidthSpace, reason: naming.ReasonNoSeasonFolder},
				{path: "Foo", reason: ReasonEpisodeSlotHeldRootTruncated},
			},
			want: []finding{
				{path: "Foo", reason: ReasonEpisodeSlotHeldRootTruncated},
				{path: `Foo\u{200B}`, reason: naming.ReasonNoSeasonFolder},
			},
		},
		{
			// #494, the reported case: a symlink named like the claimant plus a
			// variation selector, which the ordinary form leaves raw. Raw, the
			// two rows draw identically and only the reason tells them apart;
			// in the lookalike form the selector is written out. "." sorting
			// below "\" puts the claimant first.
			name: "an ordinary row with a variation selector beside a claimant takes the lookalike form",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{FE0F}.mp4`, reason: ReasonNotRegularFile},
			},
		},
		{
			name: "an ordinary row with a variation selector queued after the claimant takes the lookalike form",
			in: []finding{
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
			},
			want: []finding{
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{FE0F}.mp4`, reason: ReasonNotRegularFile},
			},
		},
		{
			// Scenario 18: every other spelling the ordinary form leaves raw
			// that still draws like the claimant. Sorted on the escaped paths:
			// the decomposed "u" sorts below the lead byte of "ü"; "\" sorts
			// below "g", so the two mid-word escapes come next, the zero-width
			// joiner's 0x32 below the grapheme joiner's 0x33; the claimant's
			// "." sorts below "\", so it precedes the two escapes before the
			// dot; and the directory row's "\" after "01" sorts above every
			// "/" there, so it comes last.
			name: "the other raw spellings that draw like a claimant take the lookalike form",
			in: []finding{
				{path: "Dark/Season 01/02 - Lü" + zeroWidthJoiner + "gen.mp4", reason: ReasonNotRegularFile},
				{path: "Dark/Season 01/02 - Lü" + combiningGraphemeJoiner + "gen.mp4", reason: ReasonNotRegularFile},
				{path: "Dark/Season 01/02 - Lu" + combiningDiaeresis + "gen.mp4", reason: ReasonUnplayableExtension},
				{path: "Dark/Season 01/02 - Lügen" + hangulFiller + ".mp4", reason: ReasonNotRegularFile},
				{path: "Dark/Season 01 /02 - Lügen.mp4", reason: ReasonSubtreeUnreadable},
				{path: "Dark/Season 01/02 - Lügen .mp4", reason: ReasonNotRegularFile},
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: `Dark/Season 01/02 - Lu\u{308}gen.mp4`, reason: ReasonUnplayableExtension},
				{path: `Dark/Season 01/02 - Lü\u{200D}gen.mp4`, reason: ReasonNotRegularFile},
				{path: `Dark/Season 01/02 - Lü\u{34F}gen.mp4`, reason: ReasonNotRegularFile},
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{20}.mp4`, reason: ReasonNotRegularFile},
				{path: `Dark/Season 01/02 - Lügen\u{3164}.mp4`, reason: ReasonNotRegularFile},
				{path: `Dark/Season 01\u{20}/02 - Lügen.mp4`, reason: ReasonSubtreeUnreadable},
			},
		},
		{
			// Scenario 19: with no lookalike row in the batch there is no
			// claimant to be told apart from, so the ordinary form stands.
			name: "a variation-selector row with no lookalike row in the batch stays raw",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
			},
			want: []finding{
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
			},
		},
		{
			name: "a variation-selector row beside an unrelated lookalike row stays raw",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
				{path: "Lost/Season 01/01 - Pilot.mp4", reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
				{path: "Lost/Season 01/01 - Pilot.mp4", reason: naming.ReasonConfusableEpisode},
			},
		},
		{
			// The lookalike finding on the claimant's path lost first-wins to
			// an ordinary one, so no lookalike row survives for the selector
			// row to be told apart from, and both stay in the ordinary form.
			name: "a variation-selector row beside a lookalike finding that lost first-wins stays raw",
			in: []finding{
				{path: lugenClaimant, reason: ReasonProbeTimedOut},
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
			},
			want: []finding{
				{path: lugenClaimant, reason: ReasonProbeTimedOut},
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
			},
		},
		{
			// Out of #494's scope: two ordinary rows drawing like each other,
			// with no lookalike row between them, keep the ordinary form.
			name: "two ordinary rows that draw alike each other stay raw",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
				{path: lugenClaimant, reason: ReasonNotRegularFile},
			},
			want: []finding{
				{path: lugenClaimant, reason: ReasonNotRegularFile},
				{path: "Dark/Season 01/02 - Lügen" + variationSelector16 + ".mp4", reason: ReasonNotRegularFile},
			},
		},
		{
			// A name literally holding the text \u{FE0F} draws a backslash, so
			// it does not draw like the claimant; either form writes the
			// backslash as \u{5C}. "." sorting below "\" puts the claimant first.
			name: "a row literally named with an escape's text beside a claimant keeps its backslash escaped",
			in: []finding{
				{path: `Dark/Season 01/02 - Lügen\u{FE0F}.mp4`, reason: ReasonNotRegularFile},
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: lugenClaimant, reason: naming.ReasonConfusableEpisode},
				{path: `Dark/Season 01/02 - Lügen\u{5C}u{FE0F}.mp4`, reason: ReasonNotRegularFile},
			},
		},
		{
			// Scenario 20: the composed twin's truncation row is a lookalike row
			// because its folder is withheld, and the unreadable subtree under
			// the decomposed spelling draws like it, so it is written out the
			// same way. A plain "a" sorting below the lead byte of "ä" puts it
			// first. The case "a withheld folder's name under another reason
			// keeps the ordinary escape" above is the same row with no such
			// lookalike row beside it.
			name: "a withheld folder's unreadable row beside its twin's truncation row takes the lookalike form",
			in: []finding{
				{path: decomposedSeriesFolder, reason: ReasonSubtreeUnreadable},
				{path: composedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
			withheld: bothSpellings,
			want: []finding{
				{path: decomposedSeriesFolderEscaped, reason: ReasonSubtreeUnreadable},
				{path: composedSeriesFolder, reason: ReasonSeriesFolderTruncated},
			},
		},
		{
			// Scenario 21: the reasons a movie root's walk can raise on a file it
			// keeps, over paths whose lookalike form would spell every letter
			// out. Greek's lead bytes sort below Cyrillic's, so it comes first.
			name: "single-script Cyrillic and Greek paths under ordinary reasons keep the ordinary form",
			in: []finding{
				{path: "Кино/Дом у дороги.mp4", reason: naming.ReasonNoTitle},
				{path: "Ταινιες/Ο θιασος.mp4", reason: ReasonNotRegularFile},
			},
			withheld: nil,
			want: []finding{
				{path: "Ταινιες/Ο θιασος.mp4", reason: ReasonNotRegularFile},
				{path: "Кино/Дом у дороги.mp4", reason: naming.ReasonNoTitle},
			},
		},
		{
			// Scenario 22: textsafe.StripControlAndBidi keeps a tab, a newline
			// and the two Unicode separators as whitespace for its caller to
			// collapse. Left raw, they break a report row over several lines
			// or space its words apart; collapsed, the reason reads as one
			// line of single-spaced words with nothing at either end (#371).
			name: "a reason's interior whitespace controls and separators collapse to single spaces",
			in: []finding{
				{
					path: "Filme/Beispiel.mp4",
					reason: "  ffprobe:\tcould not" + "\n" + "open" + lineSeparator + "the" +
						paragraphSeparator + "file  Beispiel.mp4  ",
				},
			},
			want: []finding{
				{path: "Filme/Beispiel.mp4", reason: "ffprobe: could not open the file Beispiel.mp4"},
			},
		},
		{
			// Scenario 23: the path is the row's key and decodes back to the raw
			// name, so its whitespace is never collapsed or trimmed (#371). Left
			// raw, a tab and a U+2028 would break or stretch the row, so the
			// ordinary escape writes every whitespace rune but U+0020 out (#664);
			// the leading space stays as it is, and the reason on the same row is
			// collapsed all the same.
			name: "a path's tab and line separator are escaped and its space kept while the same row's reason collapses",
			in: []finding{
				{
					path:   "Filme/ Bei\tspiel" + lineSeparator + ".mp4",
					reason: "could not\topen" + lineSeparator + "file",
				},
			},
			want: []finding{
				{path: `Filme/ Bei\u{9}spiel\u{2028}.mp4`, reason: "could not open file"},
			},
		},
		{
			// Scenario 24: the override is stripped, which leaves the tab
			// directly between the two words; the collapse that follows the
			// strip writes it as one space (#371).
			name: "a bidi override beside a tab in a reason leaves one space",
			in: []finding{
				{path: "Filme/Beispiel.mp4", reason: "a" + bidiOverride + "\tb"},
			},
			want: []finding{
				{path: "Filme/Beispiel.mp4", reason: "a b"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// The table states its own order, so an expectation written out of
			// escaped-path byte order fails here rather than reading as a
			// dedupeFindings bug.
			if !slices.IsSortedFunc(tc.want, func(a, b finding) int { return strings.Compare(a.path, b.path) }) {
				t.Fatalf("the case's want %q is not sorted by escaped path byte for byte — fix the table", tc.want)
			}

			got := dedupeFindings(tc.in, tc.withheld)
			if len(got) != len(tc.want) {
				t.Fatalf("dedupeFindings(%v) = %v, want %v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("dedupeFindings(%v)[%d] = %v, want %v", tc.in, i, got[i], tc.want[i])
				}
			}
		})
	}
}
