// Tests for internal/storage.ImageRepo, the one repository here that is not a
// table's: the index has no image table, and its whole record of a cached frame
// is the image_id column on movie, series and episode — and, since #75 (ADR
// 0043), on season, which carries the cover composed from the season's poster.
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
// seedRoot, seedFile and seedSeason come from storage_test.go and
// repository_test.go; the seeds below are the ones that set an image, which
// none of those do. seedSeasonImaged is also what continue_watching_test.go's
// seedShow writes a season with.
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
//  5. OwningLibraries names the root of every title carrying a frame (#639) —
//     checks, per row: the error OwningLibraries returns and the exact,
//     sorted set of library identifiers it names. The rows: a film, a series
//     and an episode, each the only carrier in its root; a film whose file is
//     tombstoned, which still owns its frame; two titles in one root carrying
//     the same frame, which name that root once; a frame carried under two
//     roots, which names both; and an identifier no row carries, which names
//     none. Since #75, three rows for a season's cover: one carried by a
//     season alone names its series' root, since season has no library_id of
//     its own; one whose season's every episode is tombstoned still names it;
//     and an identifier no season carries, beside a season carrying another,
//     names none
//  6. OwningLibraries against a closed index reports the pool rather than an
//     unowned frame (#639) — checks: that the error is non-nil, that its
//     message names the lookup step and the closed pool, and that no roots are
//     returned alongside it
//  7. a season speaks for its own cover while SeasonRepo.ListBySeries would
//     still list it (#75, ADR 0043) — checks, per row: the exact membership of
//     the set ReferencedIDs returns, that every identifier only a hidden season
//     names is absent from it, and that every identifier a listed season names
//     is present. Every season cover is named by no other row, so only a
//     season arm can put it in the set. The rows: a season with a live
//     episode; a season with no episode rows at all; a season every episode of
//     which is tombstoned, beside a live season that keeps the series showing;
//     a season with no cover beside one with a cover, which adds nothing and
//     does not break the query; and a season with one live episode beside a
//     tombstoned one, which keeps its cover
//  8. a series' and a season's portrait poster (poster_id, #86) is spoken for
//     on exactly the terms its image_id is — checks, per row: the exact
//     membership of the set ReferencedIDs returns, that every poster id only a
//     hidden row names is absent, and that every poster id a shown row names
//     is present. Every poster id is named by no other column, so only a
//     poster_id arm can put it in the set. The rows: a shown series' poster; a
//     series every episode of which is tombstoned, whose poster goes; a season
//     with a live episode; a season with no episode rows at all; a season every
//     episode of which is tombstoned, beside a live one; and a series and a
//     season with no poster beside ones with a poster, which add nothing
//  9. OwningLibraries names the root of a series' and of a season's portrait
//     poster (#86) — checks: the exact, sorted set of library identifiers
//     OwningLibraries returns for a poster id carried by a series alone, by a
//     season alone (its series' root), by a season whose every episode is
//     tombstoned, and for a poster id no row carries beside rows carrying
//     others. Since #109 (ADR 0047), two rows for a film's portrait poster: one
//     carried by a film alone names the film's root, and one whose film's file
//     is tombstoned still names it
//  10. a film's portrait poster (movie.poster_id, #109, ADR 0047) is spoken
//     for on exactly the terms its frame is — checks, per row: the exact
//     membership of the set ReferencedIDs returns, that every poster id only a
//     hidden film names is absent, and that every poster id a shown film names
//     is present. Every poster id is named by no other column, so only a movie
//     poster_id arm can put it in the set. The rows: a shown film's poster; a
//     film whose file is tombstoned, whose poster goes, beside a live one; and
//     a film with no poster beside one with a poster, which adds nothing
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
//   - A season with no episode rows under a series that is itself hidden. The
//     season arm follows SeasonRepo.ListBySeries, which does not ask about the
//     series, and a scan prunes a season with no episode rows at all
//     (SeasonRepo.DeleteEmptyForLibrary), so the case is transient.
package storage_test

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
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

