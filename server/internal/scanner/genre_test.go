// Tests for the genres a scan gives its titles (#600): a film's and an
// episode's from the file's own ©gen tag first and from the <genre> elements
// of its .nfo sidecar otherwise, and a series' rolled up from its episodes —
// or, when none of them carries any, its folder's tvshow.nfo's (#619).
//
// Every scenario runs a real scan over a real tree with the fake ffprobe and
// reads the result back through the repositories, as embeddedtags_test.go's
// scenarios do, for the same reason.
//
// Scenarios:
//  1. a genre tag outranks the sidecar's genres, the sidecar fills a file that
//     carries none, and a file with neither has none — checks: Movie.Genres
//     and Episode.Genres, each tag and element split on its separators
//  2. a series' genres are its episodes' rolled up, and its tvshow.nfo's add
//     nothing when they say anything — checks: Series.Genres in the order the
//     rollup gives
//  3. a series whose episodes carry no genre takes its tvshow.nfo's, even from
//     one with no plot, and a season.nfo's are never read — checks:
//     Series.Genres split in written order, Series.Description nil for the
//     plot-less tvshow.nfo, and nil genres for the season.nfo-only series
//  4. a rescan of an untouched library rewrites no title, genres from tags and
//     sidecars alike — checks: Movie, Series and Episode .UpdatedAt across two
//     scans, a tvshow.nfo-genred series among them
//  5. a sidecar whose genres change rewrites its title once, and one that goes
//     clears them — checks: Movie.Genres and .UpdatedAt across three scans,
//     and an untouched neighbour's UpdatedAt
//  6. a tvshow.nfo whose genres change rewrites its series once, and one that
//     drops them or goes clears them — checks: Series.Genres, .UpdatedAt and
//     .Description
//  7. a sidecar that cannot be read keeps the stored genres, a film's and a
//     series' tvshow.nfo's alike — checks: Movie.Genres, Series.Genres and
//     their .UpdatedAt after the sidecar is made unreadable
//
// Out of scope:
//   - Reading <genre> inside one sidecar — internal/media's sidecar tests.
//   - The splitting and rollup rules in detail — internal/naming's and
//     internal/library's genre tests.
package scanner_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// nfoGenres is nfo with a <genre> element per genre after the plot, the
// order Kodi's own scrapers write them in.
func nfoGenres(root, plot string, genres ...string) []byte {
	var elements strings.Builder
	for _, genre := range genres {
		elements.WriteString("  <genre>" + genre + "</genre>\n")
	}
	return []byte("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<" + root +
		">\n  <title>irrelevant</title>\n  <plot>" + plot + "</plot>\n" + elements.String() +
		"</" + root + ">\n")
}

// assertGenres fails the test when got is not want, nil and an empty list told
// apart.
func assertGenres(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) || (want == nil) != (got == nil) {
		t.Errorf("%s.Genres = %#v, want %#v", what, got, want)
	}
}

// movieTitled returns the film of that title under a root, failing the test
// when there is none.
func movieTitled(t *testing.T, films []library.Movie, title string) library.Movie {
	t.Helper()
	for _, film := range films {
		if film.Title == title {
			return film
		}
	}
	t.Fatalf("the index holds no film titled %q", title)
	return library.Movie{}
}

