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
//  7. a frame only hidden titles carry is not served (#639) — checks, per
//     frame: the status code and raw body of getImage against a well-formed
//     id naming no cached frame, for the frame of a hidden movie, a hidden
//     series and a hidden episode; and the 200 the visible film's frame and a
//     frame a visible series shares with a hidden film still get
//  8. a subtitle of a hidden file is not served (#639) — checks, per cached
//     file: the status code and raw body of getSubtitle against a well-formed
//     id naming no cached file, for a hidden film's embedded track and a hidden
//     episode's sidecar; and the 200 a visible film's track and a visible
//     episode's sidecar still get
//  9. configuring the root again serves its frames and subtitles again —
//     checks: the status code of getImage and getSubtitle for a hidden frame
//     and a hidden subtitle on a server over the same index and caches with
//     the dropped roots configured
//  10. continue-watching leaves out the next episode of a series under a
//     dropped root (#54) — checks: the identifiers listContinueWatching returns
//     and its Total with one series root configured, and the identifiers with
//     both
//
// Out of scope:
//   - Playback of a hidden title, which internal/streaming refuses on its own
//     and its roots_test.go covers.
//   - A cached file no row names at all, which getImage and getSubtitle still
//     serve: no root owns it, so there is no configuration to hold it to, and
//     image_test.go and subtitle_test.go serve exactly such files.
//   - An index that cannot be read during the ownership lookup, which answers
//     500 like every other index failure. On getSubtitle the credential check
//     reads the index first and meets the failure before the lookup does, so
//     only getImage could stage it; that is a test of the 500 path rather than
//     of which roots are configured, and belongs beside image_test.go's other
//     internal errors.
package api_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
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

// cachedCatalog is a splitCatalog whose titles carry cached frames and whose
// files carry cached subtitles, with both caches written to disk.
type cachedCatalog struct {
	splitCatalog
	// thumbnailDir and subtitleDir are the two cache directories, holding a
	// file for every identifier below except the two missing ones.
	thumbnailDir, subtitleDir string
	// movieFrame is the visible film's frame.
	movieFrame string
	// sharedFrame is carried by the visible series and by a second film under
	// the dropped film root.
	sharedFrame string
	// hiddenMovieFrame, hiddenSeriesFrame and hiddenEpisodeFrame are each
	// carried by one hidden title and nothing else.
	hiddenMovieFrame, hiddenSeriesFrame, hiddenEpisodeFrame string
	// missingFrame is well formed and names no cached frame and no row.
	missingFrame string
	// movieTrack and hiddenMovieTrack are the converted embedded tracks of the
	// visible and the hidden film's files.
	movieTrack, hiddenMovieTrack string
	// episodeSidecar and hiddenEpisodeSidecar are the converted sidecars beside
	// the visible and the hidden episode's files.
	episodeSidecar, hiddenEpisodeSidecar string
	// missingSubtitle is well formed and names no cached file and no row.
	missingSubtitle string
}

