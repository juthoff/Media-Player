package naming

import (
	"strings"
	"unicode"
)

// seasonWords are the folder words that introduce a season number. The library
// is bilingual, and these are the two words it uses.
//
// The list is deliberately closed. "S01", a bare "01" and "Specials" are all
// shapes a parser could be taught, and each one is a folder it can then
// misread — a directory named "1080p" would become season 1080. A folder this
// package declines is reported rather than dropped, so the household finds out
// and can rename it.
//
// The one shape added since is the bare number with a title, "04 - The Final
// Case", and only behind a per-library opt-in (#613, ADR 0020). It is not a
// third word: it is parseBareSeasonFolder's own grammar, narrowed so that
// "1080p", a year and a lone "01" still fall outside it, and groupBySeason
// refuses it outright in any series that also uses a word from this list.
//
// Both entries are lowercase ASCII, and a third would have to be: cutSeasonWord
// matches by slicing the folder name to a word's byte length, which stays exact
// only while case-folding a word cannot change how many bytes it occupies.
var seasonWords = []string{"season", "staffel"}

// maxSeasonDigits bounds the run of digits after the word. Four is past any
// television series and short enough that no run of digits overflows the
// conversion.
const maxSeasonDigits = 4

// maxBareSeasonDigits bounds the digits of a bare-number season folder, counted
// as written rather than once padding is discounted. Two is every season a
// series realistically has while keeping out the four-digit years and
// resolutions a bare number is otherwise indistinguishable from; see
// parseBareSeasonFolder.
const maxBareSeasonDigits = 2

// numberSeparators are the characters skipped between the season word and its
// number, so that "Season 4", "Season_04" and "Season.4" all read alike.
//
// Never the whole rule: isNumberSeparator widens it to every rune
// unicode.IsSpace reports. The space and the tab stay listed here regardless,
// as the two whitespace runes that are separators in their own right.
const numberSeparators = " \t-–—_."

// isNumberSeparator reports whether r may stand between a season word and its
// digits: anything in numberSeparators, or any rune unicode.IsSpace reports.
//
// Whitespace is in it for the same reason trimTitle takes it at a title's edge
// (#391): a no-break space between the word and its digits would otherwise
// shield an ASCII separator behind it, or stand there on its own, and leave
// cutLeadingDigits nothing to read — dropping the folder as a season entirely
// rather than merely mis-trimming it (#395).
//
// Unlike trimTitle's cutset it has no textsafe.IsKeptJoiner clause, nor textsafe.DrawsNothing's
// default-ignorables or blank glyphs (#451), and that is the point rather than
// drift: a zero-width joiner or a U+2800 BRAILLE PATTERN BLANK between the
// word and its digits is not skipped, so parseSeasonFolder declines the folder
// instead of reading it as a season it may not be.
func isNumberSeparator(r rune) bool {
	return strings.ContainsRune(numberSeparators, r) || unicode.IsSpace(r)
}

// parseSeasonFolder reads a season number, and any title beyond it, out of a
// directory name.
//
// The number is authoritative over the path: it is what every file inside the
// folder is attributed to, and nothing in a filename overrides it — only a
// file's own embedded season tag does, for that file (Embedded). Season 0 is
// accepted — the folder says 0 and 0 is a number — but never anchors the
// numbering chain, which ParseSeries is where to see.
//
// The title is whatever the name carried past the digits, tidied by
// titleAfterNumber — see its own doc for the pipeline and its ordering. It is
// nil rather than "" when titleAfterNumber reports nothing survived, and the
// difference is load-bearing beyond display: beatsClaim reads a folder with
// no title of its own as the plain form of the season, so it is the one that
// keeps the number when two folders claim it.
//
// ok is false for any name that is not one of the season words followed by
// digits, and for one whose digits run past maxSeasonDigits significant ones
// once padding is discounted — "Staffel 00012" is season 12, "Season 12345" is
// not a season folder at all. This is the word form only: a bare-number folder
// is declined here even under the opt-in, and it is seasonFolderOf that asks
// parseBareSeasonFolder after this declines (#613). A false ok comes back with
// 0 and a nil title, so there is no partial answer to mistake for a season
// nobody claimed.
//
// What may stand between the word and the digits is any run of runes
// isNumberSeparator accepts — anything in numberSeparators, whitespace of any
// kind, any mixture of the two — or nothing at all (#395), and nothing else: a
// zero-width joiner wedged in there is not skipped the way a title's edge would
// skip it, so the folder is declined rather than read as a season it may not
// be; isNumberSeparator's doc carries the why. The name's own outer whitespace
// is trimmed before the word is looked for, but the word must start what is
// left; a name that carries it anywhere further in is a folder that mentions a
// season rather than one that declares itself to be one.
func parseSeasonFolder(name string) (int, *string, bool) {
	rest, ok := cutSeasonWord(strings.TrimSpace(name))
	if !ok {
		return 0, nil, false
	}

	rest = strings.TrimLeftFunc(rest, isNumberSeparator)

	digits, afterDigits := cutLeadingDigits(rest)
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

	// == "" rather than textsafe.VisiblyEmpty, and not an oversight beside
	// titleAfterNumber's own use of it: titleAfterNumber already returns ""
	// for a remainder that renders as nothing, so the two tests are the same
	// test here.
	title := titleAfterNumber(afterDigits)
	if title == "" {
		return number, nil, true
	}

	return number, &title, true
}

