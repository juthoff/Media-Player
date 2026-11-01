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
	// A tag that is absent and one that is not text both read as "", which
	// every field below already treats as nothing to record.
	text := func(key string) string {
		value, _ := tagValue(tags, key)
		return value
	}

	// The keys are the names ffprobe's mov demuxer gives the iTunes atoms
	// (libavformat/mov.c), not the four-character atoms; Info maps each back.
	info.TagTitle = nonBlank(cleanTagLine(text("title")))
	info.TagYear = tagYear(text("date"))
	info.TagGenre = nonBlank(cleanTagLine(text("genre")))
	for _, key := range descriptionTags {
		if description := nonBlank(cleanDescription(text(key))); description != nil {
			info.TagDescription = description
			break
		}
	}
	info.TagShow = nonBlank(cleanTagLine(text("show")))
	info.TagSeason = boundedTagInt(text("season_number"), 0, naming.MaxNumber)
	info.TagEpisode = boundedTagInt(text("episode_sort"), 1, naming.MaxNumber)
	info.TagEpisodeID = nonBlank(cleanTagLine(text("episode_id")))
	info.TagMediaKind = boundedTagInt(text("media_type"), 0, maxMediaKind)
}

// tagValue returns the text of the tag named key, which is given in lowercase,
// matching the document's keys without regard to case.
//
// The case-insensitive match is what lets a Matroska file's TITLE answer for
// an MP4's title. Where the document spells one key more than one way, the
// exact lowercase spelling wins — it is what ffprobe's own mov demuxer prints —
// and failing that the byte-wise smallest, so the answer never depends on Go's
// randomised map order. A value that is not a JSON string is reported as not
// found rather than an error.
func tagValue(tags map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := tags[key]
	if !ok {
		match, found := "", false
		for candidate := range tags {
			if strings.EqualFold(candidate, key) && (!found || candidate < match) {
				match, found = candidate, true
			}
		}
		if !found {
			return "", false
		}
		raw = tags[match]
	}

	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	return value, true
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
