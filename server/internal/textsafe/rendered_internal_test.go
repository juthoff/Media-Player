// Tests for the rendering fold the lookalike rules compare names by:
// RenderedName, which says what a folder or file name looks like on screen
// (#399, #406, #413), RenderedFileName, its rendering of a file name's stem and
// extension apart (#419), and isHangulFiller, the invisible runes it reads as a
// space rather than dropping.
//
// Package textsafe, not textsafe_test: isHangulFiller is unexported, and the
// three are pinned in one place rune for rune, beside
// strip_internal_test.go's IgnorableBeyondFormat, the set RenderedName drops.
// internal/naming's numbering_test.go and confusable_internal_test.go drive the
// rules built on these renderings, one folder shape per row.
//
// Scenarios:
//  1. RenderedName drops what draws nothing and collapses whitespace — checks:
//     the returned string, over a carriage return, a tab, a no-break space, an
//     ideographic space, a doubled space, edge spaces, a zero-width space, both
//     kept zero-width joiners, a directional override, a byte order mark, a C0
//     control character, a name of nothing but such runes, the empty name, a
//     case difference that is kept, non-ASCII letters that are kept, and a
//     zero-width space standing where a space would be, which leaves the two
//     words joined rather than spaced; and the canonical-composition fold
//     (#406) — a decomposed letter composed, a zero-width joiner between a
//     letter and its combining mark still composed once dropped, a Kelvin sign
//     folded to K, while a Cyrillic homoglyph and a fullwidth digit, which only
//     a compatibility or confusables fold would merge, are kept as written; and
//     the ignorables beyond category Cf (#413) — a combining grapheme joiner
//     between a letter and its combining mark, after which the pair still
//     composes, and inside the number, a variation selector-16 and a
//     supplementary selector after the number, a Mongolian free variation
//     selector and a Khmer inherent vowel inside it, and a name of nothing but
//     such runes, all dropped, while the Hangul fillers, which draw as a blank,
//     are read as a space — inside the number, standing where a space would be
//     and beside one — and an ordinary combining mark with no precomposed form
//     is kept; and a prepended concatenation mark, category Cf but drawn, is
//     kept while an interlinear annotation anchor is dropped (#421)
//  2. RenderedFileName renders a file name's stem and extension apart —
//     checks: the returned string for a plain name, a tab and a space ending
//     the stem, which render away (#419), a doubled space inside it, a dot
//     inside the stem, and a name with no dot, nothing before it, or nothing
//     at all, which are rendered whole
//  3. isHangulFiller holds for the four Hangul fillers and nothing else —
//     checks: the returned bool for each filler, the code points either side
//     of each, the other ignorables, which are dropped rather than spaced, and
//     a space
//
// Out of scope: RenderedPath, which is RenderedName segment by segment and is
// driven through escape_internal_test.go's pair and fuzz tests; and which names
// a rule then withholds for rendering alike, which is internal/naming's.
package textsafe

import (
	"testing"
)

