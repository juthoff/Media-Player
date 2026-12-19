// Tests for the image internal/api's listSeries and getSeries put on a series:
// the cover of the season the household is currently watching, falling back to
// the series' own stored image (#86).
//
// The rule under test, as the scenarios below read it:
//   - The current season is the lowest-numbered regular season (number >= 1)
//     with a playable episode — its media file not tombstoned — that the
//     household has not completed. Once every playable regular episode is
//     completed, it is the highest-numbered regular season with a playable
//     episode. Season 0, the specials, never counts and is never chosen.
//   - The series' imageId is that season's cover (library.Season.ImageID) when
//     the season row has one, and otherwise the series' stored image
//     (library.Series.ImageID), as before #86.
//
// Every scenario seeds a fresh, migrated SQLite index through the same
// repositories the scanner writes with, and asserts on the `imageId` key of the
// decoded wire object, so that its absence is checked rather than read as an
// empty string. Each image id is minted the way a scan mints one, and every id
// in a row is distinct, so a failure names which image came back: the stored
// image, or which season's cover.
//
// Current season — TestSeriesCurrentSeasonCover. Each row checks the `imageId`
// of the series' listSeries item and of its getSeries body, and that the two
// agree:
//  1. nothing watched — season 1's cover
//  2. season 1 part-watched, its other episode started — season 1's cover
//  3. season 1 part-watched, its other episode untouched — season 1's cover
//  4. an unfinished position near the end does not count as watched — season
//     1's cover, for a position past the completion threshold whose row says
//     completed = false
//  5. every season 1 episode completed — season 2's cover
//  6. every episode of both seasons completed — season 2's cover, the
//     highest-numbered regular season
//  7. the current season has no cover — the stored image (guard: passes today)
//  8. season 1's only unwatched episode has a tombstoned file — season 2's cover
//  9. a season whose every file is tombstoned is skipped on the way up — season
//     3's cover, with season 1 completed and season 2 holding only tombstoned
//     episodes
//  10. everything completed and the highest season's only file tombstoned —
//     season 2's cover, the highest season that still has a playable episode
//  11. seasons written highest first — season 1's cover, so the lowest number
//     wins rather than the first row written
//  12. unwatched specials with a cover, nothing regular watched — season 1's
//     cover, never the specials'
//  13. unwatched specials with a cover, every regular episode completed —
//     season 2's cover, never the specials'
//  14. a series with only specials — the stored image (guard: passes today)
//  15. no stored image and a current-season cover — that cover
//  16. no stored image and no cover anywhere — `imageId` absent from both
//     responses (guard: passes today)
//
// Per series — TestSeriesCurrentSeasonCoverPerSeries:
//  17. two series in one list each get their own season's cover — checks: the
//     `imageId` of each listSeries item and of each getSeries body, for one
//     series whose first season is finished and one untouched
//  18. a film's image is unaffected — checks: the `imageId` of the listMovies
//     item and of the getMovie body (guard: passes today)
//
// Portrait poster — TestSeriesCurrentSeasonPoster (#86). A series also carries
// `posterImageId`, the portrait picture of a portrait series card: the current
// season's portrait poster (library.Season.PosterID) when that season has one,
// else the series row's stored one (library.Series.PosterID), else the key is
// absent. The current season is chosen as for `imageId`, and `imageId` keeps
// its own rule. Each row checks the `posterImageId` and the `imageId` of the
// listSeries item and of the getSeries body, and that list and detail agree:
//  19. nothing watched — season 1's poster; season 1's cover
//  20. every season 1 episode completed — season 2's poster; season 2's cover
//  21. every episode completed — season 2's poster, the highest regular season
//  22. unwatched specials with a poster, nothing regular watched — season 1's
//     poster, never the specials'
//  23. unwatched specials with a poster, every regular episode completed —
//     season 2's poster, never the specials'
//  24. the current season has a cover and no poster — the stored poster;
//     season 1's cover
//  25. the current season has a poster and no cover — season 1's poster; the
//     stored image
//  26. the current season has neither — the stored poster and the stored image
//  27. no stored poster and none on the current season — `posterImageId`
//     absent; season 1's cover
//  28. a series with only specials — the stored poster
//  29. no stored poster and a current-season poster — that poster
//  30. season 1's only unwatched episode has a tombstoned file — season 2's
//     poster
//
// Per series — TestSeriesCurrentSeasonPosterPerSeries:
//  31. two series in one list each get their own season's poster — checks: the
//     `posterImageId` of each listSeries item and getSeries body
//
// Out of scope:
//   - A search operation. The contract defines none (contracts/openapi.yaml
//     has no search path); the PWA searches the listSeries response it already
//     holds, so pinning listSeries pins what search shows.
//   - Positions recorded by a profile other than the household's. Every
//     request resolves to library.HouseholdUserID today and the index holds no
//     second profile to seed one against.
//   - Storage failing mid-request. catalog_test.go owns the 500 paths of both
//     operations; a read #86 adds would be another row there, once it exists.
//   - Authentication. auth_test.go covers which credential each route demands;
//     these requests carry it through the harness.
//   - The generated gen.SeriesSummary and series detail types gaining
//     PosterImageId: the contract change regenerates them, and these
//     scenarios read the wire JSON as a map, so they hold whatever the
//     generated code calls the field.
package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// watchState is what the household has done with one seeded episode, and
// whether its file is still there to play.
type watchState int

