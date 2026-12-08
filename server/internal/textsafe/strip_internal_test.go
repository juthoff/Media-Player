// Tests for the predicates the strip and the title rules read runes through:
// DropsFromTitle, what StripControlAndBidi removes, with its carve-out for the
// prepended concatenation marks (#421), IgnorableBeyondFormat, the invisible
// runes outside category Cf (#413), DrawsNothing, the set VisiblyEmpty
// discounts (#420), and isBlankGlyph, the glyphs DrawsNothing adds to it that
// Unicode does not call invisible (#451).
//
// Package textsafe, not textsafe_test: isPrependedConcatenationMark and
// isBlankGlyph are unexported, and each table holds a predicate beside the
// neighbours it must not take. internal/naming's guards_internal_test.go sweeps
// the code space for what its trim and its marking make of the same sets.
//
// Scenarios:
//  1. a prepended concatenation mark is kept though it is category
//     Cf, because it draws, while the Cf runes beside it that draw nothing are
//     still dropped (#421) — checks: isPrependedConcatenationMark's,
//     DropsFromTitle's, DrawsNothing's and VisiblyEmpty's verdicts and
//     StripControlAndBidi's returned string between two letters, for every
//     Prepended_Concatenation_Mark rune, and how many the sweep found;
//     DropsFromTitle's verdict for every category Cf rune against the two
//     carve-outs; and DropsFromTitle's and
//     isPrependedConcatenationMark's verdicts and StripControlAndBidi's
//     returned string for the interlinear annotation controls and the Egyptian
//     hieroglyph format controls
//  2. IgnorableBeyondFormat holds for the Default_Ignorable_Code_Points that
//     are not category Cf and nothing else — checks: the returned bool for a
//     rune from every run of Other_Default_Ignorable_Code_Point and of
//     Variation_Selector, both edges of the runs that have two, and for
//     neighbours that must stay out: ordinary combining marks, the Cf runes
//     beside those runs that DropsFromTitle already owns, a prepended
//     concatenation mark, which is Cf but draws (#421), the runes just past
//     each run's end, a space and a letter
//  3. DrawsNothing holds for whitespace, the two kept joiners, the
//     ignorables beyond category Cf and the blank glyphs (#451) — checks:
//     the returned bool for each of DrawsNothing's four clauses, the braille
//     blank and the null notehead included, a selector from each of the three
//     Variation_Selector blocks with both edges of the supplementary one, and
//     neighbours that must stay out: the Cf rune between the Mongolian
//     selectors, the rune past U+FE0F, a
//     zero-width space, the braille pattern past the blank, the notehead
//     below the null one, the Khitan filler, a heart and a letter — while the
//     reserved ignorable past the supplementary selectors draws nothing
//  4. isBlankGlyph holds for the braille pattern blank and the musical null
//     notehead and nothing else (#451) — checks: the returned bool for each,
//     the code points either side of each, the Khitan small script filler,
//     which is left out on purpose, a Hangul filler, a space and a letter;
//     and, for each rune it holds for, that IgnorableBeyondFormat,
//     unicode.IsSpace and the category Cf test all refuse it, so the clause
//     names something no other clause of DrawsNothing does
//
// Out of scope: what internal/naming's trimTitle leaves of a mark at a title's
// edge and which of DrawsNothing's runes its isVariationSelector keeps there —
// guards_internal_test.go and confusable_internal_test.go in that package; and
// VisiblyEmpty and SingleLine over whole strings, which visibly_empty_test.go
// and single_line_test.go ask from outside.
package textsafe

import (
	"testing"
	"unicode"
	"unicode/utf8"
)

