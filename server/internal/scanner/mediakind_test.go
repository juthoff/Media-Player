// Tests for routing a file by the media kind it embeds (stik, ffprobe's
// media_type) rather than by the type of the root it sits in (#601).
//
// A root's configured type is now only the default kind: a file tagged Movie
// becomes a film and one tagged TV Show, with its show, season and episode
// tags, an episode, whichever root holds it, and a file tagged as any other
// known kind is not indexed. Every scenario runs a real scan over a real tree
// with the fake ffprobe printing each file's tags.
//
// Scenarios:
//  1. in a movie root — checks: the films and series the root holds, a TV-Show
//     file lacking a tag indexed as a film with a warning naming the missing
//     tag, a file of another kind absent from every title and from the report
//     but still indexed as a media file, and the one line its skip is logged
//     under, naming the kind
//  2. in a series root — checks: a Movie-tagged file inside a series folder
//     indexed as a film rather than an episode, a TV-Show file loose in the
//     root forming a series keyed by its show, one inside a series folder
//     keeping the folder's key, an incomplete one loose in the root still
//     reported ReasonNoSeasonFolder with a warning, and a skipped kind absent
//     from the report
//  3. series keyed by show — checks: one show's files across folders forming
//     one series with a season each, a show with a slash in its name, and a
//     real series folder beside a loose file tagged with its name kept apart
//  4. a series keyed by show reads no tvshow.nfo, takes its earliest episode's
//     frame, and a skipped file has no frame extracted — checks:
//     Series.Description, Series.ImageID and the files ffmpeg was run for
//  5. a file that changes kind on a rescan — checks: the media file
//     identifier, the kind of title the file plays as afterwards, where the
//     recorded position went, and that a series left empty is pruned, for
//     movie to episode, episode to movie and either to a skipped kind; for a
//     new kind this scan refuses, that the old title keeps its identifier and
//     position and the file is reported; and for a retag from one show to
//     another, that the episode keeps its identifier under the new show's key
//  6. a skip and an incomplete TV tag set are logged once per probe — checks:
//     how many lines name each file across an untouched rescan, a rescan of a
//     changed file, and a full rescan
//  7. ambiguousSeasons is reported whenever series were reconciled — checks:
//     LibrarySummary.AmbiguousSeasons for an untagged movie root, for a movie
//     root holding a series keyed by show, and for that root once a rescan
//     only prunes its series
package scanner_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// kindTags is the probe document for a file tagged with stik alone.
func kindTags(stik int) string {
	return tagged(fmt.Sprintf(`{"media_type":"%d"}`, stik))
}

// episodeTags is the probe document for a file tagged as a TV Show episode of
// show, numbered season and episode.
func episodeTags(show string, season, episode int) string {
	return tagged(fmt.Sprintf(`{"media_type":"10","show":%q,"season_number":"%d","episode_sort":"%d"}`,
		show, season, episode))
}

// movieTitles is the titles a root's films carry, sorted.
func movieTitles(t *testing.T, db *storage.DB, libraryID string) []string {
	t.Helper()

	var titles []string
	for _, film := range moviesUnder(t, db, libraryID) {
		titles = append(titles, film.Title)
	}
	slices.Sort(titles)
	return titles
}

// seriesKeys is the natural keys a root's series are stored under, sorted: a
// series folder's name, or the naming.ShowKey of a series keyed by show, which
// sorts ahead of every folder name.
func seriesKeys(t *testing.T, db *storage.DB, libraryID string) []string {
	t.Helper()

	var keys []string
	for _, series := range seriesUnder(t, db, libraryID) {
		keys = append(keys, series.FolderName)
	}
	slices.Sort(keys)
	return keys
}

