package textsafe

import (
	"strings"
	"unicode"
)

// DropsFromTitle reports whether r is a rune StripControlAndBidi removes
// outright: a control character, unless it is also whitespace, or a category
// Cf character, unless it is one of the two kept joiners (IsKeptJoiner) or a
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
// DrawsNothing names, joiners, spaces and Hangul fillers included, because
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
func DropsFromTitle(r rune) bool {
	if unicode.IsControl(r) && unicode.IsSpace(r) {
		return false
	}
	if IsKeptJoiner(r) || isPrependedConcatenationMark(r) {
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
// unicode.IsSpace, so every title-producing path in internal/naming already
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
// U+FFFD is category So, not Cf, so DropsFromTitle keeps it — one invalid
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
// away as a confusable. RenderedName is not an exception, for all that it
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
// VisiblyEmpty test refuses (#421).
// Each of the other three already has an answer further down. An
// empty result is what a name of nothing but separators leaves behind anyway;
// a run of U+FFFD is treated as a title rather than as empty; and a name of
// nothing but kept runes that draw nothing is each title-building caller's to
// refuse rather than this function's to drop. At a title's two edges that
// refusal is the trim's: every rune DrawsNothing names comes off there with
// the dangling separators (trimTitle, #387, #391, #420), so a remainder of
// nothing but such runes is emptied outright whether or not a whitespace
// collapse ran first. VisiblyEmpty is the guard at seriesTitle, whose
// folder-name fallback trims nothing at all, and the backstop everywhere else
// (#342, #382).
//
// Packages besides internal/naming, whose title rules the paragraphs above
// describe, have text of their own to put through it. internal/scanner's
// dedupeFindings (reconcile.go) applies it, through SingleLine,
// to library.UnmatchedFile.Reason — the same attacker-influenced filename
// content a title is built from, populated from a different set of call sites
// internal/naming does not own (#310). The row's Path takes an escape instead,
// EscapeLookalikePath for a lookalike claimant (#424) or a row that would draw
// like one (#494), and EscapeControlAndBidi for any other: Path is the row's
// key, and dropping a character is exactly what would let two different files
// claim one key (#488). internal/api's
// pairingDeviceName, behind StartPairing and IssuePairing, applies it to a
// pairing device's deviceName, which is not filename content at all: it is
// untrusted display text an approver decides from (#79), and, like
// reconcile.go's use, it takes the strings.Fields collapse the U+2028/tab
// paragraphs above assume a caller takes itself — this function does not do
// that step; SingleLine is the two together. It then asks VisiblyEmpty of what the collapse left, the
// backstop internal/naming's title builders use, so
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
		if DropsFromTitle(r) {
			// Any negative result is strings.Map's "drop this rune";
			// returning 0 instead would splice a NUL — a control
			// character — back in.
			return -1
		}

		return r
	}, s)
}

// SingleLine returns s as one line of display text: what StripControlAndBidi
// leaves of it, with every run of whitespace — a tab, a newline, a no-break
// space and U+2028 among it, anything unicode.IsSpace reports — collapsed to
// one U+0020 and none left at either end. It is the strip followed by the
// strings.Fields collapse that StripControlAndBidi's doc leaves to its caller,
// under one name so the callers that want both cannot take them in a different
// order or forget the second: internal/api's pairingDeviceName for a pairing
// device's name, internal/scanner's dedupeFindings for an unmatched row's
// Reason, and internal/naming's seriesTitle for a series folder's name.
//
// The result is empty for text of nothing but whitespace and what the strip
// drops. It is not empty for text of nothing but the runes the strip keeps
// that draw nothing and are not whitespace — a kept joiner, a Hangul filler —
// so a caller that must refuse a blank asks VisiblyEmpty of the result rather
// than comparing it with "".
func SingleLine(s string) string {
	return strings.Join(strings.Fields(StripControlAndBidi(s)), " ")
}

