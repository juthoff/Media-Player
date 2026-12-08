package media

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// maxTagLineRunes is the longest one-line tag cleanTagLine returns, in
// characters. A title, genre, show or episode identifier is a few words; the
// description's 4000-rune cap would let each of them hold 8 KiB, and a scan
// holds a whole root's rows in memory at once, so a share planted with files
// tagged to the limit would multiply that root's footprint for nothing a
// listing could show.
const maxTagLineRunes = 256

// maxMediaKind is the largest stik value there is: the atom is one byte.
const maxMediaKind = 255

// Kind is what a file's stik byte says it is, reduced to the four answers the
// scanner routes by (#601).
type Kind int

const (
	// KindUnrecognised is a file with no stik, or one this package does not
	// know a meaning for. The scanner indexes it as whatever its root holds.
	KindUnrecognised Kind = iota
	// KindMovie is stik 9, Movie.
	KindMovie
	// KindTVShow is stik 10, TV Show.
	KindTVShow
	// KindOther is a kind that is no film and no episode — music, an
	// audiobook, a music video, a podcast — which the scanner does not index.
	KindOther
)

// stikNames are the stik bytes this package recognises, as mp4v2's
// MP4ItmfStik and the taggers built on it (Subler, AtomicParsley) name them.
//
// Short Film is not among them because it has no byte of its own: the
// taggers that offer it write 9, so it reads as a movie. Home Video (0) is
// listed for the log line but classified as unrecognised: taggers from before
// iTunes 9 wrote 0 for every film, and skipping those would empty a library
// tagged a decade ago.
var stikNames = map[int]string{
	0:  "Home Video",
	1:  "Music",
	2:  "Audiobook",
	5:  "Whacked Bookmark",
	6:  "Music Video",
	9:  "Movie",
	10: "TV Show",
	11: "Booklet",
	14: "Ringtone",
	21: "Podcast",
	23: "iTunes U",
}

// ClassifyKind sorts a TagMediaKind value into the Kind the scanner routes the
// file by. A nil stik, 0, and every byte stikNames does not list are
// KindUnrecognised; 9 and 10 are KindMovie and KindTVShow; every other listed
// byte is KindOther.
func ClassifyKind(stik *int) Kind {
	if stik == nil {
		return KindUnrecognised
	}
	switch *stik {
	case 9:
		return KindMovie
	case 10:
		return KindTVShow
	// INVARIANT: ahead of the listed check — 0 is in stikNames for KindName, and
	// read as KindOther it would skip every film tagged before iTunes 9.
	case 0:
		return KindUnrecognised
	}
	if _, listed := stikNames[*stik]; listed {
		return KindOther
	}
	return KindUnrecognised
}

// KindName is the name a log line gives a stik byte: stikNames' entry, or
// "unknown" for one it does not list. ffprobe reports the byte alone, so this
// is the only place a reader of the log learns what it meant.
func KindName(stik int) string {
	if name, listed := stikNames[stik]; listed {
		return name
	}
	return "unknown"
}

// descriptionTags are the keys a description is taken from, in the order the
// first non-blank one wins: ldes (the long synopsis), desc, then ©cmt.
var descriptionTags = []string{"synopsis", "description", "comment"}

// applyTags fills the Tag fields of info from a document's format.tags. A tag
// that is missing, not text, blank once cleaned, or a number out of range
// leaves its field nil; nothing here can fail.
//
// It assumes info's Tag fields start nil, as they do on the fresh Info Probe
// builds: every field but TagDescription is overwritten outright, while
// TagDescription is only ever assigned when one of descriptionTags yields text.
func applyTags(info *Info, tags map[string]json.RawMessage) {
	// The keys are the names ffprobe's mov demuxer gives the iTunes atoms
	// (libavformat/mov.c), not the four-character atoms; Info maps each back.
	// A tag that is absent and one that is not text both read as "", which
	// every field below already treats as nothing to record.
	info.TagTitle = nonBlank(cleanTagLine(tagValue(tags, "title")))
	info.TagYear = tagYear(tagValue(tags, "date"))
	info.TagGenre = nonBlank(cleanTagLine(tagValue(tags, "genre")))
	for _, key := range descriptionTags {
		if description := nonBlank(cleanDescription(tagValue(tags, key))); description != nil {
			info.TagDescription = description
			break
		}
	}
	info.TagShow = nonBlank(cleanTagLine(tagValue(tags, "show")))
	info.TagSeason = boundedTagInt(tagValue(tags, "season_number"), 0, naming.MaxNumber)
	info.TagEpisode = boundedTagInt(tagValue(tags, "episode_sort"), 1, naming.MaxNumber)
	info.TagEpisodeID = nonBlank(cleanTagLine(tagValue(tags, "episode_id")))
	// stik: mov.c reads the one-byte atom and reports it as media_type.
	info.TagMediaKind = boundedTagInt(tagValue(tags, "media_type"), 0, maxMediaKind)
}

