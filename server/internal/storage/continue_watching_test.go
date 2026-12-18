// Tests for what ProgressRepo.ListContinueWatching says about a series (#54):
// the series and the season cover every episode item carries, and the episode
// it moves a series on to once the position written last in it is a finished
// one.
//
// A continue-watching row is a series' card once a client groups the items by
// SeriesID, so an episode item names its series and carries its season's
// cover: the season's own image where it has one (#75, ADR 0043), else the
// frame of the season's lowest-numbered episode that has one and whose file is
// live, else the series' own frame. And a series whose newest
// position is finished is not done with: the episode after it — the next by
// number, crossing into the next regular season, with specials (season 0)
// leading only to later specials — is listed in the finished one's place.
// Finished episodes are passed over to the first unfinished one; when every
// later one is finished it is the one directly after. That episode carries its
// own position if it was started and 0 otherwise, and is listed once.
//
// Every scenario runs against a real, migrated SQLite index in a t.TempDir(),
// one per subtest except where a table reads one fixture through several
// limits. Positions are stamped with ProgressRepo.SetUpdatedAt
// (export_test.go) at whole minutes after watchBase, so a scenario states the
// order it means as times rather than sleeping through the second updated_at
// is stored to.
//
// Scenarios — TestContinueWatchingSeriesFields, one unfinished position each;
// every row checks ContinueWatchingItem.ItemID, SeriesID, SeasonImageID and
// ImageID of the one item listed:
//  1. an episode names its series, and its season's earliest frame is the
//     cover rather than its own
//  2. the watched episode's own frame is the cover when it is the season's
//     earliest
//  3. the cover is the lowest-numbered episode's, whatever order the episodes
//     were written in
//  4. an earlier episode without a frame is passed over for the cover
//  5. an earlier episode whose file is tombstoned is passed over for the cover
//  6. a season without a frame takes the series' frame, not another season's
//  7. a season whose only frame is a tombstoned episode's takes the series'
//     frame
//  8. no frame in the season or on the series leaves the cover nil
//  36. a season with its own image lists that image as the cover, not its
//     earliest episode's frame
//  37. a second season without its own image keeps its borrowed frame, though
//     the first season of the series has one
//  38. a season with its own image and no episode frame lists its image, not
//     the series' frame
//  9. a film carries neither a series nor a season cover — checks: SeriesID,
//     SeasonImageID, SeriesTitle and ImageID of the film's item
//  39. a film carries no season cover though a season in the index has its own
//     image — checks: SeasonImageID and SeriesID of the film's item
//
// Scenarios — TestContinueWatchingNextEpisode, one series per row; every row
// checks the listed items in order as (episode, PositionSeconds,
// DurationSeconds, UpdatedAt), and on each item ItemType, Title, SeriesID,
// SeriesTitle, SeasonNumber, EpisodeNumber and LibraryID:
//  10. a finished newest episode puts the next one in at 0, with the episode's
//     runtime and the finished one's time
//  11. a next episode without a runtime is offered with duration 0
//  12. a gap in episode numbers is crossed
//  13. a season's last episode leads into the next season
//  14. a gap in season numbers is crossed, to the next season's lowest episode
//  15. a special leads on to the next special
//  16. the last special leads nowhere, though a regular season follows
//  17. a regular season's last episode never leads into the specials
//  18. nothing follows the series' last episode
//  19. finished episodes after the finished one are passed over
//  20. when every later episode is finished, the one directly after is offered
//  21. the next episode's own unfinished position and duration are carried,
//     and it is listed once
//  22. an unfinished position further on is still listed beside the next
//     episode
//  23. a series whose newest position is unfinished adds nothing, though an
//     older one is finished
//  24. a next episode whose file is tombstoned is passed over
//  25. a finished episode whose file is tombstoned does not count as the newest
//  26. an older finished episode leads on when the newest finished one's file
//     is tombstoned
//  27. another profile's finished episode moves nobody else on
//  28. another profile's position in the next episode is not carried over
//  29. a second profile moves on from its own finished episode
//  30. a newest position unfinished at exactly 0 is listed at 0 and moves
//     nothing on, the older half-watched episode listed after it (#77): the
//     series is ranked by that row, so it is the card a client shows
//
// Scenarios — TestContinueWatchingNextEpisodeItem; every row checks ItemType,
// ItemID, Title, SeriesTitle, SeriesID, SeasonNumber, EpisodeNumber, ImageID,
// SeasonImageID, PositionSeconds, DurationSeconds, UpdatedAt and LibraryID of
// the item offered:
//  31. the next episode in the same season carries its own frame and its
//     season's cover
//  32. the first episode of the next season carries that season's cover, not
//     the finished one's
//  40. the first episode of the next season carries that season's own image —
//     not the finished season's image, nor the frame it would borrow
//
// Scenarios — TestContinueWatchingMerge, one fixture of two films, an
// unfinished episode and two series that move on; every row checks the
// ItemIDs listed and their order:
//  33. NoLimit lists films, unfinished episodes and next episodes together, by
//     UpdatedAt, most recent first
//  34. a zero limit lists the same, being under the default page
//  35. a limit of 1, 2 and 3 cuts the merged list, next episodes counted; one
//     at or past its length, or negative, cuts nothing
//
// Out of scope:
//   - The default page of 50 against more than 50 merged items.
//     repository_test.go's scenario 15 pins the default against unfinished
//     titles, and scenario 35 pins that a limit applies after the merge; the
//     product of the two needs fifty more seeded titles for no new guarantee.
//   - ListEpisodesBySeries, which this change does not touch; repository_test.go
//     and progress_written_at_test.go cover it.
//   - What the API does with the two new fields and with an item under a root
//     this boot does not configure; handlers_test.go and deconfigured_test.go
//     cover both.
package storage_test

