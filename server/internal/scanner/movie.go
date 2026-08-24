package scanner

import (
	"context"
	"maps"
	"slices"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// reconcileMovies turns the indexed files under a movie root into films.
//
// One file is one film. internal/naming reads the base name and nothing else,
// which is deliberate: a movie root holds files, so reaching for the containing
// folder would be right for one library layout and wrong for the one this
// server is built around.
//
// A film whose row would not change is not written. That is what keeps a rescan
// of an untouched library from moving every updated_at in the table, and with it
// what makes a client's "has anything changed" question answerable.
//
// images are the thumbnails this scan cached, keyed by media file identifier and
// produced by thumbnailAll. A file missing from it means "keep whatever the row
// holds", which carryImage is what applies.
func (s *Scanner) reconcileMovies(
	ctx context.Context,
	lib library.Library,
	current map[string]library.MediaFile,
	index rootIndex,
	images map[string]string,
) ([]finding, error) {
	var findings []finding

	for _, relPath := range slices.Sorted(maps.Keys(current)) {
		file := current[relPath]

		parsed, unmatched := naming.ParseMovie(relPath)
		if unmatched != nil {
			findings = append(findings, finding{unmatched.Path, unmatched.Reason})
			continue
		}

		want := library.Movie{
			LibraryID:       lib.ID,
			MediaFileID:     file.ID,
			Title:           parsed.Title,
			Year:            parsed.Year,
			DurationSeconds: file.DurationSeconds,
		}

		have, known := index.movies[file.ID]
		// This scan's image when it produced one, and otherwise whatever the row
		// already held: Upsert writes every column it is given, so rebuilding a
		// film's row must not throw away the picture a previous scan generated
		// for it. A film with no row yet has nothing to fall back to.
		var storedImage *string
		if known {
			storedImage = have.ImageID
		}
		want.ImageID = carryImage(images, file.ID, storedImage)

		if known && movieUnchanged(have, want) {
			continue
		}

		if _, err := s.db.Movies().Upsert(ctx, want); err != nil {
			return nil, err
		}
	}
	return findings, nil
}

// movieUnchanged reports whether a stored film already says what the scan would
// write. It compares only the fields this package derives — the identifiers are
// the key it was looked up by, and the timestamps are what the comparison exists
// to avoid moving.
func movieUnchanged(have, want library.Movie) bool {
	return have.Title == want.Title &&
		samePtr(have.Year, want.Year) &&
		samePtr(have.DurationSeconds, want.DurationSeconds) &&
		samePtr(have.ImageID, want.ImageID)
}
