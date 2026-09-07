// Tests for what the catalogue operations serve once a title's media file has
// been tombstoned — internal/api's listMovies, getMovie, listSeries, getSeries
// and getEpisode, against the read filters internal/storage gained for issue
// #98.
//
// docs/decisions/0011 makes one promise to this package specifically: "Nothing
// in the contract or the API surface changed. A vanished file's title still
// disappears from every listing the moment a scan tombstones it, and reappears
// the moment one resurrects it." Before that decision the promise held by
// construction — the cascade deleted the movie or episode row outright, so
// there was nothing left for a handler to find. It now holds only because five
// separate SQL reads each remembered to join media_file, which is a thing
// somebody can get wrong one query at a time. These scenarios are what would
// notice.
//
// They sit here rather than in internal/storage because what a household
// actually experiences is a status code and a response body, and because the
// handlers reach those reads through conversion code of their own: a 500 where
// a 404 belongs, or a season served with a stale episodeCount, is invisible
// from the repository.
//
// Scenarios:
//  1. a film whose file is tombstoned is a 404 and leaves the listing — checks:
//     the status code of getMovie, and the ids and total of listMovies before
//     and after
//  2. a film whose file comes back is served again — checks: the status code
//     and Movie.Id of getMovie after the resurrection, and listMovies' total
//  3. an episode whose file is tombstoned is a 404 and leaves its season —
//     checks: the status code of getEpisode, and the episode ids and
//     Season.EpisodeCount getSeries reports
//  4. a series whose every episode's file is tombstoned leaves the catalogue —
//     checks: the status code of getSeries and the ids listSeries returns
//
// Out of scope:
//   - Authentication. auth_test.go covers which credential each route demands;
//     these requests carry it through the harness.
//   - getImage and the stream operations. Neither reads a title through a
//     tombstone-filtered query — an image id is its own capability per ADR
//     0010, and a stream URL is minted from a media file the caller already
//     resolved — so there is no filter here for them to honour.
//   - Reaping. Once a row is reaped the title's own row is gone and every
//     operation answers exactly as it did for any unknown identifier, which
//     handlers_test.go's own 404 scenarios already cover.
package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// tombstone marks one indexed file as no longer found, the way a scan's removal
// pass does.
func tombstone(t *testing.T, db *storage.DB, mediaFileID string) {
	t.Helper()

	if err := db.MediaFiles().TombstoneMany(t.Context(), []string{mediaFileID}); err != nil {
		t.Fatalf("tombstoning the media file %q: %v", mediaFileID, err)
	}
}

// resurrect walks a tombstoned file's path again, which is what a scan does
// when the mount comes back.
func resurrect(t *testing.T, db *storage.DB, mediaFileID string) {
	t.Helper()

	if err := db.MediaFiles().ClearTombstones(t.Context(), []string{mediaFileID}); err != nil {
		t.Fatalf("resurrecting the media file %q: %v", mediaFileID, err)
	}
}

// movieListIDs is the identifiers a film listing's body carries, in order.
func movieListIDs(t *testing.T, body gen.MovieList) []string {
	t.Helper()

	ids := make([]string, 0, len(body.Items))
	for _, item := range body.Items {
		ids = append(ids, item.Id)
	}
	return ids
}