// linesNaming is every log line the recorder holds that mentions all of needles.
func linesNaming(rec *logRecorder, needles ...string) []string {
	rec.mu.Lock()
	written := rec.buf.String()
	rec.mu.Unlock()

	var lines []string
	for line := range strings.SplitSeq(written, "\n") {
		if line != "" && !slices.ContainsFunc(needles, func(n string) bool { return !strings.Contains(line, n) }) {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestMediaKindRoutesInMovieRoot covers scenario 1. See the file header.
func TestMediaKindRoutesInMovieRoot(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "Film.mp4", "Dark S1E2.mp4", "Halb.mp4", "Ohne.mp4", "Sieben.mp4", "Clip.mp4")
	fake.printsDocumentFor(t, "Film.mp4", kindTags(9))
	fake.printsDocumentFor(t, "Dark S1E2.mp4", episodeTags("Dark", 1, 2))
	fake.printsDocumentFor(t, "Halb.mp4", tagged(`{"media_type":"10","show":"Dark","episode_sort":"3"}`))
	fake.printsDocumentFor(t, "Sieben.mp4", kindTags(7))
	fake.printsDocumentFor(t, "Clip.mp4", kindTags(6))
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	s, rec := recordingScanner(t, db, fake)

	scanCompleted(t, s)

	if got, want := movieTitles(t, db, roots[0].ID), []string{"Film", "Halb", "Ohne", "Sieben"}; !slices.Equal(got, want) {
		t.Errorf("films = %v, want %v", got, want)
	}
	if got, want := seriesKeys(t, db, roots[0].ID), []string{naming.ShowKey("Dark")}; !slices.Equal(got, want) {
		t.Fatalf("series = %v, want %v", got, want)
	}
	dark := seriesNamed(t, db, roots[0].ID, naming.ShowKey("Dark"))
	if dark.Title != "Dark" {
		t.Errorf("Series.Title = %q, want Dark", dark.Title)
	}
	episodes := episodesOf(t, db, dark.ID)
	if len(episodes) != 1 || episodes[0].SeasonNumber != 1 || episodes[0].EpisodeNumber != 2 {
		t.Errorf("episodes = %+v, want S1E2 alone", episodes)
	}

	if lines := linesNaming(rec, "Halb.mp4", "tvsn", `"WARN"`); len(lines) != 1 {
		t.Errorf("warnings naming Halb.mp4 and tvsn = %v, want one", lines)
	}
	if paths := reportPaths(unmatchedFor(t, db, roots[0].ID)); slices.Contains(paths, "Clip.mp4") {
		t.Errorf("the report names Clip.mp4 (%v); a skipped kind is logged, not reported", paths)
	}
	mediaFileAt(t, db, roots[0].ID, "Clip.mp4")
	if lines := linesNaming(rec, "Clip.mp4", "Music Video"); len(lines) != 1 {
		t.Errorf("lines naming the skipped Clip.mp4 = %v, want one", lines)
	}
}

// TestMediaKindRoutesInSeriesRoot covers scenario 2. See the file header.
func TestMediaKindRoutesInSeriesRoot(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	series := writeTree(t,
		"Show/Season 01/01 - Film.mp4",
		"Show/Season 01/02 - Zwei.mp4",
		"Lose S1E1.mp4",
		"Dark/Season 01/01 - A.mp4",
		"Halb.mp4",
		"Buch.mp4",
	)
	fake.printsDocumentFor(t, "01 - Film.mp4", tagged(`{"media_type":"9","title":"Ein Film"}`))
	fake.printsDocumentFor(t, "Lose S1E1.mp4", episodeTags("Lose", 1, 1))
	fake.printsDocumentFor(t, "01 - A.mp4", episodeTags("Dark", 1, 1))
	fake.printsDocumentFor(t, "Halb.mp4", tagged(`{"media_type":"10","season_number":"1","episode_sort":"1"}`))
	fake.printsDocumentFor(t, "Buch.mp4", kindTags(2))
	roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})
	s, rec := recordingScanner(t, db, fake)

	scanCompleted(t, s)

	if got, want := movieTitles(t, db, roots[0].ID), []string{"Ein Film"}; !slices.Equal(got, want) {
		t.Errorf("films = %v, want %v", got, want)
	}
	if got, want := seriesKeys(t, db, roots[0].ID), []string{naming.ShowKey("Lose"), "Dark", "Show"}; !slices.Equal(got, want) {
		t.Fatalf("series = %v, want %v", got, want)
	}
	if episodes := episodesOf(t, db, seriesNamed(t, db, roots[0].ID, "Show").ID); len(episodes) != 1 || episodes[0].Title != "Zwei" {
		t.Errorf("Show's episodes = %+v, want Zwei alone — the Movie-tagged file is a film", episodes)
	}

	pairs := unmatchedPairs(unmatchedFor(t, db, roots[0].ID))
	if want := []string{"Halb.mp4: " + naming.ReasonNoSeasonFolder}; !slices.Equal(pairs, want) {
		t.Errorf("report = %v, want %v", pairs, want)
	}
	if lines := linesNaming(rec, "Halb.mp4", "tvsh", `"WARN"`); len(lines) != 1 {
		t.Errorf("warnings naming Halb.mp4 and tvsh = %v, want one", lines)
	}
}

