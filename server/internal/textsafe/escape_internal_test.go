// Tests for EscapeLookalikePath, which rewrites the path of a lookalike report
// row so that every difference RenderedName folds away is written out where a
// household can read it (#424), and for EscapeControlAndBidi, which writes out
// what StripControlAndBidi would drop from every other report row's path, and
// every whitespace rune but U+0020 (#664), in the same spelling, so that no two
// paths share a row in either form (#488).
//
// EscapeControlAndBidi's scenarios assert it against DropsFromTitle,
// StripControlAndBidi's predicate, for the same in-step reason the
// paragraph below gives.
//
// Package textsafe, not textsafe_test. EscapeLookalikePath is exported, and
// scenario 1 needs nothing more; but scenarios 2 and 3 assert it against
// RenderedName and RenderedFileName, the renderings that decide
// what counts as a lookalike in the first place, and the later ones read the
// unexported token machinery, and the guarantee worth
// having is exactly that the two stay in step — which only an in-package test
// can state, the same way internal/naming's guards_internal_test.go pins
// markControlAndBidi against VisiblyEmpty.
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
//     question mark and decomposed Hangul jamo, which NFC folds; a "<" followed
//     by U+0338, which composes onto it, and a lone mark after an ASCII letter
//     that NFC leaves alone, which stays raw (#490); a combining
//     mark past norm's 30-mark stream-safe limit; a backslash
//     and a literal "\u{9}" in a name; an invalid byte and a genuine U+FFFD;
//     a combining mark after an escape, after an invalid byte, and a letter
//     after an escape, which stays raw; an Arabic end of ayah, which draws and
//     so stays raw, and an interlinear annotation anchor, which is escaped
//     (#421); the empty path; and every letter outside the path's dominant
//     script (#504), the script with the most letters across all segments
//     bar the last segment's extension, ties to the script met first —
//     a Cyrillic word, a Greek capital alpha and a Cyrillic ie under a
//     combining acute in a Latin path escaped, the acute with it; Latin
//     letters in a Cyrillic path escaped while its Latin extension stays
//     raw; a tie both ways round, the later script escaped; a lone Latin
//     letter in a Cyrillic title numbers and dashes outweigh, escaped; a
//     path whose letters are all Cyrillic, or all Greek, judged against
//     Latin and escaped letter by letter (#533) — an all-Cyrillic title
//     among numbers, an all-Cyrillic path with a Latin extension, which
//     stays raw, and one with a Common modifier letter apostrophe, which
//     stays raw too — while an all-Han, all-Katakana, all-Hangul or
//     all-Latin "Anfänge" path, and one with no letters at all, is left
//     raw; a Japanese title of Han, Hiragana and Katakana in a Latin path,
//     and Latin letters in a Han path, left raw because
//     restrictiveScriptSets pairs them; a Common modifier letter
//     apostrophe never counted nor escaped in a Latin path; and a Cyrillic
//     letter inside a Latin path's extension left raw, while a Cyrillic
//     word after a file name's leading dot or after a dot in a folder,
//     which is no extension, is escaped
//  2. every lookalike pair internal/naming's numbering_test.go withholds a slot or a season
//     for comes out told apart, the pure cross-script pair "Cap" and
//     Cyrillic "Сар" among them (#504), under a Latin series folder and
//     under the letterless "1883" (#533), and a Cyrillic "ПГ" beside a
//     Greek "ΠΓ" with no Latin letter in either — checks: the two escaped
//     paths differ, each escaped segment is a fixed point of RenderedName
//     and the last also of RenderedFileName, the two escaped paths'
//     renderings differ, and, where a row names them, the exact escaped
//     form of either path
//  3. the escape covers RenderedName across the whole code space — checks:
//     for every rune r such that RenderedName changes "a"+r+"b" or "x"+r,
//     EscapeLookalikePath of that string does not contain r raw and is a fixed
//     point of RenderedName, and how many such runes the sweep found. The
//     script rule of #504 is not swept here: RenderedName folds no script,
//     so a foreign letter is a rune this sweep never selects; scenario 1's
//     rows and scenario 4's foreign-letter check cover it instead
//  4. the escape holds its guarantees for any path, not just one rune at a
//     time (#434) — fuzzed from seeds for 31 combining marks, one past the
//     stream-safe limit, and their joiner twin, the grapheme-joiner episode
//     twin, an invalid byte, a literal "\u{9}", a backslash, a space after a
//     leading dot, a space before a dot in a folder, a genuine U+FFFD, the
//     empty path, 61 marks, which norm cuts twice, a mark after an invalid
//     byte and after a slash, a space before the extension dot, a Hangul
//     filler beside a no-break space, the two ASCII-then-mark shapes the
//     fast path of #490 turns on, and paths mixing scripts (#504) — Cyrillic,
//     Greek and Japanese letters in Latin paths, Latin letters in Cyrillic,
//     Greek and Han paths, a cross-script tie, a Cyrillic letter under a
//     combining acute, Cyrillic letters in an extension, and the all-Cyrillic
//     and all-Greek titles under "1883" (#533) — checks: the result is
//     valid UTF-8,
//     every segment is a fixed point of RenderedName and the last also of
//     RenderedFileName, decodeLookalikeEscapes gives back the input byte
//     for byte, which alone shows no two paths share an escaped spelling, and
//     len(p) <= len(EscapeControlAndBidi(p)) <= len(EscapeLookalikePath(p))
//     <= 6*len(p), the width bounds internal/scanner's walk charges by (#493),
//     and every letter foreign to the path's dominant script, by a slow
//     restatement of the rule, is marked for escape (#504) — Latin standing
//     in as that script when every letter is of one script Latin may not
//     stand beside (#533)
//  5. decodeLookalikeEscapes accepts only the escape spellings
//     EscapeLookalikePath promises, so scenario 4's round trip also checks
//     that the escape writes nothing else (#434) — checks: the decoded
//     string for plain text, an escaped backslash, U+0000, U+10FFFF, the
//     bytes 0xFF and 0x80 and a mix of them; and that an error is returned
//     for a lone trailing backslash, an unknown escape letter, a \u with no
//     brace, an unclosed brace, empty braces, lower-case hexadecimal, a
//     leading zero, a \x naming a valid ASCII byte or a value past 0xFF, a
//     surrogate, a value past U+10FFFF and a non-hexadecimal digit, \x
//     escapes that together spell a rune, a \x completing a raw lead byte or
//     leading into a raw continuation byte, a raw byte that decodes as no
//     rune, and a raw combining mark after a \u or a \x escape
//  6. appendUpperHex spells an escape's value and costs no allocation (#435)
//     — checks: the appended bytes for zero, a single letter digit, 0xFF,
//     U+200B and U+10FFFF, that what the buffer already held is kept, and
//     that appending U+10FFFF into an [8]byte allocates nothing
//  7. EscapeControlAndBidi writes out what StripControlAndBidi drops and every
//     whitespace rune but U+0020, and leaves the rest (#488, #664) — checks:
//     the returned string, for a plain path and an NFC "Anfänge" left alone;
//     a U+202E override, a BEL, a DEL, a left-to-right mark, a zero-width
//     space and an interlinear annotation anchor escaped; an invalid byte as
//     \x{FF} beside a genuine U+FFFD left raw; a backslash and a literal
//     "\u{200B}" in a name; a tab, a newline, a carriage return, a next-line
//     control, a no-break space and a U+2028 line separator escaped; plain
//     spaces leading, trailing and doubled left raw; a zero-width non-joiner,
//     a zero-width joiner, a decomposed "a" plus U+0308 and an Arabic number
//     sign left raw; a combining mark, and a run of two, after an escape,
//     after an invalid byte, after a backslash and after an escaped tab; and
//     the empty path
//  8. EscapeControlAndBidi escapes a rune exactly when StripControlAndBidi
//     drops it, it is a backslash, or it is whitespace other than U+0020,
//     across the whole code space — checks: for every rune r, that
//     EscapeControlAndBidi of "a"+r+"b" is "a\u{HEX}b" when
//     DropsFromTitle(r), r is a backslash, or unicode.IsSpace(r) and r is not
//     U+0020, and "a"+r+"b" otherwise
//  9. EscapeControlAndBidi returns a path with nothing to escape without
//     allocating — checks: testing.AllocsPerRun of a plain path and of an
//     NFC "Anfänge", and that the result is the same string
//  10. EscapeControlAndBidi holds its guarantees for any path, and its form
//     never meets EscapeLookalikePath's (#488) — fuzzed from seeds for a
//     left-to-right mark beside the plain name, an invalid byte beside a
//     genuine U+FFFD, a literal "\u{200B}" beside a zero-width space, a
//     combining mark after a left-to-right mark, the empty path, and a tab,
//     a U+2028 line separator and a CR+LF pair in a path (#664) —
//     checks: the result is valid UTF-8 and a fixed point of
//     StripControlAndBidi, holds no raw whitespace but U+0020 (#664),
//     decodeLookalikeEscapes gives back the input byte
//     for byte, EscapeControlAndBidi(p) equal to EscapeLookalikePath(q)
//     or to EscapeControlAndBidi(q) only when p equals q, and the same width
//     bounds as scenario 4 (#493)
//  11. each form is written at exactly the width an escape costs (#493) —
//     checks: len(EscapeControlAndBidi(p)) and len(EscapeLookalikePath(p))
//     for the empty path, a U+001F (six bytes), a U+0001 (five), an invalid
//     byte 0xFF (six), a backslash (six), a tab (five) and a U+2028 line
//     separator (eight) in both forms (#664), a U+001F followed by a U+0316
//     combining mark (thirteen), a plain path left at its own length in both
//     forms, a decomposed "u" plus U+0308 left alone by the ordinary form
//     and written wider by the lookalike one, and the Cyrillic "Сар" in a
//     Latin path left at its own length by the ordinary form and written
//     wider, one seven-byte escape per letter, by the lookalike one (#504),
//     and the same title alone under "1883", written just as wide (#533);
//     and the width bounds of
//     scenario 4 for each
//  12. the width bounds hold after an escape for every rune (#493) — checks:
//     for every rune r, that p = U+001F+r satisfies len(p) <=
//     len(EscapeControlAndBidi(p)) <= len(EscapeLookalikePath(p)) <= 6*len(p),
//     which reaches markMarksAfterEscapes for every combining mark in the
//     code space
//  13. EscapeLookalikePath and EscapedLookalikeWidth cost a fixed number of
//     allocations on an all-ASCII path, whatever its length (#490) — checks:
//     the result of each, and testing.AllocsPerRun of each on a short path
//     and on one more than eight times longer: the two counts equal, and pinned
//     at two for EscapeLookalikePath and one for EscapedLookalikeWidth
//  14. EscapedLookalikeWidth is the width EscapeLookalikePath writes (#490) —
//     checks: EscapedLookalikeWidth(p) equals len(EscapeLookalikePath(p)) for
//     every path scenarios 4, 10, 11 and 12 hold to the width bounds, asserted
//     in checkEscapeWidths beside them
//  15. an escapeToken costs at most 8 bytes, the transient cost per rune of
//     every path internal/scanner's walk builds tokens for (#498) — checks:
//     unsafe.Sizeof(escapeToken{})
//  16. BenchmarkEscapedLookalikeWidth measures EscapedLookalikeWidth's B/op and
//     allocs/op (#498) over a typical all-ASCII path, a 1 KB all-ASCII path, a
//     German path with precomposed umlauts and a Latin path with a Cyrillic
//     title — a benchmark, so it reports and never fails; it checks nothing
//     beyond running
//  17. EscapedControlAndBidiWidth is the width EscapeControlAndBidi writes,
//     measured without allocating for a path with nothing to escape (#547) —
//     checks: EscapedControlAndBidiWidth(p) equals len(EscapeControlAndBidi(p))
//     for every path scenarios 4, 10, 11 and 12 hold to the width bounds,
//     asserted in checkEscapeWidths beside scenario 14's equality; and
//     testing.AllocsPerRun of it on scenario 9's clean paths and on an
//     all-Cyrillic one, each 0, beside scenario 9's own counts
//
// Out of scope: which report rows either escape is applied to and what
// happens to them afterwards — internal/scanner's dedupe_internal_test.go and
// rescan_test.go drive that, including the #488 ordinary-beside-lookalike
// pairs.
package textsafe

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// TestEscapeLookalikePath pins the escape rune for rune. See scenario 1 in the
// file header.
func TestEscapeLookalikePath(t *testing.T) {
	t.Parallel()

	const (
		// The runes below are spliced in by name rather than written raw: each
		// draws nothing, draws onto the character before it, or draws exactly
		// like a plainer character, so none reads as itself in a diff, and one
		// an editor stripped or normalized would silently change what its case
		// tests (#432). Only those no other test function uses are declared
		// here; the shared ones are runes_internal_test.go's package-level
		// block.

		// greekQuestionMark is U+037E GREEK QUESTION MARK, which NFC turns into
		// a plain ";".
		greekQuestionMark = string(rune(0x037E))
		// hangulChoseongKiyeok is U+1100, a leading-consonant jamo.
		hangulChoseongKiyeok = string(rune(0x1100))
		// hangulJungseongA is U+1161, the vowel jamo that composes with
		// hangulChoseongKiyeok into the syllable U+AC00.
		hangulJungseongA = string(rune(0x1161))

		// The letters of the script rows (#504). Most draw like Latin letters,
		// and an editor could fold a pasted Japanese title into another
		// spelling, so each is named for the reason above.

		// cyrillicLozh is "Ложь" — U+041B, cyrillicSmallO, U+0436, U+044C — a
		// Cyrillic word that draws like no Latin one, so it is its script, not
		// its look, that has it escaped in a Latin path.
		cyrillicLozh = string(rune(0x041B)) + cyrillicSmallO + string(rune(0x0436)) + string(rune(0x044C))
		// cyrillicLozhEscaped is cyrillicLozh written out letter by letter.
		cyrillicLozhEscaped = `\u{41B}\u{43E}\u{436}\u{44C}`
		// cyrillicSerial is "Сериал" — cyrillicCapitalEs, cyrillicSmallIe,
		// cyrillicSmallEr, cyrillicSmallI, cyrillicSmallA, cyrillicSmallEl — a
		// series folder named in Cyrillic.
		cyrillicSerial = cyrillicCapitalEs + cyrillicSmallIe + cyrillicSmallEr +
			cyrillicSmallI + cyrillicSmallA + cyrillicSmallEl
		// cyrillicSezon is "Сезон" — cyrillicCapitalEs, cyrillicSmallIe, U+0437,
		// cyrillicSmallO, cyrillicSmallEn — the Russian word for season.
		cyrillicSezon = cyrillicCapitalEs + cyrillicSmallIe + string(rune(0x0437)) +
			cyrillicSmallO + cyrillicSmallEn
		// cyrillicSerialEscaped and cyrillicSezonEscaped are the two words
		// written out letter by letter.
		cyrillicSerialEscaped = `\u{421}\u{435}\u{440}\u{438}\u{430}\u{43B}`
		cyrillicSezonEscaped  = `\u{421}\u{435}\u{437}\u{43E}\u{43D}`
		// greekAthens is "Αθήνα" — greekCapitalAlpha, U+03B8, U+03AE, U+03BD,
		// U+03B1 — the precomposed eta with tonos already NFC.
		greekAthens = greekCapitalAlpha + string(rune(0x03B8)) + string(rune(0x03AE)) +
			string(rune(0x03BD)) + string(rune(0x03B1))
		// hangulKorea is "한국", two precomposed Hangul syllables, U+D55C and
		// U+AD6D.
		hangulKorea = string(rune(0xD55C)) + string(rune(0xAD6D))
		// katakanaCafe is "カフェ", katakanaKa, katakanaHu and katakanaSmallE.
		katakanaCafe = katakanaKa + katakanaHu + katakanaSmallE
		// japaneseTitle is "東京とカフェ": the Han ideographs hanEast and
		// hanCapital, the Hiragana hiraganaTo and the Katakana katakanaKa,
		// katakanaHu and katakanaSmallE — three scripts Japanese writes side by
		// side with Latin, which restrictiveScriptSets lets one name mix.
		japaneseTitle = hanEast + hanCapital + hiraganaTo + katakanaKa + katakanaHu + katakanaSmallE
		// hanTitle is "東京物語", four Han ideographs: hanEast, hanCapital,
		// U+7269 and U+8A9E.
		hanTitle = hanEast + hanCapital + string(rune(0x7269)) + string(rune(0x8A9E))
		// hanEpisode is "第1話", episode 1 as a Japanese file name numbers it:
		// U+7B2C and U+8A71 around an ASCII digit.
		hanEpisode = string(rune(0x7B2C)) + "1" + string(rune(0x8A71))
		// modifierLetterApostrophe is U+02BC MODIFIER LETTER APOSTROPHE: a
		// letter by category, but of the Common script, so it belongs to no
		// script that could dominate a path or be escaped as foreign to one.
		modifierLetterApostrophe = string(rune(0x02BC))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		// The script rows (#504). Rows marked "guard" already pass before
		// the rule exists: they pin what it must leave alone.
		{
			name: "a Cyrillic word in a Latin path is escaped",
			in:   "Dark/Season 01/01 - Der Wald und " + cyrillicLozh + ".mp4",
			want: `Dark/Season 01/01 - Der Wald und \u{41B}\u{43E}\u{436}\u{44C}.mp4`,
		},
		{
			name: "a Greek capital alpha in a Latin path is escaped",
			in:   "Dark/Season 01/01 - " + greekCapitalAlpha + "lpha.mp4",
			want: `Dark/Season 01/01 - \u{391}lpha.mp4`,
		},
		{
			// The acute is Inherited, so it is not escaped for its script; it
			// is escaped because it would draw on the brace before it.
			name: "a Cyrillic ie under a combining acute in a Latin path is escaped with its mark",
			in:   "Dark/Season 01/01 - Caf" + cyrillicSmallIe + combiningAcuteAccent + ".mp4",
			want: `Dark/Season 01/01 - Caf\u{435}\u{301}.mp4`,
		},
		{
			// Dominance is counted over every segment: the folders' eleven
			// Cyrillic letters outweigh the title's three Latin ones, and the
			// Latin "mp4" is the extension, neither counted nor escaped.
			name: "Latin letters in a Cyrillic path are escaped and its extension is not",
			in:   cyrillicSerial + "/" + cyrillicSezon + " 1/01 - Cap.mp4",
			want: cyrillicSerial + "/" + cyrillicSezon + ` 1/01 - \u{43}\u{61}\u{70}.mp4`,
		},
		{
			name: "a tie goes to the script met first, Latin here",
			in:   "01 - Cap " + cyrillicCap + ".mp4",
			want: `01 - Cap ` + cyrillicCapEscaped + `.mp4`,
		},
		{
			// Counted with the extension's "m" and "p", Latin would win five to
			// three and the Cyrillic would be escaped instead.
			name: "a tie goes to the script met first, Cyrillic here",
			in:   "01 - " + cyrillicCap + " Cap.mp4",
			want: "01 - " + cyrillicCap + ` \u{43}\u{61}\u{70}.mp4`,
		},
		{
			// Digits, dashes, slashes and spaces outnumber the letters; were
			// they counted as a script of their own, every letter would be
			// foreign to it.
			name: "a lone Latin letter in a Cyrillic title numbers outweigh is escaped",
			in:   "1999-2000/01 - 02 - " + cyrillicLozh + " x 4.mp4",
			want: "1999-2000/01 - 02 - " + cyrillicLozh + ` \u{78} 4.mp4`,
		},
		{
			// Han, Hiragana and Katakana are one combination, six letters to the
			// Cyrillic word's four, though no one of the three alone outnumbers
			// it.
			name: "a Japanese title split across three scripts outweighs a longer Cyrillic word",
			in:   "01 - " + cyrillicLozh + " " + japaneseTitle + ".mp4",
			want: `01 - \u{41B}\u{43E}\u{436}\u{44C} ` + japaneseTitle + ".mp4",
		},
		{
			// With no letter of another script to be foreign to, the path is
			// judged against Latin, the script its lookalike twin would be
			// spelled in (#533).
			name: "an all-Cyrillic title among numbers is escaped",
			in:   "2024/12/31 - 01 - " + cyrillicLozh + ".mp4",
			want: `2024/12/31 - 01 - ` + cyrillicLozhEscaped + `.mp4`,
		},
		{
			name: "an all-Greek path is escaped",
			in:   greekAthens + "/01.mp4",
			want: `\u{391}\u{3B8}\u{3AE}\u{3BD}\u{3B1}/01.mp4`,
		},
		{
			name: "guard: an all-Han path is unchanged",
			in:   hanTitle + "/" + hanEpisode + ".mp4",
			want: hanTitle + "/" + hanEpisode + ".mp4",
		},
		{
			name: "guard: an all-Katakana path is unchanged",
			in:   "2024/01 - " + katakanaCafe + ".mp4",
			want: "2024/01 - " + katakanaCafe + ".mp4",
		},
		{
			name: "guard: an all-Hangul path is unchanged",
			in:   hangulKorea + "/01 - " + hangulKorea + ".mp4",
			want: hangulKorea + "/01 - " + hangulKorea + ".mp4",
		},
		{
			name: "guard: an all-Latin path with an umlaut is unchanged",
			in:   "Die Anf" + precomposedADiaeresis + "nge/01.mp4",
			want: "Die Anf" + precomposedADiaeresis + "nge/01.mp4",
		},
		{
			// The extension's letters are not counted, so this path has none.
			name: "guard: a path with no letters is unchanged",
			in:   "2024/12/31 - 01.mp4",
			want: "2024/12/31 - 01.mp4",
		},
		{
			name: "guard: a Japanese title in a Latin path is unchanged",
			in:   "Anime/Season 1/01 - " + japaneseTitle + ".mp4",
			want: "Anime/Season 1/01 - " + japaneseTitle + ".mp4",
		},
		{
			name: "guard: Latin letters in a Han path are unchanged",
			in:   hanTitle + "/" + hanEpisode + " - TV.mp4",
			want: hanTitle + "/" + hanEpisode + " - TV.mp4",
		},
		{
			name: "guard: a Common modifier letter in a Latin path is unchanged",
			in:   "Dark/Season 01/01 - Rock" + modifierLetterApostrophe + "n Roll.mp4",
			want: "Dark/Season 01/01 - Rock" + modifierLetterApostrophe + "n Roll.mp4",
		},
		{
			// The apostrophe is a letter, but of no script, so it neither makes
			// the path mixed nor is written out with the Cyrillic around it.
			name: "a Common modifier letter in an all-Cyrillic path stays raw among escaped letters",
			in:   cyrillicSerial + "/01 - " + cyrillicLozh + modifierLetterApostrophe + ".mp4",
			want: cyrillicSerialEscaped + `/01 - ` + cyrillicLozhEscaped + modifierLetterApostrophe + `.mp4`,
		},
		{
			name: "a Latin extension on an all-Cyrillic path stays raw among escaped letters",
			in:   cyrillicSerial + "/" + cyrillicSezon + " 1/01 - " + cyrillicLozh + ".mkv",
			want: cyrillicSerialEscaped + `/` + cyrillicSezonEscaped + ` 1/01 - ` + cyrillicLozhEscaped + `.mkv`,
		},
		{
			name: "guard: a Cyrillic letter in a Latin path's extension is unchanged",
			in:   "Dark/Season 01/01 - Pilot.m" + cyrillicSmallEr + "4",
			want: "Dark/Season 01/01 - Pilot.m" + cyrillicSmallEr + "4",
		},
		{
			// A leading dot is no extension dot, so the letters after it are
			// counted, and escaped, like any other.
			name: "a Cyrillic word after a file name's leading dot is escaped",
			in:   "Dark/Season 01/." + cyrillicCap,
			want: `Dark/Season 01/.` + cyrillicCapEscaped,
		},
		{
			// Only the last segment has an extension.
			name: "a Cyrillic word after a dot in a folder is escaped",
			in:   "Dark." + cyrillicCap + "/Season 01/01 - Pilot.mp4",
			want: `Dark.` + cyrillicCapEscaped + `/Season 01/01 - Pilot.mp4`,
		},

		{
			// An ASCII starter is a segment of its own only when the next byte
			// is ASCII too; here the mark after it composes onto it, so the
			// pair is one segment NFC changes and the mark is written out
			// (#490).
			name: "a less-than sign followed by a long solidus overlay",
			in:   "a <" + combiningLongSolidusOverlay + " b",
			want: `a <\u{338} b`,
		},
		{
			// The pair is already NFC, so nothing is written out. Read as a
			// segment of its own, the mark would open a segment past the start
			// of the path and be escaped as a stream-safe cut; only the look at
			// the byte after the "u" keeps it in the same segment as the letter
			// (#490).
			name: "a mark after an ASCII letter that NFC leaves alone stays raw",
			in:   "Lu" + combiningGraveBelow + "gen.mp4",
			want: "Lu" + combiningGraveBelow + "gen.mp4",
		},
		{
			// RenderedName keeps the mark, so there is no difference for the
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
			in:   "Dark/Staffel 01/01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			want: "Dark/Staffel 01/01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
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
			// The joiner is dropped by RenderedName; the diaeresis after it is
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
			in:   "Der W" + formatZeroWidthSpace + "ald",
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
			// RenderedName reads it as a space; written raw, it would look
			// like one.
			name: "a Hangul filler standing in for a space",
			in:   "Die" + hangulFiller + "Anf" + precomposedADiaeresis + "nge",
			want: `Die\u{3164}Anf` + precomposedADiaeresis + `nge`,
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
			// RenderedFileName renders the stem apart, so its trailing space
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
			// RenderedFileName renders a name with nothing before its dot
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
			in:   "x" + formatZeroWidthSpace + combiningAcuteAccent,
			want: `x\u{200B}\u{301}`,
		},
		{
			name: "a combining mark after an invalid byte",
			in:   "x\xFF" + combiningAcuteAccent,
			want: `x\x{FF}\u{301}`,
		},
		{
			// Only a mark draws on the brace before it; a letter does not.
			name: "a letter after an escape stays raw",
			in:   "x" + formatZeroWidthSpace + "é",
			want: `x\u{200B}` + "é",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: EscapeLookalikePath's returned string, and that
			// EscapedLookalikeWidth agrees with its length.
			t.Parallel()

			if got := EscapeLookalikePath(tc.in); got != tc.want {
				t.Errorf("EscapeLookalikePath(%q) = %q, want %q — a difference left raw lets two "+
					"claimants of a withheld slot draw alike in the report, and one escaped for "+
					"nothing makes an ordinary name harder to read", tc.in, got, tc.want)
			}
			if got := EscapedLookalikeWidth(tc.in); got != len(tc.want) {
				t.Errorf("EscapedLookalikeWidth(%q) = %d, want %d — the walk would charge a width "+
					"the report row is not written at", tc.in, got, len(tc.want))
			}
		})
	}
}

