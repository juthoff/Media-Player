// Tests for the three failures scanRoot passes back up rather than absorbing,
// for what scanAll then does with a root that reports a cancellation, and for
// the lookalike collisions scanRoot hands back beside its unmatched rows.
//
// Package scanner, not scanner_test. Each of the three is a bare
// `return summary, nil, nil, err` in the middle of a pass whose earlier steps all
// succeeded, so reaching one from outside means a fault landing between two
// database calls in a running scan — which no black-box scenario can place. The
// two mechanisms here can:
//
//   - an ffprobe this package cannot parse, which fails the probe pass and
//     nothing before it; and
//   - a logger that cancels the scan's own context the first time it sees a
//     particular line, which puts a cancellation at a point in the pass that
//     nothing else can reach. The two lines used below are chosen for where they
//     sit rather than for what they say: one is written inside thumbnailAll,
//     after the removal pass and before the titles are reconciled, and the other
//     is written by prune, after the last title write and before the report is
//     stored. A slog.Handler is an interface the caller supplies, so this needs
//     no seam in the package under test.
//
// Everything else is real: a migrated SQLite index, a mount of real files, and
// ffprobe as a shell script — the same choices scanner_internal_test.go makes,
// for the same reasons.
//
// Scenarios:
//  1. an ffprobe whose output cannot be parsed abandons the root untouched —
//     checks: the error unwraps to media.ErrMalformedOutput, unwraps to
//     *rootUntouchedError, and that no media_file row was written for the mount
//  2. a scan cancelled between the removal pass and the title pass fails the
//     root rather than writing half a library — checks: the error unwraps to
//     context.Canceled and that the cancelling line was actually written
//  3. scanAll records a cancelled root as an interruption rather than as a root
//     that would not read — checks: the failure string it returns, that the
//     report holds no library summary, and that the scan's own context was the
//     thing that stopped it
//  4. a scan cancelled after the last title write still fails rather than
//     reporting a scan whose unmatched set was never stored — checks: the error
//     unwraps to context.Canceled, that the prune's line was written, and that
//     the unmatched_file rows for the root are unchanged
//  5. a scan cancelled between the last title write and the series stamp fails
//     rather than leaving a rewritten series claiming it has not changed —
//     checks: the error unwraps to context.Canceled and that the override line
//     the cancellation hangs off was written
//  6. scanRoot hands back the collision of every lookalike row it reports
//     (#458), for a series root holding an episode pair, a season-folder pair
//     and a series-folder pair, for one whose withheld folder "1883" holds a
//     Latin title and its all-Cyrillic twin, the Cyrillic one written out
//     (#533), and for a movie root — checks: the returned
//     collisions map whole, keyed by each row's escaped Path, with each
//     Group and Claimant; that the Path of every unmatched row in
//     tierLookalike is a key in it; and that a movie root's map is nil
//  7. a movie root holding a Latin film, its all-Cyrillic twin and an untitled
//     file under each name's folder writes every row in the ordinary form, the
//     form the walk charges a movie root's paths at (#547) — checks: no row is
//     in tierLookalike, and each ReasonNoTitle row's Path is
//     EscapeControlAndBidi of its raw path, the Cyrillic one included
//
// Out of scope:
//   - removeVanished's failure, in scanRoot's removal switch. It is the one
//     pass with no log line before it and none between it and the write it
//     follows, so neither mechanism above reaches that arm: an ffprobe fault
//     fails earlier and a cancellation has nowhere to be released from. Named
//     rather than left silent. removeVanished's own cancellation check (#446)
//     is pinned directly by scenario 4 of withheld_internal_test.go instead, and
//     scanRoot only passes that error up unwrapped, so what is left unreached
//     here is a bare return.
//   - reconcileSeries' own folder-loop cancellation check (#511). It is pinned
//     directly by scenario 29 of series_internal_test.go, and scanRoot passes
//     that error up the same way it passes every other one from that pass.
//   - The pruned-byte-budget arm of scanRoot's empty-root warning. It needs a
//     root that both walks to nothing and spends maxWalkedBytes on the
//     subtrees it skipped, which is a walk-shaped fixture rather than a
//     reconcile-shaped one; walk_internal_test.go owns that bound.
package scanner

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// cancelOnLine is a slog.Handler that runs fire the first time it is handed a
// record whose message starts with prefix.
//
// The point of a prefix rather than the whole message: these lines carry long,
// explanatory sentences that are worth rewording, and a scenario that broke
// every time one was reworded would be testing the prose. A scenario asserts
// that it fired, so a prefix that stops matching fails loudly rather than
// quietly passing.
type cancelOnLine struct {
	// prefix is the start of the message that triggers fire. Matched against
	// the message alone, never the attributes, and compared case-sensitively.
	prefix string
	// fire is what runs on the first match; every scenario passes the cancel
	// of the context it hands the scan.
	fire func()
	// once makes fire run for the first matching record only, however many
	// times the line is written and from however many goroutines.
	once sync.Once
	// mu guards fired. Every current trigger line is written on the goroutine
	// that called the scan, but the scan's workers log through this handler
	// too, so a future trigger written by one of them must not race hasFired.
	mu sync.Mutex
	// fired records that a matching record arrived. Set before fire runs, so
	// it is true by the time the cancellation can be observed.
	fired bool
}