// TestShowKeyedSeriesGrouping covers scenario 3. See the file header.
func TestShowKeyedSeriesGrouping(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	films := writeTree(t, "a/Dark 1.mp4", "b/Dark 2.mp4", "AC 1.mp4")
	fake.printsDocumentFor(t, "Dark 1.mp4", episodeTags("Dark", 1, 1))
	fake.printsDocumentFor(t, "Dark 2.mp4", episodeTags("Dark", 2, 1))
	fake.printsDocumentFor(t, "AC 1.mp4", episodeTags("AC/DC", 1, 1))
	series := writeTree(t, "Dark/Season 01/01 - X.mp4", "Lose Dark.mp4")
	fake.printsDocumentFor(t, "Lose Dark.mp4", episodeTags("Dark", 1, 1))
	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)

	scanCompleted(t, newScanner(t, db, fake))

	if got, want := seriesKeys(t, db, roots[0].ID), []string{naming.ShowKey("AC/DC"), naming.ShowKey("Dark")}; !slices.Equal(got, want) {
		t.Fatalf("movie root series = %v, want %v", got, want)
	}
	dark := seriesNamed(t, db, roots[0].ID, naming.ShowKey("Dark"))
	if seasons := seasonsOf(t, db, dark.ID); len(seasons) != 2 || seasons[0].Number != 1 || seasons[1].Number != 2 {
		t.Errorf("Dark's seasons = %+v, want 1 and 2", seasons)
	}
	if got := seriesNamed(t, db, roots[0].ID, naming.ShowKey("AC/DC")).Title; got != "AC/DC" {
		t.Errorf("AC/DC's title = %q, want AC/DC", got)
	}

	if got, want := seriesKeys(t, db, roots[1].ID), []string{naming.ShowKey("Dark"), "Dark"}; !slices.Equal(got, want) {
		t.Fatalf("series root series = %v, want %v", got, want)
	}
	for _, key := range []string{"Dark", naming.ShowKey("Dark")} {
		if episodes := episodesOf(t, db, seriesNamed(t, db, roots[1].ID, key).ID); len(episodes) != 1 {
			t.Errorf("series %q holds %d episodes, want 1 — the folder and the loose file stay apart", key, len(episodes))
		}
	}
}

// TestShowKeyedSeriesSidecarsAndImage covers scenario 4. See the file header.
func TestShowKeyedSeriesSidecarsAndImage(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	probe := newFFprobe(t)
	ffmpeg := newFFmpeg(t)
	cacheDir := newCacheDir(t)
	series := writeTree(t, "Dark S1E2.mp4", "Dark S1E1.mp4", "Clip.mp4")
	writeUnder(t, series, "tvshow.nfo", nfo("tvshow", "Gehört keiner Serie."))
	probe.printsDocumentFor(t, "Dark S1E1.mp4", episodeTags("Dark", 1, 1))
	probe.printsDocumentFor(t, "Dark S1E2.mp4", episodeTags("Dark", 1, 2))
	probe.printsDocumentFor(t, "Clip.mp4", kindTags(6))
	roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

	scanCompleted(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir))

	dark := seriesNamed(t, db, roots[0].ID, naming.ShowKey("Dark"))
	if dark.Description != nil {
		t.Errorf("Series.Description = %s, want nil — a series keyed by show has no folder for a tvshow.nfo", show(dark.Description))
	}
	checkImageID(t, "Series{/Dark}", dark.ImageID, derivedImageID(t, db, roots[0].ID, "Dark S1E1.mp4"))
	if got := ffmpeg.extractedNames(t); slices.Contains(got, "Clip.mp4") {
		t.Errorf("ffmpeg was run for %v, want no frame for the skipped Clip.mp4", got)
	}
}

