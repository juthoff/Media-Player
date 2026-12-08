// Tests for the description pass: what a scan reads from the Kodi-style .nfo
// sidecars beside its titles, where each one's text lands, and what a rescan
// does when a sidecar changes or goes (issue #583).
//
// Every scenario runs a real scan over a real tree with the fake ffprobe, and
// reads the result back through the repositories, because the claim is about
// the whole path: the walk collecting the sidecar, the pass keying it to a
// title, and the title pass writing — or deliberately not writing — the row.
//
// Scenarios:
//  1. each kind of sidecar lands on the title it describes — checks:
//     Movie.Description for a film's own .nfo beside it at the root and in a
//     subfolder, Series.Description from tvshow.nfo, Season.Description from
//     season.nfo, Episode.Description from the episode's own .nfo, nil on the
//     episode with none, that an orphan .nfo naming no media file writes
//     nothing and is not reported, and that no .nfo of any kind appears in
//     the unmatched report
//  2. a rescan of an untouched library rewrites no title — checks:
//     Movie, Series, Season and Episode .UpdatedAt across two scans with the
//     sidecars in place, since the pass re-reads every sidecar each scan and
//     the no-op invariant has to survive that
//  3. a changed or removed sidecar is reflected on the next scan — checks:
//     Movie.Description after the file's text changed, and nil for a film,
//     a series, a season and an episode whose sidecar was deleted — the file
//     is the source of truth, so its absence clears the text rather than
//     carrying it forward as a thumbnail would be
//  4. a sidecar with nothing usable costs its title the text and nothing
//     more — checks: the scan completes, the title is indexed with a nil
//     Description, its neighbour keeps its own, and no warning is written
//     for it — a scraper's URL-only .nfo is an ordinary state of a library
//  5. a sidecar that cannot be read keeps the stored text — checks: after
//     the sidecar is made unreadable, a rescan leaves Movie.Description and
//     UpdatedAt as they were, the scan completes, and one warning per root
//     carries how many sidecars could not be read, naming the library and
//     no path
//
// Out of scope:
//   - What ReadSidecar accepts and refuses inside one file — internal/media's
//     sidecar tests.
//   - Which files the walk collects as sidecars — walk_sidecar_internal_test.go.
package scanner_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// nfo wraps plot in the Kodi root element for one kind of title, with the
// trailing scraper URL a real file carries after it.
func nfo(root, plot string) []byte {
	return []byte("<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<" + root +
		">\n  <title>irrelevant</title>\n  <plot>" + plot + "</plot>\n</" + root +
		">\nhttps://www.themoviedb.org/\n")
}

// sidecarRoots writes the two-root library every scenario here starts from
// and returns the roots as stored: a film at the root and one in a subfolder,
// each with a sidecar, a third with none, and an orphan sidecar beside no
// film; and one series whose folder, season and first episode each have a
// sidecar while the second episode has none, with an orphan episode sidecar
// and a tvshow.nfo in a folder holding no media.
func sidecarRoots(t *testing.T, db *storage.DB) (films, series string, roots []library.Library) {
	t.Helper()

	films = writeTree(t,
		"Casablanca.mp4",
		"Klassiker/Der dritte Mann (1949).mp4",
		"Ohne Text.mp4",
	)
	writeUnder(t, films, "Casablanca.nfo", nfo("movie", "Rick betreibt eine Bar."))
	writeUnder(t, films, "Klassiker/Der dritte Mann (1949).nfo", nfo("movie", "Holly Martins kommt nach Wien."))
	writeUnder(t, films, "Verwaist.nfo", nfo("movie", "Zu dieser Datei gibt es keinen Film."))

	series = writeTree(t,
		"Dark/Season 01/01 - Geheimnisse.mp4",
		"Dark/Season 01/02 - Lügen.mp4",
	)
	writeUnder(t, series, "Dark/tvshow.nfo", nfo("tvshow", "Ein Kind verschwindet in Winden."))
	writeUnder(t, series, "Dark/Season 01/season.nfo", nfo("season", "Der erste Zyklus."))
	writeUnder(t, series, "Dark/Season 01/01 - Geheimnisse.nfo", nfo("episodedetails", "Ein Junge verschwindet im Wald."))
	writeUnder(t, series, "Dark/Season 01/99 - Nichts.nfo", nfo("episodedetails", "Zu dieser Datei gibt es keine Folge."))
	writeUnder(t, series, "Leer/tvshow.nfo", nfo("tvshow", "Zu diesem Ordner gibt es keine Folge."))

	roots = seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)
	return films, series, roots
}

