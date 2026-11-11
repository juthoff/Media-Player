// Tests for internal/storage.ImageRepo, the one repository here that is not a
// table's: the index has no image table, and its whole record of a cached frame
// is the image_id column on movie, series and episode.
//
// So what ReferencedIDs answers is "is this frame still spoken for", and the
// scanner's sweep deletes every file in the thumbnail cache the answer is no
// for. That makes an over-narrow result the expensive failure — a household's
// pictures deleted out from under rows that still name them — and it is why
// every scenario below seeds a title of each of the three kinds rather than one
// of them.
//
// Every scenario runs against a real, migrated SQLite index in a t.TempDir():
// the UNION, the NULL filter and the three tables' constraints are the subject,
// and a fake driver would prove that the fake behaves.
//
// Package storage_test, like the rest of this package's suite. openIndex,
// seedRoot, seedFile, seedSeason and ptr come from storage_test.go and
// repository_test.go; the seeds below are the ones that set an image, which
// none of those do.
//
// Scenarios:
//  1. every picture a title still names is returned once, and the union spans
//     all three tables — checks: the exact membership of the returned set, its
//     size against the number of distinct identifiers seeded, and that the
//     identifier a series shares with one of its own episodes appears as one
//     entry
//  2. titles whose pictures are all absent yield an empty set rather than a
//     NULL entry — checks: the returned error, the size of the set, and that
//     the empty string is not a member of it
//  3. an index holding no titles at all answers with an empty set — checks: the
//     returned error, that the map is non-nil, and its size
//  4. a title whose file is tombstoned no longer speaks for its frame (#374),
//     one table — checks, per row: the exact membership of the returned set,
//     that every identifier only a hidden title names is absent from it, and
//     that every identifier a visible title names is present. The rows: a
//     tombstoned film beside a live one; a tombstoned episode beside a live
//     sibling; a series every episode of which is tombstoned; the same series
//     with a live film elsewhere naming its identifier; and a series with one
//     live episode still carrying the frame of a tombstoned one. The last two
//     are guards on the fix rather than reproductions of the bug: they pass
//     against the pre-#374 query too, and fail against a fix that drops an
//     identifier by the row it came from rather than by whether any visible
//     title still names it
//
// Out of scope:
//   - Whether the three arms are joined with UNION or with UNION ALL. The
//     result is a map, which collapses duplicate rows whichever SQL produced
//     them, so no caller can tell — scenario 1 pins the contract (one entry per
//     distinct identifier, asserted against a fixture that does produce
//     duplicate rows) rather than the query text.
//   - What the scanner does with the answer, which is internal/scanner's sweep
//     and is covered in thumbnail_test.go there.
//   - A row reaped rather than tombstoned. The reap is a real DELETE whose
//     cascade takes the title row with it, so its identifier leaves the set
//     through scenario 1's plain membership; mediafile_soft_delete_test.go
//     pins that cascade.
//   - The shape of an identifier. internal/library.ImageID mints it and
//     id_test.go pins it; this repository stores and returns whatever string a
//     title row carries.
package storage_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// seedMovieImaged indexes a file and writes a film against it carrying imageID,
// which is nil for a title no scan has ever got a frame from.
func seedMovieImaged(t *testing.T, db *storage.DB, libraryID, title string, imageID *string) library.Movie {
	t.Helper()

	file := seedFile(t, db, libraryID, title+".mp4")
	stored, err := db.Movies().Upsert(t.Context(), library.Movie{
		LibraryID:   libraryID,
		MediaFileID: file.ID,
		Title:       title,
		ImageID:     imageID,
	})
	if err != nil {
		t.Fatalf("writing the film %q: %v", title, err)
	}
	return stored
}

// seedSeriesImaged writes a series under a root carrying imageID.
//
// A series has no media file of its own, so the identifier it carries is always
// one of its episodes' — which is the duplicate scenario 1 is built around.
func seedSeriesImaged(t *testing.T, db *storage.DB, libraryID, folderName string, imageID *string) library.Series {
	t.Helper()

	stored, err := db.Series().Upsert(t.Context(), library.Series{
		LibraryID:  libraryID,
		FolderName: folderName,
		Title:      folderName,
		ImageID:    imageID,
	})
	if err != nil {
		t.Fatalf("writing the series %q: %v", folderName, err)
	}
	return stored
}

