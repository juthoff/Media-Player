// Tests for internal/naming.ParseMovie, and the helpers the other external test
// files in this package share.
//
// The package is pure: it takes path strings and returns values, touches no
// filesystem, reads no configuration and holds no clock. So every fixture here
// is a string literal in the table that uses it — there is no testdata
// directory, nothing is staged, and a case is readable end to end without
// looking anywhere else. That is the benefit the scanner bought by handing the
// parsing to a separate package, and testing it this way is what banks it.
//
// Package naming_test: ParseMovie, ParseSeries, the result types and the Reason
// constants are the entire surface, and asserting from outside proves the
// scanner can use them the way it will. Nothing unexported is reached for.
//
// Neither entry point returns an error, so a case asserts on one of two answers
// rather than on a value plus a failure: a ParsedMovie, or an Unmatched saying
// why the path could not be placed. Every case below says which of the two it
// expects.
//
// Scenarios:
//  1. a film whose name carries a bracketed year — checks: ParsedMovie.Title,
//     ParsedMovie.Year, and that no Unmatched came back with it
//  2. a bare trailing number is never read as a year, and a bracketed one is
//     only lifted out when something that renders survives it — checks:
//     ParsedMovie.Title, ParsedMovie.Year, including for a name whose only
//     other content is a kept joiner, or two of them either side of a dash,
//     both of which keep the year as the title and store it with the edge
//     joiners trimmed off (#342, #387), and for a no-break space in the
//     joiner's place or between two of them, which the collapse ahead of the
//     year rule takes care of before the trim ever sees it (#391), and for a
//     Hangul filler in the joiner's place, which keeps the year as the title
//     the same way (#420), as a braille pattern blank there does (#451)
//  3. a name that is already spaced is left alone, nothing is stripped as a
//     release tag, and a trailing dot-segment that is not an extension is kept —
//     checks: ParsedMovie.Title, ParsedMovie.Year
//  4. a bracketed year lifted out of the middle of a name leaves no gap behind —
//     checks: ParsedMovie.Title, ParsedMovie.Year
//  5. a name that leaves no title behind, including one made of nothing but
//     bidi-formatting characters and one made of nothing but the two kept
//     zero-width joiners, which survive stripping but render as nothing
//     (#342), and ones made of nothing but each of the four Hangul fillers, a
//     combining grapheme joiner, a variation selector-16 or -17, two fillers
//     either side of a space, or a filler beside a joiner (#420), and ones
//     made of nothing but a braille pattern blank or a musical null notehead,
//     glyphs that draw as a blank (#451) — checks:
//     Unmatched.Reason, Unmatched.Path, ParsedMovie.Title
//  6. a path that is not below the library root — checks: Unmatched.Reason,
//     Unmatched.Path being empty rather than a piece of a mount point,
//     ParsedMovie.Title
//  7. control and bidi-formatting characters are removed from a title — checks:
//     ParsedMovie.Title, ParsedMovie.Year, over a directional override, a bidi
//     character sitting inside the bracketed year, and the C0, DEL and C1 ends
//     of the control range
//  8. a control character standing between two words still separates them,
//     and does not fool normalizeSeparators into thinking a dotted name
//     already has a space in it — checks: ParsedMovie.Title
//  9. a Unicode format character is removed from a title the same way a bidi
//     one is, the zero-width joiner and non-joiner are the one pair left
//     alone between two letters but trimmed at either end of a title along
//     with the separators they would otherwise shield (#387), a Hangul filler
//     at either end is trimmed the same way, as is a braille pattern blank,
//     which is kept between two letters (#451), a variation selector after a
//     dangling separator goes with it while one after a heart or a kanji is
//     kept as the content it is, before a bracketed year as well (#420), a
//     prepended concatenation mark is kept in a title though it is category Cf
//     while an interlinear annotation anchor beside the year is still dropped
//     (#421), and a Unicode line separator collapses like ordinary whitespace
//     without needing a carve-out — checks: ParsedMovie.Title, ParsedMovie.Year
//  10. a trailing dot-segment counts as an extension on what it scrubs down to
//     rather than on the bytes it arrived as — checks: ParsedMovie.Title,
//     ParsedMovie.Year, over an invalid UTF-8 byte appended right after the
//     real extension (#336) and a kept zero-width joiner appended in the same
//     place (#338), two characters the boundary test charges nothing that
//     the title rules themselves do not remove, and every other rune that
//     draws nothing trailing the same place — a Hangul filler, a variation
//     selector, the combining grapheme joiner, a blank glyph — while a filler
//     ahead of letters in the segment is still measured (#452)
//  11. a whitespace character at the extension boundary that is neither a
//     literal space nor a tab still makes the suffix a spaced one, so the
//     dot-segment is title text rather than an extension — checks:
//     ParsedMovie.Title, ParsedMovie.Year, over a newline, a carriage return
//     and a non-control Unicode space separator (#339), with the tab and the
//     literal space the old test named asserted alongside them
//  12. a name of nothing but a prepended concatenation mark is a title rather
//     than a ReasonNoTitle report, and a mark inside a bracketed year keeps
//     the bracket from reading as a year (#421) — checks: ParsedMovie.Title,
//     ParsedMovie.Year, and that no Unmatched came back
//
// Out of scope:
//   - ParseSeries, which season_test.go drives for the folder shapes and the
//     reasons, and numbering_test.go for the numbering rules.
//   - The walk that produces these paths, which is the scanner's: this package
//     is handed strings and never looks at a disk.
//   - MaxSeasonRelativeStart as a number. numbering_test.go asserts the
//     behaviour at the threshold by deriving its cases from the constant, which
//     is the part of it that can actually be wrong.
//
// TestValidFolderName separately checks ValidFolderName, the exported
// name-shape predicate internal/config uses to validate a numbering
// override's series name — checks: a plain name is accepted, a name
// containing "/" and a name with leading or trailing whitespace are both
// rejected, and an empty name is rejected the same way cleanSegment already
// rejects one.
package naming_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// Fixtures the title-scrubbing and extension-boundary tests exist for, named
// rather than pasted into a case directly — a case that pasted one into a
// string literal would be a case nobody could review and one an editor could
// silently move or drop. Most render as nothing at all or reorder what
// surrounds them, which is exactly why they are dangerous left unnamed; each
// is written here once and referred to by name everywhere else.
//
// Not two classes but several, now that the block covers both title
// scrubbing and the extension-boundary tests it interacts with. The bidi,
// control and other Cf constants (including formatByteOrderMark and
// formatZeroWidthSpace) are runes the package removes outright — bidi ones
// because they reorder how the text around them renders (a title carrying an
// override is shown backwards in every client), the rest as the smaller
// version of the same problem. The two zero-width joiners are one carve-out:
// category Cf too, but kept rather than dropped. arabicNumberSign and
// arabicEndOfAyah are the other, kept because they draw (#421), while
// interlinearAnnotationAnchor, Cf and drawing nothing, is still dropped
// beside them. lineSeparator and
// noBreakSpace are removed by neither rule — both are collapsed the same as an
// ordinary space, because unicode.IsSpace already covers them, and both sit
// outside every control range the control* constants are drawn from.
// replacementChar is usually this package's own output — what a control or
// bidi character, or an invalid UTF-8 byte, is marked or substituted as —
// but a case that uses it as input
// is exercising a name that already carries a genuinely-encoded U+FFFD,
// indistinguishable from either of those once decoded. invalidUTF8Byte is
// none of the above — not a rune this package recognises by category, but a
// single byte that is not valid UTF-8 on its own. precomposedADiaeresis,
// combiningDiaeresis, cyrillicSmallA and heavyBlackHeart are none of these
// either: visible letters, marks and symbols, named only because a case built
// from them is about which encoding of a letter it carries, and an editor that
// normalised a pasted literal would erase exactly that difference. enDash is
// a visible separator, named only so a reviewer cannot read it as a hyphen.
// combiningGraphemeJoiner, variationSelector16, variationSelector17 and the
// four Hangul fillers draw nothing yet are not category Cf, so the title
// rules keep them between letters while the lookalike rule drops them (#413);
// a title made only of them is no title, and one at a title's edge comes off
// with the separators (#420) — except a variation selector after a rune that
// stays, which is content choosing that rune's presentation.
// braillePatternBlank and musicalNullNotehead are not default-ignorable at
// all, but are drawn as a blank, and the title rules treat them as the
// fillers are treated (#451).
const (
	// bidiOverride is U+202E RIGHT-TO-LEFT OVERRIDE, which renders everything
	// after it in reverse until something ends it.
	bidiOverride = string(rune(0x202E))
	// bidiIsolateStart is U+2066 LEFT-TO-RIGHT ISOLATE.
	bidiIsolateStart = string(rune(0x2066))
	// bidiIsolateEnd is U+2069 POP DIRECTIONAL ISOLATE, which closes it.
	bidiIsolateEnd = string(rune(0x2069))
	// bidiRightToLeftMark is U+200F RIGHT-TO-LEFT MARK: bidi formatting that
	// sets a direction without overriding one.
	bidiRightToLeftMark = string(rune(0x200F))
	// bidiArabicLetterMark is U+061C, the one bidi control that sits outside
	// the U+200x and U+206x runs the rest of them are grouped into.
	bidiArabicLetterMark = string(rune(0x061C))
	// controlStartOfHeading is U+0001, one past the start of the C0 range.
	controlStartOfHeading = string(rune(0x0001))
	// controlDelete is U+007F DELETE, which sits between the two control
	// ranges rather than inside either.
	controlDelete = string(rune(0x007F))
	// controlSequenceIntroducer is U+009B, inside the C1 range.
	controlSequenceIntroducer = string(rune(0x009B))
	// controlTab is U+0009 CHARACTER TABULATION. It is a control character and
	// a space at the same time, which is the condition this package leaves
	// alone rather than removing, for every rune that meets it, not only this
	// one: dropping it would weld the words either side of it together, so it
	// is left for the same strings.Fields collapse that already tidies up an
	// ordinary space.
	controlTab = string(rune(0x0009))
	// controlLineFeed is U+000A LINE FEED — a control character and a space
	// like controlTab, but one normalizeSeparators' own "does this name
	// already have a space in it" guard does not check for literally, unlike
	// a tab. It exists to prove that guard sees the name as a household wrote
	// it rather than one already rewritten by this package's own scrubbing.
	controlLineFeed = string(rune(0x000A))
	// controlCarriageReturn is U+000D CARRIAGE RETURN, the third such
	// constant here that is also a space, alongside controlTab and
	// controlLineFeed. It carries no case controlLineFeed does
	// not, and exists for exactly that reason: a boundary test written against
	// the newline by name would pass every case controlLineFeed drives and
	// still misread this one, where a test written against unicode.IsSpace
	// answers both alike (#339).
	controlCarriageReturn = string(rune(0x000D))
	// replacementChar is U+FFFD: what ParseSeries' last-resort title fallback
	// marks a control, bidi, joiner, whitespace or default-ignorable character
	// as (#420), what
	// textsafe.StripControlAndBidi substitutes for an invalid UTF-8 byte, and — used as
	// a case's input rather than only its expected output — a validly-encoded
	// U+FFFD a filename can carry on its own, indistinguishable from either of
	// those once decoded.
	replacementChar = string(rune(0xFFFD))
	// formatZeroWidthSpace is U+200B ZERO WIDTH SPACE: category Cf like the
	// bidi-formatting characters above, but not itself a bidi control — it
	// renders as nothing rather than reordering anything (#311).
	formatZeroWidthSpace = string(rune(0x200B))
	// formatByteOrderMark is U+FEFF ZERO WIDTH NO-BREAK SPACE, better known by
	// its other role as a UTF-8 byte order mark. Also category Cf.
	formatByteOrderMark = string(rune(0xFEFF))
	// zeroWidthNonJoiner is U+200C, category Cf like formatZeroWidthSpace but
	// one carve-out alongside zeroWidthJoiner below, the prepended
	// concatenation marks being the other (#421): ordinary content in
	// scripts such as Persian and several Indic scripts, where removing it
	// corrupts a genuine title rather than defending one.
	zeroWidthNonJoiner = string(rune(0x200C))
	// zeroWidthJoiner is U+200D, zeroWidthNonJoiner's counterpart and the
	// other carve-out.
	zeroWidthJoiner = string(rune(0x200D))
	// lineSeparator is U+2028 LINE SEPARATOR: not category Cf and not
	// unicode.IsControl, so outside what textsafe.StripControlAndBidi itself removes —
	// but unicode.IsSpace all the same, so every title-producing path already
	// collapses it via the ordinary whitespace rules, with no carve-out of
	// its own needed. Collapsing needs something beside it to collapse into,
	// which a series folder named in nothing else does not have: the marking
	// fallback marks it there, one U+FFFD for the one rune, rather than handing
	// back the blank it renders as (#386).
	lineSeparator = string(rune(0x2028))
	// noBreakSpace is U+00A0 NO-BREAK SPACE: like lineSeparator a space by
	// unicode.IsSpace and removed by neither rule — and marked by the series
	// folder's last-resort fallback for the same reason lineSeparator is, when
	// nothing else is in the name (#386) — but unlike every control* constant
	// above not a control character at all. It is what separates a boundary
	// test that asks unicode.IsSpace from one that merely widened a literal
	// list to cover the whitespace controls: the latter answers the newline
	// and carriage-return cases correctly and still misreads this one (#339).
	noBreakSpace = string(rune(0x00A0))
	// ideographicSpace is U+3000 IDEOGRAPHIC SPACE: category Zs like
	// noBreakSpace, but outside Latin-1 rather than in it. It exists so the
	// series folder's marking fallback is shown to ask unicode.IsSpace rather
	// than a literal list of the spaces that happen to sit low in the code
	// space — a list widened only as far as U+00A0 answers noBreakSpace and
	// still hands back a blank tile here (#386).
	ideographicSpace = string(rune(0x3000))
	// precomposedADiaeresis is U+00E4 LATIN SMALL LETTER A WITH DIAERESIS: the
	// single-rune "ä" most clients write, and the form the lookalike rule
	// composes every spelling of it into. Named so that a case pairing it with
	// its decomposed twin cannot be silently normalised into two identical
	// strings by an editor (#406).
	precomposedADiaeresis = string(rune(0x00E4))
	// combiningDiaeresis is U+0308 COMBINING DIAERESIS: the mark a decomposed
	// "ä" carries after its plain "a", the spelling a Mac writes over SMB. It
	// draws exactly like precomposedADiaeresis and sorts below it, so a
	// decomposed season folder or episode file wins the byte tie-break against
	// its composed twin (#406, #419).
	combiningDiaeresis = string(rune(0x0308))
	// cyrillicSmallA is U+0430 CYRILLIC SMALL LETTER A: a homoglyph of Latin
	// "a" with no canonical decomposition, so the library-wide lookalike rule —
	// canonical composition only — deliberately does not count it (#406),
	// while the script check scoped to one episode slot (#439), or to the
	// titles of the folders claiming one season number (#502), does.
	cyrillicSmallA = string(rune(0x0430))
	// cyrillicSmallIe is U+0435 CYRILLIC SMALL LETTER IE, the homoglyph of
	// Latin "e" #439 was reported for.
	cyrillicSmallIe = string(rune(0x0435))
	// cyrillicCapitalEs is U+0421 CYRILLIC CAPITAL LETTER ES, which draws like
	// Latin "C".
	cyrillicCapitalEs = string(rune(0x0421))
	// cyrillicSmallEr is U+0440 CYRILLIC SMALL LETTER ER, which draws like
	// Latin "p". With cyrillicCapitalEs and cyrillicSmallA it spells a title
	// wholly in Cyrillic that draws like "Cap" (#439).
	cyrillicSmallEr = string(rune(0x0440))
	// cyrillicSmallDottedI is U+0456 CYRILLIC SMALL LETTER BYELORUSSIAN-UKRAINIAN
	// I, which draws like Latin "i". Paired with a Latin capital "I" standing in
	// for an "l" it spells a title the positional script comparison alone would
	// not catch, since one of the two differences is within Latin (#439).
	cyrillicSmallDottedI = string(rune(0x0456))
	// combiningAcuteAccent is U+0301 COMBINING ACUTE ACCENT. Cyrillic has no
	// precomposed small ie with an acute, so cyrillicSmallIe followed by it
	// stays two runes after NFC and draws like the one-rune "é": a twin one
	// rune longer than the title it imitates (#439).
	combiningAcuteAccent = string(rune(0x0301))
	// enDash is U+2013 EN DASH, one of the separators trimmed off a title's
	// edges, named so it cannot be mistaken for a hyphen (#429).
	enDash = string(rune(0x2013))
	// combiningGraphemeJoiner is U+034F COMBINING GRAPHEME JOINER: a
	// Default_Ignorable_Code_Point that is category Mn rather than Cf, so the
	// title rules keep it, yet it draws nothing. Spliced between a plain "a"
	// and combiningDiaeresis it blocks canonical composition, so the lookalike
	// rule drops it before composing (#413).
	combiningGraphemeJoiner = string(rune(0x034F))
	// heavyBlackHeart is U+2764 HEAVY BLACK HEART, a symbol drawn as text by
	// default and as an emoji when variationSelector16 follows it.
	heavyBlackHeart = string(rune(0x2764))
	// variationSelector16 is U+FE0F VARIATION SELECTOR-16: draws nothing of
	// its own, so the lookalike rule drops it, but chooses an emoji's
	// presentation, so a title keeps it as content (#413).
	variationSelector16 = string(rune(0xFE0F))
	// variationSelector17 is U+E0100 VARIATION SELECTOR-17, the first of the
	// supplementary (ideographic) selectors: after a kanji it picks one of the
	// glyphs registered for it, and it draws nothing of its own. Outside the
	// Basic Multilingual Plane, so a rule written against the U+FE0x block
	// alone would miss it (#420).
	variationSelector17 = string(rune(0xE0100))
	// hangulChoseongFiller is U+115F HANGUL CHOSEONG FILLER, the first of the
	// four Hangul fillers: a letter (Lo) by category and default-ignorable by
	// property, which textsafe.StripControlAndBidi keeps and which renders as nothing
	// of its own (#420).
	hangulChoseongFiller = string(rune(0x115F))
	// hangulJungseongFiller is U+1160 HANGUL JUNGSEONG FILLER, the second.
	hangulJungseongFiller = string(rune(0x1160))
	// hangulFiller is U+3164 HANGUL FILLER, the usual stand-in for a space in
	// a spoofed name and the rune #420 was reported for: a title of nothing
	// but it rendered as a blank tile.
	hangulFiller = string(rune(0x3164))
	// halfwidthHangulFiller is U+FFA0 HALFWIDTH HANGUL FILLER, hangulFiller's
	// halfwidth form.
	halfwidthHangulFiller = string(rune(0xFFA0))
	// braillePatternBlank is U+2800 BRAILLE PATTERN BLANK, the braille cell with
	// no dots raised: a symbol (So) by category and not default-ignorable by
	// property, so nothing Unicode says marks it as invisible, yet every font
	// that has it draws a blank, and a title of nothing but it rendered as a
	// blank tile (#451).
	braillePatternBlank = string(rune(0x2800))
	// musicalNullNotehead is U+1D159 MUSICAL SYMBOL NULL NOTEHEAD, the other
	// blank glyph the title rules name: a symbol outside the Basic Multilingual
	// Plane that draws nothing, so a rule naming the braille blank alone would
	// index a title of it (#451).
	musicalNullNotehead = string(rune(0x1D159))
	// arabicNumberSign is U+0600 ARABIC NUMBER SIGN, a Prepended_Concatenation_Mark:
	// category Cf like formatZeroWidthSpace, yet it draws a sign spanning the
	// digits after it, so the title rules keep it (#421).
	arabicNumberSign = string(rune(0x0600))
	// arabicEndOfAyah is U+06DD ARABIC END OF AYAH, the ornamented circle a
	// verse number is written inside — another Prepended_Concatenation_Mark,
	// kept for the same reason (#421).
	arabicEndOfAyah = string(rune(0x06DD))
	// interlinearAnnotationAnchor is U+FFF9 INTERLINEAR ANNOTATION ANCHOR:
	// category Cf and no Prepended_Concatenation_Mark, drawing nothing of its
	// own, so the title rules still drop it beside the marks they now keep
	// (#421).
	interlinearAnnotationAnchor = string(rune(0xFFF9))
	// invalidUTF8Byte is a single byte that is not valid UTF-8 on its own —
	// unlike every constant above, it is not a rune textsafe.StripControlAndBidi
	// recognises and drops, but a raw byte strings.Map substitutes U+FFFD for
	// instead (#336). A legacy, non-UTF-8-aware SMB client can leave exactly
	// this kind of byte in a filename.
	invalidUTF8Byte = "\xff"
)

