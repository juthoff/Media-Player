// Runes shared by package naming's internal tests (#440, #506).
//
// Every rune that more than one test function across confusable_internal_test.go,
// escape_internal_test.go and guards_internal_test.go builds its cases from is
// declared here, once, rather than redeclared test by test. A rune only one
// function uses stays local to that function, beside the cases it explains.
//
// Each rune is spliced in by name and spelled string(rune(0x...)) rather than
// written raw: it draws nothing, draws onto the character before it, or draws
// exactly like a plainer character, so none reads as itself in a diff, and an
// editor that normalised, stripped or folded a pasted literal would silently
// erase the very difference a case is about (#432). The block closes on the one
// shared title built from those runes, and the escaped spelling of it that more
// than one test asserts.
//
// naming_test.go's set lives in the external test package and cannot be seen
// from here, nor this one from there. Where both name the same rune, this block
// uses naming_test.go's name for it.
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
	// combiningAcuteAccent is U+0301 COMBINING ACUTE ACCENT, a mark of the
	// Inherited pseudo-script that belongs to whichever letter it follows; after
	// cyrillicSmallIe, which has no precomposed form with an acute, NFC leaves
	// it alone.
	combiningAcuteAccent = string(rune(0x0301))
	// combiningGraveBelow is U+0316 COMBINING GRAVE ACCENT BELOW, a two-byte
	// mark with no precomposed partner, so a run of them stays a run.
	combiningGraveBelow = string(rune(0x0316))
	// combiningLongSolidusOverlay is U+0338 COMBINING LONG SOLIDUS OVERLAY,
	// which composes forward with the ASCII "<" before it into U+226E NOT
	// LESS-THAN.
	combiningLongSolidusOverlay = string(rune(0x0338))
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
	// noBreakSpace is U+00A0 NO-BREAK SPACE, whitespace renderedName reads as a
	// space.
	noBreakSpace = string(rune(0x00A0))
	// thinSpace is U+2009 THIN SPACE: whitespace to strings.Fields and so to
	// renderedName, but not the ASCII space normalizeSeparators looks for
	// before it leaves a title's dots alone (#429).
	thinSpace = string(rune(0x2009))
	// ideographicSpace is U+3000 IDEOGRAPHIC SPACE, full-width whitespace.
	ideographicSpace = string(rune(0x3000))
	// lineSeparator is U+2028 LINE SEPARATOR, category Zl: whitespace that is
	// neither a control nor a format character, so StripControlAndBidi keeps
	// it, while a report row breaks wherever it stands raw (#664).
	lineSeparator = string(rune(0x2028))

	// formatZeroWidthSpace is U+200B ZERO WIDTH SPACE, category Cf, which draws
	// nothing.
	formatZeroWidthSpace = string(rune(0x200B))
	// zeroWidthNonJoiner is U+200C ZERO WIDTH NON-JOINER, which
	// StripControlAndBidi keeps as content.
	zeroWidthNonJoiner = string(rune(0x200C))
	// zeroWidthJoiner is U+200D ZERO WIDTH JOINER, which StripControlAndBidi
	// keeps as content.
	zeroWidthJoiner = string(rune(0x200D))
	// leftToRightMark is U+200E LEFT-TO-RIGHT MARK, the rune #488's
	// ordinary-row twin carried.
	leftToRightMark = string(rune(0x200E))
	// bidiOverride is U+202E RIGHT-TO-LEFT OVERRIDE, a category Cf control
	// that draws nothing itself but reverses the text after it on screen.
	bidiOverride = string(rune(0x202E))
	// arabicEndOfAyah is U+06DD ARABIC END OF AYAH, a
	// Prepended_Concatenation_Mark: category Cf, yet it draws the ornament a
	// verse number sits inside, so renderedName keeps it (#421).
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

	// kelvinSign is U+212A KELVIN SIGN, whose canonical decomposition is a
	// plain Latin "K", so NFC itself folds it.
	kelvinSign = string(rune(0x212A))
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
	// cyrillicSmallI is U+0438 CYRILLIC SMALL LETTER I, a letter of the
	// Cyrillic series name "Сериал".
	cyrillicSmallI = string(rune(0x0438))
	// cyrillicSmallEl is U+043B CYRILLIC SMALL LETTER EL, the last letter of
	// "Сериал".
	cyrillicSmallEl = string(rune(0x043B))
	// cyrillicSmallO is U+043E CYRILLIC SMALL LETTER O, a homoglyph of Latin
	// "o".
	cyrillicSmallO = string(rune(0x043E))
	// cyrillicSmallEn is U+043D CYRILLIC SMALL LETTER EN, which draws like a
	// small capital Latin "H".
	cyrillicSmallEn = string(rune(0x043D))
	// cyrillicCapitalPe is U+041F CYRILLIC CAPITAL LETTER PE, which draws like
	// greekCapitalPi.
	cyrillicCapitalPe = string(rune(0x041F))
	// cyrillicCapitalGhe is U+0413 CYRILLIC CAPITAL LETTER GHE, which draws
	// like greekCapitalGamma.
	cyrillicCapitalGhe = string(rune(0x0413))
	// greekCapitalAlpha is U+0391 GREEK CAPITAL LETTER ALPHA, which draws like
	// Latin "A".
	greekCapitalAlpha = string(rune(0x0391))
	// greekCapitalPi is U+03A0 GREEK CAPITAL LETTER PI, which draws like
	// cyrillicCapitalPe: a pair of lookalikes with no Latin letter in either.
	greekCapitalPi = string(rune(0x03A0))
	// greekCapitalGamma is U+0393 GREEK CAPITAL LETTER GAMMA, which draws like
	// cyrillicCapitalGhe.
	greekCapitalGamma = string(rune(0x0393))
	// greekSmallOmicron is U+03BF GREEK SMALL LETTER OMICRON, a homoglyph of
	// Latin "o".
	greekSmallOmicron = string(rune(0x03BF))
	// hanCat is U+732B CJK UNIFIED IDEOGRAPH-732B, the Han character for a
	// cat: a letter of a script other than Latin, Cyrillic and Greek.
	hanCat = string(rune(0x732B))
	// hanEast is U+6771 CJK UNIFIED IDEOGRAPH-6771, the Han character for
	// east, which opens the name Tokyo.
	hanEast = string(rune(0x6771))
	// hanCapital is U+4EAC CJK UNIFIED IDEOGRAPH-4EAC, the Han character for
	// capital, which closes the name Tokyo.
	hanCapital = string(rune(0x4EAC))
	// hiraganaTo is U+3068 HIRAGANA LETTER TO, a letter of the Hiragana
	// script.
	hiraganaTo = string(rune(0x3068))
	// hiraganaNo is U+306E HIRAGANA LETTER NO, a letter of the Hiragana
	// script a Japanese title mixes with Han and Katakana.
	hiraganaNo = string(rune(0x306E))
	// katakanaKa is U+30AB KATAKANA LETTER KA, a letter of the Katakana
	// script.
	katakanaKa = string(rune(0x30AB))
	// katakanaHu is U+30D5 KATAKANA LETTER HU, a letter of the Katakana
	// script.
	katakanaHu = string(rune(0x30D5))
	// katakanaSmallE is U+30A7 KATAKANA LETTER SMALL E, a letter of the
	// Katakana script.
	katakanaSmallE = string(rune(0x30A7))
	// katakanaNe is U+30CD KATAKANA LETTER NE, a letter of the Katakana script
	// a Japanese title mixes with Han and Hiragana.
	katakanaNe = string(rune(0x30CD))

	// cyrillicCap is "Сар" — cyrillicCapitalEs, cyrillicSmallA and
	// cyrillicSmallEr — a title wholly in Cyrillic that draws exactly like the
	// Latin "Cap" (#504).
	cyrillicCap = cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr
	// cyrillicCapEscaped is cyrillicCap as EscapeLookalikePath writes it in a
	// path whose dominant script is not Cyrillic, or in one with no letters
	// but these, which is judged against Latin (#533): one escape per letter.
	cyrillicCapEscaped = `\u{421}\u{430}\u{440}`
)