// seedEpisodeImaged indexes a file and writes an episode playing from it,
// carrying imageID.
func seedEpisodeImaged(t *testing.T, db *storage.DB, libraryID, seriesID, seasonID string,
	seasonNumber, episodeNumber int, title string, imageID *string) library.Episode {
	t.Helper()

	file := seedFile(t, db, libraryID, title+".mp4")
	stored, err := db.Episodes().Upsert(t.Context(), library.Episode{
		SeriesID:      seriesID,
		SeasonID:      seasonID,
		MediaFileID:   file.ID,
		SeasonNumber:  seasonNumber,
		EpisodeNumber: episodeNumber,
		Title:         title,
		ImageID:       imageID,
	})
	if err != nil {
		t.Fatalf("writing the episode %q: %v", title, err)
	}
	return stored
}

// referencedIDs reads the live set back, sorted, so that a failure prints one
// comparable line rather than a map in whatever order Go iterated it.
func referencedIDs(t *testing.T, db *storage.DB) []string {
	t.Helper()

	referenced, err := db.Images().ReferencedIDs(t.Context())
	if err != nil {
		t.Fatalf("ReferencedIDs() = %v, want the live set", err)
	}
	return slices.Sorted(maps.Keys(referenced))
}

// TestImages checks which cached frames the index still refers to. See the file
// header for the scenario list.
func TestImages(t *testing.T) {
	t.Parallel()

	t.Run("every picture a title still names is returned once, and the union spans all three tables", func(t *testing.T) {
		// Attributes checked: the exact membership of the set ReferencedIDs
		// returns, its size, and that the identifier a series shares with one of
		// its own episodes appears as a single entry.
		t.Parallel()

		// The fixture is the shape a real index takes rather than a minimal one:
		// a film with a picture, a film without, a series carrying the identifier
		// of its own earliest episode, and an episode that has none. An
		// implementation reading only movie.image_id would still pass a
		// single-table fixture and would then delete every series' and every
		// episode's picture on the next scan.
		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		const (
			// The film's own picture, referred to by exactly one row.
			filmImage = "im_aaaaaaaaaaaaaaaaaaaaaaaaaa"
			// The earliest episode's picture, which the series borrows — so this
			// value is on two rows and has to come back as one entry.
			sharedImage = "im_bbbbbbbbbbbbbbbbbbbbbbbbbb"
		)

		seedMovieImaged(t, db, films.ID, "Casablanca", ptr(filmImage))
		// The film with no picture is what makes the NULL filter load-bearing
		// here as well as in scenario 2: without it this row's NULL joins the
		// union.
		seedMovieImaged(t, db, films.ID, "Metropolis", nil)

		dark := seedSeriesImaged(t, db, shows.ID, "Dark", ptr(sharedImage))
		season := seedSeason(t, db, dark.ID, 1)
		seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", ptr(sharedImage))
		seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", nil)

		got := referencedIDs(t, db)
		want := []string{filmImage, sharedImage}
		if !slices.Equal(got, want) {
			t.Fatalf("ReferencedIDs() = %v, want %v — this set is what the scanner's sweep "+
				"spares, so a missing entry is a household's thumbnail deleted out from "+
				"under a row that still names it", got, want)
		}
		// Stated separately from the comparison above so that a failure says
		// which of the two properties went: membership is what keeps a live frame
		// alive, and the count is the claim that one identifier on two rows is
		// one member of a set rather than two.
		if len(got) != 2 {
			t.Errorf("ReferencedIDs() returned %d entries, want 2 for the 2 distinct "+
				"identifiers seeded across 4 title rows", len(got))
		}
	})

	t.Run("titles whose pictures are all absent yield an empty set rather than a NULL entry", func(t *testing.T) {
		// Attributes checked: the error ReferencedIDs returns, the size of the
		// set, and that the empty string is not a member of it.
		t.Parallel()

		// This is what the WHERE image_id IS NOT NULL clauses buy, and the cost
		// of dropping them is not a cosmetic one. A UNION over three NULL columns
		// collapses them into one row that is not an identifier at all, which
		// this repository would either fail to scan into a string or hand back as
		// an empty-string member — a name no file in the cache matches, so the
		// sweep would then delete every frame the library has.
		db := openIndex(t)
		films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
		shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)

		seedMovieImaged(t, db, films.ID, "Casablanca", nil)
		dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
		season := seedSeason(t, db, dark.ID, 1)
		seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)

		referenced, err := db.Images().ReferencedIDs(t.Context())
		if err != nil {
			t.Fatalf("ReferencedIDs() = %v over a library nothing has a picture for, want an "+
				"empty set: a scan on a machine with no ffmpeg leaves exactly this index", err)
		}
		if len(referenced) != 0 {
			t.Errorf("ReferencedIDs() = %v, want nothing — no row names a frame",
				slices.Sorted(maps.Keys(referenced)))
		}
		if _, blank := referenced[""]; blank {
			t.Error("ReferencedIDs() has the empty string as a member; that is a NULL that " +
				"reached the set, and it matches no file in the cache")
		}
	})

	t.Run("an index holding no titles at all answers with an empty set", func(t *testing.T) {
		// Attributes checked: the error ReferencedIDs returns, that the map is
		// non-nil, and its size.
		t.Parallel()

		// The state a server is in between its first boot and its first scan, and
		// the one where getting it wrong is cheapest to do and most expensive to
		// have: the sweep runs against whatever the cache directory holds, so a
		// query that errored here would be indistinguishable from "nothing is
		// referenced" to a caller that ignored the error.
		referenced, err := openIndex(t).Images().ReferencedIDs(t.Context())
		if err != nil {
			t.Fatalf("ReferencedIDs() = %v over an empty index, want an empty set", err)
		}
		if referenced == nil {
			t.Error("ReferencedIDs() = nil, want an allocated set — the caller does a lookup " +
				"per file in the cache, and a nil map that is later written to panics")
		}
		if len(referenced) != 0 {
			t.Errorf("ReferencedIDs() = %v over an empty index, want nothing",
				slices.Sorted(maps.Keys(referenced)))
		}
	})
}

