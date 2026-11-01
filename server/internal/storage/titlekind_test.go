// Tests for MediaFileRepo.SettleKinds and MediaFileRepo.DropTitles, in
// titlekind_repo.go: what happens to a file's title row, and to the playback
// positions recorded against it, when a rescan finds the file is now a
// different kind of title or one this server does not index (#601).
//
// Progress is the one table a rescan cannot rebuild, so every scenario that
// moves a title asserts where its positions went.
//
// Scenarios:
//  1. a file indexed as a movie that is now an episode — checks: the change
//     returned as settled, the movie row is gone, the episode row stands, and
//     the household's position is now recorded against the episode with the
//     position it had, and none against the movie
//  2. the reverse, an episode that is now a movie — checks: the episode row is
//     gone, the movie row stands, and the position is now recorded against the
//     movie with the position it had
//  3. a change whose target row was never written — checks: nothing returned
//     as settled, and both the old row and its position are left exactly
//     where they were
//  4. a file whose two rows both carry a position for one profile — checks:
//     for each of two profiles independently, that the more recently written
//     position is the one left on the new row, and that no row is left on the
//     old one
//  5. a batch where a later change fails — checks: the error, and that the
//     earlier change in the same call was rolled back with it, its old row and
//     position both still standing
//  6. an empty batch — checks: a nil error from both methods
//  7. a file now of a kind this server does not index — checks: that
//     DropTitles removes both its movie and its episode row and leaves the
//     media_file row and the recorded position in place
package storage_test

