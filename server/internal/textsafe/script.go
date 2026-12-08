package textsafe

import (
	"slices"
	"unicode"
)

// ScriptTwins reports whether a and b, two titles already put through
// RenderedName, differ from each other only by letters of another script: the
// same number of runes, and at every position where they differ, a letter on
// each side, each from a script of its own, and the two scripts not the same.
// "Lügen" and "Lügеn" with a Cyrillic е are twins; so are "Cap" and the
// all-Cyrillic "Сар". Two equal titles are not twins — that pair is
// internal/naming's confusableCollision's — and neither are titles of different length, titles
// differing in a digit or a punctuation mark, which belong to no script, or
// titles differing within one script: "Lugen" beside "Lügen", or a change of
// case, both of which read apart on screen.
//
// It is a comparison of scripts position by position, not the Unicode
// confusables table, which this package does not carry. So it reaches further
// than a homoglyph: "Dark" and "Дark" are twins although nobody would mistake
// the one letter for the other. Inside one episode slot that is accepted — the
// two files can never both be indexed, so the only question is whether the
// byte-first one may win, and a title spelled in two scripts is reason enough
// to say no (#439) — and among the folders claiming one season number for the
// same reason, where internal/naming's titleScriptCollision asks it of their titles (#502). It
// also reaches less far than the table: a twin whose rune count differs after
// NFC, or one that swaps a letter within the same script
// as well, is left to MixedScripts, which catches it when it is the winner;
// a lookalike wholly within one script, an "l" for an "I", is decided on
// bytes as before.
func ScriptTwins(a, b string) bool {
	if a == b {
		return false
	}

	ra, rb := []rune(a), []rune(b)
	if len(ra) != len(rb) {
		return false
	}

	for i, x := range ra {
		y := rb[i]
		if x == y {
			continue
		}

		if !unicode.IsLetter(x) || !unicode.IsLetter(y) {
			return false
		}

		sx, sy := scriptOf(x), scriptOf(y)
		if sx == nil || sy == nil || sx == sy {
			return false
		}
	}

	return true
}

// scriptOf is the script table r belongs to — unicode.Latin, unicode.Cyrillic,
// unicode.Han and so on, the values of unicode.Scripts — or nil when it belongs
// to none in particular: a rune of the Common or Inherited pseudo-scripts,
// which hold the ASCII digits, most punctuation and the shared combining
// diacritics, or one the tables do not know. Those two are set aside because a
// rune in them is shared across scripts, and ScriptTwins, MixedScripts and
// markForeignScriptLetters must not count it as a script of its own; a
// combining acute takes the script of the letter it sits on, which
// MixedScripts sees in that letter.
//
// Every rune is in at most one script table, so the order Go ranges over the
// map in cannot change the answer. The sweep costs one range lookup per script
// table per rune. ScriptTwins and MixedScripts pay it only for the titles of an
// episode slot, or of a season number's folders, with more than one claimant,
// but EscapedLookalikeWidth reaches it through letterScript on every
// non-ASCII series-root file and pruned path internal/scanner's walk charges,
// which is why letterScript answers Latin before falling through to
// it and markForeignScriptLetters asks the scripts a path has already shown
// (countedScript) before asking it at all.
func scriptOf(r rune) *unicode.RangeTable {
	for _, table := range unicode.Scripts {
		// INVARIANT: unicode.Scripts holds the same pointers as unicode.Latin and the
		// rest, so scripts compare by identity here and in restrictiveScriptSets.
		if table == unicode.Common || table == unicode.Inherited {
			continue
		}

		if unicode.Is(table, r) {
			return table
		}
	}

	return nil
}

// MixedScripts reports whether title, already put through RenderedName,
// spells its letters in more than one script, beyond the combinations a
// language ordinarily writes in. "Lügеn" with a Cyrillic е among Latin letters
// is mixed; so is "Cafе́", where the acute is a mark belonging to no script and
// the Cyrillic letter under it is what mixes the title. A title wholly in one
// script is not, however much it draws like a title in another — "Сар" beside
// "Cap" is ScriptTwins' to catch — and neither is one whose scripts are
// written together as a matter of course: Japanese sets Han, Hiragana and
// Katakana side by side with a Latin acronym or two, Korean Hangul with Han,
// Chinese Han with Bopomofo, the three combinations UTS #39 recommends
// allowing (restrictiveScriptSets). Digits, punctuation and spaces belong to no
// script and never count.
//
// It is the second question internal/naming's resolve puts to the title of an episode slot's
// byte-first claimant. The first, ScriptTwins, pairs that title with another
// claimant's position by position, and a spelling one rune longer, or one that
// swaps a letter within Latin as well as across scripts, slips past it; a
// title made of two scripts is suspect in a slot on its own account, with no
// pairing needed (#439). A household's title legitimately in two scripts is
// withheld with it when another file claims the same slot — reported, not
// lost, and with the duplicate removed it comes back. titleScriptCollision
// puts the same question to a season number's titled winning folder, on the
// same terms: only when another folder claims the number too (#502).
func MixedScripts(title string) bool {
	var scripts []*unicode.RangeTable
	for _, r := range title {
		if !unicode.IsLetter(r) {
			continue
		}

		script := scriptOf(r)
		if script == nil || slices.Contains(scripts, script) {
			continue
		}
		scripts = append(scripts, script)
	}

	if len(scripts) < 2 {
		return false
	}

	for _, allowed := range restrictiveScriptSets {
		if withinSet(scripts, allowed) {
			return false
		}
	}

	return true
}

// withinSet reports whether every script in scripts is one of allowed, which
// is what makes a title's scripts one of restrictiveScriptSets' combinations
// rather than a mix.
func withinSet(scripts, allowed []*unicode.RangeTable) bool {
	return !slices.ContainsFunc(scripts, func(script *unicode.RangeTable) bool {
		return !slices.Contains(allowed, script)
	})
}

// restrictiveScriptSets are the script combinations UTS #39's Highly
// Restrictive level lets one identifier mix: Latin with the scripts Japanese,
// Chinese and Korean are written in, since each of those languages mixes them
// in ordinary text. A title whose scripts all fall within one of these sets is
// not mixed to MixedScripts, and a letter whose script shares a set with its
// path's dominant script is left drawn by EscapeLookalikePath (see
// mayStandBeside), and a path none of whose scripts shares a set with Latin is
// judged against Latin and written out whole (#533), so a set added here
// relaxes all three. Latin is in every set because an acronym, a name or a format tag in Latin letters is ordinary in
// all three; no set pairs Latin with Cyrillic or Greek, where a single swapped
// letter is the lookalike #439, #502 and #504 are about.
var restrictiveScriptSets = [][]*unicode.RangeTable{
	{unicode.Latin, unicode.Han, unicode.Hiragana, unicode.Katakana},
	{unicode.Latin, unicode.Han, unicode.Bopomofo},
	{unicode.Latin, unicode.Han, unicode.Hangul},
}
