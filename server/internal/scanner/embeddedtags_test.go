// Tests for the precedence a scan gives the metadata a file carries about
// itself: an embedded tag first, then the .nfo sidecar beside the file, then
// whatever the path says (issue #599).
//
// Every scenario runs a real scan over a real tree, with the fake ffprobe
// printing a format.tags block for the files the scenario tags, and reads the
// result back through the repositories: the claim is about the tag riding the
// probe into media_file and from there onto the title row.
//
// Scenarios:
//  1. a film's ©nam outranks its filename — checks: Movie.Title
//  2. a film's ©day outranks the year in its filename, and a filename year
//     still stands when the file carries none — checks: Movie.Year
//  3. a film whose name yields no title is indexed from its ©nam, and one
//     without a tag is still reported — checks: Movie.Title and Movie.Year
//     of the rescued file, and the unmatched report's paths
//  4. a ©nam that renders as nothing is no title — checks: Movie.Title
//     falls back to the filename's
//  5. an embedded description outranks the .nfo for films and episodes, and
//     the .nfo still fills a file that carries none — checks:
//     Movie.Description and Episode.Description
//  6. a series and a season keep the description of their own .nfo whatever
//     their episodes carry — checks: Series.Description, Season.Description
//  7. a series takes the show name most of its episodes carry, the first in
//     path order on a tie, and its folder's title when none carries one —
//     checks: Series.Title and Series.FolderName
//  8. an episode's ©nam, tvsn and tves outrank the title and numbers its path
//     gives — checks: Episode.Title, .SeasonNumber and .EpisodeNumber, and
//     the FolderName of the season only its tag names
//  9. an untagged library indexes exactly as its paths say — checks:
//     Movie.Title and .Year, Series.Title, Season.Number and .FolderName,
//     Episode numbers and titles
//  10. a rescan of an untouched tagged library rewrites no title, an episode
//     placed by its tags, a series keyed by show in a movie root and titles
//     carrying genre tags included — checks: Movie, Series, Season and
//     Episode .UpdatedAt across two scans
//
// Out of scope:
//   - What the probe decodes from format.tags — internal/media's tag tests.
//   - Season and episode numbers from tags inside internal/naming —
//     internal/naming's embedded_test.go.
package scanner_test

import (
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// tagged is the probe document for an ordinary playable MP4 whose format
// block carries tags, a JSON object keyed the way ffprobe prints them.
func tagged(tags string) string {
	return probeJSON(taggedMP4Format(tags), h264Stream, aacStream)
}

// scanCompleted runs one scan and fails the test unless it completed.
func scanCompleted(t *testing.T, s *scanner.Scanner) {
	t.Helper()

	status := runScan(t, s, scanner.Request{})
	if status.State != scanner.StateCompleted {
		t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
	}
}

// onlyMovie returns the one film a movie root holds, failing the test when it
// holds any other number.
func onlyMovie(t *testing.T, db *storage.DB, libraryID string) library.Movie {
	t.Helper()

	films := moviesUnder(t, db, libraryID)
	if len(films) != 1 {
		t.Fatalf("the movie root holds %d films, want 1", len(films))
	}
	return films[0]
}

// TestEmbeddedTagsOnMovies covers scenarios 1 to 4. See the file header.
func TestEmbeddedTagsOnMovies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		file      string
		tags      string
		wantTitle string
		wantYear  *int
	}{
		{
			name:      "the title tag outranks the filename",
			file:      "casablanca_final_v2.mp4",
			tags:      `{"title":"Casablanca"}`,
			wantTitle: "Casablanca",
		},
		{
			name:      "the date tag outranks the year in the filename",
			file:      "Casablanca (1943).mp4",
			tags:      `{"date":"1942-11-26T00:00:00Z"}`,
			wantTitle: "Casablanca",
			wantYear:  new(1942),
		},
		{
			name:      "the filename year stands when the file carries none",
			file:      "Casablanca (1942).mp4",
			tags:      `{"title":"Casablanca"}`,
			wantTitle: "Casablanca",
			wantYear:  new(1942),
		},
		{
			name: "a title tag that renders as nothing is no title",
			file: "Casablanca.mp4",
			// U+3164 HANGUL FILLER alone, a letter that draws nothing (#342).
			tags:      `{"title":"ㅤ"}`,
			wantTitle: "Casablanca",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openIndex(t)
			fake := newFFprobe(t)
			films := writeTree(t, tt.file)
			roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
			fake.printsDocumentFor(t, tt.file, tagged(tt.tags))

			scanCompleted(t, newScanner(t, db, fake))

			film := onlyMovie(t, db, roots[0].ID)
			if film.Title != tt.wantTitle {
				t.Errorf("Movie.Title = %q, want %q", film.Title, tt.wantTitle)
			}
			if !equal(film.Year, tt.wantYear) {
				t.Errorf("Movie.Year = %s, want %s", show(film.Year), show(tt.wantYear))
			}
		})
	}

	t.Run("a film whose name yields no title is indexed from its title tag", func(t *testing.T) {
		// Attributes checked: Movie.Title and Movie.Year of the rescued file, and
		// the unmatched report naming only the untagged one.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "---.mp4", "___.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		fake.printsDocumentFor(t, "---.mp4", tagged(`{"title":"Metropolis","date":"1927"}`))

		scanCompleted(t, newScanner(t, db, fake))

		film := onlyMovie(t, db, roots[0].ID)
		if film.Title != "Metropolis" || !equal(film.Year, new(1927)) {
			t.Errorf("Movie = {Title: %q, Year: %s}, want {Metropolis, 1927} — the file says what it is "+
				"even when its name does not", film.Title, show(film.Year))
		}
		paths := reportPaths(unmatchedFor(t, db, roots[0].ID))
		if len(paths) != 1 || paths[0] != "___.mp4" {
			t.Errorf("the unmatched report names %v, want only [___.mp4] — a file with no title tag "+
				"and no title in its name is still reported", paths)
		}
	})
}