// TestKindChangeOnRescan covers scenario 5. See the file header.
func TestKindChangeOnRescan(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		rootType library.Type
		// file is the root-relative path whose kind changes. The fake ffprobe
		// matches it by base name.
		file string
		// neighbour is a second file, tagged by neighbourTags, scanned beside
		// file on both scans; empty for none.
		neighbour     string
		neighbourTags string
		// before and after are the probe documents file prints on the first
		// scan and on the rescan.
		before string
		after  string
		// wantAfter is the kind file is indexed as after the rescan: a movie, an
		// episode, or nothing for "".
		wantAfter library.ItemType
		// wantKept is whether the old title must survive because the new one was
		// refused.
		wantKept bool
	}{
		{name: "movie to episode", rootType: library.TypeMovie, file: "Pilot.mp4",
			before: kindTags(9), after: episodeTags("Dark", 1, 1), wantAfter: library.ItemEpisode},
		{name: "episode to movie", rootType: library.TypeSeries, file: "Dark/Season 01/01 - Pilot.mp4",
			before: tagged(`{}`), after: tagged(`{"media_type":"9","title":"Pilot"}`), wantAfter: library.ItemMovie},
		{name: "movie to a skipped kind", rootType: library.TypeMovie, file: "Clip.mp4",
			before: tagged(`{}`), after: kindTags(6)},
		{name: "episode to a skipped kind", rootType: library.TypeSeries, file: "Dark/Season 01/01 - Clip.mp4",
			before: tagged(`{}`), after: kindTags(21)},
		{name: "a refused new kind keeps the old title", rootType: library.TypeMovie, file: "B.mp4",
			neighbour: "A.mp4", neighbourTags: episodeTags("Dark", 1, 1),
			before: kindTags(9), after: episodeTags("Dark", 1, 1), wantAfter: library.ItemMovie, wantKept: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openIndex(t)
			fake := newFFprobe(t)
			files := []string{tt.file}
			if tt.neighbour != "" {
				files = append(files, tt.neighbour)
				fake.printsDocumentFor(t, tt.neighbour, tt.neighbourTags)
			}
			root := writeTree(t, files...)
			base := tt.file[strings.LastIndex(tt.file, "/")+1:]
			fake.printsDocumentFor(t, base, tt.before)
			roots := seedRoots(t, db, library.Library{Name: "Bibliothek", Type: tt.rootType, Path: root})
			s := newScanner(t, db, fake)
			scanCompleted(t, s)

			file := mediaFileAt(t, db, roots[0].ID, tt.file)
			beforeType, beforeID := titleOf(t, db, roots[0].ID, file.ID)
			if beforeID == "" {
				t.Fatalf("the first scan indexed no title for %s", tt.file)
			}
			if _, err := db.Progress().Upsert(t.Context(), library.Progress{
				UserID: library.HouseholdUserID, ItemType: beforeType, ItemID: beforeID,
				PositionSeconds: 1200, DurationSeconds: 3000,
			}); err != nil {
				t.Fatalf("recording progress: %v", err)
			}

			writeMedia(t, root, tt.file, defaultFiller+1)
			fake.printsDocumentFor(t, base, tt.after)
			scanCompleted(t, s)

			if again := mediaFileAt(t, db, roots[0].ID, tt.file); again.ID != file.ID {
				t.Errorf("media file id moved from %s to %s", file.ID, again.ID)
			}
			afterType, afterID := titleOf(t, db, roots[0].ID, file.ID)
			if afterType != tt.wantAfter {
				t.Fatalf("after the rescan %s is a %q, want %q", tt.file, afterType, tt.wantAfter)
			}
			if tt.wantAfter == "" {
				if keys := seriesKeys(t, db, roots[0].ID); len(keys) != 0 {
					t.Errorf("series left after the skip = %v, want the emptied ones pruned", keys)
				}
				return
			}
			if tt.wantKept {
				if afterID != beforeID {
					t.Errorf("title id moved from %s to %s, want the refused file's old title kept", beforeID, afterID)
				}
				if paths := reportPaths(unmatchedFor(t, db, roots[0].ID)); !slices.Contains(paths, tt.file) {
					t.Errorf("report = %v, want %s reported", paths, tt.file)
				}
			}
			got, err := db.Progress().Get(t.Context(), library.HouseholdUserID, afterType, afterID)
			if err != nil || got.PositionSeconds != 1200 {
				t.Errorf("progress on the %s = %+v (%v), want the 1200 s recorded before", afterType, got, err)
			}
			if afterType == library.ItemMovie && !tt.wantKept {
				if keys := seriesKeys(t, db, roots[0].ID); len(keys) != 0 {
					t.Errorf("series left = %v, want the emptied series pruned", keys)
				}
			}
		})
	}

	t.Run("a retag from one show to another", func(t *testing.T) {
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		root := writeTree(t, "X.mp4")
		fake.printsDocumentFor(t, "X.mp4", episodeTags("Alpha", 1, 1))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := newScanner(t, db, fake)
		scanCompleted(t, s)
		before := episodesOf(t, db, seriesNamed(t, db, roots[0].ID, naming.ShowKey("Alpha")).ID)

		writeMedia(t, root, "X.mp4", defaultFiller+1)
		fake.printsDocumentFor(t, "X.mp4", episodeTags("Beta", 1, 1))
		scanCompleted(t, s)

		if got, want := seriesKeys(t, db, roots[0].ID), []string{naming.ShowKey("Beta")}; !slices.Equal(got, want) {
			t.Fatalf("series = %v, want %v", got, want)
		}
		after := episodesOf(t, db, seriesNamed(t, db, roots[0].ID, naming.ShowKey("Beta")).ID)
		if len(before) != 1 || len(after) != 1 || after[0].ID != before[0].ID {
			t.Errorf("episodes %+v then %+v, want one episode keeping its id", before, after)
		}
	})
}

