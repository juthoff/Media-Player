// Tests for what each reconciliation pass does when the index will not answer,
// and for the two skips that only a caller inside this package can stage.
//
// Package scanner, not scanner_test, and this file is the reason the split
// exists at all: every subject below is an unexported pass whose failure is
// invisible from outside. A scan whose season write failed and a scan whose
// episode write failed both surface as one failed library with one sentence
// against it, so a test driven through Start could not tell a pass that
// propagated its failure from one that swallowed it and carried on writing
// against an index that had stopped answering.
//
// The index is real and then closed, rather than stubbed. SQLite is embedded, so
// a closed *storage.DB is the genuine article failing the genuine way — the same
// judgement newBlockingFixture makes for its foreign-key violation, one layer
// blunter: what is under test here is not which error comes back but that it
// comes back at all, and that nothing downstream of it runs.
//
// The staging in TestReconcileSeriesPropagatesEachPassFailure is the interesting
// part. Four of reconcileSeries' database calls — the series, season and
// episode writes and the prune — are in reach here (the stamp between the last
// two is not; see Out of scope), and a closed index fails the first one it
// reaches — so reaching the second, third and fourth means arranging for the
// ones before them to make no call at all. Each
// of upsertSeries, upsertSeason and pendingEpisodes returns early when the index
// already agrees with what the scan would write, and the rows that make them
// agree are built from naming.ParseSeries' own output rather than hand-spelled,
// so the fixture cannot drift away from what the parser actually resolves.
//
// Scenarios:
//  1. a film whose row will not write fails the pass — checks: the returned
//     error is non-nil and no findings come back with it
//  2. a removal the index refuses is not counted as done — checks: the returned
//     error, that both returned slices are nil, and that
//     LibrarySummary.FilesRemoved was not incremented
//  3. a path the walk retained without stat-ing counts as present — checks:
//     membership of the retained path in the returned present set, that it is
//     absent from the returned current map, and that no report entry was
//     written for it
//  4. each of the four reconcileSeries database passes in reach propagates its
//     own failure — checks: the returned error and findings, with the index
//     staged so that the series write, the season write, the episode write and
//     the prune are each in turn the first call the pass actually makes
//  5. a scan request cannot be resolved against an index that will not answer —
//     checks: the returned error, the roots slice and the every-root flag
//  6. an episode whose file is not in the scan's own file map is skipped rather
//     than queued — checks: the length of the queue pendingEpisodes returns
//  7. a series whose episodes are all absent from the file map carries no image
//     — checks: the pointer seriesImage returns
//  8. assertExtractable rejects a row with no selected video stream, and
//     accepts the row mediaFileWithRuntime builds — checks: whether
//     fatalRecorder.failed was set by the helper
//
// Out of scope:
//   - loadRoot's reads after MeasureByLibrary: the early reap and its
//     recount, MediaFiles().ListByLibrary, then the movie list or the series,
//     season and episode lists. Reaching one means failing a later query of a
//     function whose first query has already succeeded, and internal/storage
//     exposes no per-repository fault injection: a closed *storage.DB and a
//     cancelled context both fail at MeasureByLibrary, which is the branch
//     already covered. Named rather than left silent.
//   - prune's second delete, Series().DeleteEmptyForLibrary, unreachable for the
//     same reason: scenario 4's closed index fails DeleteEmptyForLibrary on the
//     season table first.
//   - reconcileSeries' Series().Touch failure. touched is only ever populated
//     by a pass that already wrote successfully, so an index that fails Touch
//     has to have answered every write before it.
package scanner

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// discardingLogger is the logger every fixture here uses.
//
// Named for what it does rather than shortened, and separate from the one
// scanner_test.go's discardLogger returns, which is in the other test package.
func discardingLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// closedIndex opens a real, migrated index and closes it, so that every call
// against it fails the way a scan running into a closed handle would.
//
// The close is the fixture rather than an accident of teardown: no Cleanup is
// registered, because closing twice is what would be the accident.
func closedIndex(t *testing.T) *storage.DB {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: discardingLogger(),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("closing the index the scenario needs closed: %v", err)
	}
	return db
}