const (
	// untouched is an episode with no recorded position.
	untouched watchState = iota
	// started is an episode with a position early on, not completed.
	started
	// nearlyDone is an episode with a position past the completion threshold
	// whose stored row still says completed = false.
	nearlyDone
	// finished is an episode the household has completed.
	finished
	// gone is an untouched episode whose media file a scan has tombstoned.
	gone
	// goneFinished is a completed episode whose media file a scan has
	// tombstoned.
	goneFinished
)

// coverSeason describes one season of a seeded series.
type coverSeason struct {
	// number is the season number; 0 is the specials.
	number int
	// cover is whether the season row carries a cover of its own.
	cover bool
	// poster is whether the season row carries a portrait poster of its own
	// (library.Season.PosterID, #86).
	poster bool
	// episodes is what the household has done with each of the season's
	// episodes, in episode-number order.
	episodes []watchState
}

// coverSeries is a series seeded for these scenarios, with the image ids it was
// given so a scenario can say which one it expects.
type coverSeries struct {
	// series is the stored series row.
	series library.Series
	// stored is the series' own image id, or "" when it was given none.
	stored string
	// covers is each season's cover id by season number, for the seasons given
	// one.
	covers map[int]string
	// storedPoster is the series' own portrait poster id, or "" when it was
	// given none.
	storedPoster string
	// posters is each season's portrait poster id by season number, for the
	// seasons given one.
	posters map[int]string
}

// seedCoverSeries writes a series under root with the given stored image and
// seasons, records each episode's watch state for the household, and tombstones
// the files of the episodes marked gone. It is seedPosteredSeries for a series
// with no portrait poster of its own.
func seedCoverSeries(t *testing.T, db *storage.DB, root library.Library, title string, storedImage bool, seasons []coverSeason) coverSeries {
	t.Helper()

	return seedPosteredSeries(t, db, root, title, storedImage, false, seasons)
}

// seedPosteredSeries writes a series under root with the given stored image,
// stored portrait poster and seasons, records each episode's watch state for
// the household, and tombstones the files of the episodes marked gone.
//
// Seasons are written in the order given, so a scenario can write them highest
// first. The series and season rows are written straight through their
// repositories rather than through seedSeries and seedSeason, because neither
// helper takes an image.
func seedPosteredSeries(t *testing.T, db *storage.DB, root library.Library, title string,
	storedImage, storedPoster bool, seasons []coverSeason) coverSeries {
	t.Helper()

	seeded := coverSeries{covers: map[int]string{}, posters: map[int]string{}}
	row := library.Series{LibraryID: root.ID, FolderName: title, Title: title}
	if storedImage {
		seeded.stored = mintedImageID(t)
		row.ImageID = new(seeded.stored)
	}
	if storedPoster {
		seeded.storedPoster = mintedImageID(t)
		row.PosterID = new(seeded.storedPoster)
	}
	series, err := db.Series().Upsert(t.Context(), row)
	if err != nil {
		t.Fatalf("writing the series %q: %v", title, err)
	}
	seeded.series = series

	for _, spec := range seasons {
		season := library.Season{
			SeriesID:      series.ID,
			Number:        spec.number,
			FolderName:    fmt.Sprintf("Staffel %02d", spec.number),
			NumberingMode: library.NumberingSeasonRelative,
		}
		if spec.cover {
			seeded.covers[spec.number] = mintedImageID(t)
			season.ImageID = new(seeded.covers[spec.number])
		}
		if spec.poster {
			seeded.posters[spec.number] = mintedImageID(t)
			season.PosterID = new(seeded.posters[spec.number])
		}
		stored, err := db.Seasons().Upsert(t.Context(), season)
		if err != nil {
			t.Fatalf("writing season %d of %q: %v", spec.number, title, err)
		}

		for i, state := range spec.episodes {
			episode := seedEpisode(t, db, root, stored, library.Episode{
				EpisodeNumber: i + 1,
				Title:         fmt.Sprintf("S%02dE%02d", spec.number, i+1),
			})
			switch state {
			case untouched, gone:
			case started:
				seedProgress(t, db, library.ItemEpisode, episode.ID, 600, false)
			case nearlyDone:
				seedProgress(t, db, library.ItemEpisode, episode.ID, 5300, false)
			case finished, goneFinished:
				seedProgress(t, db, library.ItemEpisode, episode.ID, defaultRuntime, true)
			}
			if state == gone || state == goneFinished {
				tombstone(t, db, episode.MediaFileID)
			}
		}
	}
	return seeded
}