// seedSeasonImaged writes a numbered season under a series carrying imageID,
// the season's own cover (ADR 0043), which is nil for a season no poster was
// read for. It is seedSeason with the one field seedSeason leaves unset.
func seedSeasonImaged(t *testing.T, db *storage.DB, seriesID string, number int, imageID *string) library.Season {
	t.Helper()

	stored, err := db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID:      seriesID,
		Number:        number,
		FolderName:    "Staffel " + strconv.Itoa(number),
		NumberingMode: library.NumberingSeasonRelative,
		ImageID:       imageID,
	})
	if err != nil {
		t.Fatalf("writing season %d: %v", number, err)
	}
	return stored
}

// seedEpisodeImaged indexes a file and writes an episode playing from it,
// carrying imageID.
func seedEpisodeImaged(t *testing.T, db *storage.DB, libraryID, seriesID, seasonID string,
	seasonNumber, episodeNumber int, title string, imageID *string) library.Episode {
	t.Helper()

	file := seedFile(t, db, libraryID, title+".mp4")
	stored, err := storagetest.UpsertEpisode(t.Context(), db, library.Episode{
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

// seedSeriesPostered writes a series under a root carrying posterID, its
// portrait poster (#86), and no cover, so that only a poster_id arm can name
// the identifier.
func seedSeriesPostered(t *testing.T, db *storage.DB, libraryID, folderName string, posterID *string) library.Series {
	t.Helper()

	stored, err := db.Series().Upsert(t.Context(), library.Series{
		LibraryID:  libraryID,
		FolderName: folderName,
		Title:      folderName,
		PosterID:   posterID,
	})
	if err != nil {
		t.Fatalf("writing the series %q: %v", folderName, err)
	}
	return stored
}

// seedSeasonPostered writes a numbered season under a series carrying
// posterID, its portrait poster (#86), and no cover.
func seedSeasonPostered(t *testing.T, db *storage.DB, seriesID string, number int, posterID *string) library.Season {
	t.Helper()

	stored, err := db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID:      seriesID,
		Number:        number,
		FolderName:    "Staffel " + strconv.Itoa(number),
		NumberingMode: library.NumberingSeasonRelative,
		PosterID:      posterID,
	})
	if err != nil {
		t.Fatalf("writing season %d: %v", number, err)
	}
	return stored
}

// seedMoviePostered indexes a file and writes a film against it carrying
// posterID, its portrait poster (#109, ADR 0047), and no frame, so that only a
// movie poster_id arm can name the identifier.
func seedMoviePostered(t *testing.T, db *storage.DB, libraryID, title string, posterID *string) library.Movie {
	t.Helper()

	file := seedFile(t, db, libraryID, title+".mp4")
	stored, err := db.Movies().Upsert(t.Context(), library.Movie{
		LibraryID:   libraryID,
		MediaFileID: file.ID,
		Title:       title,
		PosterID:    posterID,
	})
	if err != nil {
		t.Fatalf("writing the film %q: %v", title, err)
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

		seedMovieImaged(t, db, films.ID, "Casablanca", new(filmImage))
		// The film with no picture is what makes the NULL filter load-bearing
		// here as well as in scenario 2: without it this row's NULL joins the
		// union.
		seedMovieImaged(t, db, films.ID, "Metropolis", nil)

		dark := seedSeriesImaged(t, db, shows.ID, "Dark", new(sharedImage))
		season := seedSeason(t, db, dark.ID, 1)
		seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(sharedImage))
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
				seedMovieImaged(t, db, films.ID, "Metropolis", new(liveFilmImage))
				gone := seedMovieImaged(t, db, films.ID, "Casablanca", new(goneFilmImage))
				tombstone(t, db, gone.MediaFileID)
			},
			want: []string{liveFilmImage},
			gone: []string{goneFilmImage},
		},
		{
			name: "an episode whose file is tombstoned lets go of its frame and a live sibling keeps its own",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", new(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(firstEpisodeImage))
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", new(secondEpisodeImage))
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
				seedMovieImaged(t, db, films.ID, "Metropolis", new(liveFilmImage))
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", new(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				first := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(firstEpisodeImage))
				second := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", new(secondEpisodeImage))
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
				seedMovieImaged(t, db, films.ID, "Metropolis", new(firstEpisodeImage))
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", new(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				only := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(firstEpisodeImage))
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
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", new(firstEpisodeImage))
				season := seedSeason(t, db, dark.ID, 1)
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(firstEpisodeImage))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", new(secondEpisodeImage))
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

