package textsafe

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// EscapeLookalikePath rewrites a path reported under internal/naming's ReasonConfusableEpisode,
// ReasonConfusableSeasonFolder or ReasonConfusableSeriesFolder — and, in
// internal/scanner, the truncation row of a withheld series folder too large
// to number (#444) — so that every difference RenderedName folds away is
// written out where a reader can see it (#424, #414). Shown as they are, the
// claimants of a withheld slot draw identically — that is why the slot was
// withheld — and a household tidying up "the duplicate" by hand cannot tell
// which file it is about to delete.
//
// A rune is written as \u{HEX}, in upper-case hexadecimal without padding, and a
// byte that is not valid UTF-8 as \x{HEX}. A backslash in the path is always
// written as \u{5C}, so every backslash in the result opens an escape and two
// different paths can never produce the same result. The runes escaped are:
//
//   - every rune RenderedName drops — controls, format characters other than
//     the prepended concatenation marks, which draw and so are left as they
//     are (#421), the two joiners, U+034F COMBINING GRAPHEME JOINER, the
//     variation selectors and the other default-ignorable code points;
//   - whitespace other than U+0020 SPACE, the Hangul fillers and the blank
//     glyphs isBlankGlyph names (#451), which RenderedName reads as a space;
//   - a U+0020 that RenderedName or RenderedFileName would collapse or trim: at
//     either end of a segment, beside another space, or beside the dot before a
//     file's extension;
//   - within a stretch of text Unicode would recompose (an NFC segment) that is
//     not already in NFC, every rune after the first, and the first too when it
//     is not NFC on its own — so "a" plus U+0308 shows as a\u{308} while the
//     precomposed "ä" of an ordinary path is left alone — and every rune of a
//     segment norm cut off a run of more than 30 marks, which is NFC on its
//     own but not once rejoined (#434);
//   - a letter outside the path's dominant script that UTS #39's Highly
//     Restrictive level would not let stand beside it — the Cyrillic of
//     "01 - Сар.mp4" under a Latin series folder — leaving the extension
//     alone (#504; see markForeignScriptLetters). A path whose letters,
//     extension aside, are in no script that may stand beside Latin is judged
//     against Latin instead, so every letter of one wholly in Cyrillic, Greek,
//     Arabic or a mix of such scripts is escaped — "1883/01 - Сар.mp4"
//     reads "1883/01 - \u{421}\u{430}\u{440}.mp4" beside "1883/01 - Cap.mp4"
//     — while one wholly in Latin, Han, Kana, Bopomofo or Hangul is left as it
//     is (#533);
//   - a combining mark directly after an escape, which would otherwise draw on
//     the escape's closing brace — and so a whole run of marks after one.
//
// What is left of each segment is its own RenderedName, so two claimants that
// differ anywhere at all differ in something that is drawn, and a letter
// borrowed from another script is spelled out rather than drawn. It is applied to
// the lookalike rows only, not to every reported path: a path a Mac wrote
// decomposed, or a Persian name with a zero-width non-joiner in it, is an
// ordinary name everywhere else, and escaping it would make every such row
// harder to read for no gain. The only ordinary rows it is applied to are
// those whose path draws like a lookalike row's path in the same root's
// report, as internal/naming's RendersLikeAnyPath judges it — a symlink named like a claimant
// plus a variation selector — since shown as it is such a row would pass for
// the claimant's own (#494). Every other reported path is written through
// EscapeControlAndBidi, which escapes a subset of these the same way, so its
// result is never longer than this one's — see its doc for the width bounds
// both forms promise. A caller that needs only the width of the result, as
// internal/scanner's walk does for every series-root file and pruned path it
// charges, has EscapedLookalikeWidth, which runs the same passes and builds no
// string.
func EscapeLookalikePath(p string) string {
	return writeEscapes(p, lookalikeTokens(p))
}