// deadScanner builds a Scanner over an index that will not answer.
//
// A struct literal rather than New, the same choice reconciler and
// newBlockingFixture make: the passes below read s.db and s.logger and nothing
// else, and New would demand a prober and an extension list no scenario here
// consults.
func deadScanner(t *testing.T) *Scanner {
	t.Helper()

	return &Scanner{db: closedIndex(t), logger: discardingLogger()}
}

// seriesLibrary is a library value for a series root that has no row anywhere.
//
// Nothing here reaches an index that would mind: the scenarios using it are
// about a pass failing before, or instead of, any write that a foreign key
// could refuse.
func seriesLibrary() library.Library {
	return library.Library{
		ID:   unregisteredLibraryID,
		Name: "Serien",
		Type: library.TypeSeries,
		Path: "/mnt/media/Serien",
	}
}

// TestReconcileMoviesPropagatesAWriteFailure covers scenario 1: one film whose
// row cannot be written fails the movie pass outright, with no findings beside
// the error, so a dead index cannot pass for a completed scan.
func TestReconcileMoviesPropagatesAWriteFailure(t *testing.T) {
	// Attributes checked: the returned error and the returned findings.
	t.Parallel()

	s := deadScanner(t)
	lib := library.Library{ID: unregisteredLibraryID, Name: "Filme", Type: library.TypeMovie}

	const relPath = "Casablanca (1942).mp4"
	current := map[string]library.MediaFile{
		relPath: {ID: "mf_one", LibraryID: lib.ID, RelativePath: relPath},
	}

	findings, err := (&rootPass{
		scanner: s, lib: lib, routes: routedFiles{movies: current}, index: rootIndex{}, images: nil, desc: nil,
	}).reconcileMovies(t.Context())
	if err == nil {
		t.Fatal("reconcileMovies() = nil error against a closed index, want the write failure — " +
			"swallowing it would report a scan as complete over a library nothing was written to")
	}
	if findings != nil {
		t.Errorf("reconcileMovies() returned %v alongside its error, want nil findings: a failed "+
			"pass has nothing true to say about what could not be placed", findings)
	}
}

// TestRemoveVanishedDoesNotCountARefusedDeletion covers scenario 2: a stored
// row the walk no longer found, whose tombstone write the index refuses, comes
// back as an error with neither the removed nor the surviving rows reported
// and FilesRemoved left at zero. Each of the three is something a later step would
// otherwise act on as if the batch had committed.
func TestRemoveVanishedDoesNotCountARefusedDeletion(t *testing.T) {
	// Attributes checked: the returned error, both returned slices, and
	// LibrarySummary.FilesRemoved.
	t.Parallel()

	s := deadScanner(t)

	// One stored row the walk did not find: absent from present, under no
	// skipped prefix, therefore a row this pass would delete.
	index := rootIndex{files: []library.MediaFile{{ID: "mf_gone", RelativePath: "Metropolis (1927).mp4"}}}

	var summary LibrarySummary
	removed, survivors, reapable, err := (&rootPass{
		scanner: s, index: index, present: presentPaths{}, skippedSet: skippedPrefixes{}, plan: nil, summary: &summary,
	}).removeVanished(t.Context())
	if err == nil {
		t.Fatal("removeVanished() = nil error against a closed index, want the delete failure")
	}
	if removed != nil || survivors != nil || reapable != nil {
		t.Errorf("removeVanished() returned removed=%v survivors=%v reapable=%v alongside its error, "+
			"want all nil — protectSurvivors reads survivors as the rows that are still there and "+
			"stops pinning the frames of anything in removed, writeEpisodes reaps whatever reapable "+
			"names, and none of that is true of a batch that did not commit", removed, survivors, reapable)
	}
	if summary.FilesRemoved != 0 {
		t.Errorf("LibrarySummary.FilesRemoved = %d after a refused deletion, want 0 — the count is "+
			"what the household is shown, and a deletion that did not happen must not appear in it",
			summary.FilesRemoved)
	}
}

