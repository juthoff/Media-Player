// Tests for the unexported rules behind ReasonConfusableSeasonFolder (#399) and
// ReasonConfusableEpisode (#419): renderedName, which says what a folder or
// file name looks like on screen, ignorableBeyondFormat, the extra set of
// invisible runes it drops (#413), isHangulFiller, the part of that set it
// reads as a space instead, renderedFileName and renderedEpisodeName, its two
// renderings of an episode file name (#419, #423), and confusableCollision,
// which asks whether a season number's winning folder, or an episode slot's
// winning file, has a lookalike among the other names claiming it.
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
//     is kept
//  2. confusableCollision reports a lookalike of the winner and nothing else —
//     checks: the returned bool for a lookalike present, the winner's own name
//     alone or repeated, distinct and case-only names, a lookalike pair that
//     does not involve the winner, a composed and a decomposed spelling of one
//     title with either one winning, a spelling with a combining grapheme
//     joiner spliced before the mark and its precomposed twin with either one
//     winning (#413), a Hangul filler standing in for a space, a Cyrillic
//     homoglyph that is not counted, episode file names carrying their
//     extension — a decomposed, a grapheme-joiner and a tab twin and a tab or
//     space before the extension that collide under renderedFileName, though
//     not when the name is rendered whole (#419); one name under .mkv and
//     .mp4, under .m4v, under .MP4, padded to three digits, to two beside
//     none, and padded differently under another extension, all colliding
//     under renderedEpisodeName, the .mkv pair not under renderedFileName,
//     and a case difference in the title, a separator difference, a space
//     after the number or not, a Cyrillic homoglyph and "Dr. No" beside
//     "Dr. Who" that do not (#423); a trailing space after the extension
//     that only renderedFileName catches — and an empty and
//     a nil list, each asked of the list as given and reversed so that the
//     answer is shown not to depend on where in the list the lookalike sits
//  3. ignorableBeyondFormat holds for the Default_Ignorable_Code_Points that
//     are not category Cf and nothing else — checks: the returned bool for a
//     rune from every run of Other_Default_Ignorable_Code_Point and of
//     Variation_Selector, both edges of the runs that have two, and for
//     neighbours that must stay out: ordinary combining marks, the Cf runes
//     beside those runs that dropsFromTitle already owns, the runes just past
//     each run's end, a space and a letter
//  4. isHangulFiller holds for the four Hangul fillers and nothing else —
//     checks: the returned bool for each filler, the code points either side
//     of each, the other ignorables, which are dropped rather than spaced, and
//     a space
//  5. renderedFileName renders a file name's stem and extension apart —
//     checks: the returned string for a plain name, a tab and a space ending
//     the stem, which render away (#419), a doubled space inside it, a dot
//     inside the stem, and a name with no dot, nothing before it, or nothing
//     at all, which are rendered whole
//  6. renderedEpisodeName sets aside an episode file name's extension and
//     its number's padding (#423) — checks: the returned string for a plain
//     name, an upper-case and another extension, a three-digit padding, a
//     zero inside the number that is kept, a tab ending the stem, which
//     renders away, a dot in the title and a suffix too long to be an
//     extension, which are kept, and a trailing space after the extension,
//     which keeps the extension too
//
// Out of scope: which folder wins a season number (beatsClaim) and what is
// reported once a collision is found, both driven end to end in
// numbering_test.go's "two folders claiming one season number" — and, for an
// episode slot, its "files that render the same claiming one episode slot".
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
		// precomposedADiaeresis is U+00E4, the single-rune "ä" NFC produces.
		precomposedADiaeresis = string(rune(0x00E4))
		// combiningDiaeresis is U+0308, the mark a decomposed "ä" carries
		// after its plain "a" — the spelling a Mac writes over SMB (#406).
		combiningDiaeresis = string(rune(0x0308))
		// kelvinSign is U+212A, whose canonical decomposition is a plain
		// Latin K, so NFC itself folds it.
		kelvinSign = string(rune(0x212A))
		// cyrillicSmallA is U+0430, a homoglyph of Latin "a" with no
		// canonical decomposition: only a confusables fold would merge it.
		cyrillicSmallA = string(rune(0x0430))
		// fullwidthDigitZero is U+FF10, a compatibility variant of "0" that
		// NFKC would fold and NFC deliberately does not.
		fullwidthDigitZero = string(rune(0xFF10))
		// combiningGraphemeJoiner is U+034F, a Default_Ignorable_Code_Point of
		// category Mn rather than Cf: it draws nothing, and between a letter
		// and its combining mark it blocks canonical composition (#413).
		combiningGraphemeJoiner = string(rune(0x034F))
		// variationSelector16 is U+FE0F VARIATION SELECTOR-16, which picks an
		// emoji presentation for the rune before it and draws nothing itself.
		variationSelector16 = string(rune(0xFE0F))
		// variationSelector17 is U+E0100 VARIATION SELECTOR-17, the first of
		// the supplementary selectors, outside the Basic Multilingual Plane.
		variationSelector17 = string(rune(0xE0100))
		// mongolianFreeVariationSelector1 is U+180B, a variation selector
		// outside both the U+FE0x block and the supplementary range.
		mongolianFreeVariationSelector1 = string(rune(0x180B))
		// hangulFiller is U+3164, a letter (Lo) that renders as blank space
		// without being whitespace by unicode.IsSpace.
		hangulFiller = string(rune(0x3164))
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