// expected resolves a scenario's label for an image — "stored", "cover N" or
// "none" — to the id it stands for, with "" meaning no imageId at all.
func (s coverSeries) expected(t *testing.T, label string) string {
	t.Helper()

	if label == "none" {
		return ""
	}
	if label == "stored" {
		if s.stored == "" {
			t.Fatalf("the scenario expects the stored image of %q, which was given none", s.series.Title)
		}
		return s.stored
	}
	var number int
	if _, err := fmt.Sscanf(label, "cover %d", &number); err != nil {
		t.Fatalf("unreadable expectation %q: %v", label, err)
	}
	id, ok := s.covers[number]
	if !ok {
		t.Fatalf("the scenario expects season %d's cover of %q, which was given none", number, s.series.Title)
	}
	return id
}

// describe names which of the series' images an id is, so a failure reads as
// "the stored image" or "season 1's cover" rather than as two opaque ids.
func (s coverSeries) describe(id string) string {
	if id == "" {
		return "no imageId"
	}
	if id == s.stored {
		return fmt.Sprintf("the series' stored image (%s)", id)
	}
	for number, cover := range s.covers {
		if cover == id {
			return fmt.Sprintf("season %d's cover (%s)", number, id)
		}
	}
	if id == s.storedPoster {
		return fmt.Sprintf("the series' stored portrait poster (%s)", id)
	}
	for number, poster := range s.posters {
		if poster == id {
			return fmt.Sprintf("season %d's portrait poster (%s)", number, id)
		}
	}
	return fmt.Sprintf("an image of no seeded row (%s)", id)
}

// expectedPoster resolves a scenario's label for a portrait poster — "stored
// poster", "poster N" or "none" — to the id it stands for, with "" meaning no
// posterImageId at all.
func (s coverSeries) expectedPoster(t *testing.T, label string) string {
	t.Helper()

	switch label {
	case "none":
		return ""
	case "stored poster":
		if s.storedPoster == "" {
			t.Fatalf("the scenario expects the stored poster of %q, which was given none", s.series.Title)
		}
		return s.storedPoster
	}
	var number int
	if _, err := fmt.Sscanf(label, "poster %d", &number); err != nil {
		t.Fatalf("unreadable expectation %q: %v", label, err)
	}
	id, ok := s.posters[number]
	if !ok {
		t.Fatalf("the scenario expects season %d's poster of %q, which was given none", number, s.series.Title)
	}
	return id
}

// posterKey is the wire name of a series' portrait picture (#86).
const posterKey = "posterImageId"

// stringKeyOf returns the value of key in a decoded wire object, or "" when the
// key is absent, failing the test when it is present as anything but a string.
func stringKeyOf(t *testing.T, object map[string]any, key, where string) string {
	t.Helper()

	value, present := object[key]
	if !present {
		return ""
	}
	id, isString := value.(string)
	if !isString {
		t.Fatalf("%s carries %s %#v, want a string or no key at all", where, key, value)
	}
	return id
}

