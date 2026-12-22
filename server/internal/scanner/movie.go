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
// A film's PosterID is the portrait of its poster file, if it has one, else of
// the cover art its video carries (#111): see covers.movie and ADR 0047. Its ImageID is the frame whatever the poster.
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

	// For the folder poster only a folder's one film takes (ADR 0047).
	perFolder := rp.filmsPerFolder()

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
		// A folder's poster is a film's in a movie library alone: in a series
		// root poster, folder and cover are the series' and the season's (#113).
		alone := rp.lib.Type == library.TypeMovie && perFolder[path.Dir(relPath)] == 1
		want.PosterID, err = rp.covers.movie(ctx, file, alone, have.PosterID)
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

// filmsPerFolder counts the films each folder holds, keyed by the folder's
// relative path as path.Dir gives it, for the folder poster only a folder's
// one film takes (ADR 0047).
//
// Every file routed as a film counts, the ones whose name yields no film
// included: the household put them there as films. So does every video that
// is on the mount this scan and that the scan could build no title from
// (#114): one the walk could not stat, or one with no row yet whose probe
// failed for a reason that says nothing about the file. Such a file is in
// rp.present and not in rp.current, and may well be a film the next scan
// indexes. Left out, its sibling would count as the folder's one film, take
// the folder's poster for this scan and lose it on the next. Counted, the
// poster stays nobody's until the scan can say what the folder holds.
//
// A file the scan did route elsewhere, an episode or one its kind tag skips,
// is in rp.current and is no film of the folder, as before. One of those the
// walk could not stat this scan is not in rp.current, but its stored row
// still says where it goes: it counts only if that row routes it as a film,
// or the unreadable scan would take the poster off its sibling and the next
// one give it back. Neither does a file ffprobe refused with an explanation
// count, which is not in rp.present: that is a fact about the file, and it
// stays true on the next scan.
func (rp *rootPass) filmsPerFolder() map[string]int {
	perFolder := make(map[string]int, len(rp.routes.movies))
	for relPath := range rp.routes.movies {
		perFolder[path.Dir(relPath)]++
	}
	for relPath := range rp.present {
		if _, titled := rp.current[relPath]; titled {
			continue
		}
		if stored, known := rp.index.byPath[relPath]; known {
			if route, _, _ := routeOf(stored, rp.lib.Type); route != routeMovie {
				continue
			}
		}
		perFolder[path.Dir(relPath)]++
	}
	return perFolder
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