// EscapedLookalikeWidth is len(EscapeLookalikePath(p)) without the string:
// the same tokens, marked by the same passes, summed at the width each would
// be written at. It exists for internal/scanner's walk, which charges a
// series root's file paths against its byte budget at this width (#493,
// #547), and every pruned subtree's path against its own, since such a row
// takes this form when it draws like a lookalike row's (#494); the walk used
// to build the escaped string only to measure and drop it (#490). A movie
// root's file paths are measured by EscapedControlAndBidiWidth instead.
//
// On an all-ASCII path it allocates once, for the tokens slice, eight bytes
// per rune (#498; see escapeToken); anything else also pays norm's allocation
// for each segment
// markNonNFCSegments has to check, and markForeignScriptLetters' per-script
// letter counts, which outgrow their four-entry stack buffer only on a path
// spelling more than four scripts. The hexadecimal of each escape is spelled
// into a stack buffer only to count its digits.
func EscapedLookalikeWidth(p string) int {
	return escapedWidth(p, lookalikeTokens(p))
}

// EscapedControlAndBidiWidth is len(EscapeControlAndBidi(p)) without the
// string: the width internal/scanner's walk charges a movie root's file paths
// at, since nothing in a movie root's report is written in the lookalike form
// (#547). It shares ordinaryTokens' marking with EscapeControlAndBidi and
// escapedWidth's sum with EscapedLookalikeWidth, so neither width can drift
// from the form it stands for.
//
// A path with nothing to escape, almost every path, costs one pass over its
// runes and no allocation at all; any other path allocates its tokens slice,
// eight bytes per rune, released at once.
func EscapedControlAndBidiWidth(p string) int {
	tokens := ordinaryTokens(p)
	if tokens == nil {
		return len(p)
	}
	return escapedWidth(p, tokens)
}

// escapedWidth is the length writeEscapes(p, tokens) would return, summed
// without building it: each token not marked counts its raw bytes, and each
// marked one the width of its escape as escapeSpelling spells it. tokens must
// be escapeTokens(p)'s, in order, with whatever marking the caller's form
// applies.
func escapedWidth(p string, tokens []escapeToken) int {
	// The largest value written is U+10FFFF, six hexadecimal digits.
	var hex [8]byte
	width, at := 0, 0
	for _, t := range tokens {
		raw := p[at : at+int(t.width)]
		at += len(raw)
		if !t.escape {
			width += len(raw)
			continue
		}
		opening, digits := escapeSpelling(raw, t, hex[:0])
		width += len(opening) + len(digits) + len("}")
	}
	return width
}

// escapeSpelling is how a token marked for escape is written: the opening,
// `\x{` for a byte that decodes as no rune and `\u{` for a rune, and the
// upper-case hexadecimal of the byte or the rune appended to hex, which the
// caller closes with a brace. It is the one place the spelling lives, so
// writeEscapes and escapedWidth cannot drift apart; raw must be the
// t.width bytes of the path t covers, sliced by a caller walking the tokens of
// escapeTokens(p) in order, and hex should have room for six digits, or the
// append allocates.
func escapeSpelling(raw string, t escapeToken, hex []byte) (opening string, digits []byte) {
	// invalid is checked first: such a token carries escape too, and \x{HEX} of
	// the byte is what tells it from a genuine U+FFFD.
	if t.invalid {
		return `\x{`, appendUpperHex(hex, uint64(raw[0]))
	}
	return `\u{`, appendUpperHex(hex, uint64(t.r)) //nolint:gosec // a decoded rune is never negative: at most utf8.MaxRune, or RuneError
}

// lookalikeTokens tokenises p and marks every token EscapeLookalikePath
// writes as an escape, ready for writeEscapes or EscapedLookalikeWidth. Both
// go through it so the string and its width can never disagree.
func lookalikeTokens(p string) []escapeToken {
	tokens := escapeTokens(p)
	// INVARIANT: the four passes only set escape, never read it, so their order
	// is free; markMarksAfterEscapes reads it, so it runs after all of them.
	markDroppedRunes(tokens)
	markNonNFCSegments(p, tokens)
	markEdgeSpaces(tokens)
	markForeignScriptLetters(p, tokens)
	markMarksAfterEscapes(tokens)
	return tokens
}

