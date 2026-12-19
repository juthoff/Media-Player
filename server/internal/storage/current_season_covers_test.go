// Tests for internal/storage.ProgressRepo.ListCurrentSeasonCovers: for each
// series, the pictures of the season the household is currently in (ADR
// 0045) — since #86 both its 16:9 cover (Season.ImageID) and its portrait
// poster (Season.PosterID), as one library.SeriesCover.
//
// The current season is the lowest-numbered regular season with a playable,
// unfinished episode, or once every playable regular episode is finished the
// highest-numbered regular season with a playable episode; the specials
// (season 0) never count. A series is in the answer when that season has a
// cover or a portrait poster, and absent when it has neither, so its caller
// falls back to what the series row stores.
//
// Every scenario runs against a real, migrated SQLite index in a t.TempDir(),
// seeded through the repositories the scanner writes with. Every picture id is
// distinct per season and per kind, so a failure says which season's which
// picture came back.
//
// Package storage_test, like the rest of this package's suite; seedSeries,
// seedEpisode and seedProgress come from repository_test.go and tombstone from
// image_test.go.
//
// Scenarios (TestCurrentSeasonCovers), each checking for the seeded series:
// whether it is in the map, and the SeriesCover's ImageID and PosterID:
//  1. nothing watched — season 1's cover and poster
//  2. every season 1 episode completed — season 2's cover and poster
//  3. every episode completed — season 2's, the highest regular season
//  4. specials with a cover and poster, nothing watched — season 1's, never
//     the specials'
//  5. specials with a cover and poster, every regular episode completed —
//     season 2's, never the specials'
//  6. the current season has a poster and no cover — present, ImageID nil,
//     PosterID season 1's
//  7. the current season has a cover and no poster — present, ImageID season
//     1's, PosterID nil
//  8. the current season has neither, though a later one has both — absent
//  9. a series with only specials — absent
//  10. season 1's only unwatched episode has a tombstoned file — season 2's
//
// Scenarios (TestCurrentSeasonCoversScope):
//  11. a series identifier scopes the answer to that series, and an empty one
//     answers for every series — checks: the map's keys for each call, and
//     each entry's ImageID and PosterID
//
// Out of scope:
//   - Positions of a profile other than the household's: the index holds no
//     second profile to seed.
//   - What the API does with the answer: internal/api's series_cover_test.go.
//   - A closed index: the method's error path is the one every repository
//     shares (translate), and catalog_test.go in internal/api owns the 500.
package storage_test