// tagValue returns the text of the tag named key, which is given in lowercase,
// matching the document's keys without regard to case.
//
// The case-insensitive match is what lets a Matroska file's TITLE answer for
// an MP4's title. Where the document spells one key more than one way, the
// exact lowercase spelling wins — it is what ffprobe's own mov demuxer prints —
// and failing that the byte-wise smallest, so the answer never depends on Go's
// randomised map order. A tag that is absent and a value that is not a JSON
// string both read as "" rather than as an error, which every caller already
// treats as nothing to record.
func tagValue(tags map[string]json.RawMessage, key string) string {
	raw, ok := tags[key]
	if !ok {
		match, found := "", false
		for candidate := range tags {
			if strings.EqualFold(candidate, key) && (!found || candidate < match) {
				match, found = candidate, true
			}
		}
		if !found {
			return ""
		}
		raw = tags[match]
	}

	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return value
}

// cleanTagLine is cleanDescription for a value that has to be one line: a
// title, a genre, a show, an episode identifier. Every run of whitespace,
// the newlines and tabs cleanDescription keeps included, becomes one space,
// because a line break inside a show name would split one series into two the
// moment the scanner groups episodes by it. The result is cut to
// maxTagLineRunes on a rune boundary.
func cleanTagLine(raw string) string {
	line := strings.Join(strings.Fields(cleanDescription(raw)), " ")
	runes := 0
	for i := range line {
		if runes == maxTagLineRunes {
			// Cloned: a one-word line is a slice of cleanDescription's own copy,
			// which can be the full 8 KiB the cut is here to avoid keeping.
			return strings.Clone(strings.TrimSpace(line[:i]))
		}
		runes++
	}
	return line
}

// tagYear reads the year a date tag starts with, or nil. A year outside
// naming.MinYear to naming.MaxYear is nil too, so a tag cannot date a title
// to a year its filename would not be read as.
//
// Taggers write ©day as a bare year, an ISO date or a full RFC 3339 timestamp,
// and all three start with four digits followed by the end of the text or a
// non-digit. That one rule accepts all of them and refuses eight digits run
// together, which could as well be a date as a year and is not guessed at.
func tagYear(raw string) *int {
	text := strings.TrimSpace(raw)
	if len(text) < 4 || !isDigits(text[:4]) || (len(text) > 4 && isDigits(text[4:5])) {
		return nil
	}
	// Four ASCII digits always parse.
	year, _ := strconv.Atoi(text[:4])
	if year < naming.MinYear || year > naming.MaxYear {
		return nil
	}
	return &year
}

// boundedTagInt reads a tag as a plain decimal between lo and hi inclusive, or
// nil. Plain means digits only: strconv.Atoi would also take a sign, and a
// season number written "+1" or "-1" is a tag nobody meant.
func boundedTagInt(raw string, lo, hi int) *int {
	text := strings.TrimSpace(raw)
	if !isDigits(text) {
		return nil
	}
	// The digits check leaves overflow as Atoi's only failure.
	value, err := strconv.Atoi(text)
	if err != nil || value < lo || value > hi {
		return nil
	}
	return &value
}

// isDigits reports whether text is non-empty and entirely ASCII digits.
func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := range len(text) {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

// nonBlank returns a pointer to text, or nil when it is empty.
func nonBlank(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
