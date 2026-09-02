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