// TestRenderedName pins what RenderedName counts as the same on screen. See
// scenario 1 in the file header.
func TestRenderedName(t *testing.T) {
	t.Parallel()

	// Only the runes no other test function uses are declared here; the ones
	// shared across this package's internal tests are runes_internal_test.go's
	// package-level block.
	// runes_test.go's set lives in the external test package and cannot be
	// seen from here.
	const (
		// byteOrderMark is U+FEFF ZERO WIDTH NO-BREAK SPACE, the byte order
		// mark, category Cf.
		byteOrderMark = string(rune(0xFEFF))
		// fullwidthDigitZero is U+FF10, a compatibility variant of "0" that
		// NFKC would fold and NFC deliberately does not.
		fullwidthDigitZero = string(rune(0xFF10))
		// halfwidthHangulFiller is U+FFA0, hangulFiller's halfwidth form,
		// read as a space the same way.
		halfwidthHangulFiller = string(rune(0xFFA0))
		// khmerVowelInherentAq is U+17B4, a Khmer mark Unicode lists as
		// ignorable because it draws nothing.
		khmerVowelInherentAq = string(rune(0x17B4))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			// #421: DropsFromTitle keeps the mark, and so does this rendering,
			// since it draws and two names that differ by it look different.
			name: "an Arabic end of ayah before the number is kept",
			in:   "Season " + arabicEndOfAyah + "12",
			want: "Season " + arabicEndOfAyah + "12",
		},
		{
			name: "an interlinear annotation anchor inside the number is dropped",
			in:   "Season 1" + interlinearAnnotationAnchor + "2",
			want: "Season 12",
		},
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
			in:   "Season" + controlCarriageReturn + "01",
			want: "Season 01",
		},
		{
			name: "a tab in place of the space",
			in:   "Season" + controlTab + "01",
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
			in:   "Season 0" + formatZeroWidthSpace + "1",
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
			in:   "Season" + controlStartOfHeading + " 01",
			want: "Season 01",
		},
		{
			name: "nothing but runes that draw nothing",
			in:   formatZeroWidthSpace + zeroWidthJoiner + " " + controlTab + bidiOverride,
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
			in:   "Staffel 01 - Die Anf" + precomposedADiaeresis + "nge",
			want: "Staffel 01 - Die Anf" + precomposedADiaeresis + "nge",
		},
		{
			// Dropped rather than turned into a space: a zero-width space
			// draws nothing, so the two words either side of it render
			// touching, and that is a name that looks different from the
			// spaced one.
			name: "a zero-width space standing where a space would be",
			in:   "Season" + formatZeroWidthSpace + "01",
			want: "Season01",
		},
		{
			// The #406 case: a decomposed title draws exactly like the
			// precomposed one, so the two must render to the same string.
			name: "a decomposed letter is composed",
			in:   "Staffel 01 - Die Anfa" + combiningDiaeresis + "nge",
			want: "Staffel 01 - Die Anf" + precomposedADiaeresis + "nge",
		},
		{
			// Pins the order: a joiner between a letter and its combining
			// mark blocks composition, so normalising before the drop would
			// leave the pair decomposed once the joiner is gone.
			name: "a zero-width joiner between a letter and its combining mark",
			in:   "Staffel 01 - Die Anfa" + zeroWidthJoiner + combiningDiaeresis + "nge",
			want: "Staffel 01 - Die Anf" + precomposedADiaeresis + "nge",
		},
		{
			// A singleton canonical decomposition: folded by NFC itself, not
			// by anything stronger.
			name: "a Kelvin sign folds to a Latin K",
			in:   "Staffel 01 - " + kelvinSign + "ino",
			want: "Staffel 01 - Kino",
		},
		{
			// Canonical equivalence only: a homoglyph from another script is
			// a different letter, and folding it is a confusables table's
			// job, which this rule deliberately does not take on.
			name: "a Cyrillic homoglyph is kept",
			in:   "Season 01 - Der W" + cyrillicSmallA + "ld",
			want: "Season 01 - Der W" + cyrillicSmallA + "ld",
		},
		{
			// NFC, not NFKC: a fullwidth digit is a compatibility variant
			// that draws visibly wider, so it is not merged with "0".
			name: "a fullwidth digit is kept",
			in:   "Season " + fullwidthDigitZero + "1",
			want: "Season " + fullwidthDigitZero + "1",
		},
		{
			// The #413 case: a combining grapheme joiner is Mn, not Cf, so the
			// title rules keep it, and between the "a" and its diaeresis it
			// blocks composition. Dropped before NFC, the pair composes to the
			// same "ä" the precomposed spelling carries.
			name: "a combining grapheme joiner between a letter and its combining mark",
			in:   "Staffel 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge",
			want: "Staffel 01 - Die Anf" + precomposedADiaeresis + "nge",
		},
		{
			name: "a combining grapheme joiner inside the number",
			in:   "Season 0" + combiningGraphemeJoiner + "1",
			want: "Season 01",
		},
		{
			// A variation selector after a digit picks a presentation nothing
			// renders for a plain "1", so the name draws as "Season 01".
			name: "a variation selector-16 after the number",
			in:   "Season 01" + variationSelector16,
			want: "Season 01",
		},
		{
			// Outside the Basic Multilingual Plane: a rule written against
			// the U+FE0x block alone would keep this one.
			name: "a supplementary variation selector after the number",
			in:   "Season 01" + variationSelector17,
			want: "Season 01",
		},
		{
			name: "a Mongolian free variation selector inside the number",
			in:   "Season 0" + mongolianFreeVariationSelector1 + "1",
			want: "Season 01",
		},
		{
			// A letter by category, but drawn as a blank the width of a space,
			// so it is read as one rather than dropped: the digits either side
			// render apart.
			name: "a Hangul filler inside the number",
			in:   "Season 0" + hangulFiller + "1",
			want: "Season 0 1",
		},
		{
			// The spoof the filler is known for: standing in for a space, it
			// renders as the plain spelling and so must compare as it.
			name: "a Hangul filler standing where a space would be",
			in:   "Season 01 - Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge",
			want: "Season 01 - Die Anf" + precomposedADiaeresis + "nge",
		},
		{
			name: "a halfwidth Hangul filler beside a space collapses into it",
			in:   "Season" + halfwidthHangulFiller + " 01",
			want: "Season 01",
		},
		{
			// The title rules count a braille blank as drawing nothing
			// (#451), so the comparison has to as well, or two folders whose
			// titles come out identical are never compared as lookalikes.
			name: "a braille pattern blank standing where a space would be",
			in:   "Season 01 - Die" + braillePatternBlank + "Anf" + precomposedADiaeresis + "nge",
			want: "Season 01 - Die Anf" + precomposedADiaeresis + "nge",
		},
		{
			name: "a trailing braille pattern blank collapses away",
			in:   "Season 01" + braillePatternBlank,
			want: "Season 01",
		},
		{
			name: "a Khmer inherent vowel inside the number",
			in:   "Season 0" + khmerVowelInherentAq + "1",
			want: "Season 01",
		},
		{
			name: "nothing but ignorable runes beyond category Cf",
			in:   combiningGraphemeJoiner + variationSelector16 + variationSelector17 + hangulFiller,
			want: "",
		},
		{
			// The guard on the other side: an ordinary combining mark draws
			// something, so it is kept even where NFC has nothing to compose
			// it into — there is no precomposed "q" with a diaeresis. A drop
			// widened to every Mn rune would erase it.
			name: "an ordinary combining mark with no precomposed form is kept",
			in:   "Season 01 - q" + combiningDiaeresis,
			want: "Season 01 - q" + combiningDiaeresis,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: RenderedName's returned string.
			t.Parallel()

			if got := RenderedName(tc.in); got != tc.want {
				t.Errorf("RenderedName(%q) = %q, want %q — two folder names count as lookalikes "+
					"exactly when this agrees on them, so a rune it keeps that draws nothing lets a "+
					"spoofed folder win a season, and one it drops that draws something withholds "+
					"a season for nothing", tc.in, got, tc.want)
			}
		})
	}
}

