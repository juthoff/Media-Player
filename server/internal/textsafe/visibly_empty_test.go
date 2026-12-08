// Tests for VisiblyEmpty, the predicate every title builder in internal/naming
// asks before it keeps a remainder as a title, and the one internal/api asks of
// a pairing device's name (#369).
//
// internal/naming's external test files reach the title rules only through
// ParseMovie and ParseSeries, because those two are the surface the scanner
// uses and a rule pinned there is pinned the way it is exercised. VisiblyEmpty
// is different: it is also asked by a caller with no filename in hand —
// internal/api's pairingDeviceName, which asks it of a pairing device's name
// after StripControlAndBidi and a whitespace collapse — so what that caller
// may rely on has to be pinned here, directly, and not left to fall out of a
// film title's parse. The full sweep of which runes draw nothing is
// internal/naming's guards_internal_test.go's, against the whole code space;
// this file asks only that the exported name gives the right answers at the
// handful of runes the pairing route was caught accepting (#369) and at the
// ordinary text it must keep accepting.
//
// Scenarios, all in TestVisiblyEmpty:
//  1. the empty string, a space and a no-break space are visibly empty —
//     checks: the returned bool
//  2. a kept joiner alone, and two joiners either side of a no-break space,
//     are visibly empty, the collapse having nothing to take — checks: the
//     returned bool
//  3. the blank glyphs and the default-ignorables outside category Cf are
//     visibly empty: a braille pattern blank, a Hangul filler, the two
//     conjoining fillers together, a variation selector alone — checks: the
//     returned bool
//  4. a letter alone, a letter beside a joiner, a letter beside a variation
//     selector and a lone parenthesis are not visibly empty — checks: the
//     returned bool
//
// Out of scope: what a caller does with a true answer, which is
// pairing_devicename_test.go's on the api side and naming_test.go scenario 5's
// on internal/naming's; and the runes StripControlAndBidi removes before this
// is ever asked, which are not this predicate's to classify.
package textsafe_test

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// TestVisiblyEmpty checks VisiblyEmpty at the runes the pairing route was
// caught accepting and at the text it must keep. See the file header.
func TestVisiblyEmpty(t *testing.T) {
	t.Parallel()

	const (
		// variationSelector16 is U+FE0F VARIATION SELECTOR-16, which picks an
		// emoji presentation for the rune before it and draws nothing itself.
		variationSelector16 = string(rune(0xFE0F))
		// hangulChoseongFiller is U+115F HANGUL CHOSEONG FILLER, the first of
		// the four Hangul fillers: a letter (Lo) by category and
		// default-ignorable by property, which StripControlAndBidi keeps and
		// which renders as nothing of its own (#420).
		hangulChoseongFiller = string(rune(0x115F))
		// hangulJungseongFiller is U+1160 HANGUL JUNGSEONG FILLER, the second.
		hangulJungseongFiller = string(rune(0x1160))
	)

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "the empty string", in: "", want: true},
		{name: "a single space", in: " ", want: true},
		{name: "a no-break space", in: noBreakSpace, want: true},
		{name: "a zero-width joiner alone", in: zeroWidthJoiner, want: true},
		{name: "a zero-width non-joiner alone", in: zeroWidthNonJoiner, want: true},
		{
			name: "two joiners either side of a no-break space",
			in:   zeroWidthJoiner + noBreakSpace + zeroWidthJoiner,
			want: true,
		},
		{name: "a braille pattern blank", in: braillePatternBlank, want: true},
		{name: "a Hangul filler", in: hangulFiller, want: true},
		{
			name: "the two conjoining Hangul fillers",
			in:   hangulChoseongFiller + hangulJungseongFiller,
			want: true,
		},
		{name: "a variation selector alone", in: variationSelector16, want: true},
		{name: "a letter", in: "a", want: false},
		{name: "a letter followed by a joiner", in: "a" + zeroWidthJoiner, want: false},
		{name: "a letter followed by a variation selector", in: "A" + variationSelector16, want: false},
		// Punctuation draws, so it counts: unlike internal/naming's trimTitle, this
		// predicate discounts no separator, and the pairing route takes a name of
		// "(" as given (#369).
		{name: "a lone parenthesis", in: "(", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attribute checked: the returned bool.
			t.Parallel()

			if got := textsafe.VisiblyEmpty(tc.in); got != tc.want {
				t.Errorf("VisiblyEmpty(%q) = %t, want %t", tc.in, got, tc.want)
			}
		})
	}
}