// Enabled returns true at every level, so no record is filtered out before
// Handle sees it — the trigger lines include warnings and info alike.
func (h *cancelOnLine) Enabled(context.Context, slog.Level) bool { return true }

// Handle runs fire, once, for the first record whose message starts with
// prefix. It writes nothing, matching or not: the records are a trigger here,
// not output anyone reads.
func (h *cancelOnLine) Handle(_ context.Context, record slog.Record) error {
	if strings.HasPrefix(record.Message, h.prefix) {
		h.once.Do(func() {
			h.mu.Lock()
			h.fired = true
			h.mu.Unlock()
			h.fire()
		})
	}
	return nil
}

// WithAttrs discards the attributes and returns the receiver, so a record
// written through a derived logger still reaches the same prefix match and
// the same fired flag.
func (h *cancelOnLine) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup ignores the group and returns the receiver, for the same reason
// as WithAttrs: a fresh handler would carry a fired flag no scenario reads.
func (h *cancelOnLine) WithGroup(string) slog.Handler { return h }

// hasFired reports whether the line the scenario is waiting on was ever
// written.
func (h *cancelOnLine) hasFired() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fired
}

// registeredRoot stores one library over the given mount and returns it as the
// index minted it.
func registeredRoot(t *testing.T, db *storage.DB, name string, kind library.Type, path string) library.Library {
	t.Helper()

	roots, err := db.Libraries().Sync(t.Context(), []library.Library{
		{Name: name, Type: kind, Path: path},
	})
	if err != nil {
		t.Fatalf("seeding the %s root: %v", name, err)
	}
	if len(roots) != 1 {
		t.Fatalf("Sync returned %d roots, want 1", len(roots))
	}
	return roots[0]
}

// scanningScanner builds a Scanner that can run a whole root: an index, a
// prober, an extension list and a logger the scenario chose, under the fixed
// testImageIDKey every id it derives is computed with.
//
// A struct literal rather than New, so ctx is the scenario's own cancellable
// one — New mints a context and a cancel of its own that nothing here could
// reach without going through Shutdown, which is a different subject.
func scanningScanner(t *testing.T, ctx context.Context, db *storage.DB,
	prober *media.Prober, logger *slog.Logger) *Scanner {
	t.Helper()

	return &Scanner{
		db:                   db,
		prober:               prober,
		extensions:           map[string]struct{}{".mp4": {}},
		logger:               logger,
		probeConcurrency:     defaultProbeConcurrency,
		thumbnailConcurrency: defaultThumbnailConcurrency,
		ctx:                  ctx,
		// What New would have insisted on: without it every id this scan
		// derives is refused and the root fails before reaching what a
		// scenario here is about.
		imageIDKey: testImageIDKey,
	}
}

