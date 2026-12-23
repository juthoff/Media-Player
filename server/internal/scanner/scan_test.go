// Tests for what a scan writes into the index, and for what a second scan of
// the same library declines to write.
//
// This is the file behind issue #7's central claim: a full scan indexes the
// library, and a rescan of a library nobody touched is nearly free. "Nearly
// free" is asserted rather than asserted about — the fake ffprobe records every
// invocation, so a rescan that probes nothing is a log that gained no lines,
// and a rescan that writes nothing is a table whose every updated_at is the
// string the first run left there. Both are the sort of claim that quietly
// stops being true, which is why they are pinned here rather than described.
//
// The scans run against a real directory tree and a real migrated index; see
// scanner_test.go for the helpers and for why nothing here is a mock.
//
// Package scanner_test: see scanner_test.go.
//
// Scenarios:
//  1. a full scan of a movie root and a series root builds the index — checks:
//     the five counters, every probe-derived field of a media_file row,
//     Movie.Title and Movie.Year, Series.FolderName, Series.Title and
//     Series.Year, Season.Number, Season.FolderName and Season.NumberingMode,
//     Episode.SeasonNumber, EpisodeNumber, AbsoluteNumber, Title and
//     DurationSeconds, and the per-library summaries in the report
//  2. a rescan of an untouched library probes nothing and writes nothing —
//     checks: the number of lines the fake ffprobe's log gained, the five
//     counters, and MediaFile.ID and UpdatedAt, Movie.UpdatedAt,
//     Series.UpdatedAt, Season.UpdatedAt and Episode.UpdatedAt against the
//     first run's
//  3. a file whose size or modification time changed is re-probed — checks:
//     which files were probed, FilesAdded and FilesUpdated, MediaFile.ID,
//     MediaFile.DurationSeconds, Movie.DurationSeconds, and the siblings'
//     UpdatedAt
//  4. the tags a file carries ride the probe-on-change path (#598) — checks:
//     the nine MediaFile Tag fields after the first scan, that an untouched
//     rescan probes nothing and leaves them and UpdatedAt as they were, and
//     that a file whose modification time moved is re-probed and its tags
//     replaced, including one the new probe no longer reports
//  5. a full scan re-probes every file without re-minting anything — checks:
//     the number of probes, FilesUpdated and FilesAdded, and every
//     MediaFile.ID and Movie.ID against the first run's
//  6. a file's embedded cover is stored by the stream index its probe gave it
//     and survives an untouched rescan (#111) — checks: the number of probes
//     each run made, and MediaFile.CoverStreamIndex and VideoStreamIndex for a
//     film with a cover behind its feature, an audio file whose only picture
//     is its cover, and a film with none, after both runs
//  7. a film whose probe stamp was cleared, as 0024 leaves every film, is
//     probed once on the next scan and then left alone (#111) — checks: which
//     files the second and third runs probed, their counters,
//     MediaFile.ID, ProbedAt and CoverStreamIndex of the cleared film, and the
//     CoverStreamIndex of a sibling whose stamp was kept
//
// Out of scope:
//   - Removals, renames and everything else a second scan reconciles, which
//     rescan_test.go drives.
//   - The report's own shape and the failure states, which status_test.go
//     drives.
//   - The numbering rules the seasons below are numbered by. They are
//     internal/naming's, and its own tables cover the matrix; what is asserted
//     here is that the scanner hands whole series to that package and stores
//     what comes back.
package scanner_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// The library the first scenario indexes, written out as the two trees it is.
//
// The series root carries both spellings of a season folder, because the
// collection this server was built for is German and the household types
// either; two numbering modes within one series, because a scan has to store
// what internal/naming resolved rather than assume the ordinary case; and a gap
// in a season, because a household library has holes in it.
var (
	fullScanFilms = []string{
		"Casablanca.mp4",
		"Der Schuh des Manitu (2001).mp4",
	}
	fullScanSeries = []string{
		"Dark/Season 01/01 - Geheimnisse.mp4",
		"Dark/Season 01/03 - Gestern und heute.mp4",
		"Der Tatortreiniger (2011)/Staffel 01/01 - Der Fluch.mp4",
		"Der Tatortreiniger (2011)/Staffel 01/02 - Nicht ohne meinen Anwalt.mp4",
		"Der Tatortreiniger (2011)/Staffel 02/05 - Fest der Liebe.mp4",
		"Der Tatortreiniger (2011)/Staffel 02/06 - Kaltes Buffet.mp4",
	}
)