import (
	"cmp"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// watchBase is the moment every position in these scenarios is stamped
// relative to, a whole number of minutes after it.
var watchBase = time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)

// episodeRuntime is the duration_seconds every seeded episode carries unless a
// scenario says it has none.
const episodeRuntime = 1500.0

// progressRuntime is the duration a seeded position records. It differs from
// episodeRuntime so that an item's DurationSeconds says which of the two it
// was read from.
const progressRuntime = 1600.0

// otherProfile is the second profile a scenario about whose positions count
// inserts beside the household.
const otherProfile = "usr_other"

// episodeSlot names an episode of a seeded series by season and number.
type episodeSlot struct {
	// season is the season number; 0 is the specials.
	season int
	// number is the season-relative episode number.
	number int
}

// String renders the slot as S01E02, which is also the seeded episode's title.
func (s episodeSlot) String() string { return fmt.Sprintf("S%02dE%02d", s.season, s.number) }

// showSpec describes a series for seedShow.
type showSpec struct {
	// title is the series' title and folder.
	title string
	// image is the series' own frame; nil seeds none.
	image *string
	// episodes are the episodes to write, in the order they are written.
	episodes []episodeSlot
	// frames are the episodes' own frames; an episode not named has none.
	frames map[episodeSlot]string
	// seasonImages are the seasons' own images (ADR 0043), by season number;
	// a season not named has none, and only a season some episode uses is
	// written at all.
	seasonImages map[int]string
	// tombstoned are the episodes whose file is tombstoned after writing.
	tombstoned []episodeSlot
	// noRuntime are the episodes written without a duration_seconds.
	noRuntime []episodeSlot
}

// seededShow is a series seedShow wrote, with its episodes.
type seededShow struct {
	// series is the series row as stored.
	series library.Series
	// episodes are its episodes as stored, by slot.
	episodes map[episodeSlot]library.Episode
	// slots maps an episode's identifier back to its slot.
	slots map[string]episodeSlot
}

// seedShow writes a series under libraryID as spec describes it: the series
// with its frame, a season per season number the episodes use with its own
// image, each episode on a file of its own with its frame and runtime, and
// then the tombstones.
func seedShow(t *testing.T, db *storage.DB, libraryID string, spec showSpec) seededShow {
	t.Helper()
	ctx := t.Context()

	series, err := db.Series().Upsert(ctx, library.Series{
		LibraryID:  libraryID,
		FolderName: spec.title,
		Title:      spec.title,
		ImageID:    spec.image,
	})
	if err != nil {
		t.Fatalf("writing the series %q: %v", spec.title, err)
	}

	show := seededShow{
		series:   series,
		episodes: make(map[episodeSlot]library.Episode, len(spec.episodes)),
		slots:    make(map[string]episodeSlot, len(spec.episodes)),
	}
	seasons := make(map[int]library.Season)
	for _, slot := range spec.episodes {
		season, ok := seasons[slot.season]
		if !ok {
			var image *string
			if own, ok := spec.seasonImages[slot.season]; ok {
				image = new(own)
			}
			season = seedSeasonImaged(t, db, series.ID, slot.season, image)
			seasons[slot.season] = season
		}

		file := seedFile(t, db, libraryID, spec.title+"/"+slot.String()+".mp4")
		episode := library.Episode{
			SeriesID:      series.ID,
			SeasonID:      season.ID,
			MediaFileID:   file.ID,
			SeasonNumber:  slot.season,
			EpisodeNumber: slot.number,
			Title:         slot.String(),
		}
		if !slices.Contains(spec.noRuntime, slot) {
			episode.DurationSeconds = new(episodeRuntime)
		}
		if frame, ok := spec.frames[slot]; ok {
			episode.ImageID = new(frame)
		}
		stored, err := storagetest.UpsertEpisode(ctx, db, episode)
		if err != nil {
			t.Fatalf("writing %s of %q: %v", slot, spec.title, err)
		}
		show.episodes[slot] = stored
		show.slots[stored.ID] = slot
	}

	for _, slot := range spec.tombstoned {
		if err := db.MediaFiles().Tombstone(ctx, show.episodes[slot].MediaFileID); err != nil {
			t.Fatalf("tombstoning the file of %s of %q: %v", slot, spec.title, err)
		}
	}
	return show
}

// watchPosition is one position a scenario records in a seeded series.
type watchPosition struct {
	episodeSlot
	// position is the PositionSeconds written.
	position float64
	// completed is the Completed flag written.
	completed bool
	// minute is when it was written, in minutes after watchBase.
	minute int
	// profile is whose position it is; empty is the household's.
	profile string
}

