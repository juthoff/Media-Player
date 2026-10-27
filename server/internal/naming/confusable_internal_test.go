// Tests for the unexported rules behind ReasonConfusableSeasonFolder (#399) and
// ReasonConfusableEpisode (#419): renderedName, which says what a folder or
// file name looks like on screen, ignorableBeyondFormat, the extra set of
// invisible runes it drops (#413), isHangulFiller, the part of that set it
// reads as a space instead, renderedFileName and renderedEpisodeName, its two
// renderings of an episode file name (#419, #423), seasonFile's three views of
// a slot's claimant that resolve compares by (#429), drawsNothing and
// isVariationSelector, the title rules' reading of that same set (#420),
// isBlankGlyph, the glyphs drawsNothing adds to it that Unicode does not call
// invisible (#451), confusableCollision,
// which asks whether a season number's winning folder, or an episode slot's
// winning file, has a lookalike among the other names claiming it, and
// scriptTwins and scriptTwinCollision, which ask the same of an episode slot's
// winning title for a claimant differing from it only by letters of another
// script, and mixedScripts, which asks whether that winning title spells its
// letters in more than one script itself (#439) — and claimSeasonFolders, which
// puts those two script questions to a season number's titled winner (#502).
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
//     is kept; and a prepended concatenation mark, category Cf but drawn, is
//     kept while an interlinear annotation anchor is dropped (#421)
//  2. confusableCollision reports a lookalike of the winner and nothing else —
//     checks: the returned bool for a lookalike present, the winner's own name
//     alone or repeated, distinct and case-only names, a lookalike pair that
//     does not involve the winner, a composed and a decomposed spelling of one
//     title with either one winning, a spelling with a combining grapheme
//     joiner spliced before the mark and its precomposed twin with either one
//     winning (#413), a Hangul filler standing in for a space, a Cyrillic
//     homoglyph that is not counted here (claimSeasonFolders' script check
//     catches it instead, scenario 15), episode file names carrying their
//     extension — a decomposed, a grapheme-joiner and a tab twin and a tab or
//     space before the extension that collide under renderedFileName, though
//     not when the name is rendered whole (#419); one name under .mkv and
//     .mp4, under .m4v, under .MP4, padded to three digits, to two beside
//     none, and padded differently under another extension, all colliding
//     under renderedEpisodeName, the .mkv pair not under renderedFileName,
//     and a case difference in the title, a separator difference, a space
//     after the number or not, a Cyrillic homoglyph and "Dr. No" beside
//     "Dr. Who" that do not (#423) — the separator pair and the space after
//     the number being left to shownInApp (#429); a trailing space after the
//     extension that only renderedFileName catches, and a thin-space twin
//     titled differently that only renderedEpisodeName catches (#429); a
//     folder carrying an Arabic end of ayah beside the bare number, which does
//     not collide, and one carrying an interlinear annotation anchor, which
//     does (#421) — and
//     an empty and a nil list, each asked of the list as given and reversed so
//     that the answer is shown not to depend on where in the list the
//     lookalike sits
//  3. ignorableBeyondFormat holds for the Default_Ignorable_Code_Points that
//     are not category Cf and nothing else — checks: the returned bool for a
//     rune from every run of Other_Default_Ignorable_Code_Point and of
//     Variation_Selector, both edges of the runs that have two, and for
//     neighbours that must stay out: ordinary combining marks, the Cf runes
//     beside those runs that dropsFromTitle already owns, a prepended
//     concatenation mark, which is Cf but draws (#421), the runes just past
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
//  7. confusableCollision under seasonFile.shownInApp folds the claimants of
//     one slot the app shows under one title (#429) — checks: the returned
//     bool, with the first file the winner, for the list as given and
//     reversed, over a trailing dot or hyphen and a leading hyphen at the
//     title's edges, a dot, an en dash, an unspaced hyphen and no separator
//     at all after the number, an underscored and a dotted title, one title
//     under two extensions — the same title bytes, which pins that the
//     winner is set aside by the whole seasonFile and not by its title — a
//     decomposed title and two titleless names, all colliding; and the same
//     file twice, a case difference, a Cyrillic homoglyph, "Dr. No" beside
//     "Dr. Who", punctuation inside the title, a trailing space after the
//     extension and a thin-space twin titled differently, which do not
//  8. seasonFile's three views render one file — checks: the strings
//     shownOnShare, shownWithoutExtension and shownInApp return for a padded
//     name with a space ending the stem, a trailing dot with an unspaced
//     separator, and a decomposed title
//  9. ClaimSeriesFolders withholds every series folder that renders like
//     another and reports each file below it (#414) — checks: the exact
//     withheld set, and the exact unmatched rows — each Path the folder
//     joined back on unescaped, each Reason ReasonConfusableSeriesFolder, each
//     Collision naming the folder as Claimant and the byte-smallest name of
//     its rendering class as Group (#458), in byte-sorted order across
//     folders — for a composed folder beside its
//     decomposed (NFC/NFD) twin, a combining grapheme joiner before the
//     diaeresis, a variation selector-16 appended, a Mongolian free
//     variation selector, a Hangul filler for the space, a tab for the space,
//     a trailing space and a zero-width space, a three-way group beside an
//     unrelated folder that stays out, two rendering classes in one root,
//     each its own Group, and a twin with no files below it,
//     which is still withheld but adds no row; and nothing withheld or
//     reported for a case-only difference, a Cyrillic homoglyph, a lone name
//     spliced from two scripts and a whole name spelled in Cyrillic beside
//     its Latin twin (series folders take no script rule, #503), fullwidth
//     letters, a single folder, an empty and a nil map — the withheld map
//     itself nil whenever nothing collides and non-nil whenever something
//     does, so the scanner can hand it on without allocating one per root
//     (#444)
//  10. drawsNothing holds for whitespace, the two kept joiners, the
//     ignorables beyond category Cf and the blank glyphs (#451), and
//     isVariationSelector for the variation selectors alone (#420) — checks:
//     both returned bools for each of drawsNothing's four clauses, the braille
//     blank and the null notehead included, a selector from each of the three
//     Variation_Selector blocks with both edges of the supplementary one, and
//     neighbours that must stay out: the Cf rune between the Mongolian
//     selectors, the rune past U+FE0F, the reserved ignorable past the
//     supplementary selectors (which draws nothing but selects nothing), a
//     zero-width space, the braille pattern past the blank, the notehead
//     below the null one, the Khitan filler, a heart and a letter
//  11. scriptTwins holds for two rendered titles of one rune count that differ
//     only where both runes are letters of different scripts (#439) — checks:
//     the returned bool, asked both ways round, for the issue's Cyrillic "e",
//     a Greek omicron, a title wholly in Cyrillic, a Cyrillic letter that does
//     not even look like the Latin one, and a Cyrillic letter beside a Han
//     ideograph, all twins; and identical titles, another rune count, a
//     diaeresis within one script, a case difference, a digit for a letter,
//     punctuation at the differing position, a cross-script difference beside
//     a same-script one and two empty titles, which are not
//  12. scriptTwinCollision reports a claimant that is a script twin of the
//     slot's winner (#439) — checks: the returned bool, with the first file
//     the winner, for the issue's pair, a twin beside a third plainly
//     different claimant, the Cyrillic spelling as the winner; and nothing for
//     a twin pair behind a plain winner, the same file twice, one title under
//     two extensions and a same-script difference
//  13. mixedScripts holds for a rendered title whose letters come from more
//     than one script outside UTS #39's recommended combinations (#439) —
//     checks: the returned bool for the issue's title, a Cyrillic letter under
//     a combining acute among Latin ones, a Cyrillic dotted i beside a Latin
//     capital I, a Greek omicron among Latin letters and a Cyrillic word
//     beside a Han ideograph, all mixed; and a title wholly in Latin, wholly in
//     Cyrillic, Japanese kana and ideographs with a Latin acronym, Han and
//     Hangul with Latin, digits and punctuation only and an empty title,
//     which are not
//  14. isBlankGlyph holds for the braille pattern blank and the musical null
//     notehead and nothing else (#451) — checks: the returned bool for each,
//     the code points either side of each, the Khitan small script filler,
//     which is left out on purpose, a Hangul filler, a space and a letter;
//     and, for each rune it holds for, that ignorableBeyondFormat,
//     unicode.IsSpace and the category Cf test all refuse it, so the clause
//     names something no other clause of drawsNothing does
//  15. claimSeasonFolders withholds a season number whose titled winner has a
//     rival claimant titled as its script twin, or whose own title mixes
//     scripts beyond UTS #39's combinations (#502) — checks: seasonClaim
//     .confusable for season 1, true for two titles differing only by a
//     Cyrillic homoglyph, for "Cap" in a Season folder beside a Cyrillic
//     "Сар" in a Staffel folder, for the Cyrillic "Сар" winning on bytes in a
//     Season folder beside "Cap" in a Staffel one, and for a mixed
//     Latin-Cyrillic winning title beside another title; false for a lone
//     Cyrillic-titled folder, an untitled winner beside a Cyrillic-titled
//     folder, a Japanese-titled winner beside a different Latin title, a
//     single-script winner beside a loser whose own title mixes scripts, and a
//     winner beside two losers that are script twins only of each other
//
// Out of scope: which folder wins a season number (beatsClaim) and what is
// reported once a collision is found, both driven end to end in
// numbering_test.go's "two folders claiming one season number" — and, for an
// episode slot, its "files that render the same claiming one episode slot".
// What the scanner does with ClaimSeriesFolders' answer — no series rows, the
// Indexed reason for a file already playing — is scanner/series_internal_test.go's.
package naming