// TestDropsFromTitleKeepsVisibleFormatCharacters pins the carve-out #421 added
// to DropsFromTitle: a rune with Unicode's Prepended_Concatenation_Mark
// property — U+0600 ARABIC NUMBER SIGN, U+06DD ARABIC END OF AYAH and the
// eleven others — is category Cf, yet draws a sign spanning the digits after
// it, so a title keeps it rather than losing a mark the household can see. It
// is the other half of the same line that the rest of the category falls on:
// the interlinear annotation controls and the Egyptian hieroglyph format
// controls are Cf too and sit close to the marks in spirit — both shape how
// neighbouring text is laid out — but neither draws anything of its own, so
// both are still dropped. See scenario 1 in the file header.
//
// The whole code space is swept rather than the thirteen runes named — a few
// million cheap calls, against guessing which block the next such rune lives
// in — and the set is read off
// unicode.Prepended_Concatenation_Mark directly rather than through
// isPrependedConcatenationMark, so a helper narrowed to the Arabic block fails
// here instead of quietly shrinking the set the sweep runs over. Surrogates
// are skipped because string(rune) turns them into U+FFFD.
func TestDropsFromTitleKeepsVisibleFormatCharacters(t *testing.T) {
	t.Parallel()

	t.Run("every prepended concatenation mark is kept", func(t *testing.T) {
		// Attributes checked: isPrependedConcatenationMark's, DropsFromTitle's,
		// DrawsNothing's and VisiblyEmpty's verdicts, StripControlAndBidi's
		// returned string for the mark between two letters, and how many marks
		// the sweep found.
		t.Parallel()

		// Counted so the sweep cannot pass by finding nothing: U+0600 to
		// U+0605, U+06DD, U+070F, U+0890 to U+0891, U+08E2, U+110BD and
		// U+110CD.
		const wantMarks = 6 + 1 + 1 + 2 + 1 + 1 + 1
		var marks int

		for r := rune(0); r <= utf8.MaxRune; r++ {
			if r >= 0xD800 && r <= 0xDFFF {
				continue
			}
			if !unicode.Is(unicode.Prepended_Concatenation_Mark, r) {
				continue
			}
			marks++

			mark := string(r)

			if !isPrependedConcatenationMark(r) {
				t.Errorf("isPrependedConcatenationMark(%U) = false, want true — it has the "+
					"property, so DropsFromTitle would drop a mark that draws", r)
			}
			if DropsFromTitle(r) {
				t.Errorf("DropsFromTitle(%U) = true, want false — the mark draws a visible sign, so "+
					"dropping it changes what the title shows, and RenderedName would call two "+
					"names lookalikes that render differently", r)
			}
			if in, got := "A"+mark+"B", StripControlAndBidi("A"+mark+"B"); got != in {
				t.Errorf("StripControlAndBidi(%q) = %q, want it unchanged — the mark is title "+
					"content the household can see, not formatting noise", in, got)
			}
			if DrawsNothing(r) {
				t.Errorf("DrawsNothing(%U) = true, want false — the mark draws, so the trim would "+
					"take it off a title's edge and VisiblyEmpty would refuse a title made of it", r)
			}
			if VisiblyEmpty(mark) {
				t.Errorf("VisiblyEmpty(%q) = true, want false — a title of one mark draws that "+
					"mark, so it is a title rather than nothing", mark)
			}
		}

		// A mismatch here with no change to this package means the toolchain's
		// Unicode tables moved, not that the carve-out did.
		if marks != wantMarks {
			t.Errorf("the sweep found %d Prepended_Concatenation_Mark runes under Unicode %s, want "+
				"%d — either the assertions above ran over a different set than the one "+
				"isPrependedConcatenationMark's doc names, or a Go upgrade changed the property "+
				"and wantMarks, along with the docs that list the marks, needs recounting",
				marks, unicode.Version, wantMarks)
		}
	})

	t.Run("every other format character is dropped", func(t *testing.T) {
		// Attributes checked: DropsFromTitle's verdict for every category Cf
		// rune, against the two carve-outs it is allowed.
		t.Parallel()

		// The two named ranges below document intent; this sweep is what
		// catches a carve-out widened to any other Cf rune at all.
		for r := rune(0); r <= utf8.MaxRune; r++ {
			if !unicode.Is(unicode.Cf, r) {
				continue
			}

			want := !IsKeptJoiner(r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r)
			if got := DropsFromTitle(r); got != want {
				t.Errorf("DropsFromTitle(%U) = %t, want %t: the joiners and the prepended "+
					"concatenation marks are the only Cf runes a title keeps", r, got, want)
			}
		}
	})

	// Two Cf ranges deliberately left out of the carve-out, one row each so a
	// carve-out widened to either fails by name.
	tests := []struct {
		name     string
		from, to rune
	}{
		{
			// U+FFF9 INTERLINEAR ANNOTATION ANCHOR, U+FFFA SEPARATOR and U+FFFB
			// TERMINATOR delimit ruby text a plain-text renderer does not draw.
			name: "the interlinear annotation controls",
			from: 0xFFF9,
			to:   0xFFFB,
		},
		{
			// U+13430 to U+1343F arrange hieroglyphs into quadrats; they shape
			// the layout of the signs around them and draw nothing themselves.
			name: "the Egyptian hieroglyph format controls",
			from: 0x13430,
			to:   0x1343F,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name+" are still dropped", func(t *testing.T) {
			// Attributes checked: DropsFromTitle's and
			// isPrependedConcatenationMark's verdicts and StripControlAndBidi's
			// returned string for the rune between two letters, for every rune
			// of the range.
			t.Parallel()

			for r := tc.from; r <= tc.to; r++ {
				if isPrependedConcatenationMark(r) {
					t.Errorf("isPrependedConcatenationMark(%U) = true, want false — it is no "+
						"Prepended_Concatenation_Mark, so the carve-out has been widened past the "+
						"property it is named for", r)
				}
				if !DropsFromTitle(r) {
					t.Errorf("DropsFromTitle(%U) = false, want true — it is category Cf and draws "+
						"nothing, so a title that kept it would compare unequal to its plain twin "+
						"while rendering identically", r)
				}
				if in, got := "A"+string(r)+"B", StripControlAndBidi("A"+string(r)+"B"); got != "AB" {
					t.Errorf("StripControlAndBidi(%q) = %q, want %q — the rune carries nothing of "+
						"the title and is removed like every other Cf rune that draws nothing", in, got, "AB")
				}
			}
		})
	}
}