// finished is a completed position in the episode at season and number,
// written minute minutes after watchBase.
func finished(season, number, minute int) watchPosition {
	return watchPosition{
		episodeSlot: episodeSlot{season, number},
		position:    progressRuntime,
		completed:   true,
		minute:      minute,
	}
}

// started is an unfinished position at position seconds into the episode at
// season and number, written minute minutes after watchBase.
func started(season, number int, position float64, minute int) watchPosition {
	return watchPosition{
		episodeSlot: episodeSlot{season, number},
		position:    position,
		minute:      minute,
	}
}

// recordAt writes one position for profile, recording progressRuntime as the
// duration, and stamps it minute minutes after watchBase.
func recordAt(t *testing.T, db *storage.DB, profile string, itemType library.ItemType, itemID string,
	position float64, completed bool, minute int) {
	t.Helper()

	if _, err := db.Progress().Upsert(t.Context(), library.Progress{
		UserID:          profile,
		ItemType:        itemType,
		ItemID:          itemID,
		PositionSeconds: position,
		DurationSeconds: progressRuntime,
		Completed:       completed,
	}); err != nil {
		t.Fatalf("recording %v seconds into %q for %q: %v", position, itemID, profile, err)
	}
	if err := db.Progress().SetUpdatedAt(t.Context(), profile, itemType, itemID, minuteAt(minute)); err != nil {
		t.Fatalf("stamping the position in %q: %v", itemID, err)
	}
}

// minuteAt is the time minute minutes after watchBase.
func minuteAt(minute int) time.Time { return watchBase.Add(time.Duration(minute) * time.Minute) }

// wantItem is one item a scenario expects, in list order.
type wantItem struct {
	episodeSlot
	// position is the expected PositionSeconds.
	position float64
	// duration is the expected DurationSeconds.
	duration float64
	// minute is the expected UpdatedAt, in minutes after watchBase.
	minute int
}

// String renders the expectation the way describeItem renders an item.
func (w wantItem) String() string {
	return fmt.Sprintf("%s at %v of %v, updated %s",
		w.episodeSlot, w.position, w.duration, minuteAt(w.minute).Format(time.RFC3339))
}

// describeItem renders an item as a wantItem renders: the episode's slot, or
// the bare identifier of an item the series does not hold, then its position,
// its duration and its UpdatedAt.
func describeItem(item library.ContinueWatchingItem, slots map[string]episodeSlot) string {
	name := item.ItemID
	if slot, ok := slots[item.ItemID]; ok {
		name = slot.String()
	}
	return fmt.Sprintf("%s at %v of %v, updated %s",
		name, item.PositionSeconds, item.DurationSeconds, item.UpdatedAt.UTC().Format(time.RFC3339))
}

// listWatching reads profile's whole continue-watching list.
func listWatching(t *testing.T, db *storage.DB, profile string) []library.ContinueWatchingItem {
	t.Helper()

	items, err := db.Progress().ListContinueWatching(t.Context(), profile, storage.NoLimit)
	if err != nil {
		t.Fatalf("ListContinueWatching(%q) = %v, want nil", profile, err)
	}
	return items
}

