package naming

import (
	"strconv"
	"strings"
)

const (
	// minYear is the earliest year a bracketed number is read as. 1888 is the
	// year of the oldest surviving film, so anything below it is a number that
	// happens to have four digits rather than a release year.
	minYear = 1888
	// maxYear is the latest. It is a fixed bound rather than "this year plus
	// a few", because a pure package has no clock and a parser whose answers
	// change at midnight on New Year's Eve is worse than one that accepts a
	// year too many.
	maxYear = 2999
	// yearDigits is how many digits a bracketed year has. A two-digit year is
	// deliberately not recognised: (82) is as likely to be a disc number.
	yearDigits = 4
	// maxExtensionLength bounds what stripExtension is willing to treat as an
	// extension. It is what keeps a dot inside a title — "Mr. Robot" — from
	// being read as one.
	maxExtensionLength = 5
)

// titleSeparators are the characters trimmed from either end of a title once
// everything else has been taken out of it. They are what is left dangling by
// removing a year or a leading episode number — "01 - " leaves the dash, and
// "Blade Runner ()" leaves nothing but punctuation.
const titleSeparators = " -–—_.:"

// separatorReplacer rewrites the two characters a dotted or underscored name
// uses in place of spaces. It is built once rather than per call: a scan of a
// whole library runs this over every file it finds, and a replacer is the same
// kind of value as a compiled expression.
var separatorReplacer = strings.NewReplacer(".", " ", "_", " ")

// parseTitleAndYear splits a display title and an optional release year out of
// a name a household typed, with any extension already removed.
//
// The title is tidied but never rewritten: separators are normalised, a
// bracketed year is lifted out, and dangling punctuation is trimmed. Nothing is
// removed as a release tag and no word is recased, because both mutilate real
// titles and the library is curated by the people who named it.
//
// The year is nil unless the name carried one in brackets. See extractYear for
// why a bare trailing number is not enough.
func parseTitleAndYear(name string) (string, *int) {
	// Order is load-bearing. extractYear splices a space in where the year was,
	// and a name that already contains a space is exactly what
	// normalizeSeparators declines to rewrite — so normalising second would
	// leave a dotted name dotted.
	title, year := extractYear(normalizeSeparators(name))

	// Collapsing again: a year lifted from between two words leaves the space
	// it was welded with plus the ones that surrounded it, which the trim below
	// only reaches at the ends.
	title = strings.Join(strings.Fields(title), " ")

	return strings.Trim(title, titleSeparators), year
}

// normalizeSeparators turns a dotted or underscored name into a spaced one, and
// collapses the runs of whitespace that leaves behind.
//
// It only acts on a name with no space in it at all. That guard is what keeps
// "Blade.Runner.(1982)" and "Mr. Robot - 01_extended" both intact: the first is
// a name whose separator is the dot, the second is a name that already has
// spaces and whose dots and underscores are punctuation the household meant.
func normalizeSeparators(name string) string {
	if !strings.ContainsAny(name, " \t") && strings.ContainsAny(name, "._") {
		name = separatorReplacer.Replace(name)
	}

	return strings.Join(strings.Fields(name), " ")
}

// extractYear removes a bracketed release year from a name and returns the name
// without it.
//
// Only "(1982)" and "[1982]" count. A bare trailing number is never read as a
// year, and that is the point rather than a limitation: there is a film called
// Blade Runner 2049 and one called 1917, and reading the trailing digits as a
// year corrupts the title of every such film on every scan. Losing an optional
// field on a scene-style name is the cheaper mistake.
//
// The last bracketed year wins, so "2001 (Remaster) (1968)" reports 1968.
//
// A year is only lifted out when something survives it. "(1982).mp4" is a film
// titled "(1982)" with no year rather than a film with no title, which is what
// keeps a titleless result nearly unreachable.
func extractYear(name string) (string, *int) {
	// Right to left, because the last bracketed year wins: the first candidate
	// this finds is the answer.
	for i := len(name) - 1; i >= 0; i-- {
		closing, ok := yearBracket(name[i])
		if !ok {
			continue
		}

		// A fixed-width probe rather than a scan for digits: the closing bracket
		// has to sit exactly yearDigits along, which is the single test that
		// rejects "(19822)", "(1982 Remaster)", "(198)" and "(82)" alike. The
		// >= keeps closeAt in range for the comparison that follows it.
		closeAt := i + 1 + yearDigits
		if closeAt >= len(name) || name[closeAt] != closing {
			continue
		}

		year, err := strconv.Atoi(name[i+1 : closeAt])
		if err != nil || year < minYear || year > maxYear {
			continue
		}

		// The space keeps a year that sat between two words from welding them
		// together; parseTitleAndYear collapses it back out.
		rest := strings.Trim(name[:i]+" "+name[closeAt+1:], titleSeparators)

		// Nothing survived it, so it was not a year after all. Carrying on
		// leftwards rather than giving up is what keeps the rule "the last
		// bracket that still leaves a title".
		if rest == "" {
			continue
		}

		return rest, &year
	}

	return name, nil
}

// yearBracket reports whether c opens a bracket a year may sit in, and returns
// the character that has to close it.
func yearBracket(c byte) (byte, bool) {
	switch c {
	case '(':
		return ')', true
	case '[':
		return ']', true
	default:
		return 0, false
	}
}

// stripExtension removes the final dot-suffix from a base name.
//
// A name that is nothing but an extension is left with nothing, so that ".mp4"
// reports no title rather than being read as a film called "mp4".
//
// A trailing dot-segment is only an extension when it is short and unspaced.
// Without that bound "Mr. Robot" loses its surname, and no parser can tell an
// extension from a title by position alone — a file is not required to have one
// for the caller to have decided it wants the file.
func stripExtension(base string) string {
	dot := strings.LastIndexByte(base, '.')
	switch {
	case dot < 0:
		return base
	case dot == 0:
		return ""
	}

	if suffix := base[dot+1:]; len(suffix) > maxExtensionLength || strings.ContainsAny(suffix, " \t") {
		return base
	}

	return base[:dot]
}