import (
	"maps"
	"slices"
	"testing"
	"unicode"
)

// Runes several tests in this package build their cases from, named so that an
// editor cannot normalise a pasted literal into its twin and erase the very
// difference a case is about. naming_test.go's set lives in the external test
// package and cannot be seen from here.
const (
	// precomposedADiaeresis is U+00E4, the single-rune "ä" NFC produces.
	precomposedADiaeresis = string(rune(0x00E4))
	// combiningDiaeresis is U+0308, the mark a decomposed "ä" carries after
	// its plain "a" — the spelling a Mac writes over SMB (#406).
	combiningDiaeresis = string(rune(0x0308))
	// cyrillicSmallA is U+0430, a homoglyph of Latin "a" with no canonical
	// decomposition: NFC keeps it, so only a confusables fold or the script
	// check scoped to one episode slot (#439) or one season number's folder
	// titles (#502) tells it apart.
	cyrillicSmallA = string(rune(0x0430))
	// enDash is U+2013 EN DASH, one of the separators trimmed off a title's
	// edges, named so it cannot be mistaken for a hyphen (#429).
	enDash = string(rune(0x2013))
	// thinSpace is U+2009 THIN SPACE: whitespace to strings.Fields and so to
	// renderedName, but not the ASCII space normalizeSeparators looks for
	// before it leaves a title's dots alone (#429).
	thinSpace = string(rune(0x2009))
)