// TestApplyProbesMarksARetainedPathPresent covers scenario 3: a name the walk
// listed but could not stat is kept in the present set, so the removal pass
// does not delete its title over one unreadable file, yet it gets no row in
// current and no second finding of its own.
func TestApplyProbesMarksARetainedPathPresent(t *testing.T) {
	// Attributes checked: membership of the retained path in the returned
	// present set, its absence from the returned current map, and the returned
	// findings.
	//
	// A real index rather than a closed one: this scenario is about the pass
	// succeeding. The one write it makes is an UpsertMany over an empty batch,
	// since the walk produced no files at all — only a name it could not stat.
	t.Parallel()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: discardingLogger(),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	s := &Scanner{db: db, logger: discardingLogger()}

	// The state a walk leaves for a file it listed but could not examine: the
	// name is retained, no walkedFile is produced for it, and its stored row —
	// if it has one — must survive the removal pass that follows.
	const retained = "Tatort/Staffel 03/Über allen Gipfeln.mp4"
	walked := walkResult{retained: []string{retained}}

	var summary LibrarySummary
	current, present, findings, err := (&rootPass{
		scanner: s,
		lib:     library.Library{ID: unregisteredLibraryID, Name: "Serien", Type: library.TypeSeries},
		walked:  walked, index: rootIndex{}, probes: nil, summary: &summary,
	}).applyProbes(t.Context())
	if err != nil {
		t.Fatalf("applyProbes() = %v, want nil: a retained path is not a failure", err)
	}
	if _, still := present[retained]; !still {
		t.Errorf("the retained path is missing from present (%v) — absence from present is what "+
			"removeVanished reads as \"this file has gone\", so a permission blip on one file "+
			"would delete the title", present)
	}
	if _, indexed := current[retained]; indexed {
		t.Errorf("the retained path reached current, want it absent: nothing was probed for it, " +
			"so there is no row to build a title from")
	}
	if findings != nil {
		t.Errorf("applyProbes() returned %v, want no findings: the walk already reported why it "+
			"could not examine the file, and reporting it twice is what dedupeFindings exists "+
			"to make unnecessary", findings)
	}
}

