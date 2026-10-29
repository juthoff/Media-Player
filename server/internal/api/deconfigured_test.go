// Tests for what the catalog shows of a library this boot is no longer
// configured with (#350).
//
// LibraryRepo.Sync never deletes a root, so a library taken out of the
// configuration keeps its rows in the index — deliberately, so that putting it
// back restores every title with its identifier and its recorded position. But
// streaming refuses to play anything under a root it was not given, and a
// catalog that kept listing those titles offered a household a row that
// answered 404 on every play. So the catalog reads are held to the same set:
// a title under a dropped root is left out of every listing and answers its
// detail routes exactly as an identifier the index does not hold.
//
// Package api_test, like the rest of the HTTP-level tests: every scenario
// drives the real handler and asserts on what reached the wire. The fixture
// passes api.Options.LibraryIDs itself, after seeding, which is what main.go
// does with the roots LibraryRepo.Sync returns.
//
// Scenarios — TestDeconfiguredLibraryIsHidden:
//  1. the listings leave out titles under a dropped root — checks: the
//     identifiers listMovies and listSeries return, and MovieList.Total and
//     SeriesList.Total
//  2. a hidden title answers its detail route as an unknown one — checks: the
//     status code and the raw body of getMovie, getSeries and getEpisode for a
//     hidden title against the same route for an identifier the index does not
//     hold, and the 200 the visible titles still get
//  3. continue-watching leaves out positions in hidden titles and keeps them —
//     checks: the identifiers listContinueWatching returns, its Total, and that
//     ProgressRepo.Get still finds the hidden positions
//  4. a position cannot be written against a hidden title — checks: the status
//     code and raw body of upsertProgress for a hidden movie and a hidden episode
//     against an unknown identifier, and that no progress row was written
//  5. a server configured with no library shows nothing — checks: the two
//     listings' Items and Total, and the status code of the detail routes
//  6. configuring the root again brings its titles back — checks: the
//     identifiers listMovies returns, and the position listContinueWatching
//     reports for the restored film
//
// Out of scope:
//   - Playback of a hidden title, which internal/streaming refuses on its own
//     and its roots_test.go covers.
//   - getImage, which reads the thumbnail directory by an opaque identifier and
//     never touches a library row.
package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// splitCatalog is an index holding two configured roots and two dropped ones,
// one of each kind, with a title and a position under every one of them.
type splitCatalog struct {
	// db is the index all four roots are synced into.
	db *storage.DB
	// configured are the identifiers of the two roots this boot keeps.
	configured []string
	// dropped are the identifiers of the two roots it no longer has.
	dropped []string
	// movie and hiddenMovie are a film under a kept root and under a dropped one.
	movie, hiddenMovie library.Movie
	// series and hiddenSeries are a series under a kept root and a dropped one.
	series, hiddenSeries library.Series
	// episode and hiddenEpisode are the one episode of each of those series.
	episode, hiddenEpisode library.Episode
}

// seedSplitCatalog writes a splitCatalog into a fresh index.
//
// Every root is synced into the index the same way, because that is the state a
// dropped root is in: Sync wrote it on an earlier boot and never removes it. What
// makes two of them dropped is only that the server below is not given their
// identifiers.
func seedSplitCatalog(t *testing.T) splitCatalog {
	t.Helper()

	db := openIndex(t)
	films := seedRoot(t, db, "Filme", library.TypeMovie)
	archive := seedRoot(t, db, "Archiv", library.TypeMovie)
	serien := seedRoot(t, db, "Serien", library.TypeSeries)
	oldSeries := seedRoot(t, db, "Altserien", library.TypeSeries)

	c := splitCatalog{
		db:          db,
		configured:  []string{films.ID, serien.ID},
		dropped:     []string{archive.ID, oldSeries.ID},
		movie:       seedMovie(t, db, films, library.Movie{Title: "Casablanca"}),
		hiddenMovie: seedMovie(t, db, archive, library.Movie{Title: "Metropolis"}),
	}

	c.series, c.episode = seedOneEpisode(t, db, serien, "Dark", "Geheimnisse")
	c.hiddenSeries, c.hiddenEpisode = seedOneEpisode(t, db, oldSeries, "Derrick", "Waldweg")

	seedProgress(t, db, library.ItemMovie, c.movie.ID, 600, false)
	seedProgress(t, db, library.ItemMovie, c.hiddenMovie.ID, 700, false)
	seedProgress(t, db, library.ItemEpisode, c.episode.ID, 800, false)
	seedProgress(t, db, library.ItemEpisode, c.hiddenEpisode.ID, 900, false)
	return c
}

// seedOneEpisode writes a series under root with a single season holding a
// single episode, and returns the series and the episode.
func seedOneEpisode(t *testing.T, db *storage.DB, root library.Library, title, episodeTitle string) (library.Series, library.Episode) {
	t.Helper()

	series := seedSeries(t, db, root, title)
	season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
	episode := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 1, Title: episodeTitle})
	return series, episode
}

// movieIDs returns the identifiers of a film listing, in order.
func movieIDs(list gen.MovieList) []string {
	ids := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.Id)
	}
	return ids
}

