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

// MaxNumber is the largest season or episode number a path can carry: the
// widest run maxEpisodeDigits and maxSeasonDigits each admit. Exported so that
// internal/media holds a number read out of a file's own tags to the same
// ceiling, and a tag can never number a title further than its filename could.
const MaxNumber = 9999

// leadingNumber reads the episode number a filename begins with, and the title
// that follows it.
//
// The number is the leading run of digits and nothing else. The rest of the
// name is a title, never a number, and in particular a leading 103 is episode
// 103 rather than season 1 episode 3 — that split cannot be resolved without
// knowing which convention wrote the file, and guessing it renumbers a series
// silently.
//
// The title is whatever follows those digits, tidied by titleAfterNumber —
// see its own doc for the pipeline and its ordering. No year is lifted out of
// it, because an episode has nowhere to put one, and nothing is invented to
// fill a title that comes back "".
//
// When ok is false the number is 0 and the reason says why, as one of this
// package's Reason constants: ReasonNoEpisodeNumber for a name that does not
// begin with a digit at all, ReasonEpisodeNumberTooLarge for a run past
// maxEpisodeDigits significant digits once padding is discounted — which is
// what a date-named file produces — and ReasonEpisodeNumberZero for a run
// that reads as zero, since episodes are counted from one. The reason is ""
// when ok is true, and never carries any text copied out of the name.
//
// The title is built ahead of both refusals that can carry one rather than
// only ahead of the successful return, so a refused number reports the title
// an accepted one would have (#382). ReasonNoEpisodeNumber is the one refusal
// whose title is always "": there are no digits for a title to stand past, so
// there is no remainder to build one from.
func leadingNumber(name string) (number int, title string, reason string, ok bool) {
	digits, afterDigits := cutLeadingDigits(name)
	if digits == "" {
		return 0, "", ReasonNoEpisodeNumber, false
	}

	// Ahead of both refusals below rather than beside the successful return: a
	// number refused as too large or as zero still reports its title (#382).
	title = titleAfterNumber(afterDigits)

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

// writtenNumber reads the episode number and title off a filename inside a
// season folder, extension and all.
//
// It is the one reading of such a name that groupBySeason and withholdSeason
// share, so a withheld season's anchor is read exactly as an indexed season's
// would be (#407). The name goes in as it sits on disk, which is what
// stripExtension expects on ParseSeries' path; number, title, reason and ok
// carry leadingNumber's contract unchanged.
func writtenNumber(fileName string) (number int, title string, reason string, ok bool) {
	return leadingNumber(stripExtension(fileName))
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