// TestScanRootAbandonsARootWhoseProbesCannotBeParsed covers scenario 1: an
// ffprobe printing something other than its document fails the root as
// media.ErrMalformedOutput wrapped in *rootUntouchedError, and the index holds
// no media_file row for it afterwards. The wrapper is the claim scanAll passes
// on to the sweep, so the row count is what keeps it honest.
func TestScanRootAbandonsARootWhoseProbesCannotBeParsed(t *testing.T) {
	// Attributes checked: the error against media.ErrMalformedOutput and
	// against *rootUntouchedError, and the number of media_file rows for the
	// root afterwards.
	t.Parallel()

	db := liveIndex(t)
	lib := registeredRoot(t, db, "Filme", library.TypeMovie,
		mediaTree(t, "Casablanca (1942).mp4", "Metropolis (1927).mp4"))
	s := scanningScanner(t, t.Context(), db, proberPrinting(t, "not the document ffprobe prints\n"),
		storagetest.DiscardLogger())

	_, unmatched, _, err := s.scanRoot(t.Context(), lib, scanMode{}, map[string]struct{}{})
	if !errors.Is(err, media.ErrMalformedOutput) {
		t.Fatalf("scanRoot() against an unparseable ffprobe = %v, want an error unwrapping to "+
			"media.ErrMalformedOutput — an ffprobe that is not the one this package was written "+
			"against is the machine's failure, not the library's", err)
	}
	var untouchedErr *rootUntouchedError
	if !errors.As(err, &untouchedErr) {
		t.Errorf("scanRoot() returned %v, which is not a *rootUntouchedError — every probe runs "+
			"read-only and every write happens afterwards, so this root really was left exactly "+
			"as the last scan wrote it, and the sweep is entitled to be told so", err)
	}
	if unmatched != nil {
		t.Errorf("scanRoot() returned %d unmatched entries alongside its error, want none", len(unmatched))
	}

	count, _, err := db.MediaFiles().MeasureByLibrary(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("counting the root's rows: %v", err)
	}
	if count != 0 {
		t.Errorf("the root has %d media_file rows after a probe pass that failed, want 0 — "+
			"\"untouched\" is a claim about the index, and something wrote to it", count)
	}
}

// TestScanRootFailsWhenTheScanIsCancelledBeforeTheTitles covers scenario 2: a
// cancellation released by the thumbnail cache directory's warning, which sits
// after the removal pass and before the title pass, fails the root with
// context.Canceled rather than letting it report a library it never wrote.
func TestScanRootFailsWhenTheScanIsCancelledBeforeTheTitles(t *testing.T) {
	// Attributes checked: the error against context.Canceled, and whether the
	// line the cancellation hangs off was written at all.
	t.Parallel()

	db := liveIndex(t)
	lib := registeredRoot(t, db, "Filme", library.TypeMovie, mediaTree(t, "Casablanca (1942).mp4"))

	ctx, cancel := context.WithCancel(t.Context())
	// The line tightenThumbnailDir writes for a cache directory the rest of the
	// machine can read. It is written inside thumbnailAll, which runs after the
	// removal pass and before the titles are reconciled — the one place a
	// cancellation reaches the title write and nothing before it.
	handler := &cancelOnLine{prefix: "the thumbnail cache directory is open", fire: cancel}

	s := scanningScanner(t, ctx, db, proberPrinting(t, cannedProbeDocument), slog.New(handler))
	s.thumbnailer, _ = idleThumbnailer(t)
	// Created here, at a mode the scan itself would never choose, so the check
	// inside thumbnailAll has something to say. MkdirAll leaves an existing
	// directory's mode alone, which is exactly why that check exists.
	s.thumbnailDir = filepath.Join(t.TempDir(), "thumbnails")
	if err := os.MkdirAll(s.thumbnailDir, 0o777); err != nil {
		t.Fatalf("staging the loose thumbnail cache directory: %v", err)
	}

	_, _, _, err := s.scanRoot(ctx, lib, scanMode{}, map[string]struct{}{})
	if !handler.hasFired() {
		t.Fatal("the thumbnail cache directory's own warning was never written, so the scan was " +
			"never cancelled and this scenario asserted nothing — the line it hangs off has " +
			"moved or been reworded")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scanRoot() on a scan cancelled before the title pass = %v, want an error "+
			"unwrapping to context.Canceled — a run that stops partway has to say so, or the "+
			"scan reports success over a library whose titles were never written", err)
	}
}

