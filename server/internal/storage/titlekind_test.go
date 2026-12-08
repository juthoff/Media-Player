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
//  8. a DropTitles batch that spans idChunkSize's boundary drops
//     every named file's titles and nothing else (#1477) — checks, for a batch
//     of exactly one chunk, one chunk plus one and two chunks plus one: the
//     error, that no movie and no episode row under the batch's root survives,
//     with the batch positions of any that does, how many rows movie, episode,
//     media_file, series, season and progress each hold afterwards, that the
//     movie and episode of a file left out of the batch both stand, how many
//     media_file rows the batch's root still holds, and the position recorded
//     against the batch's last title
package storage_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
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
	episode, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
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

// kindBatch is a root of files each indexed under both kinds at once, for a
// DropTitles call that names all of them.
type kindBatch struct {
	// root is the root every file of the batch, and their one series, is under.
	root library.Library
	// fileIDs is the media files, in the order the call is to name them.
	fileIDs []string
	// movies is each file's film row: movies[i] plays from fileIDs[i].
	movies []library.Movie
}

// seedBothKindsBatch indexes count files under one root of their own, each as
// a movie and, at once, as an episode of the root's single season — seedBothKinds
// at the scale a chunk boundary is measured at.
//
// The files and the episodes each go in one UpsertMany rather than a write per
// row, and the episodes share a season rather than taking a series apiece, since
// a batch one past two chunks would otherwise open several thousand
// transactions before the call under test runs. MovieRepo has no batch form, so
// the films are written one at a time.
func seedBothKindsBatch(t *testing.T, db *storage.DB, count int) kindBatch {
	t.Helper()

	root := seedRoot(t, db, "Batch", "/media/batch", library.TypeMovie)
	walked := make([]library.MediaFile, count)
	for i := range walked {
		walked[i] = library.MediaFile{
			LibraryID:    root.ID,
			RelativePath: "Chunk-" + strconv.Itoa(i) + ".mp4",
			SizeBytes:    4096,
			ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
		}
	}
	files, err := db.MediaFiles().UpsertMany(t.Context(), walked)
	if err != nil {
		t.Fatalf("indexing %d files: %v", count, err)
	}

	series := seedSeries(t, db, root.ID, "Show Batch")
	season := seedSeason(t, db, series.ID, 1)
	batch := kindBatch{
		root:    root,
		fileIDs: make([]string, count),
		movies:  make([]library.Movie, count),
	}
	episodes := make([]library.Episode, count)
	for i, file := range files {
		batch.fileIDs[i] = file.ID
		batch.movies[i] = seedMovie(t, db, root.ID, file.ID, "Film "+strconv.Itoa(i))
		episodes[i] = library.Episode{
			SeriesID:      series.ID,
			SeasonID:      season.ID,
			MediaFileID:   file.ID,
			SeasonNumber:  1,
			EpisodeNumber: i + 1,
			Title:         "Folge " + strconv.Itoa(i+1),
		}
	}
	written, err := db.Episodes().UpsertMany(t.Context(), episodes)
	if err != nil {
		t.Fatalf("writing %d episodes: %v", count, err)
	}
	for i, result := range written {
		if result.Err != nil {
			t.Fatalf("writing episode %d of the batch: %v", i+1, result.Err)
		}
	}
	return batch
}

// expectAllDropped fails the test when a title of the given kind still plays
// from any file a DropTitles call named. surviving is the media files the
// titles left under the batch's root play from; they are reported by their
// positions in batch, which is what places a miss against a chunk boundary.
func expectAllDropped(t *testing.T, kind string, batch, surviving []string) {
	t.Helper()

	if len(surviving) == 0 {
		return
	}
	first, last := len(batch), -1
	for _, id := range surviving {
		at := slices.Index(batch, id)
		first, last = min(first, at), max(last, at)
	}
	t.Errorf("%d of %d %s rows survive DropTitles(), at batch positions %d to %d — a chunk "+
		"boundary the loop got wrong leaves a whole group, or the tail, behind",
		len(surviving), len(batch), kind, first, last)
}