// TestEmbeddedDescriptions covers scenarios 5 and 6. See the file header.
func TestEmbeddedDescriptions(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)

	films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
	writeUnder(t, films, "Casablanca.nfo", nfo("movie", "Aus dem Sidecar."))
	writeUnder(t, films, "Metropolis.nfo", nfo("movie", "Nur im Sidecar."))
	fake.printsDocumentFor(t, "Casablanca.mp4", tagged(`{"synopsis":"Aus der Datei."}`))

	series := writeTree(t, "Dark/Season 01/01 - Geheimnisse.mp4", "Dark/Season 01/02 - Lügen.mp4")
	writeUnder(t, series, "Dark/tvshow.nfo", nfo("tvshow", "Die Serie."))
	writeUnder(t, series, "Dark/Season 01/season.nfo", nfo("season", "Die Staffel."))
	writeUnder(t, series, "Dark/Season 01/01 - Geheimnisse.nfo", nfo("episodedetails", "Folge aus dem Sidecar."))
	writeUnder(t, series, "Dark/Season 01/02 - Lügen.nfo", nfo("episodedetails", "Zweite aus dem Sidecar."))
	fake.printsDocumentFor(t, "01 - Geheimnisse.mp4", tagged(`{"description":"Folge aus der Datei."}`))

	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)
	scanCompleted(t, newScanner(t, db, fake))

	t.Run("an embedded description outranks the sidecar", func(t *testing.T) {
		// Attributes checked: Movie.Description and Episode.Description for a
		// tagged file with a sidecar, and for an untagged one with a sidecar.
		t.Parallel()

		want := map[string]*string{
			"Casablanca": new("Aus der Datei."),
			"Metropolis": new("Nur im Sidecar."),
		}
		for _, film := range moviesUnder(t, db, roots[0].ID) {
			if !equal(film.Description, want[film.Title]) {
				t.Errorf("Movie{%s}.Description = %s, want %s", film.Title,
					show(film.Description), show(want[film.Title]))
			}
		}

		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 2 {
			t.Fatalf("Dark holds %d episodes, want 2", len(episodes))
		}
		if !equal(episodes[0].Description, new("Folge aus der Datei.")) {
			t.Errorf("Episode{1}.Description = %s, want the file's own description", show(episodes[0].Description))
		}
		if !equal(episodes[1].Description, new("Zweite aus dem Sidecar.")) {
			t.Errorf("Episode{2}.Description = %s, want its sidecar's plot", show(episodes[1].Description))
		}
	})

	t.Run("a series and a season keep their own sidecar's description", func(t *testing.T) {
		// Attributes checked: Series.Description and Season.Description.
		t.Parallel()

		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		if !equal(dark.Description, new("Die Serie.")) {
			t.Errorf("Series.Description = %s, want the plot of tvshow.nfo", show(dark.Description))
		}
		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 1 || !equal(seasons[0].Description, new("Die Staffel.")) {
			t.Errorf("seasons = %+v, want one carrying the plot of season.nfo", seasons)
		}
	})
}