// TestEscapeLookalikePathTellsPairsApart asserts the guarantee the escape
// exists for, over the lookalike pairs internal/naming's numbering_test.go withholds a slot or a
// season for. See scenario 2 in the file header.
func TestEscapeLookalikePathTellsPairsApart(t *testing.T) {
	t.Parallel()

	const (
		composed   = "Die Anf" + precomposedADiaeresis + "nge"
		decomposed = "Die Anfa" + combiningDiaeresis + "nge"
		spliced    = "Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge"
	)

	tests := []struct {
		name string
		a, b string
		// wantA and wantB are EscapeLookalikePath(a) and (b) exactly, for a row
		// whose pair the differ-and-render checks alone cannot catch; "" leaves
		// one unchecked.
		wantA, wantB string
	}{
		// A pure cross-script pair (#504): every byte differs, so the two
		// escaped paths differ and render differently whether or not the
		// escape touches them, yet raw they draw identically in a report row.
		// Only the exact escaped form shows the Cyrillic letters are written
		// out.
		{
			name:  "a Cyrillic title twin of a Latin one",
			a:     "Show/Season 1/01 - " + cyrillicCap + ".mp4",
			b:     "Show/Season 1/01 - Cap.mp4",
			wantA: `Show/Season 1/01 - ` + cyrillicCapEscaped + `.mp4`,
		},
		{
			// The pair #533 was reported for: under a series folder spelled in
			// digits, the Cyrillic title is the only script its path has, so
			// it is judged against Latin rather than left as it is.
			name:  "a Cyrillic title twin of a Latin one with no other letters around it",
			a:     "1883/01 - " + cyrillicCap + ".mp4",
			b:     "1883/01 - Cap.mp4",
			wantA: `1883/01 - ` + cyrillicCapEscaped + `.mp4`,
			wantB: "1883/01 - Cap.mp4",
		},
		{
			// Neither side is Latin, and each is judged against Latin, so both
			// are written out.
			name:  "a Cyrillic title twin of a Greek one",
			a:     "1883/01 - " + cyrillicCapitalPe + cyrillicCapitalGhe + ".mp4",
			b:     "1883/01 - " + greekCapitalPi + greekCapitalGamma + ".mp4",
			wantA: `1883/01 - \u{41F}\u{413}.mp4`,
			wantB: `1883/01 - \u{3A0}\u{393}.mp4`,
		},
		{
			// Two scripts and still no Latin: the Greek letter alone would be
			// written out on both sides, leaving "Сар" and "Cap" to read alike,
			// so a path with no script that may stand beside Latin is judged
			// against Latin however many scripts it spells.
			name:  "a Cyrillic title twin of a Latin one sharing a Greek letter",
			a:     "1883/01 - " + cyrillicCap + " " + greekCapitalPi + ".mp4",
			b:     "1883/01 - Cap " + greekCapitalPi + ".mp4",
			wantA: `1883/01 - ` + cyrillicCapEscaped + ` \u{3A0}.mp4`,
			wantB: `1883/01 - Cap \u{3A0}.mp4`,
		},
		{name: "a decomposed episode twin", a: "Serie/Season 01/01 - " + decomposed + ".mp4", b: "Serie/Season 01/01 - " + composed + ".mp4"},
		{name: "a grapheme-joiner episode twin", a: "Serie/Season 01/01 - " + spliced + ".mp4", b: "Serie/Season 01/01 - " + composed + ".mp4"},
		{name: "a tab for a space", a: "Serie/Season 01/01 - Der\tWald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a tab before the extension", a: "Serie/Season 01/01 - Der Wald\t.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a doubled interior space", a: "Serie/Season 01/01 - Der  Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a zero-width space", a: "Serie/Season 01/01 - Der W" + formatZeroWidthSpace + "ald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "an .mkv twin", a: "Serie/Season 01/01 - Der Wald.mkv", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "an .m4v twin", a: "Serie/Season 01/02 - Lügen.m4v", b: "Serie/Season 01/02 - Lügen.mp4"},
		{name: "an .MP4 twin", a: "Serie/Season 01/02 - Lügen.MP4", b: "Serie/Season 01/02 - Lügen.mp4"},
		{name: "a twin padded to three digits", a: "Serie/Season 01/002 - Lügen.mp4", b: "Serie/Season 01/02 - Lügen.mp4"},
		{name: "a twin without padding", a: "Serie/Season 01/1 - Der Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a trailing space after the extension", a: "Serie/Season 01/01 - Pilot.mp4 ", b: "Serie/Season 01/01 - Pilot.mp4"},
		{name: "a carriage-return folder", a: "Serie/Season\r01/01 - Der Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a leading-space folder", a: "Serie/ Season 01/01 - Der Wald.mp4", b: "Serie/Season 01/01 - Der Wald.mp4"},
		{name: "a doubled-space German folder", a: "Serie/Staffel  01/01 - Der Wald.mp4", b: "Serie/Staffel 01/01 - Der Wald.mp4"},
		{name: "a directional-override folder", a: "Serie/Season 01 - Die " + bidiOverride + "Anf" + precomposedADiaeresis + "nge/01 - Der Wald.mp4", b: "Serie/Season 01 - Die Anf" + precomposedADiaeresis + "nge/01 - Der Wald.mp4"},
		{name: "a decomposed folder", a: "Serie/Season 01 - " + decomposed + "/01 - Die Nacht.mp4", b: "Serie/Season 01 - " + composed + "/01 - Die Nacht.mp4"},
		{name: "a grapheme-joiner folder", a: "Serie/Season 01 - " + spliced + "/01 - Die Nacht.mp4", b: "Serie/Season 01 - " + composed + "/01 - Die Nacht.mp4"},
		// NFC cuts a run of more than 30 combining marks with a U+034F of its
		// own, so 31 marks draw like 30, a joiner and one more.
		{name: "a run of marks past the stream-safe limit", a: "Serie/Season 01/01 - x" + strings.Repeat(combiningGraveBelow, 31) + ".mp4", b: "Serie/Season 01/01 - x" + strings.Repeat(combiningGraveBelow, 30) + combiningGraphemeJoiner + combiningGraveBelow + ".mp4"},
	}

	// rendered is a whole escaped path as the household sees it: each folder
	// by RenderedName, the file name by RenderedFileName.
	rendered := func(p string) string {
		segments := strings.Split(p, "/")
		for i, segment := range segments {
			if i == len(segments)-1 {
				segments[i] = RenderedFileName(segment)
			} else {
				segments[i] = RenderedName(segment)
			}
		}
		return strings.Join(segments, "/")
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the two escaped paths differ; every escaped
			// segment is a fixed point of RenderedName, the last also of
			// RenderedFileName; the two escaped paths render differently; and,
			// where wantA or wantB is set, the escaped form of a or b.
			t.Parallel()

			escapedA, escapedB := EscapeLookalikePath(tc.a), EscapeLookalikePath(tc.b)
			if tc.wantA != "" && escapedA != tc.wantA {
				t.Errorf("EscapeLookalikePath(%q) = %q, want %q — a letter of a script that may not "+
					"stand beside the one it is judged against, left raw, draws exactly like %q's, "+
					"so the two report rows cannot be told apart", tc.a, escapedA, tc.wantA, tc.b)
			}
			if tc.wantB != "" && escapedB != tc.wantB {
				t.Errorf("EscapeLookalikePath(%q) = %q, want %q — a letter of a script that may not "+
					"stand beside the one it is judged against, left raw, draws exactly like %q's, "+
					"so the two report rows cannot be told apart", tc.b, escapedB, tc.wantB, tc.a)
			}
			if escapedA == escapedB {
				t.Fatalf("EscapeLookalikePath gave %q for both %q and %q — the two claimants of the "+
					"withheld slot would share one report row", escapedA, tc.a, tc.b)
			}

			for _, escaped := range []string{escapedA, escapedB} {
				segments := strings.Split(escaped, "/")
				for i, segment := range segments {
					if got := RenderedName(segment); got != segment {
						t.Errorf("segment %q of %q renders as %q — the escape left something "+
							"RenderedName still folds away", segment, escaped, got)
					}
					if i == len(segments)-1 {
						if got := RenderedFileName(segment); got != segment {
							t.Errorf("file name %q of %q renders as %q — the escape left something "+
								"RenderedFileName still folds away", segment, escaped, got)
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

// TestEscapeCoversRenderedName sweeps the code space for runes RenderedName
// changes and asserts EscapeLookalikePath writes each of them out. See
// scenario 3 in the file header.
//
// Swept rather than sampled for the reason TestMarkingCoversEverythingInvisible
// gives: a few million cheap calls against guessing which block the next
// folded rune lives in. Surrogates are skipped because string(rune) turns them
// into U+FFFD.
func TestEscapeCoversRenderedName(t *testing.T) {
	t.Parallel()

	// Attributes checked: for every rune r such that RenderedName changes
	// "a"+r+"b" or "x"+r, that EscapeLookalikePath of the string holds no raw r
	// and is a fixed point of RenderedName; and the number of runes found.
	found := 0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}

		raw := string(r)
		for _, s := range []string{"a" + raw + "b", "x" + raw} {
			if RenderedName(s) == s {
				continue
			}
			found++

			escaped := EscapeLookalikePath(s)
			if strings.Contains(escaped, raw) {
				t.Errorf("EscapeLookalikePath(%q) = %q still holds %U raw — RenderedName changes "+
					"this string, so the rune is one a lookalike twin can differ by unseen", s,
					escaped, r)
			}
			if got := RenderedName(escaped); got != escaped {
				t.Errorf("EscapeLookalikePath(%q) = %q, which RenderedName still changes to %q",
					s, escaped, got)
			}
		}
	}

	// Floor, not exact: whitespace, controls, format characters, ignorables
	// and every rune NFC composes onto a letter or folds alone run to many
	// thousands. A sweep that found next to none has stopped testing anything.
	const minFound = 1000
	if found < minFound {
		t.Errorf("the sweep found %d strings RenderedName changes, want at least %d — the "+
			"assertions above ran over far fewer runes than RenderedName folds", found, minFound)
	}
}

// FuzzEscapeLookalikePath asserts EscapeLookalikePath's guarantees on
// arbitrary paths. See scenario 4 in the file header.
//
// Fuzzed rather than swept because TestEscapeCoversRenderedName places one rune
// at a time, and the defect it could not see was an interaction between many:
// NFC breaks a run of more than 30 combining marks with a U+034F of its own,
// while each of the two segments norm splits that run into is already NFC on
// its own — which only a review caught (#434). The seeds are the cases that
// have already mattered, and a plain go test runs nothing but them. From the
// repository root,
//
//	go test -C server -fuzz '^FuzzEscapeLookalikePath$' ./internal/textsafe
//
// explores beyond them until interrupted or -fuzztime runs out, and saves any
// failing input under testdata/fuzz/FuzzEscapeLookalikePath, where every later
// go test replays it.
func FuzzEscapeLookalikePath(f *testing.F) {
	for _, seed := range []string{
		// The stream-safe case and its twin: 31 marks, and 30 marks, a joiner
		// and one more, which NFC renders alike.
		"x" + strings.Repeat(combiningGraveBelow, 31),
		"Serie/Season 01/01 - x" + strings.Repeat(combiningGraveBelow, 30) +
			combiningGraphemeJoiner + combiningGraveBelow + ".mp4",
		"Dark/Season 01/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
		"Lu\xFFgen.mp4",
		`Lu\u{9}gen.mp4`,
		`AC\DC.mp4`,
		"Dark/. x",
		"Dark/Season 01 - Dr .No/01 - Pilot.mp4",
		"Lu" + replacementChar + "gen.mp4",
		"",
		// Two stream-safe cuts in one run.
		"x" + strings.Repeat(combiningGraveBelow, 61),
		"Lu\xFF" + combiningDiaeresis + "gen.mp4",
		"Dark/" + combiningDiaeresis + "Season 01/01 - Pilot.mp4",
		"Dark/Season 01/01 - Pilot .mp4",
		"Lu" + hangulFiller + "gen" + noBreakSpace + ".mp4",
		// The two shapes the ASCII fast path turns on (#490): an ASCII starter a
		// mark composes onto, and one a mark leaves in NFC.
		"a <" + combiningLongSolidusOverlay + " b",
		"Lu" + combiningGraveBelow + "gen.mp4",
		// Paths mixing scripts (#504): letters outside the dominant script are
		// written out, so the round trip and the mark-after-an-escape rule meet
		// letters as well as invisible runes.
		"Show/Season 1/01 - " + cyrillicCap + ".mp4",
		// "Сериал", TestEscapeLookalikePath's cyrillicSerial, as a Cyrillic folder above a Latin title.
		cyrillicCapitalEs + cyrillicSmallIe + cyrillicSmallEr + cyrillicSmallI +
			cyrillicSmallA + cyrillicSmallEl + "/01 - Cap.mp4",
		"01 - Cap " + cyrillicCap + ".mp4",
		"Dark/Season 01/01 - Caf" + cyrillicSmallIe + combiningAcuteAccent + ".mp4",
		"Dark/Season 01/01 - " + greekCapitalAlpha + "lpha.mp4",
		// "Αθήνα" (Athens), a Greek folder above a Latin title.
		greekCapitalAlpha + string(rune(0x03B8)) + string(rune(0x03AE)) + string(rune(0x03BD)) +
			string(rune(0x03B1)) + "/01 - Athens.mp4",
		"Anime/Season 1/01 - " + hanEast + hanCapital + hiraganaTo +
			katakanaKa + katakanaHu + katakanaSmallE + ".mp4",
		hanEast + hanCapital + "/01 - TV " + cyrillicCap + ".mkv",
		// A Cyrillic extension: neither counted nor escaped, so it stays raw.
		"Dark/Season 01/01 - Pilot." + cyrillicCap,
		// A path with letters of one script alone, Cyrillic and then Greek,
		// which Latin may not stand beside, so each is judged against Latin
		// (#533).
		"1883/01 - " + cyrillicCap + ".mp4",
		"1883/01 - " + greekCapitalPi + greekCapitalGamma + ".mp4",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, p string) {
		// Attributes checked: that EscapeLookalikePath's result is valid
		// UTF-8; that every segment of it is a fixed point of RenderedName and
		// the last also of RenderedFileName; that the whole result is a fixed
		// point of RenderedPath, so RendersLikeAnyPath cuts a path where this
		// escape does and two lookalike rows can never render alike (#494);
		// that decoding it gives back p byte for byte; the width bounds len(p) <=
		// len(EscapeControlAndBidi(p)) <= len(escaped) <= 6*len(p); and that
		// EscapedLookalikeWidth(p) is len(escaped); and that every letter foreign
		// to the path's dominant script is escaped (checkForeignLettersEscaped).
		escaped := EscapeLookalikePath(p)
		checkEscapeWidths(t, p, EscapeControlAndBidi(p), escaped)

		if !utf8.ValidString(escaped) {
			t.Fatalf("EscapeLookalikePath(%q) = %q, which is not valid UTF-8 — the report "+
				"row would carry bytes the API cannot encode", p, escaped)
		}

		segments := strings.Split(escaped, "/")
		for i, segment := range segments {
			if got := RenderedName(segment); got != segment {
				t.Errorf("segment %q of EscapeLookalikePath(%q) renders as %q — the escape left "+
					"something RenderedName still folds away", segment, p, got)
			}
			if i == len(segments)-1 {
				if got := RenderedFileName(segment); got != segment {
					t.Errorf("file name %q of EscapeLookalikePath(%q) renders as %q — the escape "+
						"left something RenderedFileName still folds away", segment, p, got)
				}
			}
		}
		if got := RenderedPath(escaped); got != escaped {
			t.Errorf("EscapeLookalikePath(%q) = %q renders as %q — RenderedPath cuts the path "+
				"somewhere the escape does not, so two rows it spells apart could still "+
				"compare alike", p, escaped, got)
		}

		decoded, err := decodeLookalikeEscapes(escaped)
		if err != nil {
			t.Fatalf("EscapeLookalikePath(%q) = %q, which does not decode: %v", p, escaped, err)
		}

		checkForeignLettersEscaped(t, p)
		if decoded != p {
			t.Errorf("EscapeLookalikePath(%q) = %q decodes to %q — two different paths could "+
				"share one report row", p, escaped, decoded)
		}
	})
}

// TestAppendUpperHex pins the spelling appendUpperHex gives an escape and that
// writing it into a buffer with room allocates nothing. See scenario 6 in the
// file header.
//
// The allocation is measured on appendUpperHex alone, not through
// EscapeLookalikePath. Before #490 that call allocated about once per rune
// inside norm.NFC.IsNormalString, which would have drowned a per-escape
// allocation. It no longer does for ASCII, but most runes the escape writes
// out — a zero-width space, a combining mark — are not ASCII, and the segment
// around one still pays norm's allocation, so measuring appendUpperHex on its
// own keeps this test independent of x/text altogether.
//
// Not parallel: testing.AllocsPerRun counts the whole process's allocations,
// so a test running beside it would inflate the number.
func TestAppendUpperHex(t *testing.T) {
	// Attributes checked: the appended bytes, that what dst already held is
	// kept, and testing.AllocsPerRun of the largest value into an [8]byte.

	tests := []struct {
		name string
		// dst is what the buffer holds before the call.
		dst string
		// v is the value appended.
		v uint64
		// want is the whole buffer afterwards.
		want string
	}{
		{name: "zero is a lone digit", v: 0, want: "0"},
		{name: "a single letter digit is upper-case", v: 0xA, want: "A"},
		{name: "the largest stray byte", v: 0xFF, want: "FF"},
		{name: "no leading zero", v: 0x200B, want: "200B"},
		{name: "the largest rune", v: 0x10FFFF, want: "10FFFF"},
		{name: "what dst held is kept and left as it is", dst: `\u{ab`, v: 0xCD, want: `\u{abCD`},
	}
	for _, tc := range tests {
		if got := string(appendUpperHex([]byte(tc.dst), tc.v)); got != tc.want {
			t.Errorf("%s: appendUpperHex(%q, %#x) = %q, want %q", tc.name, tc.dst, tc.v, got, tc.want)
		}
	}

	var buf [8]byte
	if allocs := testing.AllocsPerRun(100, func() { _ = appendUpperHex(buf[:0], 0x10FFFF) }); allocs != 0 {
		t.Errorf("appendUpperHex into an [8]byte allocates %v times, want 0 — each escape "+
			"EscapeLookalikePath writes would allocate again", allocs)
	}
}

// decodeLookalikeEscapes inverts EscapeLookalikePath, and EscapeControlAndBidi
// too, whose escapes are spelled the same way: \u{HEX} becomes the rune it
// names and \x{HEX} the byte, and everything else is copied as it is.
//
// It returns an error for any escape EscapeLookalikePath's doc does not let it
// write: a backslash that opens no \u{ or \x{, an unclosed brace, hexadecimal
// that is empty, lower-case or has a leading zero, a \u naming a surrogate or
// a value past U+10FFFF, and a \x naming anything outside 0x80 to 0xFF, the
// bytes that are not valid UTF-8 on their own. It also refuses a \x byte that
// is part of a valid rune once decoded — \x{C3}\x{A4} spells "ä", which the
// escape writes as itself or as \u{E4} — and a raw byte that decodes as no
// rune, which the escape would have written as \x, and a raw combining mark
// directly after an escape, which would draw on its closing brace. That
// strictness is what lets FuzzEscapeLookalikePath's and
// FuzzEscapeControlAndBidi's round trips check how the escape is spelled, not
// only that it can be undone. A raw rune that should have been escaped is
// still copied without complaint; the fuzz targets' RenderedName and
// StripControlAndBidi checks are what catch it.
func decodeLookalikeEscapes(s string) (string, error) {
	var b []byte
	// byteEscaped marks the bytes of b that came from a \x escape, so the walk
	// after decoding can tell an escaped stray byte from a raw one.
	var byteEscaped []bool
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			b = append(b, s[i])
			byteEscaped = append(byteEscaped, false)
			i++
			continue
		}

		if i+2 >= len(s) || (s[i+1] != 'u' && s[i+1] != 'x') || s[i+2] != '{' {
			return "", fmt.Errorf("backslash at %d opens no escape", i)
		}
		hexLen := strings.IndexByte(s[i+3:], '}')
		if hexLen < 0 {
			return "", fmt.Errorf("escape at %d is never closed", i)
		}
		hex := s[i+3 : i+3+hexLen]
		if hex == "" || strings.ToUpper(hex) != hex || (len(hex) > 1 && hex[0] == '0') {
			return "", fmt.Errorf("escape at %d spells %q, not canonical hexadecimal", i, hex)
		}
		value, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return "", fmt.Errorf("escape at %d: %w", i, err)
		}

		if s[i+1] == 'x' {
			if value < utf8.RuneSelf || value > 0xFF {
				return "", fmt.Errorf("\\x escape at %d names %#x, which is no stray byte", i, value)
			}
			b = append(b, byte(value))
			byteEscaped = append(byteEscaped, true)
		} else {
			if value > utf8.MaxRune || !utf8.ValidRune(rune(value)) {
				return "", fmt.Errorf("\\u escape at %d names %#x, which is no rune", i, value)
			}
			before := len(b)
			b = utf8.AppendRune(b, rune(value))
			// Unmarked: a valid rune's first byte is never a continuation byte, so
			// the walk below decodes it whole, never joined to an adjacent \x byte.
			for range len(b) - before {
				byteEscaped = append(byteEscaped, false)
			}
		}
		// Past the three-byte `\u{` or `\x{` opener, the digits and the brace.
		i += 3 + hexLen + 1

		// A mark straight after the closing brace would draw on it, so the escape
		// writes such a mark escaped too.
		if i < len(s) && s[i] != '\\' {
			if r, _ := utf8.DecodeRuneInString(s[i:]); unicode.Is(unicode.M, r) {
				return "", fmt.Errorf("raw mark %U follows the escape that ends at %d", r, i-1)
			}
		}
	}

	// A \x byte is a stray only in context: on its own each of 0x80 to 0xFF is
	// invalid, but beside another it may complete a rune.
	for j := 0; j < len(b); {
		r, width := utf8.DecodeRune(b[j:])
		if r == utf8.RuneError && width == 1 {
			if !byteEscaped[j] {
				return "", fmt.Errorf("decoded byte %d, %#x, is no rune but was not escaped", j, b[j])
			}
		} else {
			for k := j; k < j+width; k++ {
				if byteEscaped[k] {
					return "", fmt.Errorf("decoded byte %d, %#x, came from a \\x escape but is part of %U",
						k, b[k], r)
				}
			}
		}
		j += width
	}
	return string(b), nil
}

// TestDecodeLookalikeEscapes pins decodeLookalikeEscapes to the escape
// spellings EscapeLookalikePath promises. See scenario 5 in the file header.
//
// FuzzEscapeLookalikePath only ever feeds the decoder what EscapeLookalikePath
// wrote, so it reaches none of the rejections. Were they lost, the round trip
// would still pass, and still show that no two paths share an escaped spelling,
// after the escape began writing \u{041} or \x{41} — breaking the one spelling
// its doc promises with nothing to notice.
func TestDecodeLookalikeEscapes(t *testing.T) {
	t.Parallel()

	const (
		// The runes below are spliced in by name rather than written raw, as in
		// TestEscapeLookalikePath (#432).

		// nul is U+0000, the smallest value \u{...} can name.
		nul = string(rune(0x0))
		// maxRune is U+10FFFF, the largest value \u{...} can name; a
		// noncharacter that draws nothing.
		maxRune = string(rune(0x10FFFF))
	)

	tests := []struct {
		name string
		// in is the escaped string handed to the decoder.
		in string
		// want is the decoded string; unread when wantErr is set.
		want string
		// wantErr is whether in holds a backslash sequence EscapeLookalikePath
		// never writes, which the decoder must refuse.
		wantErr bool
	}{
		{name: "plain text is copied as it is", in: "Dark/Season 01/01 - Pilot.mp4", want: "Dark/Season 01/01 - Pilot.mp4"},
		{name: "an escaped backslash", in: `AC\u{5C}DC`, want: `AC\DC`},
		{name: "a lone zero names U+0000", in: `a\u{0}b`, want: "a" + nul + "b"},
		{name: "the largest rune", in: `\u{10FFFF}`, want: maxRune},
		{name: "the largest stray byte", in: `Lu\x{FF}gen`, want: "Lu\xFFgen"},
		{name: "the smallest stray byte", in: `\x{80}`, want: "\x80"},
		{name: "rune and byte escapes mixed with text", in: `a\u{5C}u{9}b\x{FF}c`, want: "a\\u{9}b\xFFc"},

		{name: "a lone trailing backslash", in: `Lu\`, wantErr: true},
		{name: "an unknown escape letter", in: `\q{41}`, wantErr: true},
		{name: "a rune escape with no brace", in: `\u41`, wantErr: true},
		{name: "an unclosed brace", in: `\u{41`, wantErr: true},
		{name: "empty braces", in: `\u{}`, wantErr: true},
		{name: "lower-case hexadecimal", in: `\u{1f}`, wantErr: true},
		{name: "a leading zero", in: `\u{041}`, wantErr: true},
		{name: "a byte escape naming a valid ASCII byte", in: `\x{7F}`, wantErr: true},
		{name: "a byte escape naming a value past one byte", in: `\x{100}`, wantErr: true},
		{name: "a surrogate", in: `\u{D800}`, wantErr: true},
		{name: "a value past the largest rune", in: `\u{110000}`, wantErr: true},
		{name: "a non-hexadecimal digit", in: `\u{G}`, wantErr: true},
		{name: "byte escapes that together spell a rune", in: `\x{C3}\x{A4}`, wantErr: true},
		{name: "a byte escape completing a raw lead byte", in: "\xC3" + `\x{A4}`, wantErr: true},
		{name: "a byte escape led into a raw continuation byte", in: `\x{C3}` + "\xA4", wantErr: true},
		{name: "a raw stray byte", in: "Lu\xFFgen", wantErr: true},
		{name: "a raw mark after a rune escape", in: `Lu\u{34F}` + combiningDiaeresis + "gen", wantErr: true},
		{name: "a raw mark after a byte escape", in: `Lu\x{FF}` + combiningDiaeresis + "gen", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: decodeLookalikeEscapes' decoded string, or
			// that it returns an error.
			t.Parallel()

			got, err := decodeLookalikeEscapes(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Errorf("decodeLookalikeEscapes(%q) = %q, want an error — accepting a "+
						"spelling the escape never writes would let it start writing one with "+
						"nothing to notice", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeLookalikeEscapes(%q) returned %v, want %q", tc.in, err, tc.want)
			}
			if got != tc.want {
				t.Errorf("decodeLookalikeEscapes(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestEscapeControlAndBidi pins the ordinary-row escape rune for rune. See
// scenario 7 in the file header.
func TestEscapeControlAndBidi(t *testing.T) {
	t.Parallel()

	const (
		// The runes below are spliced in by name rather than written raw, as in
		// TestEscapeLookalikePath (#432).

		// bell is U+0007 BEL, a C0 control that is not whitespace.
		bell = string(rune(0x0007))
		// del is U+007F DELETE, a control outside both the C0 and C1 blocks.
		del = string(rune(0x007F))
		// nextLine is U+0085 NEXT LINE, a C1 control that is also whitespace,
		// which StripControlAndBidi keeps for the same reason it keeps a tab
		// and the ordinary form escapes for the same reason it escapes one
		// (#664).
		nextLine = string(rune(0x0085))
		// arabicNumberSign is U+0600, a Prepended_Concatenation_Mark: category
		// Cf, yet it draws, so StripControlAndBidi keeps it (#421).
		arabicNumberSign = string(rune(0x0600))
	)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "a plain path is unchanged", in: "Dark/Season 01/01 - Pilot.mp4", want: "Dark/Season 01/01 - Pilot.mp4"},
		{name: "an NFC title is unchanged", in: "Dark/Staffel 01/01 - Die Anf" + precomposedADiaeresis + "nge.mp4", want: "Dark/Staffel 01/01 - Die Anf" + precomposedADiaeresis + "nge.mp4"},
		{name: "the empty path is unchanged", in: "", want: ""},

		{name: "a right-to-left override", in: "Filme/Blade " + bidiOverride + "Runner.mkv", want: `Filme/Blade \u{202E}Runner.mkv`},
		{name: "a bell", in: "Der" + bell + "Wald", want: `Der\u{7}Wald`},
		{name: "a delete", in: "Der" + del + "Wald", want: `Der\u{7F}Wald`},
		{name: "a left-to-right mark", in: "02 - Lü" + leftToRightMark + "gen.mp4", want: `02 - Lü\u{200E}gen.mp4`},
		{name: "a zero-width space", in: "Bei" + formatZeroWidthSpace + "spiel.mp4", want: `Bei\u{200B}spiel.mp4`},
		{name: "an interlinear annotation anchor", in: "Der" + interlinearAnnotationAnchor + " Wald", want: `Der\u{FFF9} Wald`},

		{
			// A scrub would have decoded the byte to U+FFFD, the same rune as
			// the next case's genuine one; the escape keeps the two apart.
			name: "an invalid byte",
			in:   "Lu\xFFgen.mp4",
			want: `Lu\x{FF}gen.mp4`,
		},
		{name: "a genuine replacement character stays raw", in: "Lu" + replacementChar + "gen.mp4", want: "Lu" + replacementChar + "gen.mp4"},
		{
			// Every backslash in the result opens an escape, so a real one has
			// to be escaped itself.
			name: "a backslash",
			in:   `AC\DC.mp4`,
			want: `AC\u{5C}DC.mp4`,
		},
		{
			// A name spelling an escape must not read as the zero-width space
			// it spells.
			name: "a name spelling an escape literally",
			in:   `Lügen\u{200B}.mp4`,
			want: `Lügen\u{5C}u{200B}.mp4`,
		},

		{name: "a zero-width non-joiner stays raw", in: "Der W" + zeroWidthNonJoiner + "ald", want: "Der W" + zeroWidthNonJoiner + "ald"},
		{name: "a zero-width joiner stays raw", in: "Der W" + zeroWidthJoiner + "ald", want: "Der W" + zeroWidthJoiner + "ald"},
		// Whitespace other than U+0020 is escaped (#664): raw, a tab stretches
		// a report row, a line break splits it, and a no-break space draws
		// like the space it is not.
		{name: "a tab is escaped", in: "Der\tWald", want: `Der\u{9}Wald`},
		{name: "a newline is escaped", in: "Der\nWald", want: `Der\u{A}Wald`},
		{name: "a carriage return is escaped", in: "Season" + controlCarriageReturn + "01/01 - Pilot.mp4", want: `Season\u{D}01/01 - Pilot.mp4`},
		{name: "a next-line control is escaped", in: "Der" + nextLine + "Wald", want: `Der\u{85}Wald`},
		{name: "a no-break space is escaped", in: "Season" + noBreakSpace + "01", want: `Season\u{A0}01`},
		{name: "a line separator is escaped", in: "Bei" + lineSeparator + "spiel.mp4", want: `Bei\u{2028}spiel.mp4`},
		{
			// Unlike EscapeLookalikePath, the ordinary form never escapes the
			// plain space, wherever it stands or however many there are.
			name: "a plain space stays raw leading, trailing and doubled",
			in:   " Dark /Season  01/01 - Pilot.mp4 ",
			want: " Dark /Season  01/01 - Pilot.mp4 ",
		},
		{
			// Unlike EscapeLookalikePath, no NFC test: a decomposed name is an
			// ordinary name on any row but a lookalike's.
			name: "a decomposed a plus combining diaeresis stays raw",
			in:   "Die Anfa" + combiningDiaeresis + "nge",
			want: "Die Anfa" + combiningDiaeresis + "nge",
		},
		{name: "an Arabic number sign stays raw", in: "Sura " + arabicNumberSign + "12", want: "Sura " + arabicNumberSign + "12"},

		{name: "a combining mark after an escape", in: "x" + leftToRightMark + combiningAcuteAccent, want: `x\u{200E}\u{301}`},
		{name: "a run of marks after an escape", in: "x" + leftToRightMark + combiningAcuteAccent + combiningDiaeresis + "y", want: `x\u{200E}\u{301}\u{308}y`},
		{name: "a combining mark after an invalid byte", in: "x\xFF" + combiningAcuteAccent, want: `x\x{FF}\u{301}`},
		{name: "a combining mark after a backslash", in: `AC\` + combiningAcuteAccent + "DC", want: `AC\u{5C}\u{301}DC`},
		{name: "a combining mark after an escaped tab", in: "x\t" + combiningAcuteAccent, want: `x\u{9}\u{301}`},
		{
			// Only a mark draws on the brace before it; a letter does not.
			name: "a letter after an escape stays raw",
			in:   "x" + leftToRightMark + "é",
			want: `x\u{200E}` + "é",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: EscapeControlAndBidi's returned string.
			t.Parallel()

			if got := EscapeControlAndBidi(tc.in); got != tc.want {
				t.Errorf("EscapeControlAndBidi(%q) = %q, want %q — a rune a scrub drops left raw "+
					"can make two report rows one, whitespace other than U+0020 left raw breaks "+
					"or stretches the row (#664), and one escaped for nothing makes an ordinary "+
					"name harder to read", tc.in, got, tc.want)
			}
		})
	}
}

// TestEscapeControlAndBidiCoversStripAndWhitespace sweeps the code space and
// asserts EscapeControlAndBidi escapes exactly the runes StripControlAndBidi
// drops, the backslash, and every whitespace rune but U+0020. See scenario 8
// in the file header.
//
// Swept for the reason TestEscapeCoversRenderedName gives. Exact both ways:
// a rune escaped beyond that set would make an ordinary row needlessly
// unreadable, one dropped but left raw would let two paths share a row, and
// whitespace other than a plain space left raw would break, stretch or
// disguise the row it stands in (#664). Surrogates are skipped because
// string(rune) turns them into U+FFFD.
func TestEscapeControlAndBidiCoversStripAndWhitespace(t *testing.T) {
	t.Parallel()

	// Attributes checked: for every rune r, EscapeControlAndBidi("a"+r+"b") is
	// "a\u{HEX}b" when DropsFromTitle(r), r is a backslash, or
	// unicode.IsSpace(r) and r is not U+0020, and "a"+r+"b" otherwise.
	failures := 0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}

		in := "a" + string(r) + "b"
		want := in
		if DropsFromTitle(r) || r == '\\' || (unicode.IsSpace(r) && r != ' ') {
			want = fmt.Sprintf(`a\u{%X}b`, r)
		}
		if got := EscapeControlAndBidi(in); got != want {
			t.Errorf("EscapeControlAndBidi(%q) = %q, want %q — %U is escaped exactly when "+
				"StripControlAndBidi drops it, it is a backslash, or it is whitespace other "+
				"than U+0020", in, got, want, r)
			// One broken escape fails every rune it covers; a handful says enough.
			if failures++; failures == 20 {
				t.Fatal("stopping after 20 mismatches")
			}
		}
	}
}

// TestEscapeControlAndBidiFastPath asserts a path with nothing to escape comes
// back as it went in without allocating, and is measured without allocating
// too. See scenarios 9 and 17 in the file header.
//
// The all-Cyrillic path is the shape #547 is about: the lookalike form spells
// every letter of it out (#533), so a movie root named that way is charged at
// this measure instead, once per file the walk keeps, and it must stay as
// cheap as the ordinary form's own fast path.
//
// Not parallel: testing.AllocsPerRun counts the whole process's allocations,
// so a test running beside it would inflate the number.
func TestEscapeControlAndBidiFastPath(t *testing.T) {
	// Attributes checked: the returned string, testing.AllocsPerRun of
	// EscapeControlAndBidi, EscapedControlAndBidiWidth's width and
	// testing.AllocsPerRun of it.
	for _, p := range []string{
		"Dark/Season 01/01 - Pilot.mp4",
		"Dark/Staffel 01/01 - Die Anf" + precomposedADiaeresis + "nge.mp4",
		"Кино/Дом у дороги (1989).mp4",
	} {
		var got string
		allocs := testing.AllocsPerRun(100, func() { got = EscapeControlAndBidi(p) })
		if got != p {
			t.Errorf("EscapeControlAndBidi(%q) = %q, want it unchanged", p, got)
		}
		if allocs != 0 {
			t.Errorf("EscapeControlAndBidi(%q) allocates %v times, want 0 — almost every reported "+
				"path has nothing to escape, and each would pay for a copy", p, allocs)
		}

		var width int
		widthAllocs := testing.AllocsPerRun(100, func() { width = EscapedControlAndBidiWidth(p) })
		if width != len(p) {
			t.Errorf("EscapedControlAndBidiWidth(%q) = %d, want %d, the path's own length", p, width, len(p))
		}
		if widthAllocs != 0 {
			t.Errorf("EscapedControlAndBidiWidth(%q) allocates %v times, want 0 — the walk measures "+
				"every file a movie root keeps, and almost none has anything to escape", p, widthAllocs)
		}
	}
}

// TestEscapeLookalikePathASCIIAllocs asserts the lookalike escape and its width
// cost a fixed number of allocations on a path with nothing to escape. See
// scenario 13 in the file header.
//
// internal/scanner's walk measures every file path it computes on a series
// root, and every path it prunes on any root, with EscapedLookalikeWidth
// (#490, #547), and before #490 norm.NFC.IsNormalString allocated once per
// byte of an ASCII path, so the walk paid in proportion to every byte it
// charged. The long path
// is more than eight times the short one, nested several folders deep in plain
// ASCII with nothing to escape, so the two counts can only differ by a cost
// that grows with the path.
//
// Not parallel: testing.AllocsPerRun counts the whole process's allocations,
// so a test running beside it would inflate the number.
func TestEscapeLookalikePathASCIIAllocs(t *testing.T) {
	// Attributes checked: EscapeLookalikePath's result and
	// EscapedLookalikeWidth's width for each path; testing.AllocsPerRun of
	// each on both paths, the short and long counts equal, and pinned at two
	// and one.
	// Both must stay pure ASCII with nothing to escape, hence "Gespraech", and long
	// more than eight times short, or the counts measure something else.
	const (
		short = "Dark/Season 01/01 - Pilot.mp4"
		long  = "Serien/Deutsch/Mystery und Science Fiction/Dark/Staffel 01/Extras und Bonusmaterial/" +
			"Interviews mit dem Ensemble/Hinter den Kulissen der Produktion/Die Darsteller im Gespraech/" +
			"Teil Eins der Reihe/Season 01/01 - Pilot und Auftakt der Serie in Winden.mp4"
	)
	paths := []string{short, long}

	// escapeAllocs and widthAllocs hold one count per path, in the order of
	// paths.
	escapeAllocs := make([]float64, len(paths))
	widthAllocs := make([]float64, len(paths))
	for i, p := range paths {
		var got string
		escapeAllocs[i] = testing.AllocsPerRun(100, func() { got = EscapeLookalikePath(p) })
		if got != p {
			t.Errorf("EscapeLookalikePath(%q) = %q, want it unchanged", p, got)
		}

		var width int
		widthAllocs[i] = testing.AllocsPerRun(100, func() { width = EscapedLookalikeWidth(p) })
		if width != len(p) {
			t.Errorf("EscapedLookalikeWidth(%q) = %d, want %d, the path's own length", p, width, len(p))
		}
	}

	if escapeAllocs[0] != escapeAllocs[1] {
		t.Errorf("EscapeLookalikePath allocates %v times on a %d-byte path and %v on a %d-byte one, "+
			"want the same — a cost that grows with the path is paid again for every byte the walk "+
			"charges", escapeAllocs[0], len(short), escapeAllocs[1], len(long))
	}
	if widthAllocs[0] != widthAllocs[1] {
		t.Errorf("EscapedLookalikeWidth allocates %v times on a %d-byte path and %v on a %d-byte one, "+
			"want the same — a cost that grows with the path is paid again for every byte the walk "+
			"charges", widthAllocs[0], len(short), widthAllocs[1], len(long))
	}

	for i, p := range paths {
		if escapeAllocs[i] != 2 {
			t.Errorf("EscapeLookalikePath(%q) allocates %v times, want 2 — the tokens slice and the "+
				"builder's buffer, grown once to the path's length", p, escapeAllocs[i])
		}
		if widthAllocs[i] != 1 {
			t.Errorf("EscapedLookalikeWidth(%q) allocates %v times, want 1 — the tokens slice alone; "+
				"the width needs no string", p, widthAllocs[i])
		}
	}
}

// maxEscapeTokenSize is the most bytes one escapeToken may take, padding
// included: a rune, a one-byte width and two flags (#498).
const maxEscapeTokenSize = 8

// maxWalkedBytesRestated is internal/scanner's maxWalkedBytes, the most path
// text one walk reads, restated because this package cannot import scanner:
// scanner imports this package, so it would be a cycle. It only sizes a failure
// message, so a drift would misreport a figure rather than pass a bad token.
const maxWalkedBytesRestated = 64 << 20

// TestEscapeTokenSize asserts one escapeToken, the per-rune cost of the tokens
// slice every escape and every width builds, stays small. See scenario 15 in
// the file header.
//
// internal/scanner's walk calls EscapedLookalikeWidth for every series-root
// file and every pruned path it charges, and EscapedControlAndBidiWidth for
// every movie-root file, and each call that builds tokens builds one per rune
// of the path, so the token's size multiplies every byte of path text the walk
// reads — up to maxWalkedBytes, 64 MiB of it. TestEscapeLookalikePathASCIIAllocs pins how
// many allocations that costs; this pins how large each one is.
func TestEscapeTokenSize(t *testing.T) {
	t.Parallel()

	// Attributes checked: unsafe.Sizeof(escapeToken{}).
	if size := unsafe.Sizeof(escapeToken{}); size > maxEscapeTokenSize {
		t.Errorf("unsafe.Sizeof(escapeToken{}) = %d bytes, want at most %d — EscapedLookalikeWidth "+
			"builds a tokens slice of one per rune for every path internal/scanner's walk charges, "+
			"so each walked path costs %d bytes per rune transiently, up to %d bytes of tokens "+
			"for the 64 MiB of path text maxWalkedBytes lets a walk read",
			size, maxEscapeTokenSize, size, uint64(size)*maxWalkedBytesRestated)
	}
}

// benchmarkWidthSink receives every width BenchmarkEscapedLookalikeWidth and
// BenchmarkEscapedControlAndBidiWidth compute, so the compiler cannot drop the
// call as unused.
var benchmarkWidthSink int

// BenchmarkEscapedLookalikeWidth measures what EscapedLookalikeWidth costs per
// call, bytes and allocations, on the shapes of path internal/scanner's walk
// charges it for. See scenario 16 in the file header. Run it from the
// repository root with
//
//	go -C server test ./internal/textsafe/ -run NONE -bench BenchmarkEscapedLookalikeWidth -benchmem
//
// The B/op column is the one #498 moves: the tokens slice is one escapeToken
// per rune, so it grows with the path and with the token's size.
func BenchmarkEscapedLookalikeWidth(b *testing.B) {
	const (
		// germanUmlauts is "Hören Über Größe": precomposed U+00F6, U+00DC,
		// U+00F6 and U+00DF, NFC already, so nothing is escaped but every
		// segment holding them pays norm's check.
		germanUmlauts = "H" + string(rune(0x00F6)) + "ren " + string(rune(0x00DC)) + "ber Gr" +
			string(rune(0x00F6)) + string(rune(0x00DF)) + "e"
	)

	// typical is an all-ASCII path of 53 bytes, the common case.
	typical := "Serien/Dark/Season 01/Dark - S01E01 - Geheimnisse.mp4"
	// long is an all-ASCII path of about 1 KB, folders nested deep.
	long := strings.Repeat("Bonusmaterial und Extras der Reihe/", 29) + "01 - Pilot.mp4"

	paths := []struct {
		name string
		p    string
	}{
		{name: "ascii-typical", p: typical},
		{name: "ascii-1KB", p: long},
		{name: "german-umlauts", p: "Serien/Dark/Staffel 01/01 - " + germanUmlauts + ".mp4"},
		{name: "cross-script", p: "Serien/Show/Season 01/01 - " + cyrillicCap + " und Ende.mp4"},
	}

	for _, bc := range paths {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(bc.p)))
			for b.Loop() {
				benchmarkWidthSink = EscapedLookalikeWidth(bc.p)
			}
		})
	}
}

// BenchmarkEscapedControlAndBidiWidth measures what EscapedControlAndBidiWidth
// costs per call on the shapes of path internal/scanner's walk charges a movie
// root's files at (#547): clean paths, which should report 0 allocs, and paths
// holding a control byte or a bidi override, which pay for one tokens slice.
// See scenario 17 in the file header. Run it from the repository root with
//
//	go -C server test ./internal/textsafe/ -run NONE -bench BenchmarkEscapedControlAndBidiWidth -benchmem
func BenchmarkEscapedControlAndBidiWidth(b *testing.B) {
	paths := []struct {
		name string
		p    string
	}{
		{name: "ascii-typical", p: "Filme/Das Boot (1981)/Das Boot (1981).mkv"},
		{name: "cyrillic", p: "Кино/Дом у дороги (1989)/Дом у дороги (1989).mp4"},
		{name: "control-byte", p: "Filme/Das Boot\x1f(1981)/Das Boot (1981).mkv"},
		{name: "bidi-override", p: "Filme/Das Boot \u202e(1981)/Das Boot (1981).mkv"},
	}

	for _, bc := range paths {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(bc.p)))
			for b.Loop() {
				benchmarkWidthSink = EscapedControlAndBidiWidth(bc.p)
			}
		})
	}
}

// FuzzEscapeControlAndBidi asserts EscapeControlAndBidi's guarantees on
// arbitrary paths, and that its form never meets EscapeLookalikePath's. See
// scenario 10 in the file header.
//
// The disjointness is what dedupeFindings relies on to keep one row per raw
// path with a single seen-set (#488). Each seed pairs a path with the one a
// scrub would have made it collide with. From the repository root,
//
//	go test -C server -fuzz '^FuzzEscapeControlAndBidi$' ./internal/textsafe
//
// explores beyond them, saving any failing input under
// testdata/fuzz/FuzzEscapeControlAndBidi.
func FuzzEscapeControlAndBidi(f *testing.F) {
	for _, seed := range [][2]string{
		{"Dark/Season 01/02 - Lü" + leftToRightMark + "gen.mp4", "Dark/Season 01/02 - Lügen.mp4"},
		{"Dark/Season 01/02 - Lu\xFFgen.mp4", "Dark/Season 01/02 - Lu" + replacementChar + "gen.mp4"},
		{`Dark/Season 01/02 - Lügen\u{200B}.mp4`, "Dark/Season 01/02 - Lügen" + formatZeroWidthSpace + ".mp4"},
		{"Dark/Season 01/02 - Lu" + leftToRightMark + combiningDiaeresis + "gen.mp4", "Dark/Season 01/02 - Lu" + combiningDiaeresis + "gen.mp4"},
		{"", ""},
		// Whitespace the ordinary form escapes (#664), each beside the plain
		// space it draws like or the path with none.
		{"Filme/Das\tBoot.mkv", "Filme/Das Boot.mkv"},
		{"Filme/Das" + lineSeparator + "Boot.mkv", "Filme/Das Boot.mkv"},
		{"Filme/Das Boot\r\n.mkv", "Filme/Das Boot.mkv"},
	} {
		f.Add(seed[0], seed[1])
	}

	f.Fuzz(func(t *testing.T, p, q string) {
		// Attributes checked: that EscapeControlAndBidi's result is valid UTF-8
		// and a fixed point of StripControlAndBidi; that it holds no raw
		// whitespace but U+0020 (#664); that decoding it gives back
		// p byte for byte; that it equals EscapeLookalikePath(q) or
		// EscapeControlAndBidi(q) only when p equals q; the width bounds
		// len(p) <= len(escaped) <= len(EscapeLookalikePath(p)) <= 6*len(p);
		// and that EscapedLookalikeWidth(p) is the lookalike form's length.
		escaped := EscapeControlAndBidi(p)
		checkEscapeWidths(t, p, escaped, EscapeLookalikePath(p))

		if !utf8.ValidString(escaped) {
			t.Fatalf("EscapeControlAndBidi(%q) = %q, which is not valid UTF-8 — the report row "+
				"would carry bytes the API cannot encode", p, escaped)
		}
		if got := StripControlAndBidi(escaped); got != escaped {
			t.Errorf("EscapeControlAndBidi(%q) = %q, which StripControlAndBidi still changes to %q — "+
				"something a scrub drops was left raw", p, escaped, got)
		}
		if i := strings.IndexFunc(escaped, func(r rune) bool { return unicode.IsSpace(r) && r != ' ' }); i >= 0 {
			r, _ := utf8.DecodeRuneInString(escaped[i:])
			t.Errorf("EscapeControlAndBidi(%q) = %q, which holds %U raw — whitespace other than "+
				"U+0020 breaks, stretches or disguises the report row it stands in (#664)", p, escaped, r)
		}

		decoded, err := decodeLookalikeEscapes(escaped)
		if err != nil {
			t.Fatalf("EscapeControlAndBidi(%q) = %q, which does not decode: %v", p, escaped, err)
		}
		if decoded != p {
			t.Errorf("EscapeControlAndBidi(%q) = %q decodes to %q — two different paths could "+
				"share one report row", p, escaped, decoded)
		}

		// Two independently fuzzed strings almost never come near each other, so
		// p is also checked against the paths a scrub would have folded it into,
		// which is exactly where #488's collisions came from.
		for _, other := range []string{q, StripControlAndBidi(p), strings.ReplaceAll(p, `\`, "")} {
			if other == p {
				continue
			}
			if got := EscapeLookalikePath(other); got == escaped {
				t.Errorf("EscapeControlAndBidi(%q) and EscapeLookalikePath(%q) are both %q — an "+
					"ordinary row could take a lookalike row's place", p, other, escaped)
			}
			if got := EscapeControlAndBidi(other); got == escaped {
				t.Errorf("EscapeControlAndBidi gives %q for both %q and %q — two ordinary rows "+
					"could collide on one path", escaped, p, other)
			}
		}
	})
}

// checkForeignLettersEscaped fails t unless lookalikeTokens(p) marks every
// letter markForeignScriptLetters' rule calls foreign (#504). The rule is
// restated here the slow, obvious way — a map of counts, scriptOf for every
// letter, the extension found on bytes — so a shortcut in the pass itself,
// letterScript's Latin probe or countedScript's reuse of the scripts already
// seen, cannot agree with itself and drift from the rule. Only the one
// direction is checked: a dominant-script letter may still be escaped by
// another pass for another reason.
//
// A path none of whose scripts may stand beside Latin is judged against Latin
// instead (#533): left to dominate itself, its title would read exactly like a
// Latin twin with nothing else around it.
func checkForeignLettersEscaped(t *testing.T, p string) {
	t.Helper()

	extension := len(p)
	slash := strings.LastIndexByte(p, '/')
	// A dot opening the final segment is no extension dot, as extensionDot rules.
	if dot := strings.LastIndexByte(p, '.'); dot > slash+1 {
		extension = dot
	}

	tokens := lookalikeTokens(p)
	weights := map[*unicode.RangeTable]int{}
	var order []*unicode.RangeTable
	scripts := make([]*unicode.RangeTable, len(tokens))
	at := 0
	for k, tok := range tokens {
		start := at
		at += int(tok.width)
		if start >= extension || !unicode.IsLetter(tok.r) {
			continue
		}
		script := scriptOf(tok.r)
		if script == nil {
			continue
		}
		scripts[k] = script
		if _, seen := weights[script]; !seen {
			order = append(order, script)
		}
		weights[script]++
	}

	together := func(a, b *unicode.RangeTable) bool {
		for _, set := range restrictiveScriptSets {
			hasA, hasB := false, false
			for _, s := range set {
				hasA = hasA || s == a
				hasB = hasB || s == b
			}
			if hasA && hasB {
				return true
			}
		}
		return false
	}

	var dominant *unicode.RangeTable
	best := -1
	for _, candidate := range order {
		weight := 0
		for _, other := range order {
			if other == candidate || together(other, candidate) {
				weight += weights[other]
			}
		}
		if weight > best {
			dominant, best = candidate, weight
		}
	}
	if !slices.ContainsFunc(order, func(s *unicode.RangeTable) bool { return together(s, unicode.Latin) }) {
		dominant = unicode.Latin
	}

	for k, script := range scripts {
		if script == nil || script == dominant || together(script, dominant) {
			continue
		}
		if !tokens[k].escape {
			t.Errorf("EscapeLookalikePath(%q) leaves %U raw, a letter of a script that may not "+
				"stand beside the path's dominant one — a cross-script twin of this path would "+
				"draw alike in the report", p, tokens[k].r)
		}
	}
}

// checkEscapeWidths fails t unless ordinary and lookalike, the two forms p is
// written in, hold the width bounds EscapeControlAndBidi's doc promises:
// len(p) <= len(ordinary) <= len(lookalike) <= 6*len(p). Taking both forms
// rather than computing them lets each caller reuse the one it already holds.
// It also fails t unless EscapedLookalikeWidth(p) is len(lookalike), scenario
// 14, and EscapedControlAndBidiWidth(p) is len(ordinary), scenario 17, so every
// path held to the bounds is held to both equalities too.
//
// Each end is load-bearing for internal/scanner's walk (#493), which charges
// a path at its written width: the floor keeps the raw copy inside the charge,
// the middle lets one lookalike charge stand for both forms wherever a row may
// take either, and the ceiling is the most a byte budget can be multiplied by.
// The walk reads those widths off EscapedLookalikeWidth and
// EscapedControlAndBidiWidth rather than the strings (#490, #547), so the
// bounds only reach the walk through the two equalities.
func checkEscapeWidths(t *testing.T, p, ordinary, lookalike string) {
	t.Helper()

	if got := EscapedLookalikeWidth(p); got != len(lookalike) {
		t.Errorf("EscapedLookalikeWidth(%q) = %d, but EscapeLookalikePath writes %q, %d bytes — "+
			"the walk's byte budget would be charged a width the report row does not have",
			p, got, lookalike, len(lookalike))
	}
	if got := EscapedControlAndBidiWidth(p); got != len(ordinary) {
		t.Errorf("EscapedControlAndBidiWidth(%q) = %d, but EscapeControlAndBidi writes %q, %d bytes — "+
			"a movie root's byte budget would be charged a width the report row does not have",
			p, got, ordinary, len(ordinary))
	}

	if len(ordinary) < len(p) {
		t.Errorf("EscapeControlAndBidi(%q) = %q is %d bytes, narrower than the %d of the path itself "+
			"— a budget charged at the written width would no longer cover the raw copy",
			p, ordinary, len(ordinary), len(p))
	}
	if len(lookalike) < len(ordinary) {
		t.Errorf("EscapeLookalikePath(%q) = %q is %d bytes, narrower than the %d of "+
			"EscapeControlAndBidi's %q — the lookalike charge would not cover the ordinary row",
			p, lookalike, len(lookalike), len(ordinary), ordinary)
	}
	if len(lookalike) > 6*len(p) {
		t.Errorf("EscapeLookalikePath(%q) = %q is %d bytes, past six times the path's own %d — "+
			"some byte grew by more than the widest escape", p, lookalike, len(lookalike), len(p))
	}
}

// TestEscapeWidths pins how wide each form writes a path, escape by escape.
// See scenario 11 in the file header.
//
// Exact widths rather than only the bounds, because the walk's byte budgets
// are sized from them (#493): a control byte costing five or six bytes rather
// than one is the arithmetic behind maxWalkedBytes' own doc.
func TestEscapeWidths(t *testing.T) {
	t.Parallel()

	const (
		// unitSeparator is U+001F, the widest one-byte control: \u{1F}.
		// controlStartOfHeading, U+0001, is the narrowest: \u{1}; and
		// combiningGraveBelow, U+0316, is written \u{316}.
		unitSeparator = "\x1F"
	)

	tests := []struct {
		name string
		// p is the path both forms are given.
		p string
		// wantOrdinary is len(EscapeControlAndBidi(p)), in bytes.
		wantOrdinary int
		// wantLookalike is len(EscapeLookalikePath(p)), in bytes.
		wantLookalike int
	}{
		{name: "the empty path", p: "", wantOrdinary: 0, wantLookalike: 0},
		{name: "a two-digit control", p: unitSeparator, wantOrdinary: 6, wantLookalike: 6},
		{name: "a one-digit control", p: controlStartOfHeading, wantOrdinary: 5, wantLookalike: 5},
		{name: "an invalid byte", p: "\xFF", wantOrdinary: 6, wantLookalike: 6},
		{name: "a backslash", p: `\`, wantOrdinary: 6, wantLookalike: 6},
		// Whitespace other than U+0020 is escaped in both forms (#664).
		{name: "a tab", p: controlTab, wantOrdinary: 5, wantLookalike: 5},
		{name: "a line separator", p: lineSeparator, wantOrdinary: 8, wantLookalike: 8},
		{
			// 1 + 2 bytes raw; both forms write \u{1F} and then, by the
			// mark-after-an-escape rule, \u{316}: six bytes plus seven.
			name:          "a combining mark after a control",
			p:             unitSeparator + combiningGraveBelow,
			wantOrdinary:  13,
			wantLookalike: 13,
		},
		{
			name:          "a plain path",
			p:             "Dark/Season 01/01 - Pilot.mp4",
			wantOrdinary:  len("Dark/Season 01/01 - Pilot.mp4"),
			wantLookalike: len("Dark/Season 01/01 - Pilot.mp4"),
		},
		{
			// 2 + 2 + 7 bytes raw; the lookalike form writes the mark as the
			// seven-byte \u{308}.
			name:          "a decomposed u with diaeresis",
			p:             "Lu" + combiningDiaeresis + "gen.mp4",
			wantOrdinary:  11,
			wantLookalike: 16,
		},
		{
			// 19 ASCII bytes, three two-byte Cyrillic letters and the four of
			// ".mp4": 29 raw, which the ordinary form leaves as it is. The
			// lookalike form writes each letter as a seven-byte escape, \u{421}
			// and so on (#504): 19 + 21 + 4.
			name:          "a Cyrillic title in a Latin path",
			p:             "Show/Season 1/01 - " + cyrillicCap + ".mp4",
			wantOrdinary:  29,
			wantLookalike: 44,
		},
		{
			// 10 ASCII bytes, the same six of Cyrillic and ".mp4": 20 raw. With
			// no other letters in the path the title is judged against Latin
			// and written out all the same (#533): 10 + 21 + 4.
			name:          "an all-Cyrillic title under a folder of digits",
			p:             "1883/01 - " + cyrillicCap + ".mp4",
			wantOrdinary:  20,
			wantLookalike: 35,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Attributes checked: len(EscapeControlAndBidi(p)),
			// len(EscapeLookalikePath(p)), and the width bounds between them.
			ordinary := EscapeControlAndBidi(tc.p)
			lookalike := EscapeLookalikePath(tc.p)

			if len(ordinary) != tc.wantOrdinary {
				t.Errorf("EscapeControlAndBidi(%q) = %q, %d bytes, want %d",
					tc.p, ordinary, len(ordinary), tc.wantOrdinary)
			}
			if len(lookalike) != tc.wantLookalike {
				t.Errorf("EscapeLookalikePath(%q) = %q, %d bytes, want %d",
					tc.p, lookalike, len(lookalike), tc.wantLookalike)
			}
			checkEscapeWidths(t, tc.p, ordinary, lookalike)
		})
	}
}

// TestEscapeWidthsAcrossCodeSpace sweeps every rune after a control byte and
// asserts both forms hold the width bounds. See scenario 12 in the file
// header.
//
// Shaped like TestEscapeCoversRenderedName and swept for its reason. A
// control first, rather than "a" as there, so every combining mark in the
// code space meets markMarksAfterEscapes, the one place a rune neither form
// would escape on its own is written as an escape anyway.
// Surrogates are skipped because string(rune) turns them into U+FFFD.
func TestEscapeWidthsAcrossCodeSpace(t *testing.T) {
	t.Parallel()

	// Attributes checked: for every rune r, the width bounds of
	// EscapeControlAndBidi and EscapeLookalikePath of U+001F+r.
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}

		p := "\x1F" + string(r)
		checkEscapeWidths(t, p, EscapeControlAndBidi(p), EscapeLookalikePath(p))
		// One broken rule would fail every rune of a class — every combining
		// mark, say — and a million near-identical lines would bury the first.
		if t.Failed() {
			return
		}
	}
}