// TestImagesOfSeasons checks that a season's own cover is spoken for exactly
// while the season would still be listed (#75, ADR 0043). See the file
// header's scenario 7.
//
// A season is the fourth table carrying an image_id, and ReferencedIDs is the
// set the thumbnail sweep spares: a missing season arm deletes every composed
// cover on the next scan that covers every root, and an arm that ignores the
// tombstones keeps a hidden season's cover redeemable for the whole retention
// window, as #374 settled for frames.
func TestImagesOfSeasons(t *testing.T) {
	t.Parallel()

	// One identifier per role, each spelled at the width library.ImageID
	// produces and named by no row but the one the role says.
	const (
		// seasonCover is a season's own composed cover.
		seasonCover = "im_jjjjjjjjjjjjjjjjjjjjjjjjjj"
		// otherSeasonCover is the cover of a second season of the same series.
		otherSeasonCover = "im_kkkkkkkkkkkkkkkkkkkkkkkkkk"
		// episodeFrame is an episode's own frame.
		episodeFrame = "im_mmmmmmmmmmmmmmmmmmmmmmmmmm"
	)

	cases := []struct {
		// name is the household-visible claim the row makes.
		name string
		// seed stages the index for the row under a fresh series root; the
		// series itself never carries an image, so only a season or an episode
		// can name one.
		seed func(t *testing.T, db *storage.DB, shows library.Library)
		// want is the exact set ReferencedIDs must return, in any order.
		want []string
		// gone are the identifiers only a hidden season names, which must be
		// absent; stated apart from want so a failure says which one leaked.
		gone []string
	}{
		{
			name: "a season with a live episode speaks for its own cover",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeasonImaged(t, db, dark.ID, 1, new(seasonCover))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(episodeFrame))
			},
			want: []string{seasonCover, episodeFrame},
		},
		{
			// ListBySeries lists a season no file has been placed under yet, so
			// its cover is on screen and must survive the sweep.
			name: "a season with no episode rows at all speaks for its cover",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				seedSeasonImaged(t, db, dark.ID, 1, new(seasonCover))
			},
			want: []string{seasonCover},
		},
		{
			// The second season's live episode keeps the series listed, so the
			// first season's cover goes because of its own season alone, not
			// because the series disappeared.
			name: "a season every episode of which is tombstoned lets go of its cover",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				gone := seedSeasonImaged(t, db, dark.ID, 1, new(seasonCover))
				first := seedEpisodeImaged(t, db, shows.ID, dark.ID, gone.ID, 1, 1, "Geheimnisse", nil)
				second := seedEpisodeImaged(t, db, shows.ID, dark.ID, gone.ID, 1, 2, "Lügen", nil)
				tombstone(t, db, first.MediaFileID, second.MediaFileID)
				live := seedSeasonImaged(t, db, dark.ID, 2, nil)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, live.ID, 2, 1, "Anfänge und Enden", new(episodeFrame))
			},
			want: []string{episodeFrame},
			gone: []string{seasonCover},
		},
		{
			// The NULL filter again: a season arm without image_id IS NOT NULL
			// puts a NULL into the UNION, which fails the scan into a string and
			// with it the whole sweep.
			name: "a season with no cover adds nothing beside one that has a cover",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				bare := seedSeasonImaged(t, db, dark.ID, 1, nil)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, bare.ID, 1, 1, "Geheimnisse", nil)
				covered := seedSeasonImaged(t, db, dark.ID, 2, new(otherSeasonCover))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, covered.ID, 2, 1, "Anfänge und Enden", nil)
			},
			want: []string{otherSeasonCover},
		},
		{
			// A guard: deciding by "has a tombstoned episode" rather than "has
			// a live one" deletes the cover of a season the household is in the
			// middle of.
			name: "a season with one live episode beside a tombstoned one keeps its cover",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeasonImaged(t, db, dark.ID, 1, new(seasonCover))
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 2, "Lügen", new(episodeFrame))
				tombstone(t, db, gone.MediaFileID)
			},
			want: []string{seasonCover, episodeFrame},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact membership of the set ReferencedIDs
			// returns, that every identifier in gone is absent from it, and that
			// every identifier in want is present.
			t.Parallel()

			db := openIndex(t)
			shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			tc.seed(t, db, shows)

			got := referencedIDs(t, db)
			for _, id := range tc.gone {
				if slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v still holds %q, which only a season hidden behind its "+
						"episodes' tombstones names — the sweep spares it for the whole retention window "+
						"though no household can see that season (#374)", got, id)
				}
			}
			for _, id := range tc.want {
				if !slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v lacks %q, which a season the household can still see "+
						"names — the next sweep deletes that cover", got, id)
				}
			}
			if want := slices.Sorted(slices.Values(tc.want)); !slices.Equal(got, want) {
				t.Errorf("ReferencedIDs() = %v, want exactly %v", got, want)
			}
		})
	}
}