// TestEmbeddedShowName covers scenario 7. See the file header.
func TestEmbeddedShowName(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	series := writeTree(t,
		"DW/Season 01/01 - Rose.mp4",
		"DW/Season 01/02 - The End of the World.mp4",
		"DW/Season 01/03 - The Unquiet Dead.mp4",
		"Tie/Season 01/01 - Erste.mp4",
		"Tie/Season 01/02 - Zweite.mp4",
		"Ohne Tag (2017)/Season 01/01 - Geheimnisse.mp4",
	)
	fake.printsDocumentFor(t, "01 - Rose.mp4", tagged(`{"show":"Dr Who"}`))
	fake.printsDocumentFor(t, "02 - The End of the World.mp4", tagged(`{"show":"Doctor Who"}`))
	fake.printsDocumentFor(t, "03 - The Unquiet Dead.mp4", tagged(`{"show":"Doctor Who"}`))
	fake.printsDocumentFor(t, "01 - Erste.mp4", tagged(`{"show":"Alpha"}`))
	fake.printsDocumentFor(t, "02 - Zweite.mp4", tagged(`{"show":"Beta"}`))
	roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

	scanCompleted(t, newScanner(t, db, fake))

	tests := []struct {
		name      string
		folder    string
		wantTitle string
	}{
		{name: "the show most episodes carry wins", folder: "DW", wantTitle: "Doctor Who"},
		{name: "a tie goes to the first episode in path order", folder: "Tie", wantTitle: "Alpha"},
		{name: "no show tag keeps the folder's title", folder: "Ohne Tag (2017)", wantTitle: "Ohne Tag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: Series.Title, and Series.FolderName staying the
			// key the series was found under.
			t.Parallel()

			got := seriesNamed(t, db, roots[0].ID, tt.folder)
			if got.Title != tt.wantTitle {
				t.Errorf("Series{%s}.Title = %q, want %q", tt.folder, got.Title, tt.wantTitle)
			}
		})
	}
}

// TestEmbeddedEpisodeFields covers scenario 8. See the file header.
func TestEmbeddedEpisodeFields(t *testing.T) {
	// Attributes checked: Episode.Title, SeasonNumber and EpisodeNumber, and the
	// season's FolderName.
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	series := writeTree(t, "Dark/Season 01/05 - Pilot.mp4")
	fake.printsDocumentFor(t, "05 - Pilot.mp4",
		tagged(`{"title":"Geheimnisse","season_number":"2","episode_sort":"3"}`))
	roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

	scanCompleted(t, newScanner(t, db, fake))

	dark := seriesNamed(t, db, roots[0].ID, "Dark")
	episodes := episodesOf(t, db, dark.ID)
	if len(episodes) != 1 {
		t.Fatalf("Dark holds %d episodes, want 1; unmatched = %v", len(episodes),
			unmatchedPairs(unmatchedFor(t, db, roots[0].ID)))
	}
	if got := episodes[0]; got.Title != "Geheimnisse" || got.SeasonNumber != 2 || got.EpisodeNumber != 3 {
		t.Errorf("episode = S%dE%d %q, want S2E3 Geheimnisse — the file's tags outrank its path",
			got.SeasonNumber, got.EpisodeNumber, got.Title)
	}
	if seasons := seasonsOf(t, db, dark.ID); len(seasons) != 1 || seasons[0].FolderName != "" {
		t.Errorf("seasons = %+v, want one season with no folder name", seasons)
	}
}

// TestUntaggedLibraryIndexesFromPaths covers scenario 9. See the file header.
func TestUntaggedLibraryIndexesFromPaths(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "Der dritte Mann (1949).mp4")
	series := writeTree(t, "Dark (2017)/Staffel 02/01 - Anfänge.mp4", "Dark (2017)/Staffel 02/02 - Dunkle Materie.mp4")
	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)

	scanCompleted(t, newScanner(t, db, fake))

	film := onlyMovie(t, db, roots[0].ID)
	if film.Title != "Der dritte Mann" || !equal(film.Year, new(1949)) {
		t.Errorf("Movie = {%q, %s}, want {Der dritte Mann, 1949}", film.Title, show(film.Year))
	}
	dark := seriesNamed(t, db, roots[1].ID, "Dark (2017)")
	if dark.Title != "Dark" || !equal(dark.Year, new(2017)) {
		t.Errorf("Series = {%q, %s}, want {Dark, 2017}", dark.Title, show(dark.Year))
	}
	seasons := seasonsOf(t, db, dark.ID)
	if len(seasons) != 1 || seasons[0].Number != 2 || seasons[0].FolderName != "Staffel 02" {
		t.Fatalf("seasons = %+v, want season 2 in Staffel 02", seasons)
	}
	episodes := episodesOf(t, db, dark.ID)
	want := []struct {
		number int
		title  string
	}{{1, "Anfänge"}, {2, "Dunkle Materie"}}
	if len(episodes) != len(want) {
		t.Fatalf("Dark holds %d episodes, want %d", len(episodes), len(want))
	}
	for i, w := range want {
		if episodes[i].SeasonNumber != 2 || episodes[i].EpisodeNumber != w.number || episodes[i].Title != w.title {
			t.Errorf("episode %d = S%dE%d %q, want S2E%d %q", i, episodes[i].SeasonNumber,
				episodes[i].EpisodeNumber, episodes[i].Title, w.number, w.title)
		}
	}
}