// listedSeries returns the listSeries item for one series, decoded, failing
// the test when the series is not in the list.
func listedSeries(t *testing.T, handler http.Handler, seriesID string) map[string]any {
	t.Helper()

	rec := do(t, handler, http.MethodGet, "/api/v1/series")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/series = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	for _, raw := range arrayAt(t, decodeObject(t, rec), "items") {
		item, isObject := raw.(map[string]any)
		if !isObject {
			t.Fatalf("a listSeries item is %#v, want an object", raw)
		}
		if item["id"] == seriesID {
			return item
		}
	}
	t.Fatalf("listSeries does not carry the series %q", seriesID)
	return nil
}

// detailSeries returns the getSeries body for one series, decoded.
func detailSeries(t *testing.T, handler http.Handler, seriesID string) map[string]any {
	t.Helper()

	rec := do(t, handler, http.MethodGet, "/api/v1/series/"+seriesID)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/series/%s = %d, want %d (body: %s)", seriesID, rec.Code, http.StatusOK, rec.Body.String())
	}
	return decodeObject(t, rec)
}

// assertSeriesKey checks that listSeries and getSeries both serve want under
// key for the series, and that they agree with each other.
func assertSeriesKey(t *testing.T, handler http.Handler, seeded coverSeries, key, want string) {
	t.Helper()

	listed := stringKeyOf(t, listedSeries(t, handler, seeded.series.ID), key, "the listSeries item")
	detail := stringKeyOf(t, detailSeries(t, handler, seeded.series.ID), key, "the getSeries body")
	if listed != want {
		t.Errorf("listSeries serves %q with %s %s, want %s", seeded.series.Title, key,
			seeded.describe(listed), seeded.describe(want))
	}
	if detail != want {
		t.Errorf("getSeries serves %q with %s %s, want %s", seeded.series.Title, key,
			seeded.describe(detail), seeded.describe(want))
	}
	if listed != detail {
		t.Errorf("listSeries serves %q with %s %s and getSeries with %s; the two must agree",
			seeded.series.Title, key, seeded.describe(listed), seeded.describe(detail))
	}
}

// imageIDOf returns the `imageId` of a decoded wire object, or "" when the key
// is absent, failing the test when it is present as anything but a string.
func imageIDOf(t *testing.T, object map[string]any, where string) string {
	t.Helper()

	value, present := object["imageId"]
	if !present {
		return ""
	}
	id, isString := value.(string)
	if !isString {
		t.Fatalf("%s carries imageId %#v, want a string or no key at all", where, value)
	}
	return id
}

// listedImageID returns the `imageId` listSeries serves for one series, failing
// the test when the series is not in the list.
func listedImageID(t *testing.T, handler http.Handler, seriesID string) string {
	t.Helper()

	rec := do(t, handler, http.MethodGet, "/api/v1/series")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/series = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	for _, raw := range arrayAt(t, decodeObject(t, rec), "items") {
		item, isObject := raw.(map[string]any)
		if !isObject {
			t.Fatalf("a listSeries item is %#v, want an object", raw)
		}
		if item["id"] == seriesID {
			return imageIDOf(t, item, "the listSeries item")
		}
	}
	t.Fatalf("listSeries does not carry the series %q", seriesID)
	return ""
}

// detailImageID returns the `imageId` getSeries serves for one series.
func detailImageID(t *testing.T, handler http.Handler, seriesID string) string {
	t.Helper()

	rec := do(t, handler, http.MethodGet, "/api/v1/series/"+seriesID)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/series/%s = %d, want %d (body: %s)", seriesID, rec.Code, http.StatusOK, rec.Body.String())
	}
	return imageIDOf(t, decodeObject(t, rec), "the getSeries body")
}

// assertSeriesImage checks that listSeries and getSeries both serve want as the
// series' imageId, and that they agree with each other.
func assertSeriesImage(t *testing.T, handler http.Handler, seeded coverSeries, want string) {
	t.Helper()

	listed := listedImageID(t, handler, seeded.series.ID)
	detail := detailImageID(t, handler, seeded.series.ID)
	if listed != want {
		t.Errorf("listSeries serves %q with %s, want %s", seeded.series.Title, seeded.describe(listed), seeded.describe(want))
	}
	if detail != want {
		t.Errorf("getSeries serves %q with %s, want %s", seeded.series.Title, seeded.describe(detail), seeded.describe(want))
	}
	if listed != detail {
		t.Errorf("listSeries serves %q with %s and getSeries with %s; the two must agree",
			seeded.series.Title, seeded.describe(listed), seeded.describe(detail))
	}
}

