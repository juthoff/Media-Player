// Tests for EscapeLookalikePath, which rewrites the path of a lookalike report
// row so that every difference renderedName folds away is written out where a
// household can read it (#424).
//
// Package naming, not naming_test. EscapeLookalikePath is exported, and
// scenario 1 needs nothing more; but scenarios 2 and 3 assert it against
// renderedName and renderedFileName, the unexported renderings that decide
// what counts as a lookalike in the first place, and the guarantee worth
// having is exactly that the two stay in step — which only an in-package test
// can state, the same way guards_internal_test.go pins markControlAndBidi
// against visiblyEmpty.
//
// Scenarios:
//  1. EscapeLookalikePath writes out what draws alike and leaves the rest —
//     checks: the returned string, for plain ASCII and an NFC "Anfänge" left
//     alone; a decomposed "a" plus U+0308 and the combining-grapheme-joiner
//     twin; a tab and a carriage return inside a name and a tab before the
//     extension; a zero-width space, a zero-width non-joiner, a variation
//     selector-16, a Hangul filler and a no-break space; a doubled space,
//     leading and trailing spaces in a folder and in the file name, a space
//     either side of the extension dot, and a space before a dot in a folder
//     or at the front of a file name, which stay raw; a Kelvin sign, a Greek
//     question mark and decomposed Hangul jamo, which NFC folds; a combining
//     mark past norm's 30-mark stream-safe limit; a backslash
//     and a literal "\u{9}" in a name; an invalid byte and a genuine U+FFFD;
//     a combining mark after an escape, after an invalid byte, and a letter
//     after an escape, which stays raw; an Arabic end of ayah, which draws and
//     so stays raw, and an interlinear annotation anchor, which is escaped
//     (#421); and the empty path
//  2. every lookalike pair numbering_test.go withholds a slot or a season
//     for comes out told apart — checks: the two escaped paths differ, each
//     escaped segment is a fixed point of renderedName and the last also of
//     renderedFileName, and the two escaped paths' renderings differ
//  3. the escape covers renderedName across the whole code space — checks:
//     for every rune r such that renderedName changes "a"+r+"b" or "x"+r,
//     EscapeLookalikePath of that string does not contain r raw and is a fixed
//     point of renderedName, and how many such runes the sweep found
//
// Out of scope: which report rows the escape is applied to and what happens
// to them afterwards — internal/scanner's dedupe_internal_test.go and
// rescan_test.go drive that.
package naming

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestEscapeLookalikePath pins the escape rune for rune. See scenario 1 in the
// file header.
func TestEscapeLookalikePath(t *testing.T) {
	t.Parallel()

	const (
		// arabicEndOfAyah is U+06DD, a Prepended_Concatenation_Mark: category
		// Cf, yet it draws, so renderedName keeps it (#421).
		arabicEndOfAyah = string(rune(0x06DD))
		// interlinearAnnotationAnchor is U+FFF9, category Cf and drawing
		// nothing, so renderedName drops it (#421).
		interlinearAnnotationAnchor = string(rune(0xFFF9))

		// The runes below are spliced in by name rather than written raw: each
		// draws nothing, draws onto the character before it, or draws exactly
		// like a plainer character, so none reads as itself in a diff, and one
		// an editor stripped or normalized would silently change what its case
		// tests (#432).

		// combiningDiaeresis is U+0308, the mark a decomposed "ä" puts after
		// its "a".
		combiningDiaeresis = string(rune(0x0308))
		// combiningGraphemeJoiner is U+034F, which draws nothing and composes
		// with nothing.
		combiningGraphemeJoiner = string(rune(0x034F))
		// zeroWidthSpace is U+200B ZERO WIDTH SPACE.
		zeroWidthSpace = string(rune(0x200B))
		// zeroWidthNonJoiner is U+200C ZERO WIDTH NON-JOINER.
		zeroWidthNonJoiner = string(rune(0x200C))
		// variationSelector16 is U+FE0F VARIATION SELECTOR-16.
		variationSelector16 = string(rune(0xFE0F))
		// hangulFiller is U+3164 HANGUL FILLER, which renderedName reads as a
		// space.
		hangulFiller = string(rune(0x3164))
		// noBreakSpace is U+00A0 NO-BREAK SPACE.
		noBreakSpace = string(rune(0x00A0))
		// combiningGraveBelow is U+0316 COMBINING GRAVE ACCENT BELOW, a mark
		// with no precomposed partner, so a run of them stays a run.
		combiningGraveBelow = string(rune(0x0316))
		// kelvinSign is U+212A KELVIN SIGN, which NFC turns into a plain "K".
		kelvinSign = string(rune(0x212A))
		// greekQuestionMark is U+037E GREEK QUESTION MARK, which NFC turns into
		// a plain ";".
		greekQuestionMark = string(rune(0x037E))
		// hangulChoseongKiyeok is U+1100, a leading-consonant jamo.
		hangulChoseongKiyeok = string(rune(0x1100))
		// hangulJungseongA is U+1161, the vowel jamo that composes with
		// hangulChoseongKiyeok into the syllable U+AC00.
		hangulJungseongA = string(rune(0x1161))
		// replacementChar is U+FFFD REPLACEMENT CHARACTER, valid UTF-8 that
		// draws itself.
		replacementChar = string(rune(0xFFFD))
		// combiningAcute is U+0301 COMBINING ACUTE ACCENT.
		combiningAcute = string(rune(0x0301))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			// renderedName keeps the mark, so there is no difference for the
			// escape to write out, and the row reads as the household typed it.
			name: "an Arabic end of ayah is left raw",
			in:   "Sura/Season 01/01 - Sura " + arabicEndOfAyah + "12.mp4",
			want: "Sura/Season 01/01 - Sura " + arabicEndOfAyah + "12.mp4",
		},
		{
			name: "an interlinear annotation anchor is escaped",
			in:   "01 - Der" + interlinearAnnotationAnchor + " Wald.mp4",
			want: `01 - Der\u{FFF9} Wald.mp4`,
		},
		{
			name: "plain ASCII is unchanged",
			in:   "Dark/Season 01/01 - Pilot.mp4",
			want: "Dark/Season 01/01 - Pilot.mp4",
		},
		{
			// The precomposed spelling of an ordinary German title draws what
			// it is, so there is nothing to write out.
			name: "an NFC title is unchanged",
			in:   "Dark/Staffel 01/01 - Die Anfänge.mp4",
			want: "Dark/Staffel 01/01 - Die Anfänge.mp4",
		},
		{
			name: "the empty path is unchanged",
			in:   "",
			want: "",
		},
		{
			// The base letter is NFC on its own, so only the mark that would
			// compose onto it is escaped.
			name: "a decomposed a plus combining diaeresis",
			in:   "Die Anfa" + combiningDiaeresis + "nge",
			want: `Die Anfa\u{308}nge`,
		},
		{
			// The joiner is dropped by renderedName; the diaeresis after it is
			// NFC within its own segment, but would draw on the joiner's
			// closing brace, so it is escaped too.
			name: "a combining grapheme joiner before the mark",
			in:   "02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
			want: `02 - Lu\u{34F}\u{308}gen.mp4`,
		},
		{
			name: "a tab inside a name",
			in:   "Der\tWald",
			want: `Der\u{9}Wald`,
		},
		{
			name: "a carriage return inside a folder name",
			in:   "Season\r01/01 - Pilot.mp4",
			want: `Season\u{D}01/01 - Pilot.mp4`,
		},
		{
			name: "a tab before the extension",
			in:   "01 - Pilot\t.mp4",
			want: `01 - Pilot\u{9}.mp4`,
		},
		{
			name: "a zero-width space",
			in:   "Der W" + zeroWidthSpace + "ald",
			want: `Der W\u{200B}ald`,
		},
		{
			name: "a zero-width non-joiner",
			in:   "Der W" + zeroWidthNonJoiner + "ald",
			want: `Der W\u{200C}ald`,
		},
		{
			name: "a variation selector-16 after a digit",
			in:   "Season 01" + variationSelector16,
			want: `Season 01\u{FE0F}`,
		},
		{
			// renderedName reads it as a space; written raw, it would look
			// like one.
			name: "a Hangul filler standing in for a space",
			in:   "Die" + hangulFiller + "Anfänge",
			want: `Die\u{3164}Anf` + "ä" + `nge`,
		},
		{
			name: "a no-break space",
			in:   "Season" + noBreakSpace + "01",
			want: `Season\u{A0}01`,
		},
		{
			// Both spaces: either one alone would draw the same as the pair.
			name: "a doubled interior space",
			in:   "Staffel  01",
			want: `Staffel\u{20}\u{20}01`,
		},
		{
			name: "a leading space in a folder segment",
			in:   "Dark/ Season 01/01 - Kopie.mp4",
			want: `Dark/\u{20}Season 01/01 - Kopie.mp4`,
		},
		{
			name: "a trailing space in a folder segment",
			in:   "Dark/Season 01 /01 - Kopie.mp4",
			want: `Dark/Season 01\u{20}/01 - Kopie.mp4`,
		},
		{
			name: "a leading space at the front of the path",
			in:   " Dark/01.mp4",
			want: `\u{20}Dark/01.mp4`,
		},
		{
			name: "a trailing space after the extension",
			in:   "01 - Pilot.mp4 ",
			want: `01 - Pilot.mp4\u{20}`,
		},
		{
			// renderedFileName renders the stem apart, so its trailing space
			// is trimmed and has to be written out.
			name: "a space before the extension dot",
			in:   "Dark/01 - Der Wald .mp4",
			want: `Dark/01 - Der Wald\u{20}.mp4`,
		},
		{
			name: "a space after the extension dot",
			in:   "01 - Pilot. mp4",
			want: `01 - Pilot.\u{20}mp4`,
		},
		{
			// Only a file name is rendered stem and extension apart, so in a
			// folder the space before a dot is an ordinary interior space.
			name: "a space before a dot in a folder segment stays raw",
			in:   "Dark/Season 01 - Dr .No/01 - Pilot.mp4",
			want: "Dark/Season 01 - Dr .No/01 - Pilot.mp4",
		},
		{
			// renderedFileName renders a name with nothing before its dot
			// whole, so a dot at the front is no extension dot.
			name: "a space after a leading dot in a file name stays raw",
			in:   "Dark/. x",
			want: "Dark/. x",
		},
		{
			// norm cuts a segment after 30 combining marks; the mark after the
			// cut is where NFC of the whole would insert a U+034F.
			name: "a combining mark past the stream-safe limit",
			in:   "x" + strings.Repeat(combiningGraveBelow, 31),
			want: "x" + strings.Repeat(combiningGraveBelow, 30) + `\u{316}`,
		},
		{
			// A canonical singleton: NFC turns it into a plain K on its own.
			name: "a Kelvin sign",
			in:   kelvinSign + "ino",
			want: `\u{212A}ino`,
		},
		{
			name: "a Greek question mark",
			in:   "Was" + greekQuestionMark,
			want: `Was\u{37E}`,
		},
		{
			// Leading consonant plus vowel jamo compose into one syllable; the
			// consonant is NFC on its own, the vowel is the rune that composes.
			name: "decomposed Hangul jamo",
			in:   hangulChoseongKiyeok + hangulJungseongA,
			want: hangulChoseongKiyeok + `\u{1161}`,
		},
		{
			// Every backslash in the result opens an escape, so a real one has
			// to be escaped itself.
			name: "a backslash in a name",
			in:   `AC\DC.mp4`,
			want: `AC\u{5C}DC.mp4`,
		},
		{
			// A name spelling an escape must not read as one.
			name: "a name spelling an escape literally",
			in:   `Lu\u{9}gen.mp4`,
			want: `Lu\u{5C}u{9}gen.mp4`,
		},
		{
			name: "an invalid byte",
			in:   "Lu\xFFgen.mp4",
			want: `Lu\x{FF}gen.mp4`,
		},
		{
			// A real replacement character is valid UTF-8 and draws itself; it
			// must not be confused with the escape for an invalid byte.
			name: "a genuine replacement character",
			in:   "Lu" + replacementChar + "gen.mp4",
			want: "Lu" + replacementChar + "gen.mp4",
		},
		{
			name: "a combining mark after an escaped zero-width space",
			in:   "x" + zeroWidthSpace + combiningAcute,
			want: `x\u{200B}\u{301}`,
		},
		{
			name: "a combining mark after an invalid byte",
			in:   "x\xFF" + combiningAcute,
			want: `x\x{FF}\u{301}`,
		},
		{
			// Only a mark draws on the brace before it; a letter does not.
			name: "a letter after an escape stays raw",
			in:   "x" + zeroWidthSpace + "é",
			want: `x\u{200B}` + "é",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: EscapeLookalikePath's returned string.
			t.Parallel()

			if got := EscapeLookalikePath(tc.in); got != tc.want {
				t.Errorf("EscapeLookalikePath(%q) = %q, want %q — a difference left raw lets two "+
					"claimants of a withheld slot draw alike in the report, and one escaped for "+
					"nothing makes an ordinary name harder to read", tc.in, got, tc.want)
			}
		})
	}
}