// TestTaggedRescanRewritesNothing covers scenario 10. See the file header.
func TestTaggedRescanRewritesNothing(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "casablanca_final.mp4", "Lose Folge.mp4")
	fake.printsDocumentFor(t, "casablanca_final.mp4",
		tagged(`{"title":"Casablanca","date":"1942","synopsis":"Rick's café.","genre":"Drama; Romanze"}`))
	// A TV Show in a movie root becomes a series keyed by its show (#601).
	fake.printsDocumentFor(t, "Lose Folge.mp4",
		tagged(`{"media_type":"10","show":"Lose","season_number":"1","episode_sort":"1"}`))
	// Extras is no season folder, so only its tags place dalek.mp4 at all.
	series := writeTree(t, "DW/Season 01/01 - Rose.mp4", "DW/Extras/dalek.mp4")
	fake.printsDocumentFor(t, "01 - Rose.mp4",
		tagged(`{"show":"Doctor Who","description":"Rose trifft den Doktor.","genre":"Science Fiction"}`))
	fake.printsDocumentFor(t, "dalek.mp4",
		tagged(`{"title":"Dalek","season_number":"1","episode_sort":"6"}`))
	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)
	s := newScanner(t, db, fake)

	scanCompleted(t, s)
	filmBefore := onlyMovie(t, db, roots[0].ID)
	showBefore := seriesNamed(t, db, roots[1].ID, "DW")
	seasonsBefore := seasonsOf(t, db, showBefore.ID)
	episodesBefore := episodesOf(t, db, showBefore.ID)
	looseBefore := seriesNamed(t, db, roots[0].ID, "/Lose")
	looseEpisodesBefore := episodesOf(t, db, looseBefore.ID)
	if filmBefore.Title != "Casablanca" || showBefore.Title != "Doctor Who" || len(episodesBefore) != 2 {
		t.Fatalf("the first scan indexed {%q, %q} with %d episodes, want the tagged titles "+
			"{Casablanca, Doctor Who} with two", filmBefore.Title, showBefore.Title, len(episodesBefore))
	}
	if len(filmBefore.Genres) != 2 || len(showBefore.Genres) != 1 {
		t.Fatalf("the first scan stored genres %q and %q, want the tagged ones; the rescan below "+
			"would prove nothing about them", filmBefore.Genres, showBefore.Genres)
	}

	// Stored to the second — see TestScan's own rescan scenario.
	time.Sleep(1100 * time.Millisecond)
	scanCompleted(t, s)

	if after := onlyMovie(t, db, roots[0].ID); !after.UpdatedAt.Equal(filmBefore.UpdatedAt) {
		t.Errorf("Movie.UpdatedAt moved from %v to %v across a no-op rescan", filmBefore.UpdatedAt, after.UpdatedAt)
	}
	if after := seriesNamed(t, db, roots[1].ID, "DW"); !after.UpdatedAt.Equal(showBefore.UpdatedAt) {
		t.Errorf("Series.UpdatedAt moved from %v to %v across a no-op rescan", showBefore.UpdatedAt, after.UpdatedAt)
	}
	for i, after := range seasonsOf(t, db, showBefore.ID) {
		if !after.UpdatedAt.Equal(seasonsBefore[i].UpdatedAt) {
			t.Errorf("Season{%d}.UpdatedAt moved across a no-op rescan", after.Number)
		}
	}
	for i, after := range episodesOf(t, db, showBefore.ID) {
		if !after.UpdatedAt.Equal(episodesBefore[i].UpdatedAt) {
			t.Errorf("Episode{%s}.UpdatedAt moved across a no-op rescan", after.Title)
		}
	}
	if after := seriesNamed(t, db, roots[0].ID, "/Lose"); !after.UpdatedAt.Equal(looseBefore.UpdatedAt) {
		t.Errorf("Series{/Lose}.UpdatedAt moved from %v to %v across a no-op rescan", looseBefore.UpdatedAt, after.UpdatedAt)
	}
	if after := episodesOf(t, db, looseBefore.ID); len(after) != 1 || !after[0].UpdatedAt.Equal(looseEpisodesBefore[0].UpdatedAt) {
		t.Errorf("the /Lose episode was rewritten across a no-op rescan: %+v", after)
	}
}