// TestIgnorableBeyondFormat pins which runes RenderedName drops on top of the
// title rules' own set. See scenario 2 in the file header.
func TestIgnorableBeyondFormat(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		r    rune
		want bool
	}{
		// Other_Default_Ignorable_Code_Point, one row per run it is drawn
		// from, with both edges of the runs that have two.
		{name: "U+034F COMBINING GRAPHEME JOINER", r: 0x034F, want: true},
		{name: "U+115F HANGUL CHOSEONG FILLER", r: 0x115F, want: true},
		{name: "U+1160 HANGUL JUNGSEONG FILLER", r: 0x1160, want: true},
		{name: "U+17B4 KHMER VOWEL INHERENT AQ", r: 0x17B4, want: true},
		{name: "U+17B5 KHMER VOWEL INHERENT AA", r: 0x17B5, want: true},
		{name: "U+2065, the reserved gap among the invisible operators", r: 0x2065, want: true},
		{name: "U+3164 HANGUL FILLER", r: 0x3164, want: true},
		{name: "U+FFA0 HALFWIDTH HANGUL FILLER", r: 0xFFA0, want: true},
		{name: "U+FFF0, the first reserved rune before the specials", r: 0xFFF0, want: true},
		{name: "U+FFF8, the last reserved rune before the specials", r: 0xFFF8, want: true},
		{name: "U+E0000, the reserved rune opening the tag block", r: 0xE0000, want: true},
		{name: "U+E0002, the first reserved rune after LANGUAGE TAG", r: 0xE0002, want: true},
		{name: "U+E001F, the last reserved rune before the tag characters", r: 0xE001F, want: true},
		{name: "U+E0080, the first reserved rune after CANCEL TAG", r: 0xE0080, want: true},
		{name: "U+E00FF, the last reserved rune before the supplementary selectors", r: 0xE00FF, want: true},
		{name: "U+E01F0, the first reserved rune after the supplementary selectors", r: 0xE01F0, want: true},
		{name: "U+E0FFF, the last reserved ignorable rune", r: 0xE0FFF, want: true},
		// Variation_Selector, both edges of each of its three runs.
		{name: "U+180B MONGOLIAN FREE VARIATION SELECTOR ONE", r: 0x180B, want: true},
		{name: "U+180D MONGOLIAN FREE VARIATION SELECTOR THREE", r: 0x180D, want: true},
		{name: "U+180F MONGOLIAN FREE VARIATION SELECTOR FOUR", r: 0x180F, want: true},
		{name: "U+FE00 VARIATION SELECTOR-1", r: 0xFE00, want: true},
		{name: "U+FE0F VARIATION SELECTOR-16", r: 0xFE0F, want: true},
		{name: "U+E0100 VARIATION SELECTOR-17", r: 0xE0100, want: true},
		{name: "U+E01EF VARIATION SELECTOR-256", r: 0xE01EF, want: true},
		// Neighbours that must stay out. An ordinary combining mark draws
		// something; the Cf runes beside these runs are DropsFromTitle's, and
		// counting them here too would blur which predicate owns them.
		{name: "U+0308 COMBINING DIAERESIS, an ordinary mark", r: 0x0308, want: false},
		// Category Cf and not default-ignorable: it draws, so RenderedName
		// keeps it rather than counting it with these (#421).
		{name: "U+0600 ARABIC NUMBER SIGN, a prepended concatenation mark", r: 0x0600, want: false},
		{name: "U+034E, the ordinary mark just below the grapheme joiner", r: 0x034E, want: false},
		{name: "U+17B6 KHMER VOWEL SIGN AA, just past the inherent vowels", r: 0x17B6, want: false},
		{name: "U+180E MONGOLIAN VOWEL SEPARATOR, category Cf", r: 0x180E, want: false},
		{name: "U+200D ZERO WIDTH JOINER, category Cf", r: 0x200D, want: false},
		{name: "U+FE10, just past the variation selectors", r: 0xFE10, want: false},
		{name: "U+FEFF BYTE ORDER MARK, category Cf", r: 0xFEFF, want: false},
		{name: "U+E0001 LANGUAGE TAG, category Cf", r: 0xE0001, want: false},
		{name: "U+E007F CANCEL TAG, category Cf", r: 0xE007F, want: false},
		{name: "U+E1000, just past the reserved ignorable range", r: 0xE1000, want: false},
		{name: "U+0020 SPACE", r: 0x0020, want: false},
		{name: "a Latin letter", r: 'a', want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: IgnorableBeyondFormat's returned bool.
			t.Parallel()

			if got := IgnorableBeyondFormat(tc.r); got != tc.want {
				t.Errorf("IgnorableBeyondFormat(%U) = %t, want %t — a true drops the rune from the "+
					"lookalike comparison, so an invisible rune it misses lets a spoofed season "+
					"folder win, and a visible one it catches withholds a season for nothing",
					tc.r, got, tc.want)
			}
		})
	}
}