// IsKeptJoiner reports whether r is one of the two zero-width joiners this
// package treats specially: U+200C ZERO WIDTH NON-JOINER and U+200D ZERO
// WIDTH JOINER, ordinary content in the scripts that use them rather than
// formatting noise. DropsFromTitle carves them out of its category Cf
// removal, beside the prepended concatenation marks (#421), so a title keeps
// them; unlike the marks they draw nothing, which is why every rule below
// treats them as invisible. scrubExtensionBoundary goes the
// other way and drops them, since its scrub has no title to preserve (#338).
// DrawsNothing reads it as one of its four clauses, beside whitespace, the
// default-ignorables outside category Cf (#420) and the blank glyphs (#451),
// and through DrawsNothing it serves three more purposes at once.
// markControlAndBidi marks the joiners along with everything else it is
// handed — the rest of Cf, the controls, whitespace of every kind and those
// default-ignorables — because by the time it runs nothing visible is left
// for them to join (#382, #386). VisiblyEmpty
// neither keeps, drops nor marks: it asks of a finished title, of what a
// bracketed year would leave behind, and of what each series-side site built,
// whether runes like a joiner are all that is left (#342, #382). trimTitle
// trims: at either edge of a title a joiner has a neighbour on one side only,
// so it joins nothing and comes off with the dangling separators it would
// otherwise shield from the trim (#387) — one between two letters is never at
// an edge and no trim reaches it. RenderedName reads it directly and drops
// it, comparing two season-folder names by what they draw rather than keeping
// anything to show (#399). See StripControlAndBidi's own doc for why
// the joiners are kept in the first place.
func IsKeptJoiner(r rune) bool {
	return r == '\u200C' || r == '\u200D'
}

// isPrependedConcatenationMark reports whether r has Unicode's
// Prepended_Concatenation_Mark property: U+0600-U+0605, U+06DD, U+070F,
// U+0890-U+0891, U+08E2, U+110BD and U+110CD. Each is category Cf, yet unlike
// the rest of that category each draws a visible sign (U+0600 ARABIC NUMBER
// SIGN, U+06DD ARABIC END OF AYAH) that spans the digits after it, which is
// why Unicode leaves them out of Default_Ignorable_Code_Point. DropsFromTitle
// carves them out of its category Cf removal so a title keeps them, and
// through it RenderedName compares them as written: dropping a mark that
// draws would make two names that render differently look alike (#421).
func isPrependedConcatenationMark(r rune) bool {
	return unicode.Is(unicode.Prepended_Concatenation_Mark, r)
}

// VisiblyEmpty reports whether s renders as nothing: every rune in it is one
// DrawsNothing names — whitespace, one of the two kept joiners, a
// default-ignorable rune outside category Cf, or a blank glyph isBlankGlyph
// names.
//
// It is asked at every site in internal/naming that turns a scrubbed remainder
// into a title, always of text that has already been through
// StripControlAndBidi and whatever tidying that site does: by
// parseTitleAndYear of the title it has finished with, by extractYear of what
// lifting a bracketed year would leave behind, by seriesTitle of what its
// scrub-and-collapse stage rebuilt, and by titleAfterNumber of what followed a
// season or episode number, on behalf of leadingNumber and both season-folder
// parsers, which share its one call rather than each asking their own. Outside
// internal/naming it is asked by internal/api's pairingDeviceName of a pairing
// device's name after the same strip and collapse (#369), and by
// internal/scanner's resolveTagged of an embedded description before it
// outranks a sidecar. Its narrowness is what makes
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
// cutset became every rune this predicate discounts, through the DrawsNothing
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
// nothing but joiners and is discounted here through DrawsNothing (#420).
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
// unclickable tile, which is the outcome internal/naming's ReasonNoTitle already refuses for a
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
// since #420: both read DrawsNothing, so a rune added there as invisible is
// markable the moment it is added. The second half is still held by hand —
// the marking asks for controls and category Cf itself rather than through
// DropsFromTitle, whose carve-outs it must not inherit — so a class
// StripControlAndBidi starts dropping has to be added to the marking too, or a
// series folder made only of it passes this test and comes back from the
// marking still rendering as nothing. A sweep of the whole code space in
// internal/naming's guards_internal_test.go holds both halves and fails the moment either
// drifts (#386).
//
// One caller has display text to ask it of that is not a title and never went
// through internal/naming's ParseMovie or ParseSeries: internal/api's
// pairingDeviceName, which builds a pairing device's name with SingleLine —
// StripControlAndBidi followed by a strings.Fields collapse — and then refuses
// the result as missing. A test for "" there caught a name of nothing but the
// characters the strip drops and nothing but whitespace, and let through a
// name of nothing but the runes the strip keeps that draw nothing — a kept
// joiner, a Hangul filler, a braille pattern blank — which was then stored and
// shown as a blank line on the one screen an approver decides from (#369).
// That is the same gap this predicate closes for a film title (#342), and the
// same answer: a caller that has stripped and collapsed asks this in place of
// a test for "", not beside one, because the empty string is visibly empty
// too. What the caller does with a true answer is its own, as it is for every
// title-building site: the pairing route refuses with the same sentence it
// refuses an empty name with, so the contract's promise that a deviceName is
// required holds for a name that renders as nothing as it does for one that
// arrived as nothing.
func VisiblyEmpty(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return !DrawsNothing(r)
	})
}