// TestImagesOfPosters checks that a series' and a season's portrait poster
// (poster_id, #86) is spoken for while its row would still be shown, as its
// image_id is. See the file header's scenario 8.
//
// poster_id is a fifth and sixth column carrying an image identifier, and the
// thumbnail sweep deletes every cached file ReferencedIDs leaves out: a missing
// arm deletes every portrait on the next scan that covers every root.
func TestImagesOfPosters(t *testing.T) {
	t.Parallel()

	// One identifier per role, each named by no row but the one the role says.
	const (
		// seriesPoster is a series' own portrait poster.
		seriesPoster = "im_nnnnnnnnnnnnnnnnnnnnnnnnnn"
		// seasonPoster is a season's own portrait poster.
		seasonPoster = "im_pppppppppppppppppppppppppp"
		// otherSeasonPoster is a second season's portrait poster.
		otherSeasonPoster = "im_qqqqqqqqqqqqqqqqqqqqqqqqqq"
		// episodeFrame is an episode's own frame, which keeps a series shown.
		episodeFrame = "im_rrrrrrrrrrrrrrrrrrrrrrrrrr"
	)

	cases := []struct {
		// name is the household-visible claim the row makes.
		name string
		// seed stages the index under a fresh series root.
		seed func(t *testing.T, db *storage.DB, shows library.Library)
		// want is the exact set ReferencedIDs must return, in any order.
		want []string
		// gone are the poster ids only a hidden row names.
		gone []string
	}{
		{
			name: "a shown series speaks for its portrait poster",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesPostered(t, db, shows.ID, "Dark", new(seriesPoster))
				season := seedSeason(t, db, dark.ID, 1)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(episodeFrame))
			},
			want: []string{seriesPoster, episodeFrame},
		},
		{
			// The series is hidden once no episode is live, so its poster is on
			// no screen; Babylon Berlin's live episode keeps the expected set
			// from being empty.
			name: "a series every episode of which is tombstoned lets go of its portrait poster",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesPostered(t, db, shows.ID, "Dark", new(seriesPoster))
				season := seedSeason(t, db, dark.ID, 1)
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
				tombstone(t, db, gone.MediaFileID)
				babylon := seedSeriesImaged(t, db, shows.ID, "Babylon Berlin", nil)
				live := seedSeason(t, db, babylon.ID, 1)
				seedEpisodeImaged(t, db, shows.ID, babylon.ID, live.ID, 1, 1, "Moka Efti", new(episodeFrame))
			},
			want: []string{episodeFrame},
			gone: []string{seriesPoster},
		},
		{
			name: "a season with a live episode speaks for its portrait poster",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeasonPostered(t, db, dark.ID, 1, new(seasonPoster))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
			},
			want: []string{seasonPoster},
		},
		{
			name: "a season with no episode rows at all speaks for its portrait poster",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				seedSeasonPostered(t, db, dark.ID, 1, new(seasonPoster))
			},
			want: []string{seasonPoster},
		},
		{
			name: "a season every episode of which is tombstoned lets go of its portrait poster",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				gone := seedSeasonPostered(t, db, dark.ID, 1, new(seasonPoster))
				episode := seedEpisodeImaged(t, db, shows.ID, dark.ID, gone.ID, 1, 1, "Geheimnisse", nil)
				tombstone(t, db, episode.MediaFileID)
				live := seedSeasonPostered(t, db, dark.ID, 2, new(otherSeasonPoster))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, live.ID, 2, 1, "Anfänge und Enden", nil)
			},
			want: []string{otherSeasonPoster},
			gone: []string{seasonPoster},
		},
		{
			// The NULL filter for the new arms: a poster_id arm without
			// IS NOT NULL puts a NULL into the UNION and fails the whole sweep.
			name: "a series and a season with no portrait poster add nothing beside ones that have one",
			seed: func(t *testing.T, db *storage.DB, shows library.Library) {
				bare := seedSeriesPostered(t, db, shows.ID, "Babylon Berlin", nil)
				bareSeason := seedSeasonPostered(t, db, bare.ID, 1, nil)
				seedEpisodeImaged(t, db, shows.ID, bare.ID, bareSeason.ID, 1, 1, "Moka Efti", nil)
				dark := seedSeriesPostered(t, db, shows.ID, "Dark", new(seriesPoster))
				season := seedSeasonPostered(t, db, dark.ID, 1, new(seasonPoster))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
			},
			want: []string{seriesPoster, seasonPoster},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact membership of the set ReferencedIDs
			// returns, that every id in gone is absent, and that every id in want
			// is present.
			t.Parallel()

			db := openIndex(t)
			shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			tc.seed(t, db, shows)

			got := referencedIDs(t, db)
			for _, id := range tc.gone {
				if slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v still holds %q, a portrait poster only a hidden row names — "+
						"the sweep spares it though no household can see that title (#374)", got, id)
				}
			}
			for _, id := range tc.want {
				if !slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v lacks %q, which a row the household can still see names — "+
						"the next sweep deletes that portrait", got, id)
				}
			}
			if want := slices.Sorted(slices.Values(tc.want)); !slices.Equal(got, want) {
				t.Errorf("ReferencedIDs() = %v, want exactly %v", got, want)
			}
		})
	}
}

