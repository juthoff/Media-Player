// Tests for the two unexported rules behind ReasonConfusableSeasonFolder
// (#399): renderedName, which says what a folder name looks like on screen,
// and confusableCollision, which asks whether a season number's winning folder
// has a lookalike among the other folders claiming it.
//
// Package naming, not naming_test. numbering_test.go drives both end to end
// through ParseSeries, one folder shape per row, and that is where the
// behaviour a household sees is asserted. This file pins the rune-for-rune
// rule in one table, the same way guards_internal_test.go pins
// markControlAndBidi's, so that a class of invisible rune dropped from the
// comparison fails here beside the classes it shares a predicate with rather
// than only in whichever folder shape happened to be written for it — and it
// asserts confusableCollision's order independence directly, which ParseSeries
// cannot show because groupBySeason sorts its input before either rule runs.
//
// Scenarios:
//  1. renderedName drops what draws nothing and collapses whitespace — checks:
//     the returned string, over a carriage return, a tab, a no-break space, an
//     ideographic space, a doubled space, edge spaces, a zero-width space, both
//     kept zero-width joiners, a directional override, a byte order mark, a C0
//     control character, a name of nothing but such runes, the empty name, a
//     case difference that is kept, non-ASCII letters that are kept, and a
//     zero-width space standing where a space would be, which leaves the two
//     words joined rather than spaced
//  2. confusableCollision reports a lookalike of the winner and nothing else —
//     checks: the returned bool for a lookalike present, the winner's own name
//     alone or repeated, distinct and case-only names, a lookalike pair that
//     does not involve the winner, and an empty and a nil list, each asked of
//     the list as given and reversed so that the answer is shown not to depend
//     on where in the list the lookalike sits
//
// Out of scope: which folder wins a season number (beatsClaim) and what is
// reported once a collision is found, both driven end to end in
// numbering_test.go's "two folders claiming one season number".
package naming

import (
	"slices"
	"testing"
)

// TestRenderedName pins what renderedName counts as the same on screen. See
// scenario 1 in the file header.
func TestRenderedName(t *testing.T) {
	t.Parallel()

	// In-package constants for an in-package file: naming_test.go's set lives
	// in the external test package and cannot be seen from here.
	const (
		carriageReturn     = string(rune(0x000D))
		tab                = string(rune(0x0009))
		noBreakSpace       = string(rune(0x00A0))
		ideographicSpace   = string(rune(0x3000))
		zeroWidthSpace     = string(rune(0x200B))
		zeroWidthNonJoiner = string(rune(0x200C))
		zeroWidthJoiner    = string(rune(0x200D))
		bidiOverride       = string(rune(0x202E))
		byteOrderMark      = string(rune(0xFEFF))
		startOfHeading     = string(rune(0x0001))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "a plain name, which is its own rendering",
			in:   "Season 01",
			want: "Season 01",
		},
		{
			// The #399 case: whitespace and a control character at once, kept
			// by the title scrub because it separates words, and collapsed here
			// for the same reason.
			name: "a carriage return in place of the space",
			in:   "Season" + carriageReturn + "01",
			want: "Season 01",
		},
		{
			name: "a tab in place of the space",
			in:   "Season" + tab + "01",
			want: "Season 01",
		},
		{
			// Neither a control character nor category Cf, so only the
			// whitespace collapse catches it.
			name: "a no-break space in place of the space",
			in:   "Season" + noBreakSpace + "01",
			want: "Season 01",
		},
		{
			name: "an ideographic space in place of the space",
			in:   "Season" + ideographicSpace + "01",
			want: "Season 01",
		},
		{
			name: "a doubled interior space",
			in:   "Season  01",
			want: "Season 01",
		},
		{
			name: "spaces at both edges",
			in:   " Season 01 ",
			want: "Season 01",
		},
		{
			name: "a zero-width space inside the number",
			in:   "Season 0" + zeroWidthSpace + "1",
			want: "Season 01",
		},
		{
			// The title rules keep both joiners as content between letters;
			// this comparison drops them, since either one draws nothing.
			name: "a zero-width joiner inside the number",
			in:   "Season 0" + zeroWidthJoiner + "1",
			want: "Season 01",
		},
		{
			name: "a zero-width non-joiner inside the number",
			in:   "Season 0" + zeroWidthNonJoiner + "1",
			want: "Season 01",
		},
		{
			name: "a directional override before the number",
			in:   "Season " + bidiOverride + "01",
			want: "Season 01",
		},
		{
			name: "a byte order mark at the front",
			in:   byteOrderMark + "Season 01",
			want: "Season 01",
		},
		{
			// A control character that is not also whitespace draws nothing
			// and separates nothing, so it is dropped rather than collapsed.
			name: "a C0 control character beside the space",
			in:   "Season" + startOfHeading + " 01",
			want: "Season 01",
		},
		{
			name: "nothing but runes that draw nothing",
			in:   zeroWidthSpace + zeroWidthJoiner + " " + tab + bidiOverride,
			want: "",
		},
		{
			name: "the empty name",
			in:   "",
			want: "",
		},
		{
			// Case is visible, so it is not folded: "season 01" and
			// "Season 01" are two names a household can tell apart.
			name: "a lowercase name keeps its case",
			in:   "season 01",
			want: "season 01",
		},
		{
			name: "non-ASCII letters in a title are kept",
			in:   "Staffel 01 - Die Anfänge",
			want: "Staffel 01 - Die Anfänge",
		},
		{
			// Dropped rather than turned into a space: a zero-width space
			// draws nothing, so the two words either side of it render
			// touching, and that is a name that looks different from the
			// spaced one.
			name: "a zero-width space standing where a space would be",
			in:   "Season" + zeroWidthSpace + "01",
			want: "Season01",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: renderedName's returned string.
			t.Parallel()

			if got := renderedName(tc.in); got != tc.want {
				t.Errorf("renderedName(%q) = %q, want %q — two folder names count as lookalikes "+
					"exactly when this agrees on them, so a rune it keeps that draws nothing lets a "+
					"spoofed folder win a season, and one it drops that draws something withholds "+
					"a season for nothing", tc.in, got, tc.want)
			}
		})
	}
}

