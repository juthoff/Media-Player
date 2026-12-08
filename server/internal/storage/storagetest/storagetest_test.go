// Tests for internal/storage/storagetest, the test-support package other
// packages' tests stage a file or an episode row with and look a file's row up
// by path through.
//
// The helpers are fixtures, and a fixture that quietly does something other
// than what its caller believes is a scenario elsewhere asserting on the wrong
// row. So what is pinned here is the part each helper adds on top of the
// repository call it wraps: which element of a one-row batch comes back, how a
// refused row turns back into an error, and which row a path picks out of a
// whole root — against a real SQLite file, since the constraints that refuse a
// row are the schema's.
//
// Package storagetest_test: every function under test is exported and is the
// whole subject.
//
// Scenarios, in TestUpsertMediaFile:
//  1. a new path is written and returned as stored — checks: a minted
//     MediaFile.ID, and LibraryID, RelativePath, SizeBytes, Playable,
//     CreatedAt and UpdatedAt against the row MediaFiles().Get reads back
//  2. the same path again keeps its identifier — checks: MediaFile.ID across
//     two writes, the SizeBytes the second one stored
//  3. a tombstoned row at the path is resurrected — checks: MediaFile.ID and a
//     nil DeletedAt after the write
//  4. a root the index does not hold is refused — checks: a non-nil error and
//     the zero MediaFile
//
// Scenarios, in TestUpsertEpisode:
//  5. an episode is written and returned as stored — checks: a minted
//     Episode.ID, the row Episodes().Get reads back for it
//  6. a second file claiming a taken slot is refused — checks: the error
//     against storage.ErrConflict, the zero Episode, and that the slot's
//     holder is still the series' only episode
//  7. a closed index fails the call — checks: a non-nil error that is not
//     storage.ErrConflict, and the zero Episode
//
// Scenarios, in TestMediaFileByLocation:
//  8. the row at a path is returned — checks: MediaFile.ID, LibraryID and
//     RelativePath, and that the same path under a second root answers with
//     that root's own row
//  9. a tombstoned row is still returned — checks: MediaFile.ID and a non-nil
//     DeletedAt
//  10. a path the root does not hold is not found — checks: the error against
//     storage.ErrNotFound and the zero MediaFile, for an unknown path and for
//     a path only another root holds
//  11. a closed index fails the call — checks: a non-nil error that is not
//     storage.ErrNotFound, and the zero MediaFile
//
// Out of scope:
//   - What UpsertMany and ListByLibrary do with a batch or a root of many
//     rows, which internal/storage's own tests cover.
package storagetest_test

import (
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// openIndex opens a fresh index in the test's own temporary directory and
// closes it when the test ends.
func openIndex(t *testing.T) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db
}

// closedIndex returns an index that has already been closed, so every call
// against it fails before it reaches a row.
func closedIndex(t *testing.T) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("closing the index: %v", err)
	}
	return db
}

// seedRoots reconciles one movie root and one series root into the index and
// returns them in that order.
func seedRoots(t *testing.T, db *storage.DB) (library.Library, library.Library) {
	t.Helper()

	stored, err := db.Libraries().Sync(t.Context(), []library.Library{
		{Name: "Filme", Type: library.TypeMovie, Path: "/media/filme"},
		{Name: "Serien", Type: library.TypeSeries, Path: "/media/serien"},
	})
	if err != nil {
		t.Fatalf("seeding the roots: %v", err)
	}
	if len(stored) != 2 {
		t.Fatalf("Sync returned %d roots, want 2", len(stored))
	}
	return stored[0], stored[1]
}

// seedSeason writes a series and its first season under root and returns the
// season, which carries the series' identifier.
func seedSeason(t *testing.T, db *storage.DB, root library.Library) library.Season {
	t.Helper()

	series, err := db.Series().Upsert(t.Context(), library.Series{
		LibraryID: root.ID, FolderName: "Dark", Title: "Dark",
	})
	if err != nil {
		t.Fatalf("seeding the series: %v", err)
	}
	season, err := db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID: series.ID, Number: 1, FolderName: "Staffel 01",
		NumberingMode: library.NumberingSeasonRelative,
	})
	if err != nil {
		t.Fatalf("seeding the season: %v", err)
	}
	return season
}