// ptr returns a pointer to v. A release year and an absolute episode number are
// pointers because their absence is a fact this package reports, so building an
// expected result otherwise needs a named variable per field.
func ptr[T any](v T) *T { return &v }

// equalPtr reports whether two optional values agree, counting nil as a value:
// the difference between "the name carried no year" and "the name carried a
// year" is exactly what these fields exist to carry.
func equalPtr[T comparable](got, want *T) bool {
	switch {
	case got == nil && want == nil:
		return true
	case got == nil || want == nil:
		return false
	}

	return *got == *want
}

// showPtr renders an optional value for a failure message.
func showPtr[T any](p *T) string {
	if p == nil {
		return "nil"
	}

	return fmt.Sprintf("%v", *p)
}

// checkUnmatched compares a scan report against an expectation entry by entry,
// order included: the order is part of what ParseSeries promises, and an entry
// in the wrong place is one a person reading the report attributes to another
// file.
func checkUnmatched(t *testing.T, got, want []naming.Unmatched) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("ParseSeries() reported %d unmatched files %v, want %d %v — a file that is "+
			"neither indexed nor reported is one the household never finds out about",
			len(got), got, len(want), want)
	}

	for i := range want {
		if got[i].Path != want[i].Path {
			t.Errorf("Unmatched[%d].Path = %q, want %q — the report is ordered by path, and a "+
				"path in the wrong place is one a person cannot find the file from",
				i, got[i].Path, want[i].Path)
		}
		if got[i].Reason != want[i].Reason {
			t.Errorf("Unmatched[%d].Reason = %q, want %q — the reason is persisted and served to "+
				"clients, so a wrong one tells the household to fix the wrong thing",
				i, got[i].Reason, want[i].Reason)
		}
	}
}