// EscapeControlAndBidi is the form every reported path that is not a lookalike
// claimant's is written in (#488), save an ordinary row whose path draws like a
// lookalike row's path in the same root's report, which internal/scanner writes
// through EscapeLookalikePath instead so the two read apart (#494; see
// internal/naming's RendersLikeAnyPath): what StripControlAndBidi would drop — a control, a
// bidirectional override, a format character that draws nothing — is written
// as \u{HEX} instead of removed, a byte that is not valid UTF-8 as
// \x{HEX} instead of U+FFFD, and a backslash as \u{5C}, as is a combining mark
// directly after any of them. Whitespace other than U+0020 SPACE — the tabs and
// line breaks StripControlAndBidi keeps, U+2028 and U+2029, the no-break and
// other wide spaces — is written as \u{HEX} too, so a name cannot break one
// report row into what reads as two wherever line breaks are kept (#664).
// Everything else is left as it is: U+0020 wherever it stands, the joiners,
// and decomposed text.
//
// Its escapes are spelled exactly as EscapeLookalikePath's are, every
// backslash included, so one decoding inverts both. Two different paths
// therefore never meet in either form, nor one path's ordinary form another's
// lookalike form, which a scrub could not promise: removing a character is
// exactly what made two names one.
//
// The runes it escapes are a subset of EscapeLookalikePath's, token for token
// — every rune escapesInOrdinaryPath names, markDroppedRunes marks too, its
// whitespace rule included, and the two share markMarksAfterEscapes' rule for
// a mark after an escape — and an escape is never narrower than what it
// replaces: a one-byte rune or an invalid byte becomes five or six bytes, a
// two-byte rune six or seven, a three-byte rune seven or eight, a four-byte
// rune nine or ten. So for every path p,
//
//	len(p) <= len(EscapeControlAndBidi(p)) <= len(EscapeLookalikePath(p)) <= 6*len(p)
//
// and every link of that chain is promised, not incidental: internal/scanner's
// walk charges each path against its byte budgets at the written width, and
// leans on the raw length being the floor, on the lookalike form being the
// wider of the two and on six being the most any byte can grow by (#493).
// FuzzEscapeLookalikePath, FuzzEscapeControlAndBidi and
// TestEscapeWidthsAcrossCodeSpace hold every path they see to the chain, and
// TestEscapeWidths pins the width of each escape. The walk reads both widths
// off EscapedLookalikeWidth and EscapedControlAndBidiWidth rather than the
// strings (#490, #547), so all four also hold each to the length of the form
// it measures.
//
// A path with nothing to escape, almost every path, is returned as it is,
// without allocating.
func EscapeControlAndBidi(p string) string {
	tokens := ordinaryTokens(p)
	if tokens == nil {
		return p
	}
	return writeEscapes(p, tokens)
}

// ordinaryTokens tokenises p and marks every token EscapeControlAndBidi writes
// as an escape, ready for writeEscapes or escapedWidth, or returns nil when p
// has nothing to escape — checked by a pass over its runes before any token is
// built, so the common clean path allocates nothing. EscapeControlAndBidi and
// EscapedControlAndBidiWidth both go through it so the string and its width can
// never disagree.
func ordinaryTokens(p string) []escapeToken {
	clean := true
	for _, r := range p {
		// Ranging over a string yields utf8.RuneError for an invalid byte, so the
		// check below sees it too; a genuine U+FFFD only costs the slow path.
		if r == utf8.RuneError || escapesInOrdinaryPath(r) {
			clean = false
			break
		}
	}
	if clean {
		return nil
	}

	tokens := escapeTokens(p)
	for k := range tokens {
		if escapesInOrdinaryPath(tokens[k].r) {
			tokens[k].escape = true
		}
	}
	markMarksAfterEscapes(tokens)
	return tokens
}

// escapesInOrdinaryPath reports whether EscapeControlAndBidi writes r as an
// escape: a backslash, a rune StripControlAndBidi would drop, or whitespace
// other than U+0020 SPACE, so a tab, a line break or U+2028 cannot split one
// report row into what reads as two (#664). It is the one test both
// ordinaryTokens' quick check and its marking loop use, so the two cannot
// drift apart, and markDroppedRunes starts from it, so every rune it names the
// lookalike form escapes too.
func escapesInOrdinaryPath(r rune) bool {
	// INVARIANT: markDroppedRunes builds on this; narrowing it narrows the
	// lookalike form too, which TestEscapeCoversRenderedName catches.
	return r == '\\' || DropsFromTitle(r) || (unicode.IsSpace(r) && r != ' ')
}