// TestImagesOfMoviePosters checks that a film's portrait poster is spoken for
// exactly while the film is shown (#109, ADR 0047). See the file header's
// scenario 10.
//
// movie.poster_id is a seventh column carrying an image identifier, and the
// thumbnail sweep deletes every cached file ReferencedIDs leaves out: a missing
// arm deletes every film's portrait on the next scan that covers every root.
func TestImagesOfMoviePosters(t *testing.T) {
	t.Parallel()

	// One identifier per role, each named by no row but the one the role says.
	const (
		// livePoster is the portrait of a film whose file is still there.
		livePoster = "im_uuuuuuuuuuuuuuuuuuuuuuuuuu"
		// gonePoster is the portrait of a film whose file is tombstoned.
		gonePoster = "im_vvvvvvvvvvvvvvvvvvvvvvvvvv"
	)

	cases := []struct {
		// name is the household-visible claim the row makes.
		name string
		// seed stages the index under a fresh film root.
		seed func(t *testing.T, db *storage.DB, films library.Library)
		// want is the exact set ReferencedIDs must return, in any order.
		want []string
		// gone are the poster ids only a hidden film names.
		gone []string
	}{
		{
			name: "a shown film speaks for its portrait poster",
			seed: func(t *testing.T, db *storage.DB, films library.Library) {
				seedMoviePostered(t, db, films.ID, "Casablanca", new(livePoster))
			},
			want: []string{livePoster},
		},
		{
			name: "a film whose file is tombstoned lets go of its portrait poster and a live film keeps its own",
			seed: func(t *testing.T, db *storage.DB, films library.Library) {
				seedMoviePostered(t, db, films.ID, "Metropolis", new(livePoster))
				gone := seedMoviePostered(t, db, films.ID, "Casablanca", new(gonePoster))
				tombstone(t, db, gone.MediaFileID)
			},
			want: []string{livePoster},
			gone: []string{gonePoster},
		},
		{
			// The NULL filter for the new arm: a poster_id arm without
			// IS NOT NULL puts a NULL into the UNION and fails the whole sweep.
			name: "a film with no portrait poster adds nothing beside one that has one",
			seed: func(t *testing.T, db *storage.DB, films library.Library) {
				seedMoviePostered(t, db, films.ID, "Metropolis", nil)
				seedMoviePostered(t, db, films.ID, "Casablanca", new(livePoster))
			},
			want: []string{livePoster},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact membership of the set ReferencedIDs
			// returns, that every id in gone is absent, and that every id in want
			// is present.
			t.Parallel()

			db := openIndex(t)
			films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			tc.seed(t, db, films)

			got := referencedIDs(t, db)
			for _, id := range tc.gone {
				if slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v still holds %q, a portrait poster only a hidden film names — "+
						"the sweep spares it though no household can see that film (#374)", got, id)
				}
			}
			for _, id := range tc.want {
				if !slices.Contains(got, id) {
					t.Errorf("ReferencedIDs() = %v lacks %q, which a film the household can still see names — "+
						"the next sweep deletes that portrait", got, id)
				}
			}
			if want := slices.Sorted(slices.Values(tc.want)); !slices.Equal(got, want) {
				t.Errorf("ReferencedIDs() = %v, want exactly %v", got, want)
			}
		})
	}
}