// TestTombstonedTitlesLeaveTheAPI checks that a title whose file a scan has
// stopped finding is invisible to every catalogue operation, and visible again
// once it returns. See the file header for the scenario list.
func TestTombstonedTitlesLeaveTheAPI(t *testing.T) {
	t.Parallel()

	t.Run("a film whose file is tombstoned is a 404 and leaves the listing", func(t *testing.T) {
		// Attributes checked: getMovie's status code before and after the
		// tombstone, and listMovies' item ids and total across it.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Filme", library.TypeMovie)
		gone := seedMovie(t, db, root, library.Movie{Title: "Casablanca"})
		kept := seedMovie(t, db, root, library.Movie{Title: "Metropolis"})

		if rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+gone.ID); rec.Code != http.StatusOK {
			t.Fatalf("GET the film before the tombstone = %d, want %d (body: %s) — the rest of "+
				"this scenario would prove nothing", rec.Code, http.StatusOK, rec.Body)
		}

		tombstone(t, db, gone.MediaFileID)

		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+gone.ID)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET a film whose file is tombstoned = %d, want %d (body: %s) — a 200 here is "+
				"a household given a play button for a file the mount no longer has, and a 500 is "+
				"an offline NAS reported as a broken server", rec.Code, http.StatusNotFound, rec.Body)
		}

		listing := do(t, handler, http.MethodGet, "/api/v1/movies")
		if listing.Code != http.StatusOK {
			t.Fatalf("GET the film listing = %d, want %d (body: %s)",
				listing.Code, http.StatusOK, listing.Body)
		}
		var body gen.MovieList
		decodeJSON(t, listing, &body)
		if got := movieListIDs(t, body); !slices.Equal(got, []string{kept.ID}) {
			t.Errorf("listMovies returned %v, want only %q — the tile for a vanished film has to "+
				"go, exactly as it did when the cascade deleted its row outright", got, kept.ID)
		}
		if body.Total != 1 {
			t.Errorf("MovieList.Total = %d, want 1 — the total is what a client pages against, so "+
				"a count that still included the hidden film would leave a gap on the last page",
				body.Total)
		}
	})

	t.Run("a film whose file comes back is served again", func(t *testing.T) {
		// Attributes checked: getMovie's status code and Movie.Id after the
		// resurrection, and listMovies' total.
		t.Parallel()

		// The other half of the same promise, and the half only #98 makes
		// possible: the identifier is the one the household's own progress row
		// already names, so the film comes back as the same film rather than as
		// a new one beside it.
		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Filme", library.TypeMovie)
		film := seedMovie(t, db, root, library.Movie{Title: "Casablanca"})

		tombstone(t, db, film.MediaFileID)
		if rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+film.ID); rec.Code != http.StatusNotFound {
			t.Fatalf("GET the film while its file is tombstoned = %d, want %d", rec.Code, http.StatusNotFound)
		}

		resurrect(t, db, film.MediaFileID)

		rec := do(t, handler, http.MethodGet, "/api/v1/movies/"+film.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the film after its file came back = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}
		var body gen.Movie
		decodeJSON(t, rec, &body)
		if body.Id != film.ID {
			t.Errorf("Movie.Id = %q, want %q — the identifier a client bookmarked and a position "+
				"was recorded against survives the round trip", body.Id, film.ID)
		}

		listing := do(t, handler, http.MethodGet, "/api/v1/movies")
		var list gen.MovieList
		decodeJSON(t, listing, &list)
		if list.Total != 1 {
			t.Errorf("MovieList.Total = %d, want 1 — one film came back, not a second one beside "+
				"the first", list.Total)
		}
	})

	t.Run("an episode whose file is tombstoned is a 404 and leaves its season", func(t *testing.T) {
		// Attributes checked: getEpisode's status code, and the episode ids and
		// Season.EpisodeCount getSeries reports afterwards.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Serien", library.TypeSeries)
		series := seedSeries(t, db, root, "Dark")
		season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
		gone := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})
		kept := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 2, Title: "Lügen"})

		if rec := do(t, handler, http.MethodGet, "/api/v1/episodes/"+gone.ID); rec.Code != http.StatusOK {
			t.Fatalf("GET the episode before the tombstone = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		tombstone(t, db, gone.MediaFileID)

		if rec := do(t, handler, http.MethodGet, "/api/v1/episodes/"+gone.ID); rec.Code != http.StatusNotFound {
			t.Errorf("GET an episode whose file is tombstoned = %d, want %d (body: %s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}

		// The series still stands — one of its two files is there — but the
		// season it serves has to have lost both the episode and the count.
		rec := do(t, handler, http.MethodGet, "/api/v1/series/"+series.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the series = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		var body gen.Series
		decodeJSON(t, rec, &body)
		if len(body.Seasons) != 1 {
			t.Fatalf("the series holds %d seasons, want 1", len(body.Seasons))
		}
		ids := make([]string, 0, len(body.Seasons[0].Episodes))
		for _, episode := range body.Seasons[0].Episodes {
			ids = append(ids, episode.Id)
		}
		if !slices.Equal(ids, []string{kept.ID}) {
			t.Errorf("the season serves %v, want only %q", ids, kept.ID)
		}
		if body.Seasons[0].EpisodeCount != 1 {
			t.Errorf("Season.EpisodeCount = %d, want 1 — the count is a correlated subquery of "+
				"its own, so a season claiming two episodes and serving one is exactly what a "+
				"join added to the listing and forgotten on the count produces",
				body.Seasons[0].EpisodeCount)
		}
		if body.EpisodeCount != 1 {
			t.Errorf("Series.EpisodeCount = %d, want 1 — the series-level count is a third "+
				"subquery that had to gain the same join", body.EpisodeCount)
		}
	})

	t.Run("a series whose every episode's file is tombstoned leaves the catalogue", func(t *testing.T) {
		// Attributes checked: getSeries' status code, and the ids listSeries
		// returns.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Serien", library.TypeSeries)
		gone := seedSeries(t, db, root, "Dark")
		goneSeason := seedSeason(t, db, gone, 1, library.NumberingSeasonRelative)
		goneEpisode := seedEpisode(t, db, root, goneSeason,
			library.Episode{EpisodeNumber: 1, Title: "Geheimnisse"})

		kept := seedSeries(t, db, root, "Der Tatortreiniger")
		keptSeason := seedSeason(t, db, kept, 1, library.NumberingSeasonRelative)
		seedEpisode(t, db, root, keptSeason, library.Episode{EpisodeNumber: 1, Title: "Der Fluch"})

		tombstone(t, db, goneEpisode.MediaFileID)

		if rec := do(t, handler, http.MethodGet, "/api/v1/series/"+gone.ID); rec.Code != http.StatusNotFound {
			t.Errorf("GET a series with nothing playable left = %d, want %d (body: %s) — the "+
				"season row and the episode row both survive the tombstone, so this is a read "+
				"filter rather than a row that stopped existing",
				rec.Code, http.StatusNotFound, rec.Body)
		}

		rec := do(t, handler, http.MethodGet, "/api/v1/series")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the series listing = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		var body gen.SeriesList
		decodeJSON(t, rec, &body)
		ids := make([]string, 0, len(body.Items))
		for _, item := range body.Items {
			ids = append(ids, item.Id)
		}
		if !slices.Equal(ids, []string{kept.ID}) {
			t.Errorf("listSeries returned %v, want only %q", ids, kept.ID)
		}
		if body.Total != 1 {
			t.Errorf("SeriesList.Total = %d, want 1", body.Total)
		}
	})
}