// markMarksAfterEscapes marks for escape every combining mark directly after
// a token already marked, and so a whole run of marks after one, since a raw
// mark there would draw on the escape's closing brace. It reads what the other
// passes set, so it runs after all of them, and it is the one place the rule
// lives: writeEscapes and escapedWidth both take its result as given.
func markMarksAfterEscapes(tokens []escapeToken) {
	// Each mark is marked before the next one is read, so a run follows its
	// first member.
	for k := 1; k < len(tokens); k++ {
		if tokens[k-1].escape && !tokens[k].escape && unicode.Is(unicode.M, tokens[k].r) {
			tokens[k].escape = true
		}
	}
}

// writeEscapes writes p back out with each token marked for escape written as
// escapeSpelling spells it, closed with a brace, and every other token as the
// bytes it covers. tokens must be escapeTokens(p) with its marking finished,
// markMarksAfterEscapes included; it decides nothing itself, so escapedWidth
// can sum what it would write without writing it.
func writeEscapes(p string, tokens []escapeToken) string {
	var b strings.Builder
	// len(p) is the written width's floor and exact when nothing is escaped, the
	// one growth TestEscapeLookalikePathASCIIAllocs counts.
	b.Grow(len(p))
	// The largest value written is U+10FFFF, six hexadecimal digits.
	var hex [8]byte
	at := 0
	for _, t := range tokens {
		raw := p[at : at+int(t.width)]
		at += len(raw)
		if !t.escape {
			b.WriteString(raw)
			continue
		}
		opening, digits := escapeSpelling(raw, t, hex[:0])
		b.WriteString(opening)
		b.Write(digits)
		b.WriteByte('}')
	}

	return b.String()
}

// escapeToken is one rune of the path EscapeLookalikePath or
// EscapeControlAndBidi is given, or one byte of it that decodes as no rune,
// along with whether it is to be written as an escape. A token carries no
// offset into the path: the tokens of a path cover it end to end in order, so
// each pass that needs the bytes behind a token sums the widths before it as
// it walks. That keeps a token to eight bytes, the transient cost per rune of
// every path internal/scanner's walk builds tokens for — every one it measures
// with EscapedLookalikeWidth, and every one with something to escape that it
// measures with EscapedControlAndBidiWidth (#498, #547);
// TestEscapeTokenSize holds it there. The slice lives for one call.
type escapeToken struct {
	// r is the decoded rune; utf8.RuneError when invalid is set.
	r rune
	// width is how many bytes of the path the token covers, one to
	// utf8.UTFMax; always 1 when invalid is set.
	width uint8
	// invalid is set for a byte that decodes as no rune, which is written as
	// \x{HEX} of that byte and never as \u{HEX}.
	invalid bool
	// escape is set once the token is to be written as an escape rather than
	// raw: by a marking pass, markMarksAfterEscapes included for a combining
	// mark after an escape. It is always set alongside invalid, so a mark after
	// an undecodable byte is escaped too; invalid then picks \x{HEX} over
	// \u{HEX}.
	escape bool
}

// escapeTokens splits p into one escapeToken per rune, and per byte that
// decodes as no rune. An invalid byte starts out marked for escape, so the
// combining-mark rule sees it as one; every other token starts out raw for the
// marking passes to decide.
func escapeTokens(p string) []escapeToken {
	tokens := make([]escapeToken, 0, utf8.RuneCountInString(p))
	for i := 0; i < len(p); {
		r, width := utf8.DecodeRuneInString(p[i:])
		// Width 1 is what separates an undecodable byte from a genuine U+FFFD,
		// which decodes three bytes wide and draws itself.
		invalid := r == utf8.RuneError && width == 1
		tokens = append(tokens, escapeToken{r: r, width: uint8(width), invalid: invalid, escape: invalid}) //nolint:gosec // utf8.DecodeRuneInString's width is 1 to utf8.UTFMax
		i += width
	}
	return tokens
}

// markDroppedRunes marks for escape every token RenderedName would drop or
// read as a plain space — and every backslash, so that a backslash in the
// result always opens an escape. It must cover RenderedName's rune map
// exactly; a rune added there needs adding here.
func markDroppedRunes(tokens []escapeToken) {
	for k := range tokens {
		r := tokens[k].r
		// INVARIANT: covers RenderedName's rune map (its Hangul fillers fall
		// under IgnorableBeyondFormat, its blank glyphs are named here);
		// TestEscapeCoversRenderedName fails on drift. Starting from
		// escapesInOrdinaryPath makes every rune the ordinary form escapes one
		// this form marks too, by construction.
		if escapesInOrdinaryPath(r) || IsKeptJoiner(r) || IgnorableBeyondFormat(r) || isBlankGlyph(r) {
			tokens[k].escape = true
		}
	}
}