import (
	"fmt"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// absentSeries is the current-season expectation of a series that must not be
// in ListCurrentSeasonCovers' answer.
const absentSeries = -1

// episodeState is what the household has done with one seeded episode.
type episodeState int

const (
	// unplayed is an episode with no recorded position.
	unplayed episodeState = iota
	// completed is an episode the household has finished.
	completed
	// tombstoned is an unplayed episode whose file a scan has tombstoned.
	tombstoned
)

// pictureSeason describes one season of a seeded series.
type pictureSeason struct {
	// number is the season number; 0 is the specials.
	number int
	// cover is whether the season row carries a 16:9 cover (ImageID).
	cover bool
	// poster is whether the season row carries a portrait poster (PosterID).
	poster bool
	// episodes is what the household has done with each episode, in order.
	episodes []episodeState
}

// seededPictures is a series seeded for these scenarios and the picture ids
// each of its seasons was given, by season number.
type seededPictures struct {
	// series is the stored series row.
	series library.Series
	// covers is each season's ImageID, for the seasons given one.
	covers map[int]string
	// posters is each season's PosterID, for the seasons given one.
	posters map[int]string
}

// seedPictureSeries writes a series under libraryID with the given seasons,
// each with a distinct cover and poster id where asked for, records each
// episode's state for the household and tombstones the files of the episodes
// marked so.
func seedPictureSeries(t *testing.T, db *storage.DB, libraryID, folder string, seasons []pictureSeason) seededPictures {
	t.Helper()

	seeded := seededPictures{
		series:  seedSeries(t, db, libraryID, folder),
		covers:  map[int]string{},
		posters: map[int]string{},
	}
	for _, spec := range seasons {
		row := library.Season{
			SeriesID:      seeded.series.ID,
			Number:        spec.number,
			FolderName:    fmt.Sprintf("Staffel %02d", spec.number),
			NumberingMode: library.NumberingSeasonRelative,
		}
		if spec.cover {
			seeded.covers[spec.number] = fmt.Sprintf("im_%s_cover_%d", folder, spec.number)
			row.ImageID = new(seeded.covers[spec.number])
		}
		if spec.poster {
			seeded.posters[spec.number] = fmt.Sprintf("im_%s_poster_%d", folder, spec.number)
			row.PosterID = new(seeded.posters[spec.number])
		}
		season, err := db.Seasons().Upsert(t.Context(), row)
		if err != nil {
			t.Fatalf("writing season %d of %q: %v", spec.number, folder, err)
		}
		for i, state := range spec.episodes {
			episode := seedEpisode(t, db, libraryID, seeded.series.ID, season.ID, spec.number, i+1,
				fmt.Sprintf("%s S%02dE%02d", folder, spec.number, i+1))
			switch state {
			case completed:
				seedProgress(t, db, library.ItemEpisode, episode.ID, 5400, true)
			case tombstoned:
				tombstone(t, db, episode.MediaFileID)
			case unplayed:
			}
		}
	}
	return seeded
}

// expectedCover is the SeriesCover a series seeded as s must carry when its
// current season is number: that season's own cover and poster, each nil
// where the season was given none.
func (s seededPictures) expectedCover(number int) library.SeriesCover {
	var want library.SeriesCover
	if id, ok := s.covers[number]; ok {
		want.ImageID = new(id)
	}
	if id, ok := s.posters[number]; ok {
		want.PosterID = new(id)
	}
	return want
}

// checkSeriesCover fails the test unless covers answers for s as a current
// season of number would, or leaves s out for absentSeries.
func checkSeriesCover(t *testing.T, covers map[string]library.SeriesCover, s seededPictures, number int) {
	t.Helper()

	got, present := covers[s.series.ID]
	if number == absentSeries {
		if present {
			t.Errorf("ListCurrentSeasonCovers() carries %q with ImageID %v and PosterID %v, want it absent: "+
				"its current season has neither picture, so the caller falls back to the series row's own",
				s.series.FolderName, deref(got.ImageID), deref(got.PosterID))
		}
		return
	}
	if !present {
		t.Fatalf("ListCurrentSeasonCovers() does not carry %q, want season %d's pictures: that season has "+
			"a cover or a poster", s.series.FolderName, number)
	}
	want := s.expectedCover(number)
	if deref(got.ImageID) != deref(want.ImageID) {
		t.Errorf("%q's ImageID is %v, want %v, season %d's cover", s.series.FolderName,
			deref(got.ImageID), deref(want.ImageID), number)
	}
	if deref(got.PosterID) != deref(want.PosterID) {
		t.Errorf("%q's PosterID is %v, want %v, season %d's portrait poster", s.series.FolderName,
			deref(got.PosterID), deref(want.PosterID), number)
	}
}

// TestCurrentSeasonCovers covers scenarios 1 to 10. See the file header.
func TestCurrentSeasonCovers(t *testing.T) {
	t.Parallel()

	rows := []struct {
		// name is the scenario, as the file header lists it.
		name string
		// seasons is the series' seasons, in the order written.
		seasons []pictureSeason
		// current is the season whose pictures the answer must carry, or
		// absentSeries.
		current int
	}{
		{
			name: "nothing watched",
			seasons: []pictureSeason{
				{number: 1, cover: true, poster: true, episodes: []episodeState{unplayed, unplayed}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: 1,
		},
		{
			name: "every season 1 episode completed",
			seasons: []pictureSeason{
				{number: 1, cover: true, poster: true, episodes: []episodeState{completed, completed}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: 2,
		},
		{
			name: "every episode completed",
			seasons: []pictureSeason{
				{number: 1, cover: true, poster: true, episodes: []episodeState{completed}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{completed}},
			},
			current: 2,
		},
		{
			name: "specials with a cover and poster, nothing watched",
			seasons: []pictureSeason{
				{number: 0, cover: true, poster: true, episodes: []episodeState{unplayed}},
				{number: 1, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: 1,
		},
		{
			name: "specials with a cover and poster, every regular episode completed",
			seasons: []pictureSeason{
				{number: 0, cover: true, poster: true, episodes: []episodeState{unplayed}},
				{number: 1, cover: true, poster: true, episodes: []episodeState{completed}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{completed}},
			},
			current: 2,
		},
		{
			name: "the current season has a poster and no cover",
			seasons: []pictureSeason{
				{number: 1, cover: false, poster: true, episodes: []episodeState{unplayed}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: 1,
		},
		{
			name: "the current season has a cover and no poster",
			seasons: []pictureSeason{
				{number: 1, cover: true, poster: false, episodes: []episodeState{unplayed}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: 1,
		},
		{
			name: "the current season has neither, though a later one has both",
			seasons: []pictureSeason{
				{number: 1, cover: false, poster: false, episodes: []episodeState{unplayed}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: absentSeries,
		},
		{
			name: "a series with only specials",
			seasons: []pictureSeason{
				{number: 0, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: absentSeries,
		},
		{
			name: "season 1's only unwatched episode has a tombstoned file",
			seasons: []pictureSeason{
				{number: 1, cover: true, poster: true, episodes: []episodeState{completed, tombstoned}},
				{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
			},
			current: 2,
		},
	}

	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			// Attributes checked: whether the series is in the answer, and its
			// SeriesCover's ImageID and PosterID.
			t.Parallel()

			db := openIndex(t)
			root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			seeded := seedPictureSeries(t, db, root.ID, "Dark", row.seasons)

			covers, err := db.Progress().ListCurrentSeasonCovers(t.Context(), library.HouseholdUserID, seeded.series.ID)
			if err != nil {
				t.Fatalf("ListCurrentSeasonCovers() = %v, want the series' current-season pictures", err)
			}
			checkSeriesCover(t, covers, seeded, row.current)
		})
	}
}

// TestCurrentSeasonCoversScope covers scenario 11. See the file header.
func TestCurrentSeasonCoversScope(t *testing.T) {
	// Attributes checked: the keys of the map each call returns, and each
	// entry's ImageID and PosterID.
	t.Parallel()

	db := openIndex(t)
	root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
	// One series past its first season and one untouched, so an answer that
	// mixed the two up picks the wrong season for at least one of them.
	dark := seedPictureSeries(t, db, root.ID, "Dark", []pictureSeason{
		{number: 1, cover: true, poster: true, episodes: []episodeState{completed}},
		{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
	})
	babylon := seedPictureSeries(t, db, root.ID, "Babylon", []pictureSeason{
		{number: 1, cover: true, poster: true, episodes: []episodeState{unplayed}},
		{number: 2, cover: true, poster: true, episodes: []episodeState{unplayed}},
	})

	all, err := db.Progress().ListCurrentSeasonCovers(t.Context(), library.HouseholdUserID, "")
	if err != nil {
		t.Fatalf("ListCurrentSeasonCovers() for every series = %v, want an answer", err)
	}
	if len(all) != 2 {
		t.Errorf("ListCurrentSeasonCovers() for every series carries %d series, want 2", len(all))
	}
	checkSeriesCover(t, all, dark, 2)
	checkSeriesCover(t, all, babylon, 1)

	one, err := db.Progress().ListCurrentSeasonCovers(t.Context(), library.HouseholdUserID, dark.series.ID)
	if err != nil {
		t.Fatalf("ListCurrentSeasonCovers() for Dark = %v, want an answer", err)
	}
	if _, leaked := one[babylon.series.ID]; leaked || len(one) != 1 {
		t.Errorf("ListCurrentSeasonCovers() for Dark carries %d series (Babylon among them: %t), want Dark "+
			"alone: getSeries asks for one series and overlays whatever comes back", len(one), leaked)
	}
	checkSeriesCover(t, one, dark, 2)
}