// TestRenderedName pins what renderedName counts as the same on screen. See
// scenario 1 in the file header.
func TestRenderedName(t *testing.T) {
	t.Parallel()

	// In-package constants for an in-package file: naming_test.go's set lives
	// in the external test package and cannot be seen from here. The runes
	// shared across this package's tests are the file-level block above.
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
		// kelvinSign is U+212A, whose canonical decomposition is a plain
		// Latin K, so NFC itself folds it.
		kelvinSign = string(rune(0x212A))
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
		// braillePatternBlank is U+2800, a symbol (So) whose glyph is the
		// empty braille cell, read as a space like the fillers (#451).
		braillePatternBlank = string(rune(0x2800))
		// khmerVowelInherentAq is U+17B4, a Khmer mark Unicode lists as
		// ignorable because it draws nothing.
		khmerVowelInherentAq = string(rune(0x17B4))
		// arabicEndOfAyah is U+06DD, a Prepended_Concatenation_Mark: category
		// Cf, yet it draws the ornament a verse number sits inside (#421).
		arabicEndOfAyah = string(rune(0x06DD))
		// interlinearAnnotationAnchor is U+FFF9, category Cf and drawing
		// nothing, so it is dropped beside the marks that are kept (#421).
		interlinearAnnotationAnchor = string(rune(0xFFF9))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			// #421: dropsFromTitle keeps the mark, and so does this rendering,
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
			in:   "Staffel 01 - Die Anf" + precomposedADiaeresis + "nge",
			want: "Staffel 01 - Die Anf" + precomposedADiaeresis + "nge",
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
		// combiningGraphemeJoiner is U+034F, which draws nothing and, spliced
		// between a letter and its mark, blocks composition (#413).
		combiningGraphemeJoiner = string(rune(0x034F))
		// hangulFiller is U+3164, which most fonts draw as a blank the width
		// of a space.
		hangulFiller = string(rune(0x3164))
		// arabicEndOfAyah is U+06DD, a category Cf mark that draws (#421).
		arabicEndOfAyah = string(rune(0x06DD))
		// interlinearAnnotationAnchor is U+FFF9, category Cf and drawing
		// nothing (#421).
		interlinearAnnotationAnchor = string(rune(0xFFF9))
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
			// Not canonically equivalent, so not counted here: the rule folds
			// encodings of one letter, not letters that look alike. Two
			// season folders like these are caught by claimSeasonFolders'
			// script check on their titles instead (#502), see
			// TestClaimSeasonFoldersScriptChecks.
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
			// renderedEpisodeName keeps the separator: the padding is trimmed,
			// not the space after the number, so "1- " and "1 - " stay apart
			// here. The app never shows that separator, and shownInApp, which
			// compares the title it is trimmed from, folds the pair instead —
			// see TestConfusableCollisionOnTitles (#429).
			name:   "an episode file name differing only in its separator",
			winner: "01- Der Wald.mp4",
			names:  []string{"01- Der Wald.mp4", "01 - Der Wald.mp4"},
			render: renderedEpisodeName,
			want:   false,
		},
		{
			// The same split one rune smaller: renderedEpisodeName keeps the
			// space after the number, while shownInApp sees one title "X" for
			// both and folds them (#429).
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
			// The pair that keeps renderedEpisodeName in resolve beside the title
			// comparison: the thin space leaves the .mkv name with no ASCII space,
			// so normalizeSeparators reads its dot as a space and titles it
			// "Der Wald Teil", while the .mp4 keeps "Der Wald.Teil". With the
			// extension hidden both draw as "01 - Der Wald.Teil", which only this
			// rendering sees (#429).
			name:   "a thin-space twin whose title is read differently under another extension",
			winner: "01 - Der Wald.Teil.mp4",
			names:  []string{"01 - Der Wald.Teil.mp4", "01 - Der" + thinSpace + "Wald.Teil.mkv"},
			render: renderedEpisodeName,
			want:   true,
		},
		{
			name:   "a trailing space after the extension under the file-name rendering",
			winner: "01 - Pilot.mp4",
			names:  []string{"01 - Pilot.mp4", "01 - Pilot.mp4 "},
			render: renderedFileName,
			want:   true,
		},
		{
			// #421: the mark draws an ornament around the number, so the two
			// folders look different and neither is withheld for the other.
			name:   "a winner with an Arabic end of ayah beside the bare number",
			winner: "Season " + arabicEndOfAyah + "12",
			names:  []string{"Season " + arabicEndOfAyah + "12", "Season 12"},
			want:   false,
		},
		{
			// The guard on the row above: an anchor draws nothing, so the two
			// render alike and the number is withheld.
			name:   "a winner with an interlinear annotation anchor beside the bare number",
			winner: "Season 1" + interlinearAnnotationAnchor + "2",
			names:  []string{"Season 1" + interlinearAnnotationAnchor + "2", "Season 12"},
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

// seasonFilesFor builds one seasonFile per name, placed under a fixed
// "Serie/Season 01/" path, reading the number and title off each name through
// writtenNumber — the reading groupBySeason uses (#407) — so that a row's title
// is exactly the one ParseSeries would compare. Every name must yield a number;
// one that does not fails the test, since groupBySeason would have reported it
// rather than let it claim a slot.
func seasonFilesFor(t *testing.T, names ...string) []seasonFile {
	t.Helper()

	files := make([]seasonFile, 0, len(names))
	for _, name := range names {
		written, title, reason, ok := writtenNumber(name)
		if !ok {
			t.Fatalf("writtenNumber(%q) refused the name (%s); a row's names "+
				"must each claim an episode slot", name, reason)
		}

		files = append(files, seasonFile{
			path:    "Serie/Season 01/" + name,
			name:    name,
			written: written,
			title:   title,
		})
	}

	return files
}

// TestConfusableCollisionOnTitles pins which claimants of one episode slot the
// title comparison resolve asks through seasonFile.shownInApp folds together
// (#429). See scenario 7 in the file header.
func TestConfusableCollisionOnTitles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files []string
		want  bool
	}{
		{
			// A trailing dot is trimmed off the title, so both are "Lügen".
			name:  "a trailing dot ending the title",
			files: []string{"02 - Lügen..mp4", "02 - Lügen.mp4"},
			want:  true,
		},
		{
			name:  "a trailing hyphen ending the title",
			files: []string{"02 - Lügen-.mp4", "02 - Lügen.mp4"},
			want:  true,
		},
		{
			name:  "a hyphen opening the title",
			files: []string{"02 - -Lügen.mp4", "02 - Lügen.mp4"},
			want:  true,
		},
		{
			name:  "a dot separator beside a hyphen separator",
			files: []string{"01. Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			name:  "an en dash separator beside a hyphen separator",
			files: []string{"01 " + enDash + " Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			// The pair renderedEpisodeName keeps apart; see
			// TestConfusableCollision.
			name:  "a separator with and without a space before it",
			files: []string{"01- Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			name:  "a title with and without a space after the number",
			files: []string{"01X.mp4", "01 X.mp4"},
			want:  true,
		},
		{
			// An underscored name with no space in it has its underscores read
			// as spaces, so the title is "Der Wald".
			name:  "an underscored title beside a spaced one",
			files: []string{"01_Der_Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			// A title with no space after the trim has its dots read as spaces.
			name:  "a dotted title beside a spaced one",
			files: []string{"01 - Der.Wald.mp4", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			// The pitfall the exclude-by-value rule exists for: the two titles
			// are the very same bytes, and setting the winner aside by its title
			// rather than by the whole seasonFile would skip its twin.
			name:  "one title under two extensions",
			files: []string{"01 - Der Wald.mkv", "01 - Der Wald.mp4"},
			want:  true,
		},
		{
			name: "a decomposed title beside its precomposed spelling",
			files: []string{
				"01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
				"01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			},
			want: true,
		},
		{
			// Neither file has a title, so the app shows both as an untitled
			// episode 2.
			name:  "two titleless names",
			files: []string{"02.mp4", "002.mkv"},
			want:  true,
		},
		{
			// One file handed in twice is one claimant, not a lookalike of
			// itself.
			name:  "the same file twice",
			files: []string{"01 - Der Wald.mp4", "01 - Der Wald.mp4"},
			want:  false,
		},
		{
			// Case is drawn in the app, so it stays apart.
			name:  "titles differing only in case",
			files: []string{"01 - Der Wald.mp4", "01 - der wald.mp4"},
			want:  false,
		},
		{
			// Rendering does not fold scripts, so this view keeps the pair
			// apart; it is scriptTwinCollision's to catch (#439).
			name:  "a Cyrillic homoglyph in the title",
			files: []string{"01 - Der Wald.mp4", "01 - Der W" + cyrillicSmallA + "ld.mp4"},
			want:  false,
		},
		{
			// stripExtension refuses a suffix with a space in it, so the
			// titles are "Dr. No" and "Dr. Who", not one "Dr".
			name:  "two titles sharing a dotted first word",
			files: []string{"01 - Dr. No.mp4", "01 - Dr. Who.mp4"},
			want:  false,
		},
		{
			// Only the edges are trimmed; a hyphen inside the title is drawn.
			name:  "punctuation inside the title",
			files: []string{"01 - Der-Wald.mp4", "01 - Der Wald.mp4"},
			want:  false,
		},
		{
			// "mp4 " is not read as an extension, so the twin is titled
			// "Pilot mp4": only shownOnShare catches this pair.
			name:  "a trailing space after the extension",
			files: []string{"01 - Pilot.mp4", "01 - Pilot.mp4 "},
			want:  false,
		},
		{
			// The titles are "Der Wald.Teil" and "Der Wald Teil": only
			// shownWithoutExtension catches this pair, which is why resolve
			// still asks it.
			name:  "a thin-space twin whose title is read differently",
			files: []string{"01 - Der Wald.Teil.mp4", "01 - Der" + thinSpace + "Wald.Teil.mkv"},
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: confusableCollision's returned bool under
			// seasonFile.shownInApp, with the first file as the winner, for
			// the files as given and reversed.
			t.Parallel()

			files := seasonFilesFor(t, tc.files...)
			reversed := slices.Clone(files)
			slices.Reverse(reversed)

			// resolve always names files[0] the winner, so reversing the list
			// hands the slot to the other claimant: rendering the same is
			// symmetric, and the verdict must not depend on which of the two
			// sorted first.
			for _, claimants := range [][]seasonFile{files, reversed} {
				if got := confusableCollision(claimants[0], claimants, seasonFile.shownInApp); got != tc.want {
					t.Errorf("confusableCollision(%q, %q, shownInApp) = %t, want %t — a true withholds "+
						"the episode slot and reports every claimant, so a wrong answer either hides a "+
						"real episode or indexes one a twin the app shows under the same title may have won",
						claimants[0].name, tc.files, got, tc.want)
				}
			}
		})
	}
}

// TestSeasonFileViews pins what each of the three views resolve compares a
// slot's claimants by — the share, the share hiding extensions, and the app —
// renders one file as, so that each view is shown to set aside exactly its own
// part of the name. See scenario 8 in the file header.
func TestSeasonFileViews(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		file                 string
		wantOnShare          string
		wantWithoutExtension string
		wantInApp            string
	}{
		{
			// Each view sets aside one more thing: the space ending the stem,
			// then the extension and the padding, then the number and its separator.
			name:                 "a padded name with a space ending the stem",
			file:                 "002 - Der Wald .mkv",
			wantOnShare:          "002 - Der Wald.mkv",
			wantWithoutExtension: "2 - Der Wald",
			wantInApp:            "Der Wald",
		},
		{
			// The punctuation at the title's edge survives every view but the
			// app's.
			name:                 "a trailing dot and an unspaced separator",
			file:                 "01- Lügen..mp4",
			wantOnShare:          "01- Lügen..mp4",
			wantWithoutExtension: "1- Lügen.",
			wantInApp:            "Lügen",
		},
		{
			// Every view composes, the title included: it is stored as written,
			// so shownInApp has to render it rather than return it.
			name:                 "a decomposed title",
			file:                 "01 - Die Anfa" + combiningDiaeresis + "nge.mp4",
			wantOnShare:          "01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			wantWithoutExtension: "1 - Die Anf" + precomposedADiaeresis + "nge",
			wantInApp:            "Die Anf" + precomposedADiaeresis + "nge",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the strings returned by
			// seasonFile.shownOnShare, seasonFile.shownWithoutExtension and
			// seasonFile.shownInApp.
			t.Parallel()

			file := seasonFilesFor(t, tc.file)[0]

			if got := file.shownOnShare(); got != tc.wantOnShare {
				t.Errorf("shownOnShare() of %q = %q, want %q — the share view must render the whole "+
					"file name, extension included", tc.file, got, tc.wantOnShare)
			}
			if got := file.shownWithoutExtension(); got != tc.wantWithoutExtension {
				t.Errorf("shownWithoutExtension() of %q = %q, want %q — the view hiding extensions "+
					"must set aside the extension and the number's padding and nothing else",
					tc.file, got, tc.wantWithoutExtension)
			}
			if got := file.shownInApp(); got != tc.wantInApp {
				t.Errorf("shownInApp() of %q = %q, want %q — the app view must render the episode "+
					"title alone", tc.file, got, tc.wantInApp)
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
		// Category Cf and not default-ignorable: it draws, so renderedName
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

// TestDrawsNothingAndIsVariationSelector pins the two predicates the title
// rules read the default-ignorables through (#420): drawsNothing, the set
// visiblyEmpty discounts, trimTitle trims and markControlAndBidi marks, and
// isVariationSelector, the subset trimTitle keeps at a title's right edge with
// the rune it modifies. See scenario 10 in the file header.
func TestDrawsNothingAndIsVariationSelector(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		r           rune
		wantDraws   bool
		wantVariant bool
	}{
		// Each of drawsNothing's four clauses on its own.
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
		// so drawsNothing, and the only runes isVariationSelector accepts.
		{name: "U+180B MONGOLIAN FREE VARIATION SELECTOR ONE", r: 0x180B, wantDraws: true, wantVariant: true},
		{name: "U+FE00 VARIATION SELECTOR-1", r: 0xFE00, wantDraws: true, wantVariant: true},
		{name: "U+FE0F VARIATION SELECTOR-16", r: 0xFE0F, wantDraws: true, wantVariant: true},
		{name: "U+E0100 VARIATION SELECTOR-17", r: 0xE0100, wantDraws: true, wantVariant: true},
		{name: "U+E01EF VARIATION SELECTOR-256", r: 0xE01EF, wantDraws: true, wantVariant: true},
		// Neighbours that must stay out of one or both.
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
			// Attributes checked: drawsNothing's and isVariationSelector's
			// returned bools.
			t.Parallel()

			if got := drawsNothing(tc.r); got != tc.wantDraws {
				t.Errorf("drawsNothing(%U) = %t, want %t — a true makes a title of nothing but this "+
					"rune no title, trims it off either edge and marks a series folder of it, so a "+
					"miss leaves a blank tile and a false catch eats a glyph", tc.r, got, tc.wantDraws)
			}
			if got := isVariationSelector(tc.r); got != tc.wantVariant {
				t.Errorf("isVariationSelector(%U) = %t, want %t — a true keeps the rune at a title's "+
					"right edge with the rune in front of it, so a miss trims an emoji to its text "+
					"form and a false catch shields a dangling separator", tc.r, got, tc.wantVariant)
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

// TestIsBlankGlyph pins the curated set of glyphs drawsNothing names although
// Unicode does not call them invisible (#451), and that each stays a clause of
// its own rather than one an earlier clause already covers. See scenario 14 in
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
		// Runes drawsNothing's other clauses own: counting them here as well
		// would blur which clause names them.
		{name: "U+3164 HANGUL FILLER, an ignorable beyond Cf", r: 0x3164, want: false},
		{name: "U+0020 SPACE", r: 0x0020, want: false},
		{name: "a Latin letter", r: 'a', want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: isBlankGlyph's returned bool, and for each
			// rune it accepts, ignorableBeyondFormat's, unicode.IsSpace's and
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
			// to drop before drawsNothing ever looks.
			if ignorableBeyondFormat(tc.r) {
				t.Errorf("ignorableBeyondFormat(%U) = true — the rune is default-ignorable after all, "+
					"so drawsNothing names it already and the blank-glyph clause is not needed for it", tc.r)
			}
			if unicode.IsSpace(tc.r) {
				t.Errorf("unicode.IsSpace(%U) = true — the rune is whitespace, so drawsNothing names it "+
					"already and the blank-glyph clause is not needed for it", tc.r)
			}
			if unicode.Is(unicode.Cf, tc.r) {
				t.Errorf("unicode.Is(unicode.Cf, %U) = true — the rune is a format character, which "+
					"StripControlAndBidi drops before any title rule asks drawsNothing", tc.r)
			}
		})
	}
}

// TestClaimSeriesFolders pins which series folders a library root withholds as
// lookalikes and what it reports for them (#414). See scenario 9 in the file
// header.
func TestClaimSeriesFolders(t *testing.T) {
	t.Parallel()

	const (
		// combiningGraphemeJoiner is U+034F, which draws nothing and blocks
		// composition when spliced before the diaeresis (#413).
		combiningGraphemeJoiner = string(rune(0x034F))
		// variationSelector16 is U+FE0F VARIATION SELECTOR-16, which draws
		// nothing after a plain letter.
		variationSelector16 = string(rune(0xFE0F))
		// mongolianFreeVariationSelector1 is U+180B, a variation selector
		// outside the U+FE0x block.
		mongolianFreeVariationSelector1 = string(rune(0x180B))
		// hangulFiller is U+3164, which most fonts draw as a blank the width
		// of a space.
		hangulFiller = string(rune(0x3164))
		// braillePatternBlank is U+2800, whose glyph is the empty braille
		// cell (#451).
		braillePatternBlank = string(rune(0x2800))
		// zeroWidthSpace is U+200B, category Cf, which draws nothing.
		zeroWidthSpace = string(rune(0x200B))
		// tab is U+0009, which draws as a space.
		tab = string(rune(0x0009))
		// fullwidthCapitalD is U+FF24, a compatibility variant of "D" that
		// draws visibly wider and that NFC deliberately does not fold.
		fullwidthCapitalD = string(rune(0xFF24))

		// composed is the series folder as most clients write it.
		composed = "Die Anf" + precomposedADiaeresis + "nge"
		// decomposed is the same name as a Mac writes it over SMB.
		decomposed = "Die Anfa" + combiningDiaeresis + "nge"

		// pilot and lies are paths below a series folder, relative to it, as
		// the scanner hands them in; lies sorts after pilot.
		pilot = "Season 01/01 - Pilot.mp4"
		lies  = "Season 01/02 - L" + precomposedADiaeresis + "gen.mp4"
	)

	// row builds the expected unmatched entry for the file below sits at in
	// folder, under the reason every row of this function carries. Its
	// Collision names folder as the claimant and group as the group: the
	// byte-smallest name in folder's rendering class, so the group does not
	// depend on map order (#458).
	row := func(group, folder, below string) Unmatched {
		return Unmatched{
			Path:      folder + "/" + below,
			Reason:    ReasonConfusableSeriesFolder,
			Collision: Collision{Group: group, Claimant: folder},
		}
	}

	tests := []struct {
		name string
		// folders is ClaimSeriesFolders' argument: each series folder name
		// mapped to the paths below it, relative to that folder.
		folders map[string][]string
		// wantWithheld is compared as a set, so its order is free; nil means
		// no folder is withheld.
		wantWithheld []string
		// wantUnmatched is in the exact order ClaimSeriesFolders must return:
		// sorted by path bytes, which is not the order of the folders map.
		wantUnmatched []Unmatched
	}{
		{
			// The #414 case: the decomposed spelling sorts first, since a
			// plain "a" is below the lead byte of "ä".
			name:          "a composed folder beside its decomposed twin",
			folders:       map[string][]string{composed: {pilot}, decomposed: {pilot}},
			wantWithheld:  []string{composed, decomposed},
			wantUnmatched: []Unmatched{row(decomposed, decomposed, pilot), row(decomposed, composed, pilot)},
		},
		{
			name: "a combining grapheme joiner before the diaeresis",
			folders: map[string][]string{
				composed: {pilot},
				"Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row("Die Anfa"+combiningGraphemeJoiner+combiningDiaeresis+"nge",
					"Die Anfa"+combiningGraphemeJoiner+combiningDiaeresis+"nge", pilot),
				row("Die Anfa"+combiningGraphemeJoiner+combiningDiaeresis+"nge", composed, pilot),
			},
		},
		{
			name:         "a variation selector-16 appended",
			folders:      map[string][]string{composed: {pilot}, composed + variationSelector16: {pilot}},
			wantWithheld: []string{composed, composed + variationSelector16},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, composed+variationSelector16, pilot),
			},
		},
		{
			name: "a Mongolian free variation selector after the first word",
			folders: map[string][]string{
				composed: {pilot},
				"Die" + mongolianFreeVariationSelector1 + " Anf" + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die" + mongolianFreeVariationSelector1 + " Anf" + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, "Die"+mongolianFreeVariationSelector1+" Anf"+precomposedADiaeresis+"nge", pilot),
			},
		},
		{
			// Read as a space rather than dropped, so this is "Die Anfänge"
			// and not "DieAnfänge".
			name: "a Hangul filler standing in for the space",
			folders: map[string][]string{
				composed: {pilot},
				"Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, "Die"+hangulFiller+"Anf"+precomposedADiaeresis+"nge", pilot),
			},
		},
		{
			// Both folders parse to the title "Die Anfänge", the blank trimmed
			// off its edge (#451); left uncompared they would be two tiles
			// under one title.
			name: "a braille pattern blank appended",
			folders: map[string][]string{
				composed:                       {pilot},
				composed + braillePatternBlank: {pilot},
			},
			wantWithheld: []string{composed, composed + braillePatternBlank},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, composed+braillePatternBlank, pilot),
			},
		},
		{
			// A tab sorts below a space, so the twin's rows come first and the
			// twin is the group.
			name: "a tab standing in for the space",
			folders: map[string][]string{
				composed: {pilot},
				"Die" + tab + "Anf" + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die" + tab + "Anf" + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row("Die"+tab+"Anf"+precomposedADiaeresis+"nge", "Die"+tab+"Anf"+precomposedADiaeresis+"nge", pilot),
				row("Die"+tab+"Anf"+precomposedADiaeresis+"nge", composed, pilot),
			},
		},
		{
			// The twin's rows sort first, but the plain name is the shorter
			// one and so the group: the group is the smallest name, not the
			// owner of the first row.
			name:          "a trailing space",
			folders:       map[string][]string{composed: {pilot}, composed + " ": {pilot}},
			wantWithheld:  []string{composed, composed + " "},
			wantUnmatched: []Unmatched{row(composed, composed+" ", pilot), row(composed, composed, pilot)},
		},
		{
			name: "a zero-width space inside a word",
			folders: map[string][]string{
				composed: {pilot},
				"Die Anf" + zeroWidthSpace + precomposedADiaeresis + "nge": {pilot},
			},
			wantWithheld: []string{composed, "Die Anf" + zeroWidthSpace + precomposedADiaeresis + "nge"},
			wantUnmatched: []Unmatched{
				row(composed, composed, pilot),
				row(composed, "Die Anf"+zeroWidthSpace+precomposedADiaeresis+"nge", pilot),
			},
		},
		{
			// Three spellings of one name are one group, all withheld, while
			// the unrelated folder beside them stays out. The composed
			// folder's files are listed out of order and the trailing-space
			// twin's sort between the other two folders' ("Die Anfänge /"
			// is below "Die Anfänge/"), so only a sort across folders
			// produces this order. Every one of the three folders' files
			// carries ReasonConfusableSeriesFolder, so that reason may name no
			// count of lookalikes — it once said "two series folders" — which
			// scanner's TestLookalikeReasonsHoldForAnyClaimantCount pins (#475).
			name: "a three-way group beside an unrelated folder",
			folders: map[string][]string{
				composed:       {lies, pilot},
				decomposed:     {pilot},
				composed + " ": {pilot},
				"Dark":         {pilot},
			},
			wantWithheld: []string{composed, composed + " ", decomposed},
			wantUnmatched: []Unmatched{
				row(decomposed, decomposed, pilot),
				row(decomposed, composed+" ", pilot),
				row(decomposed, composed, pilot),
				row(decomposed, composed, lies),
			},
		},
		{
			// Two groups in one root, each named by its own smallest member,
			// so the scanner can tell the claimants of one from the other's.
			name: "two rendering classes in one root",
			folders: map[string][]string{
				composed:     {pilot},
				decomposed:   {pilot},
				"Dark":       {pilot},
				"Dark" + " ": {pilot},
			},
			wantWithheld: []string{composed, decomposed, "Dark", "Dark "},
			wantUnmatched: []Unmatched{
				row("Dark", "Dark ", pilot),
				row("Dark", "Dark", pilot),
				row(decomposed, decomposed, pilot),
				row(decomposed, composed, pilot),
			},
		},
		{
			// The scanner never builds an empty entry — a folder enters its
			// map only through a file below it — so this pins the function's
			// own contract: a name handed in is compared and withheld whether
			// or not anything sits below it, and contributes no row. It still
			// counts toward the group, which it names.
			name:          "a twin with no files below it",
			folders:       map[string][]string{composed: {pilot}, decomposed: {}},
			wantWithheld:  []string{composed, decomposed},
			wantUnmatched: []Unmatched{row(decomposed, composed, pilot)},
		},
		{
			// Case is drawn on screen, so the two are told apart.
			name:    "folders differing only in case",
			folders: map[string][]string{composed: {pilot}, "die anf" + precomposedADiaeresis + "nge": {pilot}},
		},
		{
			// Series folders take no script rule (#503): both of these can be
			// indexed, so the Cyrillic-spliced name is not withheld as a
			// script twin of "Dark".
			name:    "a Cyrillic homoglyph",
			folders: map[string][]string{"Dark": {pilot}, "D" + cyrillicSmallA + "rk": {pilot}},
		},
		{
			// A name spliced from two scripts with no twin beside it is not
			// withheld for its mix alone (#503).
			name:    "a lone name spliced from two scripts",
			folders: map[string][]string{"Dark": {pilot}, "Ein F" + cyrillicSmallA + "ll": {pilot}},
		},
		{
			// cyrillicCap is wholly Cyrillic and draws like "Cap" letter for
			// letter. A mixed-script library may hold both series, so neither
			// is withheld (#503).
			name:    "a whole name spelled in another script",
			folders: map[string][]string{"Cap": {pilot}, cyrillicCap: {pilot}},
		},
		{
			name:    "fullwidth letters",
			folders: map[string][]string{"Dark": {pilot}, fullwidthCapitalD + "ark": {pilot}},
		},
		{
			name:    "a single folder",
			folders: map[string][]string{composed: {pilot, lies}},
		},
		{
			name:    "an empty map",
			folders: map[string][]string{},
		},
		{
			name:    "a nil map",
			folders: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the withheld map is nil, the withheld
			// set's keys, and the unmatched rows' Path, Reason, Collision and
			// order.
			t.Parallel()

			withheld, unmatched := ClaimSeriesFolders(tc.folders)

			// Nil exactly when nothing collides: a root with no lookalike pair,
			// which is nearly every root, then costs the scanner no map per scan,
			// while a collision always hands it a set to look the folders up in.
			if wantNil := len(tc.wantWithheld) == 0; (withheld == nil) != wantNil {
				t.Errorf("withheld == nil is %t, want %t — nothing colliding returns a nil map, and "+
					"a collision returns a non-nil one", withheld == nil, wantNil)
			}

			gotWithheld := slices.Sorted(maps.Keys(withheld))
			wantWithheld := slices.Sorted(slices.Values(tc.wantWithheld))
			if !slices.Equal(gotWithheld, wantWithheld) {
				t.Errorf("withheld = %q, want %q — a lookalike left out lets both spellings be indexed "+
					"as two series, and a distinct folder caught withholds a whole series for nothing",
					gotWithheld, wantWithheld)
			}

			if !slices.Equal(unmatched, tc.wantUnmatched) {
				t.Errorf("unmatched = %q, want %q — every file below a withheld folder must be reported "+
					"once under its unescaped root-relative path, sorted by path, and nothing else, "+
					"each naming its folder as the claimant and its class's smallest name as the "+
					"group (#458)", unmatched, tc.wantUnmatched)
			}
		})
	}
}