// TestDrawsNothing pins the predicate the title rules read the
// default-ignorables through (#420): DrawsNothing, the set VisiblyEmpty
// discounts and internal/naming's trimTitle trims and markControlAndBidi marks.
// See scenario 3 in the file header.
func TestDrawsNothing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		r         rune
		wantDraws bool
	}{
		// Each of DrawsNothing's four clauses on its own.
		{name: "U+0020 SPACE, by unicode.IsSpace", r: 0x0020, wantDraws: true},
		{name: "U+00A0 NO-BREAK SPACE, by unicode.IsSpace", r: 0x00A0, wantDraws: true},
		{name: "U+200C ZERO WIDTH NON-JOINER, a kept joiner", r: 0x200C, wantDraws: true},
		{name: "U+200D ZERO WIDTH JOINER, a kept joiner", r: 0x200D, wantDraws: true},
		{name: "U+3164 HANGUL FILLER, an ignorable beyond Cf", r: 0x3164, wantDraws: true},
		{name: "U+034F COMBINING GRAPHEME JOINER, an ignorable beyond Cf", r: 0x034F, wantDraws: true},
		// Not default-ignorable, yet their glyph is empty by design, so a
		// title of nothing but one is as empty as a filler's (#451).
		{name: "U+2800 BRAILLE PATTERN BLANK, a blank glyph", r: 0x2800, wantDraws: true},
		{name: "U+1D159 MUSICAL SYMBOL NULL NOTEHEAD, a blank glyph", r: 0x1D159, wantDraws: true},
		// The variation selectors, in each of their three blocks: ignorable,
		// so DrawsNothing.
		{name: "U+180B MONGOLIAN FREE VARIATION SELECTOR ONE", r: 0x180B, wantDraws: true},
		{name: "U+FE00 VARIATION SELECTOR-1", r: 0xFE00, wantDraws: true},
		{name: "U+FE0F VARIATION SELECTOR-16", r: 0xFE0F, wantDraws: true},
		{name: "U+E0100 VARIATION SELECTOR-17", r: 0xE0100, wantDraws: true},
		{name: "U+E01EF VARIATION SELECTOR-256", r: 0xE01EF, wantDraws: true},
		// Neighbours that must stay out.
		{name: "U+180E MONGOLIAN VOWEL SEPARATOR, category Cf between the selectors", r: 0x180E},
		{name: "U+FE10, just past the variation selectors", r: 0xFE10},
		{name: "U+E01F0, reserved ignorable just past the supplementary selectors", r: 0xE01F0, wantDraws: true},
		{name: "U+200B ZERO WIDTH SPACE, category Cf and dropped by the scrub instead", r: 0x200B},
		// The blank glyphs' neighbours draw dots and noteheads, and the Khitan
		// filler is left out on purpose: a combining mark a shaper draws as a
		// dotted circle when it stands alone (#451).
		{name: "U+2801 BRAILLE PATTERN DOTS-1, just past the braille blank", r: 0x2801},
		{name: "U+1D158 MUSICAL SYMBOL NOTEHEAD BLACK, just below the null notehead", r: 0x1D158},
		{name: "U+16FE4 KHITAN SMALL SCRIPT FILLER, deliberately not a blank glyph", r: 0x16FE4},
		{name: "U+2764 HEAVY BLACK HEART", r: 0x2764},
		{name: "a Latin letter", r: 'a'},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: DrawsNothing's returned bool.
			t.Parallel()

			if got := DrawsNothing(tc.r); got != tc.wantDraws {
				t.Errorf("DrawsNothing(%U) = %t, want %t — a true makes a title of nothing but this "+
					"rune no title, trims it off either edge and marks a series folder of it, so a "+
					"miss leaves a blank tile and a false catch eats a glyph", tc.r, got, tc.wantDraws)
			}
		})
	}
}

