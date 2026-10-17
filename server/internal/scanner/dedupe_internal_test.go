// Tests for dedupeFindings' collapse of one scan run's findings for a root to
// at most one entry per path.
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
//     checks: the returned slice's length and which reason survived, using the
//     same two reasons reconcile.go's own dedupeFindings comment names as the
//     ones a single walk can plausibly produce together.
//  4. a control character and a bidi-formatting override are stripped from
//     both a surviving path and a surviving reason — checks: the returned
//     finding's path and reason, over a U+202E RIGHT-TO-LEFT OVERRIDE and a
//     C0 control character (#310).
//  5. two distinct raw paths that differ only in the characters scenario 4
//     strips collapse to the first, exactly like scenario 1's plain repeat —
//     checks: the returned slice's length and which reason survived. This is
//     the collision the scrub itself introduces, and it is dedupeFindings'
//     own job, not ReplaceForLibrary's, to absorb it.
//  6. a lookalike pair differing only by a zero-width space keeps two rows,
//     the twin's path escaped as \u{200B} rather than stripped (#424) —
//     checks: the returned slice's length, each path and each reason.
//  7. the same zero-width space under an ordinary reason is still stripped —
//     checks: the returned finding's path.
//  8. an ordinary finding whose raw name spells a lookalike finding's escaped
//     path keeps a row of its own beside it, its backslash written as \u{5C},
//     whichever comes first; one raw path under an ordinary and a lookalike
//     reason keeps one row and the first reason; and a backslash in any
//     ordinary path is escaped — checks: each returned path and reason.
//  9. the scanner's own *Indexed lookalike reasons are escaped too, and a
//     lookalike row with nothing to escape keeps its path as written —
//     checks: each returned finding's path and reason.
//  10. escapesPath answers true for the six lookalike reasons — episode,
//     season folder and series folder (#414), each with its Indexed variant —
//     and false for every other — checks: the returned bool.
//  11. a decomposed series folder's rows are escaped beside its composed
//     twin's (#414) — checks: each returned finding's path, reason and order.
package scanner

import (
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
// a file name carrying it looks like the one without, and the scrub removes it
// (#424).
const zeroWidthSpace = string(rune(0x200B))

// combiningDiaeresis is U+0308 COMBINING DIAERESIS, which after a plain "u"
// draws as the precomposed "ü" — the decomposed spelling a Mac writes.
const combiningDiaeresis = string(rune(0x0308))

// TestEscapesPath pins which reasons have their path escaped rather than
// scrubbed. See scenario 10 in the file header.
func TestEscapesPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		reason string
		want   bool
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
				t.Errorf("escapesPath(%q) = %t, want %t — a lookalike row scrubbed instead of "+
					"escaped can collapse into its twin, and an ordinary row escaped becomes "+
					"needlessly unreadable", tc.reason, got, tc.want)
			}
		})
	}
}

// TestDedupeFindings pins the collapse, scrub, escape and lookalike precedence
// table-wise. See scenarios 1 to 9 and 11 in the file header.
func TestDedupeFindings(t *testing.T) {
	// Attributes checked: the returned slice's length, order and which
	// reason survived a collapse.
	t.Parallel()

	tests := []struct {
		name string
		in   []finding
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
			// The order the comment on dedupeFindings itself gives: a walk
			// can only record a non-relative path before it stops at its own
			// bound, never after, so the non-relative finding is queued
			// first and the truncation notice is the one dropped here.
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
			// naming.StripControlAndBidi removes.
			name: "a control character and a bidi override are stripped from a surviving path and reason",
			in: []finding{
				{
					path:   "Filme/Blade " + bidiOverride + "Runner (1982).mkv",
					reason: "ffprobe: could not open " + controlChar + "Blade Runner (1982).mkv",
				},
			},
			want: []finding{
				{
					path:   "Filme/Blade Runner (1982).mkv",
					reason: "ffprobe: could not open Blade Runner (1982).mkv",
				},
			},
		},
		{
			// Two on-disk paths that are byte-distinct only by the bidi
			// override sitting in the middle of the second one both scrub to
			// the identical string dedupeFindings' seen-map keys on — the
			// collision scenario 4's own scrub makes newly possible. Without
			// the scrub running before the seen-map lookup, both would
			// survive to attribute() and collide on unmatched_file's
			// (library_id, path) unique index inside ReplaceForLibrary's one
			// transaction, taking the whole root's report down with them —
			// exactly the failure mode this file's header already describes
			// dedupeFindings as the thing standing between a scan and.
			name: "two raw paths that differ only in stripped characters collapse to the first",
			in: []finding{
				{path: "Filme/Beispiel.mp4", reason: "first seen"},
				{path: "Filme/Bei" + bidiOverride + "spiel.mp4", reason: "second seen"},
			},
			want: []finding{{path: "Filme/Beispiel.mp4", reason: "first seen"}},
		},
		{
			// The #424 case: the scrub would turn the twin's path into the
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
			// Escaping is for the lookalike rows only: anywhere else the same
			// rune is the nuisance scenario 4 strips.
			name: "a zero-width space under an ordinary reason is still stripped",
			in: []finding{
				{path: "Filme/Bei" + zeroWidthSpace + "spiel.mp4", reason: "first seen"},
			},
			want: []finding{{path: "Filme/Beispiel.mp4", reason: "first seen"}},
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
			// even though the two forms would write different paths.
			name: "one raw path under an ordinary and a lookalike reason keeps the first",
			in: []finding{
				{path: "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4", reason: ReasonProbeTimedOut},
				{path: "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4", reason: naming.ReasonConfusableEpisode},
			},
			want: []finding{
				{path: "Dark/Season 01/02 - Lügen.mp4", reason: ReasonProbeTimedOut},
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
			// The Indexed variants are lookalike rows too, so their paths are
			// escaped rather than stripped; and an extension twin, whose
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
			// #414: a decomposed series folder beside its composed twin. Scrubbed,
			// the two would still be two rows — NFC is not part of the scrub —
			// but would draw identically; escaped, the decomposed spelling reads
			// apart, and a plain "a" sorting below the lead byte of "ä" puts it
			// first.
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
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := dedupeFindings(tc.in)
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