// TestScriptTwins pins which pairs of rendered titles count as differing only
// by letters of another script (#439). See scenario 11 in the file header.
func TestScriptTwins(t *testing.T) {
	t.Parallel()

	const (
		// cyrillicSmallIe is U+0435, the homoglyph of Latin "e" #439 was
		// reported for.
		cyrillicSmallIe = string(rune(0x0435))
		// cyrillicCapitalEs is U+0421, which draws like Latin "C".
		cyrillicCapitalEs = string(rune(0x0421))
		// cyrillicSmallEr is U+0440, which draws like Latin "p".
		cyrillicSmallEr = string(rune(0x0440))
		// cyrillicCapitalDe is U+0414, which draws nothing like Latin "D":
		// the rule is about script, not about looking alike.
		cyrillicCapitalDe = string(rune(0x0414))
		// greekSmallOmicron is U+03BF, a homoglyph of Latin "o".
		greekSmallOmicron = string(rune(0x03BF))
		// hanCat is U+732B, a Han ideograph, a letter of a third script.
		hanCat = string(rune(0x732B))
	)

	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{
			name: "the issue's titles",
			a:    "Lügen",
			b:    "Lüg" + cyrillicSmallIe + "n",
			want: true,
		},
		{
			name: "a Greek omicron for a Latin o",
			a:    "Dot",
			b:    "D" + greekSmallOmicron + "t",
			want: true,
		},
		{
			// Every position differs, and at every one the letters are of
			// different scripts.
			name: "an all-Cyrillic lookalike",
			a:    "Cap",
			b:    cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr,
			want: true,
		},
		{
			// A positional script comparison, not a confusables table: the
			// two do not look alike, and still count.
			name: "a lookalike that is not a homoglyph",
			a:    "Dark",
			b:    cyrillicCapitalDe + "ark",
			want: true,
		},
		{
			name: "two letters of unrelated scripts",
			a:    cyrillicSmallA,
			b:    hanCat,
			want: true,
		},
		{
			// Equal titles are the render-equality views' to catch, not this
			// rule's.
			name: "identical titles",
			a:    "Lügen",
			b:    "Lügen",
			want: false,
		},
		{
			name: "another rune count",
			a:    "Der Wald",
			b:    "Der W" + cyrillicSmallA + "lde",
			want: false,
		},
		{
			name: "a diaeresis within one script",
			a:    "Lugen",
			b:    "Lügen",
			want: false,
		},
		{
			name: "a case difference",
			a:    "Der Wald",
			b:    "der wald",
			want: false,
		},
		{
			// Digits are Common, so they belong to no script to differ in.
			name: "a digit for a letter",
			a:    "1",
			b:    "l",
			want: false,
		},
		{
			name: "punctuation at the differing position",
			a:    "Der Wald",
			b:    "Der-Wald",
			want: false,
		},
		{
			// One differing position across scripts is not enough when
			// another differs within one script: the household can see the o.
			name: "a cross-script and a same-script difference together",
			a:    "Dark",
			b:    cyrillicCapitalDe + "ork",
			want: false,
		},
		{
			name: "two empty titles",
			a:    "",
			b:    "",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: scriptTwins' returned bool, asked both ways
			// round.
			t.Parallel()

			if got := scriptTwins(tc.a, tc.b); got != tc.want {
				t.Errorf("scriptTwins(%q, %q) = %t, want %t — a true withholds an episode slot, so a "+
					"wrong answer either indexes a twin from another script or hides a real episode",
					tc.a, tc.b, got, tc.want)
			}
			if got := scriptTwins(tc.b, tc.a); got != tc.want {
				t.Errorf("scriptTwins(%q, %q) = %t, want %t — the rule must not depend on which "+
					"title is the winner's", tc.b, tc.a, got, tc.want)
			}
		})
	}
}

