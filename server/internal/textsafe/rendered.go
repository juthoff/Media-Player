package textsafe

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

// RenderedPath is RenderedName for a slash-separated relative path: every
// directory segment is rendered by RenderedName and the last by
// RenderedFileName, then rejoined with slashes. It follows the segmentation
// EscapeLookalikePath escapes by — markEdgeSpaces trims at every slash, and
// beside the extension dot of the last segment — so a space this folds at a
// segment's edge is one the lookalike form writes out, and the comparison
// internal/naming's RendersLikeAnyPath makes lines up with what a lookalike
// row spells apart. A change to where either one cuts a path must be mirrored
// in the other. Like RenderedName, the result is for comparing two paths and
// never for showing one or keying a row: the fold is lossy.
func RenderedPath(p string) string {
	segments := strings.Split(p, "/")
	last := len(segments) - 1
	for i, segment := range segments[:last] {
		segments[i] = RenderedName(segment)
	}
	segments[last] = RenderedFileName(segments[last])

	return strings.Join(segments, "/")
}

// RenderedFileName is RenderedName for a file name: the stem before the last
// dot and the extension after it are rendered apart and rejoined, so whitespace
// at the end of the stem is trimmed like any other edge. Rendered whole,
// "01 - Pilot\t.mp4" would keep a space before the dot and so look unlike
// "01 - Pilot.mp4", although it sorts first and its episode title is the same
// "Pilot" — the tab twin #419 is about, moved to where the title ends. A name
// with no dot, or nothing before it, is rendered whole. Like RenderedName, the
// result is for comparing two names and never for showing one.
func RenderedFileName(name string) string {
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 {
		return RenderedName(name)
	}

	return RenderedName(name[:dot]) + "." + RenderedName(name[dot+1:])
}

// RenderedName is what a folder or file name looks like on screen, for
// comparing two names rather than for showing either: every rune that draws
// nothing is dropped, and every run of whitespace, of whatever kind, becomes one
// space, trimmed off both ends.
//
// The runes dropped are the ones DropsFromTitle drops plus the two joiners it
// keeps — the controls and every format character but the prepended
// concatenation marks — reusing those predicates so the rule cannot drift from
// the title rules. The marks are kept because they draw: U+06DD ARABIC END OF
// AYAH is a visible sign, so "Season ۝12" and "Season 12" read apart on screen
// and are not lookalikes (#421). U+FFF9-U+FFFB and the Egyptian hieroglyph
// format controls are format characters outside Default_Ignorable_Code_Point
// as well, but draw nothing of their own, so they are dropped with the rest.
// On top of that it drops the rest of Unicode's
// Default_Ignorable_Code_Point set, see IgnorableBeyondFormat: a combining
// grapheme joiner or a variation selector draws nothing of its own either
// (#413). A title never has them dropped from its interior, where a
// variation selector is real content choosing an emoji's presentation; it
// only counts them as drawing nothing when asking whether anything is left,
// and trims them off its edges (DrawsNothing, #420). The
// Hangul fillers are the exception within that set: most fonts draw them as a
// blank with width, so they count as whitespace here rather than vanishing, and
// "Die" plus U+3164 plus "Anfänge" compares as "Die Anfänge". The blank
// glyphs isBlankGlyph names are read as a space the same way, since the title
// rules count them as drawing nothing and two folders whose titles come out
// identical must compare as lookalikes (#451). Case is
// deliberately left alone: "season 01" and "Season 01" look different, and stay
// an ordinary duplicate.
//
// What is left is put in Unicode canonical form (NFC), because two canonically
// equivalent spellings draw identically: "Anfänge" spelled with "a" plus U+0308
// COMBINING DIAERESIS, as a Mac can write it over SMB, is the precomposed
// "Anfänge" on screen (#406). That also folds the canonical singletons, such as
// the Kelvin sign into K, which Unicode defines as the same character.
// Compatibility folding (NFKC) is deliberately not used: it merges characters
// that look different, such as fullwidth letters or superscripts, and a
// household can tell those apart — see internal/naming's package comment.
//
// EscapeLookalikePath writes out exactly what this folds away, so that the
// claimants it calls lookalikes read apart in the scan report. A rune newly
// dropped or folded here must be escaped there as well;
// escape_internal_test.go's TestEscapeCoversRenderedName sweeps the code space
// to keep the two in step, and FuzzEscapeLookalikePath checks whole paths,
// where runes that are harmless one at a time can interact (#434).
func RenderedName(name string) string {
	// DropsFromTitle spares whitespace controls, so a carriage return survives
	// this map for strings.Fields to turn into the space it draws as, rather
	// than being dropped and gluing "Season\r01" into "Season01" (#399).
	// A Hangul filler is checked before the drop because IgnorableBeyondFormat
	// also matches it; mapped to a space, strings.Fields collapses it below.
	// A blank glyph is read as a space on the same terms (#451).
	dropped := strings.Map(func(r rune) rune {
		if isHangulFiller(r) || isBlankGlyph(r) {
			return ' '
		}

		if DropsFromTitle(r) || IsKeptJoiner(r) || IgnorableBeyondFormat(r) {
			return -1
		}

		return r
	}, name)

	// Normalisation runs after the drop, not before: any dropped rune between a
	// letter and its combining mark, a joiner or a combining grapheme joiner say,
	// blocks composition, so normalising first would leave the pair decomposed
	// once the rune is gone (#413).
	visible := norm.NFC.String(dropped)

	return strings.Join(strings.Fields(visible), " ")
}

// isHangulFiller reports whether r is one of the four Hangul fillers — U+115F
// and U+1160, the choseong and jungseong fillers, U+3164 HANGUL FILLER and
// U+FFA0 HALFWIDTH HANGUL FILLER. Unicode calls them default-ignorable, but
// they are letters most fonts draw as a blank the width of a space, which is
// why U+3164 is the usual stand-in for a space in a spoofed name. No stdlib
// table singles them out, hence the switch.
func isHangulFiller(r rune) bool {
	switch r {
	case 0x115F, 0x1160, 0x3164, 0xFFA0:
		return true
	default:
		return false
	}
}