// TestImageOwningLibrariesOfPosters checks which roots OwningLibraries says a
// series' or a season's portrait poster belongs to (#86). See the file
// header's scenario 9.
func TestImageOwningLibrariesOfPosters(t *testing.T) {
	t.Parallel()

	// portrait is the identifier every row asks about.
	const portrait = "im_ssssssssssssssssssssssssss"

	cases := []struct {
		// name is the claim the row makes.
		name string
		// seed stages the index under a fresh film root and a fresh series root.
		seed func(t *testing.T, db *storage.DB, films, shows library.Library)
		// id is the identifier asked about; empty means portrait.
		id string
		// want returns the library identifiers OwningLibraries must name.
		want func(films, shows library.Library) []string
	}{
		{
			name: "a series' portrait poster belongs to the series' root",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				seedSeriesPostered(t, db, shows.ID, "Dark", new(portrait))
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			// season has no library_id, so the arm has to reach the root through
			// the series.
			name: "a season's portrait poster belongs to its series' root",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeasonPostered(t, db, dark.ID, 1, new(portrait))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			name: "a season whose every episode is tombstoned still owns its portrait poster",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeasonPostered(t, db, dark.ID, 1, new(portrait))
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
				tombstone(t, db, gone.MediaFileID)
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			name: "a poster id no row carries names no root, though a series and a season carry another",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesPostered(t, db, shows.ID, "Dark", new(portrait))
				seedSeasonPostered(t, db, dark.ID, 1, new(portrait))
			},
			id:   "im_tttttttttttttttttttttttttt",
			want: func(_, _ library.Library) []string { return nil },
		},
		{
			// The film carries no frame, so only a movie poster_id arm can name
			// its root (#109).
			name: "a film's portrait poster belongs to the film's root",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				seedMoviePostered(t, db, films.ID, "Casablanca", new(portrait))
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
		{
			// As for a film's frame: the row is still there until the reap, and
			// its root still decides whether the portrait may be served.
			name: "a film whose file is tombstoned still owns its portrait poster",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				gone := seedMoviePostered(t, db, films.ID, "Casablanca", new(portrait))
				tombstone(t, db, gone.MediaFileID)
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error OwningLibraries returns and the exact,
			// sorted set of library identifiers it names.
			t.Parallel()

			db := openIndex(t)
			films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			tc.seed(t, db, films, shows)
			id := tc.id
			if id == "" {
				id = portrait
			}

			got, err := db.Images().OwningLibraries(t.Context(), id)
			if err != nil {
				t.Fatalf("OwningLibraries(%q) = %v, want the roots of its carriers", id, err)
			}
			got = slices.Sorted(slices.Values(got))
			want := slices.Sorted(slices.Values(tc.want(films, shows)))
			if !slices.Equal(got, want) {
				t.Errorf("OwningLibraries(%q) = %v, want %v — getImage refuses an image none of whose owners "+
					"is configured, so an unowned portrait is served for any root, and a dropped root's "+
					"portrait with it", id, got, want)
			}
		})
	}
}