// TestScriptTwinCollision pins when an episode slot's winner has a claimant
// whose title differs from its own only by letters of another script (#439).
// See scenario 12 in the file header.
func TestScriptTwinCollision(t *testing.T) {
	t.Parallel()

	const (
		// cyrillicSmallIe is U+0435, the homoglyph of Latin "e" #439 was
		// reported for.
		cyrillicSmallIe = string(rune(0x0435))
		// cyrillicCapitalDe is U+0414, a Cyrillic letter standing where a
		// Latin "D" is written.
		cyrillicCapitalDe = string(rune(0x0414))
	)

	tests := []struct {
		name  string
		files []string
		want  bool
	}{
		{
			// The doubled space sorts the Cyrillic spelling first in resolve;
			// here the Latin one is named winner, and the twin still counts.
			name:  "the issue's pair",
			files: []string{"02 - Lügen.mp4", "02  Lüg" + cyrillicSmallIe + "n.mp4"},
			want:  true,
		},
		{
			name:  "a twin beside a third plainly different claimant",
			files: []string{"01 - Dark.mp4", "01 - Pilot.mp4", "01 - " + cyrillicCapitalDe + "ark.mp4"},
			want:  true,
		},
		{
			name:  "the Cyrillic spelling as the winner",
			files: []string{"01 - " + cyrillicCapitalDe + "ark.mp4", "01 - Pilot.mp4", "01 - Dark.mp4"},
			want:  true,
		},
		{
			// Only the winner's twins count, as with confusableCollision: the
			// app shows "Pilot" for the slot, which nothing else resembles.
			name:  "a twin pair behind a plain winner",
			files: []string{"01 - Pilot.mp4", "01 - Dark.mp4", "01 - " + cyrillicCapitalDe + "ark.mp4"},
			want:  false,
		},
		{
			// Two copies of one path carry one title, so the equal-title guard
			// answers before the set-aside by value is ever reached; the row
			// pins that guard, since no title can tell the copies apart.
			name:  "the same file twice",
			files: []string{"01 - Dark.mp4", "01 - Dark.mp4"},
			want:  false,
		},
		{
			// Equal titles are confusableCollision's to catch; this rule
			// answers only for titles that differ.
			name:  "one title under two extensions",
			files: []string{"01 - Dark.mkv", "01 - Dark.mp4"},
			want:  false,
		},
		{
			name:  "a same-script difference",
			files: []string{"02 - Lugen.mp4", "02 - Lügen.mp4"},
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: scriptTwinCollision's returned bool, with
			// the first file the winner.
			t.Parallel()

			files := seasonFilesFor(t, tc.files...)
			if got := scriptTwinCollision(files[0], files); got != tc.want {
				t.Errorf("scriptTwinCollision(%q, %q) = %t, want %t — a true withholds the episode "+
					"slot and reports every claimant, so a wrong answer either indexes a title spelled "+
					"in another script or hides a real episode", files[0].name, tc.files, got, tc.want)
			}
		})
	}
}