// tombstone marks the given files as no longer found, through the same
// MediaFileRepo.TombstoneMany a scan's removal pass calls, so the row is in
// exactly the state a file that left the mount leaves it in.
func tombstone(t *testing.T, db *storage.DB, mediaFileIDs ...string) {
	t.Helper()

	if err := db.MediaFiles().TombstoneMany(t.Context(), mediaFileIDs); err != nil {
		t.Fatalf("tombstoning %v: %v", mediaFileIDs, err)
	}
}

// TestImagesOfTombstonedTitles checks that a title hidden behind its file's
// tombstone no longer keeps its cached frame spoken for (#374). See the file
// header's scenario 4.
//
// Before #374 a tombstoned file's title kept its image_id, and the sweep
// spared the frame for the whole thirty-day retention window — a frame for a
// title no household can see. The other direction is the one that costs a
// picture, so every row below also names what must stay: the live neighbour
// that shares a root, and the series still visible through one live episode.
func TestImagesOfTombstonedTitles(t *testing.T) {
	t.Parallel()

	// One identifier per role, each spelled at the width library.ImageID
	// produces.
	const (
		// liveFilmImage is the picture of a film whose file is still there.
		liveFilmImage = "im_cccccccccccccccccccccccccc"
		// goneFilmImage is the picture of a film whose file is tombstoned.
		goneFilmImage = "im_dddddddddddddddddddddddddd"
		// firstEpisodeImage is the earliest episode's picture, which the
		// series borrows.
		firstEpisodeImage = "im_eeeeeeeeeeeeeeeeeeeeeeeeee"
		// secondEpisodeImage is the later episode's own picture.
		secondEpisodeImage = "im_ffffffffffffffffffffffffff"
	)

	cases := []struct {
		// name is the household-visible claim the row makes.
		name string
		// seed stages the index for the row, under a fresh film root and a
		// fresh series root.
		seed func(t *testing.T, db *storage.DB, films, shows library.Library)
		// want is the exact set ReferencedIDs must return, sorted.
		want []string
		// gone are the identifiers only a hidden title names, which must be
		// absent; stated apart from want so a failure says which one leaked.
		gone []string
	}{
		{
			name: "a film whose file is tombstoned lets go of its frame and a live film keeps its own",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				seedMovieImaged(t, db, films.ID, "Metropolis", ptr(liveFilmImage))
				gone := seedMovieImaged(t, db, films.ID, "Casablanca", ptr(goneFilmImage))
				tombstone(t, db, gone.MediaFileID)
			},
			want: []string{liveFilmImage},
			gone: []string{goneFilmImage},
		},
		{
			name: "an episode whose file is tombstoned lets go of its frame and a live sibling keeps its own",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", ptr(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", ptr(firstEpisodeImage))
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", ptr(secondEpisodeImage))
				tombstone(t, db, gone.MediaFileID)
			},
			want: []string{firstEpisodeImage},
			gone: []string{secondEpisodeImage},
		},
		{
			// The series is hidden once no episode is live (SeriesRepo.Get
			// answers ErrNotFound), so the picture it borrowed is named by
			// nothing a household can reach. The live film is there so the
			// expected set is not empty, which an implementation returning
			// nothing at all would otherwise satisfy.
			name: "a series every episode of which is tombstoned lets go of its frame",
			seed: func(t *testing.T, db *storage.DB, films, shows library.Library) {
				seedMovieImaged(t, db, films.ID, "Metropolis", ptr(liveFilmImage))
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", ptr(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				first := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", ptr(firstEpisodeImage))
				second := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", ptr(secondEpisodeImage))
				tombstone(t, db, first.MediaFileID, second.MediaFileID)
			},
			want: []string{liveFilmImage},
			gone: []string{firstEpisodeImage, secondEpisodeImage},
		},
		{
			// A guard: the set is over identifiers, not over rows, so a hidden
			// series naming a frame a visible title also names must not take
			// that frame with it.
			name: "a hidden series' frame stays when a live title elsewhere names the same identifier",
			seed: func(t *testing.T, db *storage.DB, films, shows library.Library) {
				seedMovieImaged(t, db, films.ID, "Metropolis", ptr(firstEpisodeImage))
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", ptr(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				only := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", ptr(firstEpisodeImage))
				tombstone(t, db, only.MediaFileID)
			},
			want: []string{firstEpisodeImage},
			gone: nil,
		},
		{
			// A guard, and the over-reach this fix is most likely to commit: the
			// series still lists, still shows its borrowed picture, and that
			// picture happens to be the frame of the episode that went. Deciding
			// by "is this the frame of a tombstoned file" rather than "does a
			// visible title name it" deletes the cover of a series the household
			// is in the middle of.
			name: "a series with a live episode keeps its frame even when it is a tombstoned episode's",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", ptr(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", ptr(firstEpisodeImage))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", ptr(secondEpisodeImage))
				tombstone(t, db, gone.MediaFileID)
			},
			want: []string{firstEpisodeImage, secondEpisodeImage},
			gone: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact membership of the set ReferencedIDs
			// returns, that every identifier in gone is absent from it, and that
			// every identifier in want is present.
			t.Parallel()

			db := openIndex(t)
			films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			tc.seed(t, db, films, shows)

			got := referencedIDs(t, db)
			for _, id := range tc.gone {
				if slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v still holds %q, which only a title hidden behind its "+
						"file's tombstone names — the sweep spares it for the whole retention window "+
						"though no household can see that title (#374)", got, id)
				}
			}
			for _, id := range tc.want {
				if !slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v lacks %q, which a title the household can still see "+
						"names — the next sweep deletes that picture", got, id)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("ReferencedIDs() = %v, want exactly %v", got, tc.want)
			}
		})
	}
}