// checkSeriesInvariants asserts what ParseSeries promises for every input,
// whatever the scenario it is called from is about: nothing is dropped, no empty
// season is emitted, and everything comes back in the documented order.
//
// It is called from every scenario that runs ParseSeries, so that a rule
// adjusted in one place cannot quietly break the ordering or lose a path
// somewhere else.
func checkSeriesInvariants(t *testing.T, in []string, series naming.ParsedSeries, unmatched []naming.Unmatched) {
	t.Helper()

	placed := 0
	for i, season := range series.Seasons {
		placed += len(season.Episodes)

		if len(season.Episodes) == 0 {
			t.Errorf("season %d came back with no episodes — a season folder that yielded nothing "+
				"is not emitted at all, so an empty one is a row nothing can be shown under",
				season.Number)
		}
		if i > 0 && series.Seasons[i-1].Number >= season.Number {
			t.Errorf("Seasons[%d].Number = %d follows %d — seasons come back ascending however the "+
				"caller walked the disk, and any other order is one the anchor chain was not "+
				"resolved in", i, season.Number, series.Seasons[i-1].Number)
		}

		for j, episode := range season.Episodes {
			if episode.Path == "" {
				t.Errorf("season %d episode %d came back with an empty Path — the scanner keys a "+
					"media_file row by it, so an empty one reconciles with nothing",
					season.Number, episode.EpisodeNumber)
			}
			if j > 0 && season.Episodes[j-1].EpisodeNumber >= episode.EpisodeNumber {
				t.Errorf("season %d Episodes[%d].EpisodeNumber = %d follows %d — a season's episodes "+
					"come back ascending, which is the order they are watched in",
					season.Number, j, episode.EpisodeNumber, season.Episodes[j-1].EpisodeNumber)
			}
		}
	}

	for i, entry := range unmatched {
		if i > 0 && unmatched[i-1].Path > entry.Path {
			t.Errorf("Unmatched[%d].Path = %q follows %q — the scan report is ordered by path, and "+
				"an unordered one is a list nobody can scan", i, entry.Path, unmatched[i-1].Path)
		}
	}

	if got, want := placed+len(unmatched), len(in); got != want {
		t.Errorf("ParseSeries() accounted for %d of the %d paths handed in (%d indexed, %d "+
			"reported), want all of them — a path that comes back neither way vanishes from the "+
			"library with nothing to notice it", got, want, placed, len(unmatched))
	}
}

// checkParsedSeries compares a whole series tree field by field, so that one
// wrong field does not hide the rest. It is what the full-shape scenario asserts
// with and what the determinism scenario compares two runs by.
func checkParsedSeries(t *testing.T, got, want naming.ParsedSeries) {
	t.Helper()

	if got.FolderName != want.FolderName {
		t.Errorf("ParsedSeries.FolderName = %q, want %q — the folder is the series' natural key, "+
			"so a different one is a different series", got.FolderName, want.FolderName)
	}
	if got.Title != want.Title {
		t.Errorf("ParsedSeries.Title = %q, want %q — the title is the whole of what the index "+
			"knows about a series beyond its files", got.Title, want.Title)
	}
	if !equalPtr(got.Year, want.Year) {
		t.Errorf("ParsedSeries.Year = %s, want %s — a year invented from a title renames the "+
			"series on every scan", showPtr(got.Year), showPtr(want.Year))
	}
	if !slices.Equal(got.WithheldSeasons, want.WithheldSeasons) {
		t.Errorf("ParsedSeries.WithheldSeasons = %v, want %v — the scanner keeps a withheld season's "+
			"rows by this list, so a different one tombstones or keeps the wrong rows (#443)",
			got.WithheldSeasons, want.WithheldSeasons)
	}
	if !slices.Equal(got.WithheldEpisodes, want.WithheldEpisodes) {
		t.Errorf("ParsedSeries.WithheldEpisodes = %v, want %v — the scanner keeps a withheld slot's "+
			"row by this list, so a different one tombstones or keeps the wrong row (#443)",
			got.WithheldEpisodes, want.WithheldEpisodes)
	}

	if len(got.Seasons) != len(want.Seasons) {
		t.Fatalf("ParsedSeries.Seasons has %d entries, want %d — a season folder that yields "+
			"episodes has to be emitted, and one that yields none must not be",
			len(got.Seasons), len(want.Seasons))
	}

	for i := range want.Seasons {
		checkParsedSeason(t, got.Seasons[i], want.Seasons[i])
	}
}

// checkParsedSeason compares one season and every episode below it.
func checkParsedSeason(t *testing.T, got, want naming.ParsedSeason) {
	t.Helper()

	if got.Number != want.Number {
		t.Errorf("ParsedSeason.Number = %d, want %d — the number comes from the folder and nothing "+
			"in a filename overrides it", got.Number, want.Number)
	}
	if got.FolderName != want.FolderName {
		t.Errorf("season %d FolderName = %q, want %q — it is the directory as it is on disk, which "+
			"is what a person has to rename to fix anything", want.Number, got.FolderName, want.FolderName)
	}
	if !equalPtr(got.Title, want.Title) {
		t.Errorf("season %d Title = %s, want %s — whatever the folder carried beyond the number is "+
			"the only season title there is", want.Number, showPtr(got.Title), showPtr(want.Title))
	}
	if got.NumberingMode != want.NumberingMode {
		t.Errorf("season %d NumberingMode = %q, want %q — the mode is stored per season and says "+
			"how every number below it was read, so a wrong one renumbers the whole folder",
			want.Number, got.NumberingMode, want.NumberingMode)
	}

	if len(got.Episodes) != len(want.Episodes) {
		t.Fatalf("season %d has %d episodes, want %d — every file that yielded a number is indexed "+
			"and every one that did not is reported", want.Number, len(got.Episodes), len(want.Episodes))
	}

	for i := range want.Episodes {
		checkParsedEpisode(t, got.Episodes[i], want.Episodes[i])
	}
}

// checkParsedEpisode compares one episode field by field.
func checkParsedEpisode(t *testing.T, got, want naming.ParsedEpisode) {
	t.Helper()

	if got.Path != want.Path {
		t.Errorf("ParsedEpisode.Path = %q, want %q — the path is the scanner's key back to a "+
			"media_file row, so a wrong one attaches the episode to another file", got.Path, want.Path)
	}
	if got.SeasonNumber != want.SeasonNumber {
		t.Errorf("episode %q SeasonNumber = %d, want %d — an episode read on its own has to say "+
			"which season it belongs to", want.Path, got.SeasonNumber, want.SeasonNumber)
	}
	if got.EpisodeNumber != want.EpisodeNumber {
		t.Errorf("episode %q EpisodeNumber = %d, want %d — it is what the index stores and what a "+
			"client orders a season by", want.Path, got.EpisodeNumber, want.EpisodeNumber)
	}
	if !equalPtr(got.AbsoluteNumber, want.AbsoluteNumber) {
		t.Errorf("episode %q AbsoluteNumber = %s, want %s — it is kept only for an absolute season, "+
			"and it is the only record of the number the file actually carried",
			want.Path, showPtr(got.AbsoluteNumber), showPtr(want.AbsoluteNumber))
	}
	if got.Title != want.Title {
		t.Errorf("episode %q Title = %q, want %q — nothing is synthesised from the number, so the "+
			"title is whatever the household wrote or nothing at all", want.Path, got.Title, want.Title)
	}
}