// TestScan checks what a first scan builds and what a second one leaves alone.
// See the file header for the scenario list.
func TestScan(t *testing.T) {
	t.Parallel()

	t.Run("a full scan of a movie root and a series root builds the index", func(t *testing.T) {
		// Attributes checked: the five counters; MediaFile.SizeBytes, ModTime,
		// Container, VideoCodec, AudioCodec, DurationSeconds, Width, Height,
		// BitrateBps, Faststart, Playable, PlayabilityReason and ProbedAt;
		// Movie.Title and Year; Series.FolderName, Title and Year; Season.Number,
		// FolderName, Title and NumberingMode; Episode.SeasonNumber,
		// EpisodeNumber, AbsoluteNumber, Title and DurationSeconds; and each
		// LibrarySummary's Name, Type, FilesSeen, FilesAdded and AmbiguousSeasons.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, fullScanFilms...)
		series := writeTree(t, fullScanSeries...)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)

		status := runScan(t, newScanner(t, db, fake), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 8, added: 8})

		if probed := len(fake.probes(t)); probed != 8 {
			t.Errorf("ffprobe ran %d times, want once per file — a file indexed without a probe "+
				"has no codec, no duration and no verdict on whether it plays", probed)
		}

		// The whole probe-derived half of a row, because every one of these
		// reaches a client: the codecs and the container decide whether the file
		// is offered for direct play at all, and the duration is what a scrub bar
		// is drawn from.
		indexed := mediaFileAt(t, db, roots[0].ID, "Der Schuh des Manitu (2001).mp4")
		onDisk, err := os.Stat(filepath.Join(films, "Der Schuh des Manitu (2001).mp4"))
		if err != nil {
			t.Fatalf("stat on the fixture: %v", err)
		}
		if indexed.SizeBytes != onDisk.Size() {
			t.Errorf("MediaFile.SizeBytes = %d, want %d — the stored pair is what the next "+
				"scan compares against to decide the file is unchanged", indexed.SizeBytes, onDisk.Size())
		}
		if !indexed.ModTime.Equal(onDisk.ModTime()) {
			t.Errorf("MediaFile.ModTime = %v, want %v exactly, for the same reason",
				indexed.ModTime, onDisk.ModTime())
		}
		if !equal(indexed.Container, new("mp4")) {
			t.Errorf("MediaFile.Container = %s, want mp4 — it comes from the file's own "+
				"extension, because one demuxer serves the whole MP4 family", show(indexed.Container))
		}
		if !equal(indexed.VideoCodec, new("h264")) {
			t.Errorf("MediaFile.VideoCodec = %s, want h264", show(indexed.VideoCodec))
		}
		if !equal(indexed.AudioCodec, new("aac")) {
			t.Errorf("MediaFile.AudioCodec = %s, want aac", show(indexed.AudioCodec))
		}
		if !equal(indexed.DurationSeconds, new(defaultDuration)) {
			t.Errorf("MediaFile.DurationSeconds = %s, want %v", show(indexed.DurationSeconds), defaultDuration)
		}
		if !equal(indexed.Width, new(320)) || !equal(indexed.Height, new(240)) {
			t.Errorf("MediaFile frame size = %s x %s, want 320 x 240",
				show(indexed.Width), show(indexed.Height))
		}
		if !equal(indexed.BitrateBps, new(int64(222536))) {
			t.Errorf("MediaFile.BitrateBps = %s, want 222536", show(indexed.BitrateBps))
		}
		if !equal(indexed.Faststart, new(true)) {
			t.Errorf("MediaFile.Faststart = %s, want true — the fixture's moov precedes its "+
				"mdat, and this field is what decides whether playback can begin before the "+
				"whole file is reachable", show(indexed.Faststart))
		}
		if !indexed.Playable {
			t.Errorf("MediaFile.Playable = false with reason %s, want an H.264/AAC MP4 to be "+
				"offered for direct play", show(indexed.PlayabilityReason))
		}
		if indexed.PlayabilityReason != nil {
			t.Errorf("MediaFile.PlayabilityReason = %s, want nil for a file that plays",
				show(indexed.PlayabilityReason))
		}
		if indexed.ProbedAt == nil {
			t.Error("MediaFile.ProbedAt is nil after a successful probe — the next scan would " +
				"re-probe the file however unchanged it looks")
		}

		// One file is one film, and only the base name is read: reaching for the
		// containing folder would be right for a different library layout.
		wantFilms := []struct {
			title string
			year  *int
		}{
			{title: "Casablanca"},
			{title: "Der Schuh des Manitu", year: new(2001)},
		}
		gotFilms := moviesUnder(t, db, roots[0].ID)
		if len(gotFilms) != len(wantFilms) {
			t.Fatalf("the movie root holds %d films, want %d", len(gotFilms), len(wantFilms))
		}
		for i, want := range wantFilms {
			if gotFilms[i].Title != want.title {
				t.Errorf("Movie.Title = %q, want %q — the title is what the household reads on "+
					"the tile", gotFilms[i].Title, want.title)
			}
			if !equal(gotFilms[i].Year, want.year) {
				t.Errorf("Movie{%s}.Year = %s, want %s — only a bracketed year counts, so that "+
					"a film called 1917 keeps its title", want.title, show(gotFilms[i].Year), show(want.year))
			}
			if !equal(gotFilms[i].DurationSeconds, new(defaultDuration)) {
				t.Errorf("Movie{%s}.DurationSeconds = %s, want %v copied from the probe so a "+
					"listing needs no query per row", want.title, show(gotFilms[i].DurationSeconds), defaultDuration)
			}
		}

		wantSeries := []struct {
			folderName string
			title      string
			year       *int
			seasons    int
			episodes   int
		}{
			{folderName: "Dark", title: "Dark", seasons: 1, episodes: 2},
			{folderName: "Der Tatortreiniger (2011)", title: "Der Tatortreiniger",
				year: new(2011), seasons: 2, episodes: 4},
		}
		gotSeries := seriesUnder(t, db, roots[1].ID)
		if len(gotSeries) != len(wantSeries) {
			t.Fatalf("the series root holds %d series, want %d", len(gotSeries), len(wantSeries))
		}
		for i, want := range wantSeries {
			if gotSeries[i].FolderName != want.folderName {
				t.Errorf("Series.FolderName = %q, want %q — the folder is the series' natural "+
					"key, so a wrong one re-creates the series on every scan",
					gotSeries[i].FolderName, want.folderName)
			}
			if gotSeries[i].Title != want.title {
				t.Errorf("Series.Title = %q, want %q", gotSeries[i].Title, want.title)
			}
			if !equal(gotSeries[i].Year, want.year) {
				t.Errorf("Series{%s}.Year = %s, want %s", want.folderName,
					show(gotSeries[i].Year), show(want.year))
			}
			if gotSeries[i].SeasonCount != want.seasons || gotSeries[i].EpisodeCount != want.episodes {
				t.Errorf("Series{%s} reports %d seasons and %d episodes, want %d and %d",
					want.folderName, gotSeries[i].SeasonCount, gotSeries[i].EpisodeCount,
					want.seasons, want.episodes)
			}
		}

		// The two modes within one series are the point of this fixture. Season 01
		// starts at 1, so it counts from the start of its own season; season 02
		// starts at 5, which is above the threshold and above season 01's highest,
		// so its numbers continue from there and the stored episode number is the
		// season-relative one derived from them.
		tatort := seriesNamed(t, db, roots[1].ID, "Der Tatortreiniger (2011)")
		wantSeasons := []struct {
			number     int
			folderName string
			mode       library.NumberingMode
			episodes   int
		}{
			{number: 1, folderName: "Staffel 01", mode: library.NumberingSeasonRelative, episodes: 2},
			{number: 2, folderName: "Staffel 02", mode: library.NumberingAbsolute, episodes: 2},
		}
		gotSeasons := seasonsOf(t, db, tatort.ID)
		if len(gotSeasons) != len(wantSeasons) {
			t.Fatalf("the series holds %d seasons, want %d", len(gotSeasons), len(wantSeasons))
		}
		for i, want := range wantSeasons {
			if gotSeasons[i].Number != want.number {
				t.Errorf("Season.Number = %d, want %d — the folder is authoritative for it",
					gotSeasons[i].Number, want.number)
			}
			if gotSeasons[i].FolderName != want.folderName {
				t.Errorf("Season.FolderName = %q, want %q", gotSeasons[i].FolderName, want.folderName)
			}
			if gotSeasons[i].Title != nil {
				t.Errorf("Season{%d}.Title = %s, want nil for a folder carrying nothing beyond "+
					"its number", want.number, show(gotSeasons[i].Title))
			}
			if gotSeasons[i].NumberingMode != want.mode {
				t.Errorf("Season{%d}.NumberingMode = %q, want %q — the mode is what a household "+
					"consults when an episode is filed under the wrong number",
					want.number, gotSeasons[i].NumberingMode, want.mode)
			}
			if gotSeasons[i].EpisodeCount != want.episodes {
				t.Errorf("Season{%d}.EpisodeCount = %d, want %d",
					want.number, gotSeasons[i].EpisodeCount, want.episodes)
			}
		}

		wantEpisodes := []struct {
			season   int
			number   int
			absolute *int
			title    string
		}{
			{season: 1, number: 1, title: "Der Fluch"},
			{season: 1, number: 2, title: "Nicht ohne meinen Anwalt"},
			{season: 2, number: 3, absolute: new(5), title: "Fest der Liebe"},
			{season: 2, number: 4, absolute: new(6), title: "Kaltes Buffet"},
		}
		gotEpisodes := episodesOf(t, db, tatort.ID)
		if len(gotEpisodes) != len(wantEpisodes) {
			t.Fatalf("the series holds %d episodes, want %d", len(gotEpisodes), len(wantEpisodes))
		}
		for i, want := range wantEpisodes {
			got := gotEpisodes[i]
			if got.SeasonNumber != want.season || got.EpisodeNumber != want.number {
				t.Errorf("episode %q is S%02dE%02d, want S%02dE%02d — a wrong number is an "+
					"episode the household cannot find", got.Title,
					got.SeasonNumber, got.EpisodeNumber, want.season, want.number)
			}
			if !equal(got.AbsoluteNumber, want.absolute) {
				t.Errorf("Episode{%s}.AbsoluteNumber = %s, want %s — it is kept only for an "+
					"absolutely numbered season, which is how the number written on the file "+
					"survives the transformation", want.title, show(got.AbsoluteNumber), show(want.absolute))
			}
			if got.Title != want.title {
				t.Errorf("Episode.Title = %q, want %q", got.Title, want.title)
			}
			if !equal(got.DurationSeconds, new(defaultDuration)) {
				t.Errorf("Episode{%s}.DurationSeconds = %s, want %v",
					want.title, show(got.DurationSeconds), defaultDuration)
			}
		}

		// A gap in a season is not a fault: the file that would have been episode
		// 2 was never ripped, and the season still counts from its own start.
		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		darkEpisodes := episodesOf(t, db, dark.ID)
		if len(darkEpisodes) != 2 || darkEpisodes[0].EpisodeNumber != 1 || darkEpisodes[1].EpisodeNumber != 3 {
			t.Errorf("Dark holds %v, want episodes 1 and 3 — a gap must not renumber what is "+
				"there", darkEpisodes)
		}
		if darkSeasons := seasonsOf(t, db, dark.ID); len(darkSeasons) != 1 ||
			darkSeasons[0].FolderName != "Season 01" {
			t.Errorf("Dark's seasons are %v, want the English spelling recognised alongside "+
				"the German one", darkSeasons)
		}

		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan; the household has nothing to read")
		}
		wantSummaries := []struct {
			name      string
			kind      library.Type
			seen      int
			added     int
			ambiguous *int
		}{
			{name: "Filme", kind: library.TypeMovie, seen: 2, added: 2},
			{name: "Serien", kind: library.TypeSeries, seen: 6, added: 6, ambiguous: new(0)},
		}
		if len(status.Report.Libraries) != len(wantSummaries) {
			t.Fatalf("the report covers %d roots, want %d ordered by library name",
				len(status.Report.Libraries), len(wantSummaries))
		}
		for i, want := range wantSummaries {
			got := status.Report.Libraries[i]
			if got.Name != want.name || got.Type != want.kind {
				t.Errorf("the report's root %d is %q of type %q, want %q of type %q",
					i, got.Name, got.Type, want.name, want.kind)
			}
			if got.LibraryID != roots[i].ID {
				t.Errorf("LibrarySummary.LibraryID = %q, want %q", got.LibraryID, roots[i].ID)
			}
			if got.FilesSeen != want.seen || got.FilesAdded != want.added {
				t.Errorf("the report's %q saw %d files and added %d, want %d and %d",
					want.name, got.FilesSeen, got.FilesAdded, want.seen, want.added)
			}
			if !equal(got.AmbiguousSeasons, want.ambiguous) {
				t.Errorf("LibrarySummary{%s}.AmbiguousSeasons = %s, want %s — a movie root has "+
					"no seasons to classify, and the contract omits the field for it",
					want.name, show(got.AmbiguousSeasons), show(want.ambiguous))
			}
		}
		if len(status.Report.Unmatched) != 0 {
			t.Errorf("the report lists %v as unplaceable, want nothing — every file in the "+
				"fixture is indexable", status.Report.Unmatched)
		}
	})

	t.Run("a rescan of an untouched library probes nothing and writes nothing", func(t *testing.T) {
		// Attributes checked: the lines the fake ffprobe's log gained, the five
		// counters, and MediaFile.ID and UpdatedAt, Movie.UpdatedAt,
		// Series.UpdatedAt, Season.UpdatedAt and Episode.UpdatedAt across the two
		// runs.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		firstProbes := fake.probes(t)
		if len(firstProbes) != 3 {
			t.Fatalf("the first scan probed %d files, want 3; the rest of this scenario would "+
				"prove nothing", len(firstProbes))
		}

		filmsBefore := moviesUnder(t, db, roots[0].ID)
		seriesBefore := seriesUnder(t, db, roots[1].ID)
		seasonsBefore := seasonsOf(t, db, seriesBefore[0].ID)
		episodesBefore := episodesOf(t, db, seriesBefore[0].ID)
		filesBefore, err := db.MediaFiles().ListByLibrary(t.Context(), roots[1].ID)
		if err != nil {
			t.Fatalf("listing the indexed files: %v", err)
		}

		// Timestamps are stored to the second, deliberately: the contract's
		// date-time fields carry no sub-second precision. Two scans inside one
		// second would therefore compare equal whatever the second one wrote, so
		// the clock is allowed to move first. One second is the whole cost of
		// making this assertion mean something.
		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		// The claim the whole incremental design rests on: a walk, a stat per
		// file, and nothing else. Not one ffprobe was forked.
		if gained := probesAfter(t, fake, firstProbes); len(gained) != 0 {
			t.Errorf("the rescan probed %v, want nothing — re-probing an unchanged library is "+
				"minutes of a Pi's evening and a NAS spun up for no reason", gained)
		}
		checkCounts(t, status.Counts, counts{seen: 3})

		filesAfter, err := db.MediaFiles().ListByLibrary(t.Context(), roots[1].ID)
		if err != nil {
			t.Fatalf("listing the indexed files after the rescan: %v", err)
		}
		if len(filesAfter) != len(filesBefore) {
			t.Fatalf("the index holds %d files after the rescan, want %d", len(filesAfter), len(filesBefore))
		}
		for i := range filesBefore {
			if filesAfter[i].ID != filesBefore[i].ID {
				t.Errorf("the file %q is now %q, was %q — a re-minted identifier orphans the "+
					"playback progress recorded against it", filesAfter[i].RelativePath,
					filesAfter[i].ID, filesBefore[i].ID)
			}
			if !filesAfter[i].UpdatedAt.Equal(filesBefore[i].UpdatedAt) {
				t.Errorf("MediaFile{%s}.UpdatedAt moved from %v to %v across a no-op rescan — "+
					"a client asking what changed would be told everything did",
					filesBefore[i].RelativePath, filesBefore[i].UpdatedAt, filesAfter[i].UpdatedAt)
			}
		}

		filmsAfter := moviesUnder(t, db, roots[0].ID)
		if len(filmsAfter) != 1 || !filmsAfter[0].UpdatedAt.Equal(filmsBefore[0].UpdatedAt) {
			t.Errorf("Movie.UpdatedAt moved from %v to %v across a no-op rescan",
				filmsBefore[0].UpdatedAt, filmsAfter[0].UpdatedAt)
		}

		seriesAfter := seriesUnder(t, db, roots[1].ID)
		if len(seriesAfter) != 1 || !seriesAfter[0].UpdatedAt.Equal(seriesBefore[0].UpdatedAt) {
			t.Errorf("Series.UpdatedAt moved from %v to %v across a no-op rescan — it is "+
				"specified as the last time the series or any of its episodes changed, and "+
				"nothing changed", seriesBefore[0].UpdatedAt, seriesAfter[0].UpdatedAt)
		}

		seasonsAfter := seasonsOf(t, db, seriesBefore[0].ID)
		if len(seasonsAfter) != 1 || !seasonsAfter[0].UpdatedAt.Equal(seasonsBefore[0].UpdatedAt) {
			t.Errorf("Season.UpdatedAt moved from %v to %v across a no-op rescan",
				seasonsBefore[0].UpdatedAt, seasonsAfter[0].UpdatedAt)
		}

		episodesAfter := episodesOf(t, db, seriesBefore[0].ID)
		if len(episodesAfter) != len(episodesBefore) {
			t.Fatalf("the series holds %d episodes after the rescan, want %d",
				len(episodesAfter), len(episodesBefore))
		}
		for i := range episodesBefore {
			if episodesAfter[i].ID != episodesBefore[i].ID {
				t.Errorf("the episode %q is now %q, was %q", episodesBefore[i].Title,
					episodesAfter[i].ID, episodesBefore[i].ID)
			}
			if !episodesAfter[i].UpdatedAt.Equal(episodesBefore[i].UpdatedAt) {
				t.Errorf("Episode{%s}.UpdatedAt moved from %v to %v across a no-op rescan",
					episodesBefore[i].Title, episodesBefore[i].UpdatedAt, episodesAfter[i].UpdatedAt)
			}
		}
	})

	t.Run("a file whose size or modification time changed is re-probed", func(t *testing.T) {
		t.Parallel()

		// Neither value is trustworthy alone across SMB — a NAS-side copy can
		// preserve the modification time, and its granularity is coarse enough to
		// hide two edits within one second — so the pair is what decides. Each
		// case below moves exactly one half of it, which is why the size case
		// puts the modification time back afterwards.
		tests := []struct {
			name   string
			change func(t *testing.T, path string)
		}{
			{
				name: "its size changed, which is a file replaced by a different encode",
				change: func(t *testing.T, path string) {
					t.Helper()

					before, err := os.Stat(path)
					if err != nil {
						t.Fatalf("stat before the change: %v", err)
					}
					// Rewritten under its own name, so the fake ffprobe still
					// recognises the file it is handed afterwards: the name
					// travels in the bytes now, not in the argv.
					writeFile(t, path, minimalMP4(t, filepath.Base(path), defaultFiller*4))
					if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
						t.Fatalf("restoring the modification time: %v", err)
					}
				},
			},
			{
				name: "its modification time changed, which is a file re-encoded in place",
				change: func(t *testing.T, path string) {
					t.Helper()

					// Set explicitly rather than by touching the file, so that the
					// scenario does not depend on how coarse this filesystem's clock
					// is or on how fast the test ran.
					moved := time.Date(2021, 6, 5, 4, 3, 2, 0, time.UTC)
					if err := os.Chtimes(path, moved, moved); err != nil {
						t.Fatalf("moving the modification time: %v", err)
					}
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: which files the second scan probed, FilesAdded
				// and FilesUpdated, MediaFile.ID across the two runs,
				// MediaFile.DurationSeconds, Movie.DurationSeconds, and the siblings'
				// MediaFile.UpdatedAt.
				t.Parallel()

				db := openIndex(t)
				fake := newFFprobe(t)
				root := writeTree(t, "Casablanca.mp4", "Der Schuh des Manitu (2001).mp4", "Metropolis.mp4")
				roots := seedRoots(t, db,
					library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
				s := newScanner(t, db, fake)

				runScan(t, s, scanner.Request{})
				firstProbes := fake.probes(t)
				before := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
				siblingBefore := mediaFileAt(t, db, roots[0].ID, "Metropolis.mp4")

				tc.change(t, filepath.Join(root, "Casablanca.mp4"))
				// The re-probe has to be observable in the row, not only in the
				// counter, so the fake reports a different runtime the second time.
				const rerunDuration = 2400.0
				fake.printsDocument(t, playableMP4JSON(rerunDuration))

				status := runScan(t, s, scanner.Request{})
				checkCounts(t, status.Counts, counts{seen: 3, updated: 1})

				reprobed := probesAfter(t, fake, firstProbes)
				if len(reprobed) != 1 || filepath.Base(reprobed[0]) != "Casablanca.mp4" {
					t.Fatalf("the rescan probed %v, want only the file that changed — probing "+
						"its siblings would make one edit cost a full rescan", reprobed)
				}

				after := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
				if after.ID != before.ID {
					t.Errorf("the changed file is now %q, was %q — an identifier has to survive "+
						"a re-probe or the position the household watched to is orphaned",
						after.ID, before.ID)
				}
				if !equal(after.DurationSeconds, new(rerunDuration)) {
					t.Errorf("MediaFile.DurationSeconds = %s, want %v — the row still holds what "+
						"the first probe read, so the re-probe was counted but not stored",
						show(after.DurationSeconds), rerunDuration)
				}

				// The film's copy of the duration is derived from the file's, so a
				// re-probe that moved one has to move the other; otherwise a listing
				// renders a scrub bar the player disagrees with.
				var casablanca library.Movie
				for _, film := range moviesUnder(t, db, roots[0].ID) {
					if film.Title == "Casablanca" {
						casablanca = film
					}
				}
				if !equal(casablanca.DurationSeconds, new(rerunDuration)) {
					t.Errorf("Movie{Casablanca}.DurationSeconds = %s, want %v",
						show(casablanca.DurationSeconds), rerunDuration)
				}

				siblingAfter := mediaFileAt(t, db, roots[0].ID, "Metropolis.mp4")
				if !siblingAfter.UpdatedAt.Equal(siblingBefore.UpdatedAt) {
					t.Errorf("MediaFile{Metropolis.mp4}.UpdatedAt moved from %v to %v because a "+
						"different file changed", siblingBefore.UpdatedAt, siblingAfter.UpdatedAt)
				}
				if !equal(siblingAfter.DurationSeconds, new(defaultDuration)) {
					t.Errorf("MediaFile{Metropolis.mp4}.DurationSeconds = %s, want the %v the "+
						"first probe read", show(siblingAfter.DurationSeconds), defaultDuration)
				}
			})
		}
	})

	t.Run("a file's tags are stored, survive an untouched rescan and follow a changed file", func(t *testing.T) {
		// Attributes checked: the nine MediaFile Tag fields after each of the
		// three scans, the probes the fake recorded for the second and third,
		// and MediaFile.UpdatedAt across the no-op rescan.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		fake.printsDocument(t, probeJSON(taggedMP4Format(`{"title":"Casablanca","date":"1942-11-26",`+
			`"genre":"Drama","synopsis":"Rick's café.","media_type":"9"}`), h264Stream, aacStream))
		runScan(t, s, scanner.Request{})
		firstProbes := fake.probes(t)
		first := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		checkTags(t, "the first scan", first, library.MediaFile{
			TagTitle: new("Casablanca"), TagYear: new(1942), TagGenre: new("Drama"),
			TagDescription: new("Rick's café."), TagMediaKind: new(9),
		})

		// See the untouched-library scenario above for why the clock moves.
		time.Sleep(1100 * time.Millisecond)

		// The fake now answers differently, so a rescan that probed after all
		// would show in the row as well as in the log.
		fake.printsDocument(t, playableMP4JSON(defaultDuration))
		runScan(t, s, scanner.Request{})
		if gained := probesAfter(t, fake, firstProbes); len(gained) != 0 {
			t.Fatalf("the rescan probed %v, want nothing — the tags are stored precisely so that "+
				"reading them costs no fork once the file is indexed", gained)
		}
		kept := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		checkTags(t, "an untouched rescan", kept, first)
		if !kept.UpdatedAt.Equal(first.UpdatedAt) {
			t.Errorf("MediaFile.UpdatedAt moved from %v to %v across a no-op rescan",
				first.UpdatedAt, kept.UpdatedAt)
		}

		secondProbes := fake.probes(t)
		moved := time.Date(2021, 6, 5, 4, 3, 2, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(films, "Casablanca.mp4"), moved, moved); err != nil {
			t.Fatalf("moving the modification time: %v", err)
		}
		// A re-tag that drops the genre: the old value must go with it rather
		// than survive because the new probe said nothing about it.
		fake.printsDocument(t, probeJSON(taggedMP4Format(`{"title":"Casablanca (Restored)",`+
			`"date":"1942","media_type":"9"}`), h264Stream, aacStream))
		runScan(t, s, scanner.Request{})
		if gained := probesAfter(t, fake, secondProbes); len(gained) != 1 {
			t.Fatalf("the rescan after the change probed %v, want the one file that changed", gained)
		}
		checkTags(t, "a rescan of the changed file", mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4"),
			library.MediaFile{TagTitle: new("Casablanca (Restored)"), TagYear: new(1942), TagMediaKind: new(9)})
	})

	t.Run("a full scan re-probes every file without re-minting anything", func(t *testing.T) {
		// Attributes checked: the number of probes the second run made, the five
		// counters, and MediaFile.ID and Movie.ID across the two runs.
		t.Parallel()

		// The way out of the one case size and modification time cannot see: a
		// restore that preserved both. It changes nothing else — no extra
		// removals, no re-minted identifiers, and the same walk.
		db := openIndex(t)
		fake := newFFprobe(t)
		root := writeTree(t, "Casablanca.mp4", "Der Schuh des Manitu (2001).mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := newScanner(t, db, fake)

		runScan(t, s, scanner.Request{})
		firstProbes := fake.probes(t)
		filesBefore, err := db.MediaFiles().ListByLibrary(t.Context(), roots[0].ID)
		if err != nil {
			t.Fatalf("listing the indexed files: %v", err)
		}
		filmsBefore := moviesUnder(t, db, roots[0].ID)

		status := runScan(t, s, scanner.Request{Full: true})
		checkCounts(t, status.Counts, counts{seen: 3, updated: 3})

		if reprobed := probesAfter(t, fake, firstProbes); len(reprobed) != 3 {
			t.Errorf("the full scan probed %d files, want all 3 — a full scan that skips "+
				"anything is not the way out of a restore that preserved every timestamp",
				len(reprobed))
		}

		filesAfter, err := db.MediaFiles().ListByLibrary(t.Context(), roots[0].ID)
		if err != nil {
			t.Fatalf("listing the indexed files after the full scan: %v", err)
		}
		if len(filesAfter) != len(filesBefore) {
			t.Fatalf("the index holds %d files after a full scan, want %d", len(filesAfter), len(filesBefore))
		}
		for i := range filesBefore {
			if filesAfter[i].ID != filesBefore[i].ID {
				t.Errorf("the file %q is now %q, was %q — a full scan re-probes, it does not "+
					"re-index", filesAfter[i].RelativePath, filesAfter[i].ID, filesBefore[i].ID)
			}
		}
		filmsAfter := moviesUnder(t, db, roots[0].ID)
		if len(filmsAfter) != len(filmsBefore) {
			t.Fatalf("the index holds %d films after a full scan, want %d", len(filmsAfter), len(filmsBefore))
		}
		for i := range filmsBefore {
			if filmsAfter[i].ID != filmsBefore[i].ID {
				t.Errorf("the film %q is now %q, was %q — every position the household recorded "+
					"against it points at the old identifier", filmsBefore[i].Title,
					filmsAfter[i].ID, filmsBefore[i].ID)
			}
		}
	})

	t.Run("a file's embedded cover is stored by its stream index and survives an untouched rescan", func(t *testing.T) {
		// Attributes checked: the probes each run made, and
		// MediaFile.CoverStreamIndex and VideoStreamIndex of three files after
		// both runs.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Hörspiel.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		fake.printsDocumentFor(t, "Casablanca.mp4",
			probeJSON(mp4Format(defaultDuration), h264Stream, aacStream, trailingCoverArtStream))
		fake.printsDocumentFor(t, "Hörspiel.mp4",
			probeJSON(mp4Format(defaultDuration), soleAACStream, coverArtStream))

		// Each index is the one its own document gave the cover, and the
		// feature's beside it is a different number, so a row that stored one
		// in the other's column shows.
		want := []struct {
			file         string
			cover, video *int
		}{
			{file: "Casablanca.mp4", cover: new(2), video: new(0)},
			{file: "Hörspiel.mp4", cover: new(1), video: nil},
			{file: "Metropolis.mp4", cover: nil, video: new(0)},
		}
		check := func(when string) {
			t.Helper()
			for _, w := range want {
				row := mediaFileAt(t, db, roots[0].ID, w.file)
				if !equal(row.CoverStreamIndex, w.cover) {
					t.Errorf("after %s, MediaFile{%s}.CoverStreamIndex = %s, want %s", when, w.file,
						show(row.CoverStreamIndex), show(w.cover))
				}
				if !equal(row.VideoStreamIndex, w.video) {
					t.Errorf("after %s, MediaFile{%s}.VideoStreamIndex = %s, want %s", when, w.file,
						show(row.VideoStreamIndex), show(w.video))
				}
			}
		}

		runScan(t, s, scanner.Request{})
		firstProbes := fake.probes(t)
		if len(firstProbes) != 3 {
			t.Fatalf("the first scan probed %d files, want 3", len(firstProbes))
		}
		check("the first scan")

		// Stored so that reading it costs no fork once the file is indexed.
		runScan(t, s, scanner.Request{})
		if gained := probesAfter(t, fake, firstProbes); len(gained) != 0 {
			t.Errorf("the rescan probed %v, want nothing", gained)
		}
		check("an untouched rescan")
	})

	t.Run("a film whose probe stamp was cleared is probed once more and then left alone", func(t *testing.T) {
		// Attributes checked: the probes the second and third runs made and their
		// counters; the cleared film's MediaFile.ID, ProbedAt and
		// CoverStreamIndex; and the CoverStreamIndex of a sibling whose stamp was
		// kept.
		t.Parallel()

		db, indexPath := openIndexAt(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)

		// Indexed by a build that recorded no cover: the documents carry none.
		runScan(t, s, scanner.Request{})
		firstProbes := fake.probes(t)
		before := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		if before.CoverStreamIndex != nil || before.ProbedAt == nil {
			t.Fatalf("after the first scan Casablanca has CoverStreamIndex %s and ProbedAt %v, want "+
				"nil and a stamp", show(before.CoverStreamIndex), before.ProbedAt)
		}

		// Both files carry a cover from now on, so a probe of either would show
		// in its row; only Casablanca's stamp is cleared, as 0024 clears every
		// film's.
		cover := probeJSON(mp4Format(defaultDuration), h264Stream, aacStream, trailingCoverArtStream)
		fake.printsDocument(t, cover)
		clearProbeStamp(t, indexPath, before.ID)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		// The re-probe is counted: the first scan after the upgrade reports
		// every film it re-probed as updated.
		checkCounts(t, status.Counts, counts{seen: 2, updated: 1})
		secondProbes := fake.probes(t)
		reprobed := probesAfter(t, fake, firstProbes)
		if len(reprobed) != 1 || filepath.Base(reprobed[0]) != "Casablanca.mp4" {
			t.Fatalf("the rescan probed %v, want only Casablanca.mp4, whose stamp was cleared", reprobed)
		}

		after := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		if after.ID != before.ID {
			t.Errorf("the re-probed file is now %q, was %q — the position recorded against its "+
				"film would be orphaned", after.ID, before.ID)
		}
		if after.ProbedAt == nil {
			t.Error("MediaFile{Casablanca.mp4}.ProbedAt is nil after the re-probe — every later scan " +
				"would probe it again")
		}
		if !equal(after.CoverStreamIndex, new(2)) {
			t.Errorf("MediaFile{Casablanca.mp4}.CoverStreamIndex = %s, want 2, the index the "+
				"re-probe's document gives the cover", show(after.CoverStreamIndex))
		}
		if sibling := mediaFileAt(t, db, roots[0].ID, "Metropolis.mp4"); sibling.CoverStreamIndex != nil {
			t.Errorf("MediaFile{Metropolis.mp4}.CoverStreamIndex = %d, want nil — its stamp was kept, "+
				"so nothing probed it again", *sibling.CoverStreamIndex)
		}

		// Once, not once per scan: the stamp the re-probe wrote is what the next
		// scan compares against.
		status = runScan(t, s, scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2})
		if gained := probesAfter(t, fake, secondProbes); len(gained) != 0 {
			t.Errorf("the scan after the re-probe probed %v, want nothing", gained)
		}
	})
}