// TestReconcileSeriesPropagatesEachPassFailure covers scenario 4: the four of
// reconcileSeries' database calls in reach here, in the order it makes them,
// each one reached by making every call before it a no-op.
func TestReconcileSeriesPropagatesEachPassFailure(t *testing.T) {
	t.Parallel()

	const (
		folder  = "Der Pate"
		below   = "Staffel 01/01 - Die Hochzeit.mp4"
		relPath = folder + "/" + below
	)

	// The parse the pass will make, made here too, so the rows below say what
	// the parser resolves rather than what this file guesses it resolves. A
	// season's numbering mode in particular is decided by rules this test has
	// no business restating.
	parsed, unmatched := naming.ParseSeries(folder, []string{below}, false, naming.Override{})
	if len(unmatched) != 0 || len(parsed.Seasons) != 1 || len(parsed.Seasons[0].Episodes) != 1 {
		t.Fatalf("naming.ParseSeries(%q, [%q]) resolved %d seasons and %d unmatched entries; the "+
			"staging below assumes exactly one season holding exactly one episode",
			folder, below, len(parsed.Seasons), len(unmatched))
	}
	season := parsed.Seasons[0]
	episode := season.Episodes[0]

	const (
		seriesID = "se_staged"
		seasonID = "sn_staged"
		fileID   = "mf_staged"
	)
	file := library.MediaFile{ID: fileID, RelativePath: relPath}
	current := map[string]library.MediaFile{relPath: file}

	// The three rows that make a pass agree with what the scan would write, in
	// the order the passes run. Each scenario below takes a prefix of them.
	storedSeries := map[string]library.Series{
		parsed.FolderName: {ID: seriesID, FolderName: parsed.FolderName, Title: parsed.Title, Year: parsed.Year},
	}
	storedSeasons := map[string]map[int]library.Season{
		seriesID: {season.Number: {
			ID:            seasonID,
			SeriesID:      seriesID,
			Number:        season.Number,
			FolderName:    season.FolderName,
			Title:         season.Title,
			NumberingMode: season.NumberingMode,
		}},
	}
	storedEpisodes := map[string]library.Episode{
		fileID: {
			SeriesID:       seriesID,
			SeasonID:       seasonID,
			MediaFileID:    fileID,
			SeasonNumber:   episode.SeasonNumber,
			EpisodeNumber:  episode.EpisodeNumber,
			AbsoluteNumber: episode.AbsoluteNumber,
			Title:          episode.Title,
		},
	}

	tests := []struct {
		// name is the subtest name, saying which write the closed index refuses.
		name string
		// index is what the pass sees as already stored: the prefix of the
		// staged rows that turns every call before the one under test into a
		// no-op.
		index rootIndex
		// pass names the database call the scenario expects to be the first one
		// reconcileSeries actually reaches, for a failure message that says
		// which of the four propagations is broken.
		pass string
	}{
		{
			// Nothing stored at all, so the series row is written first.
			name:  "the series row will not write",
			index: rootIndex{},
			pass:  "Series().Upsert",
		},
		{
			// The series already says what the scan would write, so upsertSeries
			// returns without a call and the season row is the first write.
			name:  "the season row will not write",
			index: rootIndex{series: storedSeries},
			pass:  "Seasons().Upsert",
		},
		{
			// Series and season both agree; the episode is new, so the queue is
			// non-empty and writeEpisodes makes the first call.
			name:  "the episode rows will not write",
			index: rootIndex{series: storedSeries, seasons: storedSeasons},
			pass:  "Episodes().UpsertMany",
		},
		{
			// Everything the scan would write is already stored, which is the
			// no-op rescan: the only call left is the prune that collects
			// seasons and series nothing points at any more.
			name:  "the prune will not run",
			index: rootIndex{series: storedSeries, seasons: storedSeasons, episodes: storedEpisodes},
			pass:  "Seasons().DeleteEmptyForLibrary",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned error and the returned findings.
			t.Parallel()

			s := deadScanner(t)
			var summary LibrarySummary

			findings, err := (&rootPass{
				scanner: s, lib: seriesLibrary(),
				plan: (&rootPass{
					scanner: s, lib: seriesLibrary(), routes: routedFiles{episodes: current},
					walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: tc.index,
				}).planSeries(),
				routes: routedFiles{episodes: current}, removed: nil, index: tc.index, images: nil, desc: nil,
				summary: &summary, reapable: nil,
			}).reconcileSeries(t.Context())
			if err == nil {
				t.Fatalf("reconcileSeries() = nil error against a closed index, want the failure "+
					"from %s — the staging makes that the first call this pass reaches, and a "+
					"pass that carries on past it writes the rest of the series against a handle "+
					"that has gone", tc.pass)
			}
			if findings != nil {
				t.Errorf("reconcileSeries() returned %v alongside its error, want nil findings: "+
					"scanRoot discards them either way, and returning half a report invites a "+
					"caller to store one", findings)
			}
		})
	}
}

// TestResolveRootsPropagatesAnIndexFailure covers scenario 5: a scan of every
// root cannot be resolved against an index that will not list its libraries,
// and the failure carries no roots and no every-root flag, since that flag is
// what would licence the thumbnail sweep.
func TestResolveRootsPropagatesAnIndexFailure(t *testing.T) {
	// Attributes checked: the returned error, the returned roots and the
	// every-root flag.
	t.Parallel()

	s := deadScanner(t)

	roots, everyRoot, _, err := s.resolveRoots(t.Context(), nil)
	if err == nil {
		t.Fatal("resolveRoots() = nil error against a closed index, want the read failure — a scan " +
			"that cannot list the libraries must be refused rather than run over none of them")
	}
	if roots != nil {
		t.Errorf("resolveRoots() returned %d roots alongside its error, want nil", len(roots))
	}
	if everyRoot {
		t.Error("resolveRoots() reported everyRoot = true alongside its error — that flag is what " +
			"licences the thumbnail sweep to delete every frame no row names, and a failed read " +
			"has seen no rows at all")
	}
}