// TestConfusableCollision pins which collisions withhold a season number. See
// scenario 2 in the file header.
func TestConfusableCollision(t *testing.T) {
	t.Parallel()

	const (
		carriageReturn = string(rune(0x000D))
		zeroWidthSpace = string(rune(0x200B))
	)

	tests := []struct {
		name   string
		winner string
		names  []string
		want   bool
	}{
		{
			name:   "the winner beside a lookalike",
			winner: "Season 01",
			names:  []string{"Season 01", "Season" + carriageReturn + "01"},
			want:   true,
		},
		{
			// beatsClaim hands the number to the spoofed spelling when it sorts
			// first, so the winner is as likely to be the odd one out as the
			// plain one.
			name:   "a spoofed winner beside the plain name",
			winner: "Season" + carriageReturn + "01",
			names:  []string{"Season" + carriageReturn + "01", "Season 01"},
			want:   true,
		},
		{
			name:   "a lookalike among several other claimants",
			winner: "Season 01",
			names:  []string{"Staffel 01", "Season 01", "Season 1", " Season 01"},
			want:   true,
		},
		{
			name:   "the winner alone",
			winner: "Season 01",
			names:  []string{"Season 01"},
			want:   false,
		},
		{
			// The same bytes twice are one folder, not a lookalike of it.
			name:   "the winner's own name listed twice",
			winner: "Season 01",
			names:  []string{"Season 01", "Season 01"},
			want:   false,
		},
		{
			name:   "claimants that render differently from the winner",
			winner: "Season 01",
			names:  []string{"Season 01", "Staffel 01", "Season 1", "season 01"},
			want:   false,
		},
		{
			// Only the winner's lookalikes count: these two render alike, but
			// neither looks like the folder that owns the number.
			name:   "a lookalike pair that does not involve the winner",
			winner: "Season 01",
			names:  []string{"Season 01", "Season 01 - Extras", "Season 01 - Ex" + zeroWidthSpace + "tras"},
			want:   false,
		},
		{
			name:   "an empty list",
			winner: "Season 01",
			names:  []string{},
			want:   false,
		},
		{
			name:   "a nil list",
			winner: "Season 01",
			names:  nil,
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: confusableCollision's returned bool, for
			// names as given and reversed.
			t.Parallel()

			reversed := slices.Clone(tc.names)
			slices.Reverse(reversed)

			for _, names := range [][]string{tc.names, reversed} {
				if got := confusableCollision(tc.winner, names); got != tc.want {
					t.Errorf("confusableCollision(%q, %q) = %t, want %t — a true withholds the "+
						"whole season number and reports every file under it, so a wrong answer "+
						"either hides a real season or indexes one a lookalike folder may have won",
						tc.winner, names, got, tc.want)
				}
			}
		})
	}
}