// TestImageOwningLibraries checks which roots OwningLibraries says a cached
// frame belongs to (#639), and what it reports when the index cannot answer.
// See the file header's scenarios 5 and 6.
//
// getImage asks this before it opens a frame, and refuses one every owner of
// which is a root the boot was not configured with. So a missing owner is a
// frame served for a library the household took away, and an extra one is a
// visible title's picture answered with 404 — every arm and the tombstone row
// below guard one of those two directions.
func TestImageOwningLibraries(t *testing.T) {
	t.Parallel()

	// frame is the identifier every row asks about, spelled at the width
	// library.ImageID produces.
	const frame = "im_gggggggggggggggggggggggggg"

	cases := []struct {
		// name is the claim the row makes.
		name string
		// seed stages the index under a fresh film root and a fresh series root.
		seed func(t *testing.T, db *storage.DB, films, shows library.Library)
		// id is the identifier asked about; empty means frame.
		id string
		// want returns the library identifiers OwningLibraries must name, in any
		// order.
		want func(films, shows library.Library) []string
	}{
		{
			name: "a film's frame belongs to the film's root",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				seedMovieImaged(t, db, films.ID, "Casablanca", new(frame))
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
		{
			name: "a series' frame belongs to the series' root",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				seedSeriesImaged(t, db, shows.ID, "Dark", new(frame))
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			// The series carries no picture here, so only the episode arm can
			// name the root — and episode has no library_id of its own.
			name: "an episode's frame belongs to its series' root",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeason(t, db, dark.ID, 1)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(frame))
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			// Unlike ReferencedIDs: a tombstoned title is still a row, and its
			// root still decides whether the frame may be served until the reap.
			name: "a film whose file is tombstoned still owns its frame",
			seed: func(t *testing.T, db *storage.DB, films, _ library.Library) {
				gone := seedMovieImaged(t, db, films.ID, "Casablanca", new(frame))
				tombstone(t, db, gone.MediaFileID)
			},
			want: func(films, _ library.Library) []string { return []string{films.ID} },
		},
		{
			name: "a frame carried by a series and its own episode names the root once",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", new(frame))
				season := seedSeason(t, db, dark.ID, 1)
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", new(frame))
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			name: "a frame carried under two roots names both",
			seed: func(t *testing.T, db *storage.DB, films, shows library.Library) {
				seedMovieImaged(t, db, films.ID, "Metropolis", new(frame))
				seedSeriesImaged(t, db, shows.ID, "Dark", new(frame))
			},
			want: func(films, shows library.Library) []string { return []string{films.ID, shows.ID} },
		},
		{
			// Other titles carry other frames, so an implementation ignoring
			// the identifier would name roots here.
			name: "an identifier no row carries names no root",
			seed: func(t *testing.T, db *storage.DB, films, shows library.Library) {
				seedMovieImaged(t, db, films.ID, "Metropolis", new(frame))
				seedSeriesImaged(t, db, shows.ID, "Dark", new(frame))
			},
			id:   "im_hhhhhhhhhhhhhhhhhhhhhhhhhh",
			want: func(_, _ library.Library) []string { return nil },
		},
		{
			// The series and the season's episodes carry nothing, so only a
			// season arm can name the root — and season has no library_id of its
			// own, so the arm has to reach it through the series (#75).
			name: "a season's cover belongs to its series' root",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeasonImaged(t, db, dark.ID, 1, new(frame))
				seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			// As for the film above: the season row is still there, and its
			// root still decides whether the cover may be served until the reap.
			name: "a season whose every episode is tombstoned still owns its cover",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				season := seedSeasonImaged(t, db, dark.ID, 1, new(frame))
				gone := seedEpisodeImaged(t, db, shows.ID, dark.ID, season.ID, 1, 1, "Geheimnisse", nil)
				tombstone(t, db, gone.MediaFileID)
			},
			want: func(_, shows library.Library) []string { return []string{shows.ID} },
		},
		{
			// A season carries a cover, so an arm ignoring the identifier would
			// name its root here.
			name: "an identifier no season carries names no root, though a season carries another",
			seed: func(t *testing.T, db *storage.DB, _, shows library.Library) {
				dark := seedSeriesImaged(t, db, shows.ID, "Dark", nil)
				seedSeasonImaged(t, db, dark.ID, 1, new(frame))
			},
			id:   "im_hhhhhhhhhhhhhhhhhhhhhhhhhh",
			want: func(_, _ library.Library) []string { return nil },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error OwningLibraries returns and the
			// exact, sorted set of library identifiers it names.
			t.Parallel()

			db := openIndex(t)
			films := seedRoot(t, db, "Filme", "/media/filme", library.TypeMovie)
			shows := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
			tc.seed(t, db, films, shows)
			id := tc.id
			if id == "" {
				id = frame
			}

			got, err := db.Images().OwningLibraries(t.Context(), id)
			if err != nil {
				t.Fatalf("OwningLibraries(%q) = %v, want the roots of its carriers", id, err)
			}
			got = slices.Sorted(slices.Values(got))
			want := slices.Sorted(slices.Values(tc.want(films, shows)))
			// slices.Equal treats nil and empty alike, which is the contract for
			// an identifier no row carries.
			if !slices.Equal(got, want) {
				t.Errorf("OwningLibraries(%q) = %v, want %v — getImage refuses a frame none of whose "+
					"owners is configured, so a missing owner hides a visible title's picture and an "+
					"extra one serves a dropped root's", id, got, want)
			}
		})
	}

	t.Run("a closed index reports the pool rather than an unowned frame", func(t *testing.T) {
		// Attributes checked: the error, its message naming the lookup step
		// and the closed pool, and the roots returned alongside it.
		t.Parallel()

		// getImage serves a frame no row carries, so a failed lookup that came
		// back as nil, nil would serve a dropped root's frame — the error is
		// the whole of what keeps this from failing open.
		owners, err := closedIndex(t).Images().OwningLibraries(t.Context(), frame)

		if err == nil {
			t.Fatalf("OwningLibraries() against a closed index = nil, want an error: no owners "+
				"reads as a frame no root holds, which getImage serves; it returned %v", owners)
		}
		if want := "reading the libraries a thumbnail belongs to"; !strings.Contains(err.Error(), want) {
			t.Errorf("OwningLibraries() = %v, want the message to carry %q", err, want)
		}
		if want := "closed"; !strings.Contains(err.Error(), want) {
			t.Errorf("OwningLibraries() = %v, want the message to say the pool was %q", err, want)
		}
		if owners != nil {
			t.Errorf("OwningLibraries() returned %v alongside %v, want no roots", owners, err)
		}
	})
}