// TestDropTitlesPastOneChunk covers scenario 8: a batch of files longer than
// one IN list holds loses every one of its titles, from both title tables, and
// nothing outside the batch goes with them. See the file header.
//
// It pins what DropTitles does today, ahead of #1477 routing its chunk loop
// through a shared helper. Each case names a batch size against the boundary
// rather than against 500, so the three still fall on, one past and
// two-and-one past it if the chunk size changes.
func TestDropTitlesPastOneChunk(t *testing.T) {
	t.Parallel()

	// chunk is how many media file identifiers DropTitles binds into one DELETE.
	const chunk = storage.IDChunkSize

	for _, tc := range []struct {
		// name is the subtest's name: the batch size, said against the boundary.
		name string
		// count is how many files, each carrying both titles, the call names.
		count int
	}{
		// A final chunk that is exactly full, with no shorter one after it.
		{name: "exactly one chunk", count: chunk},
		// The smallest batch that needs a second pair of statements, for one file.
		{name: "one past a chunk", count: chunk + 1},
		// A full chunk that is neither the first nor the last.
		{name: "two chunks and a remainder", count: 2*chunk + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db, path := openPairingIndex(t)
			batch := seedBothKindsBatch(t, db, tc.count)
			// A file the call does not name, under a root of its own: a DELETE
			// whose IN list was dropped or widened would take its titles too.
			kept := seedBothKinds(t, "Bleibt.mp4", db, path)
			// Against the last title named, which a batch past one chunk puts in
			// the final, shorter statement.
			lastMovie := batch.movies[tc.count-1]
			seedProgress(t, db, library.ItemMovie, lastMovie.ID, 90, false)

			if err := db.MediaFiles().DropTitles(t.Context(), batch.fileIDs); err != nil {
				t.Fatalf("DropTitles() over %d files = %v, want nil", tc.count, err)
			}

			movies, err := db.Movies().ListIncludingTombstoned(t.Context(), batch.root.ID)
			if err != nil {
				t.Fatalf("listing the root's movies after DropTitles(): %v", err)
			}
			movieFiles := make([]string, len(movies))
			for i, movie := range movies {
				movieFiles[i] = movie.MediaFileID
			}
			expectAllDropped(t, "movie", batch.fileIDs, movieFiles)

			episodes, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), batch.root.ID)
			if err != nil {
				t.Fatalf("listing the root's episodes after DropTitles(): %v", err)
			}
			episodeFiles := make([]string, len(episodes))
			for i, episode := range episodes {
				episodeFiles[i] = episode.MediaFileID
			}
			expectAllDropped(t, "episode", batch.fileIDs, episodeFiles)

			// What each table holds once the batch's titles are gone and nothing
			// else is: the kept file's two titles, every media_file row, both
			// fixtures' series and seasons, and the one position.
			for _, want := range []struct {
				// table is the table counted.
				table string
				// rows is how many rows it holds after the call.
				rows int
			}{
				{table: "movie", rows: 1},
				{table: "episode", rows: 1},
				{table: "media_file", rows: tc.count + 1},
				{table: "series", rows: 2},
				{table: "season", rows: 2},
				{table: "progress", rows: 1},
			} {
				if got := countRows(t, path, want.table); got != want.rows {
					t.Errorf("%s holds %d rows after DropTitles(), want %d", want.table, got, want.rows)
				}
			}

			mustGetMovie(t, db, kept.movie.ID)
			mustGetEpisode(t, db, kept.episode.ID)
			if remaining, _, err := db.MediaFiles().MeasureByLibrary(t.Context(), batch.root.ID); err != nil || remaining != tc.count {
				t.Errorf("MeasureByLibrary() count = %d, %v after DropTitles(); want %d, nil — the "+
					"media_file rows stay, so an unchanged file is not probed again", remaining, err, tc.count)
			}
			if got, ok := position(t, db, library.HouseholdUserID, library.ItemMovie, lastMovie.ID); !ok || got != 90 {
				t.Errorf("position on the last dropped movie = %v (%t), want 90 kept", got, ok)
			}
		})
	}
}