// TestMixedScripts pins which rendered titles spell their letters in more than
// one script, the second question resolve puts to a slot's winning title
// (#439). See scenario 13 in the file header.
func TestMixedScripts(t *testing.T) {
	t.Parallel()

	const (
		// cyrillicSmallIe is U+0435, the homoglyph of Latin "e" #439 was
		// reported for.
		cyrillicSmallIe = string(rune(0x0435))
		// cyrillicSmallDottedI is U+0456 CYRILLIC SMALL LETTER
		// BYELORUSSIAN-UKRAINIAN I, which draws like Latin "i".
		cyrillicSmallDottedI = string(rune(0x0456))
		// cyrillicCapitalEs and cyrillicSmallEr are U+0421 and U+0440; with
		// cyrillicSmallA between them they draw like "Cap".
		cyrillicCapitalEs = string(rune(0x0421))
		cyrillicSmallEr   = string(rune(0x0440))
		// combiningAcuteAccent is U+0301, a mark of the Inherited pseudo-script
		// that belongs to whichever letter it follows.
		combiningAcuteAccent = string(rune(0x0301))
		// greekSmallOmicron is U+03BF, which draws like Latin "o".
		greekSmallOmicron = string(rune(0x03BF))
		// hanCat is U+732B, the ideograph for a cat; hiraganaNo is U+306E and
		// katakanaNe is U+30CD, the kana a Japanese title mixes with it.
		hanCat     = string(rune(0x732B))
		hiraganaNo = string(rune(0x306E))
		katakanaNe = string(rune(0x30CD))
		// hangulGa is U+AC00, the first precomposed Hangul syllable.
		hangulGa = string(rune(0xAC00))
	)

	tests := []struct {
		name  string
		title string
		want  bool
	}{
		{
			name:  "the issue's title",
			title: "Lüg" + cyrillicSmallIe + "n",
			want:  true,
		},
		{
			// The acute is Inherited and so belongs to no script of its own;
			// the Cyrillic letter under it is what mixes the title.
			name:  "a Cyrillic letter under a combining acute among Latin ones",
			title: "Caf" + cyrillicSmallIe + combiningAcuteAccent,
			want:  true,
		},
		{
			name:  "a Cyrillic dotted i beside a Latin capital I",
			title: "L" + cyrillicSmallDottedI + "ttIe",
			want:  true,
		},
		{
			name:  "a Greek omicron among Latin letters",
			title: "D" + greekSmallOmicron + "t",
			want:  true,
		},
		{
			// Two scripts outside every recommended combination mix, whether
			// or not any letter imitates another.
			name:  "a Cyrillic word beside a Han ideograph",
			title: cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + " " + hanCat,
			want:  true,
		},
		{
			name:  "a title wholly in Latin",
			title: "Lügen",
			want:  false,
		},
		{
			// Wholly Cyrillic is one script, however much it draws like "Cap";
			// that pair is scriptTwins' to catch.
			name:  "a title wholly in Cyrillic",
			title: cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr,
			want:  false,
		},
		{
			// Japanese is written in three scripts at once, and a Latin word
			// or acronym beside them is ordinary: UTS #39's recommended
			// combination, not a mix.
			name:  "Han, Hiragana, Katakana and Latin together",
			title: hanCat + hiraganaNo + katakanaNe + " TV",
			want:  false,
		},
		{
			name:  "Han and Hangul with Latin",
			title: hanCat + hangulGa + " TV",
			want:  false,
		},
		{
			name:  "digits and punctuation only",
			title: "1984 - 2",
			want:  false,
		},
		{
			name:  "an empty title",
			title: "",
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: mixedScripts' returned bool.
			t.Parallel()

			if got := mixedScripts(tc.title); got != tc.want {
				t.Errorf("mixedScripts(%q) = %t, want %t — a true withholds the episode slot the "+
					"title's file would win, so a wrong answer either indexes a title spliced from "+
					"two scripts or hides a real episode", tc.title, got, tc.want)
			}
		})
	}
}