// TestPendingEpisodesSkipsAnEpisodeWithNoIndexedFile covers scenario 6: an
// episode the parser placed at a path the scan's file map has no row for is
// left out of the write queue, so no episode row is ever written without a
// file to play from.
func TestPendingEpisodesSkipsAnEpisodeWithNoIndexedFile(t *testing.T) {
	// Attributes checked: the length of the queue pendingEpisodes returns.
	//
	// Only indexed paths reach the parser in a real scan, so this is the
	// defensive arm rather than an observed state — and what it defends against
	// is the one thing an episode row must never be: a row with no file to play
	// from. Asserted directly because no scan can produce it.
	t.Parallel()

	parsed, unmatched := naming.ParseSeries("Der Pate",
		[]string{"Staffel 01/01 - Die Hochzeit.mp4"}, false, naming.Override{})
	if len(unmatched) != 0 || len(parsed.Seasons) != 1 {
		t.Fatalf("naming.ParseSeries resolved %d seasons and %d unmatched entries, want one season "+
			"and nothing unmatched", len(parsed.Seasons), len(unmatched))
	}

	// An empty file map: the parser placed the episode, and the scan holds no
	// row for the path it placed.
	queue := (&rootPass{
		routes: routedFiles{episodes: map[string]library.MediaFile{}}, index: rootIndex{}, images: nil, desc: nil,
	}).pendingEpisodes("se_one", "sn_one", parsed.Seasons[0])
	if len(queue) != 0 {
		t.Errorf("pendingEpisodes() queued %d episodes for a path with no media_file row, want 0 — "+
			"an episode row references a file, and writing one for a path this scan holds nothing "+
			"for would put a title in the library that nothing can play", len(queue))
	}
}

// TestSeriesImageIgnoresAnEpisodeWithNoIndexedFile covers scenario 7: a series
// none of whose episodes has a row in the file map drops the image it had
// stored rather than keeping it, which is what lets the sweep collect a frame
// nothing can still be shown to own.
func TestSeriesImageIgnoresAnEpisodeWithNoIndexedFile(t *testing.T) {
	// Attributes checked: the pointer seriesImage returns.
	t.Parallel()

	parsed, unmatched := naming.ParseSeries("Der Pate",
		[]string{"Staffel 01/01 - Die Hochzeit.mp4"}, false, naming.Override{})
	if len(unmatched) != 0 || len(parsed.Seasons) != 1 {
		t.Fatalf("naming.ParseSeries resolved %d seasons and %d unmatched entries, want one season "+
			"and nothing unmatched", len(parsed.Seasons), len(unmatched))
	}

	// The stored value names a frame no episode of this series can still be
	// shown to own, because no episode of it has a row at all. Letting go is
	// what releases the frame for the sweep to collect.
	stored := "im_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	if got := seriesImage(parsed, map[string]library.MediaFile{}, rootIndex{}, nil, &stored); got != nil {
		t.Errorf("seriesImage() = %q for a series none of whose episodes this scan holds a row "+
			"for, want nil — keeping it would leave the series pointing at a frame nothing else "+
			"refers to, which the sweep is then obliged to preserve for ever", *got)
	}
}

// mediaFileWithRuntime is a stored row carrying the fields a thumbnail pass
// reads, for the scenarios that need one without a probe behind it.
//
// Declared here rather than in the thumbnail file because both use it, and kept
// minimal on purpose: what runtimeOf, media.ExtractableContainer and
// media.DecodableGeometry consult, the selected video stream thumbnailAll
// checks for, and the size and modification time a thumbnail id is derived from.
func mediaFileWithRuntime(id, relPath string) library.MediaFile {
	seconds := 1500.0
	// The normalised container internal/media stores, not the raw
	// "mov,mp4,m4a,3gp,3g2,mj2" list ffprobe prints: ExtractableContainer
	// compares against the former.
	container := "mp4"
	width, height := 320, 240
	// Only non-nil matters: thumbnailAll skips a row with no selected stream, and
	// no scenario using this row reaches an extraction that would hand 0 to -map.
	streamIndex := 0
	return library.MediaFile{
		ID:               id,
		RelativePath:     relPath,
		SizeBytes:        int64(len(smallMP4())),
		ModTime:          time.Unix(0, 0).UTC(),
		DurationSeconds:  &seconds,
		Container:        &container,
		Width:            &width,
		Height:           &height,
		VideoStreamIndex: &streamIndex,
	}
}

