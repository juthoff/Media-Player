package naming

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MinYear is the earliest year a bracketed number is read as. 1888 is the
	// year of the oldest surviving film, so anything below it is a number that
	// happens to have four digits rather than a release year. Exported so that
	// internal/media reads a year out of a file's date tag by the same bound a
	// filename's year is read by.
	MinYear = 1888
	// MaxYear is the latest. It is a fixed bound rather than "this year plus
	// a few", because a pure package has no clock and a parser whose answers
	// change at midnight on New Year's Eve is worse than one that accepts a
	// year too many.
	MaxYear = 2999
	// yearDigits is how many digits a bracketed year has. A two-digit year is
	// deliberately not recognised: (82) is as likely to be a disc number.
	yearDigits = 4
	// maxExtensionLength bounds what stripExtension is willing to treat as an
	// extension, in bytes of the scrubbed suffix rather than the raw one. It
	// is what keeps a dot inside an unspaced dotted title — "Blade.Runner"
	// losing "Runner" to it — from being read as one. "Mr. Rob" needs the
	// space test below it to be caught, since " Rob" alone is short enough to
	// pass this bound; "Mr. Robot" is long enough that this bound alone
	// already rejects it, with the space test never needing a say.
	maxExtensionLength = 5
)

// titleSeparators are the characters trimmed from either end of a title once
// everything else has been taken out of it. They are what is left dangling by
// removing a year or a leading episode number — "01 - " leaves the dash, and
// "Blade Runner ()" leaves nothing but punctuation.
//
// Never the whole cutset, though: every title-building site trims through
// trimTitle, which takes these and every rune drawsNothing names off
// together, since a joiner, a no-break space or a Hangul filler at an edge
// would otherwise shield the separators behind it from the trim (#387, #391,
// #420). The ASCII space is listed here all the same, as the one
// whitespace that is a separator in its own right.
const titleSeparators = " -–—_.:"

// trimTitle trims titleSeparators and every rune drawsNothing names — the two
// kept zero-width joiners, every rune unicode.IsSpace reports, the
// default-ignorable runes outside category Cf, and the blank glyphs
// isBlankGlyph names (#451) — from either end of s, and is the one trim every
// title-building site uses.
//
// The default-ignorables are in it for the reason the joiners are, below: a
// Hangul filler between "07 - " and the words shielded the dash exactly as a
// joiner did, and draws nothing of its own (#420). A variation selector is the
// one rune of that set that is content at a title's end — "Herz ❤" plus U+FE0F
// picks the heart's emoji form, a kanji plus U+E0100 picks its glyph — so at
// the right edge it goes only together with the rune it modifies, when that
// rune is a separator or draws nothing itself; at the left edge there is
// nothing in front of it to modify. What that costs is a leading U+115F
// HANGUL CHOSEONG FILLER opening a vowel-only syllable block, a trailing
// U+1160 HANGUL JUNGSEONG FILLER completing an Old Hangul one, and a
// deprecated Khmer inherent vowel at an edge, none of which a media title
// plausibly starts or ends with.
//
// The joiners are in the cutset because StripControlAndBidi keeps them and
// strings.Trim stops at the first rune outside its set: a joiner standing
// between the dangling separators and the words would otherwise shield those
// separators from the trim, so "07 - ‍ - Der Wald" stored a title beginning
// " - " while the same name with a bidi override in the joiner's place — which
// the scrub drops — stored "Der Wald" (#387). A joiner at the edge of a title
// has a neighbour on one side only, joins nothing and renders as nothing, so
// trimming it costs no word; a joiner between two letters is never at an edge
// and is left exactly as StripControlAndBidi kept it.
//
// Whitespace is in it for the same reason, one class over. StripControlAndBidi
// keeps a no-break space — U+00A0 is neither a control nor a format character
// — and keeps the whitespace controls too, and titleSeparators holds only the
// ASCII space among them, so a no-break space at an edge shielded the dash
// behind it exactly as a joiner did: "01 - Der.Tote" with a no-break space
// after the digits stored "- Der.Tote" (#391). That only bit where no
// whitespace collapse ran ahead of the trim, which is titleAfterNumber — the
// one pipeline leadingNumber and the two season-folder parsers build a title
// through, and the one site that collapses after this trim rather than
// before it (#392). The other two sites have a strings.Fields collapse in
// front of them, parseTitleAndYear its own and extractYear its caller's, and
// Fields splits on the same predicate — but the cutset is the right place to
// close it rather than the ordering: what comes off an edge is now exactly
// what visiblyEmpty discounts, plus the dangling punctuation, at every site
// alike. Trimming edge whitespace costs no word either; the interior of a
// title is never touched.
//
// A cutset rather than a neighbourhood test — "a joiner beside a separator" —
// because the two rules give the same answer for a title and only differ on
// a joiner directly at the edge next to a letter, which renders identically
// with and without it. A predicate rather than strings.Trim so that any
// interleaving of the classes (" - ‍ - ", "‍ ‌", "‍-‍", a no-break space
// between two joiners) comes off in one pass. The one thing lost is a
// trailing U+200D used to force a contextual letter form at the very end of
// an Arabic-script title, a typographic device no media title plausibly ends
// with.
func trimTitle(s string) string {
	s = strings.TrimLeftFunc(s, trimsOffTitle)

	// The right edge cannot take a variation selector on the same terms,
	// because the rune it modifies sits in front of it rather than behind:
	// the selector goes only together with that rune, and only when the rune
	// is coming off anyway. The left pass has already taken any selector with
	// nothing in front of it.
	for {
		base := strings.TrimRightFunc(s, isVariationSelector)
		// r is never a selector — base has just shed them all — so a
		// selector only ever leaves together with the rune it modifies.
		r, size := utf8.DecodeLastRuneInString(base)
		// size == 0 only once s is empty: the left pass leaves s opening on a
		// rune neither pass takes, which holds because drawsNothing covers
		// every selector. Every other pass shortens s, so this ends.
		if size == 0 || !trimsOffTitle(r) {
			return s
		}

		s = base[:len(base)-size]
	}
}