// seedCachedCatalog writes a cachedCatalog into a fresh index and two fresh
// cache directories.
//
// The frames are set on the titles seedSplitCatalog already wrote by writing
// each back with its image id, which is what a scan that extracted a frame
// does to a row it already holds.
func seedCachedCatalog(t *testing.T) cachedCatalog {
	t.Helper()

	c := cachedCatalog{
		splitCatalog:         seedSplitCatalog(t),
		thumbnailDir:         t.TempDir(),
		subtitleDir:          t.TempDir(),
		movieFrame:           mintedImageID(t),
		sharedFrame:          mintedImageID(t),
		hiddenMovieFrame:     mintedImageID(t),
		hiddenSeriesFrame:    mintedImageID(t),
		hiddenEpisodeFrame:   mintedImageID(t),
		missingFrame:         mintedImageID(t),
		movieTrack:           mintedSubtitleID(t),
		hiddenMovieTrack:     mintedSubtitleID(t),
		episodeSidecar:       mintedSubtitleID(t),
		hiddenEpisodeSidecar: mintedSubtitleID(t),
		missingSubtitle:      mintedSubtitleID(t),
	}
	ctx := t.Context()

	for _, movie := range []struct {
		title library.Movie
		frame string
	}{
		{c.movie, c.movieFrame},
		{c.hiddenMovie, c.hiddenMovieFrame},
	} {
		movie.title.ImageID = new(movie.frame)
		if _, err := c.db.Movies().Upsert(ctx, movie.title); err != nil {
			t.Fatalf("setting the frame of %q: %v", movie.title.Title, err)
		}
	}
	for _, series := range []struct {
		title library.Series
		frame string
	}{
		{c.series, c.sharedFrame},
		{c.hiddenSeries, c.hiddenSeriesFrame},
	} {
		series.title.ImageID = new(series.frame)
		if _, err := c.db.Series().Upsert(ctx, series.title); err != nil {
			t.Fatalf("setting the frame of %q: %v", series.title.Title, err)
		}
	}
	hiddenEpisode := c.hiddenEpisode
	hiddenEpisode.ImageID = new(c.hiddenEpisodeFrame)
	if _, err := storagetest.UpsertEpisode(ctx, c.db, hiddenEpisode); err != nil {
		t.Fatalf("setting the frame of %q: %v", hiddenEpisode.Title, err)
	}
	// The second carrier of sharedFrame, under the dropped film root, so that
	// one frame has a configured owner and a dropped one.
	seedMovie(t, c.db, droppedRoot(t, c.splitCatalog, library.TypeMovie),
		library.Movie{Title: "Nosferatu", ImageID: new(c.sharedFrame)})

	seedTracks(t, c.db, c.movie.MediaFileID, nil,
		[]library.SubtitleTrack{{Index: 2, Codec: new("subrip"), Language: new("de"), WebVTTName: new(c.movieTrack)}})
	seedTracks(t, c.db, c.hiddenMovie.MediaFileID, nil,
		[]library.SubtitleTrack{{Index: 2, Codec: new("subrip"), Language: new("de"), WebVTTName: new(c.hiddenMovieTrack)}})
	seedSidecars(t, c.db, []library.SidecarSubtitle{
		{MediaFileID: c.episode.MediaFileID, RelativePath: "Dark/Geheimnisse.de.srt", Codec: "subrip", WebVTTName: new(c.episodeSidecar)},
		{MediaFileID: c.hiddenEpisode.MediaFileID, RelativePath: "Derrick/Waldweg.de.srt", Codec: "subrip", WebVTTName: new(c.hiddenEpisodeSidecar)},
	})

	for _, frame := range []string{c.movieFrame, c.sharedFrame, c.hiddenMovieFrame, c.hiddenSeriesFrame, c.hiddenEpisodeFrame} {
		if err := os.WriteFile(filepath.Join(c.thumbnailDir, frame+thumbnailExtension), fakeThumbnail, 0o600); err != nil {
			t.Fatalf("writing the cached frame %q: %v", frame, err)
		}
	}
	for _, name := range []string{c.movieTrack, c.hiddenMovieTrack, c.episodeSidecar, c.hiddenEpisodeSidecar} {
		if err := os.WriteFile(filepath.Join(c.subtitleDir, name+subtitleExtension), fakeSubtitle, 0o600); err != nil {
			t.Fatalf("writing the cached subtitle %q: %v", name, err)
		}
	}
	return c
}

// droppedRoot returns the dropped root of the given kind as the index holds it.
func droppedRoot(t *testing.T, c splitCatalog, kind library.Type) library.Library {
	t.Helper()

	synced, err := c.db.Libraries().List(t.Context())
	if err != nil {
		t.Fatalf("listing the synced roots: %v", err)
	}
	for _, root := range synced {
		if root.Type == kind && slices.Contains(c.dropped, root.ID) {
			return root
		}
	}
	t.Fatalf("the index holds no dropped %s root", kind)
	return library.Library{}
}

