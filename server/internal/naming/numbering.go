package naming

import (
	"strconv"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// MaxSeasonRelativeStart is the highest number a season folder's lowest file may
// carry and still be read as counting from the start of its own season. It is
// the specification's "minimum of about 1", made exact.
//
// Three rather than one because a household library has holes in it: a season
// whose first two episodes were never ripped still starts its own count, and
// keying detection on the minimum is only useful if the minimum is allowed to
// have moved. Anything above this has to satisfy the absolute rule instead, or
// the folder is ambiguous.
//
// It is exported because a scan report saying a season could not be classified
// is only actionable if the threshold that classified it is visible.
const MaxSeasonRelativeStart = 3

// maxEpisodeDigits bounds the significant digits of a leading number. Four
// allows an absolute count past any series while rejecting the eight a file
// named after a date carries, which is the case this bound is really for.
const maxEpisodeDigits = 4

// leadingNumber reads the episode number a filename begins with, and the title
// that follows it.
//
// The number is the leading run of digits and nothing else. The rest of the
// name is a title, never a number, and in particular a leading 103 is episode
// 103 rather than season 1 episode 3 — that split cannot be resolved without
// knowing which convention wrote the file, and guessing it renumbers a series
// silently.
//
// The title is what follows those digits, put through the same tidy-up a film
// title gets: control and bidi-formatting characters removed, the punctuation
// that joined it to the number trimmed off, separators normalised. No year is
// lifted out of it, because an episode has nowhere to put one. It is empty for
// a file named nothing but its number, or its number and characters that
// render as nothing — the ones scrubbed out, the two kept zero-width joiners
// the trim takes off either end (trimTitle, #387), and a joiner some other
// space holds out of that trim's reach, which the collapse leaves standing and
// visiblyEmpty is still what catches here (#382) — and nothing is invented to
// fill it.
//
// When ok is false the returned reason says why, and is one of this package's
// Reason constants. The title is built the same way on every return, so it is
// the same well-defined value — empty, or something that renders — beside a
// refused number as beside an accepted one (#382).
func leadingNumber(name string) (number int, title string, reason string, ok bool) {
	digits := leadingDigits(name)
	if digits == "" {
		return 0, "", ReasonNoEpisodeNumber, false
	}

	// Through the same tidy-up a film title gets, so that "01.Der.Tote.mp4" and
	// "Der.Tote.mp4" do not come back spelled differently. Stripped before the
	// trim, not after: a control or bidi character sitting right at either end
	// would otherwise block the trim from reaching a real separator past it.
	// That ordering only covers what the scrub drops, and the two joiners it
	// keeps were the hole it left — one standing between the dangling
	// separators and the words shielded them exactly the same way. Closed by
	// the trim's cutset rather than by the ordering (trimTitle, #387). Only
	// what follows the digits, though — scrubbing the whole name would let one
	// sitting in front of them yield a number, where the rule is that a name
	// not beginning with digits is reported rather than quietly numbered.
	// Trim first, collapse second: normalizeSeparators declines a name with a
	// space in it, and the separator joining number to title is one until
	// trimmed — "01 - Der.Tote" would otherwise keep its dots.
	title = normalizeSeparators(trimTitle(StripControlAndBidi(name[len(digits):])))
	// The trim empties a remainder of nothing but joiners on its own (#387),
	// but it runs ahead of normalizeSeparators' collapse rather than after it:
	// a joiner with a no-break space either side of it stops the trim at that
	// space, comes through the collapse as the joiner alone, and renders as
	// nothing. Only the ASCII space is in the trim's cutset, so that same
	// no-break space at an edge still shields a visible separator here, which
	// nothing below catches (#391). Emptied here, ahead of every return
	// rather than on the successful one alone, so the title beside a refused
	// number is the same well-defined value — "" or something that renders —
	// as the one beside an accepted one (#382).
	if visiblyEmpty(title) {
		title = ""
	}

	number, ok = boundedNumber(digits, maxEpisodeDigits)
	if !ok {
		return 0, title, ReasonEpisodeNumberTooLarge, false
	}

	// Episodes are counted from one, so a run that reads as zero is a recap or a
	// trailer named as though it were an episode.
	if number == 0 {
		return 0, title, ReasonEpisodeNumberZero, false
	}

	return number, title, "", true
}

// boundedNumber converts a run of ASCII digits and reports whether it is short
// enough to be the kind of number the caller asked for.
//
// Padding is stripped before the length is judged, because leading zeros are
// how a household writes 1 rather than a claim about magnitude: "0001" is 1,
// while "20240115" is a date and is refused. A run that is nothing but zeros is
// the number zero; whether that is acceptable is the caller's rule, since a
// season may be 0 and an episode may not.
func boundedNumber(digits string, maxDigits int) (int, bool) {
	significant := strings.TrimLeft(digits, "0")
	if significant == "" {
		return 0, true
	}

	if len(significant) > maxDigits {
		return 0, false
	}

	// Unreachable at four digits, which cannot overflow. The branch is here so
	// that raising a bound fails as a refused name rather than as a silent zero.
	number, err := strconv.Atoi(significant)
	if err != nil {
		return 0, false
	}

	return number, true
}

// resolveMode decides how one season folder's numbers are to be read, from the
// lowest number inside it and the highest number written on a file of the
// previous season that produced one.
//
// lowest is the specification's per-season minimum, spelled out rather than
// abbreviated so that it does not shadow the builtin. prevMax is zero when
// there is no previous season that yielded a number — the first season of a
// series, or one whose predecessors yielded nothing.
//
// With no anchor there is nothing for an absolute reading to continue from, so
// a folder whose minimum is above the threshold comes back ambiguous rather
// than absolute. A first season starting at 10 is the case: 10 is above every
// number in a previous season that does not exist, which would make every such
// folder absolute on a technicality.
//
// INVARIANT: the case order is the rule precedence, and it is the specification's
// order rather than whatever falls out of the conditions. A two-episode first
// season followed by a season starting at 3 satisfies both readings, and which
// one wins has to be a decision rather than an accident, because the answer is
// persisted and a library must not index differently after somebody tidies this
// switch.
func resolveMode(lowest, prevMax int) library.NumberingMode {
	switch {
	case lowest <= MaxSeasonRelativeStart:
		return library.NumberingSeasonRelative
	case prevMax > 0 && lowest > prevMax:
		return library.NumberingAbsolute
	default:
		return library.NumberingAmbiguous
	}
}

// resolveNumber turns the number written on a file into the season-relative
// number the index stores, plus the absolute number kept alongside it.
//
// Only an absolute season transforms anything. A season-relative one is already
// what it says, and an ambiguous one is left exactly as written — subtracting an
// anchor that was never established would invent data, and the season's mode is
// what tells the household the number may be wrong.
//
// For an absolute season the result is at least 1 by construction, since the
// mode is only reached when the folder's minimum exceeds prevMax and every
// number is at least that minimum. resolveMode guarantees that on its own; a
// caller-forced mode does not, which is why seasonGroup.resolve enforces the
// same condition itself before ever passing NumberingAbsolute here.
func resolveNumber(written, prevMax int, mode library.NumberingMode) (int, *int) {
	if mode != library.NumberingAbsolute {
		return written, nil
	}

	absolute := written

	return written - prevMax, &absolute
}