// TestConfusableCollision pins which collisions withhold a season number or an
// episode slot. See scenario 2 in the file header.
func TestConfusableCollision(t *testing.T) {
	t.Parallel()

	const (
		carriageReturn = string(rune(0x000D))
		// tab is U+0009, which sorts below a space and draws as one.
		tab            = string(rune(0x0009))
		zeroWidthSpace = string(rune(0x200B))
		// precomposedADiaeresis is U+00E4, the single-rune "ä".
		precomposedADiaeresis = string(rune(0x00E4))
		// combiningDiaeresis is U+0308, which follows a plain "a" in the
		// decomposed spelling of "ä" (#406).
		combiningDiaeresis = string(rune(0x0308))
		// cyrillicSmallA is U+0430, a homoglyph of Latin "a" that NFC keeps.
		cyrillicSmallA = string(rune(0x0430))
		// combiningGraphemeJoiner is U+034F, which draws nothing and, spliced
		// between a letter and its mark, blocks composition (#413).
		combiningGraphemeJoiner = string(rune(0x034F))
		// hangulFiller is U+3164, which most fonts draw as a blank the width
		// of a space.
		hangulFiller = string(rune(0x3164))
	)

	tests := []struct {
		name   string
		winner string
		names  []string
		// render is what confusableCollision compares by; nil means
		// renderedName, the season-folder rendering.
		render func(string) string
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
			// Canonically equivalent spellings of one title (#406), with
			// the composed spelling holding the number.
			name:   "a composed winner beside its decomposed twin",
			winner: "Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
				"Season 01 - Die Anfa" + combiningDiaeresis + "nge",
			},
			want: true,
		},
		{
			// The decomposed spelling sorts first, so in practice it is the
			// one beatsClaim hands the number to.
			name:   "a decomposed winner beside its composed twin",
			winner: "Season 01 - Die Anfa" + combiningDiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anfa" + combiningDiaeresis + "nge",
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			},
			want: true,
		},
		{
			// The #413 case: the joiner spliced in sorts below "ä" just as the
			// bare "a" does, so this is the spelling beatsClaim hands the
			// number to — and it draws exactly like its precomposed twin.
			name:   "a winner with a combining grapheme joiner beside its precomposed twin",
			winner: "Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge",
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			},
			want: true,
		},
		{
			name:   "a precomposed winner beside its twin carrying a combining grapheme joiner",
			winner: "Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			names: []string{
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
				"Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge",
			},
			want: true,
		},
		{
			// A Hangul filler where the space should be draws as that space,
			// so the two are one folder to the household looking at the share.
			name:   "a winner with a Hangul filler for a space beside the plain spelling",
			winner: "Season 01 - Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge",
			names: []string{
				"Season 01 - Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge",
				"Season 01 - Die Anf" + precomposedADiaeresis + "nge",
			},
			want: true,
		},
		{
			// Not canonically equivalent, so not counted: the rule folds
			// encodings of one letter, not letters that look alike.
			name:   "a winner beside its Cyrillic homoglyph twin",
			winner: "Season 01 - Der Wald",
			names:  []string{"Season 01 - Der Wald", "Season 01 - Der W" + cyrillicSmallA + "ld"},
			want:   false,
		},
		{
			// The same rule asked of the file names claiming one episode slot
			// (#419): a file name carries its extension, and the twin is still
			// the decomposed spelling that sorts first.
			name:   "an episode file name beside its decomposed twin",
			winner: "01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
			names: []string{
				"01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
				"01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			},
			render: renderedFileName,
			want:   true,
		},
		{
			name:   "an episode file name carrying a combining grapheme joiner beside its precomposed twin",
			winner: "01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge.mp4",
			names: []string{
				"01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge.mp4",
				"01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			},
			render: renderedFileName,
			want:   true,
		},
		{
			name:   "an episode file name with a tab for a space beside the plain spelling",
			winner: "01 - Der" + tab + "Wald.mp4",
			names:  []string{"01 - Der" + tab + "Wald.mp4", "01 - Der Wald.mp4"},
			render: renderedFileName,
			want:   true,
		},
		{
			// Whitespace ending the stem sorts below the dot, so this twin
			// wins by bytes, and its episode title is the same "Der Wald".
			name:   "an episode file name with a tab before the extension beside the plain spelling",
			winner: "01 - Der Wald" + tab + ".mp4",
			names:  []string{"01 - Der Wald" + tab + ".mp4", "01 - Der Wald.mp4"},
			render: renderedFileName,
			want:   true,
		},
		{
			name:   "an episode file name with a space before the extension beside the plain spelling",
			winner: "01 - Der Wald .mp4",
			names:  []string{"01 - Der Wald .mp4", "01 - Der Wald.mp4"},
			render: renderedFileName,
			want:   true,
		},
		{
			// Rendered whole, the space before the dot survives, which is the
			// gap renderedFileName closes.
			name:   "a space before the extension rendered as a folder name",
			winner: "01 - Der Wald .mp4",
			names:  []string{"01 - Der Wald .mp4", "01 - Der Wald.mp4"},
			want:   false,
		},
		{
			// The #423 case. The app shows neither file's extension, and nor
			// does a default Finder or Explorer view, so the .mkv twin that
			// sorts first ("k" below "p") would take the slot under the very
			// title the household expects.
			name:   "one episode name under two extensions",
			winner: "01 - Der Wald.mkv",
			names:  []string{"01 - Der Wald.mkv", "01 - Der Wald.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// The same pair under the whole-file-name rendering, which keeps the
			// extension: this is why resolve asks renderedEpisodeName as well.
			name:   "one episode name under two extensions rendered as a file name",
			winner: "01 - Der Wald.mkv",
			names:  []string{"01 - Der Wald.mkv", "01 - Der Wald.mp4"},
			render: renderedFileName,
			want:   false,
		},
		{
			// "m4v" sorts below "mp4", so the twin wins by bytes.
			name:   "an episode file name under .m4v beside the same name under .mp4",
			winner: "02 - Lügen.m4v",
			names:  []string{"02 - Lügen.m4v", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// An upper-case extension sorts below a lower-case one, and a
			// case-insensitive share is the only place the two cannot coexist.
			name:   "an episode file name under .MP4 beside the same name under .mp4",
			winner: "02 - Lügen.MP4",
			names:  []string{"02 - Lügen.MP4", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// A zero sorts below every other digit, so the more heavily padded
			// spelling of one number wins by bytes.
			name:   "an episode number padded to three digits beside two",
			winner: "002 - Lügen.mp4",
			names:  []string{"002 - Lügen.mp4", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			name:   "an episode number padded to two digits beside none",
			winner: "02 - Lügen.mp4",
			names:  []string{"02 - Lügen.mp4", "2 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// Both differences at once still render as one "2 - Lügen".
			name:   "an episode number padded differently under another extension",
			winner: "002 - Lügen.mkv",
			names:  []string{"002 - Lügen.mkv", "02 - Lügen.mp4"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			// Case inside the title is on screen, unlike the extension's.
			name:   "an episode title differing only in case",
			winner: "01 - Der Wald.mp4",
			names:  []string{"01 - Der Wald.mp4", "01 - der wald.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// The separator is on screen: the padding is trimmed, not the space
			// after the number, so "1- " and "1 - " stay apart.
			name:   "an episode file name differing only in its separator",
			winner: "01- Der Wald.mp4",
			names:  []string{"01- Der Wald.mp4", "01 - Der Wald.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			name:   "an episode file name with and without a space after the number",
			winner: "01 X.mp4",
			names:  []string{"01 X.mp4", "01X.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			name:   "an episode file name beside its Cyrillic homoglyph twin",
			winner: "01 - Der Wald.mp4",
			names:  []string{"01 - Der Wald.mp4", "01 - Der W" + cyrillicSmallA + "ld.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// stripExtension refuses a suffix with a space in it, so neither
			// name is cut at its dot. Cut at the last dot instead, both would
			// render "1 - Dr" and two different episodes would collide.
			name:   "a title with a dot in it beside another sharing its first word",
			winner: "01 - Dr. No",
			names:  []string{"01 - Dr. No", "01 - Dr. Who"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// The trailing-space twin is the one renderedEpisodeName misses:
			// stripExtension keeps "mp4 " because of its space, so the stem is
			// compared with ".mp4" still on it. renderedFileName catches it,
			// which is why resolve asks both.
			name:   "a trailing space after the extension under the episode rendering",
			winner: "01 - Pilot.mp4",
			names:  []string{"01 - Pilot.mp4", "01 - Pilot.mp4 "},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			name:   "a trailing space after the extension under the file-name rendering",
			winner: "01 - Pilot.mp4",
			names:  []string{"01 - Pilot.mp4", "01 - Pilot.mp4 "},
			render: renderedFileName,
			want:   true,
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

			render := tc.render
			if render == nil {
				render = renderedName
			}

			for _, names := range [][]string{tc.names, reversed} {
				if got := confusableCollision(tc.winner, names, render); got != tc.want {
					t.Errorf("confusableCollision(%q, %q) = %t, want %t — a true withholds the "+
						"whole season number or episode slot and reports every claimant, so a wrong "+
						"answer either hides a real season or episode or indexes one a lookalike may have won",
						tc.winner, names, got, tc.want)
				}
			}
		})
	}
}

// TestRenderedFileName pins how a file name's stem and extension are rendered
// apart. See scenario 5 in the file header.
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
			// Attributes checked: renderedFileName's returned string.
			t.Parallel()

			if got := renderedFileName(tc.in); got != tc.want {
				t.Errorf("renderedFileName(%q) = %q, want %q — whitespace ending the stem must "+
					"render away, or a twin spelled with it sorts first and takes the episode slot",
					tc.in, got, tc.want)
			}
		})
	}
}

// TestRenderedEpisodeName pins what of an episode file name is compared once
// its extension and its number's padding are set aside (#423). See scenario 6
// in the file header.
func TestRenderedEpisodeName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "a plain name", in: "01 - Der Wald.mp4", want: "1 - Der Wald"},
		{name: "an upper-case extension", in: "01 - Der Wald.MP4", want: "1 - Der Wald"},
		{name: "another extension", in: "01 - Der Wald.m4v", want: "1 - Der Wald"},
		{name: "a number padded to three digits", in: "002 - X.mp4", want: "2 - X"},
		// Only the leading zeros go: a zero inside the number is part of it.
		{name: "a zero inside the number", in: "10 - X.mp4", want: "10 - X"},
		{name: "a tab ending the stem", in: "01 - X\t.mp4", want: "1 - X"},
		// stripExtension refuses a suffix with a space in it, so the dot in
		// the title does not cut it short.
		{name: "a dot inside the title", in: "01 - Dr. No", want: "1 - Dr. No"},
		// A suffix longer than any extension stripExtension accepts is kept.
		{name: "a suffix too long to be an extension", in: "01 - X.backup", want: "1 - X.backup"},
		// The gap renderedFileName covers: the space keeps "mp4 " from being
		// read as an extension, so it stays in the rendered name, trimmed.
		{name: "a trailing space after the extension", in: "01 - X.mp4 ", want: "1 - X.mp4"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: renderedEpisodeName's returned string.
			t.Parallel()

			if got := renderedEpisodeName(tc.in); got != tc.want {
				t.Errorf("renderedEpisodeName(%q) = %q, want %q — an extension or padding left in "+
					"lets a twin the app shows identically take the episode slot, and a title cut "+
					"short makes two different episodes collide",
					tc.in, got, tc.want)
			}
		})
	}
}

// TestIgnorableBeyondFormat pins which runes renderedName drops on top of the
// title rules' own set. See scenario 3 in the file header.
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
		// something; the Cf runes beside these runs are dropsFromTitle's, and
		// counting them here too would blur which predicate owns them.
		{name: "U+0308 COMBINING DIAERESIS, an ordinary mark", r: 0x0308, want: false},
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
			// Attributes checked: ignorableBeyondFormat's returned bool.
			t.Parallel()

			if got := ignorableBeyondFormat(tc.r); got != tc.want {
				t.Errorf("ignorableBeyondFormat(%U) = %t, want %t — a true drops the rune from the "+
					"lookalike comparison, so an invisible rune it misses lets a spoofed season "+
					"folder win, and a visible one it catches withholds a season for nothing",
					tc.r, got, tc.want)
			}
		})
	}
}

// TestIsHangulFiller pins which runes renderedName reads as a space although
// Unicode calls them default-ignorable. See scenario 4 in the file header.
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
		// the other ignorables, which renderedName drops rather than spaces.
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