// trimsOffTitle reports whether trimTitle takes r off an edge of a title: a
// separator, or a rune that draws nothing. At the right edge a variation
// selector is the exception, taken only with the rune in front of it.
func trimsOffTitle(r rune) bool {
	return strings.ContainsRune(titleSeparators, r) || drawsNothing(r)
}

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
// but separators or whitespace, nothing but the characters StripControlAndBidi
// removes, or nothing but the runes it keeps that still draw nothing: the two
// zero-width joiners, the default-ignorables outside category Cf such as
// the Hangul fillers, and the blank glyphs isBlankGlyph names. The trim below
// takes those off alongside the separators (trimTitle, #387, #391, #420,
// #451), and visiblyEmpty is the backstop for them rather than the thing that
// catches them here (#342). What that means is the caller's to decide:
// ParseMovie reports the file as unmatched, ParseSeries falls back to the
// folder name through seriesTitle.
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
	title = trimTitle(title)

	// A backstop here rather than the test that catches an invisible title.
	// The collapse above runs before the trim, and the trim's cutset is every
	// rune this discounts plus the separators (#387, #391, #420, #451), so a
	// name of nothing but joiners, whitespace, the default-ignorables outside
	// category Cf — a Hangul filler, U+034F, a lone variation selector — or
	// the blank glyphs isBlankGlyph names is "" by here, the whitespace twice
	// over. Kept regardless, because refusing the invisible tile ReasonNoTitle
	// exists to refuse (#342) is this function's own contract, not something
	// to leave resting on either of those staying as it is.
	//
	// nil rather than year, and not only for tidiness. extractYear applies
	// the same test to what a bracketed year leaves behind, so year is
	// already nil whenever this branch is taken — but that is an invariant
	// held in another function, and a caller that took a year beside an
	// empty title (ParseSeries, whose seriesTitle fallback rebuilds the title
	// with the bracketed year still in it) would report the same year twice.
	// Returning nil here keeps that from depending on extractYear staying as
	// it is.
	if visiblyEmpty(title) {
		return "", nil
	}

	return title, year
}

// normalizeSeparators turns a dotted or underscored name into a spaced one, and
// collapses the runs of whitespace that leaves behind.
//
// It only acts on a name with no space in it at all. That guard is what keeps
// "Blade.Runner.(1982)" and "Mr. Robot - 01_extended" both intact: the first is
// a name whose separator is the dot, the second is a name that already has
// spaces and whose dots and underscores are punctuation the household meant.
//
// Deliberately narrower than stripExtension's own "is this spaced" test
// (#339), which asks unicode.IsSpace over the scrubbed suffix rather than
// this literal " \t" pair over the whole name. Widening this guard to match
// would start reading a dotted name's dots as separators wherever it
// happens to carry a bare newline or another control-whitespace character —
// a bigger change than the leak #339 closes, and not the same question:
// this guard decides how a whole name's punctuation reads, not whether one
// trailing dot-segment is an extension. titleAfterNumber reaches the same
// outcome for a name with a control-whitespace character right at its edge —
// for leadingNumber and both season-folder parsers alike, since all three
// title through it — but by trimming the character off before this runs
// (#391), never through this guard asking a wider question than it does.
//
// The guard is also what pins titleAfterNumber's ordering rather than leaving
// it a preference: the separator joining a number to its title is a space
// until the trim takes it off, so an untrimmed remainder arrives here counting
// as already spaced and keeps its dots (#392). A caller that stops trimming
// first, or a guard widened to overlook that space, changes that answer.
func normalizeSeparators(name string) string {
	if !strings.ContainsAny(name, " \t") && strings.ContainsAny(name, "._") {
		name = separatorReplacer.Replace(name)
	}

	return strings.Join(strings.Fields(name), " ")
}

// titleAfterNumber tidies whatever a filename or season-folder name carried
// past its leading number into a title, and is the one pipeline
// leadingNumber, parseSeasonFolder and parseBareSeasonFolder all use to build
// theirs: scrubbed of control and bidi-formatting characters, trimmed of
// separators and of every rune that draws nothing (drawsNothing — the two kept
// zero-width joiners, whitespace of any kind, the default-ignorables outside
// category Cf and the blank glyphs, #451), and with dots and underscores
// normalised to spaces. It
// returns "" for a remainder that renders as nothing, never a string that
// looks empty but is not — trim first, collapse second is why.
//
// Scrubbed before the trim, not after: a control or bidi character sitting
// right at either end would otherwise block the trim from reaching a real
// separator past it, and the two joiners the scrub keeps shielded a
// separator the same way until the trim's own cutset took them on
// (trimTitle, #387). Only rest is scrubbed, though, never what came before
// it — a season word or the leading digits still have to meet the rest of
// the name unscrubbed at each caller's own site, so anything wedged ahead of
// this function's input is that caller's to decline rather than this
// pipeline's to launder.
//
// Trim first, collapse second: normalizeSeparators declines to touch a name
// that already has a space in it, and the separator joining the number to
// its title is exactly that kind of space until the trim removes it —
// "01 - Der.Tote" would otherwise look already spaced and keep its dots
// (#392). No caller collapses through strings.Fields of its own ahead
// of this, so an edge no-break space or whitespace control reaches the trim
// here or nowhere at all — that used to shield the dash behind it, leaving a
// title beginning "- " (trimTitle, #391).
//
// The visiblyEmpty guard is a backstop rather than what does the emptying:
// the trim above empties a remainder of nothing but runes that draw nothing
// on its own, in any interleaving (#387, #391, #420), and the collapse
// behind it cannot put an invisible rune back. Kept regardless, so what comes back is
// always one of two well-defined values — "" or something that renders —
// leaving each caller a single answer to route on rather than two shapes of
// empty (#382). leadingNumber calls this ahead of both refusals that can still
// carry a title, so an episode number refused for being too large or for being
// zero reports the title an accepted one would have; parseSeasonFolder calls it
// only once the name is a season at all, and turns the "" into a nil title,
// which is the distinction beatsClaim reads. parseBareSeasonFolder turns the
// same "" into a refusal instead: a bare number is only a season when a title
// follows it (#613).
func titleAfterNumber(rest string) string {
	// INVARIANT: scrub, trim, collapse, in that order; the doc comment says
	// why (#387, #392).
	scrubbed := StripControlAndBidi(rest)
	trimmed := trimTitle(scrubbed)
	title := normalizeSeparators(trimmed)

	// Kept though the trim above already empties a remainder that renders as
	// nothing: parseSeasonFolder tests title == "" rather than asking
	// visiblyEmpty itself, and relies on this guard to make that the same
	// test (#382).
	if visiblyEmpty(title) {
		return ""
	}

	return title
}