// markNonNFCSegments marks for escape the decomposed text in p: it walks the
// NFC segments, the spans normalisation works on independently, and in any
// segment NFC would change marks every rune after the first, and the first
// too when it is not NFC on its own. A segment that opens on a combining mark
// past the start of p, the tail of a run norm cut at the stream-safe limit, is
// marked whole even though it is NFC by itself. tokens must be
// escapeTokens(p).
//
// An ASCII byte followed by another ASCII byte or by the end of p is a segment
// on its own, and is passed over without asking norm anything (#490): it is
// NFC and has no combining class, so there is nothing to check and nothing to
// mark. An ASCII byte before a non-ASCII one is left to norm, because the rune
// after it may compose onto it. On an all-ASCII path every byte takes the
// first branch, so the allocation inside each norm.NFC.IsNormalString call is
// never paid.
func markNonNFCSegments(p string, tokens []escapeToken) {
	// at is the byte offset of tokens[k], carried along since a token holds
	// none of its own.
	k, at := 0, 0
	for i := 0; i < len(p); {
		// norm opens a segment before every rune with no leading non-starters,
		// which every ASCII rune is, so an ASCII byte followed by another or by
		// the end of the path is a one-byte segment without asking. One followed
		// by a non-ASCII byte may not be: "u" then U+0308 is one segment, and
		// norm decides. A skip that cut such a pair would strand the mark in a
		// segment of its own and escape it as a stream-safe cut, which
		// TestEscapeLookalikePath's "Lu" + U+0316 row, left raw, holds against.
		n := 1
		if p[i] >= utf8.RuneSelf || (i+1 < len(p) && p[i+1] >= utf8.RuneSelf) {
			// With atEOF set, a non-empty input always yields a boundary at least
			// one byte in, so n is never zero and the loop always advances.
			n = norm.NFC.NextBoundaryInString(p[i:], true)
		}
		segment := p[i : i+n]
		segmentFirst, segmentAt := k, at
		// INVARIANT: k reaches i+n before the ASCII skip below continues, so the
		// next segment's segmentFirst is its own first token.
		for k < len(tokens) && at < i+n {
			at += int(tokens[k].width)
			k++
		}
		// A lone ASCII byte, whether skipped above or cut by norm before a
		// non-ASCII starter, is NFC with combining class zero: nothing to mark.
		if n == 1 && p[i] < utf8.RuneSelf {
			i++
			continue
		}
		// A segment that opens on a combining mark past the start of the path is
		// one norm cut short after 30 marks in a row, the stream-safe limit.
		// Each half is NFC on its own, but NFC of the whole puts a U+034F at the
		// cut, so the half after it is escaped outright.
		forced := i > 0 && norm.NFC.PropertiesString(segment).CCC() != 0
		if forced || !norm.NFC.IsNormalString(segment) {
			// The whole tail, not just the runes NFC rewrites: twins can differ in
			// mark order alone, which canonical reordering draws identically.
			// Only the first token's own bytes are ever asked about, so
			// segmentAt need not move with j.
			for j := segmentFirst; j < k; j++ {
				if forced || j > segmentFirst || !norm.NFC.IsNormalString(p[segmentAt:segmentAt+int(tokens[j].width)]) {
					tokens[j].escape = true
				}
			}
		}
		i += n
	}
}

// markEdgeSpaces marks for escape the U+0020 spaces RenderedName would trim or
// collapse, path segment by path segment, splitting on '/'. Only the last
// segment is a file name, so only there does the dot before the extension
// count as an edge, matching RenderedFileName.
func markEdgeSpaces(tokens []escapeToken) {
	segmentStart := 0
	for end := 0; end <= len(tokens); end++ {
		if end < len(tokens) && tokens[end].r != '/' {
			continue
		}
		dot := -1
		if end == len(tokens) {
			if at := extensionDot(tokens); at < len(tokens) {
				dot = at
			}
		}
		for j := segmentStart; j < end; j++ {
			if tokens[j].r != ' ' {
				continue
			}
			// The edge tests short-circuit first, so j-1 and j+1 are only read for
			// an interior space and stay inside this segment.
			if j == segmentStart || j == end-1 ||
				tokens[j-1].r == ' ' || tokens[j+1].r == ' ' ||
				(dot >= 0 && (j == dot-1 || j == dot+1)) {
				tokens[j].escape = true
			}
		}
		segmentStart = end + 1
	}
}

