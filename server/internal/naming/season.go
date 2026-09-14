package naming

import "strings"

// seasonWords are the folder words that introduce a season number. The library
// is bilingual, and these are the two words it uses.
//
// The list is deliberately closed. "S01", a bare "01" and "Specials" are all
// shapes a parser could be taught, and each one is a folder it can then
// misread — a directory named "1080p" would become season 1080. A folder this
// package declines is reported rather than dropped, so the household finds out
// and can rename it.
var seasonWords = []string{"season", "staffel"}

// maxSeasonDigits bounds the run of digits after the word. Four is past any
// television series and short enough that no run of digits overflows the
// conversion.
const maxSeasonDigits = 4

// numberSeparators are the characters skipped between the season word and its
// number, so that "Season 4", "Season_04" and "Season.4" all read alike.
const numberSeparators = " \t-–—_."

// parseSeasonFolder reads a season number, and any title beyond it, out of a
// directory name.
//
// The number is authoritative: it is what every file inside the folder is
// attributed to, and nothing in a filename overrides it. Season 0 is accepted —
// the folder says 0 and 0 is a number — but never anchors the numbering chain,
// which ParseSeries is where to see.
//
// The title is whatever the name carried past the digits, tidied the way an
// episode title is: trimmed of separators, the two kept zero-width joiners
// and whitespace of any kind (trimTitle, #387, #391), scrubbed of control
// and bidi-formatting characters, and with its dots and underscores turned
// to spaces the same way an episode title's are, so "Season.04.The.Final.Cases"
// and "Season 04 - The Final Cases" are not spelled differently in one
// library (#392). It is nil when nothing survives that, or nothing that
// renders — a title of nothing but joiners and whitespace is nil too,
// emptied by the trim itself in any interleaving, with visiblyEmpty behind
// it as the backstop (#382) — and the difference is load-bearing beyond
// display: beatsClaim reads a folder with no title of its own as the plain
// form of the season, so it is the one that keeps the number when two
// folders claim it.
//
// ok is false for any name that is not one of the season words followed by
// digits, which is the whole of what this package recognises as a season
// folder.
func parseSeasonFolder(name string) (int, *string, bool) {
	rest, ok := cutSeasonWord(strings.TrimSpace(name))
	if !ok {
		return 0, nil, false
	}

	rest = strings.TrimLeft(rest, numberSeparators)

	digits := leadingDigits(rest)
	if digits == "" {
		return 0, nil, false
	}

	// Padding is stripped before the run is measured, the same way leadingNumber
	// treats an episode number: "Staffel 00012" is season 12, not a folder too
	// long to be a season.
	number, ok := boundedNumber(digits, maxSeasonDigits)
	if !ok {
		return 0, nil, false
	}

	// Stripped before the trim, not after, for the same reason leadingNumber
	// does: a control or bidi character sitting right at either end would
	// otherwise block the trim from reaching a real separator past it — and
	// the two joiners the scrub keeps shielded a separator the same way until
	// the trim's own cutset took them on (trimTitle, #387). Only what follows
	// the number, though — the season word and its digits still have to
	// meet unscrubbed, so anything wedged between them declines the folder
	// rather than making it parse as a season it may not be.
	//
	// Trimmed before normalizeSeparators runs, the same order leadingNumber
	// uses and for the same reason: normalizeSeparators declines to touch a
	// name that already has a space in it, and the separator joining the
	// season's digits to its title is exactly that kind of space until the
	// trim removes it — "Season 04 - The.Final.Cases" would otherwise look
	// already spaced and keep its dots (#392). This used to collapse through
	// strings.Fields on its own before trimming, since no normalizeSeparators
	// followed to do it; normalizeSeparators ends in that same collapse, so
	// the explicit one is dropped rather than kept beside it.
	title := normalizeSeparators(trimTitle(StripControlAndBidi(rest[len(digits):])))
	// A backstop: the trim empties a remainder of nothing but joiners and
	// whitespace on its own, in any interleaving (#387, #391), and the
	// collapse behind it cannot put an invisible rune back. Kept because of
	// what being wrong here costs more than it does for an episode title — a
	// folder titled in something that shows nothing counts as a titled
	// sibling and loses a contested season number through beatsClaim (#382).
	if visiblyEmpty(title) {
		return number, nil, true
	}

	return number, &title, true
}

// cutSeasonWord removes a leading season word, comparing without case so that
// "SEASON 01" and "staffel 01" read the same as the spellings a household
// actually types.
func cutSeasonWord(name string) (string, bool) {
	for _, word := range seasonWords {
		if len(name) >= len(word) && strings.EqualFold(name[:len(word)], word) {
			return name[len(word):], true
		}
	}

	return "", false
}

// leadingDigits returns the run of ASCII digits s begins with, empty when it
// begins with anything else.
//
// ASCII rather than unicode.IsDigit, which also accepts digits from other
// scripts that strconv.Atoi then refuses — a mismatch that turns a folder this
// package claimed to recognise into a conversion failure.
func leadingDigits(s string) string {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}

	return s[:end]
}