// TestParseMovie checks the film half of the package: one path in, either a
// title and an optional year or a reason it could not be placed. See the file
// header for the scenario list.
func TestParseMovie(t *testing.T) {
	t.Parallel()

	t.Run("a film whose name carries a bracketed year", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				name: "a year in round brackets, which is the spelling the library uses",
				path: "Blade Runner (1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "a year in square brackets",
				path: "Blade Runner [1982].mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "a dotted name, whose separator is the dot rather than the space",
				path: "Blade.Runner.(1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "an underscored name, repaired the same way",
				path: "Blade_Runner_(1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "a year written in front of the title",
				path: "(1982) Blade Runner.mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "two bracketed years, of which the last one wins",
				path: "2001 (Remaster) (1968).mkv",
				want: "2001 (Remaster)",
				year: ptr(1968),
			},
			{
				name: "the earliest year a film can carry",
				path: "Roundhay Garden Scene (1888).mp4",
				want: "Roundhay Garden Scene",
				year: ptr(1888),
			},
			{
				name: "the latest year this parser accepts",
				path: "Zukunftsfilm (2999).mp4",
				want: "Zukunftsfilm",
				year: ptr(2999),
			},
			{
				name: "a German title with no year at all",
				path: "Der Räuber Hotzenplotz.mp4",
				want: "Der Räuber Hotzenplotz",
				year: nil,
			},
			{
				name: "a file with no extension, which is indexed on the caller's say-so",
				path: "Nosferatu (1922)",
				want: "Nosferatu",
				year: ptr(1922),
			},
			{
				name: "a film below a subdirectory of the movie root",
				path: "Klassiker/Metropolis (1927).mp4",
				want: "Metropolis",
				year: ptr(1927),
			},
			{
				// A movie root holds files, so the containing folder is never
				// reached for. Naming the folder well does not rescue a file
				// named badly, which is the documented cost of that choice.
				name: "a film whose folder carries the year its own name does not",
				path: "Blade Runner (1982)/movie.mp4",
				want: "movie",
				year: nil,
			},
			{
				name: "a path that needs cleaning but stays below the root",
				path: "Klassiker/Neu/../Metropolis (1927).mp4",
				want: "Metropolis",
				year: ptr(1927),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year, and
				// that no Unmatched came back alongside them.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film — a name this package can "+
						"read has to be indexed rather than sent to the scan report",
						tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — the title is the whole of what the "+
						"index knows about a film, so a wrong one is a film nobody can find",
						movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s — a year read out of the wrong digits "+
						"is a film relabelled on every scan", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a bare trailing number is never read as a year", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// The deliberate half of the rule: reading the trailing number
				// as a year gets this film wrong on every single scan.
				name: "a title that ends in a year-shaped number",
				path: "Blade Runner 2049.mkv",
				want: "Blade Runner 2049",
				year: nil,
			},
			{
				name: "a title that is nothing but a year-shaped number",
				path: "1917.mkv",
				want: "1917",
				year: nil,
			},
			{
				name: "a dotted scene name whose year is not bracketed",
				path: "Der.Untergang.2004.GERMAN.mkv",
				want: "Der Untergang 2004 GERMAN",
				year: nil,
			},
			{
				name: "a bracketed number from before the oldest surviving film",
				path: "Fundstück (1887).mp4",
				want: "Fundstück (1887)",
				year: nil,
			},
			{
				name: "a bracketed number past the last year this parser accepts",
				path: "Fundstück (3000).mp4",
				want: "Fundstück (3000)",
				year: nil,
			},
			{
				name: "a bracketed two-digit number, which is as likely a disc number",
				path: "Konzert (82).mp4",
				want: "Konzert (82)",
				year: nil,
			},
			{
				name: "a bracketed run of five digits",
				path: "Messung (19825).mp4",
				want: "Messung (19825)",
				year: nil,
			},
			{
				// Lifting the year out would leave no title, and a film indexed
				// under a blank is one nothing can be shown for.
				name: "a name that is nothing but a bracketed year, which keeps it as the title",
				path: "(1982).mp4",
				want: "(1982)",
				year: nil,
			},
			{
				// Two rules in sequence, and the row is worth reading as both.
				// The year rule is unchanged and still measured by what renders
				// rather than by what is left (#342): a kept joiner beside the
				// bracket survives the stripping, but lifting the year out would
				// leave a title that shows as nothing, so the year is declined
				// and stays in the title. What follows it is the trim, which now
				// takes a joiner standing at either end of a title along with
				// the separators it was shielding (#387) — so the joiner and the
				// space come off and what is stored is "(1982)", exactly what
				// "(1982).mp4" on its own stores. Before that, the same name came
				// back spelled with a leading joiner and a space no client could
				// show, sorting apart from its own twin.
				name: "a zero-width joiner beside a bracketed year, which keeps the year and loses the joiner",
				path: zeroWidthJoiner + " (1982).mp4",
				want: "(1982)",
				year: nil,
			},
			{
				// The row that says the trim reaches past the joiner rather
				// than merely dropping one at the very edge: two joiners with a
				// dash wedged between them. Before #387 the outer joiner stopped
				// strings.Trim dead, the dash survived as something visible, and
				// the year was lifted out of a title that then rendered as a
				// lone dash beside Year 1982. Now the trim takes joiner, dash
				// and joiner in one pass, nothing visible is left to keep, and
				// the year stays in the title exactly as for "(1982).mp4".
				name: "a bracketed year behind two joiners and a dash, which is still no title to keep",
				path: zeroWidthJoiner + "-" + zeroWidthJoiner + " (1982).mp4",
				want: "(1982)",
				year: nil,
			},
			{
				// A pin rather than a regression, and worth reading as one. The
				// episode-title counterpart of this row (#391) was a real hole:
				// a no-break space at an edge shielded the dash behind it from
				// a trim whose cutset held only the ASCII space. Here it never
				// was, because parseTitleAndYear normalises the name before the
				// year rule runs and normalizeSeparators ends in the whitespace
				// collapse — so the space is already an ASCII one, or gone, by
				// the time extractYear measures what survives the year. The row
				// stays because that immunity is an ordering, and this is what
				// fails if someone reorders it while the cutset no longer covers
				// the class.
				name: "a no-break space shielding a dash before a bracketed year, which is still no title to keep",
				path: noBreakSpace + "- (1982).mp4",
				want: "(1982)",
				year: nil,
			},
			{
				// The shape extractYear's comment once named as the one only
				// textsafe.VisiblyEmpty caught there: a joiner with a no-break space
				// between it and its twin, held out of the trim's reach by that
				// space. It reached no further than the ordering above lets it,
				// and the trim covers the space now regardless (#391); the year
				// stays in the title exactly as for "(1982).mp4".
				name: "a bracketed year behind two joiners and a no-break space, which is still no title to keep",
				path: zeroWidthJoiner + noBreakSpace + zeroWidthJoiner + " (1982).mp4",
				want: "(1982)",
				year: nil,
			},
			{
				// The joiner row above one class over (#420). A Hangul filler is
				// a letter by category, so the scrub keeps it and the collapse
				// does not take it as whitespace; before textsafe.DrawsNothing named it,
				// it counted as something that survives the year, so "(1982)"
				// was lifted into Year and the film was titled with a filler that
				// draws as a blank. Now it counts for as little as the joiner
				// does: the year stays in the title and the filler comes off the
				// edge, exactly as for "(1982).mp4".
				name: "a Hangul filler beside a bracketed year, which keeps the year and loses the filler",
				path: hangulFiller + " (1982).mp4",
				want: "(1982)",
				year: nil,
			},
			{
				// The filler row above for a blank glyph (#451): a symbol by
				// category, so nothing scrubs or collapses it, and before
				// textsafe.DrawsNothing named it the year was lifted and the film titled
				// with the blank.
				name: "a braille pattern blank beside a bracketed year, which keeps the year and loses the blank",
				path: braillePatternBlank + " (1982).mp4",
				want: "(1982)",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — a number lifted out of a title is a "+
						"film renamed to something its own household would not recognise",
						movie.Title, tc.want)
				}
				// A row that does carry a bracketed year wants nil for the other
				// reason: a year is only lifted when something visible survives
				// removing it (#342), not because the digits are trailing.
				if movie.Year != nil {
					t.Errorf("ParsedMovie.Year = %s, want nil — only a bracketed year counts, "+
						"because a trailing four-digit token is as likely part of the title",
						showPtr(movie.Year))
				}
			})
		}
	})

	t.Run("a name that is already spaced is left alone, and no release tag is stripped", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// The guard that makes the dot rule safe: this name's dots and
				// underscores are punctuation the household meant.
				name: "a name that already has spaces keeps its dots and underscores",
				path: "Mr. Robot - 01_extended.mp4",
				want: "Mr. Robot - 01_extended",
				year: nil,
			},
			{
				name: "release tags are part of the title rather than noise to remove",
				path: "Film.1080p.x264.GERMAN.mkv",
				want: "Film 1080p x264 GERMAN",
				year: nil,
			},
			{
				name: "runs of whitespace are collapsed and the ends trimmed",
				path: "  Doppelte   Leerzeichen  .mkv",
				want: "Doppelte Leerzeichen",
				year: nil,
			},
			{
				// An accepted cost of repairing dotted names: an abbreviation
				// written without spaces cannot be told from a dotted title.
				name: "an abbreviation written with dots and no spaces is spaced out",
				path: "S.W.A.T..mkv",
				want: "S W A T",
				year: nil,
			},
			{
				name: "a colon inside a title survives, being trimmed only at the ends",
				path: "Solaris: Der Planet.mp4",
				want: "Solaris: Der Planet",
				year: nil,
			},
			{
				// A trailing dot-segment is only an extension when it is short
				// and unspaced. Without that bound this name loses its surname,
				// and no parser can tell an extension from a title by position.
				name: "a dot followed by a space, which is punctuation rather than an extension",
				path: "Mr. Robot",
				want: "Mr. Robot",
				year: nil,
			},
			{
				name: "a trailing dot-segment too long to be an extension",
				path: "Der Film.dokumentation",
				want: "Der Film.dokumentation",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — an allowlist of tags to strip is a "+
						"list that is never finished, and a wrong entry mutilates a real title",
						movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a bracketed year lifted out of the middle of a name leaves no gap behind", func(t *testing.T) {
		t.Parallel()

		// The ordinary name carries its year last, where whatever the removal
		// leaves is trimmed off the end and nothing shows. These are the names
		// where it is not last: the year is replaced by a space and sits between
		// two it was already surrounded by, and only a second collapse after the
		// removal keeps that out of a string clients render as a display title.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				name: "a year between the title and an edition",
				path: "Film (1982) Directors Cut.mkv",
				want: "Film Directors Cut",
				year: ptr(1982),
			},
			{
				name: "a dotted scene name whose bracketed year sits in the middle",
				path: "Der.Untergang.(2004).GERMAN.mkv",
				want: "Der Untergang GERMAN",
				year: ptr(2004),
			},
			{
				name: "a bracketed year followed by another bracketed word",
				path: "Film [1982] (Extended).mkv",
				want: "Film (Extended)",
				year: ptr(1982),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — the title is served as it is stored, "+
						"so whatever whitespace it comes out with is what a client renders",
						movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a name that leaves no title behind is reported instead of yielding a film", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name     string
			path     string
			wantPath string
		}{
			{
				name:     "a name that is nothing but an extension",
				path:     ".mp4",
				wantPath: ".mp4",
			},
			{
				name:     "a name that is nothing but an extension, below a subdirectory",
				path:     "Extras/.mkv",
				wantPath: "Extras/.mkv",
			},
			{
				name:     "a name that is nothing but separators",
				path:     " - .mp4",
				wantPath: " - .mp4",
			},
			{
				name:     "a name of separators with nothing between them",
				path:     "- -.mp4",
				wantPath: "- -.mp4",
			},
			{
				name:     "a name whose dots and underscores tidy away to nothing",
				path:     "._.mkv",
				wantPath: "._.mkv",
			},
			{
				// Not a household typo but a name chosen by whoever has write
				// access to the shared drive. Nothing survives the overrides
				// being removed, and a film indexed under characters that
				// render as nothing is one no client can show a row for.
				name:     "a name that is nothing but directional overrides",
				path:     bidiOverride + bidiOverride + ".mp4",
				wantPath: bidiOverride + bidiOverride + ".mp4",
			},
			{
				// #336: dot == 0 short-circuits before scrubExtensionBoundary ever
				// runs, so this is reported the same as a name that is
				// nothing but an extension — the rescue direction has a
				// floor, and this is it.
				name:     "a name that is nothing but invalid UTF-8 bytes after the dot",
				path:     "." + invalidUTF8Byte + invalidUTF8Byte,
				wantPath: "." + invalidUTF8Byte + invalidUTF8Byte,
			},
			{
				// #342: the one invisible character the title rules keep. The
				// joiner is real content beside a letter, so textsafe.StripControlAndBidi
				// leaves it alone and ".mp4" is stripped as an ordinary
				// extension — which used to leave a title of one joiner: a
				// non-empty string that renders as nothing, indexed as though
				// it were a film. The dot sits at byte 3 here, past the joiner,
				// so this is not the dot == 0 floor the case above pins; the
				// stem survives every scrub and has to be refused for what it
				// shows rather than for what it holds.
				name:     "a name that is nothing but a zero-width joiner",
				path:     zeroWidthJoiner + ".mp4",
				wantPath: zeroWidthJoiner + ".mp4",
			},
			{
				// The other half of the same carve-out, by the same route: a fix
				// naming only U+200D would pass the case above and still index
				// this one under nothing.
				name:     "a name that is nothing but a zero-width non-joiner",
				path:     zeroWidthNonJoiner + ".mp4",
				wantPath: zeroWidthNonJoiner + ".mp4",
			},
			{
				// The dot-segment is only a joiner, which scrubs to nothing at
				// the extension boundary and so is not an extension; the dot is
				// then read as a separator and becomes a space between two
				// joiners. What reaches the refusal is "joiner space joiner" —
				// a title with a real space in it that still shows nothing, and
				// the reason the test asks about whitespace as well as joiners.
				name:     "two joiners with a dot between them",
				path:     zeroWidthJoiner + "." + zeroWidthNonJoiner,
				wantPath: zeroWidthJoiner + "." + zeroWidthNonJoiner,
			},
			{
				// The #420 report: a Hangul filler is a letter by category, so
				// no scrub removes it and no whitespace collapse takes it, and a
				// film titled with it alone rendered as a blank tile. It draws
				// nothing of its own, so the trim takes it off and nothing is
				// left to index.
				name:     "a name that is nothing but a Hangul filler",
				path:     hangulFiller + ".mp4",
				wantPath: hangulFiller + ".mp4",
			},
			{
				// The other three fillers, one row each: a fix naming U+3164
				// alone would pass the row above and still index these.
				name:     "a name that is nothing but a Hangul choseong filler",
				path:     hangulChoseongFiller + ".mp4",
				wantPath: hangulChoseongFiller + ".mp4",
			},
			{
				name:     "a name that is nothing but a Hangul jungseong filler",
				path:     hangulJungseongFiller + ".mp4",
				wantPath: hangulJungseongFiller + ".mp4",
			},
			{
				name:     "a name that is nothing but a halfwidth Hangul filler",
				path:     halfwidthHangulFiller + ".mp4",
				wantPath: halfwidthHangulFiller + ".mp4",
			},
			{
				// The rest of the default-ignorables outside category Cf, which
				// textsafe.DrawsNothing names alongside the fillers: category Mn, kept by
				// the scrub, and nothing to draw with no letter to sit on.
				name:     "a name that is nothing but a combining grapheme joiner",
				path:     combiningGraphemeJoiner + ".mp4",
				wantPath: combiningGraphemeJoiner + ".mp4",
			},
			{
				// A variation selector with nothing in front of it selects
				// nothing, so the left edge takes it like any other rune that
				// draws nothing.
				name:     "a name that is nothing but a variation selector-16",
				path:     variationSelector16 + ".mp4",
				wantPath: variationSelector16 + ".mp4",
			},
			{
				// Outside the Basic Multilingual Plane: a rule written against
				// the U+FE0x block alone would index this one.
				name:     "a name that is nothing but a variation selector-17",
				path:     variationSelector17 + ".mp4",
				wantPath: variationSelector17 + ".mp4",
			},
			{
				// A real space between two fillers: the name is already spaced,
				// so nothing rewrites it, and the space survives the collapse as
				// a single one — "filler space filler" has to trim away whole,
				// in one pass across both classes.
				name:     "two Hangul fillers with a space between them",
				path:     hangulFiller + " " + hangulFiller + ".mp4",
				wantPath: hangulFiller + " " + hangulFiller + ".mp4",
			},
			{
				// Two classes textsafe.DrawsNothing names, side by side: neither may
				// shield the other from the trim.
				name:     "a Hangul filler beside a zero-width joiner",
				path:     hangulFiller + zeroWidthJoiner + ".mp4",
				wantPath: hangulFiller + zeroWidthJoiner + ".mp4",
			},
			{
				// The #451 report: not default-ignorable, so no rule built on
				// that property sees it, yet drawn as a blank, and a film titled
				// with it alone rendered as a blank tile.
				name:     "a name that is nothing but a braille pattern blank",
				path:     braillePatternBlank + ".mp4",
				wantPath: braillePatternBlank + ".mp4",
			},
			{
				// The other blank glyph, outside the Basic Multilingual Plane: a
				// fix naming U+2800 alone would pass the row above and still
				// index this.
				name:     "a name that is nothing but a musical null notehead",
				path:     musicalNullNotehead + ".mp4",
				wantPath: musicalNullNotehead + ".mp4",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Unmatched.Reason, Unmatched.Path, and that
				// ParsedMovie came back with no title.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched == nil {
					t.Fatalf("ParseMovie(%q) = %+v, want it reported — a film indexed under a blank "+
						"title is one no client can render a row for", tc.path, movie)
				}
				if unmatched.Reason != naming.ReasonNoTitle {
					t.Errorf("Unmatched.Reason = %q, want %q — the reason is what tells the "+
						"household which file to rename", unmatched.Reason, naming.ReasonNoTitle)
				}
				if unmatched.Path != tc.wantPath {
					t.Errorf("Unmatched.Path = %q, want %q — the path relative to the library root "+
						"is how a person finds the file the report is about",
						unmatched.Path, tc.wantPath)
				}
				if movie.Title != "" {
					t.Errorf("ParsedMovie.Title = %q, want the zero value — exactly one of the two "+
						"results is meaningful, and a caller reading both would index this file "+
						"twice", movie.Title)
				}
			})
		}
	})

	t.Run("a path that is not below the library root is refused rather than repaired", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
		}{
			{
				name: "an absolute path, which is what a mount point reaches",
				path: "/mnt/media/Filme/Blade Runner (1982).mkv",
			},
			{
				name: "a path climbing out of the root",
				path: "../Blade Runner (1982).mkv",
			},
			{
				name: "a path that climbs out and back in again",
				path: "../Filme/Blade Runner (1982).mkv",
			},
			{
				name: "the parent directory on its own",
				path: "..",
			},
			{
				name: "a path whose cleaning cancels out to the root itself",
				path: "Filme/..",
			},
			{
				name: "the root itself",
				path: ".",
			},
			{
				name: "the empty string, which is what an unset field reads as",
				path: "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Unmatched.Reason, Unmatched.Path being
				// empty, and that ParsedMovie came back with no title.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched == nil {
					t.Fatalf("ParseMovie(%q) = %+v, want it refused — a path that is not below the "+
						"library root is one the index must not be able to reach", tc.path, movie)
				}
				if unmatched.Reason != naming.ReasonPathNotRelative {
					t.Errorf("Unmatched.Reason = %q, want %q",
						unmatched.Reason, naming.ReasonPathNotRelative)
				}
				if unmatched.Path != "" {
					t.Errorf("Unmatched.Path = %q, want the empty string — not even the base name "+
						"is kept, because any part of a path like this is a piece of a mount point "+
						"in a row that is served to clients, and the reason already says what "+
						"happened", unmatched.Path)
				}
				if movie.Title != "" {
					t.Errorf("ParsedMovie.Title = %q, want the zero value", movie.Title)
				}
			})
		}
	})

	t.Run("control and bidi-formatting characters are removed from a title", func(t *testing.T) {
		t.Parallel()

		// The one thing taken out of a title rather than kept. Everywhere else
		// this package refuses to rewrite what a household wrote — no release
		// tag stripped, no word recased — but a filename is chosen by whoever
		// can write to the shared drive, not only by the household, and a
		// directional override reorders how the rest of the title renders in
		// every client that shows it. None of these characters carries any of
		// the title, so removing them mutilates nothing anybody meant to type.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				name: "a directional override in the middle of a title",
				path: "Blade " + bidiOverride + "Runner (1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "a directional override in front of the whole name",
				path: bidiOverride + "Blade Runner (1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The ordering case. The bracketed-year probe is a fixed-width
				// scan from the opening bracket, so an override sitting between
				// the digits pushes the closing bracket three bytes out of
				// reach: scrubbing after extraction rather than before would
				// lose the year silently and leave the override in the title
				// as well.
				name: "a directional override inside the bracketed year",
				path: "Blade Runner (19" + bidiOverride + "82).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "an isolate pair wrapped around the title",
				path: bidiIsolateStart + "Tatort" + bidiIsolateEnd + " (1970).mp4",
				want: "Tatort",
				year: ptr(1970),
			},
			{
				name: "a right-to-left mark, which is bidi formatting without an override",
				path: "Der Untergang" + bidiRightToLeftMark + " (2004).mkv",
				want: "Der Untergang",
				year: ptr(2004),
			},
			{
				name: "an Arabic letter mark, which sits outside the block the others are in",
				path: "Film" + bidiArabicLetterMark + " (1982).mkv",
				want: "Film",
				year: ptr(1982),
			},
			{
				name: "a C0 control character between two words",
				path: "Der" + controlStartOfHeading + " Untergang (2004).mkv",
				want: "Der Untergang",
				year: ptr(2004),
			},
			{
				// Removed before the dotted name is repaired as well as before
				// the year is lifted, so the separator rule sees the name the
				// household typed rather than one with a hole in it.
				name: "a C0 control character inside a dotted name",
				path: "Blade.Runner." + controlStartOfHeading + "(1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "the delete character, which sits between the two control ranges",
				path: "Metropolis" + controlDelete + " (1927).mp4",
				want: "Metropolis",
				year: ptr(1927),
			},
			{
				name: "a C1 control character",
				path: "Nosferatu" + controlSequenceIntroducer + " (1922).mp4",
				want: "Nosferatu",
				year: ptr(1922),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film — a name carrying a character "+
						"nothing renders is still a film, and refusing it would hide the file rather "+
						"than clean it", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — the title is served as it is stored "+
						"and rendered as it is served, so a directional override left in it reorders "+
						"the title in every client that shows it", movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s — the scrubbing runs before the year is "+
						"lifted out, so a character hidden between the digits must not be able to "+
						"cost the film its year", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("Unicode format characters, the joiner carve-out, and a line separator", func(t *testing.T) {
		t.Parallel()

		// See scenario 9 in the file header.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				name: "a zero-width space, category Cf like a bidi character but not itself bidi",
				path: "Blade" + formatZeroWidthSpace + "Runner (1982).mkv",
				want: "BladeRunner",
				year: ptr(1982),
			},
			{
				name: "a byte order mark leading the whole name",
				path: formatByteOrderMark + "Metropolis (1927).mp4",
				want: "Metropolis",
				year: ptr(1927),
			},
			{
				// #312: stripExtension only recognises a trailing dot-segment as
				// an extension when it is at most maxExtensionLength bytes.
				// Scrubbing has to run before stripExtension sees this name, or
				// the character pushes "mp4" past that bound and the literal
				// ".mp4" text is folded into the title instead of being removed.
				name: "a directional override appended right after the real extension",
				path: "Blade Runner (1982).mp4" + bidiOverride,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// Declined by this scrubbing even though it is category Cf too, as
				// are the prepended concatenation marks (#421): stripping it would
				// corrupt a genuine title in a script that relies on it to join or
				// separate two glyphs.
				name: "a zero-width non-joiner, kept rather than stripped",
				path: "Blade" + zeroWidthNonJoiner + "Runner (1982).mkv",
				want: "Blade" + zeroWidthNonJoiner + "Runner",
				year: ptr(1982),
			},
			{
				name: "a zero-width joiner, kept rather than stripped",
				path: "Blade" + zeroWidthJoiner + "Runner (1982).mkv",
				want: "Blade" + zeroWidthJoiner + "Runner",
				year: ptr(1982),
			},
			{
				// Kept between two letters, trimmed at an edge (#387). The
				// joiner here leads the whole name, with the separators a
				// household typed behind it: strings.Trim stopped at the joiner
				// and handed back a title beginning " - ", so the film sorted
				// under a space and showed a dash before its own name. A joiner
				// at the edge of a title has a neighbour on one side only, joins
				// nothing and renders as nothing, so it comes off with the
				// separators and no word is lost — which is exactly what the row
				// above still proves for the joiner that does have a letter
				// either side of it.
				name: "a leading zero-width joiner shielding the separators behind it",
				path: zeroWidthJoiner + " - Blade Runner (1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The other end, which is the other end TrimFunc works from: a
				// joiner trailing the title, between the dangling separator and
				// the bracketed year that is about to be lifted out. The year
				// half is what makes this more than a mirror image — the trim
				// runs over what removing the year left behind, so a joiner that
				// survived it would spell the film "Blade Runner -" while still
				// reporting 1982.
				name: "a trailing zero-width joiner between the separator and the year",
				path: "Blade Runner - " + zeroWidthJoiner + " (1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The joiner rows above, one class over (#420): a Hangul filler
				// after a dangling separator draws nothing, and left standing it
				// shielded the dash and the spaces in front of it from the trim.
				name: "a trailing Hangul filler shielding the separator in front of it",
				path: "Der Wald - " + hangulFiller + ".mp4",
				want: "Der Wald",
				year: nil,
			},
			{
				name: "a leading Hangul filler shielding the separator behind it",
				path: hangulFiller + " - Der Wald.mp4",
				want: "Der Wald",
				year: nil,
			},
			{
				// The filler rows above for a blank glyph (#451): left standing
				// it shielded the separator from the trim the same way.
				name: "a trailing braille pattern blank shielding the separator in front of it",
				path: "Der Wald - " + braillePatternBlank + ".mp4",
				want: "Der Wald",
				year: nil,
			},
			{
				name: "a leading braille pattern blank shielding the separator behind it",
				path: braillePatternBlank + " - Der Wald.mp4",
				want: "Der Wald",
				year: nil,
			},
			{
				// The guard on the two rows above: the trim takes the blank at an
				// edge only, and between two letters it is left as written, as a
				// filler or a joiner there is.
				name: "a braille pattern blank between two letters, kept as written",
				path: "Der" + braillePatternBlank + "Wald.mp4",
				want: "Der" + braillePatternBlank + "Wald",
				year: nil,
			},
			{
				// The right edge takes a variation selector only together with
				// the rune it modifies, and only when that rune is coming off
				// anyway: a dash is, so the selector goes with it.
				name: "a variation selector-16 after a dangling separator",
				path: "Der Wald -" + variationSelector16 + ".mp4",
				want: "Der Wald",
				year: nil,
			},
			{
				// The guard on the row above: the heart stays, so the selector
				// that turns it into the emoji stays with it. A cutset that
				// simply took every textsafe.DrawsNothing rune off the right would store
				// the text-style heart instead.
				name: "a variation selector-16 after a heart, kept as its emoji form",
				path: "Herz " + heavyBlackHeart + variationSelector16 + ".mp4",
				want: "Herz " + heavyBlackHeart + variationSelector16,
				year: nil,
			},
			{
				// The same guard outside the Basic Multilingual Plane: an
				// ideographic selector after a kanji picks the glyph the household
				// meant, and is content rather than an invisible edge.
				name: "a variation selector-17 after a kanji at the end of the title",
				path: "Tokio 葛" + variationSelector17 + ".mp4",
				want: "Tokio 葛" + variationSelector17,
				year: nil,
			},
			{
				// The emoji form survives the year rule too: the trim runs over
				// what lifting "(2020)" left behind, and the space it leaves goes
				// while the selector after the heart stays.
				name: "a variation selector-16 after a heart, before a bracketed year",
				path: "Herz " + heavyBlackHeart + variationSelector16 + " (2020).mp4",
				want: "Herz " + heavyBlackHeart + variationSelector16,
				year: ptr(2020),
			},
			{
				// #421: category Cf like the zero-width space above, but the end
				// of ayah draws the ornament a verse number sits inside. Dropping
				// it, as the blanket Cf removal once did, stored "Sura 12" — a
				// title spelled differently from the one every client was shown
				// on the share.
				name: "an Arabic end of ayah before a verse number, kept as the sign it draws",
				path: "Sura " + arabicEndOfAyah + "12.mp4",
				want: "Sura " + arabicEndOfAyah + "12",
				year: nil,
			},
			{
				// The guard on the row above: an interlinear annotation anchor is
				// category Cf as well, but draws nothing, so it is still removed —
				// and removed before the year rule runs, so the bracket after it
				// still lifts out as a year.
				name: "an interlinear annotation anchor before a bracketed year, still dropped",
				path: "Metropolis" + interlinearAnnotationAnchor + " (1927).mp4",
				want: "Metropolis",
				year: ptr(1927),
			},
			{
				// Not category Cf and not unicode.IsControl, so this is not
				// textsafe.StripControlAndBidi's doing at all — it is unicode.IsSpace,
				// which normalizeSeparators/strings.Fields already collapse the
				// same as an ordinary space between two words.
				name: "a Unicode line separator, already collapsed as whitespace",
				path: "Blade" + lineSeparator + "Runner (1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q", movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a prepended concatenation mark on its own or inside a bracketed year", func(t *testing.T) {
		t.Parallel()

		// See scenario 12 in the file header. Each row is a name whose answer
		// changed when #421 stopped dropping the marks: before it, the mark was
		// gone before any title rule looked, so these names answered exactly as
		// they would have without it.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// Once reported as ReasonNoTitle, the mark having scrubbed away
				// to nothing. It draws, so it is the title, the same way a name
				// of one ordinary symbol is.
				name: "a name that is nothing but an Arabic end of ayah",
				path: arabicEndOfAyah + ".mp4",
				want: arabicEndOfAyah,
				year: nil,
			},
			{
				name: "a name that is nothing but an Arabic number sign",
				path: arabicNumberSign + ".mp4",
				want: arabicNumberSign,
				year: nil,
			},
			{
				// Once read as "(1982)" with the mark dropped. The mark now stands
				// between the bracket and the digits, so the fixed-width year
				// probe finds no year there and the whole bracket stays in the
				// title as written. A number sign in front of the digits says the
				// bracket holds a number, which is a fair reason not to read it as
				// a release year.
				name: "an Arabic number sign inside a bracketed year, which is not lifted",
				path: "(" + arabicNumberSign + "1982).mp4",
				want: "(" + arabicNumberSign + "1982)",
				year: nil,
			},
			{
				// The same with a title in front, where before #421 the year was
				// lifted and the film stored as "Film" with Year 1982.
				name: "an Arabic number sign inside a bracketed year after a title",
				path: "Film (" + arabicNumberSign + "1982).mp4",
				want: "Film (" + arabicNumberSign + "1982)",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year, and
				// that no Unmatched came back alongside them.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film — the mark draws, so the name "+
						"has a title a client can show", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — a mark that draws is title content, "+
						"and a title stored without it is not the one the household sees on the share",
						movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s — the mark sits between the bracket and "+
						"the digits, so the bracket is not a year", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("an invalid UTF-8 byte at the extension boundary, the accepted #336 tradeoff", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// The leak #336 fixes: a real extension immediately followed
				// by one invalid UTF-8 byte, left behind by exactly the kind
				// of legacy, non-UTF-8-aware SMB client stripExtension's own
				// doc names. scrubExtensionBoundary charges the byte nothing, so the
				// extension is recognised and the year still comes out
				// alongside it.
				name: "an invalid byte right after the real extension",
				path: "Blade Runner (1982).mp4" + invalidUTF8Byte,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The bound the fix relies on: a suffix that drops to exactly
				// maxExtensionLength once its one invalid byte is removed is
				// still recognised — proof the byte is charged nothing rather
				// than acting as an outright veto on the suffix.
				name: "a suffix dropping to exactly the extension-length bound",
				path: "Blade Runner (1982).mpeg2" + invalidUTF8Byte,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The opposite-facing side of the same fix on the film path:
				// a dot-segment that is nothing but invalid bytes — what
				// could equally be a short legacy-encoded title tail — drops
				// to empty, and an empty result no longer counts as an
				// extension, so it survives as title text instead. No year
				// to lift out here, unlike the two cases above.
				name: "invalid UTF-8 bytes as the only dot-segment, read as title text",
				path: "Der Räuber Hotzenplotz." + invalidUTF8Byte + invalidUTF8Byte,
				want: "Der Räuber Hotzenplotz." + replacementChar + replacementChar,
				year: nil,
			},
			{
				// The load-bearing case for this whole fix, not just an
				// extra one: ParseMovie pre-scrubs the whole base with
				// textsafe.StripControlAndBidi before stripExtension ever runs, so
				// by the time scrubExtensionBoundary looks at this suffix,
				// the raw invalid byte from the case above has already
				// become a validly-encoded U+FFFD.
				// scrubExtensionBoundary cannot tell that origin apart from
				// a name that carried a genuine U+FFFD from the start — both
				// decode to the same rune — so this proves the fix reaches
				// ParseMovie by relying on exactly that non-distinction,
				// using a U+FFFD the name carries with no corruption
				// involved at all.
				name: "a replacement character the name already carried, at the extension boundary",
				path: "Blade Runner (1982).mp4" + replacementChar,
				want: "Blade Runner",
				year: ptr(1982),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q", movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a kept zero-width joiner at the extension boundary, the one place it is not kept", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// The leak #338 closes, and the one #336 left open behind it.
				// U+200D is one of the two runes textsafe.StripControlAndBidi
				// deliberately declines to drop, so ParseMovie's own
				// textsafe.StripControlAndBidi pre-scrub hands stripExtension the
				// joiner intact and the raw suffix is "mp4" plus the
				// joiner's three bytes — 6, one past maxExtensionLength —
				// which used to fold the literal ".mp4" text into the title.
				// scrubExtensionBoundary now charges the joiner nothing, the
				// same as a dropped control character (#312/#334) and the
				// same as an invalid byte (#336), so the extension is
				// recognised and the year still comes out alongside it.
				name: "a zero-width joiner right after the real extension",
				path: "Blade Runner (1982).mp4" + zeroWidthJoiner,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// U+200C is the other half of the same carve-out and reaches
				// the boundary by the same route, so it has to be charged
				// nothing by the same rule: a fix naming only U+200D would pass
				// the case above and still leak ".mkv" here.
				name: "a zero-width non-joiner right after the real extension",
				path: "Blade Runner (1982).mkv" + zeroWidthNonJoiner,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The bound the fix relies on, the counterpart of #336's own:
				// "mpeg2" is 8 raw bytes with the joiner and exactly
				// maxExtensionLength without it, so recognising it proves the
				// joiner is charged a length (zero) rather than acting as an
				// outright veto on the suffix — the carve-out lives in what the
				// length is measured on, not in a special case for whatever
				// rune happens to trail the suffix.
				name: "a joiner suffix dropping to exactly the extension-length bound",
				path: "Blade Runner (1982).mpeg2" + zeroWidthJoiner,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The opposite-facing side of the same carve-out, and the case
				// that says how narrow it is: a dot-segment of nothing but a
				// joiner scrubs to empty, an empty suffix is not an extension
				// (stripExtension's non-empty requirement), so the segment
				// survives as title text rather than being taken off as one.
				// Same shape and same reason as #336's "invalid bytes as the
				// only dot-segment" case above — the boundary carve-out decides
				// what counts as an extension, never what a title is spelled
				// with. What the title is then spelled with is the trim's to
				// say, and it now has a second thing to do here: the joiner is
				// at the end of the title, so it comes off with the dot it had
				// been shielding from the separator trim (#387). Two rules, one
				// row, and each is still doing only its own half — the segment
				// reaches the title because it is not an extension, and leaves
				// it again because it renders as nothing at an edge. No year to
				// lift out here.
				name: "a non-joiner as the only dot-segment, read as title text, then trimmed as a dangling edge",
				path: "Der Räuber Hotzenplotz." + zeroWidthNonJoiner,
				want: "Der Räuber Hotzenplotz",
				year: nil,
			},
			{
				// #336 and #338 compose rather than each rescuing only a suffix
				// the other has not touched. By the time scrubExtensionBoundary
				// sees this one, ParseMovie's pre-scrub has substituted U+FFFD
				// for the invalid byte and left the joiner exactly as it was,
				// and both are charged nothing in the same pass — "mp4" plus
				// six raw bytes, three scrubbed. A fix that dropped only the
				// last rune of a suffix, rather than every rune of either class
				// anywhere in it, would leak ".mp4" here while passing every
				// case above.
				name: "a joiner and an invalid byte at the same boundary",
				path: "Blade Runner (1982).mp4" + zeroWidthJoiner + invalidUTF8Byte,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// The accepted cost of the fix, pinned rather than left to
				// drift: charging a joiner nothing widens what counts as an
				// extension for genuine script content too, not only for a
				// real extension trailing corruption. "ب" + zeroWidthNonJoiner
				// + "ی" is a real two-letter Persian word joined by a ZWNJ —
				// 7 raw bytes, but 4 once the joiner is charged nothing — so
				// it now reads as an extension and is stripped, the same as
				// "mp3\xdf" already can't be told apart from a corrupted
				// title fragment (stripExtension's own doc). Unreachable
				// through the scanner's own walk in practice, since its
				// extension allow-list never hands this package a suffix
				// like this one — see stripExtension's doc for why that
				// makes this an accepted trade rather than a live leak.
				name: "a genuine joined word as the whole suffix, the accepted #338 tradeoff",
				path: "فیلم.ب" + zeroWidthNonJoiner + "ی",
				want: "فیلم",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q", movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a rune that draws nothing at the extension boundary, charged nothing like a joiner", func(t *testing.T) {
		t.Parallel()

		// #452. The joiner carve-out (#338) covered the two Cf runes
		// textsafe.StripControlAndBidi keeps, but the title rules know a wider set that
		// draws nothing and is not Cf — the Hangul fillers, the variation
		// selectors, the combining grapheme joiner, and the blank glyphs — and
		// every one of them survives the pre-scrub and used to be measured at
		// the boundary, pushing a real extension past maxExtensionLength and
		// into the title. Only a trailing run of them is discounted.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// #452's own rune: U+3164 is a letter by category, so nothing
				// upstream removes it, and "mp4" plus its three bytes is one
				// past the bound.
				name: "a Hangul filler right after the real extension",
				path: "Blade Runner (1982).mp4" + hangulFiller,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// #452: a supplementary-plane variation selector, four bytes on
				// its own, so a rule written against the U+FE0x block alone
				// would leak ".mp4" here.
				name: "a supplementary variation selector right after the real extension",
				path: "Blade Runner (1982).mp4" + variationSelector17,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// #452: the braille blank is not default-ignorable, only drawn
				// empty (#451), so a fix keyed on the Unicode property would
				// miss it.
				name: "a braille pattern blank right after the real extension",
				path: "Blade Runner (1982).mp4" + braillePatternBlank,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// #452: the other blank glyph #451 names, outside the Basic
				// Multilingual Plane, so naming the braille blank alone is not
				// enough.
				name: "a musical null notehead right after the real extension",
				path: "Blade Runner (1982).mp4" + musicalNullNotehead,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// #452 at the bound: "mpeg2" is exactly maxExtensionLength once
				// the combining grapheme joiner's two bytes are charged nothing,
				// so recognising it proves the rune costs zero rather than the
				// length test being dropped.
				name: "a combining grapheme joiner suffix dropping to exactly the extension-length bound",
				path: "Blade Runner (1982).mpeg2" + combiningGraphemeJoiner,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// #452: the same bound with the rune the issue was reported for.
				name: "a Hangul filler suffix dropping to exactly the extension-length bound",
				path: "Blade Runner (1982).mpeg2" + hangulFiller,
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				// #452: a dot-segment of nothing but a filler scrubs to empty,
				// and an empty suffix is not an extension, so the segment is
				// title text and the trim takes the filler and the dot off its
				// end — the same answer the non-joiner gets in #338's block.
				name: "a Hangul filler as the only dot-segment, read as title text, then trimmed as a dangling edge",
				path: "Der Räuber Hotzenplotz." + hangulFiller,
				want: "Der Räuber Hotzenplotz",
				year: nil,
			},
			{
				// #452 charges nothing only for what trails the suffix. A filler
				// typed as a stand-in for the space after a dot sits ahead of
				// "Rob", so it is still measured and the segment stays title
				// text; dropping it anywhere in the suffix would read "Rob" as
				// a three-byte extension and title the film "Mr".
				name: "a Hangul filler standing in for the space after a dot, still title text",
				path: "Mr." + hangulFiller + "Rob",
				want: "Mr " + hangulFiller + "Rob",
				year: nil,
			},
			{
				// The same filler between two runs of letters: only a trailing
				// run is discounted, so this six-byte segment stays too long
				// for an extension (#452).
				name: "a Hangul filler inside a short dot-segment, not trailing it",
				path: "Blade Runner (1982).mp" + hangulFiller + "4",
				want: "Blade Runner .mp" + hangulFiller + "4",
				year: ptr(1982),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q", movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a whitespace character at the extension boundary that is not a space or a tab", func(t *testing.T) {
		t.Parallel()

		// #339. stripExtension's last test asks whether the scrubbed suffix is
		// spaced, and a spaced suffix is a title fragment rather than an
		// extension — that is what keeps "Mr. Robot" whole. It used to ask by
		// looking for a literal space or tab, which is a narrower question than
		// the one the scrub answers: textsafe.DropsFromTitle deliberately keeps every
		// control character that is also whitespace, precisely so
		// normalizeSeparators and strings.Fields can collapse it as the word
		// separator it is, and a newline or a carriage return kept for that
		// reason sat in the scrubbed suffix unseen. Every path below is a
		// dot-segment short enough to be inside maxExtensionLength, so the
		// space test is the only thing standing between the word after the dot
		// and being stripped as an extension.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// The leak itself. "\nRob" is four bytes of scrubbed suffix,
				// inside the bound, so the length rule cannot save it and the
				// space test has to: unseen, the name reads as a film called
				// "Mr" with a ".\nRob" extension. The dot becomes a space here
				// rather than surviving as punctuation because the name carries
				// no literal space anywhere, which is normalizeSeparators' own
				// rule and not something this fix changes — the newline itself
				// is what strings.Fields then collapses.
				name: "a newline right after the dot",
				path: "Mr." + controlLineFeed + "Rob",
				want: "Mr Rob",
				year: nil,
			},
			{
				// The carriage return reaches the same boundary by the same
				// route and has to be answered by the same rule: a fix that
				// named the newline rather than asking unicode.IsSpace would
				// pass the case above and still lose "Rob" here.
				name: "a carriage return right after the dot",
				path: "Mr." + controlCarriageReturn + "Rob",
				want: "Mr Rob",
				year: nil,
			},
			{
				// The case that says how wide the question actually is.
				// U+00A0 is no control character, so it is not covered by
				// "keep the whitespace controls" either — it is simply a
				// space, kept by every rule in this package for the same
				// reason lineSeparator is, and counted as one by the boundary
				// test only because that test asks unicode.IsSpace. Five bytes
				// of suffix, exactly on maxExtensionLength, so again nothing
				// but the space test decides it.
				name: "a no-break space right after the dot",
				path: "Mr." + noBreakSpace + "Rob",
				want: "Mr Rob",
				year: nil,
			},
			{
				// The regression guard on the narrower question the fix
				// replaced: the tab is one of the two characters the old
				// literal test did see, and widening the test must not have
				// cost it. It is also the one whitespace both tests in this
				// package see — normalizeSeparators' own "does this name
				// already have a space in it" guard checks for a tab
				// literally too, which is why the dot survives as punctuation
				// here and became a space in the three cases above.
				name: "a tab right after the dot, which the old literal test already saw",
				path: "Mr." + controlTab + "Rob",
				want: "Mr. Rob",
				year: nil,
			},
			{
				// The other half of that guard, and a case the existing
				// "Mr. Robot" one does not stand in for: " Robot" is six bytes
				// and refused by the length bound before the space test is
				// ever consulted, where " Rob" is four and inside it. This is
				// the ordinary space actually being read as one.
				name: "a literal space in a suffix short enough for only the space test to save",
				path: "Mr. Rob",
				want: "Mr. Rob",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — the suffix is spaced, so it is a word "+
						"the household typed rather than an extension, and a boundary test that only "+
						"recognises some of the whitespace the scrub deliberately keeps strips a "+
						"piece of the title away with the dot", movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a control character standing between two words still separates them", func(t *testing.T) {
		t.Parallel()

		// A tab, a newline and a carriage return are control characters and
		// separators at once, which no other character this package removes is.
		// Every other one carries nothing, so dropping it is free; dropping one
		// of these welds the words it stood between into a single one, and the
		// title a household typed comes back spelled differently.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				name: "a tab between two words of a title",
				path: "Der" + controlTab + "Untergang (2004).mkv",
				want: "Der Untergang",
				year: ptr(2004),
			},
			{
				name: "a tab where a run of spaces already collapses to one",
				path: "Doppelte" + controlTab + controlTab + "Leerzeichen.mkv",
				want: "Doppelte Leerzeichen",
				year: nil,
			},
			{
				// normalizeSeparators only converts a dotted name's dots to
				// spaces when the name has no space in it at all — otherwise a
				// dot is punctuation the household meant, the way "Mr. Robot"
				// keeps its own. A newline elsewhere in the name must not look
				// like that space: if it did, this dotted name would keep its
				// dots instead of having them read as separators, the same
				// wrong answer a real space earlier in the name would produce.
				name: "a newline elsewhere in a dotted name does not stop its dots being read as separators",
				path: "Blade" + controlLineFeed + "Runner.Extended.mkv",
				want: "Blade Runner Extended",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — a whitespace control character is the "+
						"one this package removes that the household did mean to type, and removing "+
						"it rather than collapsing it to a space runs the two words either side of it "+
						"together into a title nobody wrote", movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})
}

// TestValidFolderName checks the name-shape predicate internal/config uses to
// reject a numbering override's series name before it ever reaches this
// package — see the file header for the scenario list.
func TestValidFolderName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{
			name: "a plain series folder name",
			in:   "Some Show",
			want: true,
		},
		{
			name: "a name containing a path separator, which the scanner's " +
				"single-segment lookup key can never carry",
			in:   "Some Show/Specials",
			want: false,
		},
		{
			name: "a name with leading whitespace",
			in:   " Some Show",
			want: false,
		},
		{
			name: "a name with trailing whitespace",
			in:   "Some Show ",
			want: false,
		},
		{
			name: "the empty string, same as cleanSegment's own refusal",
			in:   "",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attribute checked: ValidFolderName's bool return.
			t.Parallel()

			if got := naming.ValidFolderName(tc.in); got != tc.want {
				t.Errorf("ValidFolderName(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