// IsSeasonFolder reports whether name reads as a word-form season folder,
// "Season 01" or "Staffel 2 - Rückkehr": exactly the names parseSeasonFolder
// accepts. The bare form, "04 - The Final Case", is not one, opted into or
// not.
//
// It is for a caller that holds a folder ParseSeries gave no season and must
// know whether the name still declares one (the scanner's
// seasonPosterFolders): a folder that says it is season 1 is not the folder
// of the season 2 its files' tags place them in.
func IsSeasonFolder(name string) bool {
	_, _, ok := parseSeasonFolder(name)
	return ok
}

// parseBareSeasonFolder reads a season number and title out of a directory
// name that has no season word in front of its digits — "04 - The Final Case"
// — the second shape a season folder may take, and only for a caller that
// opted into it (Override.BareSeasonFolders, #613).
//
// The shape is narrower than the word form on every axis, because without the
// word nothing but the shape says the folder is a season. The digits are
// counted as written, padding included, and capped at maxBareSeasonDigits, so
// "004 - X" is refused where "Staffel 004" is not, and a year or a resolution
// never fits. At least one isNumberSeparator rune must follow them, so "1080p"
// and "4K" are refused for running straight into letters. And a title must
// survive titleAfterNumber, so a lone "04" — as often a disc or a part as a
// season — is refused too; an untitled season is what the word form is for.
//
// The title is never nil on success, which beatsClaim relies on only in that a
// bare folder never outranks a plain word-form one; the per-series rule in
// groupBySeason keeps the two from meeting at all.
func parseBareSeasonFolder(name string) (int, *string, bool) {
	digits, rest := cutLeadingDigits(strings.TrimSpace(name))
	if digits == "" || len(digits) > maxBareSeasonDigits {
		return 0, nil, false
	}

	// A separator is required rather than merely skipped: it is what tells
	// "4 K" apart from "4K".
	if strings.TrimLeftFunc(rest, isNumberSeparator) == rest {
		return 0, nil, false
	}

	title := titleAfterNumber(rest)
	if title == "" {
		return 0, nil, false
	}

	// Never refuses past the as-written cap above, the stricter of the two
	// (ADR 0020 guard 1); it is kept for the conversion the word form shares.
	number, ok := boundedNumber(digits, maxBareSeasonDigits)
	if !ok {
		return 0, nil, false
	}

	return number, &title, true
}

// cutSeasonWord removes a leading season word, comparing without case so that
// "SEASON 01" and "staffel 01" read the same as the spellings a household
// actually types. What comes back is everything past the word, for the caller
// to find a number in; it is empty rather than the name as given when ok is
// false, so the remainder is only meaningful beside a true.
//
// The word has to start the name. The caller trims the folder name's outer
// whitespace first, and nothing may stand in front of the word past that — a
// name mentioning a season word further in is a folder describing a season
// rather than one declaring itself to be one.
//
// The match slices name to the word's byte length, which is exact only while
// seasonWords stays ASCII; see its doc.
func cutSeasonWord(name string) (string, bool) {
	for _, word := range seasonWords {
		if len(name) >= len(word) && strings.EqualFold(name[:len(word)], word) {
			return name[len(word):], true
		}
	}

	return "", false
}

// cutLeadingDigits splits s into the run of ASCII digits it begins with and
// everything past that run, the way cutSeasonWord splits off a season word.
// digits is empty when s begins with anything else, and rest is then s
// unchanged, the way strings.CutPrefix hands back its input. That differs from
// cutSeasonWord's "", though no caller — leadingNumber, parseSeasonFolder or
// parseBareSeasonFolder — reads rest on that path.
//
// Both halves come out of one scan of one string, so the remainder can only
// start where the digits stopped — never off some other string sliced by
// len(digits) (#403).
//
// ASCII rather than unicode.IsDigit, which also accepts digits from other
// scripts that strconv.Atoi then refuses — a mismatch that turns a name this
// package claimed to recognise into a conversion failure.
func cutLeadingDigits(s string) (digits, rest string) {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}

	return s[:end], s[end:]
}
