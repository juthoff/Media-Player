// Runes shared by package textsafe's external tests.
//
// Every rune that more than one of single_line_test.go and
// visibly_empty_test.go builds its cases from is declared here, once. Each is
// spliced in by name and spelled string(rune(0x...)) rather than written raw:
// it draws nothing, or reorders what is drawn around it, so none reads as
// itself in a diff, and an editor that normalised or stripped a pasted literal
// would silently erase the very difference a case is about.
//
// runes_internal_test.go's set lives in the internal test package and cannot
// be seen from here, nor this one from there. Where both name the same rune,
// the two use one name for it.
//
// Scenarios: none — this file declares the fixtures the external test files
// share and holds no test of its own.
//
// Out of scope: what each rune is used to check, which the header of every test
// file that splices it in states.
package textsafe_test

const (
	// noBreakSpace is U+00A0 NO-BREAK SPACE: whitespace by unicode.IsSpace, and
	// neither a control nor a format character, so StripControlAndBidi keeps
	// it.
	noBreakSpace = string(rune(0x00A0))
	// zeroWidthNonJoiner is U+200C ZERO WIDTH NON-JOINER, category Cf, which
	// StripControlAndBidi keeps as content.
	zeroWidthNonJoiner = string(rune(0x200C))
	// zeroWidthJoiner is U+200D ZERO WIDTH JOINER, zeroWidthNonJoiner's
	// counterpart and kept the same way.
	zeroWidthJoiner = string(rune(0x200D))
	// hangulFiller is U+3164 HANGUL FILLER, a letter (Lo) by category that
	// most fonts draw as a blank the width of a space, without being
	// whitespace by unicode.IsSpace (#420).
	hangulFiller = string(rune(0x3164))
	// braillePatternBlank is U+2800 BRAILLE PATTERN BLANK, a symbol (So) by
	// category and not default-ignorable, whose glyph is the empty braille
	// cell (#451).
	braillePatternBlank = string(rune(0x2800))
)