// TestScanAllRecordsACancelledRootAsAnInterruption covers scenario 3: the same
// cancellation as scenario 2, discovered by the root rather than by scanAll's
// check before it, is recorded as failureInterrupted and leaves no summary for
// that root in the report. Without scanAll's context.Canceled check after
// scanRoot returns, the run would read as a broken mount.
func TestScanAllRecordsACancelledRootAsAnInterruption(t *testing.T) {
	// Attributes checked: the failure string scanAll returns, the number of
	// library summaries in the report, and whether the cancelling line fired.
	t.Parallel()

	db := liveIndex(t)
	lib := registeredRoot(t, db, "Filme", library.TypeMovie, mediaTree(t, "Casablanca (1942).mp4"))

	ctx, cancel := context.WithCancel(t.Context())
	handler := &cancelOnLine{prefix: "the thumbnail cache directory is open", fire: cancel}

	s := scanningScanner(t, ctx, db, proberPrinting(t, cannedProbeDocument), slog.New(handler))
	s.thumbnailer, _ = idleThumbnailer(t)
	s.thumbnailDir = filepath.Join(t.TempDir(), "thumbnails")
	if err := os.MkdirAll(s.thumbnailDir, 0o777); err != nil {
		t.Fatalf("staging the loose thumbnail cache directory: %v", err)
	}

	// The scan's own context is live when the loop starts, so the top-of-loop
	// check passes and the cancellation is discovered by the root itself — the
	// case scanAll's second recordFailure exists for, and the one where a
	// cancelled root would otherwise be reported as a root that would not read.
	report, failure := s.scanAll([]library.Library{lib}, scanMode{everyRoot: true})
	if !handler.hasFired() {
		t.Fatal("the thumbnail cache directory's own warning was never written, so the run was " +
			"never cancelled and this scenario asserted nothing")
	}
	if failure != failureInterrupted {
		t.Errorf("scanAll() failure = %q, want %q — a cancelled run must say it was interrupted "+
			"rather than send an operator hunting a broken mount", failure, failureInterrupted)
	}
	if report == nil {
		t.Fatal("scanAll() returned no report at all; only a deployment with no ffprobe does that")
	}
	if len(report.Libraries) != 0 {
		t.Errorf("the report holds %d library summaries, want none — a root that failed is never "+
			"summarised, and a summary here would report counts for a reconciliation that did "+
			"not finish", len(report.Libraries))
	}
}

// TestScanRootFailsWhenTheScanIsCancelledBeforeTheReportIsStored covers
// scenario 4: a cancellation released by prune's line, after every title write,
// still fails the root with context.Canceled, and the root's unmatched entries
// are not stored. Every title is in place by then, so only the error tells a
// caller that the run's account of what could not be placed is missing.
func TestScanRootFailsWhenTheScanIsCancelledBeforeTheReportIsStored(t *testing.T) {
	// Attributes checked: the error against context.Canceled, whether the
	// prune's line fired, and the unmatched_file rows for the root afterwards.
	t.Parallel()

	db := liveIndex(t)

	// A mount holding one placeable episode and one file that cannot be placed,
	// so the run has both a title to write and an unmatched entry to store —
	// the second being what the failing call would have replaced.
	root := t.TempDir()
	seasonDir := filepath.Join(root, "Der Pate", "Staffel 01")
	if err := os.MkdirAll(seasonDir, 0o750); err != nil {
		t.Fatalf("staging the season folder: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seasonDir, "01 - Die Hochzeit.mp4"), smallMP4(), 0o644); err != nil {
		t.Fatalf("staging the episode: %v", err)
	}
	// Directly in the series root, so it has no season folder to belong to and
	// becomes an unmatched entry rather than a title.
	if err := os.WriteFile(filepath.Join(root, "Trailer.mp4"), smallMP4(), 0o644); err != nil {
		t.Fatalf("staging the unplaceable file: %v", err)
	}

	lib := registeredRoot(t, db, "Serien", library.TypeSeries, root)

	// The empty season the prune will collect, and the line the cancellation
	// hangs off. It belongs to a series this scan never sees a folder for, so
	// nothing this run writes is what gets pruned.
	orphanSeries, err := db.Series().Upsert(t.Context(), library.Series{
		LibraryID: lib.ID, FolderName: "Abgesetzt", Title: "Abgesetzt",
	})
	if err != nil {
		t.Fatalf("seeding the series the prune will collect: %v", err)
	}
	if _, err := db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID: orphanSeries.ID, Number: 1, FolderName: "Staffel 01",
		NumberingMode: library.NumberingSeasonRelative,
	}); err != nil {
		t.Fatalf("seeding the empty season the prune will collect: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	// prune's own line, written after both of its deletes and after every title
	// write in the pass — the last thing that happens before scanRoot stores
	// the report's unmatched entries.
	handler := &cancelOnLine{prefix: "removed empty seasons and series", fire: cancel}
	s := scanningScanner(t, ctx, db, proberPrinting(t, cannedProbeDocument), slog.New(handler))

	_, _, _, err = s.scanRoot(ctx, lib, scanMode{}, map[string]struct{}{})
	if !handler.hasFired() {
		t.Fatal("the prune's own line was never written, so the scan was never cancelled and this " +
			"scenario asserted nothing — either nothing was pruned or the line has been reworded")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scanRoot() on a scan cancelled before the unmatched set was stored = %v, want an "+
			"error unwrapping to context.Canceled — the report is the household's only account of "+
			"what could not be placed, and a run that failed to store it did not complete", err)
	}

	stored, err := db.UnmatchedFiles().ListByLibrary(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("listing the root's unmatched entries: %v", err)
	}
	if len(stored) != 0 {
		t.Errorf("the index holds %d unmatched entries for the root, want none — the call that "+
			"would have written them is the one that failed", len(stored))
	}
}