// markForeignScriptLetters marks for escape every letter whose script is
// neither the path's dominant script nor one UTS #39's Highly Restrictive
// level lets stand beside it (restrictiveScriptSets), so a pure cross-script
// pair — "01 - Cap.mp4" beside "01 - Сар.mp4" — no longer draws alike in the
// report (#504). RenderedName folds no script, so no other pass touches them.
//
// Dominance is counted over the whole path rather than per segment: a file
// name's stem is usually a single word in a single script, so judged on its
// own "Сар" would always be at home and the pair would still read the same.
// The final segment's extension is left out of the count and never escaped —
// ".mp4" is Latin on a Cyrillic title too, and spelling it out would bury the
// title.
//
// The dominant script is the one whose letters, together with those of every
// script it may stand beside, are the most, a tie going to the one met first —
// so the combinations UTS #39 recommends count as one, and a Japanese title
// split between Han, Hiragana and Katakana outweighs a Cyrillic word longer
// than any one of the three. Letters scriptOf places in no script (Common,
// Inherited) neither count nor are escaped for their script — though a mark
// after an escaped letter is still escaped by markMarksAfterEscapes. Each
// letter is then judged against the dominant script alone, not against every
// script the path spells, so a Hiragana letter in a path Hangul dominates is
// escaped even though each pairs with Han.
//
// Judging the whole path means a pair can read apart through a folder rather
// than through the letters that differ: "Тьма/Season 1/01 - Сар.mp4" is
// Cyrillic-dominant and spells out "Season", while its twin
// "Тьма/Season 1/01 - Cap.mp4" is Latin-dominant and spells out "Тьма". The
// two rows still differ, which is all the report needs of them.
//
// A path none of whose counted scripts may stand beside Latin is judged
// against Latin instead (#533), however many scripts it spells: left to
// dominate itself it would read like its Latin twin, so "1883/01 - Сар.mp4" is
// written out whole beside "1883/01 - Cap.mp4", and a Cyrillic path and its
// Greek twin are both written out. One letter of Latin, or of a script that may
// stand beside it, is enough to bring the dominance count back, so
// "Тьма/01 - Сар 1080p.mkv" keeps its Cyrillic drawn and spells out the "p"
// where "Тьма/01 - Сар.mkv" is written out whole; either way its rows differ
// from a Latin twin's. A path wholly in Latin, or in scripts
// restrictiveScriptSets lets stand beside it, is left untouched, so a Han title
// and its Katakana lookalike still read alike. tokens must be escapeTokens(p).
func markForeignScriptLetters(p string, tokens []escapeToken) {
	// An all-ASCII path is all Latin, so there is nothing to mark and no
	// script table to consult on the path every walked file takes.
	if IsASCII(p) {
		return
	}

	// INVARIANT: beforeExtension shares tokens' backing array, so marking
	// beforeExtension[k] below is what marks the token writeEscapes reads; a
	// copy here would mark nothing.
	beforeExtension := tokens[:extensionDot(tokens)]

	// Room for a few scripts on the stack; a path spelling more than that is
	// rare enough for the append to allocate.
	var buf [4]scriptCount
	counts := buf[:0]
	for _, t := range beforeExtension {
		if !unicode.IsLetter(t.r) {
			continue
		}
		i := countedScript(t.r, counts)
		if i < 0 {
			script := letterScript(t.r)
			if script == nil {
				continue
			}
			counts = append(counts, scriptCount{script: script})
			i = len(counts) - 1
		}
		counts[i].letters++
	}
	if len(counts) == 0 {
		return
	}

	dominant := counts[0].script
	switch {
	case !slices.ContainsFunc(counts, func(c scriptCount) bool { return mayStandBeside(c.script, unicode.Latin) }):
		// A path with no script that may stand beside Latin would otherwise
		// dominate itself and read like a Latin twin, so it is judged against
		// Latin, the script of the folders, extensions and report around it
		// (#533). That holds however many scripts it spells: "Сар Π" judged on
		// its own escapes only the Π, which "Cap Π" escapes too. Tested ahead of
		// the one-script case below, whose early return would leave such a path raw.
		dominant = unicode.Latin
	case len(counts) == 1:
		// One script that may stand beside Latin has nothing foreign to mark.
		return
	default:
		// counts is in first-met order, so a strict comparison hands a tie to
		// the earlier script.
		best := -1
		for _, c := range counts {
			weight := 0
			for _, d := range counts {
				if d.script == c.script || mayStandBeside(d.script, c.script) {
					weight += d.letters
				}
			}
			if weight > best {
				dominant, best = c.script, weight
			}
		}
	}

	for k := range beforeExtension {
		r := beforeExtension[k].r
		if !unicode.IsLetter(r) {
			continue
		}
		// Every letter counted above has its script in counts, so this finds
		// it without scriptOf; a letter it misses is one scriptOf placed in no
		// script.
		i := countedScript(r, counts)
		if i < 0 || counts[i].script == dominant || mayStandBeside(counts[i].script, dominant) {
			continue
		}
		beforeExtension[k].escape = true
	}
}