// TestGenres covers scenarios 1 to 3. See the file header.
func TestGenres(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)

	films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4", "Brazil.mp4")
	writeUnder(t, films, "Casablanca.nfo", nfoGenres("movie", "Rick.", "Krimi"))
	writeUnder(t, films, "Metropolis.nfo", nfoGenres("movie", "Maria.", "Science Fiction / Stummfilm", "Drama"))
	fake.printsDocumentFor(t, "Casablanca.mp4", tagged(`{"genre":"Drama; Romanze"}`))

	series := writeTree(t,
		"Dark/Season 01/01 - Geheimnisse.mp4",
		"Dark/Season 01/02 - Lügen.mp4",
		"Dark/Season 01/03 - Gestern und heute.mp4",
		"Tatort/Season 01/01 - Taxi nach Leipzig.mp4",
		"Polizeiruf 110/Season 01/01 - Der Fall Lisa.mp4",
		"Derrick/Season 01/01 - Waldweg.mp4",
	)
	writeUnder(t, series, "Dark/tvshow.nfo", nfoGenres("tvshow", "Winden.", "Aus dem Ordner"))
	writeUnder(t, series, "Dark/Season 01/02 - Lügen.nfo", nfoGenres("episodedetails", "Lügen.", "mystery"))
	fake.printsDocumentFor(t, "01 - Geheimnisse.mp4", tagged(`{"genre":"Mystery, Drama"}`))
	fake.printsDocumentFor(t, "03 - Gestern und heute.mp4", tagged(`{"genre":"Thriller"}`))
	// Tatort's episodes name no genre, so its tvshow.nfo is what speaks for it;
	// Polizeiruf's only genres are in a season.nfo, which a season has no use for.
	writeUnder(t, series, "Tatort/tvshow.nfo", nfoGenres("tvshow", "Kommissare.", "Krimi", "Drama; Thriller"))
	// Derrick's tvshow.nfo names a genre and no plot: a read with no
	// description, whose genres must still count.
	writeUnder(t, series, "Derrick/tvshow.nfo", nfoGenres("tvshow", "", "Krimi"))
	writeUnder(t, series, "Polizeiruf 110/Season 01/season.nfo", nfoGenres("season", "Staffel.", "Krimi"))

	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)
	scanCompleted(t, newScanner(t, db, fake))

	t.Run("a genre tag outranks the sidecar, which fills in for a file without one", func(t *testing.T) {
		// Attributes checked: Movie.Genres and Episode.Genres.
		t.Parallel()

		movies := moviesUnder(t, db, roots[0].ID)
		assertGenres(t, "Movie{Casablanca}", movieTitled(t, movies, "Casablanca").Genres, []string{"Drama", "Romanze"})
		assertGenres(t, "Movie{Metropolis}", movieTitled(t, movies, "Metropolis").Genres,
			[]string{"Science Fiction", "Stummfilm", "Drama"})
		assertGenres(t, "Movie{Brazil}", movieTitled(t, movies, "Brazil").Genres, nil)

		episodes := episodesOf(t, db, seriesNamed(t, db, roots[1].ID, "Dark").ID)
		if len(episodes) != 3 {
			t.Fatalf("Dark holds %d episodes, want 3", len(episodes))
		}
		assertGenres(t, "Episode{1}", episodes[0].Genres, []string{"Mystery", "Drama"})
		assertGenres(t, "Episode{2}", episodes[1].Genres, []string{"mystery"})
		assertGenres(t, "Episode{3}", episodes[2].Genres, []string{"Thriller"})
	})

	t.Run("a series' episodes' genres win outright over its tvshow.nfo's, never merged", func(t *testing.T) {
		// Attributes checked: Series.Genres.
		t.Parallel()

		// Mystery on two episodes, spelled as the first spells it; Drama and
		// Thriller on one each, alphabetically. Dark's tvshow.nfo is read, but
		// its episodes say something, so it adds nothing.
		assertGenres(t, "Series{Dark}", seriesNamed(t, db, roots[1].ID, "Dark").Genres,
			[]string{"Mystery", "Drama", "Thriller"})
	})

	t.Run("a series whose episodes carry no genre takes its tvshow.nfo's", func(t *testing.T) {
		// Attributes checked: Series.Genres, split on its separators in the
		// order written, and the episode's own Genres.
		t.Parallel()

		tatort := seriesNamed(t, db, roots[1].ID, "Tatort")
		assertGenres(t, "Series{Tatort}", tatort.Genres, []string{"Krimi", "Drama", "Thriller"})
		for _, episode := range episodesOf(t, db, tatort.ID) {
			assertGenres(t, "Episode{"+episode.Title+"}", episode.Genres, nil)
		}

		derrick := seriesNamed(t, db, roots[1].ID, "Derrick")
		assertGenres(t, "Series{Derrick} from a tvshow.nfo with no plot", derrick.Genres, []string{"Krimi"})
		if derrick.Description != nil {
			t.Errorf("Series{Derrick}.Description = %q, want nil for a tvshow.nfo with no plot", *derrick.Description)
		}
	})

	t.Run("a season.nfo's genres are still not read", func(t *testing.T) {
		// Attributes checked: Series.Genres.
		t.Parallel()

		assertGenres(t, "Series{Polizeiruf 110}", seriesNamed(t, db, roots[1].ID, "Polizeiruf 110").Genres, nil)
	})
}