// TestReconcileSeriesFailsWhenTheStampIsCancelled covers scenario 5: the
// fourth of reconcileSeries' own database calls, the timestamp it moves on
// every series this run changed.
//
// It has no scenario of its own in indexfailure_internal_test.go because it
// cannot have one: the loop only runs for a series some earlier pass already
// wrote successfully, so an index that refuses the stamp has to have answered
// every write before it. The cancelling line here is the one
// logUnmatchedOverrides writes, which sits after the last folder is reconciled
// and before the first stamp is moved.
func TestReconcileSeriesFailsWhenTheStampIsCancelled(t *testing.T) {
	// Attributes checked: the error against context.Canceled, and whether the
	// line the cancellation hangs off was written at all.
	t.Parallel()

	db := liveIndex(t)
	lib := registeredRoot(t, db, "Serien", library.TypeSeries, t.TempDir())

	// One episode with a real row behind it, so the pass writes a series, a
	// season and an episode and reaches the stamp with something to stamp.
	const relPath = "Der Pate/Staffel 01/01 - Die Hochzeit.mp4"
	stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID: lib.ID, RelativePath: relPath, Playable: true,
	})
	if err != nil {
		t.Fatalf("seeding the episode's row: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	handler := &cancelOnLine{
		prefix: "a configured numbering override matched no series folder",
		fire:   cancel,
	}
	s := &Scanner{
		db:     db,
		logger: slog.New(handler),
		// An override for a series folder this root does not hold. Its only
		// purpose is the line it makes logUnmatchedOverrides write; nothing
		// about the numbering below depends on it.
		numberingOverrides: map[string]map[string]naming.Override{
			lib.Name: {"Nicht Da": {}},
		},
	}

	var summary LibrarySummary
	current := map[string]library.MediaFile{relPath: stored}
	_, err = (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: rootIndex{},
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: rootIndex{}, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(ctx)
	if !handler.hasFired() {
		t.Fatal("the unmatched-override line was never written, so the pass was never cancelled " +
			"and this scenario asserted nothing — either the override was matched after all or " +
			"the line has been reworded")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("reconcileSeries() with the stamp cancelled = %v, want an error unwrapping to "+
			"context.Canceled — a series whose episodes were rewritten but whose timestamp was "+
			"not is a library a client's \"has anything changed\" question would answer wrongly "+
			"about, so the pass has to fail rather than carry on", err)
	}
}

// TestScanRootTagsEveryLookalikeClaimant covers scenario 6: the collisions
// scanRoot returns are what Report.addUnmatched groups a lookalike's rows by,
// so a lookalike row missing from them is capped on its own and can leave its
// twin alone in the report (#458).
func TestScanRootTagsEveryLookalikeClaimant(t *testing.T) {
	t.Parallel()

	const (
		// combiningGraphemeJoiner is U+034F, which draws nothing and which no
		// filesystem folds away, so a name with it stays a second name on disk
		// that renders like the first.
		combiningGraphemeJoiner = string(rune(0x034F))

		// episodeTwin draws like episode, and sorts ahead of it on its plain
		// "u", so it is the slot's first claimant.
		episode     = "Dark/Season 01/02 - Lügen.mp4"
		episodeTwin = "Dark/Season 01/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4"
		// seriesTwin is the Fringe folder with the joiner appended.
		seriesTwin = "Fringe" + combiningGraphemeJoiner
		// cyrillicCap is "Сар" — U+0421, U+0430 and U+0440 — every letter
		// Cyrillic, drawing exactly like the Latin "Cap".
		cyrillicCap = string(rune(0x0421)) + string(rune(0x0430)) + string(rune(0x0440))
	)

	tests := []struct {
		name  string
		kind  library.Type
		files []string
		// want maps each lookalike row's raw Path to its Collision; the test
		// escapes the keys the way the rows' own Paths are. Nil means the
		// returned map must be nil.
		want map[string]naming.Collision
	}{
		{
			name: "a series root with an episode, a season-folder and a series-folder pair",
			kind: library.TypeSeries,
			files: []string{
				"Dark/Season 01/01 - Geheimnisse.mp4",
				episode,
				episodeTwin,
				"Lost/Season 01/01 - Absturz.mp4",
				// textsafe.RenderedName trims the leading space, so this folder draws like
				// "Season 01" while sorting ahead of it.
				"Lost/ Season 01/01 - Kopie.mp4",
				"Fringe/Season 01/01 - Pilot.mp4",
				seriesTwin + "/Season 01/01 - Pilot.mp4",
			},
			want: map[string]naming.Collision{
				episodeTwin: {Group: episodeTwin, Claimant: episodeTwin},
				episode:     {Group: episodeTwin, Claimant: episode},
				// Neither season folder carries a title, so the earlier name wins
				// the number and names the group.
				"Lost/Season 01/01 - Absturz.mp4":        {Group: "Lost/ Season 01", Claimant: "Lost/Season 01"},
				"Lost/ Season 01/01 - Kopie.mp4":         {Group: "Lost/ Season 01", Claimant: "Lost/ Season 01"},
				"Fringe/Season 01/01 - Pilot.mp4":        {Group: "Fringe", Claimant: "Fringe"},
				seriesTwin + "/Season 01/01 - Pilot.mp4": {Group: "Fringe", Claimant: seriesTwin},
			},
		},
		{
			// A Cyrillic title and its Latin twin loose in "1883", which the
			// folder's joiner twin withholds whole (#533). The Cyrillic row's
			// Path is the only one the script rule writes out, and it must still
			// be the key its collision is filed under.
			name: "a series root with a cross-script pair in a withheld folder of digits",
			kind: library.TypeSeries,
			files: []string{
				"1883/01 - Cap.mp4",
				"1883/01 - " + cyrillicCap + ".mp4",
				"1883" + combiningGraphemeJoiner + "/Season 1/01 - Pilot.mp4",
			},
			want: map[string]naming.Collision{
				"1883/01 - Cap.mp4":                 {Group: "1883", Claimant: "1883"},
				"1883/01 - " + cyrillicCap + ".mp4": {Group: "1883", Claimant: "1883"},
				"1883" + combiningGraphemeJoiner + "/Season 1/01 - Pilot.mp4": {
					Group: "1883", Claimant: "1883" + combiningGraphemeJoiner,
				},
			},
		},
		{
			// A movie root has no series plan and so nothing to group.
			name:  "a movie root",
			kind:  library.TypeMovie,
			files: []string{"Casablanca (1942).mp4"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned collisions map whole, the Path of
			// every unmatched row in tierLookalike against its keys, and whether
			// the map is nil.
			t.Parallel()

			root := t.TempDir()
			for _, relPath := range tc.files {
				full := filepath.Join(root, filepath.FromSlash(relPath))
				if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
					t.Fatalf("staging the folder of %s: %v", relPath, err)
				}
				if err := os.WriteFile(full, smallMP4(), 0o644); err != nil {
					t.Fatalf("staging %s: %v", relPath, err)
				}
			}

			db := liveIndex(t)
			lib := registeredRoot(t, db, "Bibliothek", tc.kind, root)
			s := scanningScanner(t, t.Context(), db, proberPrinting(t, cannedProbeDocument),
				storagetest.DiscardLogger())

			_, unmatched, collisions, err := s.scanRoot(t.Context(), lib, scanMode{}, map[string]struct{}{})
			if err != nil {
				t.Fatalf("scanRoot() = %v, want nil", err)
			}

			if tc.want == nil {
				if collisions != nil {
					t.Errorf("scanRoot() returned collisions %q for a movie root, want nil", collisions)
				}
				return
			}

			want := make(map[string]naming.Collision, len(tc.want))
			for raw, collision := range tc.want {
				want[textsafe.EscapeLookalikePath(raw)] = collision
			}
			if !maps.Equal(collisions, want) {
				t.Errorf("scanRoot() collisions = %q, want %q — each lookalike row's escaped Path names "+
					"the group it collided in and the claimant it stands or falls with", collisions, want)
			}

			lookalikes := 0
			for _, row := range unmatched {
				if unmatchedPriority(row.Reason) != tierLookalike {
					continue
				}
				lookalikes++
				if _, ok := collisions[row.Path]; !ok {
					t.Errorf("the lookalike row %q (%q) has no collision — the report cap would admit "+
						"or drop it apart from its twin", row.Path, row.Reason)
				}
			}
			if lookalikes != len(want) {
				t.Errorf("scanRoot() reported %d lookalike rows, want %d — the fixture no longer "+
					"stages the three pairs this scenario is about", lookalikes, len(want))
			}
		})
	}
}