// countedScript is the index in counts of the script r belongs to, or -1 when
// none of them holds it. Asking the handful of scripts a path has already
// shown before falling back to scriptOf's sweep of every table keeps a
// non-Latin library's paths to about one sweep per script they spell, rather
// than one per letter.
func countedScript(r rune, counts []scriptCount) int {
	return slices.IndexFunc(counts, func(c scriptCount) bool { return unicode.Is(c.script, r) })
}

// scriptCount is how many of a path's letters one script spells, for
// markForeignScriptLetters to pick the dominant script by.
type scriptCount struct {
	// script is the script's table, compared by identity as scriptOf returns it.
	script *unicode.RangeTable
	// letters is how many letters of the counted path the script spells.
	letters int
}

// letterScript is scriptOf for a letter and nil for anything else, with the
// Latin table tried first: it is the script nearly every library path is
// spelled in, and scriptOf would otherwise range over every table there is.
func letterScript(r rune) *unicode.RangeTable {
	if !unicode.IsLetter(r) {
		return nil
	}
	if unicode.Is(unicode.Latin, r) {
		return unicode.Latin
	}
	return scriptOf(r)
}

// mayStandBeside reports whether some set in restrictiveScriptSets holds both
// a and b, so a letter of one beside the other is an ordinary mixed spelling —
// a Japanese title in a Latin path — rather than a lookalike to write out.
func mayStandBeside(a, b *unicode.RangeTable) bool {
	return slices.ContainsFunc(restrictiveScriptSets, func(set []*unicode.RangeTable) bool {
		return slices.Contains(set, a) && slices.Contains(set, b)
	})
}

// extensionDot is the index of the token holding the dot before the final
// segment's extension, or len(tokens) when that segment has none — the cut
// RenderedFileName makes, where a leading dot is no extension dot, since it
// renders a name whole when its dot is at 0. markEdgeSpaces and
// markForeignScriptLetters both cut there.
func extensionDot(tokens []escapeToken) int {
	// Stops above 0, so tokens[j-1] is always in range and a dot opening the
	// whole path counts as leading.
	for j := len(tokens) - 1; j > 0; j-- {
		switch tokens[j].r {
		case '/':
			return len(tokens)
		case '.':
			if tokens[j-1].r == '/' {
				return len(tokens)
			}
			return j
		}
	}
	return len(tokens)
}

// appendUpperHex appends v to dst in upper-case hexadecimal with no leading
// zeros, the spelling EscapeLookalikePath's and EscapeControlAndBidi's escapes
// promise, and returns the extended slice. It writes into the caller's buffer
// rather than returning a string, so an escape allocates nothing when dst has
// room; TestAppendUpperHex holds it to that.
func appendUpperHex(dst []byte, v uint64) []byte {
	start := len(dst)
	dst = strconv.AppendUint(dst, v, 16)
	for i := start; i < len(dst); i++ {
		if 'a' <= dst[i] && dst[i] <= 'f' {
			dst[i] -= 'a' - 'A'
		}
	}
	return dst
}