// TestGenreRescans covers scenarios 4 to 6. See the file header.
func TestGenreRescans(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
	writeUnder(t, films, "Metropolis.nfo", nfoGenres("movie", "Maria.", "Science Fiction"))
	fake.printsDocumentFor(t, "Casablanca.mp4", tagged(`{"genre":"Drama; Romanze"}`))
	series := writeTree(t, "Dark/Season 01/01 - Geheimnisse.mp4", "Dark/Season 01/02 - Lügen.mp4")
	writeUnder(t, series, "Dark/Season 01/02 - Lügen.nfo", nfoGenres("episodedetails", "Lügen.", "Mystery"))
	fake.printsDocumentFor(t, "01 - Geheimnisse.mp4", tagged(`{"genre":"Drama"}`))
	writeMedia(t, series, "Tatort/Season 01/01 - Taxi nach Leipzig.mp4", defaultFiller)
	writeUnder(t, series, "Tatort/tvshow.nfo", nfoGenres("tvshow", "Kommissare.", "Krimi"))
	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)
	s := newScanner(t, db, fake)

	scanCompleted(t, s)
	moviesBefore := moviesUnder(t, db, roots[0].ID)
	darkBefore := seriesNamed(t, db, roots[1].ID, "Dark")
	episodesBefore := episodesOf(t, db, darkBefore.ID)
	assertGenres(t, "Series{Dark} after the first scan", darkBefore.Genres, []string{"Drama", "Mystery"})
	tatortBefore := seriesNamed(t, db, roots[1].ID, "Tatort")
	assertGenres(t, "Series{Tatort} after the first scan", tatortBefore.Genres, []string{"Krimi"})

	// Stored to the second — see TestScan's own rescan scenario.
	time.Sleep(1100 * time.Millisecond)
	scanCompleted(t, s)

	t.Run("a rescan of an untouched library rewrites no title", func(t *testing.T) {
		// Attributes checked: Movie, Series and Episode .UpdatedAt.
		for _, before := range moviesBefore {
			after := movieTitled(t, moviesUnder(t, db, roots[0].ID), before.Title)
			if !after.UpdatedAt.Equal(before.UpdatedAt) {
				t.Errorf("Movie{%s}.UpdatedAt moved across a no-op rescan", before.Title)
			}
		}
		if after := seriesNamed(t, db, roots[1].ID, "Dark"); !after.UpdatedAt.Equal(darkBefore.UpdatedAt) {
			t.Errorf("Series.UpdatedAt moved across a no-op rescan")
		}
		if after := seriesNamed(t, db, roots[1].ID, "Tatort"); !after.UpdatedAt.Equal(tatortBefore.UpdatedAt) {
			t.Errorf("Series{Tatort}.UpdatedAt moved across a no-op rescan of its tvshow.nfo genres")
		}
		for i, after := range episodesOf(t, db, darkBefore.ID) {
			if !after.UpdatedAt.Equal(episodesBefore[i].UpdatedAt) {
				t.Errorf("Episode{%s}.UpdatedAt moved across a no-op rescan", after.Title)
			}
		}
	})

	t.Run("changed sidecar genres rewrite their title once, and removed ones clear", func(t *testing.T) {
		// Attributes checked: Movie.Genres and .UpdatedAt for the film whose
		// sidecar changed and then went, and the untouched film's UpdatedAt.
		writeUnder(t, films, "Metropolis.nfo", nfoGenres("movie", "Maria.", "Science Fiction", "Stummfilm"))
		time.Sleep(1100 * time.Millisecond)
		scanCompleted(t, s)

		changed := movieTitled(t, moviesUnder(t, db, roots[0].ID), "Metropolis")
		assertGenres(t, "Movie{Metropolis} after its sidecar changed", changed.Genres,
			[]string{"Science Fiction", "Stummfilm"})
		if changed.UpdatedAt.Equal(movieTitled(t, moviesBefore, "Metropolis").UpdatedAt) {
			t.Error("Movie{Metropolis}.UpdatedAt did not move when its genres changed")
		}
		untouched := movieTitled(t, moviesUnder(t, db, roots[0].ID), "Casablanca")
		if !untouched.UpdatedAt.Equal(movieTitled(t, moviesBefore, "Casablanca").UpdatedAt) {
			t.Error("Movie{Casablanca}.UpdatedAt moved though nothing about it changed")
		}

		// And a scan after that, with the new sidecar still in place, writes it
		// no second time.
		time.Sleep(1100 * time.Millisecond)
		scanCompleted(t, s)
		if again := movieTitled(t, moviesUnder(t, db, roots[0].ID), "Metropolis"); !again.UpdatedAt.Equal(changed.UpdatedAt) {
			t.Error("Movie{Metropolis}.UpdatedAt moved again on the scan after its genres changed")
		}

		removeUnder(t, films, "Metropolis.nfo")
		scanCompleted(t, s)
		assertGenres(t, "Movie{Metropolis} after its sidecar was removed",
			movieTitled(t, moviesUnder(t, db, roots[0].ID), "Metropolis").Genres, nil)
	})

	t.Run("changed tvshow.nfo genres rewrite their series once, and removed ones clear", func(t *testing.T) {
		// Attributes checked: Series.Genres and .UpdatedAt for the series whose
		// tvshow.nfo changed, lost its genres and then went.
		writeUnder(t, series, "Tatort/tvshow.nfo", nfoGenres("tvshow", "Kommissare.", "Krimi", "Drama"))
		time.Sleep(1100 * time.Millisecond)
		scanCompleted(t, s)

		changed := seriesNamed(t, db, roots[1].ID, "Tatort")
		assertGenres(t, "Series{Tatort} after its tvshow.nfo changed", changed.Genres, []string{"Krimi", "Drama"})
		if changed.UpdatedAt.Equal(tatortBefore.UpdatedAt) {
			t.Error("Series{Tatort}.UpdatedAt did not move when its tvshow.nfo genres changed")
		}

		time.Sleep(1100 * time.Millisecond)
		scanCompleted(t, s)
		if again := seriesNamed(t, db, roots[1].ID, "Tatort"); !again.UpdatedAt.Equal(changed.UpdatedAt) {
			t.Error("Series{Tatort}.UpdatedAt moved again on the scan after its genres changed")
		}

		// A tvshow.nfo that keeps its plot but drops its genres clears them, and
		// leaves the description in place.
		writeUnder(t, series, "Tatort/tvshow.nfo", nfoGenres("tvshow", "Kommissare."))
		scanCompleted(t, s)
		plotOnly := seriesNamed(t, db, roots[1].ID, "Tatort")
		assertGenres(t, "Series{Tatort} after its tvshow.nfo dropped its genres", plotOnly.Genres, nil)
		if plotOnly.Description == nil || *plotOnly.Description != "Kommissare." {
			t.Errorf("Series{Tatort}.Description = %v, want the plot kept", plotOnly.Description)
		}

		writeUnder(t, series, "Tatort/tvshow.nfo", nfoGenres("tvshow", "Kommissare.", "Krimi"))
		scanCompleted(t, s)
		removeUnder(t, series, "Tatort/tvshow.nfo")
		scanCompleted(t, s)
		assertGenres(t, "Series{Tatort} after its tvshow.nfo was removed",
			seriesNamed(t, db, roots[1].ID, "Tatort").Genres, nil)
	})
}