// TestContinueWatchingSeriesFields checks the series and the season cover an
// episode item carries, and that a film carries neither. See the file header,
// scenarios 1 to 9 and 36 to 39.
func TestContinueWatchingSeriesFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// show is the one series seeded.
		show showSpec
		// watched is the episode holding the one unfinished position.
		watched episodeSlot
		// wantCover is the expected SeasonImageID; nil expects none.
		wantCover *string
	}{
		{
			// The series' frame is there too, so the episode's winning over it
			// is shown rather than assumed.
			name: "an episode names its series, and its season's earliest frame is the cover rather than its own",
			show: showSpec{
				image:    new("img_dark"),
				episodes: []episodeSlot{{1, 1}, {1, 2}},
				frames:   map[episodeSlot]string{{1, 1}: "img_s1e1", {1, 2}: "img_s1e2"},
			},
			watched:   episodeSlot{1, 2},
			wantCover: new("img_s1e1"),
		},
		{
			name: "the watched episode's own frame is the cover when it is the season's earliest",
			show: showSpec{
				episodes: []episodeSlot{{1, 1}, {1, 2}},
				frames:   map[episodeSlot]string{{1, 1}: "img_s1e1", {1, 2}: "img_s1e2"},
			},
			watched:   episodeSlot{1, 1},
			wantCover: new("img_s1e1"),
		},
		{
			// Written highest first, so a cover taken from the first row the
			// season holds rather than the lowest number is the wrong frame.
			name: "the cover is the lowest-numbered episode's, whatever order the episodes were written in",
			show: showSpec{
				episodes: []episodeSlot{{1, 3}, {1, 2}},
				frames:   map[episodeSlot]string{{1, 3}: "img_s1e3", {1, 2}: "img_s1e2"},
			},
			watched:   episodeSlot{1, 3},
			wantCover: new("img_s1e2"),
		},
		{
			name: "an earlier episode without a frame is passed over for the cover",
			show: showSpec{
				image:    new("img_dark"),
				episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 3}},
				frames:   map[episodeSlot]string{{1, 2}: "img_s1e2", {1, 3}: "img_s1e3"},
			},
			watched:   episodeSlot{1, 3},
			wantCover: new("img_s1e2"),
		},
		{
			// A tombstoned file's episode row and frame stay until a scan reaps
			// them, but nothing serves that frame's title any more.
			name: "an earlier episode whose file is tombstoned is passed over for the cover",
			show: showSpec{
				episodes:   []episodeSlot{{1, 1}, {1, 2}, {1, 3}},
				frames:     map[episodeSlot]string{{1, 1}: "img_s1e1", {1, 2}: "img_s1e2", {1, 3}: "img_s1e3"},
				tombstoned: []episodeSlot{{1, 1}},
			},
			watched:   episodeSlot{1, 3},
			wantCover: new("img_s1e2"),
		},
		{
			name: "a season without a frame takes the series' frame, not another season's",
			show: showSpec{
				image:    new("img_dark"),
				episodes: []episodeSlot{{1, 1}, {2, 1}, {2, 2}},
				frames:   map[episodeSlot]string{{1, 1}: "img_s1e1"},
			},
			watched:   episodeSlot{2, 2},
			wantCover: new("img_dark"),
		},
		{
			name: "a season whose only frame is a tombstoned episode's takes the series' frame",
			show: showSpec{
				image:      new("img_dark"),
				episodes:   []episodeSlot{{1, 1}, {1, 2}},
				frames:     map[episodeSlot]string{{1, 1}: "img_s1e1"},
				tombstoned: []episodeSlot{{1, 1}},
			},
			watched:   episodeSlot{1, 2},
			wantCover: new("img_dark"),
		},
		{
			name: "no frame in the season or on the series leaves the cover nil",
			show: showSpec{
				episodes: []episodeSlot{{1, 1}},
			},
			watched:   episodeSlot{1, 1},
			wantCover: nil,
		},
		{
			// Every fallback is framed too — the earliest episode, the watched
			// one, the series — so a cover from any source but the season's own
			// image shows as the wrong id.
			name: "a season with its own image lists that image as the cover, not its earliest episode's frame",
			show: showSpec{
				image:        new("img_dark"),
				episodes:     []episodeSlot{{1, 1}, {1, 2}},
				frames:       map[episodeSlot]string{{1, 1}: "img_s1e1", {1, 2}: "img_s1e2"},
				seasonImages: map[int]string{1: "img_season1"},
			},
			watched:   episodeSlot{1, 2},
			wantCover: new("img_season1"),
		},
		{
			// A guard: the image is the season's own, so the first season's
			// must not become the series' cover for every season.
			name: "a second season without its own image keeps its borrowed frame, though the first season has one",
			show: showSpec{
				image:        new("img_dark"),
				episodes:     []episodeSlot{{1, 1}, {2, 1}, {2, 2}},
				frames:       map[episodeSlot]string{{1, 1}: "img_s1e1", {2, 1}: "img_s2e1"},
				seasonImages: map[int]string{1: "img_season1"},
			},
			watched:   episodeSlot{2, 2},
			wantCover: new("img_s2e1"),
		},
		{
			// A poster and no extracted frame is an ordinary season on a machine
			// whose frame extraction failed; the series' frame is there so the
			// season's image is shown to win over the last fallback as well.
			name: "a season with its own image and no episode frame lists its image, not the series' frame",
			show: showSpec{
				image:        new("img_dark"),
				episodes:     []episodeSlot{{1, 1}},
				seasonImages: map[int]string{1: "img_season1"},
			},
			watched:   episodeSlot{1, 1},
			wantCover: new("img_season1"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ItemID, SeriesID, SeasonImageID and ImageID of
			// the one item listed.
			t.Parallel()

			db := openIndex(t)
			serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			tc.show.title = "Dark"
			show := seedShow(t, db, serien.ID, tc.show)
			watched := show.episodes[tc.watched]
			recordAt(t, db, library.HouseholdUserID, library.ItemEpisode, watched.ID, 600, false, 1)

			items := listWatching(t, db, library.HouseholdUserID)
			if len(items) != 1 || items[0].ItemID != watched.ID {
				t.Fatalf("ListContinueWatching() returned %+v, want only %s (%q)", items, tc.watched, watched.ID)
			}
			got := items[0]

			if got.SeriesID == nil || *got.SeriesID != show.series.ID {
				t.Errorf("SeriesID = %v, want the episode's series %q", deref(got.SeriesID), show.series.ID)
			}
			if deref(got.SeasonImageID) != deref(tc.wantCover) {
				t.Errorf("SeasonImageID = %v, want %v", deref(got.SeasonImageID), deref(tc.wantCover))
			}
			if deref(got.ImageID) != deref(watched.ImageID) {
				t.Errorf("ImageID = %v, want the watched episode's own %v", deref(got.ImageID), deref(watched.ImageID))
			}
		})
	}

	t.Run("a film carries neither a series nor a season cover", func(t *testing.T) {
		// Attributes checked: SeriesID, SeasonImageID, SeriesTitle and ImageID of
		// the film's item.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		film, err := db.Movies().Upsert(t.Context(), library.Movie{
			LibraryID:   films.ID,
			MediaFileID: seedFile(t, db, films.ID, "Casablanca.mp4").ID,
			Title:       "Casablanca",
			ImageID:     new("img_casablanca"),
		})
		if err != nil {
			t.Fatalf("writing the film: %v", err)
		}
		recordAt(t, db, library.HouseholdUserID, library.ItemMovie, film.ID, 600, false, 1)

		items := listWatching(t, db, library.HouseholdUserID)
		if len(items) != 1 || items[0].ItemID != film.ID {
			t.Fatalf("ListContinueWatching() returned %+v, want only the film %q", items, film.ID)
		}
		got := items[0]
		// Nil rather than empty, so the API omits the keys instead of sending a
		// series a client would try to group the film under.
		if got.SeriesID != nil || got.SeasonImageID != nil || got.SeriesTitle != nil {
			t.Errorf("the film's item carries series %v, cover %v and series title %v; want none of them",
				deref(got.SeriesID), deref(got.SeasonImageID), deref(got.SeriesTitle))
		}
		if deref(got.ImageID) != "img_casablanca" {
			t.Errorf("ImageID = %v, want the film's own img_casablanca", deref(got.ImageID))
		}
	})

	t.Run("a film carries no season cover though a season in the index has its own image", func(t *testing.T) {
		// Attributes checked: SeasonImageID and SeriesID of the film's item.
		t.Parallel()

		// A guard on the season lookup's correlation: a film's item has no
		// episode, hence no season, so a lookup not tied to the item's own
		// season would hand the film whichever season image the index holds.
		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		seedShow(t, db, serien.ID, showSpec{
			title:        "Dark",
			episodes:     []episodeSlot{{1, 1}},
			seasonImages: map[int]string{1: "img_season1"},
		})
		film, err := db.Movies().Upsert(t.Context(), library.Movie{
			LibraryID:   films.ID,
			MediaFileID: seedFile(t, db, films.ID, "Casablanca.mp4").ID,
			Title:       "Casablanca",
			ImageID:     new("img_casablanca"),
		})
		if err != nil {
			t.Fatalf("writing the film: %v", err)
		}
		recordAt(t, db, library.HouseholdUserID, library.ItemMovie, film.ID, 600, false, 1)

		items := listWatching(t, db, library.HouseholdUserID)
		if len(items) != 1 || items[0].ItemID != film.ID {
			t.Fatalf("ListContinueWatching() returned %+v, want only the film %q", items, film.ID)
		}
		if got := items[0]; got.SeasonImageID != nil || got.SeriesID != nil {
			t.Errorf("the film's item carries cover %v and series %v; want neither",
				deref(got.SeasonImageID), deref(got.SeriesID))
		}
	})
}