// TestIsBlankGlyph pins the curated set of glyphs DrawsNothing names although
// Unicode does not call them invisible (#451), and that each stays a clause of
// its own rather than one an earlier clause already covers. See scenario 4 in
// the file header.
func TestIsBlankGlyph(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		r    rune
		want bool
	}{
		{name: "U+2800 BRAILLE PATTERN BLANK", r: 0x2800, want: true},
		{name: "U+1D159 MUSICAL SYMBOL NULL NOTEHEAD", r: 0x1D159, want: true},
		// Neighbours: the arrows before the braille block, the patterns with a
		// dot raised, the noteheads either side of the null one, which all
		// draw, and the Khitan filler, left out on purpose as a combining mark
		// a shaper draws as a dotted circle when it stands alone.
		{name: "U+27FF LONG RIGHTWARDS SQUIGGLE ARROW, just below the braille block", r: 0x27FF, want: false},
		{name: "U+2801 BRAILLE PATTERN DOTS-1, just past the blank", r: 0x2801, want: false},
		{name: "U+1D158 MUSICAL SYMBOL NOTEHEAD BLACK, just below the null notehead", r: 0x1D158, want: false},
		{name: "U+1D15A MUSICAL SYMBOL CLUSTER NOTEHEAD WHITE, just past it", r: 0x1D15A, want: false},
		{name: "U+16FE4 KHITAN SMALL SCRIPT FILLER, deliberately left out", r: 0x16FE4, want: false},
		// Runes DrawsNothing's other clauses own: counting them here as well
		// would blur which clause names them.
		{name: "U+3164 HANGUL FILLER, an ignorable beyond Cf", r: 0x3164, want: false},
		{name: "U+0020 SPACE", r: 0x0020, want: false},
		{name: "a Latin letter", r: 'a', want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: isBlankGlyph's returned bool, and for each
			// rune it accepts, IgnorableBeyondFormat's, unicode.IsSpace's and
			// the category Cf test's verdicts.
			t.Parallel()

			if got := isBlankGlyph(tc.r); got != tc.want {
				t.Errorf("isBlankGlyph(%U) = %t, want %t — a true makes a title of nothing but this "+
					"rune no title and trims it off either edge, so a blank it misses is indexed as a "+
					"blank tile and a glyph it wrongly catches is eaten off a title", tc.r, got, tc.want)
			}
			if !tc.want {
				return
			}
			// A blank glyph another clause already names makes this one
			// redundant, and one that is category Cf is StripControlAndBidi's
			// to drop before DrawsNothing ever looks.
			if IgnorableBeyondFormat(tc.r) {
				t.Errorf("IgnorableBeyondFormat(%U) = true — the rune is default-ignorable after all, "+
					"so DrawsNothing names it already and the blank-glyph clause is not needed for it", tc.r)
			}
			if unicode.IsSpace(tc.r) {
				t.Errorf("unicode.IsSpace(%U) = true — the rune is whitespace, so DrawsNothing names it "+
					"already and the blank-glyph clause is not needed for it", tc.r)
			}
			if unicode.Is(unicode.Cf, tc.r) {
				t.Errorf("unicode.Is(unicode.Cf, %U) = true — the rune is a format character, which "+
					"StripControlAndBidi drops before any title rule asks DrawsNothing", tc.r)
			}
		})
	}
}