// DrawsNothing reports whether r is a rune StripControlAndBidi keeps that
// nevertheless renders as nothing of its own: whitespace, one of the two kept
// joiners, one of the default-ignorable runes outside category Cf that
// IgnorableBeyondFormat names — a Hangul filler, a combining grapheme joiner,
// a variation selector (#420) — or a blank glyph isBlankGlyph names (#451).
// The Cf part of the default-ignorable set is not here because
// StripControlAndBidi drops it before any title rule looks. Nor are the Cf
// runes StripControlAndBidi keeps outside that set, the prepended
// concatenation marks: each draws a visible sign, so a title of nothing but
// one renders and is not empty (#421). The fourth clause, isBlankGlyph, takes
// the few ordinary symbols whose glyph is empty by design.
//
// It is the one predicate VisiblyEmpty and internal/naming's trimTitle and
// markControlAndBidi share, so what a title counts as invisible, what comes
// off its edges and what a series-folder fallback marks cannot drift apart.
// internal/naming's scrubExtensionBoundary shares it too, through uncountedAtBoundary, so what
// trails an extension at no charge follows the same set (#452).
func DrawsNothing(r rune) bool {
	return unicode.IsSpace(r) || IsKeptJoiner(r) || IgnorableBeyondFormat(r) || isBlankGlyph(r)
}

// isBlankGlyph reports whether r is one of the symbols whose glyph is drawn
// empty on purpose: U+2800 BRAILLE PATTERN BLANK, the braille cell with no
// dots raised, and U+1D159 MUSICAL SYMBOL NULL NOTEHEAD, a notehead with no
// ink. Both are category So, neither default-ignorable nor whitespace, so no
// other clause of DrawsNothing reaches them, yet a name of nothing but either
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

// IgnorableBeyondFormat reports whether r is a Default_Ignorable_Code_Point
// that is not of category Cf — the part of that property DropsFromTitle does
// not already drop, since every default-ignorable Cf rune is one it drops:
// U+034F COMBINING GRAPHEME JOINER, the variation selectors,
// the Mongolian free variation selectors, the Hangul fillers, the Khmer
// inherent vowels and the reserved ignorable ranges.
//
// It is deliberately not the whole property, so it is not named after it: the
// default-ignorable Cf part is DropsFromTitle's — whose Cf rule reaches past
// the property to U+FFF9-U+FFFB and the Egyptian hieroglyph format controls,
// and keeps the prepended concatenation marks, none of them default-ignorable
// (#421) — and the property's White_Space exclusion never
// bites because none of these runes is whitespace. RenderedName tests
// isHangulFiller first, so the fillers it matches are read as a space there
// rather than dropped. DrawsNothing reads it too, so the title rules count
// the same runes as rendering as nothing (#420), and through DrawsNothing so
// does scrubExtensionBoundary, which charges them nothing at an extension
// boundary (#452).
func IgnorableBeyondFormat(r rune) bool {
	return unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}