// TestContinueWatchingNextEpisode checks which episode a series whose newest
// position is finished moves on to, and what it is listed with. See the file
// header, scenarios 10 to 30.
func TestContinueWatchingNextEpisode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// show is the one series seeded, titled Dark.
		show showSpec
		// positions are the positions recorded in it.
		positions []watchPosition
		// view is whose list is read; empty is the household's.
		view string
		// want is the whole list expected, in order.
		want []wantItem
	}{
		{
			name:      "a finished newest episode puts the next one in at 0, with the episode's runtime and the finished one's time",
			show:      showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 3}}},
			positions: []watchPosition{finished(1, 1, 10)},
			want:      []wantItem{{episodeSlot{1, 2}, 0, episodeRuntime, 10}},
		},
		{
			// Zero rather than leaving the item out: the field is required, and a
			// client already reads a zero runtime as unknown.
			name: "a next episode without a runtime is offered with duration 0",
			show: showSpec{
				episodes:  []episodeSlot{{1, 1}, {1, 2}},
				noRuntime: []episodeSlot{{1, 2}},
			},
			positions: []watchPosition{finished(1, 1, 10)},
			want:      []wantItem{{episodeSlot{1, 2}, 0, 0, 10}},
		},
		{
			name:      "a gap in episode numbers is crossed",
			show:      showSpec{episodes: []episodeSlot{{1, 1}, {1, 3}, {1, 4}}},
			positions: []watchPosition{finished(1, 1, 10)},
			want:      []wantItem{{episodeSlot{1, 3}, 0, episodeRuntime, 10}},
		},
		{
			name:      "a season's last episode leads into the next season",
			show:      showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {2, 1}, {2, 2}}},
			positions: []watchPosition{finished(1, 2, 10)},
			want:      []wantItem{{episodeSlot{2, 1}, 0, episodeRuntime, 10}},
		},
		{
			name:      "a gap in season numbers is crossed, to the next season's lowest episode",
			show:      showSpec{episodes: []episodeSlot{{1, 1}, {3, 5}, {3, 2}, {4, 1}}},
			positions: []watchPosition{finished(1, 1, 10)},
			want:      []wantItem{{episodeSlot{3, 2}, 0, episodeRuntime, 10}},
		},
		{
			name:      "a special leads on to the next special",
			show:      showSpec{episodes: []episodeSlot{{0, 1}, {0, 2}, {1, 1}}},
			positions: []watchPosition{finished(0, 1, 10)},
			want:      []wantItem{{episodeSlot{0, 2}, 0, episodeRuntime, 10}},
		},
		{
			name:      "the last special leads nowhere, though a regular season follows",
			show:      showSpec{episodes: []episodeSlot{{0, 1}, {0, 2}, {1, 1}}},
			positions: []watchPosition{finished(0, 2, 10)},
			want:      nil,
		},
		{
			name:      "a regular season's last episode never leads into the specials",
			show:      showSpec{episodes: []episodeSlot{{0, 1}, {1, 1}, {1, 2}}},
			positions: []watchPosition{finished(1, 2, 10)},
			want:      nil,
		},
		{
			name:      "nothing follows the series' last episode",
			show:      showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}}},
			positions: []watchPosition{finished(1, 2, 10)},
			want:      nil,
		},
		{
			name: "finished episodes after the finished one are passed over",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 3}, {1, 4}}},
			positions: []watchPosition{
				finished(1, 2, 5),
				finished(1, 3, 6),
				finished(1, 1, 10),
			},
			want: []wantItem{{episodeSlot{1, 4}, 0, episodeRuntime, 10}},
		},
		{
			// The one directly after carries no position of its own here: its
			// row is a finished one, and a finished position is never shown.
			name: "when every later episode is finished, the one directly after is offered",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 3}}},
			positions: []watchPosition{
				finished(1, 2, 5),
				finished(1, 3, 6),
				finished(1, 1, 10),
			},
			want: []wantItem{{episodeSlot{1, 2}, 0, episodeRuntime, 10}},
		},
		{
			name: "the next episode's own unfinished position and duration are carried, and it is listed once",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 3}}},
			positions: []watchPosition{
				started(1, 2, 300, 5),
				finished(1, 1, 10),
			},
			want: []wantItem{{episodeSlot{1, 2}, 300, progressRuntime, 10}},
		},
		{
			name: "an unfinished position further on is still listed beside the next episode",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 3}}},
			positions: []watchPosition{
				started(1, 3, 200, 5),
				finished(1, 1, 10),
			},
			want: []wantItem{
				{episodeSlot{1, 2}, 0, episodeRuntime, 10},
				{episodeSlot{1, 3}, 200, progressRuntime, 5},
			},
		},
		{
			name: "a series whose newest position is unfinished adds nothing, though an older one is finished",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 3}}},
			positions: []watchPosition{
				finished(1, 1, 5),
				started(1, 3, 200, 10),
			},
			want: []wantItem{{episodeSlot{1, 3}, 200, progressRuntime, 10}},
		},
		{
			name: "a next episode whose file is tombstoned is passed over",
			show: showSpec{
				episodes:   []episodeSlot{{1, 1}, {1, 2}, {1, 3}},
				tombstoned: []episodeSlot{{1, 2}},
			},
			positions: []watchPosition{finished(1, 1, 10)},
			want:      []wantItem{{episodeSlot{1, 3}, 0, episodeRuntime, 10}},
		},
		{
			// Counted, the finished second episode would put the third in.
			name: "a finished episode whose file is tombstoned does not count as the newest",
			show: showSpec{
				episodes:   []episodeSlot{{1, 1}, {1, 2}, {1, 3}},
				tombstoned: []episodeSlot{{1, 2}},
			},
			positions: []watchPosition{
				started(1, 1, 100, 5),
				finished(1, 2, 10),
			},
			want: []wantItem{{episodeSlot{1, 1}, 100, progressRuntime, 5}},
		},
		{
			name: "an older finished episode leads on when the newest finished one's file is tombstoned",
			show: showSpec{
				episodes:   []episodeSlot{{1, 1}, {1, 2}, {1, 3}, {1, 4}},
				tombstoned: []episodeSlot{{1, 2}},
			},
			positions: []watchPosition{
				finished(1, 1, 5),
				finished(1, 2, 10),
			},
			want: []wantItem{{episodeSlot{1, 3}, 0, episodeRuntime, 5}},
		},
		{
			name: "another profile's finished episode moves nobody else on",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}}},
			positions: []watchPosition{
				started(1, 1, 100, 5),
				{episodeSlot: episodeSlot{1, 1}, position: progressRuntime, completed: true, minute: 10, profile: otherProfile},
			},
			want: []wantItem{{episodeSlot{1, 1}, 100, progressRuntime, 5}},
		},
		{
			name: "another profile's position in the next episode is not carried over",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}}},
			positions: []watchPosition{
				finished(1, 1, 10),
				{episodeSlot: episodeSlot{1, 2}, position: 700, minute: 12, profile: otherProfile},
			},
			want: []wantItem{{episodeSlot{1, 2}, 0, episodeRuntime, 10}},
		},
		{
			name: "a second profile moves on from its own finished episode",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}}},
			positions: []watchPosition{
				started(1, 1, 100, 5),
				{episodeSlot: episodeSlot{1, 1}, position: progressRuntime, completed: true, minute: 10, profile: otherProfile},
				{episodeSlot: episodeSlot{1, 2}, position: 700, minute: 8, profile: otherProfile},
			},
			view: otherProfile,
			want: []wantItem{{episodeSlot{1, 2}, 700, progressRuntime, 10}},
		},
		{
			// The example of #77: E5 opened and left at 0 is the series' newest
			// row, so the series is ranked by it and a client's card for the
			// series is E5 — which the client's primary button must then agree
			// with. The finish of E1 is older, so nothing moves on.
			name: "a newest position unfinished at exactly 0 is listed at 0 and moves nothing on",
			show: showSpec{episodes: []episodeSlot{{1, 1}, {1, 2}, {1, 5}}},
			positions: []watchPosition{
				finished(1, 1, 10),
				started(1, 2, progressRuntime/2, 5),
				started(1, 5, 0, 20),
			},
			want: []wantItem{
				{episodeSlot{1, 5}, 0, progressRuntime, 20},
				{episodeSlot{1, 2}, progressRuntime / 2, progressRuntime, 5},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the listed items in order as (episode,
			// PositionSeconds, DurationSeconds, UpdatedAt); and on each, ItemType,
			// Title, SeriesID, SeriesTitle, SeasonNumber, EpisodeNumber and
			// LibraryID.
			t.Parallel()

			db := openIndex(t)
			if err := db.Users().Insert(t.Context(), otherProfile, "Other"); err != nil {
				t.Fatalf("inserting the second profile: %v", err)
			}
			serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			tc.show.title = "Dark"
			show := seedShow(t, db, serien.ID, tc.show)
			for _, p := range tc.positions {
				profile := cmp.Or(p.profile, library.HouseholdUserID)
				recordAt(t, db, profile, library.ItemEpisode, show.episodes[p.episodeSlot].ID,
					p.position, p.completed, p.minute)
			}

			items := listWatching(t, db, cmp.Or(tc.view, library.HouseholdUserID))

			got := make([]string, 0, len(items))
			for _, item := range items {
				got = append(got, describeItem(item, show.slots))
			}
			want := make([]string, 0, len(tc.want))
			for _, w := range tc.want {
				want = append(want, w.String())
			}
			if !slices.Equal(got, want) {
				t.Fatalf("ListContinueWatching() lists\n\t%q\nwant\n\t%q", got, want)
			}

			for _, item := range items {
				slot := show.slots[item.ItemID]
				if item.ItemType != library.ItemEpisode || item.Title != slot.String() {
					t.Errorf("%s is listed as a %q titled %q, want the episode titled %s",
						slot, item.ItemType, item.Title, slot)
				}
				if deref(item.SeasonNumber) != slot.season || deref(item.EpisodeNumber) != slot.number {
					t.Errorf("%s is listed as season %v, episode %v", slot,
						deref(item.SeasonNumber), deref(item.EpisodeNumber))
				}
				if deref(item.SeriesID) != show.series.ID || deref(item.SeriesTitle) != "Dark" {
					t.Errorf("%s names the series %v titled %v, want %q titled Dark", slot,
						deref(item.SeriesID), deref(item.SeriesTitle), show.series.ID)
				}
				if item.LibraryID != serien.ID {
					t.Errorf("%s has LibraryID %q, want its file's root %q", slot, item.LibraryID, serien.ID)
				}
			}
		})
	}
}