// TestSeriesCurrentSeasonCover checks which image a series is served with,
// season by season as the household watches it. See the file header for the
// scenario list.
func TestSeriesCurrentSeasonCover(t *testing.T) {
	t.Parallel()

	rows := []struct {
		// name is the scenario, as the file header lists it.
		name string
		// storedImage is whether the series row carries an image of its own.
		storedImage bool
		// seasons is the series' seasons, in the order they are written.
		seasons []coverSeason
		// want is the image both responses must carry: "stored", "cover N" or
		// "none".
		want string
	}{
		{
			name:        "nothing watched",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{untouched, untouched}},
				{number: 2, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "cover 1",
		},
		{
			name:        "season 1 part-watched, its other episode started",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished, started}},
				{number: 2, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "cover 1",
		},
		{
			name:        "season 1 part-watched, its other episode untouched",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished, untouched}},
				{number: 2, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "cover 1",
		},
		{
			name:        "an unfinished position near the end does not count as watched",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished, nearlyDone}},
				{number: 2, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "cover 1",
		},
		{
			name:        "every season 1 episode completed",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished, finished}},
				{number: 2, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "cover 2",
		},
		{
			name:        "every episode of both seasons completed",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished, finished}},
				{number: 2, cover: true, episodes: []watchState{finished, finished}},
			},
			want: "cover 2",
		},
		{
			name:        "the current season has no cover",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished, finished}},
				{number: 2, cover: false, episodes: []watchState{untouched, untouched}},
			},
			want: "stored",
		},
		{
			name:        "season 1's only unwatched episode has a tombstoned file",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished, gone}},
				{number: 2, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "cover 2",
		},
		{
			name:        "a season whose every file is tombstoned is skipped on the way up",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished}},
				{number: 2, cover: true, episodes: []watchState{gone, gone}},
				{number: 3, cover: true, episodes: []watchState{untouched}},
			},
			want: "cover 3",
		},
		{
			name:        "everything completed and the highest season's only file tombstoned",
			storedImage: true,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{finished}},
				{number: 2, cover: true, episodes: []watchState{finished}},
				{number: 3, cover: true, episodes: []watchState{goneFinished}},
			},
			want: "cover 2",
		},
		{
			name:        "seasons written highest first",
			storedImage: true,
			seasons: []coverSeason{
				{number: 3, cover: true, episodes: []watchState{untouched}},
				{number: 2, cover: true, episodes: []watchState{untouched}},
				{number: 1, cover: true, episodes: []watchState{untouched}},
			},
			want: "cover 1",
		},
		{
			name:        "unwatched specials with a cover, nothing regular watched",
			storedImage: true,
			seasons: []coverSeason{
				{number: 0, cover: true, episodes: []watchState{untouched}},
				{number: 1, cover: true, episodes: []watchState{untouched, untouched}},
				{number: 2, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "cover 1",
		},
		{
			name:        "unwatched specials with a cover, every regular episode completed",
			storedImage: true,
			seasons: []coverSeason{
				{number: 0, cover: true, episodes: []watchState{untouched}},
				{number: 1, cover: true, episodes: []watchState{finished, finished}},
				{number: 2, cover: true, episodes: []watchState{finished, finished}},
			},
			want: "cover 2",
		},
		{
			name:        "a series with only specials",
			storedImage: true,
			seasons: []coverSeason{
				{number: 0, cover: true, episodes: []watchState{untouched, untouched}},
			},
			want: "stored",
		},
		{
			name:        "no stored image and a current-season cover",
			storedImage: false,
			seasons: []coverSeason{
				{number: 1, cover: true, episodes: []watchState{untouched}},
			},
			want: "cover 1",
		},
		{
			name:        "no stored image and no cover anywhere",
			storedImage: false,
			seasons: []coverSeason{
				{number: 1, cover: false, episodes: []watchState{untouched}},
			},
			want: "none",
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			// Attributes checked: the `imageId` of the listSeries item and of the
			// getSeries body, and that the two agree.
			t.Parallel()

			handler, db := newIndexedHandler(t)
			// Synced before the first request, which is when the harness reads
			// the configured roots.
			root := seedRoot(t, db, "Serien", library.TypeSeries)
			seeded := seedCoverSeries(t, db, root, "Dark", row.storedImage, row.seasons)

			assertSeriesImage(t, handler, seeded, seeded.expected(t, row.want))
		})
	}
}

