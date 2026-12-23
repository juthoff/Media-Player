// Tests for the nine repositories internal/storage exposes, and for the schema
// constraints behind them.
//
// Every scenario runs against a real, migrated SQLite index in a t.TempDir():
// the constraints under test — the foreign keys, the unique indexes, the CHECK
// clauses, the ON DELETE behaviour — live in the migrations, 0001_initial_schema.sql
// for most of them and 0008_episode_series_matches_season.sql for the key that
// holds an episode's series to its season's, and the only way to assert that a
// migration actually declared one is to try the write it is supposed to refuse.
// That is also how the SQL files are covered at all: they have no Go
// declarations of their own.
//
// One subtest per table, each with its own index, so a failure names the table
// it happened in and no two scenarios share state.
//
// Timestamps: storage stores RFC 3339 to the second, deliberately, because the
// contract's date-time fields carry no sub-second precision. So a value read
// back is the truncated form of what was written, and the assertions below
// compare against a truncated expectation rather than against time.Now().
//
// Scenarios:
//  1. a library root is minted once and reconciled in place — checks: the ID's
//     prefix, that a second Sync returns the same ID, CreatedAt and UpdatedAt,
//     that a renamed root keeps its ID and gains the new Name, that a root
//     dropped from the configuration is still listed, and that Sync returns the
//     roots in configured order
//  2. a root remounted at a new path keeps its identifier — checks: the ID
//     across the move, the stored Path afterwards, and that a genuinely new
//     root still gets a fresh ID
//  3. an indexed file keeps its identifier across a re-probe — checks: the
//     returned ID before and after, CreatedAt, and every probe-derived field
//     read back through MediaFileByLocation, including the nil ones and the two
//     decode-cost columns 0003_decode_byte_budget.sql added — and that both of
//     those read back nil for a file only the walk has seen — and, in passing,
//     that MeasureByLibrary's count agrees with ListByLibrary's own length for
//     the root
//  4. a file under a root that does not exist is refused — checks: that the
//     write returns ErrConflict, which is the foreign key being enforced
//  5. tombstoning a file hides the title that played from it — checks:
//     MediaFile.DeletedAt afterwards, that MediaFiles().Get still answers with
//     the row, that Movies().Get returns ErrNotFound, and that tombstoning a
//     file twice is not an error
//  44. a batch of files is tombstoned in one call — checks: MediaFile.DeletedAt
//     for every identifier in the batch, ErrNotFound from Movies().Get and
//     Episodes().Get for the titles that played from them, that a file left out
//     of the batch keeps a nil DeletedAt and its movie stays readable, and the
//     error from a second call naming the same identifiers and one the index
//     never held
//  45. tombstoning an empty set of files does nothing — checks: the error a nil
//     and an empty slice each return, that the seeded file's DeletedAt is still
//     nil, and that its movie is still readable afterwards
//  48. a tombstone batch spanning more than one chunk still commits as one call
//     — checks: that a batch past idChunkSize succeeds and sets
//     DeletedAt on every named file, and that a file left out of the batch
//     keeps a nil DeletedAt
//  52. a root's size and path bytes are measured without listing its rows —
//     checks: MeasureByLibrary's count and path bytes against an unscanned
//     root, a populated one whose multibyte path is charged its UTF-8 bytes
//     rather than its runes, a second root's own figures, and an identifier
//     no root ever had (#524, #562)
//  6. a movie is keyed on the file it plays from — checks: the returned ID and
//     AddedAt across two writes, the updated Title, the nullable fields, and
//     the order and filtering of List
//  20. a title's description round-trips and clears — checks: Movie, Series,
//     Season and Episode .Description read back nil before any write, the text
//     after a write through Get and through ListIncludingTombstoned,
//     ListBySeries and ListByLibraryLean, and nil again after a write that
//     carried none (#583)
//  7. a series reports the seasons and episodes it actually has — checks:
//     Series.SeasonCount, Series.EpisodeCount and Season.EpisodeCount as
//     episodes are added, and the order of ListBySeason and ListBySeries
//  8. a season keeps its identifier when its folder is renamed — checks: the
//     returned ID, FolderName, Title and NumberingMode
//  269. a season's own cover round-trips, changes and clears (#75, ADR 0043)
//     — checks, after a write with a cover, a write with another, and a write
//     with none: Season.ImageID on the value Upsert returns and on the row
//     ListBySeries and ListByLibraryLean each read back; and on every read,
//     that a sibling season never given a cover reads nil
//  270. a season's and a series' portrait poster round-trips, changes and
//     clears, independently of the cover (#86) — checks, after a write with a
//     poster, a write with another, and a write with none: Season.PosterID on
//     the value Upsert returns and on the row Get, ListBySeries and
//     ListByLibraryLean each read back; Series.PosterID on the value Upsert
//     returns and on the row Get, List and ListIncludingTombstoned read back;
//     that the ImageID written beside it reads back unchanged; and that a
//     sibling season and series never given a poster read nil
//  271. a film's portrait poster round-trips, changes and clears,
//     independently of its frame (#109, ADR 0047) — checks, after a write with
//     a poster, a write with another, and a write with none: Movie.PosterID on
//     the value Upsert returns and on the row Get, List and
//     ListIncludingTombstoned each read back; that the ImageID written beside
//     it reads back unchanged; and that a sibling film never given a poster
//     reads nil
//  272. a file's embedded cover stream round-trips, changes and clears (#111)
//     — checks, after a probe write with a cover at index 2, one with it at
//     index 0 and one with none: MediaFile.CoverStreamIndex on the value
//     UpsertMany returns and on the row Get, GetWithTracks, ListByLibrary and
//     MediaFileByLocation each read back; that the VideoStreamIndex written
//     beside it reads back unchanged; and that a sibling file only the walk
//     has seen reads nil
//  9. two files claiming the same episode slot collide — checks: that the
//     second write returns ErrConflict rather than overwriting the first
//  46. a batch of episodes commits around the one that collides — checks: the
//     length of the returned results and their alignment with the batch, the
//     ID, EpisodeNumber, MediaFileID and Title of each accepted row read back
//     through Get, that the colliding row's Err is ErrConflict and its Episode
//     the zero value, and what ListBySeason reports afterwards — the slot's
//     original occupant kept, and no episode playing from the file that lost
//  47. writing an empty batch of episodes does nothing — checks: the results and
//     the error a nil and an empty slice each return, and that the season is
//     still empty afterwards
//  188. an episode naming a series its season does not belong to is refused —
//     checks: ErrConflict from Upsert, and that neither the season nor the
//     wrongly named series lists an episode afterwards (#321)
//  189. an episode cannot be moved to a season of another series under its old
//     series — checks: ErrConflict from the re-pointing Upsert, and the
//     SeriesID, SeasonID, SeasonNumber and Title Get reads back unchanged
//  190. a batch of episodes commits around the one naming the wrong series —
//     checks: ErrConflict on that row's result alone, the two consistent rows
//     read back through Get, and what ListBySeason reports afterwards
//  191. an episode moved with both its season and its series is listed under
//     the new series — checks: that the Upsert succeeds, and the SeriesID and
//     SeasonID ListByLibraryIncludingTombstoned reports for it
//  49. every season under a root comes back grouped by its series — checks: the
//     (Season.SeriesID, Season.Number) pairs ListByLibrary returns and their
//     order, the Season.EpisodeCount on each row, that a series holding no
//     seasons contributes nothing, that no season under a second root
//     appears while that root still lists its own, and that
//     ListByLibraryLean returns the identical rows and order with
//     EpisodeCount always zero
//  50. every episode under a root comes back grouped by its series — checks: the
//     (Episode.SeriesID, SeasonNumber, EpisodeNumber) triples
//     ListByLibraryIncludingTombstoned returns and their order, the Title,
//     SeasonID and MediaFileID on each row, that a season holding no episodes
//     contributes nothing, and that no episode under a second root appears
//     while that root still lists its own
//  51. a root holding no series at all lists nothing — checks: the rows and the
//     error both ListByLibrary calls return for such a root and for an
//     identifier no root ever had, against a second root whose rows are
//     readable throughout
//  10. the household profile is there from the first migration — checks:
//     User.ID, User.Name, and ErrNotFound for any other profile
//  11. playback progress is idempotent — checks: the row count after two
//     writes, and the position, duration and completed flag read back
//  12. playback progress outlives the title it points at — checks: that
//     tombstoning the media file leaves the progress row untouched, that it is
//     still listed by ListUnfinished, and that re-indexing the file resurrects
//     the same MediaFile.ID with a nil DeletedAt and does not disturb the
//     position
//  13. a position the schema cannot accept is refused — checks: ErrConflict for
//     a negative position, an item type that is not playable, and a profile
//     that does not exist
//  14. continue-watching excludes finished titles, newest first — checks: the
//     identifiers returned by ListUnfinished, their order, the effect of a
//     limit, and, against more unfinished titles than one page holds, the rows
//     a zero limit returns against the rows NoLimit does
//  15. a continue-watching row carries the title it names — checks: the ItemIDs
//     ListContinueWatching returns and their order, the Title, SeriesTitle,
//     SeasonNumber, EpisodeNumber and LibraryID on a movie row and on an episode row, the
//     exclusion of a finished title, the exclusion of one whose title has been
//     deleted, and, against more titles in progress than one page holds, the
//     rows a zero limit returns against the rows NoLimit does
//  53. a series' episode positions are read in one call — checks: the ItemIDs
//     ListEpisodesBySeries returns, finished and unfinished alike, the
//     PositionSeconds, Completed, ItemType, UserID and UpdatedAt of each, that
//     an untouched episode, another series' episode and a film contribute
//     nothing, and that another profile gets an empty list (#1329)
//  16. unmatched files are replaced per root rather than accumulated — checks:
//     the rows after each replacement, the minted identifiers, the LibraryID
//     pointer, and ErrConflict for two records of the same path
//  17. an empty season is pruned while a populated one survives — checks: the
//     count DeleteEmptyForLibrary returns, the seasons ListBySeries reports
//     afterwards, and that a season under another root is untouched
//  18. an empty series is pruned only once its seasons have gone — checks: the
//     count from Series().DeleteEmptyForLibrary before and after the seasons
//     were pruned, and Series().List after each
//  19. Touch moves a series' UpdatedAt and nothing else — checks: UpdatedAt
//     before and after, Title, Year and AddedAt across it, and the error for an
//     identifier the index does not hold
//  202. a series carries when its newest live episode was first indexed —
//     checks: Series.NewestEpisodeAddedAt through List and Get for a series
//     whose newest episode is live, one whose newest episode's file is
//     tombstoned, and one with no episode row at all, and that Series.AddedAt
//     stays the series row's own (#1313)
//
// Out of scope:
//   - Concurrent writers. The writer pool is one connection by construction, so
//     there is nothing to interleave; a test would be asserting SetMaxOpenConns.
//   - Two roots sharing a name or a path within one configuration. Validate
//     refuses that configuration before Sync ever sees it, and config_test.go
//     tables both cases; asserting here as well would pin which of the two
//     layers rejects it first.
//   - Query plans. Whether a listing uses the index built for it is a
//     performance question, and EXPLAIN QUERY PLAN output is not a stable
//     contract to assert against.
package storage_test

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// defaultPage is how many rows the two continue-watching listings return to a
// caller that names no limit.
//
// It is restated here because the package's own constant is unexported and
// these scenarios assert from outside it — which is the point: a page size only
// the package knows about is not one a caller can be shown to get.
const defaultPage = 50

// deref returns what p points at, or an untyped nil for a nil p, so that an
// expectation written as a plain value compares unequal to a missing one.
func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// indexRows keys rows by the identifier key returns for each, so a scenario can
// ask several read paths for the same row by its identifier.
func indexRows[T any](rows []T, key func(T) string) map[string]T {
	indexed := make(map[string]T, len(rows))
	for _, row := range rows {
		indexed[key(row)] = row
	}
	return indexed
}

// storedTime is what a timestamp looks like after a round trip: UTC, truncated
// to the second. Assertions compare against this rather than against the value
// they passed in, because storing more precision than is read back would make a
// round-tripped value compare unequal to itself.
func storedTime(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// seedRoot reconciles one library root into the index and returns it as stored.
func seedRoot(t *testing.T, db *storage.DB, name, path string, kind library.Type) library.Library {
	t.Helper()

	synced, err := db.Libraries().Sync(t.Context(), []library.Library{
		{Name: name, Type: kind, Path: path},
	})
	if err != nil {
		t.Fatalf("seeding the library root %q: %v", name, err)
	}
	if len(synced) != 1 {
		t.Fatalf("Sync returned %d roots, want 1", len(synced))
	}
	return synced[0]
}

// seedFile indexes one walked file under a root and returns it as stored. Only
// the location and stat fields are set, which is exactly what a walk knows
// before ffprobe has run.
func seedFile(t *testing.T, db *storage.DB, libraryID, relativePath string) library.MediaFile {
	t.Helper()

	stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID:    libraryID,
		RelativePath: relativePath,
		SizeBytes:    4096,
		ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("indexing %q: %v", relativePath, err)
	}
	return stored
}

// seedMovie writes a film against a file and returns it as stored.
func seedMovie(t *testing.T, db *storage.DB, libraryID, mediaFileID, title string) library.Movie {
	t.Helper()

	stored, err := db.Movies().Upsert(t.Context(), library.Movie{
		LibraryID:   libraryID,
		MediaFileID: mediaFileID,
		Title:       title,
	})
	if err != nil {
		t.Fatalf("writing the movie %q: %v", title, err)
	}
	return stored
}

// seedSeries writes a series under a root, keyed on its folder, and returns it
// as stored.
func seedSeries(t *testing.T, db *storage.DB, libraryID, folderName string) library.Series {
	t.Helper()

	stored, err := db.Series().Upsert(t.Context(), library.Series{
		LibraryID:  libraryID,
		FolderName: folderName,
		Title:      folderName,
	})
	if err != nil {
		t.Fatalf("writing the series %q: %v", folderName, err)
	}
	return stored
}

// seedSeason writes a numbered season under a series and returns it as stored.
// It carries no episodes, which is what the prune scenarios are about.
func seedSeason(t *testing.T, db *storage.DB, seriesID string, number int) library.Season {
	t.Helper()

	stored, err := db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID:      seriesID,
		Number:        number,
		FolderName:    "Staffel " + strconv.Itoa(number),
		NumberingMode: library.NumberingSeasonRelative,
	})
	if err != nil {
		t.Fatalf("writing season %d: %v", number, err)
	}
	return stored
}

// seedEpisode indexes a file and writes an episode playing from it, which is
// what makes a season non-empty.
func seedEpisode(t *testing.T, db *storage.DB, libraryID, seriesID, seasonID string,
	seasonNumber, episodeNumber int, title string) library.Episode {
	t.Helper()

	file := seedFile(t, db, libraryID, title+".mp4")
	stored, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
		SeriesID:      seriesID,
		SeasonID:      seasonID,
		MediaFileID:   file.ID,
		SeasonNumber:  seasonNumber,
		EpisodeNumber: episodeNumber,
		Title:         title,
	})
	if err != nil {
		t.Fatalf("writing the episode %q: %v", title, err)
	}
	return stored
}

// mustGetMovie reads a film back by identifier, failing the test if it is not
// there — for a scenario asserting on fields of a row it has just written.
func mustGetMovie(t *testing.T, db *storage.DB, id string) library.Movie {
	t.Helper()
	got, err := db.Movies().Get(t.Context(), id)
	if err != nil {
		t.Fatalf("Movies().Get(%q) = %v, want the film", id, err)
	}
	return got
}

// mustGetSeries is mustGetMovie for a series.
func mustGetSeries(t *testing.T, db *storage.DB, id string) library.Series {
	t.Helper()
	got, err := db.Series().Get(t.Context(), id)
	if err != nil {
		t.Fatalf("Series().Get(%q) = %v, want the series", id, err)
	}
	return got
}

// mustGetSeason is mustGetMovie for a season.
func mustGetSeason(t *testing.T, db *storage.DB, id string) library.Season {
	t.Helper()
	got, err := db.Seasons().Get(t.Context(), id)
	if err != nil {
		t.Fatalf("Seasons().Get(%q) = %v, want the season", id, err)
	}
	return got
}

// mustGetEpisode is mustGetMovie for an episode.
func mustGetEpisode(t *testing.T, db *storage.DB, id string) library.Episode {
	t.Helper()
	got, err := db.Episodes().Get(t.Context(), id)
	if err != nil {
		t.Fatalf("Episodes().Get(%q) = %v, want the episode", id, err)
	}
	return got
}

// seedProgress records a playback position for the household profile.
func seedProgress(t *testing.T, db *storage.DB, itemType library.ItemType, itemID string, position float64, completed bool) library.Progress {
	t.Helper()

	stored, err := db.Progress().Upsert(t.Context(), library.Progress{
		UserID:          library.HouseholdUserID,
		ItemType:        itemType,
		ItemID:          itemID,
		PositionSeconds: position,
		DurationSeconds: 5400,
		Completed:       completed,
	})
	if err != nil {
		t.Fatalf("recording progress against %q: %v", itemID, err)
	}
	return stored
}