// TestContinueWatchingNextEpisodeItem checks every field of the item a series
// moves on to. See the file header, scenarios 31, 32 and 40.
func TestContinueWatchingNextEpisodeItem(t *testing.T) {
	t.Parallel()

	// Every episode framed, and the series too, so each frame the item could
	// borrow is a different one and a wrong source shows as the wrong id.
	spec := showSpec{
		title:    "Dark",
		image:    new("img_dark"),
		episodes: []episodeSlot{{1, 1}, {1, 2}, {2, 1}, {2, 2}},
		frames: map[episodeSlot]string{
			{1, 1}: "img_s1e1", {1, 2}: "img_s1e2", {2, 1}: "img_s2e1", {2, 2}: "img_s2e2",
		},
	}

	tests := []struct {
		name string
		// finished is the episode finished last.
		finished episodeSlot
		// next is the episode expected in its place.
		next episodeSlot
		// seasonImages are the seasons' own images for this row, laid over
		// spec; nil leaves every season without one.
		seasonImages map[int]string
		// wantImage and wantCover are the expected ImageID and SeasonImageID.
		wantImage, wantCover string
	}{
		{
			name:      "the next episode in the same season carries its own frame and its season's cover",
			finished:  episodeSlot{2, 1},
			next:      episodeSlot{2, 2},
			wantImage: "img_s2e2",
			wantCover: "img_s2e1",
		},
		{
			name:      "the first episode of the next season carries that season's cover, not the finished one's",
			finished:  episodeSlot{1, 2},
			next:      episodeSlot{2, 1},
			wantImage: "img_s2e1",
			wantCover: "img_s2e1",
		},
		{
			// Both seasons have their own image, so the cover is shown to follow
			// the offered episode's season rather than the finished one's, and to
			// be the season's image rather than the frame it would borrow.
			name:         "the first episode of the next season carries that season's own image",
			finished:     episodeSlot{1, 2},
			next:         episodeSlot{2, 1},
			seasonImages: map[int]string{1: "img_season1", 2: "img_season2"},
			wantImage:    "img_s2e1",
			wantCover:    "img_season2",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ItemType, ItemID, Title, SeriesTitle, SeriesID,
			// SeasonNumber, EpisodeNumber, ImageID, SeasonImageID,
			// PositionSeconds, DurationSeconds, UpdatedAt and LibraryID.
			t.Parallel()

			db := openIndex(t)
			serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			// A copy per row: spec is shared by every parallel row.
			rowSpec := spec
			rowSpec.seasonImages = tc.seasonImages
			show := seedShow(t, db, serien.ID, rowSpec)
			recordAt(t, db, library.HouseholdUserID, library.ItemEpisode,
				show.episodes[tc.finished].ID, progressRuntime, true, 10)

			items := listWatching(t, db, library.HouseholdUserID)
			next := show.episodes[tc.next]
			if len(items) != 1 {
				t.Fatalf("ListContinueWatching() returned %d items, want only %s after finishing %s: %+v",
					len(items), tc.next, tc.finished, items)
			}
			got := items[0]

			if got.ItemType != library.ItemEpisode || got.ItemID != next.ID {
				t.Errorf("the item is %q %q, want episode %s (%q)", got.ItemType, got.ItemID, tc.next, next.ID)
			}
			if got.Title != tc.next.String() {
				t.Errorf("Title = %q, want the next episode's own %q", got.Title, tc.next)
			}
			if deref(got.SeriesTitle) != "Dark" || deref(got.SeriesID) != show.series.ID {
				t.Errorf("the item names the series %v titled %v, want %q titled Dark",
					deref(got.SeriesID), deref(got.SeriesTitle), show.series.ID)
			}
			if deref(got.SeasonNumber) != tc.next.season || deref(got.EpisodeNumber) != tc.next.number {
				t.Errorf("the item is season %v, episode %v, want %s",
					deref(got.SeasonNumber), deref(got.EpisodeNumber), tc.next)
			}
			if deref(got.ImageID) != tc.wantImage {
				t.Errorf("ImageID = %v, want the next episode's own %s", deref(got.ImageID), tc.wantImage)
			}
			if deref(got.SeasonImageID) != tc.wantCover {
				t.Errorf("SeasonImageID = %v, want its season's cover %s", deref(got.SeasonImageID), tc.wantCover)
			}
			if got.PositionSeconds != 0 || got.DurationSeconds != episodeRuntime {
				t.Errorf("the item is at %v of %v seconds, want 0 of the episode's %v",
					got.PositionSeconds, got.DurationSeconds, episodeRuntime)
			}
			if want := minuteAt(10); !got.UpdatedAt.Equal(want) {
				t.Errorf("UpdatedAt = %v, want the finished episode's %v", got.UpdatedAt, want)
			}
			if got.LibraryID != serien.ID {
				t.Errorf("LibraryID = %q, want its file's root %q", got.LibraryID, serien.ID)
			}
		})
	}
}

