// Tests for SingleLine, the one-line form of untrusted display text: what
// StripControlAndBidi leaves, with every run of whitespace collapsed to one
// space and none left at either end.
//
// Package textsafe_test: SingleLine is exported for callers with display text
// of their own — internal/api's pairingDeviceName, internal/scanner's
// dedupeFindings and internal/naming's seriesTitle — so it is asserted from
// outside, the way they use it.
//
// Scenarios, all in TestSingleLine:
//  1. text with nothing to strip or collapse comes back as it went in — checks:
//     the returned string, for the empty string, one word, two words and
//     non-ASCII letters
//  2. whitespace collapses to single spaces and comes off both ends — checks:
//     the returned string, for leading, trailing and doubled spaces, and for a
//     tab, a newline, a carriage return with a line feed, a no-break space, an
//     ideographic space and a U+2028 line separator standing between two words
//  3. what StripControlAndBidi drops goes without leaving a space behind —
//     checks: the returned string, for a zero-width space inside a word, a
//     directional override between two spaces, a BEL at the front and a
//     next-line control, which is a control that is also whitespace and so
//     separates
//  4. text of nothing but whitespace, or of nothing but what the strip drops,
//     comes back empty — checks: the returned string
//  5. the runes the strip keeps that are not whitespace stay where they are,
//     drawing nothing or not — checks: the returned string, for a zero-width
//     non-joiner between two letters, a zero-width joiner alone, a Hangul
//     filler and a braille pattern blank between two words, an Arabic number
//     sign before digits, and an invalid byte, which comes back as U+FFFD
//  6. SingleLine is the collapse of the strip and nothing else — checks: for
//     every row above, that the returned string equals
//     strings.Join(strings.Fields(StripControlAndBidi(in)), " "), and that
//     SingleLine of the result is the result again
//
// Out of scope: which runes StripControlAndBidi drops, which
// strip_internal_test.go and internal/naming's title tests pin; and whether
// the result renders as anything, which is VisiblyEmpty's question —
// visibly_empty_test.go — and the caller's to ask.
package textsafe_test

import (
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// TestSingleLine checks SingleLine against the strip and the collapse it is
// made of. See the file header.
func TestSingleLine(t *testing.T) {
	t.Parallel()

	const (
		// bell is U+0007 BELL, a C0 control that is not whitespace.
		bell = string(rune(0x0007))
		// nextLine is U+0085 NEXT LINE, a C1 control that is also whitespace,
		// so the strip keeps it for the collapse to take.
		nextLine = string(rune(0x0085))
		// zeroWidthSpace is U+200B ZERO WIDTH SPACE, category Cf: dropped by
		// the strip, and no whitespace to unicode.IsSpace.
		zeroWidthSpace = string(rune(0x200B))
		// bidiOverride is U+202E RIGHT-TO-LEFT OVERRIDE, which reverses how
		// the text after it is drawn.
		bidiOverride = string(rune(0x202E))
		// lineSeparator is U+2028 LINE SEPARATOR, whitespace that is neither a
		// control nor a format character.
		lineSeparator = string(rune(0x2028))
		// ideographicSpace is U+3000 IDEOGRAPHIC SPACE, full-width whitespace.
		ideographicSpace = string(rune(0x3000))
		// arabicNumberSign is U+0600 ARABIC NUMBER SIGN, a prepended
		// concatenation mark: category Cf, yet it draws, so the strip keeps it
		// (#421).
		arabicNumberSign = string(rune(0x0600))
		// replacementChar is U+FFFD REPLACEMENT CHARACTER, what an invalid byte
		// comes out of the strip as.
		replacementChar = string(rune(0xFFFD))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "the empty string", in: "", want: ""},
		{name: "one word", in: "Wohnzimmer", want: "Wohnzimmer"},
		{name: "two words", in: "Wohnzimmer TV", want: "Wohnzimmer TV"},
		{name: "non-ASCII letters", in: "Küche 東京", want: "Küche 東京"},

		{name: "a leading space", in: " Wohnzimmer", want: "Wohnzimmer"},
		{name: "a trailing space", in: "Wohnzimmer ", want: "Wohnzimmer"},
		{name: "a doubled space", in: "Wohnzimmer  TV", want: "Wohnzimmer TV"},
		{name: "a tab between two words", in: "Wohnzimmer\tTV", want: "Wohnzimmer TV"},
		{name: "a newline between two words", in: "Wohnzimmer\nTV", want: "Wohnzimmer TV"},
		{name: "a carriage return and a line feed", in: "Wohnzimmer\r\nTV", want: "Wohnzimmer TV"},
		{name: "a no-break space between two words", in: "Wohnzimmer" + noBreakSpace + "TV", want: "Wohnzimmer TV"},
		{name: "an ideographic space between two words", in: "Wohnzimmer" + ideographicSpace + "TV", want: "Wohnzimmer TV"},
		{name: "a line separator between two words", in: "Wohnzimmer" + lineSeparator + "TV", want: "Wohnzimmer TV"},

		// Dropped, not replaced: the two halves of the word meet again.
		{name: "a zero-width space inside a word", in: "Wohn" + zeroWidthSpace + "zimmer", want: "Wohnzimmer"},
		// The override goes and the two spaces around it collapse to one.
		{name: "a directional override between two spaces", in: "Wohnzimmer " + bidiOverride + " TV", want: "Wohnzimmer TV"},
		{name: "a BEL at the front", in: bell + "Wohnzimmer", want: "Wohnzimmer"},
		{name: "a next-line control between two words", in: "Wohnzimmer" + nextLine + "TV", want: "Wohnzimmer TV"},

		{name: "nothing but spaces", in: "   ", want: ""},
		{name: "nothing but a tab and a newline", in: "\t\n", want: ""},
		{name: "nothing but a directional override", in: bidiOverride, want: ""},
		{name: "an override between two no-break spaces", in: noBreakSpace + bidiOverride + noBreakSpace, want: ""},

		{name: "a zero-width non-joiner between two letters", in: "a" + zeroWidthNonJoiner + "b", want: "a" + zeroWidthNonJoiner + "b"},
		// Kept, and not whitespace: the result is not empty though it draws
		// nothing, which is what a caller asks VisiblyEmpty for.
		{name: "a zero-width joiner alone", in: zeroWidthJoiner, want: zeroWidthJoiner},
		{name: "a Hangul filler between two words", in: "Wohnzimmer" + hangulFiller + "TV", want: "Wohnzimmer" + hangulFiller + "TV"},
		{name: "a braille pattern blank between two words", in: "Wohnzimmer" + braillePatternBlank + "TV", want: "Wohnzimmer" + braillePatternBlank + "TV"},
		{name: "an Arabic number sign before digits", in: arabicNumberSign + "12", want: arabicNumberSign + "12"},
		{name: "an invalid byte", in: "Wohn\xFFzimmer", want: "Wohn" + replacementChar + "zimmer"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned string, that it is the collapse
			// of the strip, and that SingleLine leaves it as it is.
			t.Parallel()

			got := textsafe.SingleLine(tc.in)
			if got != tc.want {
				t.Errorf("SingleLine(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if collapsed := strings.Join(strings.Fields(textsafe.StripControlAndBidi(tc.in)), " "); got != collapsed {
				t.Errorf("SingleLine(%q) = %q, want %q — the strings.Fields collapse of what "+
					"StripControlAndBidi leaves, which is all it may be", tc.in, got, collapsed)
			}
			if again := textsafe.SingleLine(got); again != got {
				t.Errorf("SingleLine(%q) = %q, want it unchanged — a single line is already one", got, again)
			}
		})
	}
}