// TestSeriesCurrentSeasonCoverPerSeries checks that each series in one index
// is answered from its own seasons and positions, and that a film's image is
// left alone. See the file header for the scenario list.
func TestSeriesCurrentSeasonCoverPerSeries(t *testing.T) {
	t.Parallel()

	t.Run("two series in one list each get their own season's cover", func(t *testing.T) {
		// Attributes checked: the `imageId` of each series' listSeries item and
		// getSeries body.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		root := seedRoot(t, db, "Serien", library.TypeSeries)
		// One series finished its first season and one untouched, so a reading
		// that took another series' positions, or the first series' answer for
		// both, picks the wrong season for at least one of them.
		finishedFirst := seedCoverSeries(t, db, root, "Dark", true, []coverSeason{
			{number: 1, cover: true, episodes: []watchState{finished, finished}},
			{number: 2, cover: true, episodes: []watchState{untouched}},
		})
		untouchedSeries := seedCoverSeries(t, db, root, "Babylon Berlin", true, []coverSeason{
			{number: 1, cover: true, episodes: []watchState{untouched, untouched}},
			{number: 2, cover: true, episodes: []watchState{untouched}},
		})

		assertSeriesImage(t, handler, finishedFirst, finishedFirst.expected(t, "cover 2"))
		assertSeriesImage(t, handler, untouchedSeries, untouchedSeries.expected(t, "cover 1"))
	})

	t.Run("a film's image is unaffected", func(t *testing.T) {
		// Attributes checked: the `imageId` of the listMovies item and of the
		// getMovie body.
		t.Parallel()

		handler, db := newIndexedHandler(t)
		films := seedRoot(t, db, "Filme", library.TypeMovie)
		serien := seedRoot(t, db, "Serien", library.TypeSeries)
		frame := mintedImageID(t)
		movie := seedMovie(t, db, films, library.Movie{Title: "Casablanca", ImageID: new(frame)})
		seedProgress(t, db, library.ItemMovie, movie.ID, defaultRuntime, true)
		seedCoverSeries(t, db, serien, "Dark", true, []coverSeason{
			{number: 1, cover: true, episodes: []watchState{untouched}},
		})

		list := do(t, handler, http.MethodGet, "/api/v1/movies")
		if list.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/movies = %d, want %d", list.Code, http.StatusOK)
		}
		items := arrayAt(t, decodeObject(t, list), "items")
		if len(items) != 1 {
			t.Fatalf("listMovies carries %d items, want 1", len(items))
		}
		item, isObject := items[0].(map[string]any)
		if !isObject {
			t.Fatalf("the listMovies item is %#v, want an object", items[0])
		}
		if got := imageIDOf(t, item, "the listMovies item"); got != frame {
			t.Errorf("listMovies serves the film with imageId %q, want its own frame %q", got, frame)
		}

		detail := do(t, handler, http.MethodGet, "/api/v1/movies/"+movie.ID)
		if detail.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/movies/%s = %d, want %d", movie.ID, detail.Code, http.StatusOK)
		}
		if got := imageIDOf(t, decodeObject(t, detail), "the getMovie body"); got != frame {
			t.Errorf("getMovie serves the film with imageId %q, want its own frame %q", got, frame)
		}
	})
}

