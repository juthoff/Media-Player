package naming

import (
	"path"
	"slices"
	"strings"
)

// showKeyPrefix opens every show key. A series folder is one path segment, and
// no segment can hold a slash, so a key that starts with one can never be the
// folder key of a real series folder in the same library.
const showKeyPrefix = "/"

// ShowKey is the natural key of a series that exists only through embedded
// tags (#601): files tagged as TV episodes of show that sit in no series
// folder. It is stored where a folder-keyed series keeps its folder name.
//
// The key is opaque. It is never joined into a path, never matched against a
// sidecar and never served, so a show named "AC/DC" or ".." needs no cleaning:
// the whole tvsh, verbatim, keeps one show apart from every other.
func ShowKey(show string) string {
	return showKeyPrefix + show
}

// IsShowKey reports whether key is one ShowKey built rather than a series
// folder's name.
func IsShowKey(key string) bool {
	return strings.HasPrefix(key, showKeyPrefix)
}

// ShowOf is the show a ShowKey was built from, and false for a key ShowKey
// did not build.
func ShowOf(key string) (string, bool) {
	return strings.CutPrefix(key, showKeyPrefix)
}

// ParseShow is ParseSeries for a series keyed by show rather than by folder:
// every file in filePaths embeds show as its tvsh, and its season and episode
// numbers come from embedded alone, keyed by the path exactly as handed in.
//
// The paths are relative to the library root, not to a series folder, and come
// back unchanged on every episode and unmatched row — the files can sit
// anywhere, flat in a movie root or nested below folders that have nothing to
// do with the show, so there is no folder to root them at and none to read a
// season from. Each season is the set of files tagged with its number, carries
// no folder name or title, and is season-relative, since every number in it is
// a tag. Slots are settled exactly as ParseSeries settles them: the first path
// keeps a slot, a later one is ReasonDuplicateEpisode, and a slot whose winner
// has a lookalike is withheld whole, every claimant ReasonConfusableEpisode.
//
// A path that is not relative is refused with a pathless ReasonPathNotRelative
// row, and one that carries no season or episode number is ReasonNoSeasonFolder:
// the scanner routes neither here, so both are defensive.
func ParseShow(key, show string, filePaths []string, embedded map[string]Embedded) (ParsedSeries, []Unmatched) {
	parsed := ParsedSeries{FolderName: key, Title: show}

	var unmatched []Unmatched
	bySeason := map[int]*seasonGroup{}
	for _, filePath := range slices.Sorted(slices.Values(filePaths)) {
		cleaned, ok := cleanRelative(filePath)
		if !ok {
			unmatched = append(unmatched, Unmatched{Reason: ReasonPathNotRelative})
			continue
		}

		entry := embedded[filePath]
		if entry.Season == nil || entry.Episode == nil {
			unmatched = append(unmatched, Unmatched{Path: cleaned, Reason: ReasonNoSeasonFolder})
			continue
		}

		// A tagged episode number always reads, so episodeOf cannot refuse here.
		file, _, _ := episodeOf(cleaned, path.Base(cleaned), entry)
		addToSeason(bySeason, *entry.Season, nil, file)
	}

	for _, group := range seasonOrder(bySeason) {
		// Every file is tagged, so the season is season-relative and neither the
		// anchor nor a forced mode has anything to act on.
		unmatched = appendResolved(&parsed, unmatched, group, 0, "")
	}

	sortByPath(unmatched)

	return parsed, unmatched
}