// TestContinueWatchingMerge checks that next episodes are ordered among every
// other item by UpdatedAt and counted by the limit. See the file header,
// scenarios 33 to 35.
func TestContinueWatchingMerge(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
	serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
	twoEpisodes := []episodeSlot{{1, 1}, {1, 2}}

	// labels names every item that may be listed, for a readable failure.
	labels := make(map[string]string)
	movie := func(title string, minute int) {
		stored, err := db.Movies().Upsert(t.Context(), library.Movie{
			LibraryID:   films.ID,
			MediaFileID: seedFile(t, db, films.ID, title+".mp4").ID,
			Title:       title,
		})
		if err != nil {
			t.Fatalf("writing the film %q: %v", title, err)
		}
		labels[stored.ID] = title
		recordAt(t, db, library.HouseholdUserID, library.ItemMovie, stored.ID, 600, false, minute)
	}
	series := func(title string, position watchPosition) {
		show := seedShow(t, db, serien.ID, showSpec{title: title, episodes: twoEpisodes})
		for id, slot := range show.slots {
			labels[id] = title + " " + slot.String()
		}
		recordAt(t, db, library.HouseholdUserID, library.ItemEpisode,
			show.episodes[position.episodeSlot].ID, position.position, position.completed, position.minute)
	}

	movie("Manitu", 1)
	series("Babylon", started(1, 1, 300, 2))
	series("Dark", finished(1, 1, 3))
	movie("Casablanca", 4)
	series("Derrick", finished(1, 1, 5))

	// Each next episode in its finished one's place: Derrick's at minute 5
	// first, Dark's at minute 3 between the two films.
	whole := []string{"Derrick S01E02", "Casablanca", "Dark S01E02", "Babylon S01E01", "Manitu"}

	tests := []struct {
		name string
		// limit is passed to ListContinueWatching.
		limit int
		// want is the labels of the items expected, in order.
		want []string
	}{
		{"NoLimit lists films, unfinished episodes and next episodes together, most recent first", storage.NoLimit, whole},
		{"a zero limit lists the same, being under the default page", 0, whole},
		{"a limit of 1 keeps the newest, a next episode", 1, whole[:1]},
		{"a limit of 2 cuts after the newer film", 2, whole[:2]},
		{"a limit of 3 counts the older next episode", 3, whole[:3]},
		{"a limit of the list's own length cuts nothing", 5, whole},
		{"a limit past the list's length cuts nothing", 6, whole},
		{"a negative limit other than NoLimit lists everything, as NoLimit does", -5, whole},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the labels of the ItemIDs listed, and their
			// order.
			items, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, tc.limit)
			if err != nil {
				t.Fatalf("ListContinueWatching(limit %d) = %v, want nil", tc.limit, err)
			}
			got := make([]string, 0, len(items))
			for _, item := range items {
				got = append(got, cmp.Or(labels[item.ItemID], item.ItemID))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("ListContinueWatching(limit %d) lists %q, want %q", tc.limit, got, tc.want)
			}
		})
	}
}