// dropsFromTitle reports whether r is a rune StripControlAndBidi removes
// outright: a control character, unless it is also whitespace, or a category
// Cf character, unless it is one of the two kept joiners (isKeptJoiner) or a
// prepended concatenation mark (isPrependedConcatenationMark, #421) — the
// marks draw a visible sign, so keeping them is what stops two names that
// render differently from scrubbing to the same title or the same lookalike
// key. Factored out of StripControlAndBidi so scrubExtensionBoundary's own
// scrub — StripControlAndBidi's rule plus three more things it drops —
// cannot silently drift from it: before this existed, the two functions each open-coded the
// same three branches, and nothing would have caught a future edit landing in
// only one of them. The two kept joiners stay kept here regardless — this
// function is the title-preserving rule every caller but
// scrubExtensionBoundary needs unchanged; scrubExtensionBoundary drops them
// itself, on top of what this reports, rather than this function ever doing
// so (#338). markControlAndBidi is a third scrub and shares neither this
// function nor its rule: it marks every control and Cf rune and every rune
// drawsNothing names, joiners, spaces and Hangul fillers included, because
// its one caller reaches it only once nothing visible survived, leaving no
// title for the joiner carve-out here to preserve and no words for a space to keep
// apart (#382, #386, #420). That makes it mark a superset of what this drops:
// the marks fall under its blanket Cf test too, but a mark draws, so none is
// ever left in the text that path is handed (#421).
//
// U+FFF9-U+FFFB INTERLINEAR ANNOTATION and the U+13430-U+1343F Egyptian
// hieroglyph format controls are also category Cf outside
// Default_Ignorable_Code_Point, and stay dropped on purpose: neither draws a
// glyph of its own, so keeping them would let two names differ invisibly
// (#311 names U+FFF9-U+FFFB as dropped). The carve-out is the marks' drawing,
// not their absence from the default-ignorable set (#421).
func dropsFromTitle(r rune) bool {
	if unicode.IsControl(r) && unicode.IsSpace(r) {
		return false
	}
	if isKeptJoiner(r) || isPrependedConcatenationMark(r) {
		return false
	}

	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// StripControlAndBidi removes C0/C1 control characters and Unicode category
// Cf ("format") characters from s — bidi-formatting characters among them,
// but not only those — except a control character that is also whitespace, a
// tab or a newline, the two zero-width joiners, and the prepended
// concatenation marks such as U+0600 ARABIC NUMBER SIGN (#421), all of which
// are left as they are.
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
// U+FFF9-U+FFFB and the U+E0000-U+E007F tag block among them (#311). The
// U+13430-U+1343F Egyptian hieroglyph format controls go with them: like
// U+FFF9-U+FFFB they sit outside Default_Ignorable_Code_Point, but neither
// draws a glyph of its own, so keeping either would let two titles differ
// invisibly (#421).
//
// U+200C ZERO WIDTH NON-JOINER and U+200D ZERO WIDTH JOINER are one
// carve-out: both are category Cf too, but both are ordinary content in the
// scripts that rely on them — Persian, several Indic scripts — where
// stripping one corrupts a genuine title rather than defending it. Excluded
// by rune value rather than by narrowing the category check, so the
// exclusion reads as what it is: two specific runes this scrub declines to
// touch, not a second category boundary to keep in sync with the first.
//
// The thirteen prepended concatenation marks — U+0600-U+0605, U+06DD,
// U+070F, U+0890-U+0891, U+08E2, U+110BD, U+110CD — are the other (#421).
// They are category Cf, yet each draws a visible sign spanning the digits
// after it, which is why Unicode leaves them out of
// Default_Ignorable_Code_Point. Dropping one would be the very defect this
// scrub exists to prevent run backwards: "Season ۝12" and "Season 12"
// render differently, and dropping the mark would make them compare alike.
// Excluded by Unicode property (isPrependedConcatenationMark) rather than by
// rune list, so a mark a later Unicode version adds is kept the moment Go's
// tables carry it.
//
// U+2028 LINE SEPARATOR and U+2029 PARAGRAPH SEPARATOR are neither Cf nor
// caught by unicode.IsControl, but need no carve-out of their own: both are
// unicode.IsSpace, so every title-producing path in this package already
// collapses them via normalizeSeparators/strings.Fields, the same as an
// ordinary space. The one path that does not collapse them is not this
// function's: seriesTitle's last resort, behind ParseSeries, is reached only
// once that collapse has left nothing rendering, and marks every space in the
// folder name, these two among them, rather than collapsing them away a
// second time to the same nothing (markControlAndBidi, #386).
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
// Runes are the only thing this touches directly, but a byte that is not
// valid UTF-8 at all is not a rune to leave alone: strings.Map decodes it as
// U+FFFD and hands that to the mapping function like any other rune, and
// U+FFFD is category So, not Cf, so dropsFromTitle keeps it — one invalid
// byte comes out as the three-byte U+FFFD encoding, not as the original byte
// and not dropped. That substitution, not removal, is deliberate for
// anything title-facing: a visible "something illegible was here" mark beats
// a byte silently vanishing, and it keeps a title's genuine, correctly-typed
// U+FFFD indistinguishable from a corrupted one only where that distinction
// truly doesn't matter. scrubExtensionBoundary is the one place it does
// matter, and drops both instead (#336).
//
// Nothing else is touched. This is a defence against a title that renders as
// something other than what it says, or as nothing at all, rather than a
// general Unicode sanitiser: nothing is case-folded, normalised, or mapped
// away as a confusable. renderedName is not an exception, for all that it
// normalises and drops default-ignorable runes this keeps, a variation
// selector among them: it exists only to compare two names claiming one
// season or one episode slot, and no title is built from it.
//
// The result is empty for a name that was nothing but the characters this
// removes outright; it is not empty for a name that was nothing but invalid
// UTF-8, which comes back as a run of U+FFFD instead, nor for one that was
// nothing but the two kept joiners, the default-ignorables outside category
// Cf — a Hangul filler, U+034F, a variation selector — or the blank glyphs
// (#451), which come back exactly as they went in. Nor is it empty for a name
// of nothing but a prepended concatenation mark, but that one needs no
// answer: a mark draws, so it is a real, non-empty title that no trim or
// visiblyEmpty test refuses (#421).
// Each of the other three already has an answer further down. An
// empty result is what a name of nothing but separators leaves behind anyway;
// a run of U+FFFD is treated as a title rather than as empty; and a name of
// nothing but kept runes that draw nothing is each title-building caller's to
// refuse rather than this function's to drop. At a title's two edges that
// refusal is the trim's: every rune drawsNothing names comes off there with
// the dangling separators (trimTitle, #387, #391, #420), so a remainder of
// nothing but such runes is emptied outright whether or not a whitespace
// collapse ran first. visiblyEmpty is the guard at seriesTitle, whose
// folder-name fallback trims nothing at all, and the backstop everywhere else
// (#342, #382).
//
// Exported because two packages outside this one have text of their own to
// put through it. internal/scanner's dedupeFindings (reconcile.go) applies it
// to library.UnmatchedFile.Reason — the same attacker-influenced filename
// content a title is built from, populated from a different set of call sites
// this package does not own (#310). The row's Path takes an escape instead,
// EscapeLookalikePath for a lookalike claimant (#424) or a row that would draw
// like one (#494), and EscapeControlAndBidi for any other: Path is the row's
// key, and dropping a character is exactly what would let two different files
// claim one key (#488). internal/api's
// pairingDeviceName, behind StartPairing and IssuePairing, applies it to a
// pairing device's deviceName, which is not filename content at all: it is
// untrusted display text an approver decides from (#79), and, like
// reconcile.go's use, it takes the strings.Fields collapse the U+2028/tab
// paragraphs above assume a caller takes itself — nothing here does that step
// for it. It then asks VisiblyEmpty of what the collapse left, the
// exported face of the visiblyEmpty backstop the title builders here use, so
// that a name of nothing but the kept runes that draw nothing is refused as
// missing the way a title of nothing but them is refused as none (#369).
// reconcile.go's own Reason is display text too, read off a scan-status
// screen rather than an approval one, and takes the same strings.Fields
// collapse (#371) but not the VisiblyEmpty step, since a report row is never
// refused for an empty reason. Its Path takes neither: EscapeControlAndBidi and
// EscapeLookalikePath both spell out whitespace other than U+0020 (#664), so
// the path is never collapsed and still decodes to the file on disk.
func StripControlAndBidi(s string) string {
	return strings.Map(func(r rune) rune {
		if dropsFromTitle(r) {
			// Any negative result is strings.Map's "drop this rune";
			// returning 0 instead would splice a NUL — a control
			// character — back in.
			return -1
		}

		return r
	}, s)
}

// isKeptJoiner reports whether r is one of the two zero-width joiners this
// package treats specially: U+200C ZERO WIDTH NON-JOINER and U+200D ZERO
// WIDTH JOINER, ordinary content in the scripts that use them rather than
// formatting noise. dropsFromTitle carves them out of its category Cf
// removal, beside the prepended concatenation marks (#421), so a title keeps
// them; unlike the marks they draw nothing, which is why every rule below
// treats them as invisible. scrubExtensionBoundary goes the
// other way and drops them, since its scrub has no title to preserve (#338).
// drawsNothing reads it as one of its four clauses, beside whitespace, the
// default-ignorables outside category Cf (#420) and the blank glyphs (#451),
// and through drawsNothing it serves three more purposes at once.
// markControlAndBidi marks the joiners along with everything else it is
// handed — the rest of Cf, the controls, whitespace of every kind and those
// default-ignorables — because by the time it runs nothing visible is left
// for them to join (#382, #386). visiblyEmpty
// neither keeps, drops nor marks: it asks of a finished title, of what a
// bracketed year would leave behind, and of what each series-side site built,
// whether runes like a joiner are all that is left (#342, #382). trimTitle
// trims: at either edge of a title a joiner has a neighbour on one side only,
// so it joins nothing and comes off with the dangling separators it would
// otherwise shield from the trim (#387) — one between two letters is never at
// an edge and no trim reaches it. renderedName reads it directly and drops
// it, comparing two season-folder names by what they draw rather than keeping
// anything to show (#399). See StripControlAndBidi's own doc for why
// the joiners are kept in the first place.
func isKeptJoiner(r rune) bool {
	return r == '\u200C' || r == '\u200D'
}

// isPrependedConcatenationMark reports whether r has Unicode's
// Prepended_Concatenation_Mark property: U+0600-U+0605, U+06DD, U+070F,
// U+0890-U+0891, U+08E2, U+110BD and U+110CD. Each is category Cf, yet unlike
// the rest of that category each draws a visible sign (U+0600 ARABIC NUMBER
// SIGN, U+06DD ARABIC END OF AYAH) that spans the digits after it, which is
// why Unicode leaves them out of Default_Ignorable_Code_Point. dropsFromTitle
// carves them out of its category Cf removal so a title keeps them, and
// through it renderedName compares them as written: dropping a mark that
// draws would make two names that render differently look alike (#421).
func isPrependedConcatenationMark(r rune) bool {
	return unicode.Is(unicode.Prepended_Concatenation_Mark, r)
}

// visiblyEmpty reports whether s renders as nothing: every rune in it is one
// drawsNothing names — whitespace, one of the two kept joiners, a
// default-ignorable rune outside category Cf, or a blank glyph isBlankGlyph
// names.
//
// It is asked at every site that turns a scrubbed remainder into a title,
// always of text that has already been through StripControlAndBidi and
// whatever tidying that site does: by parseTitleAndYear of the title it has
// finished with, by extractYear of what lifting a bracketed year would leave
// behind, by seriesTitle of what its scrub-and-collapse stage rebuilt, and by
// titleAfterNumber of what followed a season or episode number, on behalf of
// leadingNumber and both season-folder parsers, which share its one call
// rather than each asking their own. Outside this package it is asked once, through
// VisiblyEmpty, by internal/api's pairingDeviceName of a pairing device's
// name after the same strip and collapse (#369). Its narrowness is what makes
// it an exact test at each of them rather than a heuristic. Most of what this
// package knows to be invisible is gone by then: StripControlAndBidi drops the
// control characters and every format character outright but the joiners and
// the prepended concatenation marks — and a mark draws, so it makes a string
// non-empty here like any letter (#421) — and the whitespace collapse and
// the trim take what is left at the edges. So the only things that can still
// be in such a string without showing are the runes StripControlAndBidi keeps
// that draw nothing — the two joiners, the default-ignorables outside
// category Cf (#420) and the blank glyphs (#451) — and the spaces standing
// between them.
//
// How much of that is actually reachable differs by site. Since trimTitle's
// cutset became every rune this predicate discounts, through the drawsNothing
// the two share, plus the separators (#387, #391, #420), a trimmed remainder
// is either "" or has a rune that renders at each end (at the right, perhaps
// with a variation selector modifying it), so at the three sites that trim —
// parseTitleAndYear, extractYear, titleAfterNumber — the call is a backstop
// whether or not a strings.Fields collapse ran ahead of the trim, and
// regardless of which of those two runs first at a given site (#392).
// extractYear was never the exception it was once described as here: its
// only caller hands it a name normalizeSeparators has already collapsed, so
// the remainder it splices carries no whitespace but the ASCII space, which
// the old cutset held. The one site where this is still what catches an
// invisible title is seriesTitle's folder-name fallback, which trims nothing
// at all. Every call stays, because what changed is the callers rather than
// this predicate.
//
// "Knows to be invisible" is Unicode's Default_Ignorable_Code_Point property
// rather than any font's idea of a blank. The part of it outside category Cf
// — the Hangul fillers, U+034F COMBINING GRAPHEME JOINER, a variation
// selector with nothing to select — survives StripControlAndBidi and draws
// nothing of its own, so a title of nothing but those is as empty as one of
// nothing but joiners and is discounted here through drawsNothing (#420).
// Beyond that property the package goes only as far as the symbols isBlankGlyph
// names, whose glyph is empty by design — U+2800 BRAILLE PATTERN BLANK above
// all (#451). Any other rune a font merely happens to draw blank is a glyph as
// far as this package can tell, and a title of nothing but one still goes
// through: the same line StripControlAndBidi draws in refusing to be a general
// Unicode sanitiser.
//
// The joiners are kept as content beside a letter, not as a title on their
// own: a Persian or Indic word carries them between its letters, and losing
// one there corrupts the word, which is why StripControlAndBidi never touches
// them. A name that is nothing but joiners has no letter for them to join,
// and would be indexed under a title that sorts first and renders as an
// unclickable tile, which is the outcome ReasonNoTitle already refuses for a
// name of nothing but separators (#342). trimTitle draws that same line at a
// title's two edges, where a joiner also has nothing on one side to join
// (#387), and nothing at a trimmed edge is out of its reach any more, a
// no-break space (#391) or a Hangul filler (#420) included; what is left for
// this predicate is the remainder nobody trimmed, seriesTitle's, and the
// empty string. What a caller does with a true answer is its own: a film is
// reported, a series folder is marked instead, a season or episode title is
// simply absent (#382).
//
// The empty string is visibly empty too, trivially, which is what lets every
// caller ask this in place of a test for "" rather than beside one.
//
// markControlAndBidi's predicate deliberately covers the union of what this one
// discounts and what StripControlAndBidi drops — a strict superset of it, since
// its blanket Cf test takes the prepended concatenation marks too, which can
// never reach it: a mark draws, so a string holding one fails this test before
// the marking is asked (#421). The first half is shared code
// since #420: both read drawsNothing, so a rune added there as invisible is
// markable the moment it is added. The second half is still held by hand —
// the marking asks for controls and category Cf itself rather than through
// dropsFromTitle, whose carve-outs it must not inherit — so a class
// StripControlAndBidi starts dropping has to be added to the marking too, or a
// series folder made only of it passes this test and comes back from the
// marking still rendering as nothing. A sweep of the whole code space in
// guards_internal_test.go holds both halves and fails the moment either
// drifts (#386).
func visiblyEmpty(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return !drawsNothing(r)
	})
}