// seedFile stages one playable file's row at relPath under root.
func seedFile(t *testing.T, db *storage.DB, root library.Library, relPath string) library.MediaFile {
	t.Helper()

	file, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID: root.ID, RelativePath: relPath, Playable: true,
	})
	if err != nil {
		t.Fatalf("seeding the file %q: %v", relPath, err)
	}
	return file
}

// TestUpsertMediaFile covers scenarios 1 to 4. See the file header.
func TestUpsertMediaFile(t *testing.T) {
	t.Parallel()

	t.Run("a new path is written and returned as stored", func(t *testing.T) {
		// Attributes checked: MediaFile.ID, and the returned LibraryID,
		// RelativePath, SizeBytes, Playable, CreatedAt and UpdatedAt against the
		// row MediaFiles().Get reads back.
		t.Parallel()

		db := openIndex(t)
		films, _ := seedRoots(t, db)

		stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID: films.ID, RelativePath: "Manitu.mp4", SizeBytes: 4096, Playable: true,
		})
		if err != nil {
			t.Fatalf("UpsertMediaFile() = %v, want nil", err)
		}
		if stored.ID == "" {
			t.Fatal("UpsertMediaFile() returned no MediaFile.ID, want the minted one")
		}

		read, err := db.MediaFiles().Get(t.Context(), stored.ID)
		if err != nil {
			t.Fatalf("MediaFiles().Get(%q) = %v, want the row just written", stored.ID, err)
		}
		// Field by field rather than whole: the fixture carries no ModTime, and
		// the zero time does not survive the nanosecond column it is stored in.
		if read.LibraryID != stored.LibraryID || read.RelativePath != stored.RelativePath ||
			read.SizeBytes != stored.SizeBytes || read.Playable != stored.Playable ||
			!read.CreatedAt.Equal(stored.CreatedAt) || !read.UpdatedAt.Equal(stored.UpdatedAt) {
			t.Errorf("UpsertMediaFile() returned %+v, want the row as stored, %+v", stored, read)
		}
		if stored.LibraryID != films.ID || stored.RelativePath != "Manitu.mp4" || stored.SizeBytes != 4096 {
			t.Errorf("UpsertMediaFile() returned %+v, want the file it was handed under root %q",
				stored, films.ID)
		}
	})

	t.Run("the same path again keeps its identifier", func(t *testing.T) {
		// Attributes checked: MediaFile.ID across two writes and the stored
		// SizeBytes after the second.
		t.Parallel()

		db := openIndex(t)
		films, _ := seedRoots(t, db)
		first := seedFile(t, db, films, "Manitu.mp4")

		second, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID: films.ID, RelativePath: "Manitu.mp4", SizeBytes: 8192, Playable: true,
		})
		if err != nil {
			t.Fatalf("UpsertMediaFile() on a path already indexed = %v, want nil", err)
		}
		if second.ID != first.ID {
			t.Errorf("MediaFile.ID = %q on the second write, want %q unchanged", second.ID, first.ID)
		}

		read, err := db.MediaFiles().Get(t.Context(), first.ID)
		if err != nil {
			t.Fatalf("MediaFiles().Get(%q) = %v, want the row", first.ID, err)
		}
		if read.SizeBytes != 8192 {
			t.Errorf("MediaFile.SizeBytes = %d after the second write, want 8192", read.SizeBytes)
		}
	})

	t.Run("a tombstoned row at the path is resurrected", func(t *testing.T) {
		// Attributes checked: MediaFile.ID and DeletedAt after the write.
		t.Parallel()

		db := openIndex(t)
		films, _ := seedRoots(t, db)
		first := seedFile(t, db, films, "Manitu.mp4")
		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{first.ID}); err != nil {
			t.Fatalf("tombstoning the seeded row: %v", err)
		}

		again := seedFile(t, db, films, "Manitu.mp4")
		if again.ID != first.ID {
			t.Errorf("MediaFile.ID = %q after the path came back, want %q", again.ID, first.ID)
		}

		read, err := db.MediaFiles().Get(t.Context(), first.ID)
		if err != nil {
			t.Fatalf("MediaFiles().Get(%q) = %v, want the row", first.ID, err)
		}
		if read.DeletedAt != nil {
			t.Errorf("MediaFile.DeletedAt = %s after the write, want nil", read.DeletedAt)
		}
	})

	t.Run("a root the index does not hold is refused", func(t *testing.T) {
		// Attributes checked: the error and the MediaFile returned beside it.
		t.Parallel()

		db := openIndex(t)

		stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID: "lb_never_configured", RelativePath: "Manitu.mp4", Playable: true,
		})
		if err == nil {
			t.Fatal("UpsertMediaFile() under a root the index does not hold = nil, want an error")
		}
		if !reflect.DeepEqual(stored, library.MediaFile{}) {
			t.Errorf("UpsertMediaFile() returned %+v beside %v, want the zero MediaFile", stored, err)
		}
	})
}