// TestSeriesCurrentSeasonPoster checks which portrait poster a series is served
// with, season by season as the household watches it, and that its imageId is
// left to its own rule (#86). See the file header's scenarios 19 to 30.
func TestSeriesCurrentSeasonPoster(t *testing.T) {
	t.Parallel()

	rows := []struct {
		// name is the scenario, as the file header lists it.
		name string
		// storedImage is whether the series row carries an image of its own.
		storedImage bool
		// storedPoster is whether the series row carries a portrait poster of
		// its own.
		storedPoster bool
		// seasons is the series' seasons, in the order they are written.
		seasons []coverSeason
		// wantPoster is the posterImageId both responses must carry: "stored
		// poster", "poster N" or "none".
		wantPoster string
		// wantImage is the imageId both responses must carry: "stored",
		// "cover N" or "none".
		wantImage string
	}{
		{
			name:         "nothing watched",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 1, cover: true, poster: true, episodes: []watchState{untouched, untouched}},
				{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "poster 1",
			wantImage:  "cover 1",
		},
		{
			name:         "every season 1 episode completed",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 1, cover: true, poster: true, episodes: []watchState{finished, finished}},
				{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "poster 2",
			wantImage:  "cover 2",
		},
		{
			name:         "every episode completed",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 1, cover: true, poster: true, episodes: []watchState{finished}},
				{number: 2, cover: true, poster: true, episodes: []watchState{finished}},
			},
			wantPoster: "poster 2",
			wantImage:  "cover 2",
		},
		{
			name:         "unwatched specials with a poster, nothing regular watched",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 0, cover: true, poster: true, episodes: []watchState{untouched}},
				{number: 1, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "poster 1",
			wantImage:  "cover 1",
		},
		{
			name:         "unwatched specials with a poster, every regular episode completed",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 0, cover: true, poster: true, episodes: []watchState{untouched}},
				{number: 1, cover: true, poster: true, episodes: []watchState{finished}},
				{number: 2, cover: true, poster: true, episodes: []watchState{finished}},
			},
			wantPoster: "poster 2",
			wantImage:  "cover 2",
		},
		{
			name:         "the current season has a cover and no poster",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 1, cover: true, poster: false, episodes: []watchState{untouched}},
				{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "stored poster",
			wantImage:  "cover 1",
		},
		{
			name:         "the current season has a poster and no cover",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 1, cover: false, poster: true, episodes: []watchState{untouched}},
				{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "poster 1",
			wantImage:  "stored",
		},
		{
			name:         "the current season has neither",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 1, cover: false, poster: false, episodes: []watchState{untouched}},
				{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "stored poster",
			wantImage:  "stored",
		},
		{
			// A guard that passes today: nothing to serve means no key.
			name:         "no stored poster and none on the current season",
			storedImage:  true,
			storedPoster: false,
			seasons: []coverSeason{
				{number: 1, cover: true, poster: false, episodes: []watchState{untouched}},
			},
			wantPoster: "none",
			wantImage:  "cover 1",
		},
		{
			name:         "a series with only specials",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 0, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "stored poster",
			wantImage:  "stored",
		},
		{
			name:         "no stored poster and a current-season poster",
			storedImage:  false,
			storedPoster: false,
			seasons: []coverSeason{
				{number: 1, cover: false, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "poster 1",
			wantImage:  "none",
		},
		{
			name:         "season 1's only unwatched episode has a tombstoned file",
			storedImage:  true,
			storedPoster: true,
			seasons: []coverSeason{
				{number: 1, cover: true, poster: true, episodes: []watchState{finished, gone}},
				{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
			},
			wantPoster: "poster 2",
			wantImage:  "cover 2",
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			// Attributes checked: the `posterImageId` and `imageId` of the
			// listSeries item and of the getSeries body, and that each pair
			// agrees.
			t.Parallel()

			handler, db := newIndexedHandler(t)
			root := seedRoot(t, db, "Serien", library.TypeSeries)
			seeded := seedPosteredSeries(t, db, root, "Dark", row.storedImage, row.storedPoster, row.seasons)

			assertSeriesKey(t, handler, seeded, posterKey, seeded.expectedPoster(t, row.wantPoster))
			assertSeriesKey(t, handler, seeded, "imageId", seeded.expected(t, row.wantImage))
		})
	}
}

// TestSeriesCurrentSeasonPosterPerSeries checks that each series in one index
// is served its own season's portrait poster. See the file header's scenario
// 31.
func TestSeriesCurrentSeasonPosterPerSeries(t *testing.T) {
	// Attributes checked: the `posterImageId` of each series' listSeries item
	// and getSeries body.
	t.Parallel()

	handler, db := newIndexedHandler(t)
	root := seedRoot(t, db, "Serien", library.TypeSeries)
	// One series finished its first season and one untouched, so an answer
	// that took another series' positions picks the wrong season for one.
	finishedFirst := seedPosteredSeries(t, db, root, "Dark", true, true, []coverSeason{
		{number: 1, cover: true, poster: true, episodes: []watchState{finished, finished}},
		{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
	})
	untouchedSeries := seedPosteredSeries(t, db, root, "Babylon Berlin", true, true, []coverSeason{
		{number: 1, cover: true, poster: true, episodes: []watchState{untouched, untouched}},
		{number: 2, cover: true, poster: true, episodes: []watchState{untouched}},
	})

	assertSeriesKey(t, handler, finishedFirst, posterKey, finishedFirst.expectedPoster(t, "poster 2"))
	assertSeriesKey(t, handler, untouchedSeries, posterKey, untouchedSeries.expectedPoster(t, "poster 1"))
}