// VisiblyEmpty reports whether s renders as nothing. It is visiblyEmpty under
// an exported name and nothing more: the same predicate, over the same
// drawsNothing set, with the same trivially-true answer for the empty string.
//
// Exported because one caller outside this package has display text to ask it
// of that is not a title and never went through ParseMovie or ParseSeries:
// internal/api's pairingDeviceName, which builds a pairing device's name by
// StripControlAndBidi followed by a strings.Fields collapse and then refuses
// the result as missing. A test for "" there caught a name of nothing but the
// characters the strip drops and nothing but whitespace, and let through a
// name of nothing but the runes the strip keeps that draw nothing — a kept
// joiner, a Hangul filler, a braille pattern blank — which was then stored and
// shown as a blank line on the one screen an approver decides from (#369).
// That is the same gap visiblyEmpty closes for a film title (#342), and the
// same answer: a caller that has stripped and collapsed asks this in place of
// a test for "", not beside one, because the empty string is visibly empty
// too.
//
// The unexported spelling stays as the one every caller inside this package
// uses and every comment in it refers to; this is a second name for it, not a
// second implementation, so the two cannot drift. What the caller does with a
// true answer is its own, as it is for every in-package site: the pairing
// route refuses with the same sentence it refuses an empty name with, so the
// contract's promise that a deviceName is required holds for a name that
// renders as nothing as it does for one that arrived as nothing.
func VisiblyEmpty(s string) bool {
	return visiblyEmpty(s)
}