// TestRepositories checks the nine repositories and the schema constraints they
// rely on. See the file header for the scenario list.
func TestRepositories(t *testing.T) {
	t.Parallel()

	t.Run("a library root is minted once and reconciled in place", func(t *testing.T) {
		// Attributes checked: Library.ID across three Syncs, Library.CreatedAt,
		// Library.Name, Library.Path, and the contents of List.
		t.Parallel()

		db := openIndex(t)
		configured := []library.Library{
			{Name: "Filme", Type: library.TypeMovie, Path: "/media/filme"},
			{Name: "Serien", Type: library.TypeSeries, Path: "/media/serien"},
		}

		first, err := db.Libraries().Sync(t.Context(), configured)
		if err != nil {
			t.Fatalf("the first Sync() = %v, want nil", err)
		}
		if len(first) != 2 {
			t.Fatalf("Sync returned %d roots, want 2 in configured order", len(first))
		}
		if first[0].Name != "Filme" || first[1].Name != "Serien" {
			t.Errorf("Sync returned %q then %q, want them in the order they were configured",
				first[0].Name, first[1].Name)
		}
		for _, root := range first {
			if got, want := root.ID[:3], library.PrefixLibrary+"_"; got != want {
				t.Errorf("Library.ID = %q, want it to carry the %q prefix", root.ID, want)
			}
			if root.CreatedAt.IsZero() {
				t.Errorf("Library{%s}.CreatedAt is the zero time", root.Name)
			}
		}

		// The identity of a root is its path, because the configuration file has
		// no identifier field. Reconciling the same configuration twice must
		// therefore mint nothing: every media_file, movie and series row already
		// references the identifier from the first run.
		second, err := db.Libraries().Sync(t.Context(), configured)
		if err != nil {
			t.Fatalf("the second Sync() = %v, want nil", err)
		}
		for i := range first {
			if second[i].ID != first[i].ID {
				t.Errorf("Sync minted a new ID for %q: %q then %q — every row referencing the "+
					"first one is now orphaned", first[i].Name, first[i].ID, second[i].ID)
			}
			if !second[i].CreatedAt.Equal(storedTime(first[i].CreatedAt)) {
				t.Errorf("Library{%s}.CreatedAt moved from %v to %v across a no-op Sync",
					first[i].Name, first[i].CreatedAt, second[i].CreatedAt)
			}
			// Nothing changed, so nothing is written: restarting the server must
			// not touch updated_at on every root every time.
			if !second[i].UpdatedAt.Equal(storedTime(first[i].UpdatedAt)) {
				t.Errorf("Library{%s}.UpdatedAt moved from %v to %v across a no-op Sync",
					first[i].Name, first[i].UpdatedAt, second[i].UpdatedAt)
			}
		}

		// A root whose name changed in the add-on form is updated in place rather
		// than replaced, which is the difference between renaming a library and
		// re-indexing the whole thing.
		renamed, err := db.Libraries().Sync(t.Context(), []library.Library{
			{Name: "Spielfilme", Type: library.TypeMovie, Path: "/media/filme"},
		})
		if err != nil {
			t.Fatalf("Sync() after a rename = %v, want nil", err)
		}
		if renamed[0].ID != first[0].ID {
			t.Errorf("renaming a root changed its ID from %q to %q", first[0].ID, renamed[0].ID)
		}
		if got, want := renamed[0].Name, "Spielfilme"; got != want {
			t.Errorf("Library.Name = %q, want %q", got, want)
		}

		// That last Sync named one root. Dropping a root from the configuration
		// must not delete anything: a typo in the add-on form would otherwise wipe
		// an index whose only recovery is a full rescan of the collection.
		listed, err := db.Libraries().List(t.Context())
		if err != nil {
			t.Fatalf("List() = %v, want nil", err)
		}
		if len(listed) != 2 {
			t.Fatalf("List() returned %d roots, want both — a root missing from the "+
				"configuration is not a root to delete", len(listed))
		}
		// Listed by name: "Serien" sorts after "Spielfilme".
		if listed[0].Name != "Serien" || listed[1].Name != "Spielfilme" {
			t.Errorf("List() returned %q then %q, want them ordered by name",
				listed[0].Name, listed[1].Name)
		}

		got, err := db.Libraries().Get(t.Context(), first[0].ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the renamed root", err)
		}
		if got.Name != "Spielfilme" || got.Path != "/media/filme" || got.Type != library.TypeMovie {
			t.Errorf("Get() = %+v, want the renamed root at its unchanged path", got)
		}
		if _, err := db.Libraries().Get(t.Context(), "lb_does_not_exist"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Get() for an unknown root = %v, want ErrNotFound", err)
		}
	})

	t.Run("a root remounted at a new path keeps its identifier", func(t *testing.T) {
		// Attributes checked: Library.ID and CreatedAt across the move, the stored
		// Path afterwards, the number of rows in the index, and that a genuinely
		// new root still gets a fresh identifier.
		t.Parallel()

		// Remounting is a normal thing to do to a NAS — /media/filme becomes
		// /mnt/filme and the household still calls it "Filme". Matching on path
		// alone would insert a second row carrying a name the unique index already
		// holds, so the write would fail, startup would fail, and the supervisor
		// would restart the container into the same failure forever. Falling back
		// to the name is what turns that into an update, and keeps the identifier
		// every media_file row under the root already points at.
		db := openIndex(t)
		before := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, before.ID, "Manitu.mp4")

		after, err := db.Libraries().Sync(t.Context(), []library.Library{
			{Name: "Filme", Type: library.TypeMovie, Path: "/mnt/filme"},
		})
		if err != nil {
			t.Fatalf("Sync() after a remount = %v, want the root updated in place", err)
		}
		if after[0].ID != before.ID {
			t.Errorf("the remounted root has ID %q, was %q — every file indexed under it is "+
				"now orphaned", after[0].ID, before.ID)
		}
		if got, want := after[0].Path, "/mnt/filme"; got != want {
			t.Errorf("Library.Path = %q, want %q: the root moved and the index has to follow",
				got, want)
		}
		if !after[0].CreatedAt.Equal(storedTime(before.CreatedAt)) {
			t.Errorf("Library.CreatedAt moved from %v to %v across a remount",
				before.CreatedAt, after[0].CreatedAt)
		}

		roots, err := db.Libraries().List(t.Context())
		if err != nil {
			t.Fatalf("List() = %v, want nil", err)
		}
		if len(roots) != 1 {
			t.Errorf("List() returned %d roots after a remount, want the one that moved", len(roots))
		}
		// The files under it are still attributed to it, which is the point of
		// keeping the identifier rather than minting a new one.
		files, err := db.MediaFiles().ListByLibrary(t.Context(), before.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}
		if len(files) != 1 || files[0].ID != file.ID {
			t.Errorf("the remounted root holds %v, want the file indexed before it moved", files)
		}

		// A root that matches neither an indexed path nor an indexed name is new.
		fresh, err := db.Libraries().Sync(t.Context(), []library.Library{
			{Name: "Filme", Type: library.TypeMovie, Path: "/mnt/filme"},
			{Name: "Serien", Type: library.TypeSeries, Path: "/mnt/serien"},
		})
		if err != nil {
			t.Fatalf("Sync() adding a root = %v, want nil", err)
		}
		if fresh[1].ID == fresh[0].ID || fresh[1].ID == "" {
			t.Errorf("the new root was given ID %q, want one of its own", fresh[1].ID)
		}
	})

	t.Run("an indexed file keeps its identifier across a re-probe", func(t *testing.T) {
		// Attributes checked: MediaFile.ID and CreatedAt across two writes, and
		// every probe-derived field read back through MediaFileByLocation.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

		const path = "Der Schuh des Manitu (2001)/Der Schuh des Manitu.mp4"
		walked := library.MediaFile{
			LibraryID:    root.ID,
			RelativePath: path,
			SizeBytes:    1_234_567_890,
			// A modification time with nanoseconds, because this one column is
			// stored as a Unix nanosecond count rather than as a truncated
			// timestamp: it is compared and never displayed.
			ModTime: time.Date(2024, 3, 1, 12, 0, 0, 123456789, time.UTC),
		}

		first, err := storagetest.UpsertMediaFile(t.Context(), db, walked)
		if err != nil {
			t.Fatalf("Upsert() = %v, want nil", err)
		}
		if got, want := first.ID[:3], library.PrefixMediaFile+"_"; got != want {
			t.Errorf("MediaFile.ID = %q, want the %q prefix", first.ID, want)
		}
		if first.Playable {
			t.Error("a file that has only been walked is Playable; an unexamined file must not " +
				"be offered to a client")
		}

		// The probe is a separate pass, and it arrives with no identifier of its
		// own — the file is looked up by (root, relative path). Reusing the
		// identifier is what stops a re-probe from orphaning the progress recorded
		// against the title this file belongs to.
		probed := first
		probed.ID = ""
		probed.SizeBytes = 1_234_567_890
		probed.Container = new("mp4")
		probed.VideoCodec = new("h264")
		probed.AudioCodec = new("aac")
		probed.DurationSeconds = new(5432.5)
		probed.Width = new(1920)
		probed.Height = new(1080)
		// What a frame costs to decode rather than how large it is. The
		// extraction gate scales its pixel budget by these two (#205) and reads
		// them off this row rather than off the probe that produced them, so a
		// column that dropped either would leave every rescan gating on the
		// baseline again — silently, since the answer would still be a verdict.
		probed.PixFmt = new("yuv420p10le")
		probed.BitsPerRawSample = new(int64(10))
		// Which stream all three of the fields above were read off (#207). Two
		// rather than zero: it is the index of a picture track sitting behind an
		// artwork track and a sound track, which is an ordinary file, and it is
		// the one value a column that silently stored a constant could not
		// produce. The extraction pass maps by this number, so a column that
		// dropped it would leave the scan skipping every file it had rather than
		// decoding the wrong one — a whole library without pictures, and no error
		// anywhere.
		probed.VideoStreamIndex = new(2)
		probed.BitrateBps = new(int64(8_000_000))
		probed.Faststart = new(true)
		probed.Playable = true
		probed.ProbedAt = new(time.Date(2024, 4, 2, 9, 30, 15, 500_000_000, time.UTC))
		// What the file says about itself (#598). Set on the re-probe rather
		// than on the first insert, so they travel through the ON CONFLICT
		// update — the SET list there is written out by hand, and a column
		// missing from it stores on a new row and never again. Season zero
		// rather than one: it is a real season (specials) and the value a
		// column that turned NULL into 0, or 0 into NULL, would get wrong.
		probed.TagTitle = new("Pilot")
		probed.TagYear = new(2008)
		probed.TagGenre = new("Drama")
		probed.TagDescription = new("A chemistry teacher.\nA diagnosis.")
		probed.TagShow = new("Breaking Bad")
		probed.TagSeason = new(0)
		probed.TagEpisode = new(7)
		probed.TagEpisodeID = new("S00E07")
		probed.TagMediaKind = new(10)

		second, err := storagetest.UpsertMediaFile(t.Context(), db, probed)
		if err != nil {
			t.Fatalf("the re-probe Upsert() = %v, want nil", err)
		}
		if second.ID != first.ID {
			t.Fatalf("the re-probe minted %q for the file already indexed as %q; identifiers "+
				"have to survive a rescan", second.ID, first.ID)
		}
		if !second.CreatedAt.Equal(first.CreatedAt) {
			t.Errorf("MediaFile.CreatedAt moved from %v to %v across a re-probe",
				first.CreatedAt, second.CreatedAt)
		}

		read, err := storagetest.MediaFileByLocation(t.Context(), db, root.ID, path)
		if err != nil {
			t.Fatalf("MediaFileByLocation() = %v, want the probed file", err)
		}
		if read.ID != first.ID {
			t.Errorf("MediaFileByLocation().ID = %q, want %q", read.ID, first.ID)
		}
		if !read.ModTime.Equal(walked.ModTime) {
			t.Errorf("MediaFile.ModTime = %v, want %v exactly — change detection compares it "+
				"against what stat reports", read.ModTime, walked.ModTime)
		}
		if read.SizeBytes != walked.SizeBytes {
			t.Errorf("MediaFile.SizeBytes = %d, want %d", read.SizeBytes, walked.SizeBytes)
		}
		if read.Container == nil || *read.Container != "mp4" {
			t.Errorf("MediaFile.Container = %v, want mp4", read.Container)
		}
		if read.VideoCodec == nil || *read.VideoCodec != "h264" {
			t.Errorf("MediaFile.VideoCodec = %v, want h264", read.VideoCodec)
		}
		if read.AudioCodec == nil || *read.AudioCodec != "aac" {
			t.Errorf("MediaFile.AudioCodec = %v, want aac", read.AudioCodec)
		}
		if read.DurationSeconds == nil || *read.DurationSeconds != 5432.5 {
			t.Errorf("MediaFile.DurationSeconds = %v, want 5432.5", read.DurationSeconds)
		}
		if read.Width == nil || *read.Width != 1920 || read.Height == nil || *read.Height != 1080 {
			t.Errorf("MediaFile frame size = %v x %v, want 1920 x 1080", read.Width, read.Height)
		}
		if read.PixFmt == nil || *read.PixFmt != "yuv420p10le" {
			t.Errorf("MediaFile.PixFmt = %v, want yuv420p10le — the thumbnail pass reads this "+
				"column to decide whether a frame is worth forking ffmpeg for, and a nil here "+
				"admits a decode four times the budget it was measured against", read.PixFmt)
		}
		if read.BitsPerRawSample == nil || *read.BitsPerRawSample != 10 {
			t.Errorf("MediaFile.BitsPerRawSample = %v, want 10 — it is the only evidence of depth "+
				"for a pixel format whose own name carries none", read.BitsPerRawSample)
		}
		if read.VideoStreamIndex == nil || *read.VideoStreamIndex != 2 {
			t.Errorf("MediaFile.VideoStreamIndex = %v, want 2 — the thumbnail pass maps ffmpeg to "+
				"this exact stream, which is what keeps the geometry two fields up and the frame "+
				"that gets decoded describing the same track", read.VideoStreamIndex)
		}
		if read.BitrateBps == nil || *read.BitrateBps != 8_000_000 {
			t.Errorf("MediaFile.BitrateBps = %v, want 8000000", read.BitrateBps)
		}
		if read.Faststart == nil || !*read.Faststart {
			t.Errorf("MediaFile.Faststart = %v, want true — it decides whether playback can "+
				"begin before the whole file is reachable", read.Faststart)
		}
		if !read.Playable {
			t.Error("MediaFile.Playable = false after a successful probe")
		}
		// Nil means "the probe recorded nothing", and it has to survive the round
		// trip as nil rather than as an empty string: the two mean different things
		// for a playability reason.
		if read.PlayabilityReason != nil {
			t.Errorf("MediaFile.PlayabilityReason = %v, want nil for a file that plays", read.PlayabilityReason)
		}
		if read.ProbedAt == nil || !read.ProbedAt.Equal(storedTime(*probed.ProbedAt)) {
			t.Errorf("MediaFile.ProbedAt = %v, want %v", read.ProbedAt, storedTime(*probed.ProbedAt))
		}
		// Each tag compared on its own, so a transposition between two columns
		// of the same type — the one mistake scanMediaFile cannot catch for
		// itself — names both fields it swapped.
		for _, tag := range []struct {
			field     string
			got, want any
		}{
			{"TagTitle", deref(read.TagTitle), "Pilot"},
			{"TagYear", deref(read.TagYear), 2008},
			{"TagGenre", deref(read.TagGenre), "Drama"},
			{"TagDescription", deref(read.TagDescription), "A chemistry teacher.\nA diagnosis."},
			{"TagShow", deref(read.TagShow), "Breaking Bad"},
			{"TagSeason", deref(read.TagSeason), 0},
			{"TagEpisode", deref(read.TagEpisode), 7},
			{"TagEpisodeID", deref(read.TagEpisodeID), "S00E07"},
			{"TagMediaKind", deref(read.TagMediaKind), 10},
		} {
			if tag.got != tag.want {
				t.Errorf("MediaFile.%s = %v after a re-probe, want %v", tag.field, tag.got, tag.want)
			}
		}

		// A file that could not be played carries a reason a human can act on.
		unplayable := seedFile(t, db, root.ID, "Kaputt/Kaputt.mp4")
		unplayable.Playable = false
		unplayable.PlayabilityReason = new("unsupported audio codec: ac3")
		if _, err := storagetest.UpsertMediaFile(t.Context(), db, unplayable); err != nil {
			t.Fatalf("recording an unplayable file: %v", err)
		}
		readBack, err := db.MediaFiles().Get(t.Context(), unplayable.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the unplayable file", err)
		}
		if readBack.PlayabilityReason == nil || *readBack.PlayabilityReason == "" {
			t.Error("an unplayable file carries no reason; nothing is dropped silently")
		}
		// A file only the walk has seen has nothing to say about what its frames
		// would cost, and that has to survive as nil rather than as an empty
		// string and a zero: the decode gate reads a nil format as "assume the
		// baseline", while "" would go through the family table and come back
		// unrecognized — the same verdict reached by accident.
		if readBack.PixFmt != nil || readBack.BitsPerRawSample != nil {
			t.Errorf("MediaFile.PixFmt = %v and BitsPerRawSample = %v for a file nothing has "+
				"probed, want both nil", readBack.PixFmt, readBack.BitsPerRawSample)
		}
		// And nothing to say about which stream to decode either, which the
		// thumbnail pass reads as "do not fork" rather than as stream zero. A
		// column that came back as a zero for an unprobed row would send ffmpeg
		// at the first stream of every file nobody has examined — the exact guess
		// #207 removed, reintroduced by a scan of a NULL.
		if readBack.VideoStreamIndex != nil {
			t.Errorf("MediaFile.VideoStreamIndex = %v for a file nothing has probed, want nil",
				readBack.VideoStreamIndex)
		}
		// An untagged file has to come back untagged: nil, not "" or 0, which
		// the indexing rules would read as a title or a season it never had.
		if readBack.TagTitle != nil || readBack.TagYear != nil || readBack.TagGenre != nil ||
			readBack.TagDescription != nil || readBack.TagShow != nil || readBack.TagSeason != nil ||
			readBack.TagEpisode != nil || readBack.TagEpisodeID != nil || readBack.TagMediaKind != nil {
			t.Errorf("an untagged file read back with a tag set: %+v", readBack)
		}

		// Listing is by path, because a scan compares it against what the walk saw
		// to find the files that have disappeared.
		files, err := db.MediaFiles().ListByLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}
		if len(files) != 2 || files[0].RelativePath > files[1].RelativePath {
			t.Errorf("ListByLibrary() returned %d files, out of path order", len(files))
		}

		// MeasureByLibrary's count is what scanner.loadRoot checks before it ever
		// calls ListByLibrary, so the two have to agree on how many rows a root
		// holds.
		if count, _, err := db.MediaFiles().MeasureByLibrary(t.Context(), root.ID); err != nil || count != len(files) {
			t.Errorf("MeasureByLibrary() count = %d, %v, want %d, nil — a count that disagreed with "+
				"ListByLibrary would let loadRoot's own bound check pass or fail on the wrong "+
				"root size", count, err, len(files))
		}

		if _, err := storagetest.MediaFileByLocation(t.Context(), db, root.ID, "Nichts.mp4"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFileByLocation() for a path that is not indexed = %v, want ErrNotFound", err)
		}
	})

	t.Run("a file under a root that does not exist is refused", func(t *testing.T) {
		// Attributes checked: that the write returns an error unwrapping to
		// ErrConflict.
		t.Parallel()

		db := openIndex(t)

		// SQLite has foreign keys off by default, so this assertion is really about
		// whether the connection pragma took: without it the row would be accepted
		// and every ON DELETE CASCADE in the schema would be inert.
		_, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:    "lb_never_configured",
			RelativePath: "Irgendwas.mp4",
			SizeBytes:    1,
			ModTime:      time.Now(),
		})
		if !errors.Is(err, storage.ErrConflict) {
			t.Errorf("Upsert() under an unknown root = %v, want ErrConflict — the foreign key "+
				"is not being enforced", err)
		}
	})

	t.Run("tombstoning a file hides the title that played from it", func(t *testing.T) {
		// Attributes checked: MediaFile.DeletedAt after the tombstone, ErrNotFound
		// from Movies().Get, that MediaFiles().Get still answers, and the error
		// from a second tombstone.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, root.ID, "Manitu.mp4")
		movie := seedMovie(t, db, root.ID, file.ID, "Der Schuh des Manitu")

		// This is how a scan stops serving a title whose file has disappeared since
		// issue #98: mark the file rows and the movie stops being listed, without a
		// cascade that would take the row a later resurrection needs.
		if err := db.MediaFiles().Tombstone(t.Context(), file.ID); err != nil {
			t.Fatalf("Tombstone() = %v, want nil", err)
		}
		marked, err := db.MediaFiles().Get(t.Context(), file.ID)
		if err != nil {
			t.Fatalf("MediaFiles().Get() after the tombstone = %v, want the row still readable: "+
				"the scanner reads it to decide whether to resurrect or re-tombstone it", err)
		}
		if marked.DeletedAt == nil {
			t.Error("MediaFile.DeletedAt is nil after Tombstone(); nothing marks the row as gone")
		}
		if _, err := db.Movies().Get(t.Context(), movie.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Movies().Get() after the file was tombstoned = %v, want ErrNotFound — the "+
				"household must not be able to open a title whose file the mount no longer has", err)
		}

		// A scan tombstoning a file it has already tombstoned has nothing to report.
		// That the second call also leaves deleted_at where it was is asserted in
		// mediafile_soft_delete_test.go, which can back-date the first stamp and so
		// tell "unchanged" from "rewritten inside the same second".
		if err := db.MediaFiles().Tombstone(t.Context(), file.ID); err != nil {
			t.Errorf("the second Tombstone() = %v, want nil", err)
		}
		if _, err := db.MediaFiles().Get(t.Context(), file.ID); err != nil {
			t.Errorf("MediaFiles().Get() after the second tombstone = %v, want the row", err)
		}
	})

	t.Run("a batch of files is tombstoned in one call", func(t *testing.T) {
		// Attributes checked: MediaFile.DeletedAt for every identifier in the
		// batch, ErrNotFound from Movies().Get and Episodes().Get for the titles
		// that played from them, the file left out of the batch reading back with
		// a nil DeletedAt and its movie still readable, and the error from a
		// second call.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		// Both title kinds hang off the batch, because the filter this leans on is
		// written once per repository: a join added to MovieRepo and forgotten on
		// EpisodeRepo would still look right from the film side alone.
		manitu := seedFile(t, db, films.ID, "Manitu.mp4")
		manituFilm := seedMovie(t, db, films.ID, manitu.ID, "Der Schuh des Manitu")
		casablanca := seedFile(t, db, films.ID, "Casablanca.mp4")
		casablancaFilm := seedMovie(t, db, films.ID, casablanca.ID, "Casablanca")

		dark := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 1)
		episode := seedEpisode(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse")

		// Named but never batched: a statement whose IN list came out wrong would
		// otherwise be indistinguishable from one that marked the whole table.
		kept := seedFile(t, db, films.ID, "Bleibt.mp4")
		keptFilm := seedMovie(t, db, films.ID, kept.ID, "Bleibt liegen")

		// One call rather than one per row is the point: a scan whose folder's
		// worth of files vanished opens a transaction per file otherwise.
		removed := []string{manitu.ID, casablanca.ID, episode.MediaFileID}
		if err := db.MediaFiles().TombstoneMany(t.Context(), removed); err != nil {
			t.Fatalf("TombstoneMany() = %v, want nil", err)
		}

		for _, id := range removed {
			file, err := db.MediaFiles().Get(t.Context(), id)
			if err != nil {
				t.Errorf("MediaFiles().Get(%q) after TombstoneMany() = %v, want the row still "+
					"readable — tombstoning never deletes one", id, err)
				continue
			}
			if file.DeletedAt == nil {
				t.Errorf("MediaFile{%s}.DeletedAt is nil after TombstoneMany(); the row was not "+
					"marked at all", id)
			}
		}
		for _, id := range []string{manituFilm.ID, casablancaFilm.ID} {
			if err := errOf(db.Movies().Get(t.Context(), id)); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Movies().Get(%q) after its file was batched away = %v, want ErrNotFound", id, err)
			}
		}
		if err := errOf(db.Episodes().Get(t.Context(), episode.ID)); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Episodes().Get() after its file was batched away = %v, want ErrNotFound", err)
		}

		untouched, err := db.MediaFiles().Get(t.Context(), kept.ID)
		if err != nil {
			t.Errorf("MediaFiles().Get() for the file nobody named = %v, want it untouched — the "+
				"batch marks the identifiers it was given and no others", err)
		} else if untouched.DeletedAt != nil {
			t.Errorf("MediaFile{%s}.DeletedAt = %v for a file left out of the batch, want nil",
				kept.ID, untouched.DeletedAt)
		}
		if err := errOf(db.Movies().Get(t.Context(), keptFilm.ID)); err != nil {
			t.Errorf("Movies().Get() for the film nobody named = %v, want it untouched", err)
		}

		// Same absence-tolerance as Tombstone, for the same reason: a scan marking
		// files it has already marked has nothing to report, and neither has one
		// whose batch carries an identifier the index never held.
		if err := db.MediaFiles().TombstoneMany(t.Context(), append(removed, "mf_never_indexed")); err != nil {
			t.Errorf("the second TombstoneMany() = %v, want nil", err)
		}
	})

	t.Run("tombstoning an empty set of files does nothing", func(t *testing.T) {
		// Attributes checked: the error a nil and an empty slice each return, and
		// that the seeded file still reads back with a nil DeletedAt and its movie
		// is still listed afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, root.ID, "Manitu.mp4")
		movie := seedMovie(t, db, root.ID, file.ID, "Der Schuh des Manitu")

		// A scan where nothing vanished reaches this with an empty set, which is
		// the common case rather than the edge one — and an UPDATE built from an
		// empty IN list is a syntax error, so the guard has to come before the SQL.
		for _, tc := range []struct {
			name string
			ids  []string
		}{
			{name: "a nil slice", ids: nil},
			{name: "an empty slice", ids: []string{}},
		} {
			if err := db.MediaFiles().TombstoneMany(t.Context(), tc.ids); err != nil {
				t.Errorf("TombstoneMany() with %s = %v, want nil", tc.name, err)
			}
		}

		stored, err := db.MediaFiles().Get(t.Context(), file.ID)
		if err != nil {
			t.Errorf("MediaFiles().Get() after an empty TombstoneMany() = %v, want the file still "+
				"indexed", err)
		} else if stored.DeletedAt != nil {
			t.Errorf("MediaFile.DeletedAt = %v after an empty TombstoneMany(), want nil — an empty "+
				"batch that marked anything would mark every row under the root", stored.DeletedAt)
		}
		if err := errOf(db.Movies().Get(t.Context(), movie.ID)); err != nil {
			t.Errorf("Movies().Get() after an empty TombstoneMany() = %v, want the film still there", err)
		}
	})

	t.Run("a tombstone batch spanning more than one chunk still commits as one call", func(t *testing.T) {
		// Attributes checked: a batch past idChunkSize (500, unexported
		// — this seeds two chunks plus one row) succeeds in one call and sets
		// DeletedAt on every named file, and a file left out of the batch keeps a
		// nil DeletedAt.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

		const batchSize = 1001 // > 2 * idChunkSize, so it issues 3 UPDATEs
		ids := make([]string, batchSize)
		for i := range ids {
			ids[i] = seedFile(t, db, root.ID, "Film-"+strconv.Itoa(i)+".mp4").ID
		}
		kept := seedFile(t, db, root.ID, "Bleibt.mp4")

		if err := db.MediaFiles().TombstoneMany(t.Context(), ids); err != nil {
			t.Fatalf("TombstoneMany() with a %d-id batch = %v, want nil", batchSize, err)
		}

		for _, id := range ids {
			file, err := db.MediaFiles().Get(t.Context(), id)
			if err != nil {
				t.Fatalf("MediaFiles().Get(%q) after the chunked TombstoneMany() = %v, want the row", id, err)
			}
			if file.DeletedAt == nil {
				t.Fatalf("MediaFile{%s}.DeletedAt is nil after the chunked TombstoneMany(); a chunk "+
					"boundary the placeholder list got wrong would leave a whole group unmarked", id)
			}
		}
		untouched, err := db.MediaFiles().Get(t.Context(), kept.ID)
		if err != nil {
			t.Errorf("MediaFiles().Get() for the file left out of the batch = %v, want it untouched", err)
		} else if untouched.DeletedAt != nil {
			t.Errorf("MediaFile.DeletedAt = %v for the file left out of the batch, want nil",
				untouched.DeletedAt)
		}
	})

	t.Run("a batch of files is written in one call", func(t *testing.T) {
		// Attributes checked: a known file's identifier and CreatedAt staying
		// stable across the batch, a new file minting a fresh identifier, the
		// two rows sharing UpdatedAt, and both reading back with the batch's
		// own values afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		existing := seedFile(t, db, root.ID, "Manitu.mp4")

		reprobed := existing
		reprobed.SizeBytes = 8192
		reprobed.Container = new("mp4")

		fresh := library.MediaFile{
			LibraryID:    root.ID,
			RelativePath: "Casablanca.mp4",
			SizeBytes:    4096,
			ModTime:      time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC),
		}

		// One call rather than one per row is the point: a scan that
		// re-probed a root's worth of files opens a transaction per file
		// otherwise.
		stored, err := db.MediaFiles().UpsertMany(t.Context(), []library.MediaFile{reprobed, fresh})
		if err != nil {
			t.Fatalf("UpsertMany() = %v, want nil", err)
		}
		if len(stored) != 2 {
			t.Fatalf("UpsertMany() returned %d rows for 2 files, want one per row: the caller "+
				"reads a row's outcome by index", len(stored))
		}

		if stored[0].ID != existing.ID {
			t.Errorf("UpsertMany()[0].ID = %q, want %q — re-probing an existing file must not "+
				"mint a new identifier and orphan its progress", stored[0].ID, existing.ID)
		}
		if !stored[0].CreatedAt.Equal(existing.CreatedAt) {
			t.Errorf("UpsertMany()[0].CreatedAt = %v, want %v unchanged", stored[0].CreatedAt, existing.CreatedAt)
		}
		if want := library.PrefixMediaFile + "_"; len(stored[1].ID) < len(want) || stored[1].ID[:len(want)] != want {
			t.Errorf("UpsertMany()[1].ID = %q, want the %q prefix", stored[1].ID, want)
		}
		if stored[1].ID == stored[0].ID {
			t.Errorf("both rows of the batch were written with identifier %q", stored[0].ID)
		}
		if !stored[0].UpdatedAt.Equal(stored[1].UpdatedAt) {
			t.Errorf("UpsertMany() UpdatedAt = %v and %v, want the same instant — a batch's rows "+
				"share one clock read", stored[0].UpdatedAt, stored[1].UpdatedAt)
		}

		read, err := db.MediaFiles().Get(t.Context(), existing.ID)
		if err != nil {
			t.Fatalf("Get() for the re-probed file = %v, want nil", err)
		}
		if read.SizeBytes != 8192 || read.Container == nil || *read.Container != "mp4" {
			t.Errorf("the re-probed file read back as %+v, want the batch's own values", read)
		}

		if _, err := db.MediaFiles().Get(t.Context(), stored[1].ID); err != nil {
			t.Errorf("Get() for the new file = %v, want nil", err)
		}
	})

	t.Run("writing an empty batch of files does nothing", func(t *testing.T) {
		// Attributes checked: the results and the error a nil and an empty
		// slice each return, and that the seeded file is still readable
		// afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, root.ID, "Manitu.mp4")

		// A rescan where nothing was re-probed reaches this with nothing to
		// write, which is the common case rather than the edge one.
		for _, tc := range []struct {
			name  string
			files []library.MediaFile
		}{
			{name: "a nil slice", files: nil},
			{name: "an empty slice", files: []library.MediaFile{}},
		} {
			stored, err := db.MediaFiles().UpsertMany(t.Context(), tc.files)
			if err != nil || stored != nil {
				t.Errorf("UpsertMany() with %s = %v, %v, want nil, nil", tc.name, stored, err)
			}
		}

		if err := errOf(db.MediaFiles().Get(t.Context(), file.ID)); err != nil {
			t.Errorf("MediaFiles().Get() after an empty UpsertMany() = %v, want the file still "+
				"indexed", err)
		}
	})

	t.Run("a batch of files fails together when one belongs to no root", func(t *testing.T) {
		// Attributes checked: the error UpsertMany returns, and that the row
		// ahead of the failing one in the batch was not left committed.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

		ok := library.MediaFile{
			LibraryID: root.ID, RelativePath: "Manitu.mp4",
			SizeBytes: 4096, ModTime: time.Now(),
		}
		// Same foreign-key gap "a file under a root that does not exist is
		// refused" checks for the one-row form, here inside a batch.
		bad := library.MediaFile{
			LibraryID: "lb_never_configured", RelativePath: "Irgendwas.mp4",
			SizeBytes: 1, ModTime: time.Now(),
		}

		_, err := db.MediaFiles().UpsertMany(t.Context(), []library.MediaFile{ok, bad})
		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("UpsertMany() with an unknown root in the batch = %v, want ErrConflict", err)
		}

		// Unlike EpisodeRepo.UpsertMany, a media file batch is all-or-nothing:
		// the row that would otherwise have been written ahead of the
		// failure must not be left standing either.
		files, err := db.MediaFiles().ListByLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}
		if len(files) != 0 {
			t.Errorf("ListByLibrary() after the failed batch = %v, want none written", files)
		}
	})

	t.Run("a root's size and path bytes are measured without listing its rows", func(t *testing.T) {
		// Attributes checked: MeasureByLibrary's count and path bytes against a
		// root holding no files, one holding ASCII and multibyte paths, a second
		// root's own figures staying unaffected by the first's, and an identifier
		// no root ever had.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		other := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		if count, bytes, err := db.MediaFiles().MeasureByLibrary(t.Context(), root.ID); err != nil ||
			count != 0 || bytes != 0 {
			t.Errorf("MeasureByLibrary() for a root nothing has scanned yet = %d, %d, %v, want 0, 0, nil — "+
				"this is every root's first scan, and scanner.loadRoot's row and byte bounds have to "+
				"read that as under the cap rather than as a failure", count, bytes, err)
		}

		// The multibyte path is what tells a byte sum from a rune count:
		// SQLite's length() on TEXT counts characters, so a sum built on it
		// would charge "Film-ü.mp4" 10 rather than the 11 bytes ListByLibrary
		// actually allocates for it.
		const multibyte = "Film-ü.mp4"
		if len(multibyte) != 11 {
			t.Fatalf("fixture %q is %d bytes, want 11 — the source file is no longer NFC UTF-8, "+
				"and the rune-versus-byte claim below would test nothing", multibyte, len(multibyte))
		}
		paths := []string{"Film-0.mp4", "Film-1.mp4", multibyte}
		var want int64
		for _, path := range paths {
			seedFile(t, db, root.ID, path)
			want += int64(len(path))
		}
		seedFile(t, db, other.ID, "Serien-Datei.mp4")

		if count, bytes, err := db.MediaFiles().MeasureByLibrary(t.Context(), root.ID); err != nil ||
			count != len(paths) || bytes != want {
			t.Errorf("MeasureByLibrary() = %d, %d, %v, want %d, %d, nil — a sum that counted runes "+
				"rather than bytes would undercharge every non-ASCII title, and a count or sum that "+
				"included the other root's file would trip scanner.loadRoot's bounds on the strength "+
				"of a library it was never scanning (#524)", count, bytes, err, len(paths), want)
		}
		if count, bytes, err := db.MediaFiles().MeasureByLibrary(t.Context(), other.ID); err != nil ||
			count != 1 || bytes != int64(len("Serien-Datei.mp4")) {
			t.Errorf("MeasureByLibrary() for the second root = %d, %d, %v, want 1, %d, nil",
				count, bytes, err, len("Serien-Datei.mp4"))
		}
		if count, bytes, err := db.MediaFiles().MeasureByLibrary(t.Context(), "lb_never_configured"); err != nil ||
			count != 0 || bytes != 0 {
			t.Errorf("MeasureByLibrary() for an identifier no root ever had = %d, %d, %v, want 0, 0, nil — "+
				"the same no-rows-no-error answer ListByLibrary gives, and SUM over no rows is NULL, "+
				"which has to read back as zero, not as an error the scan would abandon the root over",
				count, bytes, err)
		}
	})

	t.Run("a movie is keyed on the file it plays from", func(t *testing.T) {
		// Attributes checked: Movie.ID and AddedAt across two writes, Title, Year,
		// DurationSeconds, ImageID, and the order and filtering of List.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		classics := seedRoot(t, db, "Klassiker", "/media/klassiker", library.TypeMovie)

		file := seedFile(t, db, films.ID, "Manitu.mp4")
		first := seedMovie(t, db, films.ID, file.ID, "Der Schuh des Manitu")
		if got, want := first.ID[:3], library.PrefixMovie+"_"; got != want {
			t.Errorf("Movie.ID = %q, want the %q prefix", first.ID, want)
		}

		// One file is one film. Re-parsing the filename has to update the row
		// rather than put a second film beside it.
		second, err := db.Movies().Upsert(t.Context(), library.Movie{
			LibraryID:       films.ID,
			MediaFileID:     file.ID,
			Title:           "Der Schuh des Manitu (Director's Cut)",
			Year:            new(2001),
			DurationSeconds: new(5432.5),
			ImageID:         new("img_manitu"),
		})
		if err != nil {
			t.Fatalf("the second Upsert() = %v, want nil", err)
		}
		if second.ID != first.ID {
			t.Errorf("re-parsing minted %q beside %q; the file is the film's identity",
				second.ID, first.ID)
		}
		if !second.AddedAt.Equal(first.AddedAt) {
			t.Errorf("Movie.AddedAt moved from %v to %v; it records when the scanner first "+
				"indexed the film", first.AddedAt, second.AddedAt)
		}

		read, err := db.Movies().Get(t.Context(), first.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the film", err)
		}
		if read.Title != "Der Schuh des Manitu (Director's Cut)" {
			t.Errorf("Movie.Title = %q, want the re-parsed title", read.Title)
		}
		if read.Year == nil || *read.Year != 2001 {
			t.Errorf("Movie.Year = %v, want 2001", read.Year)
		}
		if read.DurationSeconds == nil || *read.DurationSeconds != 5432.5 {
			t.Errorf("Movie.DurationSeconds = %v, want 5432.5 — it is copied from the probe so "+
				"a listing needs no query per row", read.DurationSeconds)
		}
		if read.ImageID == nil || *read.ImageID != "img_manitu" {
			t.Errorf("Movie.ImageID = %v, want img_manitu", read.ImageID)
		}

		// Listing is by title across every root, which is why the supporting index
		// is not scoped to one library.
		other := seedFile(t, db, classics.ID, "Casablanca.mp4")
		seedMovie(t, db, classics.ID, other.ID, "Casablanca")

		all, err := db.Movies().List(t.Context(), "")
		if err != nil {
			t.Fatalf("List() = %v, want nil", err)
		}
		if len(all) != 2 || all[0].Title != "Casablanca" {
			t.Errorf("List(\"\") returned %d films starting with %q, want both ordered by title",
				len(all), all[0].Title)
		}

		filtered, err := db.Movies().List(t.Context(), classics.ID)
		if err != nil {
			t.Fatalf("List(libraryID) = %v, want nil", err)
		}
		if len(filtered) != 1 || filtered[0].Title != "Casablanca" {
			t.Errorf("List(%q) returned %v, want only the film under that root", classics.ID, filtered)
		}

		if _, err := db.Movies().Get(t.Context(), "mv_does_not_exist"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Get() for an unknown film = %v, want ErrNotFound", err)
		}
	})

	t.Run("a title's description round-trips and clears", func(t *testing.T) {
		// Attributes checked: Movie, Series, Season and Episode .Description read
		// back through Get, and through one listing per table that selects a
		// different column list from Get's — the movie and series scanner
		// snapshots, the by-series season and episode listings, and
		// SeasonRepo.ListByLibraryLean, whose column list stands alone — after a
		// write that set it, and after a second write that left it nil.
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		file := seedFile(t, db, films.ID, "Manitu.mp4")
		movie := seedMovie(t, db, films.ID, file.ID, "Der Schuh des Manitu")
		series := seedSeries(t, db, shows.ID, "Dark")
		season := seedSeason(t, db, series.ID, 1)
		episode := seedEpisode(t, db, shows.ID, series.ID, season.ID, 1, 1, "Geheimnisse")

		// Nothing was written yet, so nothing reads back — the column is nullable
		// and the next scan is what fills it.
		for name, got := range map[string]*string{
			"Movie":   mustGetMovie(t, db, movie.ID).Description,
			"Series":  mustGetSeries(t, db, series.ID).Description,
			"Season":  mustGetSeason(t, db, season.ID).Description,
			"Episode": mustGetEpisode(t, db, episode.ID).Description,
		} {
			if got != nil {
				t.Errorf("%s.Description = %q before anything wrote one, want nil", name, *got)
			}
		}

		movie.Description = new("Abahachi and Ranger owe the mob.")
		series.Description = new("A missing child in Winden.")
		season.Description = new("The first cycle.")
		episode.Description = new("A boy vanishes in the woods.")
		if _, err := db.Movies().Upsert(t.Context(), movie); err != nil {
			t.Fatalf("Movies().Upsert() with a description = %v, want nil", err)
		}
		if _, err := db.Series().Upsert(t.Context(), series); err != nil {
			t.Fatalf("Series().Upsert() with a description = %v, want nil", err)
		}
		if _, err := db.Seasons().Upsert(t.Context(), season); err != nil {
			t.Fatalf("Seasons().Upsert() with a description = %v, want nil", err)
		}
		if _, err := storagetest.UpsertEpisode(t.Context(), db, episode); err != nil {
			t.Fatalf("UpsertEpisode() with a description = %v, want nil", err)
		}

		assertDescription := func(name string, got *string, want string) {
			t.Helper()
			if got == nil {
				t.Errorf("%s.Description = nil, want %q", name, want)
			} else if *got != want {
				t.Errorf("%s.Description = %q, want %q", name, *got, want)
			}
		}
		assertDescription("Get Movie", mustGetMovie(t, db, movie.ID).Description, *movie.Description)
		assertDescription("Get Series", mustGetSeries(t, db, series.ID).Description, *series.Description)
		assertDescription("Get Season", mustGetSeason(t, db, season.ID).Description, *season.Description)
		assertDescription("Get Episode", mustGetEpisode(t, db, episode.ID).Description, *episode.Description)

		// The listings are what the scanner's snapshot and the API read, so each
		// column list has to carry the field too, not just the one Get uses.
		movies, err := db.Movies().ListIncludingTombstoned(t.Context(), films.ID)
		if err != nil || len(movies) != 1 {
			t.Fatalf("Movies().ListIncludingTombstoned() = %d rows, %v; want 1, nil", len(movies), err)
		}
		assertDescription("List Movie", movies[0].Description, *movie.Description)

		allSeries, err := db.Series().ListIncludingTombstoned(t.Context(), shows.ID)
		if err != nil || len(allSeries) != 1 {
			t.Fatalf("Series().ListIncludingTombstoned() = %d rows, %v; want 1, nil", len(allSeries), err)
		}
		assertDescription("List Series", allSeries[0].Description, *series.Description)

		seasons, err := db.Seasons().ListBySeries(t.Context(), series.ID)
		if err != nil || len(seasons) != 1 {
			t.Fatalf("Seasons().ListBySeries() = %d rows, %v; want 1, nil", len(seasons), err)
		}
		assertDescription("ListBySeries Season", seasons[0].Description, *season.Description)

		lean, err := db.Seasons().ListByLibraryLean(t.Context(), shows.ID)
		if err != nil || len(lean) != 1 {
			t.Fatalf("Seasons().ListByLibraryLean() = %d rows, %v; want 1, nil", len(lean), err)
		}
		assertDescription("ListByLibraryLean Season", lean[0].Description, *season.Description)

		episodes, err := db.Episodes().ListBySeries(t.Context(), series.ID)
		if err != nil || len(episodes) != 1 {
			t.Fatalf("Episodes().ListBySeries() = %d rows, %v; want 1, nil", len(episodes), err)
		}
		assertDescription("ListBySeries Episode", episodes[0].Description, *episode.Description)

		// A sidecar that has gone means no description: a nil on the next write
		// clears the stored text rather than leaving the stale one in place.
		movie.Description, series.Description, season.Description, episode.Description = nil, nil, nil, nil
		if _, err := db.Movies().Upsert(t.Context(), movie); err != nil {
			t.Fatalf("Movies().Upsert() clearing the description = %v, want nil", err)
		}
		if _, err := db.Series().Upsert(t.Context(), series); err != nil {
			t.Fatalf("Series().Upsert() clearing the description = %v, want nil", err)
		}
		if _, err := db.Seasons().Upsert(t.Context(), season); err != nil {
			t.Fatalf("Seasons().Upsert() clearing the description = %v, want nil", err)
		}
		if _, err := storagetest.UpsertEpisode(t.Context(), db, episode); err != nil {
			t.Fatalf("UpsertEpisode() clearing the description = %v, want nil", err)
		}
		for name, got := range map[string]*string{
			"Movie":   mustGetMovie(t, db, movie.ID).Description,
			"Series":  mustGetSeries(t, db, series.ID).Description,
			"Season":  mustGetSeason(t, db, season.ID).Description,
			"Episode": mustGetEpisode(t, db, episode.ID).Description,
		} {
			if got != nil {
				t.Errorf("%s.Description = %q after a write that carried none, want nil", name, *got)
			}
		}
	})

	t.Run("a series reports the seasons and episodes it actually has", func(t *testing.T) {
		// Attributes checked: Series.SeasonCount and EpisodeCount, Season.
		// EpisodeCount, Episode.AbsoluteNumber, and the order of ListBySeason and
		// ListBySeries.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		series, err := db.Series().Upsert(t.Context(), library.Series{
			LibraryID:  root.ID,
			FolderName: "Der Tatortreiniger",
			Title:      "Der Tatortreiniger",
			Year:       new(2011),
		})
		if err != nil {
			t.Fatalf("writing the series: %v", err)
		}

		// The counts are subqueries rather than stored columns, so a fresh series
		// reports zero without anything having to initialise a counter.
		//
		// Read through ListIncludingTombstoned rather than Get: not because a
		// series with nothing under it at all would be excluded there — a
		// series with no episode row at all is kept, exactly as it always was
		// (see liveEpisodeExists); only one whose episode rows are all
		// tombstoned is what issue #98 taught Get and List to exclude — but
		// because this is the unfiltered read the scanner itself relies on,
		// and the one this scenario means to check the fresh counts through.
		all, err := db.Series().ListIncludingTombstoned(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListIncludingTombstoned() = %v, want the series", err)
		}
		if len(all) != 1 || all[0].ID != series.ID {
			t.Fatalf("the root holds %v, want the one series just written", all)
		}
		if fresh := all[0]; fresh.SeasonCount != 0 || fresh.EpisodeCount != 0 {
			t.Errorf("a series with nothing under it reports %d seasons and %d episodes, want 0 and 0",
				fresh.SeasonCount, fresh.EpisodeCount)
		}

		// Staffel rather than Season: the collection this indexes is German, and
		// the folder name is stored as written.
		seasons := make([]library.Season, 0, 2)
		for _, number := range []int{1, 2} {
			season, err := db.Seasons().Upsert(t.Context(), library.Season{
				SeriesID:      series.ID,
				Number:        number,
				FolderName:    "Staffel 0" + string(rune('0'+number)),
				NumberingMode: library.NumberingSeasonRelative,
			})
			if err != nil {
				t.Fatalf("writing season %d: %v", number, err)
			}
			seasons = append(seasons, season)
		}

		// Written out of order so the ordering assertions below mean something.
		type staged struct {
			season   library.Season
			number   int
			absolute *int
			title    string
		}
		for _, e := range []staged{
			{season: seasons[1], number: 1, title: "Fest der Liebe"},
			{season: seasons[0], number: 2, title: "Nicht ohne meinen Anwalt"},
			{season: seasons[0], number: 1, title: "Der Fluch"},
		} {
			file := seedFile(t, db, root.ID, e.title+".mp4")
			if _, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
				SeriesID:       series.ID,
				SeasonID:       e.season.ID,
				MediaFileID:    file.ID,
				SeasonNumber:   e.season.Number,
				EpisodeNumber:  e.number,
				AbsoluteNumber: e.absolute,
				Title:          e.title,
			}); err != nil {
				t.Fatalf("writing the episode %q: %v", e.title, err)
			}
		}

		counted, err := db.Series().Get(t.Context(), series.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the series", err)
		}
		if counted.SeasonCount != 2 {
			t.Errorf("Series.SeasonCount = %d, want 2", counted.SeasonCount)
		}
		if counted.EpisodeCount != 3 {
			t.Errorf("Series.EpisodeCount = %d, want 3", counted.EpisodeCount)
		}

		listedSeasons, err := db.Seasons().ListBySeries(t.Context(), series.ID)
		if err != nil {
			t.Fatalf("ListBySeries() = %v, want nil", err)
		}
		if len(listedSeasons) != 2 || listedSeasons[0].Number != 1 || listedSeasons[1].Number != 2 {
			t.Fatalf("ListBySeries() returned %d seasons, want them ordered by number", len(listedSeasons))
		}
		if listedSeasons[0].EpisodeCount != 2 || listedSeasons[1].EpisodeCount != 1 {
			t.Errorf("season episode counts are %d and %d, want 2 and 1",
				listedSeasons[0].EpisodeCount, listedSeasons[1].EpisodeCount)
		}

		// Ordered by the resolved episode number rather than by filename, which is
		// the whole reason the number is parsed rather than sorted on.
		firstSeason, err := db.Episodes().ListBySeason(t.Context(), seasons[0].ID)
		if err != nil {
			t.Fatalf("ListBySeason() = %v, want nil", err)
		}
		if len(firstSeason) != 2 || firstSeason[0].EpisodeNumber != 1 || firstSeason[1].EpisodeNumber != 2 {
			t.Errorf("ListBySeason() returned %v, want episodes 1 then 2", firstSeason)
		}
		if firstSeason[0].AbsoluteNumber != nil {
			t.Errorf("Episode.AbsoluteNumber = %v for a season-relative folder, want nil — null "+
				"is the contract's value for the ordinary case", firstSeason[0].AbsoluteNumber)
		}

		whole, err := db.Episodes().ListBySeries(t.Context(), series.ID)
		if err != nil {
			t.Fatalf("ListBySeries() = %v, want nil", err)
		}
		if len(whole) != 3 {
			t.Fatalf("ListBySeries() returned %d episodes, want 3", len(whole))
		}
		wantOrder := []struct{ season, episode int }{{1, 1}, {1, 2}, {2, 1}}
		for i, want := range wantOrder {
			if whole[i].SeasonNumber != want.season || whole[i].EpisodeNumber != want.episode {
				t.Errorf("ListBySeries()[%d] is S%02dE%02d, want S%02dE%02d",
					i, whole[i].SeasonNumber, whole[i].EpisodeNumber, want.season, want.episode)
			}
		}

		// An absolutely numbered season keeps the number as written on the file
		// alongside the resolved season-relative one.
		absoluteFile := seedFile(t, db, root.ID, "Absolut.mp4")
		absolute, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
			SeriesID:       series.ID,
			SeasonID:       seasons[1].ID,
			MediaFileID:    absoluteFile.ID,
			SeasonNumber:   2,
			EpisodeNumber:  2,
			AbsoluteNumber: new(9),
			Title:          "Absolut",
		})
		if err != nil {
			t.Fatalf("writing an absolutely numbered episode: %v", err)
		}
		readAbsolute, err := db.Episodes().Get(t.Context(), absolute.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the episode", err)
		}
		if readAbsolute.AbsoluteNumber == nil || *readAbsolute.AbsoluteNumber != 9 {
			t.Errorf("Episode.AbsoluteNumber = %v, want 9", readAbsolute.AbsoluteNumber)
		}
		if readAbsolute.EpisodeNumber != 2 {
			t.Errorf("Episode.EpisodeNumber = %d, want the resolved season-relative 2",
				readAbsolute.EpisodeNumber)
		}

		for name, err := range map[string]error{
			"series":  errOf(db.Series().Get(t.Context(), "sr_nope")),
			"season":  errOf(db.Seasons().Get(t.Context(), "sn_nope")),
			"episode": errOf(db.Episodes().Get(t.Context(), "ep_nope")),
		} {
			if !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("Get() for an unknown %s = %v, want ErrNotFound", name, err)
			}
		}
	})

	t.Run("a season keeps its identifier when its folder is renamed", func(t *testing.T) {
		// Attributes checked: Season.ID across two writes, FolderName, Title and
		// NumberingMode.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		series, err := db.Series().Upsert(t.Context(), library.Series{
			LibraryID: root.ID, FolderName: "Dark", Title: "Dark",
		})
		if err != nil {
			t.Fatalf("writing the series: %v", err)
		}

		// The number rather than the folder name is the key, because the folder is
		// authoritative for the number. A season renamed from "Season 01" to
		// "Staffel 01" is the same season, and every episode already points at it.
		first, err := db.Seasons().Upsert(t.Context(), library.Season{
			SeriesID:      series.ID,
			Number:        1,
			FolderName:    "Season 01",
			NumberingMode: library.NumberingAmbiguous,
		})
		if err != nil {
			t.Fatalf("writing the season: %v", err)
		}
		if got, want := first.ID[:3], library.PrefixSeason+"_"; got != want {
			t.Errorf("Season.ID = %q, want the %q prefix", first.ID, want)
		}

		second, err := db.Seasons().Upsert(t.Context(), library.Season{
			SeriesID:      series.ID,
			Number:        1,
			FolderName:    "Staffel 01",
			Title:         new("Ein Anfang und ein Ende"),
			NumberingMode: library.NumberingSeasonRelative,
		})
		if err != nil {
			t.Fatalf("the second Upsert() = %v, want nil", err)
		}
		if second.ID != first.ID {
			t.Fatalf("renaming the folder minted %q beside %q", second.ID, first.ID)
		}

		read, err := db.Seasons().Get(t.Context(), first.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the season", err)
		}
		if read.FolderName != "Staffel 01" {
			t.Errorf("Season.FolderName = %q, want the renamed folder", read.FolderName)
		}
		if read.Title == nil || *read.Title != "Ein Anfang und ein Ende" {
			t.Errorf("Season.Title = %v, want what the folder name carried beyond the number", read.Title)
		}
		// Ambiguous is a resolved value, and a later scan that resolves it
		// differently has to be able to say so.
		if read.NumberingMode != library.NumberingSeasonRelative {
			t.Errorf("Season.NumberingMode = %q, want %q", read.NumberingMode, library.NumberingSeasonRelative)
		}
	})

	t.Run("a season's own cover round-trips, changes and clears", func(t *testing.T) {
		// Attributes checked: Season.ImageID on the value Upsert returns, and
		// on the rows ListBySeries and ListByLibraryLean read back, for the
		// season written and for a sibling never given a cover.
		t.Parallel()

		// One index for the whole sequence, because the subject is what each
		// write does to the row the one before it left: a cover that only an
		// INSERT writes reads stale after the second write, and one that ON
		// CONFLICT keeps when the new value is NULL reads stale after the third.
		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		// Never given a cover: a write that reached every season of the series,
		// or a read that put one season's column on another, shows here.
		sibling := seedSeason(t, db, dark.ID, 2)

		writes := []struct {
			// name is the claim the write makes.
			name string
			// image is the ImageID the write carries and every read must then
			// return; nil is a season whose poster has gone.
			image *string
		}{
			{"a season written with a cover reads it back", new("im_dark_season_1_first_poster")},
			{"the same season written with another cover reads the new one", new("im_dark_season_1_new_poster")},
			{"the same season written with no cover reads none", nil},
		}

		for _, w := range writes {
			t.Run(w.name, func(t *testing.T) {
				// Attributes checked: Season.ImageID from Upsert, ListBySeries and
				// ListByLibraryLean, for season 1 and for its sibling season 2.
				stored, err := db.Seasons().Upsert(t.Context(), library.Season{
					SeriesID:      dark.ID,
					Number:        1,
					FolderName:    "Staffel 1",
					NumberingMode: library.NumberingSeasonRelative,
					ImageID:       w.image,
				})
				if err != nil {
					t.Fatalf("Seasons().Upsert() with ImageID %v = %v, want nil", deref(w.image), err)
				}
				if deref(stored.ImageID) != deref(w.image) {
					t.Errorf("Upsert() returned ImageID %v, want %v", deref(stored.ImageID), deref(w.image))
				}

				bySeries, err := db.Seasons().ListBySeries(t.Context(), dark.ID)
				if err != nil {
					t.Fatalf("ListBySeries() = %v, want nil", err)
				}
				lean, err := db.Seasons().ListByLibraryLean(t.Context(), root.ID)
				if err != nil {
					t.Fatalf("ListByLibraryLean() = %v, want nil", err)
				}

				// Both reads, because each scans its own column list: the API
				// reads ListBySeries, and the scanner reads ListByLibraryLean to
				// tell what changed since the last scan.
				for read, seasons := range map[string][]library.Season{
					"ListBySeries":      bySeries,
					"ListByLibraryLean": lean,
				} {
					if len(seasons) != 2 || seasons[0].ID != stored.ID || seasons[1].ID != sibling.ID {
						t.Fatalf("%s() returned %+v, want season 1 (%q) then season 2 (%q)",
							read, seasons, stored.ID, sibling.ID)
					}
					if got := deref(seasons[0].ImageID); got != deref(w.image) {
						t.Errorf("%s() reads season 1's ImageID as %v, want %v", read, got, deref(w.image))
					}
					if seasons[1].ImageID != nil {
						t.Errorf("%s() reads ImageID %q for season 2, which was never given one; want nil",
							read, *seasons[1].ImageID)
					}
				}
			})
		}
	})

	t.Run("a season's and a series' portrait poster round-trips, changes and clears", func(t *testing.T) {
		// Attributes checked: Season.PosterID and Series.PosterID on every write's
		// return value and on every read path, the ImageID beside them, and the
		// PosterID of a sibling season and series never given one.
		t.Parallel()

		// One index for the whole sequence, for the reason the cover scenario
		// above gives: the subject is what each write does to the row the one
		// before it left.
		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		// Each series needs a season, and the season an episode, for Get and
		// List to show it (liveEpisodeExists is satisfied by no episode rows
		// at all, so a season alone is enough).
		sibling := seedSeries(t, db, root.ID, "Babylon Berlin")
		siblingSeason := seedSeason(t, db, sibling.ID, 1)

		// The cover is held fixed throughout, so a write that put the poster
		// in image_id, or a read that took one column for the other, shows.
		const cover = "im_dark_cover"

		writes := []struct {
			// name is the claim the write makes.
			name string
			// poster is the PosterID the series and its season 1 are written
			// with, and every read must then return; nil is a poster that has
			// gone.
			poster *string
		}{
			{"a series and season written with a poster read it back", new("im_dark_portrait_first")},
			{"the same rows written with another poster read the new one", new("im_dark_portrait_new")},
			{"the same rows written with no poster read none", nil},
		}

		for _, w := range writes {
			t.Run(w.name, func(t *testing.T) {
				// Attributes checked: PosterID and ImageID from Upsert and from
				// every read, for Dark and its season 1 and for the siblings.
				series, err := db.Series().Upsert(t.Context(), library.Series{
					LibraryID:  root.ID,
					FolderName: "Dark",
					Title:      "Dark",
					ImageID:    new(cover),
					PosterID:   w.poster,
				})
				if err != nil {
					t.Fatalf("Series().Upsert() with PosterID %v = %v, want nil", deref(w.poster), err)
				}
				if deref(series.PosterID) != deref(w.poster) {
					t.Errorf("Series().Upsert() returned PosterID %v, want %v", deref(series.PosterID), deref(w.poster))
				}
				season, err := db.Seasons().Upsert(t.Context(), library.Season{
					SeriesID:      series.ID,
					Number:        1,
					FolderName:    "Staffel 1",
					NumberingMode: library.NumberingSeasonRelative,
					ImageID:       new(cover),
					PosterID:      w.poster,
				})
				if err != nil {
					t.Fatalf("Seasons().Upsert() with PosterID %v = %v, want nil", deref(w.poster), err)
				}
				if deref(season.PosterID) != deref(w.poster) {
					t.Errorf("Seasons().Upsert() returned PosterID %v, want %v", deref(season.PosterID), deref(w.poster))
				}

				// Every series read: the API reads Get and List, the scanner
				// ListIncludingTombstoned to tell what changed since the last scan.
				listed, err := db.Series().List(t.Context(), root.ID)
				if err != nil {
					t.Fatalf("Series().List() = %v, want nil", err)
				}
				snapshot, err := db.Series().ListIncludingTombstoned(t.Context(), root.ID)
				if err != nil {
					t.Fatalf("Series().ListIncludingTombstoned() = %v, want nil", err)
				}
				seriesReads := map[string]map[string]library.Series{
					"Get":                     {series.ID: mustGetSeries(t, db, series.ID), sibling.ID: mustGetSeries(t, db, sibling.ID)},
					"List":                    indexRows(listed, func(s library.Series) string { return s.ID }),
					"ListIncludingTombstoned": indexRows(snapshot, func(s library.Series) string { return s.ID }),
				}
				for read, rows := range seriesReads {
					got, ok := rows[series.ID]
					if !ok {
						t.Fatalf("Series().%s() does not return Dark (%q)", read, series.ID)
					}
					if deref(got.PosterID) != deref(w.poster) {
						t.Errorf("Series().%s() reads Dark's PosterID as %v, want %v", read, deref(got.PosterID), deref(w.poster))
					}
					if deref(got.ImageID) != cover {
						t.Errorf("Series().%s() reads Dark's ImageID as %v, want %q: the poster is its own "+
							"column, written beside the cover and never in its place", read, deref(got.ImageID), cover)
					}
					if other, ok := rows[sibling.ID]; ok && other.PosterID != nil {
						t.Errorf("Series().%s() reads PosterID %q for Babylon Berlin, which was never given "+
							"one; want nil", read, *other.PosterID)
					}
				}

				// Every season read: Get reads one row, ListBySeries is the API's,
				// ListByLibraryLean the scanner's.
				bySeries, err := db.Seasons().ListBySeries(t.Context(), series.ID)
				if err != nil {
					t.Fatalf("ListBySeries() = %v, want nil", err)
				}
				lean, err := db.Seasons().ListByLibraryLean(t.Context(), root.ID)
				if err != nil {
					t.Fatalf("ListByLibraryLean() = %v, want nil", err)
				}
				seasonReads := map[string]map[string]library.Season{
					"Get":               {season.ID: mustGetSeason(t, db, season.ID), siblingSeason.ID: mustGetSeason(t, db, siblingSeason.ID)},
					"ListBySeries":      indexRows(bySeries, func(s library.Season) string { return s.ID }),
					"ListByLibraryLean": indexRows(lean, func(s library.Season) string { return s.ID }),
				}
				for read, rows := range seasonReads {
					got, ok := rows[season.ID]
					if !ok {
						t.Fatalf("Seasons().%s() does not return Dark's season 1 (%q)", read, season.ID)
					}
					if deref(got.PosterID) != deref(w.poster) {
						t.Errorf("Seasons().%s() reads season 1's PosterID as %v, want %v", read, deref(got.PosterID), deref(w.poster))
					}
					if deref(got.ImageID) != cover {
						t.Errorf("Seasons().%s() reads season 1's ImageID as %v, want %q", read, deref(got.ImageID), cover)
					}
					if other, ok := rows[siblingSeason.ID]; ok && other.PosterID != nil {
						t.Errorf("Seasons().%s() reads PosterID %q for Babylon Berlin's season 1, which was "+
							"never given one; want nil", read, *other.PosterID)
					}
				}
			})
		}
	})

	t.Run("a film's portrait poster round-trips, changes and clears", func(t *testing.T) {
		// Attributes checked: Movie.PosterID on every write's return value and
		// on every read path, the ImageID beside it, and the PosterID of a
		// sibling film never given one.
		t.Parallel()

		// One index for the whole sequence: the subject is what each write does
		// to the row the one before it left.
		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, root.ID, "Casablanca (1942).mp4")
		sibling := seedMovieImaged(t, db, root.ID, "Metropolis", nil)

		// The frame is held fixed throughout, so a write that put the poster in
		// image_id, or a read that took one column for the other, shows.
		const frame = "im_casablanca_frame"

		writes := []struct {
			// name is the claim the write makes.
			name string
			// poster is the PosterID the film is written with, and every read
			// must then return; nil is a poster that has gone.
			poster *string
		}{
			{"a film written with a poster reads it back", new("im_casablanca_portrait_first")},
			{"the same film written with another poster reads the new one", new("im_casablanca_portrait_new")},
			{"the same film written with no poster reads none", nil},
		}

		for _, w := range writes {
			t.Run(w.name, func(t *testing.T) {
				// Attributes checked: PosterID and ImageID from Upsert and from
				// every read, for Casablanca and for its sibling.
				movie, err := db.Movies().Upsert(t.Context(), library.Movie{
					LibraryID:   root.ID,
					MediaFileID: file.ID,
					Title:       "Casablanca",
					ImageID:     new(frame),
					PosterID:    w.poster,
				})
				if err != nil {
					t.Fatalf("Movies().Upsert() with PosterID %v = %v, want nil", deref(w.poster), err)
				}
				if deref(movie.PosterID) != deref(w.poster) {
					t.Errorf("Movies().Upsert() returned PosterID %v, want %v", deref(movie.PosterID), deref(w.poster))
				}

				// Every read: the API reads Get and List, the scanner
				// ListIncludingTombstoned to tell what changed since the last scan.
				listed, err := db.Movies().List(t.Context(), root.ID)
				if err != nil {
					t.Fatalf("Movies().List() = %v, want nil", err)
				}
				snapshot, err := db.Movies().ListIncludingTombstoned(t.Context(), root.ID)
				if err != nil {
					t.Fatalf("Movies().ListIncludingTombstoned() = %v, want nil", err)
				}
				reads := map[string]map[string]library.Movie{
					"Get":                     {movie.ID: mustGetMovie(t, db, movie.ID), sibling.ID: mustGetMovie(t, db, sibling.ID)},
					"List":                    indexRows(listed, func(m library.Movie) string { return m.ID }),
					"ListIncludingTombstoned": indexRows(snapshot, func(m library.Movie) string { return m.ID }),
				}
				for read, rows := range reads {
					got, ok := rows[movie.ID]
					if !ok {
						t.Fatalf("Movies().%s() does not return Casablanca (%q)", read, movie.ID)
					}
					if deref(got.PosterID) != deref(w.poster) {
						t.Errorf("Movies().%s() reads Casablanca's PosterID as %v, want %v", read,
							deref(got.PosterID), deref(w.poster))
					}
					if deref(got.ImageID) != frame {
						t.Errorf("Movies().%s() reads Casablanca's ImageID as %v, want %q: the poster is its "+
							"own column, written beside the frame and never in its place", read, deref(got.ImageID), frame)
					}
					if other, ok := rows[sibling.ID]; ok && other.PosterID != nil {
						t.Errorf("Movies().%s() reads PosterID %q for Metropolis, which was never given one; "+
							"want nil", read, *other.PosterID)
					}
				}
			})
		}
	})

	t.Run("a file's embedded cover stream round-trips, changes and clears", func(t *testing.T) {
		// Attributes checked: MediaFile.CoverStreamIndex on every write's return
		// value and on every read path, the VideoStreamIndex beside it, and the
		// CoverStreamIndex of a sibling file never probed.
		t.Parallel()

		// One index for the whole sequence: the subject is what each write does
		// to the row the one before it left, and the last write is the ON
		// CONFLICT update that has to clear the column rather than keep it.
		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, root.ID, "Casablanca (1942).mp4")
		sibling := seedFile(t, db, root.ID, "Metropolis (1927).mp4")

		// The feature's index is held at 1 throughout, a number no write below
		// gives the cover, so a column transposed with video_stream_index — the
		// one same-typed neighbour it is documented beside — shows.
		const feature = 1

		writes := []struct {
			// name is the claim the write makes.
			name string
			// cover is the CoverStreamIndex the file is probed with, and every
			// read must then return; nil is a file whose probe found no cover.
			cover *int
		}{
			{"a file probed with a cover at index 2 reads it back", new(2)},
			// Zero is the commonest index there is, and the value a column that
			// read NULL as 0, or 0 as NULL, would get wrong.
			{"the same file re-probed with its cover at index 0 reads 0, not nothing", new(0)},
			{"the same file re-probed with no cover reads none", nil},
		}

		for _, w := range writes {
			t.Run(w.name, func(t *testing.T) {
				// Attributes checked: CoverStreamIndex and VideoStreamIndex from
				// UpsertMany and from every read, for Casablanca and its sibling.
				probed := file
				probed.ID = ""
				probed.Container = new("mp4")
				probed.VideoStreamIndex = new(feature)
				probed.CoverStreamIndex = w.cover
				probed.ProbedAt = new(time.Date(2024, 4, 2, 9, 30, 0, 0, time.UTC))

				written, err := storagetest.UpsertMediaFile(t.Context(), db, probed)
				if err != nil {
					t.Fatalf("UpsertMany() with CoverStreamIndex %v = %v, want nil", deref(w.cover), err)
				}
				if written.ID != file.ID {
					t.Fatalf("the re-probe minted %q for the file indexed as %q", written.ID, file.ID)
				}
				if deref(written.CoverStreamIndex) != deref(w.cover) {
					t.Errorf("UpsertMany() returned CoverStreamIndex %v, want %v",
						deref(written.CoverStreamIndex), deref(w.cover))
				}

				// Every reader of the row: the stream route reads Get, the
				// scanner ListByLibrary, and GetWithTracks is the one that loads
				// tracks beside it.
				plain, err := db.MediaFiles().Get(t.Context(), file.ID)
				if err != nil {
					t.Fatalf("MediaFiles().Get() = %v, want nil", err)
				}
				withTracks, err := db.MediaFiles().GetWithTracks(t.Context(), file.ID)
				if err != nil {
					t.Fatalf("MediaFiles().GetWithTracks() = %v, want nil", err)
				}
				byLocation, err := storagetest.MediaFileByLocation(t.Context(), db, root.ID, file.RelativePath)
				if err != nil {
					t.Fatalf("MediaFileByLocation() = %v, want nil", err)
				}
				listed, err := db.MediaFiles().ListByLibrary(t.Context(), root.ID)
				if err != nil {
					t.Fatalf("MediaFiles().ListByLibrary() = %v, want nil", err)
				}
				byID := indexRows(listed, func(f library.MediaFile) string { return f.ID })
				reads := map[string]library.MediaFile{
					"Get":                 plain,
					"GetWithTracks":       withTracks,
					"MediaFileByLocation": byLocation,
					"ListByLibrary":       byID[file.ID],
				}
				for read, got := range reads {
					if deref(got.CoverStreamIndex) != deref(w.cover) {
						t.Errorf("%s reads Casablanca's CoverStreamIndex as %v, want %v", read,
							deref(got.CoverStreamIndex), deref(w.cover))
					}
					if deref(got.VideoStreamIndex) != feature {
						t.Errorf("%s reads Casablanca's VideoStreamIndex as %v, want %d: the cover is its "+
							"own column, written beside the feature's and never in its place", read,
							deref(got.VideoStreamIndex), feature)
					}
				}

				// A file only the walk has seen has no cover to name, and that
				// has to read as nil rather than as stream zero.
				other, ok := byID[sibling.ID]
				if !ok {
					t.Fatalf("ListByLibrary() does not return Metropolis (%q)", sibling.ID)
				}
				unprobed, err := db.MediaFiles().Get(t.Context(), sibling.ID)
				if err != nil {
					t.Fatalf("MediaFiles().Get() for Metropolis = %v, want nil", err)
				}
				for read, got := range map[string]library.MediaFile{"Get": unprobed, "ListByLibrary": other} {
					if got.CoverStreamIndex != nil {
						t.Errorf("%s reads CoverStreamIndex %d for Metropolis, which nothing has probed; "+
							"want nil", read, *got.CoverStreamIndex)
					}
				}
			})
		}
	})

	t.Run("two files claiming the same episode slot collide", func(t *testing.T) {
		// Attributes checked: that the second write returns ErrConflict, and that
		// the first episode is still there afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		series, err := db.Series().Upsert(t.Context(), library.Series{
			LibraryID: root.ID, FolderName: "Dark", Title: "Dark",
		})
		if err != nil {
			t.Fatalf("writing the series: %v", err)
		}
		season, err := db.Seasons().Upsert(t.Context(), library.Season{
			SeriesID: series.ID, Number: 1, FolderName: "Staffel 01",
			NumberingMode: library.NumberingSeasonRelative,
		})
		if err != nil {
			t.Fatalf("writing the season: %v", err)
		}

		episode := func(relativePath string) library.Episode {
			file := seedFile(t, db, root.ID, relativePath)
			return library.Episode{
				SeriesID: series.ID, SeasonID: season.ID, MediaFileID: file.ID,
				SeasonNumber: 1, EpisodeNumber: 1, Title: relativePath,
			}
		}

		kept, err := storagetest.UpsertEpisode(t.Context(), db, episode("101 Geheimnisse.mp4"))
		if err != nil {
			t.Fatalf("writing the first episode: %v", err)
		}

		// The loser of the collision is recorded in unmatched_file with a reason a
		// human can act on, which is strictly better than one of them silently
		// overwriting the other and the household finding out during an evening.
		_, err = storagetest.UpsertEpisode(t.Context(), db, episode("101 Geheimnisse (Kopie).mp4"))
		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("the second file resolving to S01E01 = %v, want ErrConflict", err)
		}

		if _, err := db.Episodes().Get(t.Context(), kept.ID); err != nil {
			t.Errorf("the episode that got there first is gone: %v", err)
		}
		listed, err := db.Episodes().ListBySeason(t.Context(), season.ID)
		if err != nil {
			t.Fatalf("ListBySeason() = %v, want nil", err)
		}
		if len(listed) != 1 {
			t.Errorf("the season holds %d episodes, want the one that was accepted", len(listed))
		}
	})

	t.Run("a batch of episodes commits around the one that collides", func(t *testing.T) {
		// Attributes checked: the number of results and their alignment with the
		// batch, the ID, EpisodeNumber, MediaFileID and Title of each accepted
		// row read back through Get, the colliding result's Err and Episode, and
		// the episodes ListBySeason reports afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 1)

		// The occupant of S01E01 is written before the batch rather than inside
		// it, so which of the two claims to the slot wins is settled by the index
		// already holding one and not by the order two rows of one transaction
		// happen to be looped over.
		kept := seedEpisode(t, db, root.ID, dark.ID, season.ID, 1, 1, "101 Geheimnisse")

		episode := func(relativePath, title string, number int) library.Episode {
			file := seedFile(t, db, root.ID, relativePath)
			return library.Episode{
				SeriesID: dark.ID, SeasonID: season.ID, MediaFileID: file.ID,
				SeasonNumber: 1, EpisodeNumber: number, Title: title,
			}
		}

		// The collision sits in the middle: a batch that gave up at the first
		// conflict would still write the row before it, and only the row after it
		// can tell that apart from one that carried on.
		batch := []library.Episode{
			episode("102 Lügen.mp4", "Lügen", 2),
			episode("101 Geheimnisse (Kopie).mp4", "Geheimnisse (Kopie)", 1),
			episode("103 Gestern und heute.mp4", "Gestern und heute", 3),
		}

		results, err := db.Episodes().UpsertMany(t.Context(), batch)
		if err != nil {
			t.Fatalf("UpsertMany() = %v, want nil — a taken slot is one row's outcome, not the "+
				"call's, and the scanner resolves it in a later pass", err)
		}
		if len(results) != len(batch) {
			t.Fatalf("UpsertMany() returned %d results for %d episodes, want one per row: the "+
				"caller reads its outcome by index", len(results), len(batch))
		}

		for _, i := range []int{0, 2} {
			result := results[i]
			if result.Err != nil {
				t.Fatalf("EpisodeUpsertResult[%d].Err = %v, want nil — %q claims a free slot",
					i, result.Err, batch[i].Title)
			}
			if want := library.PrefixEpisode + "_"; len(result.Episode.ID) < len(want) ||
				result.Episode.ID[:len(want)] != want {
				t.Errorf("EpisodeUpsertResult[%d].Episode.ID = %q, want the %q prefix",
					i, result.Episode.ID, want)
			}
			if got, want := result.Episode.EpisodeNumber, batch[i].EpisodeNumber; got != want {
				t.Errorf("EpisodeUpsertResult[%d].Episode.EpisodeNumber = %d, want %d — the "+
					"results are aligned with the episodes they were given", i, got, want)
			}
			if got, want := result.Episode.MediaFileID, batch[i].MediaFileID; got != want {
				t.Errorf("EpisodeUpsertResult[%d].Episode.MediaFileID = %q, want %q", i, got, want)
			}

			// Read back rather than trusted: the returned value is what the loop
			// built, and the claim is that the row survived the commit the failing
			// statement happened inside.
			read, err := db.Episodes().Get(t.Context(), result.Episode.ID)
			if err != nil {
				t.Fatalf("Episodes().Get(%q) = %v, want the episode written beside the collision — "+
					"a conflict undoes the statement that hit it, not the batch around it",
					result.Episode.ID, err)
			}
			if read.Title != batch[i].Title {
				t.Errorf("Episode.Title = %q, want %q", read.Title, batch[i].Title)
			}
			if read.SeasonID != season.ID {
				t.Errorf("Episode.SeasonID = %q, want %q", read.SeasonID, season.ID)
			}
		}

		collided := results[1]
		if !errors.Is(collided.Err, storage.ErrConflict) {
			t.Errorf("EpisodeUpsertResult[1].Err = %v, want ErrConflict — the copy resolves to "+
				"S01E01, which the index already holds", collided.Err)
		}
		if collided.Episode.ID != "" {
			t.Errorf("EpisodeUpsertResult[1].Episode = %+v, want the zero value: the row that lost "+
				"the slot was not written, so there is no stored episode to report", collided.Episode)
		}

		// The state afterwards is the proof, not the results slice: three episodes
		// in the season, the slot still held by the file that got there first, and
		// nothing at all for the file that lost.
		listed, err := db.Episodes().ListBySeason(t.Context(), season.ID)
		if err != nil {
			t.Fatalf("ListBySeason() = %v, want nil", err)
		}
		if len(listed) != 3 {
			t.Fatalf("the season holds %d episodes, want 3 — the two rows that claimed free slots "+
				"beside the one that did not: %v", len(listed), listed)
		}
		if listed[0].ID != kept.ID {
			t.Errorf("S01E01 is held by %q, want %q — the episode that got there first is not "+
				"overwritten by the copy", listed[0].ID, kept.ID)
		}
		if listed[1].ID != results[0].Episode.ID || listed[2].ID != results[2].Episode.ID {
			t.Errorf("ListBySeason() returned %q then %q for S01E02 and S01E03, want %q and %q",
				listed[1].ID, listed[2].ID, results[0].Episode.ID, results[2].Episode.ID)
		}
		for _, stored := range listed {
			if stored.MediaFileID == batch[1].MediaFileID {
				t.Errorf("the episode %q plays from the file that lost the slot; a conflicting row "+
					"must not be written at all", stored.ID)
			}
		}
	})

	t.Run("writing an empty batch of episodes does nothing", func(t *testing.T) {
		// Attributes checked: the results and the error a nil and an empty slice
		// each return, and the episodes ListBySeason reports afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 1)

		// A rescan where no episode changed reaches this with nothing to write,
		// and opening a write transaction to loop over no rows would take the
		// single writer connection for the length of the scan's every batch.
		for _, tc := range []struct {
			name     string
			episodes []library.Episode
		}{
			{name: "a nil slice", episodes: nil},
			{name: "an empty slice", episodes: []library.Episode{}},
		} {
			results, err := db.Episodes().UpsertMany(t.Context(), tc.episodes)
			if err != nil {
				t.Errorf("UpsertMany() with %s = %v, want nil", tc.name, err)
			}
			if results != nil {
				t.Errorf("UpsertMany() with %s returned %v, want no results at all", tc.name, results)
			}
		}

		if listed, err := db.Episodes().ListBySeason(t.Context(), season.ID); err != nil ||
			len(listed) != 0 {
			t.Errorf("ListBySeason() = %v, %v; want the season still empty", listed, err)
		}
	})

	t.Run("an episode naming a series its season does not belong to is refused", func(t *testing.T) {
		// Attributes checked: that Upsert returns ErrConflict, and that neither
		// ListBySeason on the season nor ListBySeries on the wrongly named series
		// reports an episode afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		other := seedSeries(t, db, root.ID, "Babylon Berlin")
		season := seedSeason(t, db, dark.ID, 1)
		file := seedFile(t, db, root.ID, "Dark/Staffel 1/101 Geheimnisse.mp4")

		// episode.series_id sits beside season_id so the series-ordered index
		// needs no join, and every by-library and by-series listing scopes on
		// it. A row whose two parents disagree would be listed under a series
		// its season is not in, so the schema refuses it rather than trusting
		// every writer to keep them in step.
		_, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
			SeriesID: other.ID, SeasonID: season.ID, MediaFileID: file.ID,
			SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse",
		})
		if !isForeignKeyRefusal(err) {
			t.Fatalf("Upsert() with a season of %q under the series %q = %v, want ErrConflict "+
				"from the foreign key", dark.Title, other.Title, err)
		}

		for _, tc := range []struct {
			name string
			list func() ([]library.Episode, error)
		}{
			{"ListBySeason on the season", func() ([]library.Episode, error) {
				return db.Episodes().ListBySeason(t.Context(), season.ID)
			}},
			{"ListBySeries on the series the row named", func() ([]library.Episode, error) {
				return db.Episodes().ListBySeries(t.Context(), other.ID)
			}},
		} {
			if listed, err := tc.list(); err != nil || len(listed) != 0 {
				t.Errorf("%s = %v, %v; want nothing — the refused row must not be written",
					tc.name, listed, err)
			}
		}
	})

	t.Run("an episode cannot be moved to a season of another series under its old series", func(t *testing.T) {
		// Attributes checked: that the re-pointing Upsert returns ErrConflict,
		// and the SeriesID, SeasonID, SeasonNumber and Title Get reads back
		// afterwards.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		other := seedSeries(t, db, root.ID, "Babylon Berlin")
		darkSeason := seedSeason(t, db, dark.ID, 1)
		otherSeason := seedSeason(t, db, other.ID, 2)
		kept := seedEpisode(t, db, root.ID, dark.ID, darkSeason.ID, 1, 1, "Geheimnisse")

		// The update path is the one a future writer is likeliest to get wrong:
		// upsertOne's ON CONFLICT sets series_id and season_id independently from
		// whatever the caller passed.
		moved := kept
		moved.SeasonID = otherSeason.ID
		moved.SeasonNumber = 2
		moved.Title = "Geheimnisse (verschoben)"
		if _, err := storagetest.UpsertEpisode(t.Context(), db, moved); !isForeignKeyRefusal(err) {
			t.Fatalf("Upsert() moving the episode to a season of %q while naming %q = %v, "+
				"want ErrConflict from the foreign key", other.Title, dark.Title, err)
		}

		read, err := db.Episodes().Get(t.Context(), kept.ID)
		if err != nil {
			t.Fatalf("Episodes().Get(%q) = %v, want the episode as it was", kept.ID, err)
		}
		if read.SeriesID != dark.ID || read.SeasonID != darkSeason.ID ||
			read.SeasonNumber != 1 || read.Title != kept.Title {
			t.Errorf("Episodes().Get() = %+v, want it unchanged under %q, season %q", read,
				dark.ID, darkSeason.ID)
		}
	})

	t.Run("a batch of episodes commits around the one naming the wrong series", func(t *testing.T) {
		// Attributes checked: each result's Err, that the two consistent rows read
		// back through Get, and that ListBySeason reports exactly those two.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		other := seedSeries(t, db, root.ID, "Babylon Berlin")
		season := seedSeason(t, db, dark.ID, 1)

		episode := func(seriesID string, number int, title string) library.Episode {
			file := seedFile(t, db, root.ID, title+".mp4")
			return library.Episode{
				SeriesID: seriesID, SeasonID: season.ID, MediaFileID: file.ID,
				SeasonNumber: 1, EpisodeNumber: number, Title: title,
			}
		}

		// The mismatched row sits in the middle for the same reason the slot
		// collision does in the scenario above: only the row after it tells a
		// batch that carried on from one that gave up.
		batch := []library.Episode{
			episode(dark.ID, 1, "Geheimnisse"),
			episode(other.ID, 2, "Lügen"),
			episode(dark.ID, 3, "Gestern und heute"),
		}
		results, err := db.Episodes().UpsertMany(t.Context(), batch)
		if err != nil {
			t.Fatalf("UpsertMany() = %v, want nil — a refused row is that row's outcome", err)
		}
		if len(results) != len(batch) {
			t.Fatalf("UpsertMany() returned %d results for %d episodes", len(results), len(batch))
		}
		if !isForeignKeyRefusal(results[1].Err) {
			t.Errorf("EpisodeUpsertResult[1].Err = %v, want ErrConflict from the foreign key — its "+
				"season is not under the series it names", results[1].Err)
		}
		for _, i := range []int{0, 2} {
			if results[i].Err != nil {
				t.Fatalf("EpisodeUpsertResult[%d].Err = %v, want nil", i, results[i].Err)
			}
			if _, err := db.Episodes().Get(t.Context(), results[i].Episode.ID); err != nil {
				t.Errorf("Episodes().Get(%q) = %v, want the row written beside the refused one",
					results[i].Episode.ID, err)
			}
		}

		listed, err := db.Episodes().ListBySeason(t.Context(), season.ID)
		if err != nil {
			t.Fatalf("ListBySeason() = %v, want nil", err)
		}
		if len(listed) != 2 || listed[0].ID != results[0].Episode.ID ||
			listed[1].ID != results[2].Episode.ID {
			t.Errorf("ListBySeason() = %v, want exactly the two consistent rows", listed)
		}
	})

	t.Run("an episode moved with both its season and its series is listed under the new series", func(t *testing.T) {
		// Attributes checked: the error from the moving Upsert, and the SeriesID
		// and SeasonID ListByLibraryIncludingTombstoned reports for the row.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		other := seedSeries(t, db, root.ID, "Babylon Berlin")
		darkSeason := seedSeason(t, db, dark.ID, 1)
		otherSeason := seedSeason(t, db, other.ID, 1)
		kept := seedEpisode(t, db, root.ID, dark.ID, darkSeason.ID, 1, 1, "Geheimnisse")

		// The constraint must refuse a disagreement and nothing else: a write
		// that changes both parents together is a consistent row.
		moved := kept
		moved.SeriesID = other.ID
		moved.SeasonID = otherSeason.ID
		if _, err := storagetest.UpsertEpisode(t.Context(), db, moved); err != nil {
			t.Fatalf("Upsert() moving the episode with both parents = %v, want nil", err)
		}

		listed, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibraryIncludingTombstoned() = %v, want nil", err)
		}
		if len(listed) != 1 || listed[0].ID != kept.ID || listed[0].SeriesID != other.ID ||
			listed[0].SeasonID != otherSeason.ID {
			t.Errorf("ListByLibraryIncludingTombstoned() = %+v, want %q alone under %q, season %q",
				listed, kept.ID, other.ID, otherSeason.ID)
		}
	})

	t.Run("every season under a root comes back grouped by its series", func(t *testing.T) {
		// Attributes checked: the (Season.SeriesID, Season.Number) pairs
		// ListByLibrary returns and their order, Season.EpisodeCount per row, the
		// absence of a series holding no seasons, the absence of every season
		// under a second root, and that root's own listing.
		t.Parallel()

		// One query per root rather than one per series is what the scanner's
		// loadRoot leans on (#61), and it regroups the flat answer in Go by
		// SeriesID — so the pairs below, and not merely how many rows come back,
		// are what that regrouping is entitled to assume.
		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		other := seedRoot(t, db, "Kinderserien", "/media/kinder", library.TypeSeries)

		dark := seedSeries(t, db, root.ID, "Dark")
		babylon := seedSeries(t, db, root.ID, "Babylon Berlin")
		// A series folder whose seasons have all been pruned. It has to
		// contribute nothing at all rather than an empty group the caller then
		// has to know to skip.
		seedSeries(t, db, root.ID, "Nur ein Ordner")

		// Written neither in season order nor grouped by series, so the order
		// asserted below is the query's doing rather than the insertion order
		// showing through.
		seedSeason(t, db, dark.ID, 3)
		seedSeason(t, db, babylon.ID, 2)
		darkOne := seedSeason(t, db, dark.ID, 1)
		seedSeason(t, db, babylon.ID, 1)
		seedSeason(t, db, dark.ID, 2)

		// One episode under one of the five, because the count is a correlated
		// subquery in the shared column list rather than a stored column: a
		// listing that dropped it would report every season empty, and the
		// series page a scan feeds would render as a library with no episodes.
		seedEpisode(t, db, root.ID, dark.ID, darkOne.ID, 1, 1, "Geheimnisse")

		// A second root with a season of its own, because "returns the right
		// rows" and "returns every row in the index" are the same assertion
		// against a database holding one root.
		sandmann := seedSeries(t, db, other.ID, "Unser Sandmännchen")
		elsewhere := seedSeason(t, db, sandmann.ID, 1)

		listed, err := db.Seasons().ListByLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}

		// The rows are ordered by series identifier, which is minted rather than
		// chosen, so the expectation sorts the two identifiers the same way
		// SQLite does instead of writing an order out that a fresh run would
		// invalidate.
		type slot struct {
			seriesID string
			number   int
		}
		bySeries := map[string][]int{dark.ID: {1, 2, 3}, babylon.ID: {1, 2}}
		seriesIDs := []string{dark.ID, babylon.ID}
		slices.Sort(seriesIDs)
		want := make([]slot, 0, 5)
		for _, id := range seriesIDs {
			for _, number := range bySeries[id] {
				want = append(want, slot{id, number})
			}
		}

		got := make([]slot, 0, len(listed))
		for _, season := range listed {
			got = append(got, slot{season.SeriesID, season.Number})
		}
		if !slices.Equal(got, want) {
			t.Errorf("ListByLibrary() returned %v, want %v — one series' seasons have to arrive "+
				"together and ascending, since the caller groups them by SeriesID in one pass "+
				"and never sorts them again", got, want)
		}

		for _, season := range listed {
			wantCount := 0
			if season.ID == darkOne.ID {
				wantCount = 1
			}
			if season.EpisodeCount != wantCount {
				t.Errorf("season %d of series %q reports EpisodeCount %d, want %d",
					season.Number, season.SeriesID, season.EpisodeCount, wantCount)
			}
			if season.SeriesID == sandmann.ID || season.ID == elsewhere.ID {
				t.Errorf("ListByLibrary(%q) returned season %q from the other root — season carries "+
					"no library_id of its own, so a subquery that lost its condition would hand a "+
					"scan of one root the whole index", root.ID, season.ID)
			}
		}

		// And the other root still lists its own, so the exclusion above is
		// scoping rather than a query that returns too little.
		if seasons, err := db.Seasons().ListByLibrary(t.Context(), other.ID); err != nil ||
			len(seasons) != 1 || seasons[0].ID != elsewhere.ID {
			t.Errorf("the other root lists %v, %v; want the one season seeded under it", seasons, err)
		}

		// ListByLibraryLean is the scanner's own read of the same root: the same
		// (SeriesID, Number) rows in the same order as ListByLibrary, but with
		// EpisodeCount always zero — seasonColumnsLean omits the column
		// entirely, so this pins the scanner's read path pays nothing for a
		// count it never reads (#320), while proving the leaner query still
		// selects the identical set of rows the API-facing one does.
		lean, err := db.Seasons().ListByLibraryLean(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibraryLean() = %v, want nil", err)
		}
		leanGot := make([]slot, 0, len(lean))
		for _, season := range lean {
			leanGot = append(leanGot, slot{season.SeriesID, season.Number})
			if season.EpisodeCount != 0 {
				t.Errorf("ListByLibraryLean() season %d of series %q reports EpisodeCount %d, "+
					"want 0 — the lean column list carries no episode_count to read one from, "+
					"however many episodes the season actually has (this one, %s, has some)",
					season.Number, season.SeriesID, season.EpisodeCount, season.ID)
			}
		}
		if !slices.Equal(leanGot, want) {
			t.Errorf("ListByLibraryLean() returned %v, want %v — the same rows in the same order "+
				"as ListByLibrary, minus EpisodeCount", leanGot, want)
		}
	})

	t.Run("every episode under a root comes back grouped by its series", func(t *testing.T) {
		// Attributes checked: the (Episode.SeriesID, SeasonNumber, EpisodeNumber)
		// triples ListByLibrary returns and their order, the Title, SeasonID and
		// MediaFileID on each row, the absence of a season holding no episodes,
		// the absence of every episode under a second root, and that root's own
		// listing.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		other := seedRoot(t, db, "Kinderserien", "/media/kinder", library.TypeSeries)

		dark := seedSeries(t, db, root.ID, "Dark")
		babylon := seedSeries(t, db, root.ID, "Babylon Berlin")

		darkOne := seedSeason(t, db, dark.ID, 1)
		darkTwo := seedSeason(t, db, dark.ID, 2)
		babylonOne := seedSeason(t, db, babylon.ID, 1)
		// A season nothing plays from: it contributes no episode rather than a
		// zero-valued row the caller would key on an empty MediaFileID.
		seedSeason(t, db, babylon.ID, 2)

		type placement struct {
			seriesID string
			seasonID string
			season   int
			episode  int
			title    string
		}
		// Written across both series and out of number order within each, so
		// that the ordering asserted below cannot be the insertion order.
		seeded := []placement{
			{dark.ID, darkTwo.ID, 2, 2, "Ein Ende"},
			{babylon.ID, babylonOne.ID, 1, 2, "Alles Lüge"},
			{dark.ID, darkOne.ID, 1, 3, "Gestern und heute"},
			{dark.ID, darkOne.ID, 1, 1, "Geheimnisse"},
			{babylon.ID, babylonOne.ID, 1, 1, "Die Tote"},
			{dark.ID, darkTwo.ID, 2, 1, "Anfänge"},
		}
		for _, e := range seeded {
			seedEpisode(t, db, root.ID, e.seriesID, e.seasonID, e.season, e.episode, e.title)
		}

		sandmann := seedSeries(t, db, other.ID, "Unser Sandmännchen")
		sandmannSeason := seedSeason(t, db, sandmann.ID, 1)
		elsewhere := seedEpisode(t, db, other.ID, sandmann.ID, sandmannSeason.ID, 1, 1, "Abendgruß")

		listed, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibraryIncludingTombstoned() = %v, want nil", err)
		}

		// Sorted the way the query claims to order rather than written out, for
		// the same reason as the seasons above: the series identifier leading the
		// order is minted per run.
		want := slices.Clone(seeded)
		slices.SortFunc(want, func(a, b placement) int {
			return cmp.Or(
				cmp.Compare(a.seriesID, b.seriesID),
				cmp.Compare(a.season, b.season),
				cmp.Compare(a.episode, b.episode),
			)
		})
		if len(listed) != len(want) {
			t.Fatalf("ListByLibraryIncludingTombstoned() returned %d episodes, want %d — every "+
				"episode under the root and nothing else: %+v", len(listed), len(want), listed)
		}

		for i, wantEpisode := range want {
			got := listed[i]
			if got.SeriesID != wantEpisode.seriesID || got.SeasonNumber != wantEpisode.season ||
				got.EpisodeNumber != wantEpisode.episode {
				t.Errorf("the listing[%d] is S%02dE%02d of series %q, want S%02dE%02d of %q — "+
					"one series' episodes arrive together and ascending, which is what lets a "+
					"caller group the flat answer without sorting it", i, got.SeasonNumber,
					got.EpisodeNumber, got.SeriesID, wantEpisode.season, wantEpisode.episode,
					wantEpisode.seriesID)
				continue
			}
			if got.Title != wantEpisode.title {
				t.Errorf("the listing[%d].Title = %q, want %q", i, got.Title, wantEpisode.title)
			}
			if got.SeasonID != wantEpisode.seasonID {
				t.Errorf("the listing[%d].SeasonID = %q, want %q — the season a row hangs from "+
					"is what a rescan compares its folders against", i, got.SeasonID, wantEpisode.seasonID)
			}
			if got.MediaFileID == "" {
				t.Errorf("the listing[%d] plays from no file; the scanner keys this whole "+
					"listing on MediaFileID, and an empty one collapses every row onto itself", i)
			}
		}

		for _, episode := range listed {
			if episode.SeriesID == sandmann.ID || episode.ID == elsewhere.ID {
				t.Errorf("ListByLibraryIncludingTombstoned(%q) returned episode %q from the other "+
					"root — episode carries no library_id either, so the subquery is the whole of "+
					"the scoping", root.ID, episode.ID)
			}
		}
		if episodes, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), other.ID); err != nil ||
			len(episodes) != 1 || episodes[0].ID != elsewhere.ID {
			t.Errorf("the other root lists %v, %v; want the one episode seeded under it", episodes, err)
		}
	})

	t.Run("a root holding no series at all lists nothing", func(t *testing.T) {
		// Attributes checked: the rows and the error both ListByLibrary calls
		// return for an empty root and for an identifier no root ever had, and
		// the rows a populated second root still lists.
		t.Parallel()

		// The first scan of a configured root reaches both of these before
		// anything has been written, so an empty answer is the ordinary case
		// rather than the edge one — and it has to be no rows and no error, not
		// an error the scan would abandon the root over.
		db := openIndex(t)
		empty := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		other := seedRoot(t, db, "Kinderserien", "/media/kinder", library.TypeSeries)

		sandmann := seedSeries(t, db, other.ID, "Unser Sandmännchen")
		season := seedSeason(t, db, sandmann.ID, 1)
		seedEpisode(t, db, other.ID, sandmann.ID, season.ID, 1, 1, "Abendgruß")

		for _, tc := range []struct {
			name      string
			libraryID string
		}{
			{name: "a root nothing has scanned yet", libraryID: empty.ID},
			{name: "an identifier no root ever had", libraryID: "lb_never_configured"},
		} {
			if seasons, err := db.Seasons().ListByLibrary(t.Context(), tc.libraryID); err != nil ||
				len(seasons) != 0 {
				t.Errorf("Seasons().ListByLibrary() for %s = %v, %v; want no rows and no error",
					tc.name, seasons, err)
			}
			if episodes, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), tc.libraryID); err != nil ||
				len(episodes) != 0 {
				t.Errorf("Episodes().ListByLibraryIncludingTombstoned() for %s = %v, %v; want no rows and no error",
					tc.name, episodes, err)
			}
		}

		// The index does hold seasons and episodes, so the four empty answers
		// above are the scoping and not a pair of queries that return nothing.
		if seasons, err := db.Seasons().ListByLibrary(t.Context(), other.ID); err != nil ||
			len(seasons) != 1 {
			t.Errorf("the populated root lists %v, %v; want its one season — otherwise the empty "+
				"answers above prove nothing", seasons, err)
		}
		if episodes, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), other.ID); err != nil ||
			len(episodes) != 1 {
			t.Errorf("the populated root lists %v, %v; want its one episode", episodes, err)
		}
	})

	t.Run("the household profile is there from the first migration", func(t *testing.T) {
		// Attributes checked: User.ID and User.Name from Household, and ErrNotFound
		// for any other profile.
		t.Parallel()

		db := openIndex(t)

		// Nothing creates it at startup, deliberately: progress needs a referent
		// from the moment the schema exists, and a randomly minted identifier would
		// have to be discovered before the first write.
		user, err := db.Users().Household(t.Context())
		if err != nil {
			t.Fatalf("Household() = %v, want the profile the migration inserted", err)
		}
		if user.ID != library.HouseholdUserID {
			t.Errorf("User.ID = %q, want %q", user.ID, library.HouseholdUserID)
		}
		if user.Name == "" {
			t.Error("User.Name is empty")
		}

		if _, err := db.Users().Get(t.Context(), "usr_someone_else"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Get() for a profile that does not exist = %v, want ErrNotFound", err)
		}
	})

	t.Run("playback progress is idempotent", func(t *testing.T) {
		// Attributes checked: the number of rows after two writes, and
		// PositionSeconds, DurationSeconds, Completed and UpdatedAt read back.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, root.ID, "Manitu.mp4")
		movie := seedMovie(t, db, root.ID, file.ID, "Der Schuh des Manitu")

		// (user, item type, item id) is the table's primary key, so the same
		// position written twice is one row either way and the last write wins.
		// A client reports its position every few seconds; anything else would
		// grow a row per report.
		seedProgress(t, db, library.ItemMovie, movie.ID, 120, false)
		stored := seedProgress(t, db, library.ItemMovie, movie.ID, 240.5, false)

		read, err := db.Progress().Get(t.Context(), library.HouseholdUserID, library.ItemMovie, movie.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the recorded position", err)
		}
		if read.PositionSeconds != 240.5 {
			t.Errorf("Progress.PositionSeconds = %v, want the most recent 240.5", read.PositionSeconds)
		}
		if read.DurationSeconds != 5400 {
			t.Errorf("Progress.DurationSeconds = %v, want 5400 — it is repeated here so a client "+
				"can render a bar without a second request", read.DurationSeconds)
		}
		if read.Completed {
			t.Error("Progress.Completed = true for a title in the middle")
		}
		if !read.UpdatedAt.Equal(storedTime(stored.UpdatedAt)) {
			t.Errorf("Progress.UpdatedAt = %v, want %v", read.UpdatedAt, storedTime(stored.UpdatedAt))
		}

		unfinished, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, 10)
		if err != nil {
			t.Fatalf("ListUnfinished() = %v, want nil", err)
		}
		if len(unfinished) != 1 {
			t.Errorf("ListUnfinished() returned %d rows, want the one title with a position", len(unfinished))
		}

		if _, err := db.Progress().Get(t.Context(), library.HouseholdUserID,
			library.ItemMovie, "mv_never_watched"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Get() for an unwatched title = %v, want ErrNotFound", err)
		}
	})

	t.Run("playback progress outlives the title it points at", func(t *testing.T) {
		// Attributes checked: the progress row's PositionSeconds and UpdatedAt
		// after the movie it names has been deleted and re-created, and its
		// presence in ListUnfinished throughout.
		t.Parallel()

		// This is the scenario the whole schema is arranged around. Nothing on
		// disk records how far into a film somebody watched, so progress is the
		// one thing a rescan cannot rebuild — and a rescan can still delete and
		// re-create the movie row it points at, once a tombstoned file is finally
		// reaped. item_id therefore carries no foreign key: a cascade would
		// destroy the household's viewing history the moment a scan touched the
		// title.
		db := openIndex(t)
		root := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		file := seedFile(t, db, root.ID, "Manitu.mp4")
		movie := seedMovie(t, db, root.ID, file.ID, "Der Schuh des Manitu")

		recorded := seedProgress(t, db, library.ItemMovie, movie.ID, 1800.25, false)

		// A rescan that stops finding the file: the row is tombstoned, and the
		// movie stops being readable through the filtered lookups an API caller
		// reaches it by.
		if err := db.MediaFiles().Tombstone(t.Context(), file.ID); err != nil {
			t.Fatalf("tombstoning the indexed file: %v", err)
		}
		if _, err := db.Movies().Get(t.Context(), movie.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("the movie is still readable with its media file tombstoned: %v — the rest "+
				"of this scenario would prove nothing", err)
		}

		survivor, err := db.Progress().Get(t.Context(), library.HouseholdUserID, library.ItemMovie, movie.ID)
		if err != nil {
			t.Fatalf("Progress().Get() after the movie was deleted = %v, want the position still "+
				"there: it is the one thing a rescan cannot rebuild", err)
		}
		if survivor.PositionSeconds != 1800.25 {
			t.Errorf("Progress.PositionSeconds = %v, want 1800.25 unchanged", survivor.PositionSeconds)
		}
		if !survivor.UpdatedAt.Equal(storedTime(recorded.UpdatedAt)) {
			t.Errorf("Progress.UpdatedAt = %v, want %v unchanged", survivor.UpdatedAt, recorded.UpdatedAt)
		}

		// Reads left-join and tolerate the miss, so an orphaned row is still
		// listed rather than dropped by the query that reads it.
		unfinished, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, 10)
		if err != nil {
			t.Fatalf("ListUnfinished() = %v, want nil", err)
		}
		if len(unfinished) != 1 || unfinished[0].ItemID != movie.ID {
			t.Errorf("ListUnfinished() returned %v, want the orphaned position", unfinished)
		}

		// The scan finds the file again and re-indexes it. The tombstoned row is
		// resurrected rather than replaced, so the file keeps its identifier and
		// the movie does too — which is what makes the position point back at a
		// title that exists.
		reindexed := seedFile(t, db, root.ID, "Manitu.mp4")
		if reindexed.ID != file.ID {
			t.Errorf("the re-indexed file was minted a new identifier (%q, was %q); the by-location "+
				"lookup is supposed to find the tombstoned row and reuse its id (#98)",
				reindexed.ID, file.ID)
		}
		if reindexed.DeletedAt != nil {
			t.Errorf("MediaFile.DeletedAt = %v after the file was walked again, want nil — a row "+
				"still marked gone leaves its title excluded from every listing",
				reindexed.DeletedAt)
		}
		recreated := seedMovie(t, db, root.ID, reindexed.ID, "Der Schuh des Manitu")

		after, err := db.Progress().Get(t.Context(), library.HouseholdUserID, library.ItemMovie, movie.ID)
		if err != nil {
			t.Fatalf("Progress().Get() after re-indexing = %v, want the position still there", err)
		}
		if after.PositionSeconds != 1800.25 {
			t.Errorf("Progress.PositionSeconds = %v after re-indexing, want 1800.25", after.PositionSeconds)
		}
		if recreated.ID == "" {
			t.Error("the re-created movie has no identifier")
		}
	})

	t.Run("a position the schema cannot accept is refused", func(t *testing.T) {
		t.Parallel()

		db := openIndex(t)

		tests := []struct {
			name     string
			progress library.Progress
		}{
			{
				name: "a negative position, which no player can seek to",
				progress: library.Progress{
					UserID: library.HouseholdUserID, ItemType: library.ItemMovie,
					ItemID: "mv_something", PositionSeconds: -1, DurationSeconds: 100,
				},
			},
			{
				name: "a negative duration",
				progress: library.Progress{
					UserID: library.HouseholdUserID, ItemType: library.ItemMovie,
					ItemID: "mv_something", PositionSeconds: 0, DurationSeconds: -1,
				},
			},
			{
				name: "an item type that is not a thing anyone can play",
				progress: library.Progress{
					UserID: library.HouseholdUserID, ItemType: "series",
					ItemID: "sr_something", PositionSeconds: 10, DurationSeconds: 100,
				},
			},
			{
				name: "a profile that does not exist",
				progress: library.Progress{
					UserID: "usr_nobody", ItemType: library.ItemMovie,
					ItemID: "mv_something", PositionSeconds: 10, DurationSeconds: 100,
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that the write returns an error unwrapping to
				// ErrConflict.
				t.Parallel()

				if _, err := db.Progress().Upsert(t.Context(), tc.progress); !errors.Is(err, storage.ErrConflict) {
					t.Errorf("Upsert() = %v, want ErrConflict", err)
				}
			})
		}

		// A position against a title the index does not hold is accepted, which is
		// the opposite choice and the deliberate one: item_id carries no foreign
		// key so that a position can outlive a rescan.
		if _, err := db.Progress().Upsert(t.Context(), library.Progress{
			UserID: library.HouseholdUserID, ItemType: library.ItemEpisode,
			ItemID: "ep_not_in_the_index", PositionSeconds: 30, DurationSeconds: 1500,
		}); err != nil {
			t.Errorf("Upsert() against a title that is not indexed = %v, want it accepted", err)
		}
	})

	t.Run("continue-watching excludes finished titles, newest first", func(t *testing.T) {
		// Attributes checked: the ItemIDs ListUnfinished returns, their order, and
		// the effect of the limit.
		t.Parallel()

		db := openIndex(t)

		// The timestamps are stored to the second, deliberately — the contract's
		// date-time fields carry no sub-second precision. Two rows written in the
		// same second are therefore genuinely tied, so the only way to assert the
		// ordering at all is to let the clock move between them. One second is the
		// whole cost of pinning the order continue-watching is rendered in.
		seedProgress(t, db, library.ItemMovie, "mv_watched_first", 100, false)
		time.Sleep(1100 * time.Millisecond)
		seedProgress(t, db, library.ItemMovie, "mv_watched_second", 200, false)
		seedProgress(t, db, library.ItemMovie, "mv_finished", 5400, true)

		unfinished, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, 10)
		if err != nil {
			t.Fatalf("ListUnfinished() = %v, want nil", err)
		}
		if len(unfinished) != 2 {
			t.Fatalf("ListUnfinished() returned %d rows, want the two unfinished titles: a "+
				"finished one is excluded rather than sorted to the bottom", len(unfinished))
		}
		if unfinished[0].ItemID != "mv_watched_second" || unfinished[1].ItemID != "mv_watched_first" {
			t.Errorf("ListUnfinished() returned %q then %q, want the most recently watched first",
				unfinished[0].ItemID, unfinished[1].ItemID)
		}

		limited, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, 1)
		if err != nil {
			t.Fatalf("ListUnfinished(limit 1) = %v, want nil", err)
		}
		if len(limited) != 1 || limited[0].ItemID != "mv_watched_second" {
			t.Errorf("ListUnfinished(limit 1) returned %v, want only the most recent", limited)
		}

		// Zero is a caller that did not ask for a page size, not a caller asking
		// for nothing: passed to SQL unaltered it returns an empty page, which is
		// the wrong answer to an omission. NoLimit is the caller that did ask for
		// everything. The two only tell each other apart once there is more in
		// progress than one page holds, so there is: a household that watches a
		// few minutes of everything it owns is the case the API serves unpaged.
		for i := range defaultPage + 10 {
			seedProgress(t, db, library.ItemMovie, "mv_page_"+strconv.Itoa(i), 30, false)
		}
		total := defaultPage + 12

		paged, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, 0)
		if err != nil {
			t.Fatalf("ListUnfinished(limit 0) = %v, want nil", err)
		}
		if len(paged) != defaultPage {
			t.Errorf("ListUnfinished(limit 0) returned %d rows of %d unfinished, want the default "+
				"page of %d", len(paged), total, defaultPage)
		}

		everything, err := db.Progress().ListUnfinished(t.Context(), library.HouseholdUserID, storage.NoLimit)
		if err != nil {
			t.Fatalf("ListUnfinished(NoLimit) = %v, want nil", err)
		}
		if len(everything) != total {
			t.Errorf("ListUnfinished(NoLimit) returned %d rows, want all %d unfinished titles",
				len(everything), total)
		}
	})

	t.Run("a continue-watching row carries the title it names", func(t *testing.T) {
		// Attributes checked: the ItemIDs ListContinueWatching returns and their
		// order; ItemType, Title, SeriesTitle, SeasonNumber, EpisodeNumber,
		// PositionSeconds, DurationSeconds, UpdatedAt and LibraryID per row; and the page a
		// limit of zero falls back to.
		t.Parallel()

		// The progress table holds an item type and an item id and deliberately no
		// foreign key, so a row on its own cannot say what it is a position in. This
		// query is where the title, its series and its numbers are joined back on —
		// once, rather than one query per unfinished title against a database with a
		// single writer and an SD card underneath it.
		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		file := seedFile(t, db, films.ID, "Manitu.mp4")
		manitu := seedMovie(t, db, films.ID, file.ID, "Der Schuh des Manitu")
		finished := seedMovie(t, db, films.ID,
			seedFile(t, db, films.ID, "Casablanca.mp4").ID, "Casablanca")
		removed := seedMovie(t, db, films.ID,
			seedFile(t, db, films.ID, "Verschwunden.mp4").ID, "Verschwunden")

		dark := seedSeries(t, db, serien.ID, "Dark")
		season := seedSeason(t, db, dark.ID, 2)
		episode := seedEpisode(t, db, serien.ID, dark.ID, season.ID, 2, 1, "Anfänge")

		// Ordered by a timestamp stored to the second, so two rows written inside
		// one second are genuinely tied and the clock has to move between them.
		// One second is the whole cost of pinning the order a household sees.
		seedProgress(t, db, library.ItemMovie, manitu.ID, 1800.25, false)
		time.Sleep(1100 * time.Millisecond)
		seedProgress(t, db, library.ItemEpisode, episode.ID, 600, false)

		// Neither of these may come back, for different reasons: one is finished,
		// and the other's file has been tombstoned. The position itself is still
		// there and still correct — progress outlives a rescan that stops finding
		// a title's file — but there is nothing to render for it.
		seedProgress(t, db, library.ItemMovie, finished.ID, 5400, true)
		seedProgress(t, db, library.ItemMovie, removed.ID, 90, false)
		if err := db.MediaFiles().Tombstone(t.Context(), removed.MediaFileID); err != nil {
			t.Fatalf("tombstoning the file behind a watched title: %v", err)
		}

		watching, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 10)
		if err != nil {
			t.Fatalf("ListContinueWatching() = %v, want nil", err)
		}
		if len(watching) != 2 {
			t.Fatalf("ListContinueWatching() returned %d rows, want the two unfinished titles "+
				"whose rows still exist: %+v", len(watching), watching)
		}
		if watching[0].ItemID != episode.ID || watching[1].ItemID != manitu.ID {
			t.Fatalf("the rows are %q then %q, want the most recently watched first",
				watching[0].ItemID, watching[1].ItemID)
		}

		// An episode row carries enough to render "Dark — S02E01 Anfänge" without a
		// second query, which is the whole point of the read model.
		if got := watching[0]; got.ItemType != library.ItemEpisode || got.Title != "Anfänge" {
			t.Errorf("the episode row is a %q titled %q, want an episode titled Anfänge",
				got.ItemType, got.Title)
		}
		if got := watching[0].SeriesTitle; got == nil || *got != "Dark" {
			t.Errorf("ContinueWatchingItem.SeriesTitle = %v, want Dark", got)
		}
		if got := watching[0].SeasonNumber; got == nil || *got != 2 {
			t.Errorf("ContinueWatchingItem.SeasonNumber = %v, want 2", got)
		}
		if got := watching[0].EpisodeNumber; got == nil || *got != 1 {
			t.Errorf("ContinueWatchingItem.EpisodeNumber = %v, want the season-relative 1", got)
		}
		if watching[0].PositionSeconds != 600 || watching[0].DurationSeconds != 5400 {
			t.Errorf("the episode row is at %v of %v seconds, want 600 of 5400",
				watching[0].PositionSeconds, watching[0].DurationSeconds)
		}
		if watching[0].UpdatedAt.IsZero() {
			t.Error("ContinueWatchingItem.UpdatedAt is the zero time, and it is the order key")
		}
		// The root a row plays from is what lets the API leave out a title whose
		// library this boot is no longer configured with (#350), and it has to be
		// the media file's root because that is the one streaming checks.
		if got := watching[0].LibraryID; got != serien.ID {
			t.Errorf("the episode row's LibraryID = %q, want its file's root %q", got, serien.ID)
		}
		if got := watching[1].LibraryID; got != films.ID {
			t.Errorf("the movie row's LibraryID = %q, want its file's root %q", got, films.ID)
		}

		// A film has no series and no numbers, and the three fields stay nil so the
		// handler can omit them rather than send zeroes a client would render.
		film := watching[1]
		if film.ItemType != library.ItemMovie || film.Title != "Der Schuh des Manitu" {
			t.Errorf("the movie row is a %q titled %q, want a movie titled Der Schuh des Manitu",
				film.ItemType, film.Title)
		}
		if film.SeriesTitle != nil || film.SeasonNumber != nil || film.EpisodeNumber != nil {
			t.Errorf("the movie row carries series %v, season %v and episode %v; want none of the "+
				"three", film.SeriesTitle, film.SeasonNumber, film.EpisodeNumber)
		}
		if film.PositionSeconds != 1800.25 {
			t.Errorf("the movie row is at %v seconds, want 1800.25", film.PositionSeconds)
		}

		for _, row := range watching {
			if row.ItemID == finished.ID {
				t.Error("a finished title is listed; completed rows are excluded rather than " +
					"sorted to the bottom")
			}
			if row.ItemID == removed.ID {
				t.Error("a position whose title has been deleted is listed; the join has nothing " +
					"to show for it until a scan brings the file back")
			}
		}

		// Zero is a caller that did not ask for a page size, not one asking for
		// nothing: passed to SQL unaltered it would return an empty list to somebody
		// who had watched plenty.
		defaulted, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 0)
		if err != nil {
			t.Fatalf("ListContinueWatching(limit 0) = %v, want nil", err)
		}
		if len(defaulted) != 2 {
			t.Errorf("ListContinueWatching(limit 0) returned %d rows, want the 2 on a default page",
				len(defaulted))
		}

		limited, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 1)
		if err != nil {
			t.Fatalf("ListContinueWatching(limit 1) = %v, want nil", err)
		}
		if len(limited) != 1 || limited[0].ItemID != episode.ID {
			t.Errorf("ListContinueWatching(limit 1) returned %+v, want only the most recent", limited)
		}

		// Another profile's list is empty, which is what makes this query safe to
		// serve without the request naming a user.
		other, err := db.Progress().ListContinueWatching(t.Context(), "usr_nobody", 10)
		if err != nil {
			t.Fatalf("ListContinueWatching() for another profile = %v, want nil", err)
		}
		if len(other) != 0 {
			t.Errorf("a profile that has watched nothing gets %+v, want an empty list", other)
		}

		// A page and everything are the same list until there is more in progress
		// than one page holds, so the rest of a page is seeded here — after the
		// ordering assertions above, which these rows would otherwise tie with,
		// since updated_at is stored to the second.
		//
		// Films rather than bare positions: this listing joins, and a position
		// whose title the index does not hold is dropped before any limit applies,
		// so rows with nothing to render would prove nothing about either.
		for i := range defaultPage {
			title := "Film " + strconv.Itoa(i)
			extra := seedMovie(t, db, films.ID, seedFile(t, db, films.ID, title+".mp4").ID, title)
			seedProgress(t, db, library.ItemMovie, extra.ID, 60, false)
		}
		total := defaultPage + 2

		paged, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 0)
		if err != nil {
			t.Fatalf("ListContinueWatching(limit 0) = %v, want nil", err)
		}
		if len(paged) != defaultPage {
			t.Errorf("ListContinueWatching(limit 0) returned %d rows of %d in progress, want the "+
				"default page of %d", len(paged), total, defaultPage)
		}

		// NoLimit is what the continue-watching endpoint asks for: the contract
		// gives it no paging parameter and defines total as how many titles are in
		// progress, so a capped query would under-report it with no way for a
		// client to discover the rest.
		everything, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, storage.NoLimit)
		if err != nil {
			t.Fatalf("ListContinueWatching(NoLimit) = %v, want nil", err)
		}
		if len(everything) != total {
			t.Errorf("ListContinueWatching(NoLimit) returned %d rows, want all %d unfinished "+
				"titles whose row still exists", len(everything), total)
		}
	})

	t.Run("a series' episode positions are read in one call", func(t *testing.T) {
		// Attributes checked: the ItemIDs ListEpisodesBySeries returns, finished
		// and unfinished alike; PositionSeconds, Completed, ItemType and UserID
		// on each; that an untouched episode, another series' episode and a
		// film contribute nothing; and that another profile gets an empty list
		// (#1329).
		t.Parallel()

		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		serien := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		dark := seedSeries(t, db, serien.ID, "Dark")
		darkSeason := seedSeason(t, db, dark.ID, 1)
		finished := seedEpisode(t, db, serien.ID, dark.ID, darkSeason.ID, 1, 1, "Geheimnisse")
		watching := seedEpisode(t, db, serien.ID, dark.ID, darkSeason.ID, 1, 2, "Lügen")
		untouched := seedEpisode(t, db, serien.ID, dark.ID, darkSeason.ID, 1, 3, "Gestern und heute")

		other := seedSeries(t, db, serien.ID, "Babylon Berlin")
		otherSeason := seedSeason(t, db, other.ID, 1)
		elsewhere := seedEpisode(t, db, serien.ID, other.ID, otherSeason.ID, 1, 1, "Folge 1")
		film := seedMovie(t, db, films.ID, seedFile(t, db, films.ID, "Manitu.mp4").ID, "Der Schuh des Manitu")

		// A completed episode leaves continue-watching, which is exactly why the
		// series detail needs this read: it is the only place "finished" is left.
		seedProgress(t, db, library.ItemEpisode, finished.ID, 5400, true)
		seedProgress(t, db, library.ItemEpisode, watching.ID, 600, false)
		seedProgress(t, db, library.ItemEpisode, elsewhere.ID, 300, false)
		seedProgress(t, db, library.ItemMovie, film.ID, 120, false)

		got, err := db.Progress().ListEpisodesBySeries(t.Context(), library.HouseholdUserID, dark.ID)
		if err != nil {
			t.Fatalf("ListEpisodesBySeries() = %v, want nil", err)
		}
		byID := make(map[string]library.Progress, len(got))
		for _, progress := range got {
			byID[progress.ItemID] = progress
		}
		if len(got) != 2 || len(byID) != 2 {
			t.Fatalf("ListEpisodesBySeries() returned %+v, want the two positions recorded in Dark", got)
		}
		if p, ok := byID[finished.ID]; !ok || !p.Completed || p.PositionSeconds != 5400 {
			t.Errorf("the finished episode's position = %+v (listed %v), want completed at 5400", p, ok)
		}
		if p, ok := byID[watching.ID]; !ok || p.Completed || p.PositionSeconds != 600 {
			t.Errorf("the part-watched episode's position = %+v (listed %v), want unfinished at 600", p, ok)
		}
		for _, progress := range got {
			if progress.ItemType != library.ItemEpisode || progress.UserID != library.HouseholdUserID {
				t.Errorf("a listed position is a %q of %q, want an episode of the household",
					progress.ItemType, progress.UserID)
			}
			if progress.UpdatedAt.IsZero() {
				t.Errorf("the position in %q has a zero UpdatedAt", progress.ItemID)
			}
		}
		for _, id := range []string{untouched.ID, elsewhere.ID, film.ID} {
			if _, listed := byID[id]; listed {
				t.Errorf("ListEpisodesBySeries() lists %q, which is not a position in Dark", id)
			}
		}

		nobody, err := db.Progress().ListEpisodesBySeries(t.Context(), "usr_nobody", dark.ID)
		if err != nil {
			t.Fatalf("ListEpisodesBySeries() for another profile = %v, want nil", err)
		}
		if len(nobody) != 0 {
			t.Errorf("a profile that has watched nothing gets %+v, want an empty list", nobody)
		}
	})

	t.Run("unmatched files are replaced per root rather than accumulated", func(t *testing.T) {
		// Attributes checked: the rows after each replacement, their Path, Reason,
		// LibraryID and minted ID, and ErrConflict for two records of one path.
		t.Parallel()

		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		other := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)

		// Nothing is dropped silently: a library quietly smaller than the disk it
		// came from gives the household no way to find out what is missing.
		if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID, []library.UnmatchedFile{
			{Path: "Dark/Staffel 01/Ohne Nummer.mp4", Reason: "no leading episode number"},
			{Path: "Dark/Trailer.mkv", Reason: "extension .mkv is not played directly"},
		}); err != nil {
			t.Fatalf("ReplaceForLibrary() = %v, want nil", err)
		}

		listed, err := db.UnmatchedFiles().ListByLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}
		if len(listed) != 2 {
			t.Fatalf("ListByLibrary() returned %d records, want 2", len(listed))
		}
		for _, record := range listed {
			if got, want := record.ID[:3], library.PrefixUnmatched+"_"; got != want {
				t.Errorf("UnmatchedFile.ID = %q, want the %q prefix", record.ID, want)
			}
			if record.LibraryID == nil || *record.LibraryID != root.ID {
				t.Errorf("UnmatchedFile.LibraryID = %v, want %q", record.LibraryID, root.ID)
			}
			if record.Reason == "" {
				t.Errorf("the record for %q carries no reason", record.Path)
			}
			if record.SeenAt.IsZero() {
				t.Errorf("the record for %q carries no SeenAt", record.Path)
			}
		}

		// A file that has since been renamed correctly has to stop being listed,
		// which is why the write replaces a root's whole set rather than merging
		// into it.
		if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID, []library.UnmatchedFile{
			{Path: "Dark/Trailer.mkv", Reason: "extension .mkv is not played directly"},
		}); err != nil {
			t.Fatalf("the second ReplaceForLibrary() = %v, want nil", err)
		}
		listed, err = db.UnmatchedFiles().ListByLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() = %v, want nil", err)
		}
		if len(listed) != 1 || listed[0].Path != "Dark/Trailer.mkv" {
			t.Errorf("ListByLibrary() returned %v, want only the record the second scan reported", listed)
		}

		// Replacing one root's set leaves every other root's alone.
		if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), other.ID, []library.UnmatchedFile{
			{Path: "Kaputt.mp4", Reason: "unreadable"},
		}); err != nil {
			t.Fatalf("ReplaceForLibrary() for the second root = %v, want nil", err)
		}
		if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), root.ID, nil); err != nil {
			t.Fatalf("clearing the first root = %v, want nil", err)
		}
		if listed, err = db.UnmatchedFiles().ListByLibrary(t.Context(), root.ID); err != nil || len(listed) != 0 {
			t.Errorf("ListByLibrary() = %v, %v; want an empty report after a clean scan", listed, err)
		}
		if listed, err = db.UnmatchedFiles().ListByLibrary(t.Context(), other.ID); err != nil || len(listed) != 1 {
			t.Errorf("the other root's report is %v, %v; want it untouched", listed, err)
		}

		// The whole write is one transaction, so a set that cannot be stored
		// leaves the previous report intact rather than half-erased.
		if err := db.UnmatchedFiles().ReplaceForLibrary(t.Context(), other.ID, []library.UnmatchedFile{
			{Path: "Doppelt.mp4", Reason: "unreadable"},
			{Path: "Doppelt.mp4", Reason: "reported twice by a buggy walk"},
		}); !errors.Is(err, storage.ErrConflict) {
			t.Errorf("ReplaceForLibrary() with a repeated path = %v, want ErrConflict", err)
		}
		if listed, err = db.UnmatchedFiles().ListByLibrary(t.Context(), other.ID); err != nil || len(listed) != 1 {
			t.Errorf("the report is %v, %v after a failed replacement; want the previous one intact",
				listed, err)
		}
	})

	t.Run("an empty season is pruned while a populated one survives", func(t *testing.T) {
		// Attributes checked: the count DeleteEmptyForLibrary returns, the seasons
		// ListBySeries reports afterwards, and the empty season under another root.
		t.Parallel()

		// The cascade from media_file reaches an episode but not the season it
		// hung from, so a season folder emptied on the mount would otherwise leave
		// a row a series listing still counts. Nothing observes a folder
		// disappearing — the walk only observes the files that are still there —
		// which is why this is a sweep rather than a delete beside each removal.
		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		other := seedRoot(t, db, "Kinderserien", "/media/kinder", library.TypeSeries)

		dark := seedSeries(t, db, root.ID, "Dark")
		emptied := seedSeason(t, db, dark.ID, 1)
		populated := seedSeason(t, db, dark.ID, 2)
		seedEpisode(t, db, root.ID, dark.ID, populated.ID, 2, 1, "Ein Anfang")

		// A second root with an empty season of its own: the prune is scoped to
		// the root a scan reconciled, because that is the only root whose walk
		// completed.
		sandmann := seedSeries(t, db, other.ID, "Unser Sandmännchen")
		seedSeason(t, db, sandmann.ID, 1)

		removed, err := db.Seasons().DeleteEmptyForLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("DeleteEmptyForLibrary() = %v, want nil", err)
		}
		if removed != 1 {
			t.Errorf("DeleteEmptyForLibrary() removed %d seasons, want 1 — the count is what a "+
				"scan logs, so a wrong one hides a prune that did too much", removed)
		}

		seasons, err := db.Seasons().ListBySeries(t.Context(), dark.ID)
		if err != nil {
			t.Fatalf("ListBySeries() = %v, want nil", err)
		}
		if len(seasons) != 1 || seasons[0].ID != populated.ID {
			t.Errorf("the series holds %v, want only the season that still has an episode", seasons)
		}
		if _, err := db.Seasons().Get(t.Context(), emptied.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Get() for the pruned season = %v, want ErrNotFound", err)
		}

		// ListByLibrary rather than ListBySeries, since issue #98: the
		// series-scoped listing now hides a season with no live episode under
		// it, which is exactly what this row is, so it would report the season
		// gone whether the prune took it or not. The whole-root listing is
		// unfiltered and answers the question actually being asked — whether the
		// row still exists.
		elsewhere, err := db.Seasons().ListByLibrary(t.Context(), other.ID)
		if err != nil {
			t.Fatalf("ListByLibrary() for the other root = %v, want nil", err)
		}
		if len(elsewhere) != 1 || elsewhere[0].SeriesID != sandmann.ID {
			t.Errorf("the other root holds %d seasons, want its empty one untouched — pruning "+
				"a root whose walk never ran would delete what nobody looked at", len(elsewhere))
		}
	})

	t.Run("an empty series is pruned only once its seasons have gone", func(t *testing.T) {
		// Attributes checked: the count Series().DeleteEmptyForLibrary returns
		// before and after the seasons were pruned, and Series().List after each.
		t.Parallel()

		// The ordering is the whole point: a series is empty only once its last
		// season has gone, so pruning in the other order leaves every series whose
		// seasons were about to be removed.
		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		dark := seedSeries(t, db, root.ID, "Dark")
		seedSeason(t, db, dark.ID, 1)
		empty := seedSeries(t, db, root.ID, "Nur ein Ordner")

		removed, err := db.Series().DeleteEmptyForLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("DeleteEmptyForLibrary() = %v, want nil", err)
		}
		if removed != 1 {
			t.Errorf("DeleteEmptyForLibrary() removed %d series, want 1 — only the one with no "+
				"seasons at all", removed)
		}
		// ListIncludingTombstoned rather than List, since issue #98: the
		// household-facing listing now hides a series with no live episode, and
		// neither series here has one — the fixture is about season rows, not
		// about files. The unfiltered listing is what answers whether the prune
		// took the right row.
		listed, err := db.Series().ListIncludingTombstoned(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("ListIncludingTombstoned() = %v, want nil", err)
		}
		if len(listed) != 1 || listed[0].ID != dark.ID {
			t.Errorf("the root holds %v, want the series whose season is still there — and not "+
				"%q, which had no season at all", listed, empty.ID)
		}

		// Now the seasons go, which is what makes the remaining series empty.
		if _, err := db.Seasons().DeleteEmptyForLibrary(t.Context(), root.ID); err != nil {
			t.Fatalf("pruning the seasons: %v", err)
		}
		removed, err = db.Series().DeleteEmptyForLibrary(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("the second DeleteEmptyForLibrary() = %v, want nil", err)
		}
		if removed != 1 {
			t.Errorf("DeleteEmptyForLibrary() removed %d series after its seasons were pruned, "+
				"want 1 — a series left behind is a tile the household cannot open", removed)
		}
		if listed, err = db.Series().ListIncludingTombstoned(t.Context(), root.ID); err != nil ||
			len(listed) != 0 {
			t.Errorf("ListIncludingTombstoned() = %v, %v; want the root empty once nothing is "+
				"left below it — the unfiltered listing, so that a row that survived the prune "+
				"cannot hide behind the live-episode filter", listed, err)
		}
	})

	t.Run("Touch moves a series' UpdatedAt and nothing else", func(t *testing.T) {
		// Attributes checked: Series.UpdatedAt before and after, Title, Year and
		// AddedAt across it, and the error for an identifier the index does not
		// hold.
		t.Parallel()

		// Series.UpdatedAt is specified as an aggregate — the last time the series
		// or any of its episodes changed — and nothing else in this repository can
		// express that: Upsert rewrites title, year and image, so re-stamping
		// through it would report an episode having moved as a change to the
		// series' own content.
		db := openIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		before, err := db.Series().Upsert(t.Context(), library.Series{
			LibraryID:  root.ID,
			FolderName: "Dark",
			Title:      "Dark",
			Year:       new(2017),
		})
		if err != nil {
			t.Fatalf("writing the series: %v", err)
		}
		// A season and one live episode, so the row this scenario checks the
		// stamp through looks like an ordinary populated series rather than
		// the one case Series().Get's filter treats specially — a series with
		// no episode row at all is kept, exactly as it always was (see
		// liveEpisodeExists); only one whose episode rows are all tombstoned
		// is what issue #98 taught Get to exclude, and a bare series row would
		// let the stamp be observed here just as well.
		season := seedSeason(t, db, before.ID, 1)
		seedEpisode(t, db, root.ID, before.ID, season.ID, 1, 1, "Geheimnisse")

		// An explicit time rather than a slept-through one: the column stores
		// whole seconds, so a value the test chose is the only way to tell a stamp
		// that moved from one that was written twice inside a second.
		at := time.Date(2030, 5, 4, 12, 0, 0, 0, time.UTC)
		if err := db.Series().Touch(t.Context(), before.ID, at); err != nil {
			t.Fatalf("Touch() = %v, want nil", err)
		}

		after, err := db.Series().Get(t.Context(), before.ID)
		if err != nil {
			t.Fatalf("Get() = %v, want the stamped series", err)
		}
		if !after.UpdatedAt.Equal(storedTime(at)) {
			t.Errorf("Series.UpdatedAt = %v, want %v — a client polling for changes learns that "+
				"a series gained an episode from this field alone", after.UpdatedAt, storedTime(at))
		}
		if after.Title != before.Title {
			t.Errorf("Series.Title = %q, want %q unchanged: stamping a series is not editing it",
				after.Title, before.Title)
		}
		if after.Year == nil || *after.Year != 2017 {
			t.Errorf("Series.Year = %v, want 2017 unchanged", after.Year)
		}
		if !after.AddedAt.Equal(storedTime(before.AddedAt)) {
			t.Errorf("Series.AddedAt moved from %v to %v; it records when the scanner first "+
				"indexed the series", before.AddedAt, after.AddedAt)
		}

		// The scanner only touches series it has just written, so a row that
		// vanished underneath it has nothing left to stamp — and failing there
		// would abort a scan over a series somebody deleted mid-run.
		if err := db.Series().Touch(t.Context(), "sr_does_not_exist", at); err != nil {
			t.Errorf("Touch() for an unknown series = %v, want nil", err)
		}
	})

	t.Run("a series carries when its newest live episode was first indexed", func(t *testing.T) {
		// Attributes checked: Series.NewestEpisodeAddedAt through Get and List for
		// a series whose newest episode is live, for one whose newest episode's
		// file is tombstoned, and for one with no episode row at all; and that
		// Series.AddedAt stays the series row's own.
		t.Parallel()

		// Explicit times written over a connection of the test's own: Upsert stamps
		// added_at with the clock, to the second, so episodes written in one test
		// would otherwise all share it and no order could be told apart.
		db, path := openPairingIndex(t)
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		dark := seedSeries(t, db, root.ID, "Dark")
		darkSeason := seedSeason(t, db, dark.ID, 1)
		older := seedEpisode(t, db, root.ID, dark.ID, darkSeason.ID, 1, 1, "Geheimnisse")
		newer := seedEpisode(t, db, root.ID, dark.ID, darkSeason.ID, 1, 2, "Lügen")

		morse := seedSeries(t, db, root.ID, "Morse")
		morseSeason := seedSeason(t, db, morse.ID, 1)
		kept := seedEpisode(t, db, root.ID, morse.ID, morseSeason.ID, 1, 1, "Der Tod")
		gone := seedEpisode(t, db, root.ID, morse.ID, morseSeason.ID, 1, 2, "Die Stille")

		empty := seedSeries(t, db, root.ID, "Leer")

		runDirect(t, path,
			`UPDATE series SET added_at = '2026-01-01T08:00:00Z'`,
			`UPDATE episode SET added_at = '2026-02-01T08:00:00Z' WHERE id = '`+older.ID+`'`,
			`UPDATE episode SET added_at = '2026-06-01T08:00:00Z' WHERE id = '`+newer.ID+`'`,
			`UPDATE episode SET added_at = '2026-03-01T08:00:00Z' WHERE id = '`+kept.ID+`'`,
			`UPDATE episode SET added_at = '2026-09-01T08:00:00Z' WHERE id = '`+gone.ID+`'`,
		)
		if err := db.MediaFiles().Tombstone(t.Context(), gone.MediaFileID); err != nil {
			t.Fatalf("tombstoning the newest Morse episode's file: %v", err)
		}

		seriesAdded := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
		want := map[string]time.Time{
			// The newest of two live episodes, not the first or the series' own.
			dark.ID: time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
			// A vanished episode no longer holds the series up: the household
			// cannot play it, and episodeCount does not count it.
			morse.ID: time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC),
			// No episode row at all: the series row's own time stands in.
			empty.ID: seriesAdded,
		}

		listed, err := db.Series().List(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("List() = %v, want the three series", err)
		}
		if len(listed) != len(want) {
			t.Fatalf("List() returned %d series, want %d", len(listed), len(want))
		}
		for _, series := range listed {
			if !series.NewestEpisodeAddedAt.Equal(want[series.ID]) {
				t.Errorf("List(): %s NewestEpisodeAddedAt = %v, want %v",
					series.Title, series.NewestEpisodeAddedAt, want[series.ID])
			}
			if !series.AddedAt.Equal(seriesAdded) {
				t.Errorf("List(): %s AddedAt = %v, want %v — the series row's own, unchanged by "+
					"its episodes", series.Title, series.AddedAt, seriesAdded)
			}
		}
		for id, at := range want {
			if got := mustGetSeries(t, db, id).NewestEpisodeAddedAt; !got.Equal(at) {
				t.Errorf("Get(%q).NewestEpisodeAddedAt = %v, want %v", id, got, at)
			}
		}
	})
}

// errOf discards a repository read's value and keeps its error, so a scenario
// can table several "this identifier is not in the index" checks together
// without a named variable per repository.
func errOf[T any](_ T, err error) error { return err }