// TestUpsertEpisode covers scenarios 5 to 7. See the file header.
func TestUpsertEpisode(t *testing.T) {
	t.Parallel()

	t.Run("an episode is written and returned as stored", func(t *testing.T) {
		// Attributes checked: Episode.ID, and the returned value against the row
		// Episodes().Get reads back.
		t.Parallel()

		db := openIndex(t)
		_, shows := seedRoots(t, db)
		season := seedSeason(t, db, shows)
		file := seedFile(t, db, shows, "Dark/Staffel 01/01 - Geheimnisse.mp4")

		stored, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
			SeriesID: season.SeriesID, SeasonID: season.ID, MediaFileID: file.ID,
			SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse",
		})
		if err != nil {
			t.Fatalf("UpsertEpisode() = %v, want nil", err)
		}
		if stored.ID == "" {
			t.Fatal("UpsertEpisode() returned no Episode.ID, want the minted one")
		}

		read, err := db.Episodes().Get(t.Context(), stored.ID)
		if err != nil {
			t.Fatalf("Episodes().Get(%q) = %v, want the row just written", stored.ID, err)
		}
		if !reflect.DeepEqual(stored, read) {
			t.Errorf("UpsertEpisode() returned %+v, want the row as stored, %+v", stored, read)
		}
	})

	t.Run("a second file claiming a taken slot is refused", func(t *testing.T) {
		// Attributes checked: the error against ErrConflict, the Episode returned
		// beside it, and the series' episodes afterwards.
		t.Parallel()

		db := openIndex(t)
		_, shows := seedRoots(t, db)
		season := seedSeason(t, db, shows)
		holderFile := seedFile(t, db, shows, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		copyFile := seedFile(t, db, shows, "Dark/Staffel 01/01 - Geheimnisse (Kopie).mp4")

		holder, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
			SeriesID: season.SeriesID, SeasonID: season.ID, MediaFileID: holderFile.ID,
			SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse",
		})
		if err != nil {
			t.Fatalf("UpsertEpisode() for the slot's first file = %v, want nil", err)
		}

		refused, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
			SeriesID: season.SeriesID, SeasonID: season.ID, MediaFileID: copyFile.ID,
			SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse (Kopie)",
		})
		if !errors.Is(err, storage.ErrConflict) {
			t.Fatalf("UpsertEpisode() for a taken slot = %v, want an error wrapping ErrConflict", err)
		}
		if !reflect.DeepEqual(refused, library.Episode{}) {
			t.Errorf("UpsertEpisode() returned %+v beside %v, want the zero Episode", refused, err)
		}

		listed, err := db.Episodes().ListBySeries(t.Context(), season.SeriesID)
		if err != nil {
			t.Fatalf("Episodes().ListBySeries() = %v, want nil", err)
		}
		if len(listed) != 1 || listed[0].ID != holder.ID {
			t.Errorf("the series lists %+v after the refusal, want only the slot's holder %q",
				listed, holder.ID)
		}
	})

	t.Run("a closed index fails the call", func(t *testing.T) {
		// Attributes checked: the error, the error against ErrConflict, and the
		// Episode returned beside it.
		t.Parallel()

		stored, err := storagetest.UpsertEpisode(t.Context(), closedIndex(t), library.Episode{
			SeriesID: "sr_absent", SeasonID: "sn_absent", MediaFileID: "mf_absent",
			SeasonNumber: 1, EpisodeNumber: 1, Title: "Geheimnisse",
		})
		if err == nil {
			t.Fatal("UpsertEpisode() against a closed index = nil, want an error")
		}
		if errors.Is(err, storage.ErrConflict) {
			t.Errorf("UpsertEpisode() against a closed index = %v, want it not to read as a "+
				"conflict: nothing was compared against a slot", err)
		}
		if !reflect.DeepEqual(stored, library.Episode{}) {
			t.Errorf("UpsertEpisode() returned %+v beside %v, want the zero Episode", stored, err)
		}
	})
}

