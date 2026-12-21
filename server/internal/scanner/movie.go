package scanner

import (
	"context"
	"maps"
	"path"
	"slices"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// reconcileMovies turns the files routeOf makes films, rp.routes.movies, into
// films: every file of a movie root but those its embedded media kind routes
// elsewhere, and the Movie-tagged files of a series root (#601).
//
// One file is one film. Each field is taken from the file's embedded tag when
// it carries a usable one and from the path otherwise (#599): the title from
// ©nam ahead of what naming.ParseMovie read off the base name, the year from
// ©day ahead of the name's bracketed year, the description from the file's
// own synopsis ahead of its .nfo sidecar, and the genres from its ©gen ahead of
// that sidecar's <genre> elements (#600). Of the path, internal/naming reads
// the base name and nothing else, which is deliberate: a movie root holds
// files, so reaching for the containing folder would be right for one library
// layout and wrong for the one this server is built around. A title tag is
// what rescues a badly named file instead, in every layout alike: a name that
// yields no title is still indexed when the file's ©nam renders as something,
// and reported only when it does not. A path that is not relative is never
// rescued — that refusal is about containment, not naming.
//
// A film's PosterID is the portrait of its poster file, if it has one: see
// covers.movie and ADR 0047. Its ImageID is the frame whatever the poster.
//
// A film whose row would not change is not written. That is what keeps a rescan
// of an untouched library from moving every updated_at in the table, and with it
// what makes a client's "has anything changed" question answerable.
//
// rp.images are the thumbnails this scan cached, keyed by media file
// identifier and produced by thumbnailAll. A file missing from it means "keep
// whatever the row holds", which carryImage is what applies. rp.desc is what
// this scan's sidecars said, keyed by the file's relative path and produced by
// readSidecars, and consulted only for a file with no embedded description; a
// file missing from it means "no description", which
// descriptions.resolveTagged applies — the opposite rule, for the reason
// descriptions.resolve's doc gives.
func (rp *rootPass) reconcileMovies(ctx context.Context) ([]finding, error) {
	var findings []finding

	// How many films each folder holds, for the folder poster only a folder's
	// one film takes (ADR 0047). Every routed file counts, the ones whose name
	// yields no film included: the household put them there as films.
	perFolder := make(map[string]int, len(rp.routes.movies))
	for relPath := range rp.routes.movies {
		perFolder[path.Dir(relPath)]++
	}

	for _, relPath := range slices.Sorted(maps.Keys(rp.routes.movies)) {
		file := rp.routes.movies[relPath]

		parsed, unmatched := naming.ParseMovie(relPath)
		tagTitle := naming.EmbeddedTitle(file.TagTitle)
		if unmatched != nil {
			// A name that yields no title is rescued by a title tag: the file
			// says what it is even when its name does not. A path that is not
			// relative is never rescued — that is a containment refusal, not a
			// naming one, and no tag gets to talk its way past it.
			if tagTitle == nil || unmatched.Reason == naming.ReasonPathNotRelative {
				findings = append(findings, finding{unmatched.Path, unmatched.Reason})
				continue
			}
		}

		want := library.Movie{
			LibraryID:       rp.lib.ID,
			MediaFileID:     file.ID,
			Title:           parsed.Title,
			Year:            parsed.Year,
			DurationSeconds: file.DurationSeconds,
		}
		// Field by field, the tag first and the path behind it, so a file that
		// tags only its year still takes its title from its name.
		if tagTitle != nil {
			want.Title = *tagTitle
		}
		if file.TagYear != nil {
			want.Year = file.TagYear
		}

		have, known := rp.index.movies[file.ID]
		// This scan's image when it produced one, and otherwise whatever the row
		// already held: Upsert writes every column it is given, so rebuilding a
		// film's row must not throw away the picture a previous scan generated
		// for it. A film with no row yet has nothing to fall back to: the missed
		// lookup leaves have the zero Movie, whose ImageID, Description and
		// Genres are nil. The description's and the genres' stored values are
		// only ever a fallback for a sidecar that could not be read — see
		// descriptions.resolve.
		want.ImageID = carryImage(rp.images, file.ID, have.ImageID)
		want.Description = rp.desc.resolveTagged(relPath, file.TagDescription, have.Description)
		want.Genres = rp.desc.resolveGenres(relPath, file.TagGenre, have.Genres)
		// The poster's portrait, by covers.movie's rules; the frame above stays
		// the film's ImageID whatever it finds.
		var err error
		want.PosterID, err = rp.covers.movie(ctx, relPath, perFolder[path.Dir(relPath)] == 1, have.PosterID)
		if err != nil {
			return nil, err
		}

		if known && movieUnchanged(have, want) {
			continue
		}

		if _, err := rp.scanner.db.Movies().Upsert(ctx, want); err != nil {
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
		samePtr(have.ImageID, want.ImageID) &&
		samePtr(have.PosterID, want.PosterID) &&
		samePtr(have.Description, want.Description) &&
		// INVARIANT: MovieRepo.ListIncludingTombstoned must load genres, or every film
		// with any is rewritten on each scan. Order counts: position is stored.
		slices.Equal(have.Genres, want.Genres)
}