// newCachedHandler builds a server over c's index and caches, configured with
// the roots libraryIDs names.
func newCachedHandler(t *testing.T, c cachedCatalog, libraryIDs []string) http.Handler {
	t.Helper()

	return newHandler(t, api.Options{
		DB:           c.db,
		LibraryIDs:   libraryIDs,
		ThumbnailDir: c.thumbnailDir,
		SubtitleDir:  c.subtitleDir,
	})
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

	t.Run("continue-watching leaves out the next episode of a series under a dropped root", func(t *testing.T) {
		// Attributes checked: the identifiers listContinueWatching returns and
		// its Total with only the kept root configured, and the identifiers once
		// both roots are.
		t.Parallel()

		db := openIndex(t)
		serien := seedRoot(t, db, "Serien", library.TypeSeries)
		oldSeries := seedRoot(t, db, "Altserien", library.TypeSeries)

		// One series under each root, its first episode finished, so each moves
		// on to its second — which streaming would refuse under the dropped one.
		nextAfterFinished := func(root library.Library, title string) library.Episode {
			series := seedSeries(t, db, root, title)
			season := seedSeason(t, db, series, 1, library.NumberingSeasonRelative)
			first := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 1, Title: "Folge 1"})
			next := seedEpisode(t, db, root, season, library.Episode{EpisodeNumber: 2, Title: "Folge 2"})
			seedProgress(t, db, library.ItemEpisode, first.ID, defaultRuntime, true)
			return next
		}
		visibleNext := nextAfterFinished(serien, "Dark")
		hiddenNext := nextAfterFinished(oldSeries, "Derrick")

		handler := newHandler(t, api.Options{DB: db, LibraryIDs: []string{serien.ID}})
		var watching gen.ContinueWatchingList
		decodeJSON(t, do(t, handler, http.MethodGet, "/api/v1/continue-watching"), &watching)
		if got, want := watchingIDs(watching), []string{visibleNext.ID}; !slices.Equal(got, want) {
			t.Errorf("listContinueWatching returned %v, want only %v — %q is under a root this boot "+
				"was not configured with", got, want, hiddenNext.ID)
		}
		if watching.Total != 1 {
			t.Errorf("ContinueWatchingList.Total = %d, want 1", watching.Total)
		}

		// The same index with both roots configured lists both, so the one left
		// out above was left out for its root and not for want of a next episode.
		restored := newHandler(t, api.Options{DB: db, LibraryIDs: []string{serien.ID, oldSeries.ID}})
		var both gen.ContinueWatchingList
		decodeJSON(t, do(t, restored, http.MethodGet, "/api/v1/continue-watching"), &both)
		got := watchingIDs(both)
		slices.Sort(got)
		want := []string{visibleNext.ID, hiddenNext.ID}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("with both roots configured listContinueWatching returned %v, want %v", got, want)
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

	t.Run("a frame only hidden titles carry is not served", func(t *testing.T) {
		t.Parallel()

		c := seedCachedCatalog(t)
		handler := newCachedHandler(t, c, c.configured)
		miss := fetchImage(t, handler, c.missingFrame, nil)
		if miss.Code != http.StatusNotFound {
			t.Fatalf("GET a frame nothing names = %d, want %d (body: %s)", miss.Code, http.StatusNotFound, miss.Body)
		}

		hidden := []struct {
			name string
			// frame is the identifier asked for.
			frame string
		}{
			{"a hidden movie's frame", c.hiddenMovieFrame},
			{"a hidden series' frame", c.hiddenSeriesFrame},
			{"a hidden episode's frame", c.hiddenEpisodeFrame},
		}
		for _, tc := range hidden {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, and the raw body against
				// the well-formed miss.
				rec := fetchImage(t, handler, tc.frame, nil)
				if rec.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want %d — every title carrying it is under a dropped root, "+
						"and getImage takes no credential", tc.name, rec.Code, http.StatusNotFound)
				}
				// Byte for byte, so that a caller holding a recorded id cannot
				// tell a frame it may not see from one that was never cached.
				if rec.Body.String() != miss.Body.String() {
					t.Errorf("the hidden frame's body is %q, want the well-formed miss's %q", rec.Body, miss.Body)
				}
			})
		}

		visible := []struct {
			name string
			// frame is the identifier asked for.
			frame string
		}{
			{"the visible movie's frame", c.movieFrame},
			{"a frame a visible series shares with a hidden film", c.sharedFrame},
		}
		for _, tc := range visible {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and the body against the
				// cached bytes.
				rec := fetchImage(t, handler, tc.frame, nil)
				if rec.Code != http.StatusOK {
					t.Errorf("GET %s = %d, want %d — a configured root owns it (body: %s)",
						tc.name, rec.Code, http.StatusOK, rec.Body)
				}
				if !bytes.Equal(rec.Body.Bytes(), fakeThumbnail) {
					t.Errorf("the body is %q, want the cached frame's own bytes", rec.Body.Bytes())
				}
			})
		}
	})

	t.Run("a subtitle of a hidden file is not served", func(t *testing.T) {
		t.Parallel()

		c := seedCachedCatalog(t)
		handler := newCachedHandler(t, c, c.configured)
		miss := fetchSubtitle(t, handler, c.missingSubtitle, nil)
		if miss.Code != http.StatusNotFound {
			t.Fatalf("GET a subtitle nothing names = %d, want %d (body: %s)", miss.Code, http.StatusNotFound, miss.Body)
		}

		hidden := []struct {
			name string
			// subtitle is the identifier asked for.
			subtitle string
		}{
			{"a hidden film's embedded track", c.hiddenMovieTrack},
			{"a hidden episode's sidecar", c.hiddenEpisodeSidecar},
		}
		for _, tc := range hidden {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, and the raw body against
				// the well-formed miss.
				rec := fetchSubtitle(t, handler, tc.subtitle, nil)
				if rec.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want %d — its file is under a dropped root",
						tc.name, rec.Code, http.StatusNotFound)
				}
				if rec.Body.String() != miss.Body.String() {
					t.Errorf("the hidden subtitle's body is %q, want the well-formed miss's %q", rec.Body, miss.Body)
				}
			})
		}

		visible := []struct {
			name string
			// subtitle is the identifier asked for.
			subtitle string
		}{
			{"a visible film's embedded track", c.movieTrack},
			{"a visible episode's sidecar", c.episodeSidecar},
		}
		for _, tc := range visible {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and the body against the
				// cached bytes.
				rec := fetchSubtitle(t, handler, tc.subtitle, nil)
				if rec.Code != http.StatusOK {
					t.Errorf("GET %s = %d, want %d — a configured root owns it (body: %s)",
						tc.name, rec.Code, http.StatusOK, rec.Body)
				}
				if !bytes.Equal(rec.Body.Bytes(), fakeSubtitle) {
					t.Errorf("the body is %q, want the cached file's own bytes", rec.Body.Bytes())
				}
			})
		}
	})

	t.Run("configuring the root again serves its frames and subtitles again", func(t *testing.T) {
		// Attributes checked: the status code of getImage and getSubtitle for a
		// hidden frame and a hidden subtitle once their roots are configured.
		t.Parallel()

		c := seedCachedCatalog(t)
		restored := newCachedHandler(t, c, append(slices.Clone(c.configured), c.dropped...))

		if rec := fetchImage(t, restored, c.hiddenEpisodeFrame, nil); rec.Code != http.StatusOK {
			t.Errorf("GET the restored episode's frame = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		if rec := fetchSubtitle(t, restored, c.hiddenMovieTrack, nil); rec.Code != http.StatusOK {
			t.Errorf("GET the restored film's subtitle = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
	})
}