// drawsNothing reports whether r is a rune StripControlAndBidi keeps that
// nevertheless renders as nothing of its own: whitespace, one of the two kept
// joiners, one of the default-ignorable runes outside category Cf that
// ignorableBeyondFormat names — a Hangul filler, a combining grapheme joiner,
// a variation selector (#420) — or a blank glyph isBlankGlyph names (#451).
// The Cf part of the default-ignorable set is not here because
// StripControlAndBidi drops it before any title rule looks. Nor are the Cf
// runes StripControlAndBidi keeps outside that set, the prepended
// concatenation marks: each draws a visible sign, so a title of nothing but
// one renders and is not empty (#421). The fourth clause, isBlankGlyph, takes
// the few ordinary symbols whose glyph is empty by design.
//
// It is the one predicate visiblyEmpty, trimTitle and markControlAndBidi
// share, so what a title counts as invisible, what comes off its edges and
// what a series-folder fallback marks cannot drift apart.
// scrubExtensionBoundary shares it too, through uncountedAtBoundary, so what
// trails an extension at no charge follows the same set (#452).
func drawsNothing(r rune) bool {
	return unicode.IsSpace(r) || isKeptJoiner(r) || ignorableBeyondFormat(r) || isBlankGlyph(r)
}

// isBlankGlyph reports whether r is one of the symbols whose glyph is drawn
// empty on purpose: U+2800 BRAILLE PATTERN BLANK, the braille cell with no
// dots raised, and U+1D159 MUSICAL SYMBOL NULL NOTEHEAD, a notehead with no
// ink. Both are category So, neither default-ignorable nor whitespace, so no
// other clause of drawsNothing reaches them, yet a name of nothing but either
// renders as the same blank tile a Hangul filler does — which is what lists of
// characters for faking an empty name offer them for (#451); for the same
// reason scrubExtensionBoundary charges them nothing after a real extension
// (#452). No stdlib table singles them out, hence the switch. U+16FE4 KHITAN
// SMALL SCRIPT FILLER is left out deliberately: it is a combining mark that a
// shaper draws as a dotted circle when nothing precedes it, and few fonts
// cover the script at all, so on its own it is rarely blank.
func isBlankGlyph(r rune) bool {
	switch r {
	case 0x2800, 0x1D159:
		return true
	default:
		return false
	}
}

