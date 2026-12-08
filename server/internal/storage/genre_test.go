// Tests for title genres (#600, #619): 0011_title_genres.sql's two join tables,
// 0015_series_genres.sql's one, and the repositories that write a film's and an
// episode's genres and a series folder's tvshow.nfo genres and read them back —
// the genres a series shows being chosen at read time, from its episodes'
// rollup or failing that its folder's, rather than stored.
//
// Every scenario runs against a real, migrated index, for the reason
// repository_test.go gives: the ordering and the cascades under test live in
// the schema, and the only way to show one is declared is to rely on it.
//
// Scenarios:
//  195. the genre tables hang off their titles and go with them — checks: the
//     table, columns and ON DELETE action of each foreign key movie_genre,
//     episode_genre and series_genre declare, and that reaping a film's file
//     and an episode's file leaves no genre row behind
//  196. a film's genres round-trip in order and are replaced whole — checks:
//     Movie.Genres from Upsert's return, Get, List and ListIncludingTombstoned
//     after a write that set them, after one that changed them, and nil after
//     one that carried none, and nil for a film never given any
//  197. an episode's genres round-trip in order through every listing — checks:
//     Episode.Genres from Get, ListBySeason, ListBySeries and
//     ListByLibraryIncludingTombstoned, written through UpsertMany
//  198. an episode refused for a taken slot writes no genres — checks: the
//     refused row's ErrConflict, and that the only genre rows stored are the
//     slot holder's
//  199. a series' genres are its live episodes' genres rolled up — checks:
//     Series.Genres from Get and List against library.RollupGenres' rule, that
//     a tombstoned episode's genres are left out, and nil for a series whose
//     episodes carry none
//  200. a series' folder genres round-trip in order and are replaced whole
//     (#619) — checks: Series.FolderGenres from Upsert's return, Get, List and
//     ListIncludingTombstoned after a write that set them, one that changed
//     them and one that carried none, and that Upsert stores nothing from
//     Series.Genres
//  201. a series falls back to its folder genres only when no live episode
//     carries any — checks: Series.Genres from Get and List (one root and
//     every root) for a series with untagged episodes, one with tagged
//     episodes, and one whose only tagged episode is tombstoned; and that
//     ListIncludingTombstoned leaves Genres nil while filling FolderGenres
//     (195 also covers series_genre's foreign key, and that pruning an empty
//     series takes its rows with it.)
//
// Out of scope: the rollup's ordering rule in detail, which is
// internal/library's genre_test.go; and where the genres come from, which is
// internal/scanner's.
package storage_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
	"github.com/juthoff/Media-Player/server/migrations"
)

// assertGenres fails the test when got is not exactly want, nil and empty
// told apart: a list the index has nothing for must read back nil, which is
// what lets the scanner's unchanged-row check compare a fresh nil against a
// stored one.
func assertGenres(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) || (want == nil) != (got == nil) {
		t.Errorf("%s.Genres = %#v, want %#v", what, got, want)
	}
}

// openIndexAt opens a migrated index at path and closes it when the test ends,
// for a scenario that also needs a raw connection to the same file.
func openIndexAt(t *testing.T, path string) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("Open() = %v, want nil", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db
}