// TestEscapeLookalikePathTellsPairsApart asserts the guarantee the escape
// exists for, over the lookalike pairs numbering_test.go withholds a slot or a
// season for. See scenario 2 in the file header.
func TestEscapeLookalikePathTellsPairsApart(t *testing.T) {
	t.Parallel()

	const (
		// The runes below are spliced in by name rather than written raw, as in
		// TestEscapeLookalikePath (#432).

		// combiningDiaeresis is U+0308, the mark a decomposed "ä" puts after
		// its "a".
		combiningDiaeresis = string(rune(0x0308))
		// combiningGraphemeJoiner is U+034F, which draws nothing and composes
		// with nothing.
		combiningGraphemeJoiner = string(rune(0x034F))
		// zeroWidthSpace is U+200B ZERO WIDTH SPACE.
		zeroWidthSpace = string(rune(0x200B))
		// bidiOverride is U+202E RIGHT-TO-LEFT OVERRIDE.
		bidiOverride = string(rune(0x202E))
		// combiningGraveBelow is U+0316 COMBINING GRAVE ACCENT BELOW, a mark
		// with no precomposed partner, so a run of them stays a run.
		combiningGraveBelow = string(rune(0x0316))
	)

	const (
		composed   = "Die Anfänge"
		decomposed = "Die Anfa" + combiningDiaeresis + "nge"
		spliced    = "Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge"
	)

	tests := []struct {
		name string
		a, b string
	}{
		{name: "a decomposed episode twin", a: "Serie/Season 01/01 - " + decomposed + ".mp4", b: "Serie/Season 01/01 - " + composed + ".mp4"},
		{name: "a grapheme-joiner episode twin", a: "Serie/Season 01/01 - " + spliced + ".mp4", b: "Serie/Season 01/01 - " + composed + ".mp4"},
		{name: "a tab for a space", a: "Serie/Season 01/01 - Der\tWald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a tab before the extension", a: "Serie/Season 01/01 - Der Wald\t.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a doubled interior space", a: "Serie/Season 01/01 - Der  Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a zero-width space", a: "Serie/Season 01/01 - Der W" + zeroWidthSpace + "ald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "an .mkv twin", a: "Serie/Season 01/01 - Der Wald.mkv", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "an .m4v twin", a: "Serie/Season 01/02 - Lügen.m4v", b: "Serie/Season 01/02 - Lügen.mp4"},
		{name: "an .MP4 twin", a: "Serie/Season 01/02 - Lügen.MP4", b: "Serie/Season 01/02 - Lügen.mp4"},
		{name: "a twin padded to three digits", a: "Serie/Season 01/002 - Lügen.mp4", b: "Serie/Season 01/02 - Lügen.mp4"},
		{name: "a twin without padding", a: "Serie/Season 01/1 - Der Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a trailing space after the extension", a: "Serie/Season 01/01 - Pilot.mp4 ", b: "Serie/Season 01/01 - Pilot.mp4"},
		{name: "a carriage-return folder", a: "Serie/Season\r01/01 - Der Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a leading-space folder", a: "Serie/ Season 01/01 - Der Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a doubled-space German folder", a: "Serie/Staffel  01/01 - Der Wald.mp4", b: "Serie/Staffel 01/01 - Der Wald.mp4"},
		{name: "a directional-override folder", a: "Serie/Season 01 - Die " + bidiOverride + "Anfänge/01 - Der Wald.mp4", b: "Serie/Season 01 - Die Anfänge/01 - Der Wald.mp4"},
		{name: "a decomposed folder", a: "Serie/Season 01 - " + decomposed + "/01 - Die Nacht.mp4", b: "Serie/Season 01 - " + composed + "/01 - Die Nacht.mp4"},
		{name: "a grapheme-joiner folder", a: "Serie/Season 01 - " + spliced + "/01 - Die Nacht.mp4", b: "Serie/Season 01 - " + composed + "/01 - Die Nacht.mp4"},
		// NFC cuts a run of more than 30 combining marks with a U+034F of its
		// own, so 31 marks draw like 30, a joiner and one more.
		{name: "a run of marks past the stream-safe limit", a: "Serie/Season 01/01 - x" + strings.Repeat(combiningGraveBelow, 31) + ".mp4", b: "Serie/Season 01/01 - x" + strings.Repeat(combiningGraveBelow, 30) + combiningGraphemeJoiner + combiningGraveBelow + ".mp4"},
	}

	// rendered is a whole escaped path as the household sees it: each folder
	// by renderedName, the file name by renderedFileName.
	rendered := func(p string) string {
		segments := strings.Split(p, "/")
		for i, segment := range segments {
			if i == len(segments)-1 {
				segments[i] = renderedFileName(segment)
			} else {
				segments[i] = renderedName(segment)
			}
		}
		return strings.Join(segments, "/")
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the two escaped paths differ; every escaped
			// segment is a fixed point of renderedName, the last also of
			// renderedFileName; and the two escaped paths render differently.
			t.Parallel()

			escapedA, escapedB := EscapeLookalikePath(tc.a), EscapeLookalikePath(tc.b)
			if escapedA == escapedB {
				t.Fatalf("EscapeLookalikePath gave %q for both %q and %q — the two claimants of the "+
					"withheld slot would share one report row", escapedA, tc.a, tc.b)
			}

			for _, escaped := range []string{escapedA, escapedB} {
				segments := strings.Split(escaped, "/")
				for i, segment := range segments {
					if got := renderedName(segment); got != segment {
						t.Errorf("segment %q of %q renders as %q — the escape left something "+
							"renderedName still folds away", segment, escaped, got)
					}
					if i == len(segments)-1 {
						if got := renderedFileName(segment); got != segment {
							t.Errorf("file name %q of %q renders as %q — the escape left something "+
								"renderedFileName still folds away", segment, escaped, got)
						}
					}
				}
			}

			if rendered(escapedA) == rendered(escapedB) {
				t.Errorf("%q and %q render alike — the report rows meant to tell the two files "+
					"apart still draw the same", escapedA, escapedB)
			}
		})
	}
}