import (
	"errors"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// kindFixture is one file indexed under both kinds at once — the state a
// rescan leaves between writing the file's new title and settling its old one.
type kindFixture struct {
	// db is the open index.
	db *storage.DB
	// path is the index file, for runDirect.
	path string
	// file is the media file both titles play from.
	file library.MediaFile
	// movie is the file's film row.
	movie library.Movie
	// episode is the file's episode row, season 1 episode 1 of a series of its
	// own.
	episode library.Episode
}

// seedBothKinds indexes one file as a movie and as an episode at once, in a
// movie root of its own named after relativePath, so several fixtures can share
// one index. path is the index file db was opened from, carried into the
// fixture for runDirect rather than read here.
func seedBothKinds(t *testing.T, relativePath string, db *storage.DB, path string) kindFixture {
	t.Helper()

	root := seedRoot(t, db, "Mixed "+relativePath, "/media/"+relativePath, library.TypeMovie)
	file := seedFile(t, db, root.ID, relativePath)
	movie := seedMovie(t, db, root.ID, file.ID, "Pilot")
	series := seedSeries(t, db, root.ID, fixtureFolder(relativePath))
	season := seedSeason(t, db, series.ID, 1)
	episode, err := db.Episodes().Upsert(t.Context(), library.Episode{
		SeriesID:      series.ID,
		SeasonID:      season.ID,
		MediaFileID:   file.ID,
		SeasonNumber:  1,
		EpisodeNumber: 1,
		Title:         "Pilot",
	})
	if err != nil {
		t.Fatalf("writing the episode: %v", err)
	}
	return kindFixture{db: db, path: path, file: file, movie: movie, episode: episode}
}

// fixtureFolder is the folder key the fixture's series is stored under.
func fixtureFolder(relativePath string) string { return "Show " + relativePath }

// position reads one profile's position on one title, reporting whether there
// is one.
func position(t *testing.T, db *storage.DB, userID string, itemType library.ItemType, itemID string) (float64, bool) {
	t.Helper()

	got, err := db.Progress().Get(t.Context(), userID, itemType, itemID)
	if errors.Is(err, storage.ErrNotFound) {
		return 0, false
	}
	if err != nil {
		t.Fatalf("reading progress on %s %q: %v", itemType, itemID, err)
	}
	return got.PositionSeconds, true
}

// TestSettleKinds covers scenarios 1 to 6. See the file header.
func TestSettleKinds(t *testing.T) {
	t.Parallel()

	t.Run("movie becomes episode", func(t *testing.T) {
		t.Parallel()
		db, path := openPairingIndex(t)
		f := seedBothKinds(t, "a.mp4", db, path)
		seedProgress(t, db, library.ItemMovie, f.movie.ID, 1200, false)

		change := storage.KindChange{MediaFileID: f.file.ID, To: library.ItemEpisode}
		settled, err := db.MediaFiles().SettleKinds(t.Context(), []storage.KindChange{change})
		if err != nil {
			t.Fatalf("SettleKinds = %v", err)
		}
		if len(settled) != 1 || settled[0] != change {
			t.Errorf("settled = %+v, want the one change", settled)
		}

		if _, err := db.Movies().Get(t.Context(), f.movie.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("the movie row: Get = %v, want ErrNotFound", err)
		}
		mustGetEpisode(t, db, f.episode.ID)
		if got, ok := position(t, db, library.HouseholdUserID, library.ItemEpisode, f.episode.ID); !ok || got != 1200 {
			t.Errorf("episode position = %v (%t), want 1200", got, ok)
		}
		if _, ok := position(t, db, library.HouseholdUserID, library.ItemMovie, f.movie.ID); ok {
			t.Error("a position is still recorded against the movie")
		}
	})

	t.Run("episode becomes movie", func(t *testing.T) {
		t.Parallel()
		db, path := openPairingIndex(t)
		f := seedBothKinds(t, "b.mp4", db, path)
		seedProgress(t, db, library.ItemEpisode, f.episode.ID, 300, true)

		_, err := db.MediaFiles().SettleKinds(t.Context(), []storage.KindChange{{MediaFileID: f.file.ID, To: library.ItemMovie}})
		if err != nil {
			t.Fatalf("SettleKinds = %v", err)
		}

		if _, err := db.Episodes().Get(t.Context(), f.episode.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("the episode row: Get = %v, want ErrNotFound", err)
		}
		mustGetMovie(t, db, f.movie.ID)
		if got, ok := position(t, db, library.HouseholdUserID, library.ItemMovie, f.movie.ID); !ok || got != 300 {
			t.Errorf("movie position = %v (%t), want 300", got, ok)
		}
	})

	t.Run("missing target leaves everything", func(t *testing.T) {
		t.Parallel()
		db, _ := openPairingIndex(t)
		root := seedRoot(t, db, "Films", "/media/films", library.TypeMovie)
		file := seedFile(t, db, root.ID, "c.mp4")
		movie := seedMovie(t, db, root.ID, file.ID, "C")
		seedProgress(t, db, library.ItemMovie, movie.ID, 60, false)

		settled, err := db.MediaFiles().SettleKinds(t.Context(), []storage.KindChange{{MediaFileID: file.ID, To: library.ItemEpisode}})
		if err != nil {
			t.Fatalf("SettleKinds = %v", err)
		}
		if len(settled) != 0 {
			t.Errorf("settled = %+v, want nothing applied", settled)
		}

		mustGetMovie(t, db, movie.ID)
		if got, ok := position(t, db, library.HouseholdUserID, library.ItemMovie, movie.ID); !ok || got != 60 {
			t.Errorf("movie position = %v (%t), want 60 left in place", got, ok)
		}
	})

	t.Run("clash keeps the newer position per profile", func(t *testing.T) {
		t.Parallel()
		db, path := openPairingIndex(t)
		f := seedBothKinds(t, "d.mp4", db, path)
		runDirect(t, path, `INSERT INTO user (id, name, created_at) VALUES ('usr_guest', 'Guest', '2024-01-01T00:00:00Z')`)

		seedProgress(t, db, library.ItemMovie, f.movie.ID, 100, false)
		seedProgress(t, db, library.ItemEpisode, f.episode.ID, 200, false)
		for _, p := range []library.Progress{
			{UserID: "usr_guest", ItemType: library.ItemMovie, ItemID: f.movie.ID, PositionSeconds: 300},
			{UserID: "usr_guest", ItemType: library.ItemEpisode, ItemID: f.episode.ID, PositionSeconds: 400},
		} {
			if _, err := db.Progress().Upsert(t.Context(), p); err != nil {
				t.Fatalf("recording the guest's progress: %v", err)
			}
		}
		// The household watched the episode last; the guest watched the movie.
		runDirect(t, path,
			`UPDATE progress SET updated_at = '2024-01-01T00:00:00Z' WHERE user_id = 'usr_household' AND item_type = 'movie'`,
			`UPDATE progress SET updated_at = '2024-01-02T00:00:00Z' WHERE user_id = 'usr_household' AND item_type = 'episode'`,
			`UPDATE progress SET updated_at = '2024-01-03T00:00:00Z' WHERE user_id = 'usr_guest' AND item_type = 'movie'`,
			`UPDATE progress SET updated_at = '2024-01-02T00:00:00Z' WHERE user_id = 'usr_guest' AND item_type = 'episode'`,
		)

		_, err := db.MediaFiles().SettleKinds(t.Context(), []storage.KindChange{{MediaFileID: f.file.ID, To: library.ItemEpisode}})
		if err != nil {
			t.Fatalf("SettleKinds = %v", err)
		}

		for _, want := range []struct {
			user     string
			position float64
		}{{library.HouseholdUserID, 200}, {"usr_guest", 300}} {
			if got, ok := position(t, db, want.user, library.ItemEpisode, f.episode.ID); !ok || got != want.position {
				t.Errorf("%s episode position = %v (%t), want %v", want.user, got, ok, want.position)
			}
			if _, ok := position(t, db, want.user, library.ItemMovie, f.movie.ID); ok {
				t.Errorf("%s still has a position on the movie", want.user)
			}
		}
	})

	t.Run("batch is all or nothing", func(t *testing.T) {
		t.Parallel()
		db, path := openPairingIndex(t)
		first := seedBothKinds(t, "e.mp4", db, path)
		second := seedBothKinds(t, "f.mp4", db, path)
		seedProgress(t, db, library.ItemMovie, first.movie.ID, 50, false)
		runDirect(t, path, `CREATE TRIGGER refuse_second BEFORE DELETE ON movie WHEN old.id = '`+second.movie.ID+`'
			BEGIN SELECT RAISE(ABORT, 'refused'); END`)

		settled, err := db.MediaFiles().SettleKinds(t.Context(), []storage.KindChange{
			{MediaFileID: first.file.ID, To: library.ItemEpisode},
			{MediaFileID: second.file.ID, To: library.ItemEpisode},
		})
		if err == nil {
			t.Fatal("SettleKinds = nil, want the refused delete")
		}
		if settled != nil {
			t.Errorf("settled = %+v with an error, want none", settled)
		}

		mustGetMovie(t, db, first.movie.ID)
		if got, ok := position(t, db, library.HouseholdUserID, library.ItemMovie, first.movie.ID); !ok || got != 50 {
			t.Errorf("first movie position = %v (%t), want 50 rolled back into place", got, ok)
		}
	})

	t.Run("empty batch", func(t *testing.T) {
		t.Parallel()
		db, _ := openPairingIndex(t)
		if _, err := db.MediaFiles().SettleKinds(t.Context(), nil); err != nil {
			t.Errorf("SettleKinds(nil) = %v, want nil", err)
		}
		if err := db.MediaFiles().DropTitles(t.Context(), nil); err != nil {
			t.Errorf("DropTitles(nil) = %v, want nil", err)
		}
	})
}

// TestDropTitles covers scenario 7. See the file header.
func TestDropTitles(t *testing.T) {
	t.Parallel()

	db, path := openPairingIndex(t)
	f := seedBothKinds(t, "g.mp4", db, path)
	seedProgress(t, db, library.ItemMovie, f.movie.ID, 90, false)

	if err := db.MediaFiles().DropTitles(t.Context(), []string{f.file.ID}); err != nil {
		t.Fatalf("DropTitles = %v", err)
	}

	if _, err := db.Movies().Get(t.Context(), f.movie.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("the movie row: Get = %v, want ErrNotFound", err)
	}
	if _, err := db.Episodes().Get(t.Context(), f.episode.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("the episode row: Get = %v, want ErrNotFound", err)
	}
	if _, err := db.MediaFiles().Get(t.Context(), f.file.ID); err != nil {
		t.Errorf("the media_file row: Get = %v, want it kept", err)
	}
	if got, ok := position(t, db, library.HouseholdUserID, library.ItemMovie, f.movie.ID); !ok || got != 90 {
		t.Errorf("movie position = %v (%t), want 90 kept", got, ok)
	}
}