// TestRenderedFileName pins how a file name's stem and extension are rendered
// apart. See scenario 2 in the file header.
func TestRenderedFileName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "a plain name", in: "01 - Der Wald.mp4", want: "01 - Der Wald.mp4"},
		{name: "a tab ending the stem", in: "01 - Der Wald\t.mp4", want: "01 - Der Wald.mp4"},
		{name: "a space ending the stem", in: "01 - Der Wald .mp4", want: "01 - Der Wald.mp4"},
		{name: "a doubled space inside the stem", in: "01 -  Der Wald.mp4", want: "01 - Der Wald.mp4"},
		{name: "only the last dot splits", in: "01 - Dr. No .mp4", want: "01 - Dr. No.mp4"},
		{name: "no dot at all", in: "01 - Der Wald ", want: "01 - Der Wald"},
		{name: "nothing before the dot", in: ".mp4 ", want: ".mp4"},
		{name: "the empty name", in: "", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: RenderedFileName's returned string.
			t.Parallel()

			if got := RenderedFileName(tc.in); got != tc.want {
				t.Errorf("RenderedFileName(%q) = %q, want %q — whitespace ending the stem must "+
					"render away, or a twin spelled with it sorts first and takes the episode slot",
					tc.in, got, tc.want)
			}
		})
	}
}

// TestIsHangulFiller pins which runes RenderedName reads as a space although
// Unicode calls them default-ignorable. See scenario 3 in the file header.
func TestIsHangulFiller(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		r    rune
		want bool
	}{
		{name: "U+115F HANGUL CHOSEONG FILLER", r: 0x115F, want: true},
		{name: "U+1160 HANGUL JUNGSEONG FILLER", r: 0x1160, want: true},
		{name: "U+3164 HANGUL FILLER", r: 0x3164, want: true},
		{name: "U+FFA0 HALFWIDTH HANGUL FILLER", r: 0xFFA0, want: true},
		// Neighbours: a real jamo either side of the conjoining fillers, the
		// Hangul compatibility letters beside the two standalone ones, and
		// the other ignorables, which RenderedName drops rather than spaces.
		{name: "U+115E, the jamo just below the choseong filler", r: 0x115E, want: false},
		{name: "U+1161 HANGUL JUNGSEONG A, just past the jungseong filler", r: 0x1161, want: false},
		{name: "U+3165 HANGUL LETTER SSANGNIEUN, just past the filler", r: 0x3165, want: false},
		{name: "U+FFA1 HALFWIDTH HANGUL LETTER KIYEOK", r: 0xFFA1, want: false},
		{name: "U+034F COMBINING GRAPHEME JOINER, ignorable but drawn as nothing", r: 0x034F, want: false},
		{name: "U+17B4 KHMER VOWEL INHERENT AQ, ignorable but drawn as nothing", r: 0x17B4, want: false},
		{name: "U+0020 SPACE", r: 0x0020, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: isHangulFiller's returned bool.
			t.Parallel()

			if got := isHangulFiller(tc.r); got != tc.want {
				t.Errorf("isHangulFiller(%U) = %t, want %t — a true reads the rune as a space in the "+
					"lookalike comparison, so a filler it misses is dropped and lets a spoofed space "+
					"go unnoticed, and a rune it wrongly catches splits a word in two",
					tc.r, got, tc.want)
			}
		})
	}
}