// TestEscapeCoversRenderedName sweeps the code space for runes renderedName
// changes and asserts EscapeLookalikePath writes each of them out. See
// scenario 3 in the file header.
//
// Swept rather than sampled for the reason TestMarkingCoversEverythingInvisible
// gives: a few million cheap calls against guessing which block the next
// folded rune lives in. Surrogates are skipped because string(rune) turns them
// into U+FFFD.
func TestEscapeCoversRenderedName(t *testing.T) {
	t.Parallel()

	// Attributes checked: for every rune r such that renderedName changes
	// "a"+r+"b" or "x"+r, that EscapeLookalikePath of the string holds no raw r
	// and is a fixed point of renderedName; and the number of runes found.
	found := 0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}

		raw := string(r)
		for _, s := range []string{"a" + raw + "b", "x" + raw} {
			if renderedName(s) == s {
				continue
			}
			found++

			escaped := EscapeLookalikePath(s)
			if strings.Contains(escaped, raw) {
				t.Errorf("EscapeLookalikePath(%q) = %q still holds %U raw — renderedName changes "+
					"this string, so the rune is one a lookalike twin can differ by unseen", s,
					escaped, r)
			}
			if got := renderedName(escaped); got != escaped {
				t.Errorf("EscapeLookalikePath(%q) = %q, which renderedName still changes to %q",
					s, escaped, got)
			}
		}
	}

	// Floor, not exact: whitespace, controls, format characters, ignorables
	// and every rune NFC composes onto a letter or folds alone run to many
	// thousands. A sweep that found next to none has stopped testing anything.
	const minFound = 1000
	if found < minFound {
		t.Errorf("the sweep found %d strings renderedName changes, want at least %d — the "+
			"assertions above ran over far fewer runes than renderedName folds", found, minFound)
	}
}