// seriesIDs returns the identifiers of a series listing, in order.
func seriesIDs(list gen.SeriesList) []string {
	ids := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.Id)
	}
	return ids
}

// watchingIDs returns the identifiers of a continue-watching listing, in order.
func watchingIDs(list gen.ContinueWatchingList) []string {
	ids := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.ItemId)
	}
	return ids
}

// TestDeconfiguredLibraryIsHidden checks that the catalog shows nothing under a
// root this boot was not configured with. See the file header for the scenario
// list.
func TestDeconfiguredLibraryIsHidden(t *testing.T) {
	t.Parallel()

	t.Run("the listings leave out titles under a dropped root", func(t *testing.T) {
		t.Parallel()

		c := seedSplitCatalog(t)
		handler := newHandler(t, api.Options{DB: c.db, LibraryIDs: c.configured})

		var movies gen.MovieList
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/movies"), &movies)
		if got, want := movieIDs(movies), []string{c.movie.ID}; !slices.Equal(got, want) {
			t.Errorf("listMovies returned %v, want only %v — %q is under a root this boot "+
				"was not configured with and would answer 404 on every play", got, want, c.hiddenMovie.ID)
		}
		if movies.Total != 1 {
			t.Errorf("MovieList.Total = %d, want 1: it counts what is listed", movies.Total)
		}

		var series gen.SeriesList
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/series"), &series)
		if got, want := seriesIDs(series), []string{c.series.ID}; !slices.Equal(got, want) {
			t.Errorf("listSeries returned %v, want only %v — %q is under a dropped root",
				got, want, c.hiddenSeries.ID)
		}
		if series.Total != 1 {
			t.Errorf("SeriesList.Total = %d, want 1", series.Total)
		}
	})

	t.Run("a hidden title answers its detail route as an unknown one", func(t *testing.T) {
		t.Parallel()

		c := seedSplitCatalog(t)
		handler := newHandler(t, api.Options{DB: c.db, LibraryIDs: c.configured})

		tests := []struct {
			name string
			// visible, hidden and unknown are the three targets of one route.
			visible, hidden, unknown string
		}{
			{
				name:    "getMovie",
				visible: "/api/v1/movies/" + c.movie.ID,
				hidden:  "/api/v1/movies/" + c.hiddenMovie.ID,
				unknown: "/api/v1/movies/mov_missing",
			},
			{
				name:    "getSeries",
				visible: "/api/v1/series/" + c.series.ID,
				hidden:  "/api/v1/series/" + c.hiddenSeries.ID,
				unknown: "/api/v1/series/ser_missing",
			},
			{
				name:    "getEpisode",
				visible: "/api/v1/episodes/" + c.episode.ID,
				hidden:  "/api/v1/episodes/" + c.hiddenEpisode.ID,
				unknown: "/api/v1/episodes/ep_missing",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if rec := do(t, handler, http.MethodGet, tc.visible); rec.Code != http.StatusOK {
					t.Errorf("GET %s = %d, want %d (body: %s)", tc.visible, rec.Code, http.StatusOK, rec.Body)
				}

				// Byte for byte the unknown identifier's answer, so that a client
				// cannot tell a title it may not see from one that does not exist.
				hidden := do(t, handler, http.MethodGet, tc.hidden)
				unknown := do(t, handler, http.MethodGet, tc.unknown)
				if hidden.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want %d — the title is under a dropped root",
						tc.hidden, hidden.Code, http.StatusNotFound)
				}
				if hidden.Body.String() != unknown.Body.String() {
					t.Errorf("the hidden title's body is %s, want the unknown identifier's %s",
						hidden.Body, unknown.Body)
				}
			})
		}
	})

	t.Run("continue-watching leaves out positions in hidden titles and keeps them", func(t *testing.T) {
		t.Parallel()

		c := seedSplitCatalog(t)
		handler := newHandler(t, api.Options{DB: c.db, LibraryIDs: c.configured})

		var watching gen.ContinueWatchingList
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/continue-watching"), &watching)
		got := watchingIDs(watching)
		slices.Sort(got)
		want := []string{c.movie.ID, c.episode.ID}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("listContinueWatching returned %v, want only %v", got, want)
		}
		if watching.Total != len(want) {
			t.Errorf("ContinueWatchingList.Total = %d, want %d", watching.Total, len(want))
		}

		// Hidden is not forgotten: the position is the one value a rescan cannot
		// rebuild, and it has to be there when the root is configured again.
		for _, hidden := range []struct {
			kind library.ItemType
			id   string
		}{
			{library.ItemMovie, c.hiddenMovie.ID},
			{library.ItemEpisode, c.hiddenEpisode.ID},
		} {
			if _, err := c.db.Progress().Get(t.Context(), library.HouseholdUserID, hidden.kind, hidden.id); err != nil {
				t.Errorf("the position in hidden %s %q is gone (%v); hiding a title must not delete it",
					hidden.kind, hidden.id, err)
			}
		}
	})

	t.Run("a position cannot be written against a hidden title", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// kind is the item type the route names.
			kind library.ItemType
			// id picks the hidden title out of the fixture.
			id func(splitCatalog) string
			// unknown is an identifier of the same kind that the index does not hold.
			unknown string
		}{
			{
				name:    "a hidden movie",
				kind:    library.ItemMovie,
				id:      func(c splitCatalog) string { return c.hiddenMovie.ID },
				unknown: "mov_missing",
			},
			{
				name:    "a hidden episode",
				kind:    library.ItemEpisode,
				id:      func(c splitCatalog) string { return c.hiddenEpisode.ID },
				unknown: "ep_missing",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				c := seedSplitCatalog(t)
				handler := newHandler(t, api.Options{DB: c.db, LibraryIDs: c.configured})
				id := tc.id(c)
				before, err := c.db.Progress().Get(t.Context(), library.HouseholdUserID, tc.kind, id)
				if err != nil {
					t.Fatalf("reading the seeded position: %v", err)
				}

				body := `{"positionSeconds":1200}`
				rec := send(t, handler, http.MethodPut, "/api/v1/progress/"+string(tc.kind)+"/"+id, body)
				unknown := send(t, handler, http.MethodPut, "/api/v1/progress/"+string(tc.kind)+"/"+tc.unknown, body)
				if rec.Code != http.StatusNotFound {
					t.Errorf("PUT progress on %s = %d, want %d (body: %s)", tc.name, rec.Code, http.StatusNotFound, rec.Body)
				}
				if rec.Body.String() != unknown.Body.String() {
					t.Errorf("the hidden title's body is %s, want the unknown identifier's %s", rec.Body, unknown.Body)
				}

				after, err := c.db.Progress().Get(t.Context(), library.HouseholdUserID, tc.kind, id)
				if err != nil {
					t.Fatalf("reading the position back: %v", err)
				}
				if after.PositionSeconds != before.PositionSeconds {
					t.Errorf("the position is %v after the refused write, want the %v it held before",
						after.PositionSeconds, before.PositionSeconds)
				}
			})
		}
	})

	t.Run("a server configured with no library shows nothing", func(t *testing.T) {
		t.Parallel()

		// Non-nil and empty: the harness reads nil as "every synced root", the
		// way main.go would configure them, so this is how a scenario asks for a
		// boot that configured none.
		c := seedSplitCatalog(t)
		handler := newHandler(t, api.Options{DB: c.db, LibraryIDs: []string{}})

		movies := decodeObject(t, do(t, handler, http.MethodGet, "/api/v1/movies"))
		if items := arrayAt(t, movies, "items"); len(items) != 0 || movies["total"] != float64(0) {
			t.Errorf("listMovies = %v, want an empty list with total 0", movies)
		}
		series := decodeObject(t, do(t, handler, http.MethodGet, "/api/v1/series"))
		if items := arrayAt(t, series, "items"); len(items) != 0 || series["total"] != float64(0) {
			t.Errorf("listSeries = %v, want an empty list with total 0", series)
		}

		for _, target := range []string{
			"/api/v1/movies/" + c.movie.ID,
			"/api/v1/series/" + c.series.ID,
			"/api/v1/episodes/" + c.episode.ID,
		} {
			if rec := do(t, handler, http.MethodGet, target); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want %d on a server with no library configured",
					target, rec.Code, http.StatusNotFound)
			}
		}
	})

	t.Run("configuring the root again brings its titles back", func(t *testing.T) {
		t.Parallel()

		c := seedSplitCatalog(t)
		hiding := newHandler(t, api.Options{DB: c.db, LibraryIDs: c.configured})
		if rec := do(t, hiding, http.MethodGet, "/api/v1/movies/"+c.hiddenMovie.ID); rec.Code != http.StatusNotFound {
			t.Fatalf("GET the hidden film = %d, want %d before its root is configured again",
				rec.Code, http.StatusNotFound)
		}

		// A later boot over the same index with the root back in the
		// configuration, which is what Sync returning it again amounts to.
		restored := newHandler(t, api.Options{DB: c.db, LibraryIDs: append(slices.Clone(c.configured), c.dropped...)})

		var movies gen.MovieList
		decodeJSON(t, do(t, restored, http.MethodGet, "/api/v1/movies"), &movies)
		if got := movieIDs(movies); !slices.Contains(got, c.hiddenMovie.ID) {
			t.Errorf("listMovies returned %v, want it to list %q again under the same identifier",
				got, c.hiddenMovie.ID)
		}

		var watching gen.ContinueWatchingList
		decodeJSON(t, do(t, restored, http.MethodGet, "/api/v1/continue-watching"), &watching)
		found := false
		for _, item := range watching.Items {
			if item.ItemId == c.hiddenMovie.ID {
				found = true
				if item.PositionSeconds != 700 {
					t.Errorf("the restored film is at %v seconds, want the 700 recorded before it was hidden",
						item.PositionSeconds)
				}
			}
		}
		if !found {
			t.Errorf("continue-watching holds %v, want the restored film with its old position",
				watchingIDs(watching))
		}
	})
}