// markControlAndBidi replaces every rune in s this package treats as
// invisible with U+FFFD, rather than removing it: every C0/C1 control
// character, every Unicode category Cf character, and every rune drawsNothing
// names. No carve-out anywhere in that: the set StripControlAndBidi drops, plus
// the whitespace controls it leaves alone, plus the two zero-width joiners it
// keeps, plus the ordinary and not-so-ordinary spaces — U+0020, U+00A0,
// U+2028, U+3000 — that no scrub touches and every other site either
// collapses through strings.Fields or trims off an edge (#391), plus the
// default-ignorables outside category Cf — the Hangul fillers, U+034F, a
// variation selector — that StripControlAndBidi keeps as well and the trim
// takes off an edge (#420), plus the blank glyphs isBlankGlyph names, kept and
// trimmed on the same terms (#451). It covers the union of what
// StripControlAndBidi removes and what visiblyEmpty discounts, on purpose —
// and one class more, the prepended concatenation marks StripControlAndBidi
// keeps, which the blanket Cf test takes as well. That excess is unreachable
// rather than a carve-out to add: a mark draws, so a folder holding one never
// passes the caller's visiblyEmpty guard and never reaches here (#421). The
// visiblyEmpty half is shared rather than copied — both read drawsNothing, so
// widening that widens this in the same edit — while the StripControlAndBidi
// half is still spelled out here, and a class that scrub starts dropping has
// to be added
// here too, or a folder made only of the new rune comes back from here still
// rendering as nothing. A sweep of the whole code space in
// guards_internal_test.go is there to catch either half drifting (#386).
//
// StripControlAndBidi is what every title is built from, and dropping is
// right there: something else in the name always survives to be the title.
// This exists for the one place that is not true — a series folder named in
// nothing but the runes above — where the result may not come back empty, so
// there is nothing to drop these into. U+FFFD is not this package inventing
// text: it is the same "this could not be represented" marker Go's own UTF-8
// decoding already substitutes, and it carries no direction of its own, so
// nothing wrapped around it can be reordered by what used to be there. An
// invalid UTF-8 byte in s arrives at U+FFFD the same way, via strings.Map's
// own decoding rather than anything below marking it — so a folder name
// mixing a dropped format character with genuinely invalid bytes cannot be
// told apart from one carrying only the latter, by this function or by its
// caller.
//
// The joiners are marked here where everywhere else they are kept as content
// or trimmed off an edge (#387), and whitespace is marked here where
// everywhere else it is collapsed, or trimmed off an edge with them (#391),
// and the reason is the same for both — when this runs rather than what it
// is: seriesTitle reaches it only once nothing that renders survived the
// scrub-and-collapse fallback before it, so a joiner still in s has no letter
// to join, a space still in s has no words to keep apart, and either on its
// own is exactly the invisible title this fallback exists to avoid. Marking
// the joiner corrupts no word and costs no word (#382); marking the space
// rather than collapsing it is what keeps a folder named in a lone space from
// coming back as that same blank (#386). A Hangul filler, U+034F or a lone
// variation selector still in s is marked on the same terms: kept as content
// beside a letter elsewhere, it has nothing here to sit beside, and left
// standing it is that blank too (#420), and so is a blank glyph isBlankGlyph
// names (#451). On the one path that reaches this, every rune of s meets one
// of the three tests above — that is what the caller's visiblyEmpty guard
// establishes — so what comes back is one U+FFFD
// per rune of the folder, spaces and all. That is a precondition, not a
// property of the function — pointed at text that still renders, it would
// mark the joiners inside a Persian or Indic word, the selector after an
// emoji and the spaces between any two words — which is why it stays
// unexported beside the one caller that meets it, and why it checks nothing
// of s for itself.
func markControlAndBidi(s string) string {
	return strings.Map(func(r rune) rune {
		// Deliberately not dropsFromTitle: that rule keeps the whitespace
		// controls, the two joiners and the other runes drawsNothing names,
		// and this one has to mark them (#382, #386, #420). It keeps the
		// prepended concatenation marks too, which this marks as Cf but
		// never meets: a mark draws, so the caller's guard fails (#421).
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || drawsNothing(r) {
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
// The bracket has to hold exactly four digits and nothing else, and that
// includes a prepended concatenation mark, which StripControlAndBidi keeps
// because it draws: "Film (؀1982)" lifts no year, and the whole bracket,
// mark and all, stays in the title (#421). The mark is a visible part of what
// the household wrote, so reading past it would be guessing at a year the
// name does not plainly state.
//
// A year is only lifted out when something visible survives it. "(1982).mp4"
// is a film titled "(1982)" with no year rather than a film with no title,
// which is what keeps a titleless result nearly unreachable — and a name
// whose only other content is a kept joiner is held to the same rule (#342),
// so a joiner followed by "(1982)" keeps the bracketed year as its title too,
// rather than lifting it out and leaving nothing that renders behind. A
// Hangul filler or another default-ignorable outside category Cf in the
// joiner's place is held to it as well (#420), and so is a blank glyph such
// as U+2800 BRAILLE PATTERN BLANK (#451).
//
// "Survives" is measured after the trim, and that trim reaches through a
// joiner, or any other rune that draws nothing, to the separator behind it
// (trimTitle, #387, #420). "‍-‍ (1982)" used to lift its year, because the
// two joiners shielded the dash from the trim and a dash is visible —
// leaving a film titled with a lone dash. The dash is reached now, nothing
// visible is left, and the bracketed year stays in the title, which is the
// answer "(1982)" on its own already got. The visiblyEmpty test below backs
// that rule up rather than catching a shape of its own; its own comment has
// why (#391).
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
		if err != nil || year < MinYear || year > MaxYear {
			continue
		}

		// The space keeps a year that sat between two words from welding them
		// together; parseTitleAndYear collapses it back out.
		rest := trimTitle(name[:i] + " " + name[closeAt+1:])

		// Nothing visible survived it, so it was not a year after all. Carrying
		// on leftwards rather than giving up is what keeps the rule "the last
		// bracket that still leaves a title". visiblyEmpty rather than a test
		// for "", so that a kept joiner beside the bracket counts for as little
		// as a separator does — which the trim above now makes literally true,
		// taking an edge joiner off with the separators, so a joiner alone
		// before "(1982)" is gone by here rather than caught here (#387). A
		// no-break space in the joiner's place never shielded one either:
		// rest is spliced without a collapse, but parseTitleAndYear
		// normalises before this runs, so only the ASCII space ever
		// reached here — and the trim covers every whitespace rune
		// regardless (#391). A Hangul filler or another default-ignorable
		// outside category Cf in the joiner's place comes off the same way,
		// since the trim's cutset is drawsNothing (#420), and so does a blank
		// glyph such as U+2800 BRAILLE PATTERN BLANK (#451). The bracketed year
		// stays the title exactly as "(1982)" on its own does (#342), and
		// this test is the backstop for that rather than what decides it.
		//
		// Only the title rides on this test. The year half is covered either
		// way — parseTitleAndYear returns a nil year beside a title that
		// renders as nothing, whatever this loop decided — so dropping this
		// would not report a year twice; it would make ParseMovie refuse such
		// a name outright, and leave ParseSeries titling it through
		// seriesTitle's fallback rather than through the parser.
		if visiblyEmpty(rest) {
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

// scrubExtensionBoundary is StripControlAndBidi's rule plus three more things
// it drops. The first is a byte that is not valid UTF-8 at all. strings.Map
// decodes such a byte as U+FFFD and hands that to the mapping function
// exactly as it would a genuinely-encoded U+FFFD already in s — the two are
// indistinguishable once decoded, so this drops both alike, unlike
// StripControlAndBidi, which keeps both alike (U+FFFD is category So, not
// Cf). The second is the two kept joiners, U+200C and U+200D (#338):
// StripControlAndBidi and dropsFromTitle both preserve them deliberately,
// since they are real content in the scripts that rely on them, but a
// boundary test has no title to preserve — it only asks how much of the
// suffix a household actually typed, and a joiner counts toward that no more
// than a dropped control character does. Neither carve-out belongs in
// dropsFromTitle itself, which stays the title-preserving rule every other
// caller needs; both live here because this is not a general-purpose scrub:
// StripControlAndBidi's substitution is the right choice for anything that
// becomes part of a title, since a visible "something illegible was here"
// mark beats a byte silently vanishing, and keeping the joiners is the right
// choice for the same reason. stripExtension's boundary test has the
// opposite need in both cases — it only ever asks "how much did a household
// actually type here", and both an invalid byte and a joiner answer "nothing
// countable" the same way a dropped control character already does.
//
// The third is a trailing run of the runes uncountedAtBoundary names — a
// Hangul filler, U+034F, a variation selector, a blank glyph (#452).
// StripControlAndBidi keeps them, and trimTitle only takes them off an edge
// once the extension has already been judged, so a single U+3164 after "mp4"
// used to push the suffix past maxExtensionLength and leave ".mp4" in the
// title. Unlike the first two, these come off the end only: a filler is also
// typed as a stand-in for a space, and one ahead of letters — "Mr." + U+3164
// + "Rob" — is part of a title, which dropping it anywhere would cut down to
// "Mr". The trim runs after the drops above, so a joiner or an invalid byte
// interleaved with a trailing run does not shield it. Whitespace is never
// trimmed here: stripExtension's space test has to see a space, or a
// suffix like "Mr. Rob" would read as unspaced (#339).
//
// A prepended concatenation mark is not among them: dropsFromTitle keeps it
// and so does this, because it draws a visible sign and is
// therefore something a household typed, charged toward maxExtensionLength
// like any other visible rune (#421).
func scrubExtensionBoundary(s string) string {
	scrubbed := strings.Map(func(r rune) rune {
		// r == utf8.RuneError catches a raw invalid byte on ParseSeries'
		// path and a U+FFFD ParseMovie's own pre-scrub already substituted
		// for one on its — strings.Map cannot tell those apart by the time
		// this runs, and #336's fix depends on it not needing to: narrowing
		// this to only genuinely invalid bytes would silently stop fixing
		// ParseMovie while every test for it still passed.
		// isKeptJoiner is not redundant with dropsFromTitle below: that
		// one returns false for U+200C/U+200D by design, so this is what
		// re-adds them here (#338).
		if r == utf8.RuneError || isKeptJoiner(r) || dropsFromTitle(r) {
			return -1
		}

		return r
	}, s)

	// INVARIANT: trailing only, and after the drops above; folding this into
	// the map would cut "Mr." + U+3164 + "Rob" down to "Mr" (#452).
	return strings.TrimRightFunc(scrubbed, uncountedAtBoundary)
}

// uncountedAtBoundary reports whether r is a rune drawsNothing names that is
// not whitespace — a kept joiner, a default-ignorable outside Cf that
// ignorableBeyondFormat names, or a blank glyph isBlankGlyph names — and so
// costs nothing when it trails an extension (#452). Asking drawsNothing,
// rather than listing its clauses, keeps the boundary in step with what a
// title counts as invisible. The whitespace clause is held back because
// stripExtension's space test has to see a space, or a no-break space after
// "mp4" would read as unspaced (#339). The joiners are already gone by the
// time scrubExtensionBoundary trims, so including them here is harmless. A
// variation selector is discounted here even though trimTitle keeps one with
// the rune before it: after "mp4" it only restyles the "4", and nobody names a
// file for the emoji form of a digit.
func uncountedAtBoundary(r rune) bool {
	return drawsNothing(r) && !unicode.IsSpace(r)
}

// stripExtension removes the final dot-suffix from a base name.
//
// A name that is nothing but an extension is left with nothing, so that
// ".mp4" reports no title rather than being read as a film called "mp4" —
// dot == 0 is checked ahead of everything below, so this floor holds
// regardless of what the rest of the name scrubs down to.
//
// Past that, a trailing dot-segment counts as an extension only once it is
// scrubbed by scrubExtensionBoundary (#336): short (at most
// maxExtensionLength bytes), unspaced, and non-empty. All three are measured
// on the scrub, not on the raw suffix, for the same reason the space test
// has to be — no scrub can hide a space that was actually in the name, since
// StripControlAndBidi's rule (which scrubExtensionBoundary shares via
// dropsFromTitle) deliberately keeps a control character that is also
// whitespace. "Unspaced" is asked with unicode.IsSpace over the scrub, not a
// literal " \t" pair (#339): dropsFromTitle keeps every control character
// that is also whitespace, not only tab, so a suffix carrying a bare
// newline or carriage return — "Mr.\nRob" — has to be recognised as spaced
// the same way "Mr. Rob" already was, or it reads as an unspaced dotted
// extension no household ever typed. normalizeSeparators asks the same
// question about the whole name, deliberately narrower ("Mr.\nRob" spells
// unspaced there): widening that guard to match would start reading a
// dotted name's dots as separators wherever it carries a bare newline,
// which is not this fix's problem to solve. Without the length bound, no
// parser could tell an unspaced dotted extension from an unspaced dotted
// title by position alone — "Blade.Runner" would lose "Runner" to it. Without
// the non-empty requirement, a suffix that evaporates entirely under
// scrubbing — dropped control characters, dropped invalid bytes, runes that
// draw nothing, or any mix of them — would count as "an extension of
// nothing" and take the dot down with it; every caller trims titleSeparators
// from its result regardless, so in practice the requirement only changes
// what happens to that dot, never to a character a household actually typed.
//
// The length bound is what #312 and #334 close a leak against: a control or
// bidi/format character that StripControlAndBidi drops outright cannot push
// a real extension's scrub past maxExtensionLength and leak the literal
// extension text into whatever the caller builds from the result — #312 for
// ParseMovie's path, by scrubbing at the call site ahead of this function;
// #334 moved the same guarantee in here so ParseSeries' episode path gets it
// without a call-site scrub of its own. A prepended concatenation mark is not
// such a character: StripControlAndBidi keeps it because it draws, so a mark
// beside the dot is charged toward the bound like any visible rune and can
// push a real extension past it (#421) — a cost with no reachable caller,
// since the scanner admits only a clean configured extension, as below. #336
// closes the same leak for a single invalid UTF-8 byte, left behind by
// exactly the kind of legacy, non-UTF-8-aware SMB client that would produce
// one: scrubExtensionBoundary charges it nothing, the same as a dropped
// control character, rather than the three bytes StripControlAndBidi's own
// U+FFFD substitution would have charged it. That charge is independent per
// byte and position-independent within the suffix — every invalid byte in it
// is dropped, not just a trailing one — and it applies identically whether
// the byte reaches this function raw (ParseSeries' path, which hands
// stripExtension the unscrubbed filename) or already substituted into a
// literal U+FFFD by a caller's own pre-scrub (ParseMovie's path, through the
// StripControlAndBidi call it wraps around stripExtension's argument) —
// scrubExtensionBoundary cannot tell those two origins apart, which is what
// makes the fix reach both call sites without either needing its own case.
// The same non-distinction applies to a filename that carries a validly-
// encoded U+FFFD of its own, with no corruption anywhere in it: it is charged
// nothing too, for the same reason a marked-and-later-re-scrubbed name would
// be — see markControlAndBidi's own doc.
//
// One thing #336 does not close, on purpose: a dot-segment that mixes a few
// ordinary bytes with an invalid one — "Fu\xdf", a German title's final
// syllable in Latin-1 with its ß corrupted, versus "mp3\xdf", a three-letter
// extension with the same corruption — scrubs to the same short, non-empty,
// unspaced shape of remainder either way, and nothing about the bytes says
// which reading is right. Resolving that would need an extension allow-list
// this package deliberately doesn't have, since no parser here tells an
// extension from a title by position or content alone. What #336 actually
// reopened — a real extension immediately followed by corruption, with
// nothing ambiguous about the extension itself — is what this fix closes; the
// allow-list case was never open to begin with.
//
// A related leak #336 left open — the two kept joiners, U+200C and U+200D,
// appended right after a real extension — is closed separately by
// scrubExtensionBoundary's own extra carve-out (#338), rather than by
// anything here. Those two runes are real content in the scripts that rely
// on them, so StripControlAndBidi and dropsFromTitle both still keep them for
// every other caller — only the boundary test drops them, and only for the
// purpose of measuring how much of the suffix a household actually typed.
//
// That carve-out has the same inverse-direction cost #336's own fix accepts:
// charging a joiner nothing widens what counts as an extension, not just for
// corruption but for genuine script content too. A dot-segment that is a
// short, real word in a script that relies on the joiners — two Persian
// letters plus a U+200C between them, say — can scrub down to something
// short enough to pass as an extension where it previously didn't, the same
// way "mp3\xdf" and "Fu\xdf" already can't be told apart above. Accepted for
// the same reason: internal/scanner's own extension allow-list means neither
// case ever reaches this function through the scanner's own walk, so this is
// a second-layer trade a caller outside that walk would need to weigh, not a
// live one today.
//
// #452 extends the boundary to the other non-whitespace runes drawsNothing
// names, but only as a trailing run, so it does not widen what counts as an
// extension the way the joiner carve-out does: a Hangul filler standing in
// for the space after a dot — "Mr." + U+3164 + "Rob" — is still charged,
// and the segment stays title text.
//
// The raw suffix carries no length bound of its own, only the scrubbed one
// checked above (#340): a run of characters scrubExtensionBoundary drops at
// zero cost, ahead of a short real extension, still scrubs down to something
// within maxExtensionLength no matter how long the raw segment actually is.
// The cost of that is a mis-titled file, not unbounded work — strings.Map is
// one linear pass regardless of how long the run is — so this is a parsing
// limit, not a resource one. Left unbounded rather than given an arbitrary
// cap, because there is no reachable caller to defend against and no
// principled number to pick one with: internal/scanner's own extension
// allow-list (Scanner.indexes, walk.go) admits only a filename whose final
// dot-segment already is a configured, clean extension — config.Validate
// currently limits that to "mp4"/"m4v" — before naming.ParseMovie/ParseSeries
// ever see it. filepath.Ext and this function's own dot-finding locate the
// same trailing dot, so the raw suffix a caller reached through the scanner's
// walk is never longer or dirtier than the gated extension itself — exactly
// it on ParseSeries' unscrubbed path, or a subsequence of it on ParseMovie's,
// where StripControlAndBidi's own pre-scrub can only have shortened it
// first. Either way, a zero-cost run long enough to matter would have to sit
// before that dot, where it is title text this function never looks at. The
// gap would only be live if this package were ever called directly on input
// from somewhere other than that walk — a boundary this package doesn't have
// and shouldn't grow speculatively.
//
// Only the suffix is scrubbed for this: dot is found on the base as this
// function received it, and base[:dot] — everything returned on the passing
// path — is sliced from that same base, never from a further-scrubbed copy.
// leadingNumber relies on that on ParseSeries' path: it reads a leading digit
// run directly off the raw name its caller hands it, deliberately unscrubbed,
// so a pre-scrubbed prefix here would change what it reports for a filename
// carrying a format character between two leading digits.
//
// Nothing this returns has been scrubbed beyond what it already carried in —
// this bounds what counts as an extension, and does not sanitise a title.
// Every caller still scrubs for itself.
func stripExtension(base string) string {
	dot := strings.LastIndexByte(base, '.')
	switch {
	case dot < 0:
		return base
	case dot == 0:
		// Ahead of the scrub deliberately: a name with nothing before the
		// dot has no title to save, whatever its suffix scrubs down to —
		// the non-empty rescue below never gets a say (#336).
		return ""
	}

	suffix := scrubExtensionBoundary(base[dot+1:])
	// unicode.IsSpace, not a literal " \t" pair: dropsFromTitle keeps every
	// whitespace control character, not only tab, so a newline or another
	// one here has to read as spaced too, or it defeats this test the same
	// way a bare tab used to (#339). normalizeSeparators asks the narrower
	// question deliberately — see its own doc.
	if suffix == "" || len(suffix) > maxExtensionLength || strings.ContainsFunc(suffix, unicode.IsSpace) {
		return base
	}

	return base[:dot]
}