// titleOf is the kind and id of the title playing from mediaFileID under a
// root, or "" and "" for none.
func titleOf(t *testing.T, db *storage.DB, libraryID, mediaFileID string) (library.ItemType, string) {
	t.Helper()

	for _, film := range moviesUnder(t, db, libraryID) {
		if film.MediaFileID == mediaFileID {
			return library.ItemMovie, film.ID
		}
	}
	for _, series := range seriesUnder(t, db, libraryID) {
		for _, episode := range episodesOf(t, db, series.ID) {
			if episode.MediaFileID == mediaFileID {
				return library.ItemEpisode, episode.ID
			}
		}
	}
	return "", ""
}

// TestSkipAndIncompleteLoggedOncePerFile covers scenario 6. See the file header.
func TestSkipAndIncompleteLoggedOncePerFile(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	root := writeTree(t, "Clip.mp4", "Halb.mp4")
	fake.printsDocumentFor(t, "Clip.mp4", kindTags(6))
	fake.printsDocumentFor(t, "Halb.mp4", tagged(`{"media_type":"10"}`))
	seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
	s, rec := recordingScanner(t, db, fake)

	want := 0
	check := func(when string) {
		t.Helper()
		for _, file := range []string{"Clip.mp4", "Halb.mp4"} {
			if got := len(linesNaming(rec, file, "kind")); got != want {
				t.Errorf("%s: %d lines name %s, want %d", when, got, file, want)
			}
		}
	}

	scanCompleted(t, s)
	want = 1
	check("after the first scan")

	scanCompleted(t, s)
	check("after an untouched rescan")

	writeMedia(t, root, "Clip.mp4", defaultFiller+1)
	writeMedia(t, root, "Halb.mp4", defaultFiller+1)
	scanCompleted(t, s)
	want = 2
	check("after both files changed")

	if status := runScan(t, s, scanner.Request{Full: true}); status.State != scanner.StateCompleted {
		t.Fatalf("full scan state = %q", status.State)
	}
	want = 3
	check("after a full rescan")
}

// TestAmbiguousSeasonsReportedWhenSeriesReconciled covers scenario 7. See the
// file header.
func TestAmbiguousSeasonsReportedWhenSeriesReconciled(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	fake := newFFprobe(t)
	plain := writeTree(t, "Casablanca.mp4")
	mixed := writeTree(t, "Dark S1E1.mp4")
	fake.printsDocumentFor(t, "Dark S1E1.mp4", episodeTags("Dark", 1, 1))
	seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: plain},
		library.Library{Name: "Gemischt", Type: library.TypeMovie, Path: mixed},
	)

	status := runScan(t, newScanner(t, db, fake), scanner.Request{})
	if status.State != scanner.StateCompleted || status.Report == nil {
		t.Fatalf("Status = %+v, want a completed run with a report", status)
	}
	byName := map[string]scanner.LibrarySummary{}
	for _, summary := range status.Report.Libraries {
		byName[summary.Name] = summary
	}
	if got := byName["Filme"].AmbiguousSeasons; got != nil {
		t.Errorf("Filme.AmbiguousSeasons = %d, want omitted for a root that reconciled no series", *got)
	}
	if got := byName["Gemischt"].AmbiguousSeasons; got == nil || *got != 0 {
		t.Errorf("Gemischt.AmbiguousSeasons = %s, want 0", show(got))
	}

	// Retagged as a film, the root's last episode leaves a series behind that
	// the rescan only prunes: still no series reconciled, so still omitted.
	s := newScanner(t, db, fake)
	writeMedia(t, mixed, "Dark S1E1.mp4", defaultFiller+1)
	fake.printsDocumentFor(t, "Dark S1E1.mp4", kindTags(9))
	again := runScan(t, s, scanner.Request{})
	if again.State != scanner.StateCompleted || again.Report == nil {
		t.Fatalf("Status = %+v, want a completed rescan with a report", again)
	}
	for _, summary := range again.Report.Libraries {
		if summary.Name == "Gemischt" && summary.AmbiguousSeasons != nil {
			t.Errorf("Gemischt.AmbiguousSeasons = %d after its series was pruned, want omitted", *summary.AmbiguousSeasons)
		}
	}
}
