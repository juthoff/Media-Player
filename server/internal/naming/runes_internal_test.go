// Runes shared by package naming's internal tests (#440, #506).
//
// Every rune that more than one test function across confusable_internal_test.go
// and guards_internal_test.go builds its cases from is
// declared here, once, rather than redeclared test by test. A rune only one
// function uses stays local to that function, beside the cases it explains.
//
// Each rune is spliced in by name and spelled string(rune(0x...)) rather than
// written raw: it draws nothing, draws onto the character before it, or draws
// exactly like a plainer character, so none reads as itself in a diff, and an
// editor that normalised, stripped or folded a pasted literal would silently
// erase the very difference a case is about (#432). The block closes on the one
// shared title built from those runes.
//
// naming_test.go's set lives in the external test package and cannot be seen
// from here, nor this one from there, and internal/textsafe's tests keep sets
// of their own for the same reason. Where two of them name the same rune, this
// block uses naming_test.go's name for it.
//
// Scenarios: none — this file declares the fixtures the other internal test
// files share and holds no test of its own.
//
// Out of scope: what each rune is used to check, which the header of every test
// file that splices it in states.
package naming

const (
	// precomposedADiaeresis is U+00E4 LATIN SMALL LETTER A WITH DIAERESIS, the
	// single-rune "ä" NFC produces.
	precomposedADiaeresis = string(rune(0x00E4))
	// combiningDiaeresis is U+0308 COMBINING DIAERESIS, the mark a decomposed
	// "ä" carries after its plain "a" — the spelling a Mac writes over SMB
	// (#406).
	combiningDiaeresis = string(rune(0x0308))
	// combiningGraphemeJoiner is U+034F COMBINING GRAPHEME JOINER, a
	// Default_Ignorable_Code_Point of category Mn rather than Cf: it draws
	// nothing, composes with nothing, and between a letter and its combining
	// mark it blocks canonical composition (#413).
	combiningGraphemeJoiner = string(rune(0x034F))

	// controlStartOfHeading is U+0001 START OF HEADING, a C0 control and the
	// narrowest to escape: \u{1}.
	controlStartOfHeading = string(rune(0x0001))
	// controlTab is U+0009 CHARACTER TABULATION, which sorts below a space and
	// draws as one.
	controlTab = string(rune(0x0009))
	// controlCarriageReturn is U+000D CARRIAGE RETURN, a control that is also
	// whitespace.
	controlCarriageReturn = string(rune(0x000D))
	// noBreakSpace is U+00A0 NO-BREAK SPACE, whitespace textsafe.RenderedName reads as a
	// space.
	noBreakSpace = string(rune(0x00A0))
	// thinSpace is U+2009 THIN SPACE: whitespace to strings.Fields and so to
	// textsafe.RenderedName, but not the ASCII space normalizeSeparators looks for
	// before it leaves a title's dots alone (#429).
	thinSpace = string(rune(0x2009))
	// ideographicSpace is U+3000 IDEOGRAPHIC SPACE, full-width whitespace.
	ideographicSpace = string(rune(0x3000))

	// formatZeroWidthSpace is U+200B ZERO WIDTH SPACE, category Cf, which draws
	// nothing.
	formatZeroWidthSpace = string(rune(0x200B))
	// zeroWidthNonJoiner is U+200C ZERO WIDTH NON-JOINER, which
	// textsafe.StripControlAndBidi keeps as content.
	zeroWidthNonJoiner = string(rune(0x200C))
	// zeroWidthJoiner is U+200D ZERO WIDTH JOINER, which textsafe.StripControlAndBidi
	// keeps as content.
	zeroWidthJoiner = string(rune(0x200D))
	// bidiOverride is U+202E RIGHT-TO-LEFT OVERRIDE, a category Cf control
	// that draws nothing itself but reverses the text after it on screen.
	bidiOverride = string(rune(0x202E))
	// arabicEndOfAyah is U+06DD ARABIC END OF AYAH, a
	// Prepended_Concatenation_Mark: category Cf, yet it draws the ornament a
	// verse number sits inside, so textsafe.RenderedName keeps it (#421).
	arabicEndOfAyah = string(rune(0x06DD))
	// interlinearAnnotationAnchor is U+FFF9 INTERLINEAR ANNOTATION ANCHOR,
	// category Cf and drawing nothing, so it is dropped beside the marks that
	// are kept (#421).
	interlinearAnnotationAnchor = string(rune(0xFFF9))

	// variationSelector16 is U+FE0F VARIATION SELECTOR-16, which picks an emoji
	// presentation for the rune before it and draws nothing itself.
	variationSelector16 = string(rune(0xFE0F))
	// variationSelector17 is U+E0100 VARIATION SELECTOR-17, the first of the
	// supplementary selectors, outside the Basic Multilingual Plane.
	variationSelector17 = string(rune(0xE0100))
	// mongolianFreeVariationSelector1 is U+180B MONGOLIAN FREE VARIATION
	// SELECTOR ONE, a variation selector outside both the U+FE0x block and the
	// supplementary range.
	mongolianFreeVariationSelector1 = string(rune(0x180B))
	// hangulFiller is U+3164 HANGUL FILLER, a letter (Lo) by category that most
	// fonts draw as a blank the width of a space, without being whitespace by
	// unicode.IsSpace (#420).
	hangulFiller = string(rune(0x3164))
	// braillePatternBlank is U+2800 BRAILLE PATTERN BLANK, a symbol (So) by
	// category and not default-ignorable, whose glyph is the empty braille
	// cell, read as a space like the fillers (#451).
	braillePatternBlank = string(rune(0x2800))

	// replacementChar is U+FFFD REPLACEMENT CHARACTER, valid UTF-8 that draws
	// itself.
	replacementChar = string(rune(0xFFFD))

	// cyrillicSmallA is U+0430 CYRILLIC SMALL LETTER A, a homoglyph of Latin
	// "a" with no canonical decomposition: NFC keeps it, so only a confusables
	// fold or the script check scoped to one episode slot (#439) or one season
	// number's folder titles (#502) tells it apart.
	cyrillicSmallA = string(rune(0x0430))
	// cyrillicSmallIe is U+0435 CYRILLIC SMALL LETTER IE, the homoglyph of
	// Latin "e" #439 was reported for.
	cyrillicSmallIe = string(rune(0x0435))
	// cyrillicSmallEr is U+0440 CYRILLIC SMALL LETTER ER, which draws like
	// Latin "p".
	cyrillicSmallEr = string(rune(0x0440))
	// cyrillicCapitalEs is U+0421 CYRILLIC CAPITAL LETTER ES, which draws like
	// Latin "C".
	cyrillicCapitalEs = string(rune(0x0421))
	// cyrillicCapitalDe is U+0414 CYRILLIC CAPITAL LETTER DE, a Cyrillic letter
	// that draws nothing like the Latin "D" it stands in for: the script rules
	// are about script, not about looking alike.
	cyrillicCapitalDe = string(rune(0x0414))
	// cyrillicSmallO is U+043E CYRILLIC SMALL LETTER O, a homoglyph of Latin
	// "o".
	cyrillicSmallO = string(rune(0x043E))
	// cyrillicSmallEn is U+043D CYRILLIC SMALL LETTER EN, which draws like a
	// small capital Latin "H".
	cyrillicSmallEn = string(rune(0x043D))
	// hanCat is U+732B CJK UNIFIED IDEOGRAPH-732B, the Han character for a
	// cat: a letter of a script other than Latin, Cyrillic and Greek.
	hanCat = string(rune(0x732B))
	// hiraganaNo is U+306E HIRAGANA LETTER NO, a letter of the Hiragana
	// script a Japanese title mixes with Han and Katakana.
	hiraganaNo = string(rune(0x306E))
	// katakanaNe is U+30CD KATAKANA LETTER NE, a letter of the Katakana script
	// a Japanese title mixes with Han and Hiragana.
	katakanaNe = string(rune(0x30CD))

	// cyrillicCap is "Сар" — cyrillicCapitalEs, cyrillicSmallA and
	// cyrillicSmallEr — a title wholly in Cyrillic that draws exactly like the
	// Latin "Cap" (#504).
	cyrillicCap = cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr
)