// TestUnreadableTvshowNfoKeepsSeriesGenres covers scenario 7 for a series'
// tvshow.nfo. See the file header.
func TestUnreadableTvshowNfoKeepsSeriesGenres(t *testing.T) {
	// Attributes checked: Status.State, Series.Genres and .UpdatedAt across the
	// two scans.
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file, so the sidecar cannot be made unreadable")
	}

	db := openIndex(t)
	fake := newFFprobe(t)
	series := writeTree(t, "Tatort/Season 01/01 - Taxi nach Leipzig.mp4")
	sidecar := writeUnder(t, series, "Tatort/tvshow.nfo", nfoGenres("tvshow", "Kommissare.", "Krimi"))
	roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
	s := newScanner(t, db, fake)

	scanCompleted(t, s)
	before := seriesNamed(t, db, roots[0].ID, "Tatort")
	assertGenres(t, "Series after the first scan", before.Genres, []string{"Krimi"})

	if err := os.Chmod(sidecar, 0); err != nil {
		t.Fatalf("making the sidecar unreadable: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	status := runScan(t, s, scanner.Request{})
	if status.State != scanner.StateCompleted {
		t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
	}

	after := seriesNamed(t, db, roots[0].ID, "Tatort")
	assertGenres(t, "Series after its tvshow.nfo became unreadable", after.Genres, before.Genres)
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Error("Series.UpdatedAt moved across a rescan whose only event was a tvshow.nfo read failing")
	}
}

// TestUnreadableSidecarKeepsGenres covers scenario 7 for a film. See the file
// header.
func TestUnreadableSidecarKeepsGenres(t *testing.T) {
	// Attributes checked: Status.State, Movie.Genres and .UpdatedAt across the
	// two scans.
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file, so the sidecar cannot be made unreadable")
	}

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "Metropolis.mp4")
	sidecar := writeUnder(t, films, "Metropolis.nfo", nfoGenres("movie", "Maria.", "Science Fiction"))
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	s := newScanner(t, db, fake)

	scanCompleted(t, s)
	before := onlyMovie(t, db, roots[0].ID)
	assertGenres(t, "Movie after the first scan", before.Genres, []string{"Science Fiction"})

	if err := os.Chmod(sidecar, 0); err != nil {
		t.Fatalf("making the sidecar unreadable: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	status := runScan(t, s, scanner.Request{})
	if status.State != scanner.StateCompleted {
		t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
	}

	after := onlyMovie(t, db, roots[0].ID)
	assertGenres(t, "Movie after the sidecar became unreadable", after.Genres, before.Genres)
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Error("Movie.UpdatedAt moved across a rescan whose only event was a sidecar read failing")
	}
}