// TestMediaFileByLocation covers scenarios 8 to 11. See the file header.
func TestMediaFileByLocation(t *testing.T) {
	t.Parallel()

	t.Run("the row at a path is returned", func(t *testing.T) {
		// Attributes checked: MediaFile.ID, LibraryID and RelativePath for the
		// same path under each of two roots.
		t.Parallel()

		db := openIndex(t)
		films, shows := seedRoots(t, db)
		seedFile(t, db, films, "Amelie.mp4")
		wanted := seedFile(t, db, films, "Manitu.mp4")
		elsewhere := seedFile(t, db, shows, "Manitu.mp4")

		for _, tc := range []struct {
			name string
			root library.Library
			want library.MediaFile
		}{
			{name: "under the root asked for", root: films, want: wanted},
			{name: "under the other root, which holds the same path", root: shows, want: elsewhere},
		} {
			got, err := storagetest.MediaFileByLocation(t.Context(), db, tc.root.ID, "Manitu.mp4")
			if err != nil {
				t.Fatalf("MediaFileByLocation() %s = %v, want the row", tc.name, err)
			}
			if got.ID != tc.want.ID || got.LibraryID != tc.root.ID || got.RelativePath != "Manitu.mp4" {
				t.Errorf("MediaFileByLocation() %s = %+v, want the row %q of root %q",
					tc.name, got, tc.want.ID, tc.root.ID)
			}
		}
	})

	t.Run("a tombstoned row is still returned", func(t *testing.T) {
		// Attributes checked: MediaFile.ID and DeletedAt.
		t.Parallel()

		db := openIndex(t)
		films, _ := seedRoots(t, db)
		gone := seedFile(t, db, films, "Manitu.mp4")
		if err := db.MediaFiles().TombstoneMany(t.Context(), []string{gone.ID}); err != nil {
			t.Fatalf("tombstoning the seeded row: %v", err)
		}

		got, err := storagetest.MediaFileByLocation(t.Context(), db, films.ID, "Manitu.mp4")
		if err != nil {
			t.Fatalf("MediaFileByLocation() for a tombstoned row = %v, want the row", err)
		}
		if got.ID != gone.ID {
			t.Errorf("MediaFile.ID = %q, want %q", got.ID, gone.ID)
		}
		if got.DeletedAt == nil {
			t.Error("MediaFile.DeletedAt is nil, want the tombstone: a caller tells a vanished " +
				"file from one never indexed by exactly this")
		}
	})

	t.Run("a path the root does not hold is not found", func(t *testing.T) {
		// Attributes checked: the error against ErrNotFound and the MediaFile
		// returned beside it.
		t.Parallel()

		db := openIndex(t)
		films, shows := seedRoots(t, db)
		seedFile(t, db, films, "Manitu.mp4")

		for _, tc := range []struct {
			name      string
			libraryID string
			relPath   string
		}{
			{name: "a path nothing was indexed at", libraryID: films.ID, relPath: "Nichts.mp4"},
			{name: "a path only the other root holds", libraryID: shows.ID, relPath: "Manitu.mp4"},
			{name: "a root the index does not hold", libraryID: "lb_never_configured", relPath: "Manitu.mp4"},
		} {
			got, err := storagetest.MediaFileByLocation(t.Context(), db, tc.libraryID, tc.relPath)
			if !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("MediaFileByLocation() for %s = %v, want an error wrapping ErrNotFound",
					tc.name, err)
			}
			if !reflect.DeepEqual(got, library.MediaFile{}) {
				t.Errorf("MediaFileByLocation() for %s returned %+v, want the zero MediaFile",
					tc.name, got)
			}
		}
	})

	t.Run("a closed index fails the call", func(t *testing.T) {
		// Attributes checked: the error, the error against ErrNotFound, and the
		// MediaFile returned beside it.
		t.Parallel()

		got, err := storagetest.MediaFileByLocation(t.Context(), closedIndex(t), "lb_absent", "Manitu.mp4")
		if err == nil {
			t.Fatal("MediaFileByLocation() against a closed index = nil, want an error")
		}
		if errors.Is(err, storage.ErrNotFound) {
			t.Errorf("MediaFileByLocation() against a closed index = %v, want it not to read as "+
				"ErrNotFound: an index that could not be read holds no opinion on the path", err)
		}
		if !reflect.DeepEqual(got, library.MediaFile{}) {
			t.Errorf("MediaFileByLocation() returned %+v beside %v, want the zero MediaFile", got, err)
		}
	})
}