// TestScanRootWritesAMovieRootsRowsInTheOrdinaryForm covers scenario 7: the
// walk charges a movie root's file paths at EscapeControlAndBidi's width
// rather than the lookalike width (#547), which holds only while nothing in a
// movie root's report is written in the lookalike form. A Latin film and its
// all-Cyrillic twin, and an untitled file under each name's folder, are what a
// series root would turn into lookalike rows; a movie root must not.
func TestScanRootWritesAMovieRootsRowsInTheOrdinaryForm(t *testing.T) {
	t.Parallel()

	const (
		// zeroWidthSpace is U+200B. Scrubbed ahead of the extension, it leaves
		// a name that is nothing but ".mp4", so the file is unmatched with
		// ReasonNoTitle, while on disk it is no dot-file the walk would skip.
		zeroWidthSpace = string(rune(0x200B))
		// cyrillicCap is "Сар", every letter Cyrillic, drawing like "Cap".
		cyrillicCap = string(rune(0x0421)) + string(rune(0x0430)) + string(rune(0x0440))
	)

	untitled := []string{
		"Cap/" + zeroWidthSpace + ".mp4",
		cyrillicCap + "/" + zeroWidthSpace + ".mp4",
	}
	files := append([]string{"Cap (2001).mp4", cyrillicCap + " (2001).mp4"}, untitled...)

	// The Cyrillic row is the one the two forms tell apart: the lookalike form
	// spells out every letter of a path with no Latin in it (#533), the
	// ordinary form only the zero-width space.
	cyrillicRow := untitled[1]
	if textsafe.EscapeLookalikePath(cyrillicRow) == textsafe.EscapeControlAndBidi(cyrillicRow) {
		t.Fatalf("EscapeLookalikePath(%q) equals its ordinary form, so this fixture cannot tell a "+
			"lookalike row from an ordinary one", cyrillicRow)
	}

	root := t.TempDir()
	for _, relPath := range files {
		full := filepath.Join(root, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("staging the folder of %s: %v", relPath, err)
		}
		if err := os.WriteFile(full, smallMP4(), 0o644); err != nil {
			t.Fatalf("staging %s: %v", relPath, err)
		}
	}

	db := liveIndex(t)
	lib := registeredRoot(t, db, "Filme", library.TypeMovie, root)
	s := scanningScanner(t, t.Context(), db, proberPrinting(t, cannedProbeDocument),
		storagetest.DiscardLogger())

	_, unmatched, _, err := s.scanRoot(t.Context(), lib, scanMode{}, map[string]struct{}{})
	if err != nil {
		t.Fatalf("scanRoot() = %v, want nil", err)
	}

	want := make(map[string]bool, len(untitled))
	for _, relPath := range untitled {
		want[textsafe.EscapeControlAndBidi(relPath)] = true
	}
	for _, row := range unmatched {
		if unmatchedPriority(row.Reason) == tierLookalike {
			t.Errorf("a movie root reported the lookalike row %q (%q) — the walk charged it at the "+
				"ordinary width, so its escaped copy is outside the byte budget", row.Path, row.Reason)
		}
		if row.Reason != naming.ReasonNoTitle {
			continue
		}
		if !want[row.Path] {
			t.Errorf("unmatched row Path = %q, want one of the ordinary forms %q — a movie root's "+
				"rows are written through EscapeControlAndBidi", row.Path, slices.Sorted(maps.Keys(want)))
		}
		delete(want, row.Path)
	}
	if len(want) != 0 {
		t.Errorf("scanRoot() reported no ReasonNoTitle row at %q — the fixture no longer stages the "+
			"untitled files this scenario is about", slices.Sorted(maps.Keys(want)))
	}
}
