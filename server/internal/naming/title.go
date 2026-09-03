package naming

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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
// The title is tidied but never rewritten: control and bidi-formatting
// characters are stripped, separators are normalised, a bracketed year is
// lifted out, and dangling punctuation is trimmed. Nothing is removed as a
// release tag and no word is recased, because both mutilate real titles and the
// library is curated by the people who named it.
//
// The year is nil unless the name carried one in brackets. See extractYear for
// why a bare trailing number is not enough.
//
// The title comes back empty for a name that had nothing else in it — nothing
// but separators, or nothing but the characters StripControlAndBidi removes.
// What that means is the caller's to decide: ParseMovie reports the file as
// unmatched, ParseSeries falls back to the folder name.
func parseTitleAndYear(name string) (string, *int) {
	// Stripped before anything else runs, not after: extractYear's bracketed-
	// year probe is a fixed-width scan from the bracket, and a bidi character
	// sitting inside "(1982)" would still be there to throw off which byte it
	// lands on if this waited until after extraction.
	name = StripControlAndBidi(name)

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

// StripControlAndBidi removes C0/C1 control characters and Unicode category
// Cf ("format") characters from s — bidi-formatting characters among them,
// but not only those — except a control character that is also whitespace, a
// tab or a newline, and the two zero-width joiners, all three of which are
// left as they are.
//
// A title comes from a filename a household typed, but the household is not
// the only party with write access to a shared drive: a directional-override
// character reorders how the rest of the string renders wherever it is
// shown, a zero-width character renders as nothing at all while still
// comparing unequal to a title that looks identical without it, and a
// control character has a smaller version of the same nuisance. None of
// these carries any of the title itself, so all are removed rather than
// escaped — unlike a release tag or a recased word, doing so mutilates
// nothing a household meant to type.
//
// Category Cf, not only Bidi_Control, is what is actually removed: the
// bidi-formatting characters (U+061C, U+200E-U+200F, U+202A-U+202E,
// U+2066-U+2069) are themselves a subset of Cf, so checking the wider
// category catches them along with the rest of the same "invisible,
// carries no title content" family — U+200B ZERO WIDTH SPACE, U+2060 WORD
// JOINER, U+FEFF ZERO WIDTH NO-BREAK SPACE / BOM, U+00AD SOFT HYPHEN,
// U+FFF9-U+FFFB and the U+E0000-U+E007F tag block among them (#311).
//
// U+200C ZERO WIDTH NON-JOINER and U+200D ZERO WIDTH JOINER are the one
// carve-out: both are category Cf too, but both are ordinary content in the
// scripts that rely on them — Persian, several Indic scripts — where
// stripping one corrupts a genuine title rather than defending it. Excluded
// by rune value rather than by narrowing the category check, so the
// exclusion reads as what it is: two specific runes this package declines to
// touch, not a second category boundary to keep in sync with the first.
//
// U+2028 LINE SEPARATOR and U+2029 PARAGRAPH SEPARATOR are neither Cf nor
// caught by unicode.IsControl, but need no carve-out of their own: both are
// unicode.IsSpace, so every title-producing path in this package already
// collapses them via normalizeSeparators/strings.Fields, the same as an
// ordinary space.
//
// A tab or newline is left alone rather than dropped or rewritten, for two
// reasons at once. Dropping it would weld the two words either side of it
// together, since normalizeSeparators and strings.Fields already treat it as
// the separator it is — there is nothing left for them to collapse once it is
// gone. And rewriting it to a literal space here, before normalizeSeparators
// runs, would hand normalizeSeparators's own "does this name already have a
// space in it" guard a space that was not in the name a household actually
// wrote, changing whether a dotted name like "01.mp4" past it gets its dots
// read as separators. Leaving it untouched keeps both decisions exactly where
// they already were: whitespace collapses the same way it always did, and
// nothing about a dotted name's separators changes because a control
// character elsewhere in it happened to also be whitespace.
//
// Nothing else is touched. This is a defence against a title that renders as
// something other than what it says, or as nothing at all, rather than a
// general Unicode sanitiser: nothing is case-folded, normalised, or mapped
// away as a confusable.
//
// The result is empty for a name that was nothing but the characters removed,
// which every caller already has an answer for — a name of nothing but
// separators leaves the same thing behind.
//
// Exported because internal/scanner's attribute (reconcile.go) applies it to
// library.UnmatchedFile.Path and .Reason too — the same attacker-influenced
// filename content a title is built from, populated from a different set of
// call sites this package does not own (#310). Every caller inside this
// package keeps using it unqualified.
func StripControlAndBidi(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && unicode.IsSpace(r) {
			return r
		}
		if isKeptJoiner(r) {
			return r
		}
		// Any negative result is strings.Map's "drop this rune"; returning 0
		// instead would splice a NUL — a control character — back in.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}

		return r
	}, s)
}