// TestTitleGenres checks the genre tables and the repositories over them. See
// the file header for the scenario list.
func TestTitleGenres(t *testing.T) {
	t.Parallel()

	t.Run("the genre tables hang off their titles and go with them", func(t *testing.T) {
		// Attributes checked: each foreign key's table, columns and ON DELETE
		// action, and the genre row count after both files are reaped.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		raw := openEnforcing(t, path)
		if _, err := storage.Migrate(t.Context(), raw, migrations.FS, discardLogger()); err != nil {
			t.Fatalf("Migrate() = %v, want nil", err)
		}
		for table, want := range map[string]string{
			"movie_genre":   "movie(movie_id>id) CASCADE",
			"episode_genre": "episode(episode_id>id) CASCADE",
			"series_genre":  "series(series_id>id) CASCADE",
		} {
			// foreign_key_list: id|seq|table|from|to|on_update|on_delete|match.
			var keys []string
			for _, row := range pragmaRows(t, raw, `PRAGMA foreign_key_list(`+table+`)`) {
				fields := strings.Split(row, "|")
				keys = append(keys, fields[2]+"("+fields[3]+">"+fields[4]+") "+fields[6])
			}
			if !slices.Equal(keys, []string{want}) {
				t.Errorf("foreign keys on %s = %v, want [%s]", table, keys, want)
			}
		}

		db := openIndexAt(t, path)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		file := seedFile(t, db, films.ID, "Manitu.mp4")
		movie := seedMovie(t, db, films.ID, file.ID, "Der Schuh des Manitu")
		movie.Genres = []string{"Komödie", "Western"}
		if _, err := db.Movies().Upsert(t.Context(), movie); err != nil {
			t.Fatalf("Movies().Upsert() with genres = %v, want nil", err)
		}
		series := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, series.ID, 1)
		episode := seedEpisode(t, db, shows.ID, series.ID, season.ID, 1, 1, "Geheimnisse")
		episode.Genres = []string{"Mystery"}
		if _, err := storagetest.UpsertEpisode(t.Context(), db, episode); err != nil {
			t.Fatalf("UpsertEpisode() with genres = %v, want nil", err)
		}

		for _, reap := range []struct{ libraryID, fileID string }{
			{films.ID, file.ID},
			{shows.ID, episode.MediaFileID},
		} {
			if err := db.MediaFiles().Tombstone(t.Context(), reap.fileID); err != nil {
				t.Fatalf("Tombstone(%q) = %v, want nil", reap.fileID, err)
			}
			if _, err := db.MediaFiles().ReapTombstonedIDs(t.Context(), reap.libraryID, []string{reap.fileID}); err != nil {
				t.Fatalf("ReapTombstonedIDs(%q) = %v, want nil", reap.fileID, err)
			}
		}
		for _, table := range []string{"movie_genre", "episode_genre"} {
			if got := countRows(t, path, table); got != 0 {
				t.Errorf("%s holds %d rows after its title's file was reaped, want 0", table, got)
			}
		}

		// A series goes with its last season, and its folder genres go with it.
		folder := seedSeries(t, db, shows.ID, "Tatort")
		folder.FolderGenres = []string{"Krimi"}
		if _, err := db.Series().Upsert(t.Context(), folder); err != nil {
			t.Fatalf("Series().Upsert() with folder genres = %v, want nil", err)
		}
		if got := countRows(t, path, "series_genre"); got != 1 {
			t.Fatalf("series_genre holds %d rows after a write, want 1", got)
		}
		if _, err := db.Series().DeleteEmptyForLibrary(t.Context(), shows.ID); err != nil {
			t.Fatalf("Series().DeleteEmptyForLibrary() = %v, want nil", err)
		}
		if got := countRows(t, path, "series_genre"); got != 0 {
			t.Errorf("series_genre holds %d rows after its series was pruned, want 0", got)
		}
	})

	t.Run("a film's genres round-trip in order and are replaced whole", func(t *testing.T) {
		// Attributes checked: Movie.Genres from Upsert, Get, List and
		// ListIncludingTombstoned across three writes, and for an untouched film.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		movie := seedMovie(t, db, films.ID, seedFile(t, db, films.ID, "Manitu.mp4").ID, "Der Schuh des Manitu")
		bare := seedMovie(t, db, films.ID, seedFile(t, db, films.ID, "Metropolis.mp4").ID, "Metropolis")

		assertAll := func(when string, want []string) {
			t.Helper()
			assertGenres(t, when+": Get", mustGetMovie(t, db, movie.ID).Genres, want)
			list, err := db.Movies().List(t.Context(), films.ID)
			if err != nil || len(list) != 2 {
				t.Fatalf("Movies().List() = %d rows, %v; want 2, nil", len(list), err)
			}
			snapshot, err := db.Movies().ListIncludingTombstoned(t.Context(), films.ID)
			if err != nil || len(snapshot) != 2 {
				t.Fatalf("Movies().ListIncludingTombstoned() = %d rows, %v; want 2, nil", len(snapshot), err)
			}
			for _, rows := range []struct {
				name string
				rows []library.Movie
			}{{"List", list}, {"ListIncludingTombstoned", snapshot}} {
				for _, row := range rows.rows {
					switch row.ID {
					case movie.ID:
						assertGenres(t, when+": "+rows.name, row.Genres, want)
					case bare.ID:
						assertGenres(t, when+": "+rows.name+" of a film without genres", row.Genres, nil)
					}
				}
			}
		}

		assertAll("before any write", nil)

		movie.Genres = []string{"Western", "Komödie", "Parodie"}
		stored, err := db.Movies().Upsert(t.Context(), movie)
		if err != nil {
			t.Fatalf("Movies().Upsert() with genres = %v, want nil", err)
		}
		assertGenres(t, "Upsert", stored.Genres, movie.Genres)
		assertAll("after setting them", []string{"Western", "Komödie", "Parodie"})

		movie.Genres = []string{"Komödie"}
		if _, err := db.Movies().Upsert(t.Context(), movie); err != nil {
			t.Fatalf("Movies().Upsert() changing the genres = %v, want nil", err)
		}
		assertAll("after changing them", []string{"Komödie"})

		movie.Genres = nil
		if _, err := db.Movies().Upsert(t.Context(), movie); err != nil {
			t.Fatalf("Movies().Upsert() clearing the genres = %v, want nil", err)
		}
		assertAll("after clearing them", nil)
	})

	t.Run("an episode's genres round-trip in order through every listing", func(t *testing.T) {
		// Attributes checked: Episode.Genres from Get, ListBySeason, ListBySeries
		// and ListByLibraryIncludingTombstoned.
		t.Parallel()

		db := openIndex(t)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		series := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, series.ID, 1)
		first := seedEpisode(t, db, shows.ID, series.ID, season.ID, 1, 1, "Geheimnisse")
		second := seedEpisode(t, db, shows.ID, series.ID, season.ID, 1, 2, "Lügen")
		first.Genres = []string{"Mystery", "Drama"}

		results, err := db.Episodes().UpsertMany(t.Context(), []library.Episode{first, second})
		if err != nil {
			t.Fatalf("Episodes().UpsertMany() = %v, want nil", err)
		}
		assertGenres(t, "UpsertMany first", results[0].Episode.Genres, first.Genres)

		want := map[string][]string{first.ID: {"Mystery", "Drama"}, second.ID: nil}
		assertGenres(t, "Get first", mustGetEpisode(t, db, first.ID).Genres, want[first.ID])
		assertGenres(t, "Get second", mustGetEpisode(t, db, second.ID).Genres, nil)

		bySeason, err := db.Episodes().ListBySeason(t.Context(), season.ID)
		if err != nil || len(bySeason) != 2 {
			t.Fatalf("ListBySeason() = %d rows, %v; want 2, nil", len(bySeason), err)
		}
		bySeries, err := db.Episodes().ListBySeries(t.Context(), series.ID)
		if err != nil || len(bySeries) != 2 {
			t.Fatalf("ListBySeries() = %d rows, %v; want 2, nil", len(bySeries), err)
		}
		byLibrary, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), shows.ID)
		if err != nil || len(byLibrary) != 2 {
			t.Fatalf("ListByLibraryIncludingTombstoned() = %d rows, %v; want 2, nil", len(byLibrary), err)
		}
		for name, rows := range map[string][]library.Episode{
			"ListBySeason":                     bySeason,
			"ListBySeries":                     bySeries,
			"ListByLibraryIncludingTombstoned": byLibrary,
		} {
			for _, row := range rows {
				assertGenres(t, name+" "+row.Title, row.Genres, want[row.ID])
			}
		}
	})

	t.Run("an episode refused for a taken slot writes no genres", func(t *testing.T) {
		// Attributes checked: ErrConflict on the refused row, and the genre rows
		// stored afterwards.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		series := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, series.ID, 1)
		holder := seedEpisode(t, db, shows.ID, series.ID, season.ID, 1, 1, "Geheimnisse")
		holder.Genres = []string{"Mystery"}
		rival := library.Episode{
			SeriesID:      series.ID,
			SeasonID:      season.ID,
			MediaFileID:   seedFile(t, db, shows.ID, "Geheimnisse (Kopie).mp4").ID,
			SeasonNumber:  1,
			EpisodeNumber: 1,
			Title:         "Geheimnisse (Kopie)",
			Genres:        []string{"Drama", "Krimi"},
		}

		results, err := db.Episodes().UpsertMany(t.Context(), []library.Episode{holder, rival})
		if err != nil {
			t.Fatalf("Episodes().UpsertMany() = %v, want nil", err)
		}
		if !errors.Is(results[1].Err, storage.ErrConflict) {
			t.Fatalf("the rival's result = %v, want ErrConflict", results[1].Err)
		}
		if got := countRows(t, path, "episode_genre"); got != 1 {
			t.Errorf("episode_genre holds %d rows, want 1 — the slot holder's alone", got)
		}
		assertGenres(t, "the slot holder", mustGetEpisode(t, db, holder.ID).Genres, []string{"Mystery"})
	})

	t.Run("a series' genres are its live episodes' genres rolled up", func(t *testing.T) {
		// Attributes checked: Series.Genres from Get and List for a series with
		// genre-carrying episodes, one of them tombstoned, and for one without.
		t.Parallel()

		db := openIndex(t)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 1)
		plain := seedSeries(t, db, shows.ID, "Babylon Berlin")
		seedEpisode(t, db, shows.ID, plain.ID, seedSeason(t, db, plain.ID, 1).ID, 1, 1, "Folge 1")

		var batch []library.Episode
		for i, genres := range [][]string{
			{"Drama", "Mystery"},
			{"mystery"},
			{"Thriller", "Mystery"},
		} {
			episode := seedEpisode(t, db, shows.ID, dark.ID, season.ID, 1, i+1, "Folge "+string(rune('A'+i)))
			episode.Genres = genres
			batch = append(batch, episode)
		}
		if _, err := db.Episodes().UpsertMany(t.Context(), batch); err != nil {
			t.Fatalf("Episodes().UpsertMany() = %v, want nil", err)
		}
		// The third episode's file has vanished: Thriller is carried by no
		// episode the household can watch, so the series no longer claims it.
		if err := db.MediaFiles().Tombstone(t.Context(), batch[2].MediaFileID); err != nil {
			t.Fatalf("Tombstone() = %v, want nil", err)
		}

		// Mystery is on both live episodes, Drama on one; the earliest spelling,
		// the first episode's, is the one kept.
		want := []string{"Mystery", "Drama"}
		assertGenres(t, "Get Dark", mustGetSeries(t, db, dark.ID).Genres, want)
		assertGenres(t, "Get Babylon Berlin", mustGetSeries(t, db, plain.ID).Genres, nil)

		all, err := db.Series().List(t.Context(), shows.ID)
		if err != nil || len(all) != 2 {
			t.Fatalf("Series().List() = %d rows, %v; want 2, nil", len(all), err)
		}
		for _, series := range all {
			switch series.ID {
			case dark.ID:
				assertGenres(t, "List Dark", series.Genres, want)
			case plain.ID:
				assertGenres(t, "List Babylon Berlin", series.Genres, nil)
			}
		}
	})

	t.Run("a series' folder genres round-trip in order and are replaced whole", func(t *testing.T) {
		// Attributes checked: Series.FolderGenres from Upsert, Get, List and
		// ListIncludingTombstoned across three writes and for an untouched series,
		// and that Upsert stores nothing from Series.Genres.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db := openIndexAt(t, path)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		tatort := seedSeries(t, db, shows.ID, "Tatort")
		seedEpisode(t, db, shows.ID, tatort.ID, seedSeason(t, db, tatort.ID, 1).ID, 1, 1, "Taxi nach Leipzig")
		bare := seedSeries(t, db, shows.ID, "Babylon Berlin")
		seedEpisode(t, db, shows.ID, bare.ID, seedSeason(t, db, bare.ID, 1).ID, 1, 1, "Folge 1")

		assertAll := func(when string, want []string) {
			t.Helper()
			got := mustGetSeries(t, db, tatort.ID)
			assertFolderGenres(t, when+": Get", got.FolderGenres, want)
			list, err := db.Series().List(t.Context(), shows.ID)
			if err != nil || len(list) != 2 {
				t.Fatalf("Series().List() = %d rows, %v; want 2, nil", len(list), err)
			}
			snapshot, err := db.Series().ListIncludingTombstoned(t.Context(), shows.ID)
			if err != nil || len(snapshot) != 2 {
				t.Fatalf("Series().ListIncludingTombstoned() = %d rows, %v; want 2, nil", len(snapshot), err)
			}
			for _, rows := range []struct {
				name string
				rows []library.Series
			}{{"List", list}, {"ListIncludingTombstoned", snapshot}} {
				for _, row := range rows.rows {
					switch row.ID {
					case tatort.ID:
						assertFolderGenres(t, when+": "+rows.name, row.FolderGenres, want)
					case bare.ID:
						assertFolderGenres(t, when+": "+rows.name+" of a series without any", row.FolderGenres, nil)
					}
				}
			}
		}

		assertAll("before any write", nil)

		tatort.FolderGenres = []string{"Krimi", "Drama"}
		stored, err := db.Series().Upsert(t.Context(), tatort)
		if err != nil {
			t.Fatalf("Series().Upsert() with folder genres = %v, want nil", err)
		}
		assertFolderGenres(t, "Upsert", stored.FolderGenres, tatort.FolderGenres)
		assertAll("after setting them", []string{"Krimi", "Drama"})

		tatort.FolderGenres = []string{"Krimi"}
		if _, err := db.Series().Upsert(t.Context(), tatort); err != nil {
			t.Fatalf("Series().Upsert() changing the folder genres = %v, want nil", err)
		}
		assertAll("after changing them", []string{"Krimi"})

		tatort.FolderGenres = nil
		tatort.Genres = []string{"Western"}
		if _, err := db.Series().Upsert(t.Context(), tatort); err != nil {
			t.Fatalf("Series().Upsert() clearing the folder genres = %v, want nil", err)
		}
		assertAll("after clearing them", nil)
		if got := countRows(t, path, "series_genre"); got != 0 {
			t.Errorf("series_genre holds %d rows after a write carrying only Genres, want 0", got)
		}
	})

	t.Run("a series falls back to its folder genres only when no live episode carries any", func(t *testing.T) {
		// Attributes checked: Series.Genres from Get and List for a series whose
		// episodes carry none, one whose episodes do, and one whose only
		// genre-carrying episode is tombstoned; and that ListIncludingTombstoned
		// fills FolderGenres but leaves Genres nil.
		t.Parallel()

		db := openIndex(t)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		withFolder := func(folderName string, genres ...string) library.Series {
			t.Helper()
			series := seedSeries(t, db, shows.ID, folderName)
			series.FolderGenres = genres
			stored, err := db.Series().Upsert(t.Context(), series)
			if err != nil {
				t.Fatalf("Series().Upsert(%q) = %v, want nil", folderName, err)
			}
			return stored
		}
		tagEpisode := func(episode library.Episode, genres ...string) library.Episode {
			t.Helper()
			episode.Genres = genres
			stored, err := storagetest.UpsertEpisode(t.Context(), db, episode)
			if err != nil {
				t.Fatalf("UpsertEpisode(%q) = %v, want nil", episode.Title, err)
			}
			return stored
		}

		// Tatort's episodes carry nothing, so its folder speaks for it.
		tatort := withFolder("Tatort", "Krimi", "Drama")
		seedEpisode(t, db, shows.ID, tatort.ID, seedSeason(t, db, tatort.ID, 1).ID, 1, 1, "Taxi nach Leipzig")

		// Dark's episodes carry genres, so they win outright: nothing is merged.
		dark := withFolder("Dark", "Science-Fiction")
		tagEpisode(seedEpisode(t, db, shows.ID, dark.ID, seedSeason(t, db, dark.ID, 1).ID, 1, 1, "Geheimnisse"), "Mystery")

		// Babylon Berlin's one tagged episode has vanished, so the rollup is empty
		// and the folder speaks again.
		babylon := withFolder("Babylon Berlin", "Historie")
		babylonSeason := seedSeason(t, db, babylon.ID, 1)
		seedEpisode(t, db, shows.ID, babylon.ID, babylonSeason.ID, 1, 1, "Folge 1")
		gone := tagEpisode(seedEpisode(t, db, shows.ID, babylon.ID, babylonSeason.ID, 1, 2, "Folge 2"), "Krimi")
		if err := db.MediaFiles().Tombstone(t.Context(), gone.MediaFileID); err != nil {
			t.Fatalf("Tombstone() = %v, want nil", err)
		}

		want := map[string][]string{
			tatort.ID:  {"Krimi", "Drama"},
			dark.ID:    {"Mystery"},
			babylon.ID: {"Historie"},
		}
		for id, genres := range want {
			assertGenres(t, "Get "+id, mustGetSeries(t, db, id).Genres, genres)
		}
		all, err := db.Series().List(t.Context(), shows.ID)
		if err != nil || len(all) != 3 {
			t.Fatalf("Series().List() = %d rows, %v; want 3, nil", len(all), err)
		}
		for _, series := range all {
			assertGenres(t, "List "+series.Title, series.Genres, want[series.ID])
		}
		everywhere, err := db.Series().List(t.Context(), "")
		if err != nil || len(everywhere) != 3 {
			t.Fatalf("Series().List(every root) = %d rows, %v; want 3, nil", len(everywhere), err)
		}
		for _, series := range everywhere {
			assertGenres(t, "List every root "+series.Title, series.Genres, want[series.ID])
		}

		snapshot, err := db.Series().ListIncludingTombstoned(t.Context(), shows.ID)
		if err != nil || len(snapshot) != 3 {
			t.Fatalf("Series().ListIncludingTombstoned() = %d rows, %v; want 3, nil", len(snapshot), err)
		}
		for _, series := range snapshot {
			assertGenres(t, "ListIncludingTombstoned "+series.Title, series.Genres, nil)
		}
		for _, series := range snapshot {
			if series.ID == dark.ID {
				assertFolderGenres(t, "ListIncludingTombstoned Dark", series.FolderGenres, []string{"Science-Fiction"})
			}
		}
	})
}

// assertFolderGenres is assertGenres for Series.FolderGenres.
func assertFolderGenres(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) || (want == nil) != (got == nil) {
		t.Errorf("%s.FolderGenres = %#v, want %#v", what, got, want)
	}
}