// assertExtractable fails the test if file would be skipped before an extraction
// is ever attempted. The rows it is meant for are the ones mediaFileWithRuntime
// builds, or ones derived from them.
//
// The thumbnail pass has four separate reasons to pass over a file, and a
// fixture that trips one of them would make a scenario about cancellation
// quietly assert nothing. The three with a predicate behind them are checked
// against runtimeOf and internal/media's own rather than restated here; the
// fourth, a row with no selected video stream (#207), is the nil check
// thumbnailAll makes itself.
func assertExtractable(t testing.TB, file library.MediaFile) {
	t.Helper()

	if _, usable := runtimeOf(file.DurationSeconds); !usable {
		t.Fatalf("the fixture row carries no usable runtime, so nothing would be extracted from it")
	}
	if !media.ExtractableContainer(file.Container) {
		t.Fatalf("the fixture row's container is one internal/media will not demux, so nothing " +
			"would be extracted from it")
	}
	if !media.DecodableGeometry(file.Width, file.Height, file.PixFmt, file.BitsPerRawSample) {
		t.Fatalf("the fixture row's geometry is one internal/media will not decode, so nothing " +
			"would be extracted from it")
	}
	if file.VideoStreamIndex == nil {
		t.Fatalf("the fixture row selects no video stream, so nothing would be extracted from it")
	}
}

// fatalRecorder is a testing.TB that notes a fatal failure instead of acting
// on it, so a scenario can ask whether assertExtractable would have stopped a
// test without stopping its own.
//
// Only Helper and Fatalf are overridden, because they are all assertExtractable
// calls. Fatalf deliberately leaves the goroutine running: the helper carries on
// past it, which is harmless here, since the only thing read afterwards is
// whether it was called at all.
type fatalRecorder struct {
	// TB is the real test, embedded so that the fake satisfies testing.TB's
	// unexported method; nothing here reaches it.
	testing.TB

	// failed records whether Fatalf was called at least once.
	failed bool
}

// Helper does nothing: there is no failure report whose call site it could
// adjust.
func (r *fatalRecorder) Helper() {}

// Fatalf records that a fatal failure was raised and returns, rather than
// ending the goroutine the way the real one does.
func (r *fatalRecorder) Fatalf(_ string, _ ...any) {
	r.failed = true
}

// TestAssertExtractableRejectsARowWithNoVideoStream covers scenario 8: the guard
// every thumbnail scenario leans on must refuse a row the pass would skip for
// want of a selected video stream, not only the three it has a predicate for,
// while still accepting the fixture row exactly as it is built.
func TestAssertExtractableRejectsARowWithNoVideoStream(t *testing.T) {
	// Attributes checked: fatalRecorder.failed, per subtest.
	t.Parallel()

	// withoutStream is the fixture row with the one field the thumbnail pass
	// checks directly, rather than through a predicate, taken away.
	withoutStream := mediaFileWithRuntime("mf_1", "Film/Film.mp4")
	withoutStream.VideoStreamIndex = nil

	cases := []struct {
		// name is the subtest's name.
		name string
		// file is the row handed to assertExtractable.
		file library.MediaFile
		// wantFatal is whether assertExtractable must raise a fatal failure.
		wantFatal bool
		// why is what a mismatch means, for the failure message.
		why string
	}{
		{
			name:      "the fixture as built",
			file:      mediaFileWithRuntime("mf_1", "Film/Film.mp4"),
			wantFatal: false,
			why: "one of the four skips rejects the fixture itself, so every scenario that " +
				"builds on it would be asserting about a row the pass never extracts from",
		},
		{
			name:      "no selected video stream",
			file:      withoutStream,
			wantFatal: true,
			why: "thumbnailAll skips a row whose VideoStreamIndex is nil, so a guard that lets " +
				"one through would leave a cancellation scenario asserting nothing",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: fatalRecorder.failed.
			t.Parallel()

			recorder := &fatalRecorder{TB: t}
			assertExtractable(recorder, tc.file)

			if recorder.failed != tc.wantFatal {
				t.Errorf("assertExtractable recorded a fatal failure = %t, want %t — %s",
					recorder.failed, tc.wantFatal, tc.why)
			}
		})
	}
}