// isKeptJoiner reports whether r is one of the two zero-width joiners
// StripControlAndBidi and markControlAndBidi both carve out of their
// otherwise-blanket category Cf removal: U+200C ZERO WIDTH NON-JOINER and
// U+200D ZERO WIDTH JOINER, ordinary content in the scripts that use them
// rather than formatting noise. See StripControlAndBidi's own doc for why.
func isKeptJoiner(r rune) bool {
	return r == '\u200C' || r == '\u200D'
}

// markControlAndBidi replaces every C0/C1 control character and Unicode
// category Cf character in s with U+FFFD, rather than removing it — the same
// set StripControlAndBidi drops, including the same U+200C/U+200D carve-out;
// see its own doc for both.
//
// StripControlAndBidi is what every title is built from, and dropping is
// right there: something else in the name always survives to be the title.
// This exists for the one place that is not true — a series folder named in
// nothing else — where the result may not come back empty, so there is
// nothing to drop these into. U+FFFD is not this package inventing text: it
// is the same "this could not be represented" marker Go's own UTF-8 decoding
// already substitutes, and it carries no direction of its own, so nothing
// wrapped around it can be reordered by what used to be there.
func markControlAndBidi(s string) string {
	return strings.Map(func(r rune) rune {
		if isKeptJoiner(r) {
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return utf8.RuneError
		}

		return r
	}, s)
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
//
// Both halves of that bound are measured against the suffix scrubbed by
// StripControlAndBidi, not the raw one: the length test the same way the
// unspaced test is, since no scrub can hide a space that was actually in the
// name — StripControlAndBidi deliberately keeps a control character that is
// also whitespace. So a control or bidi/format character appended right
// after a real extension cannot push it past maxExtensionLength and leak the
// literal extension text into whatever the caller builds from the result.
// #312 fixed this for ParseMovie's path by scrubbing at the call site,
// ahead of this function; #334 moved the same guarantee in here so
// ParseSeries' episode path gets it too, without needing a call-site scrub
// of its own.
//
// That guarantee holds for the category of characters StripControlAndBidi
// removes outright — a dropped rune can only shorten the suffix, never
// lengthen it. It does not extend to a byte sequence that is not valid UTF-8
// at all: strings.Map, which the scrub is built on, substitutes U+FFFD (3
// bytes) for each invalid byte rather than dropping it, so a single invalid
// byte appended right after a real extension can still push the scrubbed
// suffix past maxExtensionLength and leak the extension text, the same
// failure this function exists to close for a format character. Weighed
// against and left as is: the same substitution also rescues a genuinely
// invalid-UTF-8 title tail that used to be misread as an extension outright,
// and correcting one direction without the other needs a decision this fix
// does not make (#334 follow-up).
//
// Only the suffix is scrubbed for this: dot is found on the unscrubbed base,
// and base[:dot] — everything returned on the passing path — is sliced from
// that same unscrubbed base, never from a pre-scrubbed copy. leadingNumber
// relies on that: it reads a leading digit run directly off the raw name its
// caller hands it, deliberately unscrubbed, so a pre-scrubbed prefix here
// would change what it reports for a filename carrying a format character
// between two leading digits.
//
// Nothing this returns has been scrubbed, on either path — this bounds what
// counts as an extension, and does not sanitise a title. Every caller still
// scrubs for itself.
func stripExtension(base string) string {
	dot := strings.LastIndexByte(base, '.')
	switch {
	case dot < 0:
		return base
	case dot == 0:
		return ""
	}

	if suffix := StripControlAndBidi(base[dot+1:]); len(suffix) > maxExtensionLength || strings.ContainsAny(suffix, " \t") {
		return base
	}

	return base[:dot]
}