// TestClaimSeasonFoldersScriptChecks pins when claimSeasonFolders withholds a
// season number because its titled winner's title has a script twin among the
// other claimants' titles, or mixes scripts on its own (#502). See scenario 15
// in the file header.
func TestClaimSeasonFoldersScriptChecks(t *testing.T) {
	t.Parallel()

	const (
		// cyrillicCap is "Сар" wholly in Cyrillic — U+0421 CAPITAL ES,
		// cyrillicSmallA and U+0440 SMALL ER — which draws like Latin "Cap".
		cyrillicCap = string(rune(0x0421)) + cyrillicSmallA + string(rune(0x0440))
		// cyrillicWoina is "Война" wholly in Cyrillic — U+0412 CAPITAL VE,
		// U+043E SMALL O, U+0439 SMALL SHORT I, U+043D SMALL EN and
		// cyrillicSmallA: one script, under a Latin season word.
		cyrillicWoina = string(rune(0x0412)) + string(rune(0x043E)) + string(rune(0x0439)) +
			string(rune(0x043D)) + cyrillicSmallA
		// japaneseTitle is U+732B (Han), U+306E (Hiragana) and U+30CD
		// (Katakana) with a Latin " TV": a combination UTS #39's Highly
		// Restrictive level allows.
		japaneseTitle = string(rune(0x732B)) + string(rune(0x306E)) + string(rune(0x30CD)) + " TV"
	)

	tests := []struct {
		name  string
		paths []string
		want  bool
	}{
		{
			// The pair confusableCollision does not count, since the names
			// do not render alike; their titles differ only by a letter of
			// another script.
			name: "two titles differing only by a Cyrillic homoglyph",
			paths: []string{
				"Season 01 - Der Wald/01 - Der Wald.mp4",
				"Season 01 - Der W" + cyrillicSmallA + "ld/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// The season words differ, so only the titles line up.
			name: "a Latin title in a Season folder beside its Cyrillic twin in a Staffel folder",
			paths: []string{
				"Season 01 - Cap/01 - Der Wald.mp4",
				"Staffel 01 - " + cyrillicCap + "/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// No pairing catches a winner of another length; its own title
			// mixing Latin and Cyrillic is reason enough.
			name: "a winning title mixing Latin and Cyrillic beside another title",
			paths: []string{
				"Season 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Der Wald.mp4",
				"Staffel 01 - Andere/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// A lone claimant has no rival, and its title is in one script.
			name:  "a lone folder with a Cyrillic title",
			paths: []string{"Season 01 - " + cyrillicWoina + "/01 - Der Wald.mp4"},
			want:  false,
		},
		{
			// The untitled folder wins on the plain-form rule and has no title
			// for either check to read.
			name: "an untitled winner beside a folder titled in Cyrillic",
			paths: []string{
				"Season 01 - " + cyrillicCap + "/01 - Die Nacht.mp4",
				"Season 01/01 - Der Wald.mp4",
			},
			want: false,
		},
		{
			// Japanese mixes its scripts as a matter of course, and the
			// rival's title is another title altogether.
			name: "a Japanese-titled winner beside a different Latin title",
			paths: []string{
				"Season 01 - " + japaneseTitle + "/01 - Der Wald.mp4",
				"Staffel 01 - Andere/01 - Die Nacht.mp4",
			},
			want: false,
		},
		{
			// The attacker's direction: the Cyrillic spelling sits in the
			// Season folder, so it is the one beatsClaim picks on bytes, and
			// its rival's title is still its script twin.
			name: "a Cyrillic twin in a Season folder winning on bytes beside its Latin spelling",
			paths: []string{
				"Season 01 - " + cyrillicCap + "/01 - Der Wald.mp4",
				"Staffel 01 - Cap/01 - Die Nacht.mp4",
			},
			want: true,
		},
		{
			// Only the winner's title is asked whether it mixes scripts; a
			// loser's mixed title leaves the winner's claim undisputed.
			name: "a single-script winner beside a loser whose title mixes Latin and Cyrillic",
			paths: []string{
				"Season 01 - Andere/01 - Der Wald.mp4",
				"Staffel 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Die Nacht.mp4",
			},
			want: false,
		},
		{
			// Only twins of the winner's title count: a twin pair that both
			// lost to a third, unrelated title changes nothing about who owns
			// the number.
			name: "two losers that are script twins of each other but not of the winner",
			paths: []string{
				"Season 01 - Andere/01 - Der Wald.mp4",
				"Staffel 01 - Cap/01 - Die Nacht.mp4",
				"Staffel 01 - " + cyrillicCap + "/02 - Der Fluss.mp4",
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: seasonClaim.confusable of claims[1], and
			// that season 1 is claimed at all.
			t.Parallel()

			claims := claimSeasonFolders(slices.Sorted(slices.Values(tc.paths)))

			claim, ok := claims[1]
			if !ok {
				t.Fatalf("claimSeasonFolders(%q) claimed no season 1 — every path here sits in a "+
					"season 1 folder", tc.paths)
			}
			if claim.confusable != tc.want {
				t.Errorf("claimSeasonFolders(%q)[1].confusable = %t, want %t (winner %q) — a true "+
					"withholds the season, so a wrong answer either hands the number to a title "+
					"spelled across scripts or hides a real season", tc.paths, claim.confusable, tc.want,
					claim.folderName)
			}
		})
	}
}