// TestSidecarDescriptions covers scenarios 1 to 5. See the file header.
func TestSidecarDescriptions(t *testing.T) {
	t.Parallel()

	t.Run("each kind of sidecar lands on the title it describes", func(t *testing.T) {
		// Attributes checked: Movie, Series, Season and Episode .Description,
		// and the unmatched report's paths.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		_, _, roots := sidecarRoots(t, db)

		status := runScan(t, newScanner(t, db, fake), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		wantFilms := map[string]*string{
			"Casablanca":      new("Rick betreibt eine Bar."),
			"Der dritte Mann": new("Holly Martins kommt nach Wien."),
			"Ohne Text":       nil,
		}
		films := moviesUnder(t, db, roots[0].ID)
		if len(films) != len(wantFilms) {
			t.Fatalf("the movie root holds %d films, want %d — an orphan .nfo must never become a title",
				len(films), len(wantFilms))
		}
		for _, film := range films {
			want, known := wantFilms[film.Title]
			if !known {
				t.Errorf("the index holds a film %q no fixture named", film.Title)
				continue
			}
			if !equal(film.Description, want) {
				t.Errorf("Movie{%s}.Description = %s, want %s — the plot of the .nfo sharing the "+
					"file's base name, in whatever folder the file sits", film.Title,
					show(film.Description), show(want))
			}
		}

		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		if !equal(dark.Description, new("Ein Kind verschwindet in Winden.")) {
			t.Errorf("Series.Description = %s, want the plot of Dark/tvshow.nfo", show(dark.Description))
		}
		seasons := seasonsOf(t, db, dark.ID)
		if len(seasons) != 1 {
			t.Fatalf("Dark holds %d seasons, want 1", len(seasons))
		}
		if !equal(seasons[0].Description, new("Der erste Zyklus.")) {
			t.Errorf("Season.Description = %s, want the plot of Dark/Season 01/season.nfo",
				show(seasons[0].Description))
		}
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 2 {
			t.Fatalf("Dark holds %d episodes, want 2 — an orphan .nfo must never become a title", len(episodes))
		}
		if !equal(episodes[0].Description, new("Ein Junge verschwindet im Wald.")) {
			t.Errorf("Episode{%s}.Description = %s, want the plot of the .nfo beside it",
				episodes[0].Title, show(episodes[0].Description))
		}
		if episodes[1].Description != nil {
			t.Errorf("Episode{%s}.Description = %q, want nil for an episode with no sidecar",
				episodes[1].Title, *episodes[1].Description)
		}

		for _, root := range roots {
			for _, row := range unmatchedFor(t, db, root.ID) {
				t.Errorf("the report for %s names %q (%s), want no row — a sidecar is read for its "+
					"text, not reported as a file this server cannot play, and an orphan one is "+
					"ignored", root.Name, row.Path, row.Reason)
			}
		}
	})

	t.Run("a rescan of an untouched library rewrites no title", func(t *testing.T) {
		// Attributes checked: Movie, Series, Season and Episode .UpdatedAt across
		// two scans.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		_, _, roots := sidecarRoots(t, db)
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		filmsBefore := moviesUnder(t, db, roots[0].ID)
		darkBefore := seriesNamed(t, db, roots[1].ID, "Dark")
		seasonsBefore := seasonsOf(t, db, darkBefore.ID)
		episodesBefore := episodesOf(t, db, darkBefore.ID)

		// Stored to the second, so the clock has to move for the comparison to
		// mean anything — see TestScan's own rescan scenario.
		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		filmsAfter := moviesUnder(t, db, roots[0].ID)
		for i := range filmsBefore {
			if !filmsAfter[i].UpdatedAt.Equal(filmsBefore[i].UpdatedAt) {
				t.Errorf("Movie{%s}.UpdatedAt moved across a rescan with its sidecar unchanged — the "+
					"pass re-reads the file every scan, and must compare before it writes",
					filmsBefore[i].Title)
			}
		}
		darkAfter := seriesNamed(t, db, roots[1].ID, "Dark")
		if !darkAfter.UpdatedAt.Equal(darkBefore.UpdatedAt) {
			t.Error("Series.UpdatedAt moved across a rescan with tvshow.nfo unchanged")
		}
		seasonsAfter := seasonsOf(t, db, darkAfter.ID)
		if !seasonsAfter[0].UpdatedAt.Equal(seasonsBefore[0].UpdatedAt) {
			t.Error("Season.UpdatedAt moved across a rescan with season.nfo unchanged — the lean " +
				"season listing the scanner compares against has to carry the description too")
		}
		episodesAfter := episodesOf(t, db, darkAfter.ID)
		for i := range episodesBefore {
			if !episodesAfter[i].UpdatedAt.Equal(episodesBefore[i].UpdatedAt) {
				t.Errorf("Episode{%s}.UpdatedAt moved across a rescan with its sidecar unchanged",
					episodesBefore[i].Title)
			}
		}
	})

	t.Run("a changed or removed sidecar is reflected on the next scan", func(t *testing.T) {
		// Attributes checked: Movie, Series, Season and Episode .Description
		// after the second scan.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films, series, roots := sidecarRoots(t, db)
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})

		writeUnder(t, films, "Casablanca.nfo", nfo("movie", "Rick betreibt eine Bar in Casablanca."))
		removeUnder(t, films, "Klassiker/Der dritte Mann (1949).nfo")
		removeUnder(t, series, "Dark/tvshow.nfo")
		removeUnder(t, series, "Dark/Season 01/season.nfo")
		removeUnder(t, series, "Dark/Season 01/01 - Geheimnisse.nfo")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		for _, film := range moviesUnder(t, db, roots[0].ID) {
			switch film.Title {
			case "Casablanca":
				if !equal(film.Description, new("Rick betreibt eine Bar in Casablanca.")) {
					t.Errorf("Movie{Casablanca}.Description = %s after its sidecar changed, want the new text",
						show(film.Description))
				}
			case "Der dritte Mann":
				if film.Description != nil {
					t.Errorf("Movie{Der dritte Mann}.Description = %q after its sidecar was removed, want "+
						"nil — the file is the source of truth, and unlike a thumbnail there is no "+
						"failed-to-generate case to be conservative about", *film.Description)
				}
			}
		}
		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		if dark.Description != nil {
			t.Errorf("Series.Description = %q after tvshow.nfo was removed, want nil", *dark.Description)
		}
		if seasons := seasonsOf(t, db, dark.ID); seasons[0].Description != nil {
			t.Errorf("Season.Description = %q after season.nfo was removed, want nil", *seasons[0].Description)
		}
		if episodes := episodesOf(t, db, dark.ID); episodes[0].Description != nil {
			t.Errorf("Episode.Description = %q after its sidecar was removed, want nil", *episodes[0].Description)
		}
	})

	t.Run("a sidecar with nothing usable costs its title the text and nothing more", func(t *testing.T) {
		// Attributes checked: Status.State, Movie.Description on both films, and
		// the warnings' Messages.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Brazil.mp4")
		writeUnder(t, films, "Casablanca.nfo", []byte("https://www.themoviedb.org/movie/289\n"))
		writeUnder(t, films, "Brazil.nfo", nfo("movie", "Sam Lowry träumt."))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingScanner(t, db, fake)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a sidecar nobody can read is never a "+
				"reason to fail a scan", status.State, status.Error, scanner.StateCompleted)
		}

		for _, film := range moviesUnder(t, db, roots[0].ID) {
			switch film.Title {
			case "Casablanca":
				if film.Description != nil {
					t.Errorf("Movie{Casablanca}.Description = %q from a sidecar holding only a URL, want nil",
						*film.Description)
				}
			case "Brazil":
				if !equal(film.Description, new("Sam Lowry träumt.")) {
					t.Errorf("Movie{Brazil}.Description = %s, want the plot — one bad sidecar must not "+
						"cost its neighbours theirs", show(film.Description))
				}
			}
		}

		for _, record := range recorder.warnings(t) {
			if record.Message == sidecarsUnreadableWarning {
				t.Errorf("the scan warned %s over a sidecar that was read and held no plot — a "+
					"scraper's URL-only .nfo is an ordinary state of a Kodi library, and warning on it "+
					"every scan would teach the operator to ignore the line", record.Raw)
			}
		}
	})

	t.Run("a sidecar that cannot be read keeps the stored text", func(t *testing.T) {
		// Attributes checked: Status.State, Movie.Description and UpdatedAt
		// across the two scans, and the warnings' Message, Library, Count and
		// Raw.
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("root reads a mode-000 file, so the sidecar cannot be made unreadable")
		}

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		sidecar := writeUnder(t, films, "Casablanca.nfo", nfo("movie", "Rick betreibt eine Bar."))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		before := moviesUnder(t, db, roots[0].ID)
		if len(before) != 1 || !equal(before[0].Description, new("Rick betreibt eine Bar.")) {
			t.Fatalf("the first scan stored %v, want one film with its plot; the rest of this "+
				"scenario would prove nothing", before)
		}

		if err := os.Chmod(sidecar, 0); err != nil {
			t.Fatalf("making the sidecar unreadable: %v", err)
		}
		// Past a whole second, as above, so a stray rewrite would move UpdatedAt.
		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q — a sidecar nobody can read is never a "+
				"reason to fail a scan", status.State, status.Error, scanner.StateCompleted)
		}

		after := moviesUnder(t, db, roots[0].ID)
		if !equal(after[0].Description, before[0].Description) {
			t.Errorf("Movie.Description = %s after the sidecar became unreadable, want %s kept — a "+
				"read that failed says nothing about the file's content, unlike a sidecar that has gone",
				show(after[0].Description), show(before[0].Description))
		}
		if !after[0].UpdatedAt.Equal(before[0].UpdatedAt) {
			t.Error("Movie.UpdatedAt moved across a rescan whose only event was a sidecar read " +
				"failing — clearing and restoring the text would write the row twice for nothing")
		}

		var aggregate []logRecord
		for _, record := range recorder.warnings(t) {
			if record.Message == sidecarsUnreadableWarning {
				aggregate = append(aggregate, record)
			}
		}
		if len(aggregate) != 1 {
			t.Fatalf("the scan wrote %d %q warnings, want exactly 1 for the root — one line per root "+
				"rather than one per file, as thumbnailAll's geometry line is", len(aggregate), sidecarsUnreadableWarning)
		}
		if aggregate[0].Library != "Filme" || aggregate[0].Count != 1 {
			t.Errorf("the warning names library %q with count %d, want Filme and 1",
				aggregate[0].Library, aggregate[0].Count)
		}
		if strings.Contains(aggregate[0].Raw, films) || strings.Contains(aggregate[0].Raw, "Casablanca") {
			t.Errorf("the warning %s names the mount or the file, want neither — the library name "+
				"and the count are what the operator needs", aggregate[0].Raw)
		}
	})
}

// sidecarsUnreadableWarning is the message the description pass logs once
// per root that had sidecars it could not read, restated from outside the
// package so scenarios 4 and 5 match on the text an operator sees rather than
// on the package's constant, which would follow any rewording silently.
const sidecarsUnreadableWarning = "sidecars under a library root could not be read"
