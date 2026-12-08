// Tests for the cap reconcileSeries puts on one series folder: how many of a
// folder's files it will hand to a single naming.ParseSeries call, which ones,
// and what it reports about the rest.
//
// Package scanner, not scanner_test, and for the reason status_internal_test.go
// gives about its own subject. maxSeriesFolderFiles is unexported, and from
// outside the package the cap is reachable only through a real scan of a root
// holding more than five thousand indexed files. status_test.go does drive
// exactly that, because the end-to-end claim — the run completes and every
// capped row commits — is worth making against the real thing. What a scan
// cannot state cheaply is the arithmetic around the boundary: a folder one file
// short of the cap, a folder that fills it exactly, two folders where only one
// overflows, and the claim that a folder past the cap costs one report entry
// rather than one per file it dropped. Each of those is a separate branch, and
// each is one wrong comparison away from either losing a folder's files
// silently or producing the very flood the cap exists to prevent.
//
// The fixture is a synthetic `current` map of the shape the probe pass hands
// over — relative path to media_file row — and every path in it is a file lying
// directly in its series folder. naming.ParseSeries rejects such a file with
// ReasonNoSeasonFolder while still naming it, and that is what makes "which
// files reached the parser" observable from the outside: exactly one unmatched
// entry per path handed over, carrying that path, and none at all for a path
// that was dropped before the call. It also keeps the cap scenarios free of
// series, season and episode writes, so the index behind the Scanner is only
// there for the prune reconcileSeries ends with.
//
// Scenarios 10 through 12 are about loadRoot rather than the cap, and are
// here because loadRoot is what every scenario above calls between its two
// scans: it is unexported, it is the only thing that turns the index back
// into the rootIndex a second pass compares against, and #61 replaced its
// per-series season and episode queries with one by-library listing each,
// regrouped in Go. That regrouping is keyed on Season.SeriesID and
// Episode.MediaFileID, and a wrong key does not fail — it quietly hands one
// series another's seasons or drops every series but the last, which the
// scenarios above would not notice because each of them holds exactly one
// series folder. Scenario 12 is #233's own bound on loadRoot's read itself,
// rather than on anything reconcileSeries does with what it returns — it
// belongs beside 10 and 11 for the same reason they are here, not because it
// is about grouping.
//
// Scenarios 4 through 8 are the exception, and have to be: what they are
// about is the numbers a truncation leaves behind, so their episode files
// are named as episodes, backed by real media_file rows, and read back off
// the season and episode rows the pass wrote. Scenario 8's filler files are
// the one exception to the exception, the same synthetic, DB-less rows
// scenario 1 uses: "Extras" never parses as a season, so nothing about them
// needs a real row to stand in for.
//
// Scenarios:
//  1. every folder shape in the table — checks: the paths that reached
//     naming.ParseSeries per folder and their order, the folders carrying a
//     finding whose reason is ReasonSeriesFolderTruncated and the path each of
//     those findings carries, and the total number of findings, which is what
//     separates one entry per truncated folder from one per dropped file
//  2. two runs over one unchanged input keep the same files — checks: the path
//     and reason of every finding of the second run against the first, in order
//  3. the series cap is reachable below the walk cap — checks:
//     maxSeriesFolderFiles against maxWalkedFiles
//  4. a season any of the three truncations dropped cannot renumber the seasons
//     that survived — checks: the stored Season.Number and Season.NumberingMode of
//     every season the pass wrote, and each Episode.EpisodeNumber and
//     Episode.AbsoluteNumber below them
//  5. a file one of the three truncations excluded from the write queue does
//     not turn a different file's legitimate renumbering into a false
//     duplicate — checks: writeEpisodes' own reported finding is
//     ReasonEpisodeSlotHeld, not naming.ReasonDuplicateEpisode, and the
//     excluded file's row is untouched while the colliding file's is not (#268)
//  6. a shift only the ascending pass can resolve is written in full and
//     reported not at all — checks: that reconcileSeries returns no finding at
//     all for the second scan, and the stored Season.NumberingMode,
//     Episode.EpisodeNumber and Episode.AbsoluteNumber of every row the shift
//     moved (#268)
//  7. a slot's holder can also be a file this scan itself parsed and rejected
//     as a same-scan duplicate, not one it excluded — checks: both the loser
//     and the file its stale row then blocks, which wrote the same episode
//     number, report naming.ReasonDuplicateEpisode, never ReasonEpisodeSlotHeld,
//     and the loser's row is untouched (#268, #427)
//  8. the third exclusion cause, a series folder's own cap, is told apart
//     from a same-scan duplicate the same as the other two — checks: the
//     blocked file reports ReasonEpisodeSlotHeld and never
//     naming.ReasonDuplicateEpisode even though the excluded file stays in
//     current, and the excluded file's row is untouched (#268)
//  9. s.numberingOverrides reaches naming.ParseSeries keyed by library name
//     and series folder name — checks: the stored Season.NumberingMode and
//     Episode.EpisodeNumber/AbsoluteNumber for a season a configured override
//     applies to, that an override configured under a different library name
//     is left unapplied, that the inner key is the series folder rather than
//     the title parsed out of it, and LibrarySummary.AmbiguousSeasons with
//     and without the override that resolves the one season detection could
//     not classify
//  10. a root holding several series is loaded whole — checks: the folder names
//     index.series is keyed by and the Series.FolderName behind each, that
//     index.seasons holds one bucket per series carrying that series' own
//     season numbers and nothing else, the Season.SeriesID on every one of
//     them, and the Episode.SeriesID, SeasonID, SeasonNumber and EpisodeNumber
//     index.episodes holds against every file of every series, keyed by
//     MediaFileID (#61)
//  11. a root nothing has scanned yet loads as an empty index — checks:
//     loadRoot's error and the length of index.files, index.series,
//     index.seasons and index.episodes
//  12. an index already holding maxIndexedFiles rows still loads whole, and
//     one row past that is refused rather than partially read, and stays
//     refused on a second call — checks: loadRoot's error and index.files at
//     the boundary, the zero rootIndex returned past it, and errors.Is
//     against errRootIndexTooLarge on both the first and a repeated call (#233)
//  13. a series folder that blocks more files on a held episode slot than
//     maxEpisodeSlotHeldFindings will report individually folds them into
//     one folder-named finding instead of one per file — checks: at the cap,
//     every blocked file still reports its own ReasonEpisodeSlotHeld finding
//     and no ReasonEpisodeSlotHeldTruncated finding appears; one file past
//     it, every individual ReasonEpisodeSlotHeld finding is gone and exactly
//     one ReasonEpisodeSlotHeldTruncated finding, naming the folder, stands
//     in their place; and the total finding count matches either shape
//     exactly, with nothing else mixed in (#298)
//  14. a slot's holder can also be a file naming.ParseSeries itself rejected
//     for losing a naming.ReasonDuplicateSeasonFolder claim, not only for
//     losing naming.ReasonDuplicateEpisode's own per-parse check — checks:
//     the losing folder's file reports naming.ReasonDuplicateSeasonFolder,
//     and the file its stale row then blocks, which wrote the same episode
//     number, reports naming.ReasonDuplicateEpisode, never
//     ReasonEpisodeSlotHeld (#299, #427)
//  15. one writeEpisodes stall batch can carry two blocked files that resolve
//     to different reasons, exercising the discriminator's per-item nature
//     rather than a per-batch shortcut — checks: in one reconcileSeries call
//     over one series folder, a file a truncation excluded reports
//     ReasonEpisodeSlotHeld and a file blocked by a same-scan duplicate's
//     loser that wrote the same number reports naming.ReasonDuplicateEpisode,
//     both out of the very same final stall (#299, #427)
//  16. a configured numbering override that never matched a folder or a
//     season during a scan is logged once per entry, and one that did match
//     logs nothing — checks: a series-level override naming a folder this
//     scan never found logs "matched no series folder" naming that series
//     and no "matched no season" line; a season-level override naming a
//     season its own series does not have logs "matched no season" naming
//     that series and season and no "matched no series folder" line; an
//     override that matches both logs neither (#306); and a season-level
//     override naming a season this scan withheld — by lookalike season
//     folders or by every slot being withheld — logs no "matched no season"
//     line for it (#461)
//  17. two series folders whose names render the same — a composed and a
//     decomposed (NFC/NFD) spelling of "Die Anfänge" — are withheld whole
//     rather than indexed as two series (#414) — checks: on a first scan, the
//     exact findings, every file of both spellings under
//     naming.ReasonConfusableSeriesFolder in path order, and that no series
//     row is written; on a rescan that adds the decomposed twin to an indexed
//     composed series, the exact findings, the composed files now under
//     ReasonConfusableSeriesFolderIndexed and the twin's under the base reason,
//     and the series' ID and every episode's ID left unchanged; once the twin
//     is gone again, no findings and the same series and episode IDs; an
//     unrelated series in the same root written exactly as it would be alone;
//     and that a numbering override keyed by either withheld spelling logs no
//     "matched no series folder" or "matched no season" line, while one naming
//     a folder that does not exist still does
//  18. a lookalike claimant whose stale row sits in a slot this scan's
//     renumber moved a sibling into blocks that sibling rather than
//     duplicating it — checks: the twin reports naming.ReasonConfusableEpisode,
//     the indexed claimant ReasonConfusableEpisodeIndexed, the renumbered
//     sibling ReasonEpisodeSlotHeld and never naming.ReasonDuplicateEpisode,
//     and every stored season and episode row is the first scan's (#427)
//  19. the same for a holder that lost naming.ReasonDuplicateEpisode's own
//     per-parse check — checks: the loser reports naming.ReasonDuplicateEpisode,
//     the renumbered sibling ReasonEpisodeSlotHeld, and the stored season 2
//     rows, with the winner written to the free slot (#427)
//  20. in an absolute season, where a row's stored EpisodeNumber differs from
//     the number it was written with, a genuine same-scan duplicate is still
//     reported as one — checks: both files writing 5 report
//     naming.ReasonDuplicateEpisode, and the stored rows are the first scan's
//     (#427)
//  21. the same as 18 for a holder that lost a
//     naming.ReasonDuplicateSeasonFolder claim and wrote a different number
//     than the file it blocks — checks: both losing-folder files report
//     naming.ReasonDuplicateSeasonFolder, the blocked file
//     ReasonEpisodeSlotHeld, and the stored season 2 mode and episode rows
//     (#427); an unchanged third pass gives the same findings and rows, a
//     fixed point rather than a pending write, and a fourth with the blocked
//     file gone gives no findings and the first scan's absolute season (#467)
//  22. episodeWritten reads the number as written off an episode row —
//     checks: its return value for a row with an AbsoluteNumber and for one
//     without
//  23. a #427 cascade — a withheld lookalike's stale row blocking the sibling
//     below it, whose own unmoved row blocks the next — is bounded per folder
//     and then per root (#464) — checks: the exact findings of the second
//     reconcileSeries for one folder one file past maxEpisodeSlotHeldFindings
//     (its ReasonEpisodeSlotHeldTruncated, no individual ReasonEpisodeSlotHeld,
//     no ReasonEpisodeSlotHeldRootTruncated, both lookalike findings intact);
//     for three folders of twenty (the first maxRootEpisodeSlotHeldFindings
//     slot-held entries in folder and path order, then exactly one
//     ReasonEpisodeSlotHeldRootTruncated naming the third folder); and for
//     twenty, twenty and ten (all fifty individually, no stand-in); plus the
//     WARN line's level, library, findings and limit attributes when the
//     root cap trips and its absence when it does not
//  24. the per-root bound does not grow with the number of folders, and a
//     folder's own aggregate counts against it — checks: the exact findings
//     for three and for six folders of twenty blocked files each, which are
//     the same maxRootEpisodeSlotHeldFindings entries plus one
//     ReasonEpisodeSlotHeldRootTruncated naming the third folder; for fifty
//     folders of one blocked file and a last folder past
//     maxEpisodeSlotHeldFindings, the fifty individual entries and a stand-in
//     naming that last folder in place of its own dropped
//     ReasonEpisodeSlotHeldTruncated; and the findings attribute of the WARN
//     line in each case, which counts every slot-held entry, kept or not
//  25. two lookalike claimants of one written slot that each back an episode
//     row of their own, after a renumber wrote the second one a slot above
//     the first, are both reported as indexed (#436) — checks: after the pass
//     that writes the twin, the exact findings and that the twin backs
//     episode 4; after the pass that brings the original back, the exact
//     findings, ReasonConfusableEpisodeIndexed for both claimants and
//     ReasonEpisodeSlotHeld for the sibling the original's row blocks, and
//     each claimant's stored Episode.SeasonNumber, EpisodeNumber and
//     AbsoluteNumber
//  26. two lookalike series folders that are both past maxSeriesFolderFiles
//     — a composed and a decomposed "Die Anfänge", and "Dark" beside "Dark"
//     plus a zero-width space — each keep a truncation row that reads apart
//     from the other's once dedupeFindings is handed the plan's withheld set
//     (#444) — checks: plan.withheld holds both folders, plan.findings carries
//     both ReasonSeriesFolderTruncated rows under their raw folder names in
//     folder order, and after reconcileSeries and dedupeFindings the two
//     truncation rows' escaped paths, their order, and that they differ
//  27. seriesPlan.withheldFolders hands over the plan's withheld set and is
//     safe on a nil plan — checks: the returned map is nil for a nil
//     *seriesPlan and for a plan that withheld nothing, and holds exactly
//     the plan's withheld folders otherwise
//  28. an index whose stored relative paths spell exactly maxIndexedBytes of
//     UTF-8 still loads whole, one more short path past that is refused
//     rather than partially read, and stays refused on a second call, all far
//     below maxIndexedFiles' row count — checks: loadRoot's error and
//     index.files at the boundary, the zero rootIndex returned past it, and
//     errors.Is against errRootIndexTooLarge on both the first and a repeated
//     call; the paths are multibyte so a bound that counted runes rather than
//     bytes would wrongly load the over-cap index (#524)
//  29. a cancelled scan stops reconcileSeries' folder loop before its next
//     naming.ParseSeries call rather than parsing every series folder on the
//     way to an error nothing will use (#511) — checks: how many times the
//     loop polled the context's Err, that the error returned is
//     context.Canceled, that no findings are returned, the series folders the
//     plan recorded lookalike collisions for, the folder names of the series
//     rows stored and the episode count below each, and that
//     LibrarySummary.AmbiguousSeasons is left unset
//  30. an index over maxIndexedBytes only because of tombstones younger than
//     mediaFileReapAfter has its oldest tombstones reaped until it fits, and
//     loads rather than being refused for thirty days; one whose live rows
//     alone are over is still refused and reaps nothing (#376) — checks:
//     loadRoot's error, that the oldest tombstone is absent from index.byPath
//     and that MediaFiles().Get answers ErrNotFound for it, that the two newer
//     ones are in index.byPath with DeletedAt set, and len(index.files); then
//     errors.Is against errRootIndexTooLarge, the zero rootIndex, and the
//     DeletedAt of both remaining tombstones read back from the index
//  31. that early reap passes over every tombstone the walk found present
//     again, as a statted file or a retained path, and takes the next one
//     instead — checks: loadRoot's error, the two walked tombstones in
//     index.byPath with DeletedAt set, and the unwalked one's absence from
//     index.byPath and ErrNotFound from MediaFiles().Get
//
// Out of scope:
//   - How the numbering rules themselves resolve, which is internal/naming's
//     subject and numbering_test.go's scenario 9. What scenario 4 adds is the
//     wiring: that reconcileSeries tells the parser its file list is incomplete,
//     for any of the three reasons it can be — its own folder cap, a truncated
//     walk, or a subtree the walk pruned — and that the answer reaches the
//     index. What scenario 9 adds is the numbering override's own wiring, the
//     same way: which mode wins, for a series and for a season, is
//     numbering_test.go's scenario 10, not this file's.
//   - The rows a capped scan writes and the state it finishes in, which
//     status_test.go drives end to end against a real root.
//   - The walk's own cap, maxWalkedFiles, and what a truncated walk then leaves
//     in the index. status_test.go's scenario 9 drives that end to end, at its
//     real two-hundred-thousand-entry scale. What scenario 3 adds from this side
//     is the one thing about it that regresses silently here: that the walk's
//     cap stays above the cap this file is about, since a walk stopping first
//     would make every scenario above unreachable by a real scan.
//   - That a cancelled pass also skips the updated_at Touch and the prune that
//     close reconcileSeries. Both follow from scenario 29's early return, which
//     that scenario pins through LibrarySummary.AmbiguousSeasons being written
//     after them, and are not asserted row by row.
package scanner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// seriesFilePath is where the nth synthetic file of a folder lies.
//
// Zero-padded to five digits, which is wider than any count here, so that the
// lexicographic order of the paths is also their numeric one. Every claim in
// this file about "the first n files" is a claim about path order, and a
// fixture whose two orders disagreed could not tell a cap that kept the first n
// from one that kept whichever n a map happened to yield.
func seriesFilePath(folder string, n int) string {
	return fmt.Sprintf("%s/%05d.mp4", folder, n)
}

// seriesFolders builds the map the probe pass hands reconcileSeries: one entry
// per file, keyed by its path below the root.
//
// sizes says how many files lie directly under each folder. Nothing below the
// key is read by the code under test — the grouping works off the paths alone —
// but the rows are filled in anyway, because a fixture that only half exists is
// a fixture the next scenario cannot reuse.
func seriesFolders(libraryID string, sizes map[string]int) map[string]library.MediaFile {
	total := 0
	for _, size := range sizes {
		total += size
	}

	current := make(map[string]library.MediaFile, total)
	for folder, size := range sizes {
		for n := range size {
			relPath := seriesFilePath(folder, n)
			current[relPath] = library.MediaFile{
				ID:           fmt.Sprintf("media-%s-%05d", folder, n),
				LibraryID:    libraryID,
				RelativePath: relPath,
			}
		}
	}
	return current
}

// reconciler builds a Scanner over a real index and returns it with a series
// root already stored.
//
// SQLite is embedded, so this is the real driver against a real file, the same
// choice scanner_test.go's openIndex makes and for the same reason. Every cap
// scenario needs it for one call regardless of what it writes: reconcileSeries
// ends with a prune, which deletes the season and series rows nothing points
// at, and a nil index would panic on the way out rather than stub the call.
//
// The Scanner is built as a struct literal rather than through New, because
// reconcileSeries reads exactly two of its fields and New would additionally
// demand a Prober and an extension list that nothing here would ever consult.
func reconciler(t *testing.T) (*Scanner, library.Library) {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: logger,
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})

	roots, err := db.Libraries().Sync(t.Context(), []library.Library{
		{Name: "Serien", Type: library.TypeSeries, Path: t.TempDir()},
	})
	if err != nil {
		t.Fatalf("seeding the series root: %v", err)
	}
	return &Scanner{db: db, logger: logger}, roots[0]
}

// reconcile runs one pass over a synthetic library whose walk completed and
// pruned nothing, and returns what it could not place. This is every scenario
// about the cap: a walk that reached the end of the root and skipped no
// subtree under it is what leaves the folder's own cap as the only thing that
// can have cut anything.
func reconcile(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile) []finding {
	t.Helper()

	return reconcileWalk(t, s, lib, current, false, false, nil)
}

// reconcileWalk runs one pass over a synthetic library, saying whether the walk
// that produced it stopped short of the whole mount, whether it instead ran to
// that end but spent its pruned-byte budget along the way, and which subtrees,
// if any, it skipped rather than enumerated.
//
// Separate from reconcile because neither is one of the cap scenarios' own
// business — they are about a bound this package applies to a complete file
// list — while scenario 4 needs every answer over one fixture, since any of
// the four is enough on its own to make a folder's file list an incomplete
// account of the series.
func reconcileWalk(
	t *testing.T,
	s *Scanner,
	lib library.Library,
	current map[string]library.MediaFile,
	walkTruncated bool,
	prunedIncomplete bool,
	skipped skippedPrefixes,
) []finding {
	t.Helper()

	// An empty rootIndex makes this a first scan every time: nothing counts as
	// already stored, so every season and episode this pass finds is written
	// rather than compared away and dropped.
	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: walkTruncated, prunedIncomplete: prunedIncomplete}, skippedSet: skipped, index: rootIndex{},
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: rootIndex{}, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(t.Context())
	if err != nil {
		t.Fatalf("reconcileSeries over %d files: %v", len(current), err)
	}
	return findings
}

// handedOver returns the paths that reached naming.ParseSeries, grouped by the
// folder they lie under and left in the order the findings arrived.
//
// Every fixture path in this file is a file directly inside its series folder,
// which the parser rejects by name — so a ReasonNoSeasonFolder finding is the
// receipt for one path having been handed over, and the absence of one is the
// receipt for it having been dropped before the call.
func handedOver(findings []finding) map[string][]string {
	reached := make(map[string][]string)
	for _, item := range findings {
		if item.reason != naming.ReasonNoSeasonFolder {
			continue
		}
		folder, _, nested := strings.Cut(item.path, "/")
		if !nested {
			continue
		}
		reached[folder] = append(reached[folder], item.path)
	}
	return reached
}

// truncatedFolders returns the path of every truncation finding, in the order
// the findings arrived.
func truncatedFolders(findings []finding) []string {
	var folders []string
	for _, item := range findings {
		if item.reason == ReasonSeriesFolderTruncated {
			folders = append(folders, item.path)
		}
	}
	return folders
}

// TestReconcileSeriesFolderCap covers the bound on one series folder's
// contribution to a single parse. See scenario 1 in the file header.
func TestReconcileSeriesFolderCap(t *testing.T) {
	t.Parallel()

	// Restated as an expression of maxSeriesFolderFiles rather than as the
	// literal 5000, because these rows are about the arithmetic around the
	// boundary and not about where the boundary sits. Named limit rather than
	// cap, which is a builtin the rows would otherwise shadow.
	const limit = maxSeriesFolderFiles

	tests := []struct {
		name string
		// folders is how many files lie directly under each series folder.
		folders map[string]int
		// wantTruncated is the folder named by each truncation finding, in the
		// order the findings are expected to arrive.
		wantTruncated []string
		// wantHandedOver is how many of each folder's files are expected to
		// reach naming.ParseSeries. They must be that folder's first, by path.
		wantHandedOver map[string]int
	}{
		{
			name:           "an ordinary folder is handed over whole",
			folders:        map[string]int{"Dark": 3},
			wantTruncated:  nil,
			wantHandedOver: map[string]int{"Dark": 3},
		},
		{
			// One below the boundary, so that the cap is the one the constant
			// declares rather than an off-by-one of its own.
			name:           "a folder one file short of the cap is handed over whole",
			folders:        map[string]int{"Dark": limit - 1},
			wantTruncated:  nil,
			wantHandedOver: map[string]int{"Dark": limit - 1},
		},
		{
			// Nothing was dropped, so nothing is reported. A folder that filled
			// the cap exactly and reported itself would tell a household that
			// part of a complete series is missing from its library.
			name:           "a folder that fills the cap exactly is handed over whole and not reported",
			folders:        map[string]int{"Dark": limit},
			wantTruncated:  nil,
			wantHandedOver: map[string]int{"Dark": limit},
		},
		{
			name:           "a folder one file past the cap keeps its first 5,000 and is reported once",
			folders:        map[string]int{"Dark": limit + 1},
			wantTruncated:  []string{"Dark"},
			wantHandedOver: map[string]int{"Dark": limit},
		},
		{
			// The shape #51 was opened for: a folder holding far more files than
			// one parse will take, where the count of dropped files is what a
			// naive report would multiply itself by.
			name:           "a folder far past the cap still hands over exactly 5,000 and is reported once",
			folders:        map[string]int{"Dark": limit + 120},
			wantTruncated:  []string{"Dark"},
			wantHandedOver: map[string]int{"Dark": limit},
		},
		{
			// The cap is per folder, not per root. A pathological folder must not
			// cost its neighbours the files they were going to be numbered from.
			name:           "only the folder past the cap is truncated",
			folders:        map[string]int{"Dark": limit + 3, "Babylon Berlin": 4},
			wantTruncated:  []string{"Dark"},
			wantHandedOver: map[string]int{"Dark": limit, "Babylon Berlin": 4},
		},
		{
			// Two truncation findings, in folder order rather than in whatever
			// order a map yielded — which is what makes two scans of one
			// unchanged library produce the same report.
			name:           "two folders past the cap are each reported once, in folder order",
			folders:        map[string]int{"Tatort": limit + 2, "Dark": limit + 2},
			wantTruncated:  []string{"Dark", "Tatort"},
			wantHandedOver: map[string]int{"Dark": limit, "Tatort": limit},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the path of every ReasonSeriesFolderTruncated
			// finding and their order, the paths handed to naming.ParseSeries per
			// folder and their order, and len(findings).
			t.Parallel()

			s, lib := reconciler(t)
			findings := reconcile(t, s, lib, seriesFolders(lib.ID, tc.folders))

			if got := truncatedFolders(findings); !slices.Equal(got, tc.wantTruncated) {
				t.Errorf("the folders reported as truncated are %v, want %v — this entry is the "+
					"only thing that tells a household part of a series folder was left out of "+
					"this scan", got, tc.wantTruncated)
			}

			reached := handedOver(findings)
			for folder, want := range tc.wantHandedOver {
				got := reached[folder]
				if len(got) != want {
					t.Errorf("%d of %q's files reached naming.ParseSeries, want %d — over the cap "+
						"is a folder that could take the process down with it, under it is a "+
						"series the household is silently missing episodes of",
						len(got), folder, want)
					continue
				}
				// The kept files have to be the folder's first by path, on every
				// run: a cap that kept an arbitrary subset would give two scans of
				// one unchanged library two different libraries.
				for i := range want {
					if wantPath := seriesFilePath(folder, i); got[i] != wantPath {
						t.Errorf("the file at position %d of %q's parse is %q, want %q — the files "+
							"kept are the folder's first, in path order", i, folder, got[i], wantPath)
						break
					}
				}
			}

			// One entry per truncated folder and one per file handed over, and
			// nothing else. A cap that reported each dropped file would pass every
			// assertion above and still be the flood it exists to prevent.
			wantFindings := len(tc.wantTruncated)
			for _, handed := range tc.wantHandedOver {
				wantFindings += handed
			}
			if len(findings) != wantFindings {
				t.Errorf("the pass produced %d findings, want %d — a truncated folder costs one "+
					"report entry, not one per file it dropped", len(findings), wantFindings)
			}
		})
	}
}

// TestReconcileSeriesFolderCapIsDeterministic checks that a pathological root
// truncates to the same files twice. See scenario 2 in the file header.
func TestReconcileSeriesFolderCapIsDeterministic(t *testing.T) {
	// Attributes checked: the path and reason of every finding of the second
	// pass, against the first, in order.
	t.Parallel()

	// Two passes inside one process rather than two scans across two, which is
	// what makes this falsifiable at all: Go randomises map iteration order per
	// range statement, so a grouping loop that read `current` directly would
	// keep a different five thousand files here on the second pass than on the
	// first. Sorting the paths up front is the whole of what stops it, and
	// nothing else in the suite would notice its removal.
	s, lib := reconciler(t)
	current := seriesFolders(lib.ID, map[string]int{
		"Dark":           maxSeriesFolderFiles + 120,
		"Babylon Berlin": 7,
	})

	first := reconcile(t, s, lib, current)
	second := reconcile(t, s, lib, current)

	if len(first) != len(second) {
		t.Fatalf("the two passes produced %d and %d findings over one unchanged library — a "+
			"rescan that nothing prompted must not change what the household is told is missing",
			len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("finding %d is {%q, %q} on the first pass and {%q, %q} on the second — which "+
				"files survive the cap has to be the same every time, or a rescan silently swaps "+
				"one part of a series for another", i, first[i].path, first[i].reason,
				second[i].path, second[i].reason)
		}
	}
}

// TestSeriesFolderCapIsReachable checks that the two bounds #51 introduced
// compose. See scenario 3 in the file header.
func TestSeriesFolderCapIsReachable(t *testing.T) {
	// Attributes checked: maxSeriesFolderFiles against maxWalkedFiles.
	t.Parallel()

	// The two caps are chosen independently, in different files, against
	// different costs — one bounds a whole root's walk, the other one call into
	// internal/naming. Nothing but this connects them, and the connection is
	// load-bearing: a walk that stopped at or below the series cap would mean no
	// folder could ever reach maxSeriesFolderFiles, turning the grouping cap and
	// its report entry into code no scan can execute. That regression compiles,
	// passes every other test in this package, and shows up only as a library
	// that quietly stops at the walk bound instead.
	if maxSeriesFolderFiles >= maxWalkedFiles {
		t.Errorf("maxSeriesFolderFiles = %d and maxWalkedFiles = %d — the walk stops first, so "+
			"the series folder cap can never be reached and every scenario above tests a branch "+
			"no real scan takes", maxSeriesFolderFiles, maxWalkedFiles)
	}
}

// seasonEpisodes adds one season folder's files to a synthetic library, each
// with a real media_file row behind it.
//
// The other fixtures in this file are content-free, because nothing that reaches
// the parser in the cap scenarios is ever numbered. These files are. They become
// episode rows, an episode row references a media_file the index actually holds,
// and the identifier it holds has to be the one the index minted rather than one
// this file made up.
func seasonEpisodes(
	t *testing.T,
	s *Scanner,
	lib library.Library,
	current map[string]library.MediaFile,
	folder string,
	numbers ...int,
) {
	t.Helper()

	for _, number := range numbers {
		relPath := fmt.Sprintf("%s/%02d - Folge.mp4", folder, number)
		stored, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID:    lib.ID,
			RelativePath: relPath,
			Playable:     true,
		})
		if err != nil {
			t.Fatalf("seeding %q: %v", relPath, err)
		}
		current[relPath] = stored
	}
}

// storedSeasonWant is one season row a pass is expected to have left behind.
type storedSeasonWant struct {
	// number is the season number the row is expected to carry.
	number int
	// mode is the numbering mode stored against it: the season's own record of
	// how its episode numbers were read, which a relabelled season's rows can
	// disagree with (see storedEpisodeWant.absolute).
	mode library.NumberingMode
	// episodes are the episode rows below it, in stored order.
	episodes []storedEpisodeWant
}

// storedEpisodeWant is one episode row below such a season.
type storedEpisodeWant struct {
	// number is the season-relative number the index stores and a client plays
	// in order of.
	number int
	// absolute is the number the file was actually named with, kept when its
	// folder was read as an absolute count. A season row relabelled by a
	// winning folder can still sit above rows that carry one (#333, #467).
	absolute *int
}

// checkStoredSeasons reads back the seasons and episodes one pass wrote and
// compares them against a scenario's expectation.
//
// Read from the index rather than from what reconcileSeries returned, because
// the return value is the report — the numbers are only observable as rows, and
// a number resolved correctly and then written to the wrong row is the same
// wrong library either way.
func checkStoredSeasons(t *testing.T, s *Scanner, lib library.Library, want []storedSeasonWant) {
	t.Helper()

	series, err := s.db.Series().List(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("listing the series: %v", err)
	}
	if len(series) != 1 {
		t.Fatalf("the pass wrote %d series rows, want 1 — every file in this scenario lies under "+
			"one series folder", len(series))
	}

	checkSeriesSeasons(t, s, series[0].ID, series[0].FolderName, want)
}

// checkStoredSeasonsForFolder is checkStoredSeasons for a scenario with more
// than one series folder in play at once, where "the pass wrote 1 series
// row" is not the claim being made — it selects the one named folderName out
// of however many the pass wrote, rather than assuming there is only one to
// find.
func checkStoredSeasonsForFolder(t *testing.T, s *Scanner, lib library.Library, folderName string, want []storedSeasonWant) {
	t.Helper()

	series, err := s.db.Series().List(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("listing the series: %v", err)
	}
	i := slices.IndexFunc(series, func(sr library.Series) bool { return sr.FolderName == folderName })
	if i == -1 {
		names := make([]string, len(series))
		for j, sr := range series {
			names[j] = sr.FolderName
		}
		t.Fatalf("the pass wrote series folders %v, want %q among them", names, folderName)
	}

	checkSeriesSeasons(t, s, series[i].ID, folderName, want)
}

// checkSeriesSeasons reads back the seasons and episodes one series row
// holds and compares them against a scenario's expectation. The shared body
// checkStoredSeasons and checkStoredSeasonsForFolder both call once they have
// settled, between them, which series row this check is about.
func checkSeriesSeasons(t *testing.T, s *Scanner, seriesID, seriesLabel string, want []storedSeasonWant) {
	t.Helper()

	seasons, err := s.db.Seasons().ListBySeries(t.Context(), seriesID)
	if err != nil {
		t.Fatalf("listing %q's seasons: %v", seriesLabel, err)
	}
	if len(seasons) != len(want) {
		numbers := make([]int, 0, len(seasons))
		for _, season := range seasons {
			numbers = append(numbers, season.Number)
		}
		t.Fatalf("the pass wrote %q seasons %v, want %d of them — a season whose files never "+
			"reached the parser has no row, and one whose files did has to have one",
			seriesLabel, numbers, len(want))
	}

	// Compared by position rather than by number: season_repo orders by
	// Number and episode_repo by EpisodeNumber, so the stored order already is
	// the expectation's order.
	for i, wantSeason := range want {
		gotSeason := seasons[i]

		if gotSeason.Number != wantSeason.number {
			t.Errorf("%q season row %d is number %d, want %d — the rows come back ascending, so "+
				"a different number here is a different season entirely",
				seriesLabel, i, gotSeason.Number, wantSeason.number)
			continue
		}
		if gotSeason.NumberingMode != wantSeason.mode {
			t.Errorf("%q season %d NumberingMode = %q, want %q — this is the only thing the "+
				"index records about how the numbers below it were read, and the only warning a "+
				"household gets that they may be wrong",
				seriesLabel, wantSeason.number, gotSeason.NumberingMode, wantSeason.mode)
		}

		episodes, err := episodesOfSeason(t.Context(), s, gotSeason)
		if err != nil {
			t.Fatalf("listing %q season %d's episodes: %v", seriesLabel, wantSeason.number, err)
		}
		if len(episodes) != len(wantSeason.episodes) {
			t.Errorf("%q season %d has %d episode rows, want %d",
				seriesLabel, wantSeason.number, len(episodes), len(wantSeason.episodes))
			continue
		}

		for j, wantEpisode := range wantSeason.episodes {
			gotEpisode := episodes[j]

			if gotEpisode.EpisodeNumber != wantEpisode.number {
				t.Errorf("%q season %d episode row %d is numbered %d, want %d — this is the "+
					"number the household sees and the slot the next episode is played from, and "+
					"it is persisted, so nothing downstream can tell a wrong one from a library "+
					"that was named that way", seriesLabel, wantSeason.number, j,
					gotEpisode.EpisodeNumber, wantEpisode.number)
			}
			if !samePtr(gotEpisode.AbsoluteNumber, wantEpisode.absolute) {
				t.Errorf("%q season %d episode row %d has AbsoluteNumber %s, want %s — it is "+
					"kept only for a season read as an absolute count, and it is the only record "+
					"left of the number the file itself carried", seriesLabel, wantSeason.number, j,
					showNumber(gotEpisode.AbsoluteNumber), showNumber(wantEpisode.absolute))
			}
		}
	}
}

// showNumber renders an optional number for a failure message, since a bare
// pointer would print an address.
func showNumber(n *int) string {
	if n == nil {
		return "nil"
	}
	return fmt.Sprint(*n)
}

// TestReconcileSeriesTruncatedAnchor covers what a truncation must not cost the
// seasons it did not touch. See scenario 4 in the file header.
//
// The fixture is #230's own worked example, extended by #267 to cover its own
// third cause and by #295 to cover its fourth. Under one series folder the
// paths sort "Extras/…", "Season 1/…", "Season 10/…", "Season 2/…" — the cut
// is lexical and the seasons are numeric, so season 2 is dropped in full
// while season 10, which is numerically later and was never in any trouble,
// arrives intact. Season 10's files are numbered 7 and 8, which continue
// season 2's count. Chain the anchor forward without season 2 and they
// continue season 1's instead, and the household is shown episodes 4 and 5
// of a season it has all of.
func TestReconcileSeriesTruncatedAnchor(t *testing.T) {
	t.Parallel()

	// Named limit rather than cap, which is a builtin the rows would otherwise
	// shadow, and derived from the constant so that these rows stay about the
	// arithmetic rather than about where the boundary sits.
	const limit = maxSeriesFolderFiles

	tests := []struct {
		name string
		// filler is how many files lie under "Dark/Extras". They sort before
		// every season folder and the parser refuses them by name, so they are
		// pure weight: they are what pushes the folder past the cap without
		// contributing an episode to number.
		filler int
		// seasonTwo is whether the anchor season is in the handed-over map at
		// all — the difference between a season a truncation cut away and one a
		// walk that stopped short never reached.
		seasonTwo bool
		// walkTruncated is the pass's walked.truncated.
		walkTruncated bool
		// prunedIncomplete is the pass's walked.prunedIncomplete — a fourth way
		// for season two to be missing from current, distinct from the other
		// three: the walk ran to its own end and never even recorded season two
		// as skipped, because its own maxPrunedBytes budget was already spent by
		// the time it got there. #295's gap is exactly this case with skipped left empty: a
		// season invisible to both current and skipped at once.
		prunedIncomplete bool
		// skipped is scanRoot's own skippedSet, the interior directories a walk
		// pruned rather than enumerated — a third way for season two to be
		// missing from current, distinct from both seasonTwo=false above and
		// walkTruncated: the walk otherwise ran to completion, and it is a
		// specific subtree named as skipped rather than the whole root.
		skipped skippedPrefixes
		// wantTruncated is the folder named by each truncation finding.
		wantTruncated []string
		// want is the season and episode rows the pass is expected to leave.
		want []storedSeasonWant
	}{
		{
			// The control, and the reason the two rows below are about the flag
			// rather than about anything else: this folder is handed over whole,
			// with the same seasons 1 and 10 and nothing between them, and here
			// they genuinely are one absolute count. The anchor chain is what
			// arrives at that, and it is not to be lost.
			name:          "a folder handed over whole still chains the anchor forward",
			filler:        0,
			seasonTwo:     false,
			walkTruncated: false,
			wantTruncated: nil,
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAbsolute,
					episodes: []storedEpisodeWant{
						{number: 4, absolute: ptrTo(7)},
						{number: 5, absolute: ptrTo(8)},
					},
				},
			},
		},
		{
			// The filler fills the cap to five short of it, so the three files of
			// season 1 and the two of season 10 fill it exactly and every file of
			// season 2 falls past the cut. Season 2 having no row at all is the
			// receipt for that: it is in the index and it did not reach the parser.
			name:          "a season the folder's own cap cut away cannot renumber the season that survived",
			filler:        limit - 5,
			seasonTwo:     true,
			walkTruncated: false,
			wantTruncated: []string{"Dark"},
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []storedEpisodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
		{
			// The same fixture as the control, one flag apart. A walk that
			// stopped short drops files from the map before this function's own
			// cap logic ever runs, and non-deterministically, so a folder well
			// under the cap is no evidence that the folder is all there.
			name:          "a season a truncated walk never reached cannot renumber it either",
			filler:        0,
			seasonTwo:     false,
			walkTruncated: true,
			// Nothing to report at folder level: the walk's own truncation entry
			// belongs to scanRoot, which reconcileWalk never exercises, so this
			// pass stays silent about a cut it did not itself make.
			wantTruncated: nil,
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []storedEpisodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
		{
			// #267: the walk ran to completion and season 2's own files never
			// tripped the folder cap — it is simply absent from current because
			// scanRoot pruned it as an interior directory it could not read.
			// Nothing about that reaches cappedFolders or walkTruncated, so
			// skippedFolders is the only thing standing between this fixture
			// and the same wrong-anchor corruption the cap and the
			// truncated-walk rows above are already proven safe from.
			name:          "a season a skipped subtree hid cannot renumber it either",
			filler:        0,
			seasonTwo:     false,
			walkTruncated: false,
			skipped:       skippedPrefixes{"Dark/Season 2": {}},
			// Nothing to report at folder level: skipSubtree's own finding
			// belongs to the walk, which reconcileWalk never exercises, and a
			// skip is not a ReasonSeriesFolderTruncated cause the way the cap is.
			wantTruncated: nil,
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []storedEpisodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
		{
			// #295: the walk ran to completion and never even recorded season
			// 2 as skipped, because chargePruned's own maxPrunedBytes budget
			// was already spent — by an unrelated flood elsewhere in the root,
			// enumerated before season 2 ever came up — by the time the walk
			// tried to prune it. skipped is deliberately left nil here, unlike
			// the case above: that is the gap itself, not a simplification of
			// it. Without reconcileSeries taking prunedIncomplete directly,
			// nothing distinguishes this fixture from the control at the top
			// of this table, and season 10 would wrongly chain off season 1's
			// anchor and resolve absolute — the exact corruption this whole
			// test proves every other cause safe from.
			name:             "a season pruned after the budget ran out cannot renumber it either, even absent from skipped",
			filler:           0,
			seasonTwo:        false,
			walkTruncated:    false,
			prunedIncomplete: true,
			skipped:          nil,
			wantTruncated:    nil,
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []storedEpisodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
		{
			// The exact-match shape skippedPrefixes' own doc names: a handle that
			// goes bad partway through a batched read leaves "Dark" itself in
			// skipped alongside the paths it had already produced — enumerated
			// and skipped at once, rather than a season folder underneath it.
			// Cut leaves an entry with no separator as its own single segment,
			// so this exercises that skippedFolders is built from skipped's
			// entries directly and not only from paths that happen to nest.
			name:          "a series folder itself skipped mid-batch cannot renumber the seasons it did hand over",
			filler:        0,
			seasonTwo:     false,
			walkTruncated: false,
			skipped:       skippedPrefixes{"Dark": {}},
			wantTruncated: nil,
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []storedEpisodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
		{
			// The segment-boundary case skippedFolders exists to get right: a
			// skip in an unrelated folder must not cost this one its anchor.
			// "Dark Matter" shares a byte prefix with "Dark" but is a distinct
			// top-level segment, so cutting on "/" before comparing — rather
			// than a bare strings.HasPrefix on the raw path — is what keeps
			// this row identical to the control instead of falsely truncated.
			name:          "a skip in an unrelated folder does not cost this one its anchor",
			filler:        0,
			seasonTwo:     false,
			walkTruncated: false,
			skipped:       skippedPrefixes{"Dark Matter/Season 1": {}},
			wantTruncated: nil,
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAbsolute,
					episodes: []storedEpisodeWant{
						{number: 4, absolute: ptrTo(7)},
						{number: 5, absolute: ptrTo(8)},
					},
				},
			},
		},
		{
			// #296: the same fixture as "a season the folder's own cap cut
			// away…" above, with a skip under the same folder added on top —
			// cappedHere and skippedHere both true for "Dark" at once. The cap
			// diverts every one of season 2's own paths into cappedFolders
			// before the loop that checks skippedFolders ever runs (folders is
			// built first, entirely, in the loop above), so the skip changes
			// nothing observable here — this row pins that findings' own
			// map-keyed-by-folder shape (line ~243) cannot double-report
			// "Dark" no matter how many of the four truncation causes apply to
			// it at once, not because the two causes interact with each other.
			name:          "a folder's own cap and a skip beneath it both firing report the folder truncated exactly once",
			filler:        limit - 5,
			seasonTwo:     true,
			walkTruncated: false,
			skipped:       skippedPrefixes{"Dark/Season 2": {}},
			wantTruncated: []string{"Dark"},
			want: []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []storedEpisodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the stored Season.Number and
			// Season.NumberingMode of every season the pass wrote, each
			// Episode.EpisodeNumber and Episode.AbsoluteNumber below them, and
			// the path of every ReasonSeriesFolderTruncated finding.
			t.Parallel()

			s, lib := reconciler(t)

			// Invented rows with no media_file behind them, unlike seasonEpisodes'
			// below — safe only because "Extras" never parses as a season folder,
			// so none of these paths ever reach an episode Upsert to violate the
			// foreign key.
			current := seriesFolders(lib.ID, map[string]int{"Dark/Extras": tc.filler})
			// These five files are what tc.filler's limit-5 above is set against:
			// add an episode to either season and it is season 10, not season 2,
			// that falls past the cut.
			seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)
			if tc.seasonTwo {
				seasonEpisodes(t, s, lib, current, "Dark/Season 2", 4, 5, 6)
			}
			seasonEpisodes(t, s, lib, current, "Dark/Season 10", 7, 8)

			findings := reconcileWalk(t, s, lib, current, tc.walkTruncated, tc.prunedIncomplete, tc.skipped)

			if got := truncatedFolders(findings); !slices.Equal(got, tc.wantTruncated) {
				t.Errorf("the folders reported as truncated are %v, want %v — which truncation "+
					"fired is what the rows below are the consequence of", got, tc.wantTruncated)
			}

			checkStoredSeasons(t, s, lib, tc.want)
		})
	}
}

// TestReconcileSeriesTruncatedAnchorScopedPerFolder covers #296: the skip
// check reconcileSeries applies per series folder must not leak root-wide
// onto a series folder that has no skip beneath it, in the same
// reconcileSeries call.
//
// TestReconcileSeriesTruncatedAnchor's own table cannot state this — every
// row there runs against exactly one series folder, "Dark", and
// checkStoredSeasons hard-fails if more than one series row exists. This is
// a scenario of its own instead: two series folders offered to one
// reconcileSeries call, "Dark" with the same season-2 skip
// TestReconcileSeriesTruncatedAnchor's own scenario 4 uses, and "Stranger
// Things" with nothing skipped beneath it at all. skippedFolders is built
// once from the whole run's skipped set (series.go's reconcileSeries,
// skippedHere is looked up per folder from it inside the per-folder loop),
// not recomputed per folder, so this is exactly the shape that could leak: a
// skip anywhere in skipped protecting every folder rather than only the one
// it names.
func TestReconcileSeriesTruncatedAnchorScopedPerFolder(t *testing.T) {
	t.Parallel()

	s, lib := reconciler(t)

	current := make(map[string]library.MediaFile)
	seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)
	// Dark/Season 2 deliberately absent from current, standing in for the
	// files a skip pruned before the walk ever enumerated them — the same
	// fixture shape as TestReconcileSeriesTruncatedAnchor's "a season a
	// skipped subtree hid cannot renumber it either".
	seasonEpisodes(t, s, lib, current, "Dark/Season 10", 7, 8)

	// A second, wholly unrelated series folder with no skip anywhere beneath
	// it — season 1 season-relative, season 10 continuing it as one absolute
	// count, the same shape TestReconcileSeriesTruncatedAnchor's own control
	// case uses for "Dark" when nothing is truncated at all.
	seasonEpisodes(t, s, lib, current, "Stranger Things/Season 1", 1, 2, 3)
	seasonEpisodes(t, s, lib, current, "Stranger Things/Season 10", 7, 8)

	skipped := skippedPrefixes{"Dark/Season 2": {}}
	findings := reconcileWalk(t, s, lib, current, false, false, skipped)

	if got, want := truncatedFolders(findings), []string(nil); !slices.Equal(got, want) {
		t.Errorf("the folders reported as truncated are %v, want %v — a skipped subtree is not a "+
			"ReasonSeriesFolderTruncated cause the way a folder's own cap is, for either folder",
			got, want)
	}

	// "Dark": season 10 must not chain off season 1's own anchor and resolve
	// absolute — the skip's protection working as intended, exactly as
	// TestReconcileSeriesTruncatedAnchor's own scenario 4 already proves in
	// isolation.
	checkStoredSeasonsForFolder(t, s, lib, "Dark", []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2}, {number: 3},
			},
		},
		{
			number: 10,
			mode:   library.NumberingAmbiguous,
			episodes: []storedEpisodeWant{
				{number: 7}, {number: 8},
			},
		},
	})

	// "Stranger Things": nothing about it was ever skipped, so it must
	// resolve exactly as it would have alone — season 10 chaining forward as
	// one absolute count with season 1. A leak that read skippedFolders as
	// root-wide, rather than per folder, would wrongly demote this to
	// NumberingAmbiguous too.
	checkStoredSeasonsForFolder(t, s, lib, "Stranger Things", []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2}, {number: 3},
			},
		},
		{
			number: 10,
			mode:   library.NumberingAbsolute,
			episodes: []storedEpisodeWant{
				{number: 4, absolute: ptrTo(7)},
				{number: 5, absolute: ptrTo(8)},
			},
		},
	})
}

// TestWriteEpisodesReportsExcludedFileNotDuplicate covers #268: a file one of
// the three truncations kept out of the write queue must not turn a
// different, still-eligible file's legitimate renumbering into a false
// duplicate. See scenario 5 in the file header.
//
// Unlike TestReconcileSeriesTruncatedAnchor, which runs every scenario against
// an empty rootIndex and so never exercises writeEpisodes' own retry-and-block
// path, this scenario needs a real second scan against the rows a real first
// scan left — the excluded file's stale row is the whole point, and an empty
// index has none.
//
// The fixture: season 2 resolves NumberingAbsolute on an untruncated first
// scan, with prevMax 2 carried from season 1. A second scan drops the fourth
// file, "08 - Folge.mp4", from current — as a folder cap, a truncated walk or
// a skipped subtree all would, leaving its row standing — while truncating
// season 2's own parse, which reclassifies it NumberingAmbiguous and renumbers
// every surviving file back to the number as written. The third surviving
// file's new number, 6, is the fourth file's still-held slot: nothing else in
// this run can free it, so writeEpisodes reports the third file rather than
// resolving the shift, and this is exactly the case #268 asks not to be
// naming.ReasonDuplicateEpisode.
func TestWriteEpisodesReportsExcludedFileNotDuplicate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		walkTruncated bool
		skipped       skippedPrefixes
	}{
		{
			name:          "a truncated walk excludes the fourth file",
			walkTruncated: true,
		},
		{
			// skippedFolders reduces to the series folder's own top-level
			// segment, so naming the folder itself withholds the anchor from
			// the whole call the same way walkTruncated does.
			name:    "a skipped series folder excludes the fourth file",
			skipped: skippedPrefixes{"Dark": {}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s, lib := reconciler(t)

			current := make(map[string]library.MediaFile)
			seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
			seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6, 7, 8)

			if findings := reconcile(t, s, lib, current); len(findings) != 0 {
				t.Fatalf("the first scan reports %v, want nothing — the second scan is what this "+
					"case is about", findings)
			}
			checkStoredSeasons(t, s, lib, []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2},
					},
				},
				{
					number: 2,
					mode:   library.NumberingAbsolute,
					episodes: []storedEpisodeWant{
						{number: 3, absolute: ptrTo(5)},
						{number: 4, absolute: ptrTo(6)},
						{number: 5, absolute: ptrTo(7)},
						{number: 6, absolute: ptrTo(8)},
					},
				},
			})

			// The second scan's own view of the mount: the fourth file is gone
			// from current the way a file under a skipped subtree or past a
			// truncated walk's cut would be — still indexed, from the first
			// scan above, but never handed to the parser this run. A file
			// past maxSeriesFolderFiles' cut is different — it stays in
			// current and only drops out of parsedPaths one loop later; see
			// TestWriteEpisodesReportsFolderCapExclusionNotDuplicate for that
			// shape.
			delete(current, "Dark/Season 2/08 - Folge.mp4")

			index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
			if err != nil {
				t.Fatalf("loading the index between the two scans: %v", err)
			}

			var summary LibrarySummary
			findings, err := (&rootPass{
				scanner: s, lib: lib,
				plan: (&rootPass{
					scanner: s, lib: lib, routes: routedFiles{episodes: current},
					walked: walkResult{truncated: tc.walkTruncated, prunedIncomplete: false}, skippedSet: tc.skipped, index: index,
				}).planSeries(),
				routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
				summary: &summary, reapable: nil,
			}).reconcileSeries(t.Context())
			if err != nil {
				t.Fatalf("the second reconcileSeries: %v", err)
			}

			const blocked = "Dark/Season 2/06 - Folge.mp4"
			want := []finding{{blocked, ReasonEpisodeSlotHeld}}
			if !slices.Equal(findings, want) {
				t.Errorf("the second scan reports %v, want %v — the file whose slot the excluded "+
					"file still holds is blocked, not a duplicate of anything this scan saw",
					findings, want)
			}

			checkStoredSeasons(t, s, lib, []storedSeasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []storedEpisodeWant{
						{number: 1}, {number: 2},
					},
				},
				{
					// Reclassified from the first scan's NumberingAbsolute now
					// that truncation withholds the anchor. The blocked file
					// keeps its first scan's row exactly — number 4, absolute
					// 6, both stale — since its Upsert never committed; the
					// excluded fourth file's row, number 6, is untouched for
					// the same reason it was never queued at all.
					number: 2,
					mode:   library.NumberingAmbiguous,
					episodes: []storedEpisodeWant{
						{number: 4, absolute: ptrTo(6)},
						{number: 5},
						{number: 6, absolute: ptrTo(8)},
						{number: 7},
					},
				},
			})
		})
	}
}

// TestWriteEpisodesResolvesShiftWithoutReporting covers the other half of
// #268's claim: ReasonEpisodeSlotHeld is what a shift that genuinely cannot
// move is reported as, and a shift that can move is written in full and
// reported not at all. See scenario 6 in the file header.
//
// This is the guard against the reason above being handed out too freely.
// Every other scenario in this file runs against an empty rootIndex, where
// there is no stored row for a queued one to collide with, so writeEpisodes'
// retry loop never reaches a second pass at all; the two scenarios that do
// reach the stall reach it through fixtures whose descending pass already
// frees everything it is going to free. None of them would notice a
// writeEpisodes that gave up while a later pass still had work left to do —
// and the stall block asks only who holds the slot, never whether the shift
// was still moving, so the "an ascending pass has to have run too" condition
// guarding it is the only thing standing between a season legitimately
// shifting its numbers and a household being told, by name, that its episodes
// are blocked by files this scan never touched.
//
// The fixture is the scenario above run backwards. A truncated first scan has
// no anchor to carry, so season 2 is NumberingAmbiguous and its files are
// stored at the numbers they were written with — 5, 6, 7 and 8. The second
// scan is not truncated, so season 1's highest number anchors season 2,
// NumberingAbsolute resolves every file two slots down — 5→3, 6→4, 7→5, 8→6 —
// and the two targets that overlap the sources, 5 and 6, are held at the start
// of the run by the very files that are about to vacate them. That is a
// downward shift, which is the direction the descending pass cannot finish: it
// reaches the blocked files before the files holding them. The ascending pass
// is what completes it, which is exactly what alternating the passes is for,
// and the report stays empty.
func TestWriteEpisodesResolvesShiftWithoutReporting(t *testing.T) {
	// Attributes checked: the findings the second reconcileSeries returns, and
	// the stored Season.Number, Season.NumberingMode, Episode.EpisodeNumber and
	// Episode.AbsoluteNumber of every row below the shifted season.
	t.Parallel()

	s, lib := reconciler(t)

	current := make(map[string]library.MediaFile)
	seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
	seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6, 7, 8)

	// Truncated, so that season 1's highest number is withheld from season 2
	// and the numbers this scan stores are the ones the files carry. Those
	// stored numbers are the fixture: they are what the second scan's own
	// resolution has to shift down past.
	if findings := reconcileWalk(t, s, lib, current, true, false, nil); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case "+
			"is about", findings)
	}
	checkStoredSeasons(t, s, lib, []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2},
			},
		},
		{
			number: 2,
			mode:   library.NumberingAmbiguous,
			episodes: []storedEpisodeWant{
				{number: 5}, {number: 6}, {number: 7}, {number: 8},
			},
		},
	})

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index between the two scans: %v", err)
	}

	// The same files, the same mount, one flag apart: nothing was excluded from
	// this run, so every file holding a slot another one wants is itself in the
	// queue and free to move.
	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(t.Context())
	if err != nil {
		t.Fatalf("the second reconcileSeries: %v", err)
	}
	if len(findings) != 0 {
		t.Errorf("the second scan reports %v, want nothing — every file in this shift is free to "+
			"move, so naming any of them as blocked would tell a household its library is broken "+
			"in a run that placed every episode", findings)
	}

	checkStoredSeasons(t, s, lib, []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2},
			},
		},
		{
			// Every file two slots down from where the first scan left it, with
			// the number it was written with kept alongside. A run that reported
			// nothing and wrote nothing would pass the check above and leave the
			// season exactly as ambiguous as it was, which is why the rows are
			// read back rather than the report alone.
			number: 2,
			mode:   library.NumberingAbsolute,
			episodes: []storedEpisodeWant{
				{number: 3, absolute: ptrTo(5)},
				{number: 4, absolute: ptrTo(6)},
				{number: 5, absolute: ptrTo(7)},
				{number: 6, absolute: ptrTo(8)},
			},
		},
	})
}

// TestWriteEpisodesReportsSameScanDuplicateAsSuchNotAsSlotHeld covers the
// half of #268's fix scenario 5 does not: a slot's holder is not always a
// file this scan's own protections excluded. It can be a file this scan
// itself parsed and rejected, this very run, as a same-scan duplicate — which
// never enters the write queue either, but for a reason the household already
// has an entry for. See scenario 7 in the file header.
//
// The fixture: a first scan indexes one file alone, "01 - Zweitkopie.mp4",
// which takes episode 1. A second scan adds "01 - Anfang.mp4" beside it —
// two files now claiming the same number. naming.ParseSeries's own per-parse
// check awards the slot to whichever path sorts first, "Anfang", and rejects
// "Zweitkopie" as naming.ReasonDuplicateEpisode; Zweitkopie's row from the
// first scan is left standing, since it is still on the mount. Anfang is
// then queued to write into that same slot and collides with exactly the row
// its own sibling finding already explains. Zweitkopie having been parsed is
// not on its own what makes that a duplicate — both files wrote 1, so the
// holder is a rival for this very slot rather than a stale row a renumber left
// behind, which scenarios 18 through 21 cover (#427). Reporting Anfang with
// ReasonEpisodeSlotHeld instead would tell the household a file this scan "did
// not or could not renumber" is in its way, when the true answer is sitting in
// the very same report.
func TestWriteEpisodesReportsSameScanDuplicateAsSuchNotAsSlotHeld(t *testing.T) {
	t.Parallel()

	s, lib := reconciler(t)

	current := make(map[string]library.MediaFile)
	const loserPath = "Dark/Season 1/01 - Zweitkopie.mp4"
	loser, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: loserPath,
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding %q: %v", loserPath, err)
	}
	current[loserPath] = loser

	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case "+
			"is about", findings)
	}
	wantSeason := []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1},
			},
		},
	}
	checkStoredSeasons(t, s, lib, wantSeason)

	// The household adds a second file claiming the same episode number.
	const winnerPath = "Dark/Season 1/01 - Anfang.mp4"
	winner, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: winnerPath,
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding %q: %v", winnerPath, err)
	}
	current[winnerPath] = winner

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index between the two scans: %v", err)
	}

	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(t.Context())
	if err != nil {
		t.Fatalf("the second reconcileSeries: %v", err)
	}

	want := []finding{
		{loserPath, naming.ReasonDuplicateEpisode},
		{winnerPath, naming.ReasonDuplicateEpisode},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the second scan reports %v, want %v — the file that lost the slot this scan is "+
			"already a naming.ReasonDuplicateEpisode entry, and the file its stale row then blocks "+
			"must carry the same reason rather than ReasonEpisodeSlotHeld's claim that a file this "+
			"scan did not or could not renumber is in its way", findings, want)
	}

	// The loser was never queued, so its row is exactly as the first scan
	// left it.
	checkStoredSeasons(t, s, lib, wantSeason)
}

// TestWriteEpisodesReportsFolderCapExclusionNotDuplicate covers the third of
// #268's three exclusion causes, and the one a current-based discriminator
// gets wrong where the other two happen to get it right: a file past a
// series folder's own maxSeriesFolderFiles cut is walked and probed like any
// other file, so it stays in current — reconcileSeries only drops it out of
// parsedPaths, one loop later, when folders is built. Scenario 5's two
// subtests model exclusion by deleting from current, which is exactly right
// for a truncated walk or a skipped subtree but would be the wrong fixture
// for the cap. See scenario 8 in the file header.
func TestWriteEpisodesReportsFolderCapExclusionNotDuplicate(t *testing.T) {
	t.Parallel()

	// Named limit rather than cap, matching every other cap scenario in this
	// file, so these rows stay about the arithmetic rather than about where
	// the boundary sits.
	const limit = maxSeriesFolderFiles

	s, lib := reconciler(t)

	current := make(map[string]library.MediaFile)
	seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
	seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6, 7, 8)

	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case "+
			"is about", findings)
	}
	checkStoredSeasons(t, s, lib, []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2},
			},
		},
		{
			number: 2,
			mode:   library.NumberingAbsolute,
			episodes: []storedEpisodeWant{
				{number: 3, absolute: ptrTo(5)},
				{number: 4, absolute: ptrTo(6)},
				{number: 5, absolute: ptrTo(7)},
				{number: 6, absolute: ptrTo(8)},
			},
		},
	})

	// Filler fills the cap to five short of it, so season 1's two files and
	// the first three of season 2's four fill it exactly and only the
	// fourth, "08 - Folge.mp4", falls past the cut. Nothing is deleted from
	// current this time, unlike scenario 5's two subtests: a capped file is
	// walked and probed like any other and stays exactly where it was, which
	// is the whole point of this test.
	for path, file := range seriesFolders(lib.ID, map[string]int{"Dark/Extras": limit - 5}) {
		current[path] = file
	}

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index between the two scans: %v", err)
	}

	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(t.Context())
	if err != nil {
		t.Fatalf("the second reconcileSeries: %v", err)
	}

	if got := truncatedFolders(findings); !slices.Equal(got, []string{"Dark"}) {
		t.Errorf("the folders reported as truncated are %v, want [Dark] — the cap is what excludes "+
			"the fourth file here, and it must still report itself", got)
	}

	// Filtered out of the ~5,000 filler entries' own ReasonNoSeasonFolder-style
	// findings rather than compared against the whole slice.
	const blocked = "Dark/Season 2/06 - Folge.mp4"
	var slotHeld []finding
	for _, f := range findings {
		switch f.reason {
		case ReasonEpisodeSlotHeld:
			slotHeld = append(slotHeld, f)
		case naming.ReasonDuplicateEpisode:
			t.Errorf("the second scan reports %v as naming.ReasonDuplicateEpisode — a file the "+
				"folder's own cap excluded from parsedPaths must never take the same-scan-duplicate "+
				"branch, the same as a truncated walk or a skipped subtree would not", f)
		}
	}
	want := []finding{{blocked, ReasonEpisodeSlotHeld}}
	if !slices.Equal(slotHeld, want) {
		t.Errorf("the ReasonEpisodeSlotHeld findings are %v, want %v — a file past the folder's own "+
			"cap still holds its slot in current, and reporting the file it blocks as "+
			"naming.ReasonDuplicateEpisode instead would be the pre-#268 answer for exactly the "+
			"cause #268 names first", slotHeld, want)
	}

	checkStoredSeasons(t, s, lib, []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2},
			},
		},
		{
			// Reclassified from the first scan's NumberingAbsolute, the same
			// as scenario 5: the cap withholds the anchor for this folder's
			// call exactly as walkTruncated and a skip do. The blocked file
			// keeps its first scan's row exactly, since its Upsert never
			// committed; the excluded fourth file's row is untouched for the
			// same reason it was never queued at all.
			number: 2,
			mode:   library.NumberingAmbiguous,
			episodes: []storedEpisodeWant{
				{number: 4, absolute: ptrTo(6)},
				{number: 5},
				{number: 6, absolute: ptrTo(8)},
				{number: 7},
			},
		},
	})
}

// TestWriteEpisodesAggregatesSlotHeldFloodPerFolder covers the cap #298 adds:
// how many ReasonEpisodeSlotHeld findings one writeEpisodes call — one series
// folder, one run — reports individually before folding the rest into a
// single, folder-named ReasonEpisodeSlotHeldTruncated finding instead. See
// scenario 13 in the file header.
//
// The fixture is the household-shaped version of the attack #298 describes: a
// season this scan's own protections kept entirely off limits — simulated the
// same way scenario 5 does, by excluding it from current between the two
// loadRoot calls rather than by exercising reconcile.go's actual dot-rename
// detection, which is that package's own subject — followed by a
// same-numbered replacement season under the identical folder and season
// number, so every one of its episodes collides with a stale row this scan
// never touched. A genuine dot-rename plus a same-numbered replacement folder
// is exactly this shape, at whatever size the household's own season happens
// to be; this fixture only picks a size that straddles
// maxEpisodeSlotHeldFindings.
func TestWriteEpisodesAggregatesSlotHeldFloodPerFolder(t *testing.T) {
	t.Parallel()

	// Named limit rather than cap, matching every other cap scenario in this
	// file, so these rows stay about the arithmetic rather than about where
	// the boundary sits.
	const limit = maxEpisodeSlotHeldFindings

	tests := []struct {
		name          string
		episodes      int
		wantAggregate bool
	}{
		{
			name:     "a folder at the cap reports every blocked file individually",
			episodes: limit,
		},
		{
			name:          "one file past the cap folds every blocked file into one folder entry",
			episodes:      limit + 1,
			wantAggregate: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s, lib := reconciler(t)

			numbers := make([]int, tc.episodes)
			for i := range numbers {
				numbers[i] = i + 1
			}

			current := make(map[string]library.MediaFile)
			seasonEpisodes(t, s, lib, current, "Dark/Season 1", numbers...)

			if findings := reconcile(t, s, lib, current); len(findings) != 0 {
				t.Fatalf("the first scan reports %v, want nothing — the second scan is what this "+
					"case is about", findings)
			}

			// The second scan's own view of the mount: every one of the first
			// scan's files is gone, the way a dot-renamed season's would be, and
			// a same-numbered replacement stands in its place under the
			// identical folder and season number — a different file, and so a
			// different media_file row, claiming the exact same season-relative
			// numbers the excluded rows still hold. Nothing in this fixture ever
			// deletes those rows, the same as scenario 5's two subtests: they are
			// simply never handed to naming.ParseSeries again.
			current = make(map[string]library.MediaFile)
			for _, n := range numbers {
				relPath := fmt.Sprintf("Dark/Season 1/%02d - Replacement.mp4", n)
				stored, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
					LibraryID:    lib.ID,
					RelativePath: relPath,
					Playable:     true,
				})
				if err != nil {
					t.Fatalf("seeding %q: %v", relPath, err)
				}
				current[relPath] = stored
			}

			index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
			if err != nil {
				t.Fatalf("loading the index between the two scans: %v", err)
			}

			var summary LibrarySummary
			findings, err := (&rootPass{
				scanner: s, lib: lib,
				plan: (&rootPass{
					scanner: s, lib: lib, routes: routedFiles{episodes: current},
					walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
				}).planSeries(),
				routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
				summary: &summary, reapable: nil,
			}).reconcileSeries(t.Context())
			if err != nil {
				t.Fatalf("the second reconcileSeries: %v", err)
			}

			var slotHeld, aggregate []finding
			for _, f := range findings {
				switch f.reason {
				case ReasonEpisodeSlotHeld:
					slotHeld = append(slotHeld, f)
				case ReasonEpisodeSlotHeldTruncated:
					aggregate = append(aggregate, f)
				case naming.ReasonDuplicateEpisode:
					t.Errorf("the second scan reports %v as naming.ReasonDuplicateEpisode — every "+
						"blocked file's slot is held by a path this run never handed to "+
						"naming.ParseSeries at all, the same as an excluded file in scenario 5", f)
				}
			}

			if tc.wantAggregate {
				if len(slotHeld) != 0 {
					t.Errorf("%d individual ReasonEpisodeSlotHeld findings survived past the cap, "+
						"want none — the aggregate entry must replace every one of them, not sit "+
						"alongside them", len(slotHeld))
				}
				want := []finding{{"Dark", ReasonEpisodeSlotHeldTruncated}}
				if !slices.Equal(aggregate, want) {
					t.Errorf("the aggregate findings are %v, want %v — added exactly once, naming "+
						"the series folder rather than any one file", aggregate, want)
				}
			} else {
				if len(aggregate) != 0 {
					t.Errorf("%d ReasonEpisodeSlotHeldTruncated findings reported at exactly the "+
						"cap, want none — the cap must not trip until it is actually exceeded",
						len(aggregate))
				}
				if len(slotHeld) != tc.episodes {
					t.Errorf("%d ReasonEpisodeSlotHeld findings, want %d — at exactly the cap "+
						"every blocked file must still be named individually",
						len(slotHeld), tc.episodes)
				}
			}

			if got := len(findings); got != len(slotHeld)+len(aggregate) {
				t.Errorf("the second scan reports %d findings total, want %d — nothing beyond the "+
					"slot-held findings and the aggregate that may replace them should appear for "+
					"this fixture", got, len(slotHeld)+len(aggregate))
			}
		})
	}
}

// TestWriteEpisodesReportsSeasonFolderLoserAsDuplicateNotSlotHeld covers a
// second way a slot's holder can be present in parsedPaths, beyond losing
// naming.ReasonDuplicateEpisode's own per-parse check: losing a
// naming.ReasonDuplicateSeasonFolder claim to a second folder contending for
// the same season number (#268 flagged this as the case where reusing
// naming.ReasonDuplicateEpisode is least obviously right, since the blocked
// file's own sibling finding says nothing about episode duplicates).
// writeEpisodes' discriminator does not read which of naming's two rejection
// reasons the holder carries — only whether parsedPaths contains its path and
// whether it wrote the same episode number as the blocked file — so this takes
// the naming.ReasonDuplicateEpisode branch because both files here wrote 1.
// Scenario 21 is the same shape with the numbers apart, where the holder is a
// stale row rather than a rival (#427). See scenario 14 in the file header
// (#299).
//
// The fixture: a first scan indexes "Dark/Staffel 01/01 - Folge.mp4" alone,
// taking season 1's only claim and its one episode. The second scan adds a
// second season folder for the same number, "Dark/Season 1/01 - Neu.mp4",
// without removing the first — both are still on the mount. beatsClaim
// prefers the earlier name between two plain folders, and "Season 1" sorts
// before "Staffel 01" (naming/numbering_test.go's own scenario 10 fixture,
// "an English and a German spelling of one season number", picks the same
// winner), so the new folder takes the claim: naming.ParseSeries reports
// Staffel 01's file as naming.ReasonDuplicateSeasonFolder and hands only
// Season 1's file to the season group, which then queues to write into
// exactly the slot Staffel 01's stale row still holds. Staffel 01's file was
// itself handed to naming.ParseSeries this run — it is in parsedPaths — and
// wrote the same number, 1, as Neu, so the blocked write must report
// naming.ReasonDuplicateEpisode, not ReasonEpisodeSlotHeld.
func TestWriteEpisodesReportsSeasonFolderLoserAsDuplicateNotSlotHeld(t *testing.T) {
	t.Parallel()

	s, lib := reconciler(t)

	current := make(map[string]library.MediaFile)
	const loserPath = "Dark/Staffel 01/01 - Folge.mp4"
	loser, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: loserPath,
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding %q: %v", loserPath, err)
	}
	current[loserPath] = loser

	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case "+
			"is about", findings)
	}
	wantSeason := []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1},
			},
		},
	}
	checkStoredSeasons(t, s, lib, wantSeason)

	// The household adds a second season folder claiming the same season
	// number, without removing the first.
	const winnerPath = "Dark/Season 1/01 - Neu.mp4"
	winner, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: winnerPath,
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding %q: %v", winnerPath, err)
	}
	current[winnerPath] = winner

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index between the two scans: %v", err)
	}

	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(t.Context())
	if err != nil {
		t.Fatalf("the second reconcileSeries: %v", err)
	}

	want := []finding{
		{loserPath, naming.ReasonDuplicateSeasonFolder},
		{winnerPath, naming.ReasonDuplicateEpisode},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the second scan reports %v, want %v — Staffel 01's file lost the season's own "+
			"claim, not a same-scan episode duplicate, but it was still handed to naming.ParseSeries "+
			"this run and wrote the same number, so the file its stale row then blocks must report "+
			"naming.ReasonDuplicateEpisode "+
			"rather than ReasonEpisodeSlotHeld's claim that a file this scan did not or could not "+
			"renumber is in its way", findings, want)
	}

	// The loser was never queued, so its row is exactly as the first scan
	// left it.
	checkStoredSeasons(t, s, lib, wantSeason)
}

// TestWriteEpisodesDiscriminatesEachBlockedFileInOneStallBatch covers the
// per-item, not per-batch, nature of writeEpisodes' final-stall
// classification: every regression test above reaches the stall with exactly
// one blocked item, so a discriminator that quietly classified the whole
// batch by its first entry, or its last, would still pass every one of them.
// See scenario 15 in the file header (#299).
//
// The fixture folds two of the scenarios above into one series folder and one
// reconcileSeries call, so their files share a single writeEpisodes queue and
// reach its final stall together: season 2 reproduces
// TestWriteEpisodesReportsExcludedFileNotDuplicate's truncated-walk exclusion
// — a file the second scan's own view of the mount drops entirely, leaving
// "06 - Folge.mp4" to collide with a slot only the excluded file's stale row
// holds — and season 9 reproduces
// TestWriteEpisodesReportsSameScanDuplicateAsSuchNotAsSlotHeld's same-scan
// duplicate — a second file, "01 - Anfang.mp4", added beside an already
// indexed "01 - Zweitkopie.mp4", which naming.ParseSeries itself rejects as
// naming.ReasonDuplicateEpisode and which then blocks Anfang from the very
// slot Zweitkopie's row still holds. Season 9 is numbered past every other
// season here — and its one written episode number, 1, stays season-relative
// regardless of what anchor a previous season leaves behind (naming's own
// MaxSeasonRelativeStart) — purely so the fixture reads as two independent
// scenarios rather than one interacting with the other's numbering.
//
// Both blocked files reach writeEpisodes' final stall in the same pass: season
// 9's write is attempted first in the pass that stalls, since the retry loop
// sorts by season number, and both fail for reasons that have nothing to do
// with each other — one blocked by a file this run never reached, the other
// by a file this run reached and rejected itself, and which wrote the same
// number it did (#427).
func TestWriteEpisodesDiscriminatesEachBlockedFileInOneStallBatch(t *testing.T) {
	t.Parallel()

	s, lib := reconciler(t)

	current := make(map[string]library.MediaFile)
	seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
	seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6, 7, 8)

	const loserPath = "Dark/Season 9/01 - Zweitkopie.mp4"
	loser, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: loserPath,
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding %q: %v", loserPath, err)
	}
	current[loserPath] = loser

	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case "+
			"is about", findings)
	}
	checkStoredSeasons(t, s, lib, []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2},
			},
		},
		{
			number: 2,
			mode:   library.NumberingAbsolute,
			episodes: []storedEpisodeWant{
				{number: 3, absolute: ptrTo(5)},
				{number: 4, absolute: ptrTo(6)},
				{number: 5, absolute: ptrTo(7)},
				{number: 6, absolute: ptrTo(8)},
			},
		},
		{
			number: 9,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1},
			},
		},
	})

	// The second scan's own view of the mount: season 2's fourth file is gone,
	// the way a truncated walk would leave it (scenario 5), and season 9 gains
	// a second file contending for its one taken episode number (scenario 7).
	delete(current, "Dark/Season 2/08 - Folge.mp4")

	const winnerPath = "Dark/Season 9/01 - Anfang.mp4"
	winner, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: winnerPath,
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding %q: %v", winnerPath, err)
	}
	current[winnerPath] = winner

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index between the two scans: %v", err)
	}

	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: true, prunedIncomplete: false}, skippedSet: nil, index: index,
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(t.Context())
	if err != nil {
		t.Fatalf("the second reconcileSeries: %v", err)
	}

	const excludedBlocked = "Dark/Season 2/06 - Folge.mp4"
	want := []finding{
		{loserPath, naming.ReasonDuplicateEpisode},
		{excludedBlocked, ReasonEpisodeSlotHeld},
		{winnerPath, naming.ReasonDuplicateEpisode},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the second scan reports %v, want %v — one stall batch blocked two files for "+
			"unrelated reasons, and each must be told apart on its own rather than the batch being "+
			"classified as though every blocked file shared one cause", findings, want)
	}

	checkStoredSeasons(t, s, lib, []storedSeasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1}, {number: 2},
			},
		},
		{
			// Reclassified from the first scan's NumberingAbsolute now that
			// truncation withholds the anchor, the same as scenario 5. The
			// blocked file keeps its first scan's row exactly; the excluded
			// fourth file's row is untouched for the same reason it was never
			// queued at all.
			number: 2,
			mode:   library.NumberingAmbiguous,
			episodes: []storedEpisodeWant{
				{number: 4, absolute: ptrTo(6)},
				{number: 5},
				{number: 6, absolute: ptrTo(8)},
				{number: 7},
			},
		},
		{
			// The loser was never queued, so its row is exactly as the first
			// scan left it, the same as scenario 7.
			number: 9,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 1},
			},
		},
	})
}

// addSeasonFile adds one named file to a synthetic library with a real
// media_file row behind it, for the scenarios whose file names have to differ
// from seasonEpisodes' fixed "NN - Folge.mp4" — a lookalike twin, a same-number
// rival, a file in a second spelling of a season folder.
func addSeasonFile(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile, relPath string) {
	t.Helper()

	stored, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: relPath,
		Playable:     true,
	})
	if err != nil {
		t.Fatalf("seeding %q: %v", relPath, err)
	}
	current[relPath] = stored
}

// rescan runs a further, complete pass over current against what the index
// holds after the first one, the shape every stale-holder scenario's second
// scan takes: loadRoot, then planSeries and reconcileSeries over that index,
// with no walk truncation, no skipped subtree and no removal pass.
func rescan(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile) []finding {
	t.Helper()

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index before a rescan: %v", err)
	}

	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib,
		plan: (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: current},
			walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
		}).planSeries(),
		routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(t.Context())
	if err != nil {
		t.Fatalf("a rescan's reconcileSeries: %v", err)
	}
	return findings
}

// darkWithAbsoluteSeasonTwo is the first scan scenarios 18 through 20 and 25
// share: season 1 written 1, 2 and 3, and season 2 written 5 and 6, which
// continues season 1's count and so is read as absolute — stored as episodes 2
// and 3, with 5 and 6 kept as their AbsoluteNumber. Scenario 21 checks its
// first and last scans against it too, since storedSeasonWant does not compare
// FolderName, the one field that records which spelling of the season folder
// wrote them.
var darkWithAbsoluteSeasonTwo = []storedSeasonWant{
	{
		number:   1,
		mode:     library.NumberingSeasonRelative,
		episodes: []storedEpisodeWant{{number: 1}, {number: 2}, {number: 3}},
	},
	{
		number: 2,
		mode:   library.NumberingAbsolute,
		episodes: []storedEpisodeWant{
			{number: 2, absolute: ptrTo(5)},
			{number: 3, absolute: ptrTo(6)},
		},
	},
}

// indexDarkWithAbsoluteSeasonTwo builds and runs darkWithAbsoluteSeasonTwo's
// first scan, checks it stored what that fixture says, and returns the library
// ready for a second scan.
func indexDarkWithAbsoluteSeasonTwo(t *testing.T) (*Scanner, library.Library, map[string]library.MediaFile) {
	t.Helper()

	s, lib := reconciler(t)
	current := make(map[string]library.MediaFile)
	seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)
	seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6)

	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case is "+
			"about", findings)
	}
	checkStoredSeasons(t, s, lib, darkWithAbsoluteSeasonTwo)
	return s, lib, current
}

// TestWriteEpisodesReportsStaleWithheldHolderAsSlotHeld covers #427 for a
// holder withheld as a lookalike. See scenario 18 in the file header.
//
// The second scan drops season 1's third file from current — season 2's anchor
// falls from 3 to 2, so every season 2 file resolves one slot higher — and adds
// "06 - Folge.m4v" beside "06 - Folge.mp4", two names that read alike, so
// naming.ParseSeries withholds written slot 6 and parses neither. "05 -
// Folge.mp4" then wants episode 3, which 06's stale row still holds. That
// holder was parsed this run, which the pre-#427 rule took as enough to call
// 05 a duplicate — but 06 wrote 6 and 05 wrote 5, so the two never contended
// for one slot: 05 is blocked by a row the renumber left behind.
func TestWriteEpisodesReportsStaleWithheldHolderAsSlotHeld(t *testing.T) {
	// Attributes checked: the exact findings of the second reconcileSeries —
	// both lookalike claimants' reasons and the blocked file's
	// ReasonEpisodeSlotHeld — and the stored season and episode rows, unchanged.
	t.Parallel()

	s, lib, current := indexDarkWithAbsoluteSeasonTwo(t)

	delete(current, "Dark/Season 1/03 - Folge.mp4")
	const twin = "Dark/Season 2/06 - Folge.m4v"
	addSeasonFile(t, s, lib, current, twin)

	findings := rescan(t, s, lib, current)

	want := []finding{
		{"Dark/Season 2/06 - Folge.m4v", naming.ReasonConfusableEpisode},
		{"Dark/Season 2/06 - Folge.mp4", ReasonConfusableEpisodeIndexed},
		{"Dark/Season 2/05 - Folge.mp4", ReasonEpisodeSlotHeld},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the second scan reports %v, want %v — 06's stale row sits in the slot 05 is "+
			"renumbered into, but 06 wrote a different number than 05, so it blocks 05 rather "+
			"than duplicating it", findings, want)
	}

	// Nothing in season 2 could be written: 05 is blocked and both 06 claimants
	// are withheld, so every row is the first scan's. Season 1's third row
	// stands too, since this fixture runs no removal pass.
	checkStoredSeasons(t, s, lib, darkWithAbsoluteSeasonTwo)
}

// storedEpisodeOf reads back the episode row file backs, as loadRoot sees it
// after the passes so far, and whether there is one at all.
func storedEpisodeOf(t *testing.T, s *Scanner, lib library.Library, file library.MediaFile) (library.Episode, bool) {
	t.Helper()

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index to read %q's episode row: %v", file.RelativePath, err)
	}
	episode, backs := index.episodes[file.ID]
	return episode, backs
}

// TestWriteEpisodesMarksBothRenumberedClaimantsIndexed covers #436: two
// lookalike claimants of one slot, each backing its own episode row, are both
// reported as one the library currently plays. See scenario 25 in the file
// header.
//
// Two passes after darkWithAbsoluteSeasonTwo's first scan set it up. The
// second drops season 1's third file and swaps "06 - Folge.mp4" for its twin
// "06 - Folge.m4v": season 2's anchor falls from 3 to 2, so the twin, the only
// 06 this pass sees, is written to episode 4 — while 05, wanting episode 3,
// finds the old 06's row still there. The third puts the original 06 back
// under its old identifier, so the two read-alike names withhold written slot
// 6 and parse neither. Each still backs a row, one at episode 3 and one at 4,
// so deleting either would take an episode away: neither may be reported as
// the idle copy.
func TestWriteEpisodesMarksBothRenumberedClaimantsIndexed(t *testing.T) {
	// Attributes checked: the twin's episode row after the second pass, the
	// exact findings of the third — ReasonConfusableEpisodeIndexed for both 06
	// claimants and 05's ReasonEpisodeSlotHeld — and each claimant's stored
	// Episode.SeasonNumber, EpisodeNumber and AbsoluteNumber after it.
	t.Parallel()

	s, lib, current := indexDarkWithAbsoluteSeasonTwo(t)

	const (
		heldPath = "Dark/Season 2/06 - Folge.mp4"
		twinPath = "Dark/Season 2/06 - Folge.m4v"
	)
	held := current[heldPath]

	// Season 1 shrinking lowers season 2's anchor, so written 6 now lands on
	// episode 4: the twin's row must sit in a different slot from held's episode 3.
	delete(current, "Dark/Season 1/03 - Folge.mp4")
	// With both 06 files present the pair withholds slot 6 and neither is
	// written, so the twin can only get a row of its own while held is absent.
	delete(current, heldPath)
	addSeasonFile(t, s, lib, current, twinPath)
	twin := current[twinPath]

	second := rescan(t, s, lib, current)
	wantSecond := []finding{{"Dark/Season 2/05 - Folge.mp4", ReasonEpisodeSlotHeld}}
	if !slices.Equal(second, wantSecond) {
		t.Errorf("the second scan reports %v, want %v — 05 is renumbered into episode 3, which "+
			"the absent 06's row still holds", second, wantSecond)
	}
	if got, backs := storedEpisodeOf(t, s, lib, twin); !backs || got.EpisodeNumber != 4 {
		t.Fatalf("after the second pass %q backs episode %d (row present: %t), want episode 4 — "+
			"the third pass is only about two claimants that both play", twinPath,
			got.EpisodeNumber, backs)
	}

	// rescan runs no removal pass, so held's media_file row, and with it the
	// episode 3 row, outlived its absence; same identifier means it still backs it.
	// A real scan reaches the same state by another route: it tombstones the
	// vanished file, keeps its episode row, and resurrects the same identifier
	// when the file comes back at its old path (applyProbes, #98).
	current[heldPath] = held

	findings := rescan(t, s, lib, current)

	want := []finding{
		{twinPath, ReasonConfusableEpisodeIndexed},
		{heldPath, ReasonConfusableEpisodeIndexed},
		{"Dark/Season 2/05 - Folge.mp4", ReasonEpisodeSlotHeld},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the third scan reports %v, want %v — both 06 claimants back an episode row of "+
			"their own, so both are files the library currently plays, and reporting either as "+
			"the idle copy invites deleting an episode", findings, want)
	}

	claimants := []struct {
		// file is the claimant's media_file row, under the identifier its
		// episode row references.
		file library.MediaFile
		// episode is the stored episode number its row is expected to sit at.
		episode int
	}{
		{file: held, episode: 3},
		{file: twin, episode: 4},
	}
	for _, c := range claimants {
		got, backs := storedEpisodeOf(t, s, lib, c.file)
		if !backs {
			t.Errorf("%q backs no episode row after the third pass, want season 2 episode %d — a "+
				"withheld claimant's row is left as it was", c.file.RelativePath, c.episode)
			continue
		}
		if got.SeasonNumber != 2 || got.EpisodeNumber != c.episode ||
			got.AbsoluteNumber == nil || *got.AbsoluteNumber != 6 {
			t.Errorf("%q backs season %d episode %d (absolute %v), want season 2 episode %d "+
				"(absolute 6)", c.file.RelativePath, got.SeasonNumber, got.EpisodeNumber,
				got.AbsoluteNumber, c.episode)
		}
	}
}

// TestWriteEpisodesReportsStaleDuplicateLoserHolderAsSlotHeld covers #427 for
// a holder that lost naming.ReasonDuplicateEpisode's own per-parse check. See
// scenario 19 in the file header.
//
// The same renumber as scenario 18, with "06 - Anfang.mp4" added instead of a
// lookalike: Anfang sorts first, takes written slot 6 and is written to
// episode 4, and "06 - Folge.mp4" loses as a duplicate, keeping its stale row
// at episode 3 — the slot 05 is renumbered into. 06 wrote 6, 05 wrote 5, so 05
// is blocked, not a duplicate.
func TestWriteEpisodesReportsStaleDuplicateLoserHolderAsSlotHeld(t *testing.T) {
	// Attributes checked: the exact findings of the second reconcileSeries —
	// the loser's naming.ReasonDuplicateEpisode and the blocked file's
	// ReasonEpisodeSlotHeld — and the stored season 2 rows, including the
	// winner's new one.
	t.Parallel()

	s, lib, current := indexDarkWithAbsoluteSeasonTwo(t)

	delete(current, "Dark/Season 1/03 - Folge.mp4")
	addSeasonFile(t, s, lib, current, "Dark/Season 2/06 - Anfang.mp4")

	findings := rescan(t, s, lib, current)

	want := []finding{
		{"Dark/Season 2/06 - Folge.mp4", naming.ReasonDuplicateEpisode},
		{"Dark/Season 2/05 - Folge.mp4", ReasonEpisodeSlotHeld},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the second scan reports %v, want %v — the duplicate loser's stale row sits in "+
			"the slot 05 is renumbered into, but it wrote 6 and 05 wrote 5, so it blocks 05 "+
			"rather than duplicating it", findings, want)
	}

	checkStoredSeasons(t, s, lib, []storedSeasonWant{
		darkWithAbsoluteSeasonTwo[0],
		{
			// 05 and the loser keep their first-scan rows; the winner takes the
			// free episode 4, with the number it was written with alongside.
			number: 2,
			mode:   library.NumberingAbsolute,
			episodes: []storedEpisodeWant{
				{number: 2, absolute: ptrTo(5)},
				{number: 3, absolute: ptrTo(6)},
				{number: 4, absolute: ptrTo(6)},
			},
		},
	})
}

// TestWriteEpisodesReportsAbsoluteSameScanDuplicateAsSuch covers the other
// side of #427's written-number test in an absolute season, where the number
// as written and the stored EpisodeNumber differ. See scenario 20 in the file
// header.
//
// Nothing is renumbered: the second scan only adds "05 - Anfang.mp4", which
// sorts first, wins written slot 5 and is queued for episode 2 — the slot "05 -
// Folge.mp4", the loser, still holds. Both wrote 5, so this is a genuine
// same-scan duplicate and the blocked winner must say so. A comparison that
// read the holder's number from AbsoluteNumber and the blocked file's from
// EpisodeNumber, or the other way round, would see 5 against 2 and call it
// ReasonEpisodeSlotHeld.
func TestWriteEpisodesReportsAbsoluteSameScanDuplicateAsSuch(t *testing.T) {
	// Attributes checked: the exact findings of the second reconcileSeries —
	// naming.ReasonDuplicateEpisode for both 05 files — and the stored rows,
	// unchanged.
	t.Parallel()

	s, lib, current := indexDarkWithAbsoluteSeasonTwo(t)

	const winner = "Dark/Season 2/05 - Anfang.mp4"
	addSeasonFile(t, s, lib, current, winner)

	findings := rescan(t, s, lib, current)

	want := []finding{
		{"Dark/Season 2/05 - Folge.mp4", naming.ReasonDuplicateEpisode},
		{winner, naming.ReasonDuplicateEpisode},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the second scan reports %v, want %v — both files wrote 5 in one absolute season, "+
			"so the winner's blocked write is the duplicate its sibling finding already explains",
			findings, want)
	}

	checkStoredSeasons(t, s, lib, darkWithAbsoluteSeasonTwo)
}

// TestWriteEpisodesReportsSeasonFolderLoserOfAnotherSlotAsSlotHeld covers
// #427 for a holder that lost a naming.ReasonDuplicateSeasonFolder claim —
// scenario 14's shape, but with the two folders numbered differently. See
// scenario 21 in the file header.
//
// The first scan reads "Staffel 02" as absolute, storing 05 and 06 at episodes
// 2 and 3. The second adds "Season 2/03 - Neu.mp4", and "Season 2" beats
// "Staffel 02" for season 2's claim, so both Staffel files are rejected and
// keep their rows. Season 2 now holds only Neu, written 3, which is queued for
// episode 3 — held by Staffel's 06, which wrote 6. Parsed, but no rival for
// that slot, so Neu is blocked rather than duplicated.
//
// That leaves season 2 stored as season-relative over rows still carrying
// AbsoluteNumber 5 and 6. A third scan of the unchanged tree shows this is
// stable rather than half-written, and a fourth with Neu gone shows it clears:
// Staffel 02 wins season 2 back as absolute (#467).
func TestWriteEpisodesReportsSeasonFolderLoserOfAnotherSlotAsSlotHeld(t *testing.T) {
	// Attributes checked: the exact findings of the second reconcileSeries —
	// both Staffel files' naming.ReasonDuplicateSeasonFolder and Neu's
	// ReasonEpisodeSlotHeld — and the stored season 2 mode and episode rows;
	// the same findings and rows after an unchanged third pass; and no
	// findings and darkWithAbsoluteSeasonTwo's rows after a fourth without Neu.
	t.Parallel()

	s, lib := reconciler(t)
	current := make(map[string]library.MediaFile)
	seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)
	seasonEpisodes(t, s, lib, current, "Dark/Staffel 02", 5, 6)

	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case is "+
			"about", findings)
	}
	checkStoredSeasons(t, s, lib, darkWithAbsoluteSeasonTwo)

	const neu = "Dark/Season 2/03 - Neu.mp4"
	addSeasonFile(t, s, lib, current, neu)

	findings := rescan(t, s, lib, current)

	want := []finding{
		{"Dark/Staffel 02/05 - Folge.mp4", naming.ReasonDuplicateSeasonFolder},
		{"Dark/Staffel 02/06 - Folge.mp4", naming.ReasonDuplicateSeasonFolder},
		{neu, ReasonEpisodeSlotHeld},
	}
	if !slices.Equal(findings, want) {
		t.Errorf("the second scan reports %v, want %v — Staffel 02's 06 holds the slot Neu wants, "+
			"but it wrote 6 and Neu wrote 3, so it blocks Neu rather than duplicating it",
			findings, want)
	}

	relabelled := []storedSeasonWant{
		darkWithAbsoluteSeasonTwo[0],
		{
			// The season row is keyed by number, so it takes the winning
			// folder's FolderName and mode. The Staffel files lost the claim,
			// were never queued, and keep their rows, absolute numbers and all
			// (#333). Neu was refused as slot-held, so it has no row to add.
			number: 2,
			mode:   library.NumberingSeasonRelative,
			episodes: []storedEpisodeWant{
				{number: 2, absolute: ptrTo(5)},
				{number: 3, absolute: ptrTo(6)},
			},
		},
	}
	checkStoredSeasons(t, s, lib, relabelled)

	// A relative season over absolute rows is a fixed point, not a write still
	// in flight: an unchanged tree finds the season row already matching and
	// Neu blocked by the same row, so the third scan changes nothing (#467).
	if third := rescan(t, s, lib, current); !slices.Equal(third, want) {
		t.Errorf("an unchanged third scan reports %v, want %v — the second scan's state is a fixed "+
			"point, not a pending write", third, want)
	}
	checkStoredSeasons(t, s, lib, relabelled)

	// Neu never got an episode row, so dropping it from current is all the
	// removal this case needs — its media_file row, which a real scan's removal
	// pass would tombstone, holds no slot:
	// Staffel 02 is the only claimant again and reads as absolute once more.
	delete(current, neu)
	if fourth := rescan(t, s, lib, current); len(fourth) != 0 {
		t.Errorf("the scan after Neu is gone reports %v, want nothing — Staffel 02 holds season 2 "+
			"unopposed", fourth)
	}
	checkStoredSeasons(t, s, lib, darkWithAbsoluteSeasonTwo)
}

// TestEpisodeWritten covers the number writeEpisodes and holds compare an
// episode row on. See scenario 22 in the file header.
func TestEpisodeWritten(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		episode library.Episode
		want    int
	}{
		{
			name:    "an absolutely numbered row was written with its AbsoluteNumber",
			episode: library.Episode{EpisodeNumber: 2, AbsoluteNumber: ptrTo(5)},
			want:    5,
		},
		{
			name:    "any other row was written with its EpisodeNumber",
			episode: library.Episode{EpisodeNumber: 3},
			want:    3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: episodeWritten's return value.
			t.Parallel()

			if got := episodeWritten(tc.episode); got != tc.want {
				t.Errorf("episodeWritten(%+v) = %d, want %d", tc.episode, got, tc.want)
			}
		})
	}
}

// rootSlotHeldWarning is the message reconcileSeries logs when a root's
// slot-held entries run past maxRootEpisodeSlotHeldFindings, as slog's JSON
// handler writes it.
const rootSlotHeldWarning = `"msg":"one library root produced more held-episode-slot findings than this scan will report individually"`

// checkRootSlotHeldWarning asserts that log, a JSON handler's output, carries
// exactly one root slot-held warning when findings is positive — at WARN, for
// lib, with that many findings and maxRootEpisodeSlotHeldFindings as its limit
// — and none at all when findings is zero.
func checkRootSlotHeldWarning(t *testing.T, log string, lib library.Library, findings int) {
	t.Helper()

	var lines []string
	for line := range strings.Lines(log) {
		if strings.Contains(line, rootSlotHeldWarning) {
			lines = append(lines, line)
		}
	}

	if findings == 0 {
		if len(lines) != 0 {
			t.Errorf("log carries %q, want no root slot-held warning — the root cap was not exceeded",
				lines)
		}
		return
	}
	if len(lines) != 1 {
		t.Fatalf("log = %s, want exactly one root slot-held warning, got %d", log, len(lines))
	}
	for _, want := range []string{
		`"level":"WARN"`,
		fmt.Sprintf(`"library":%q`, lib.Name),
		fmt.Sprintf(`"findings":%d`, findings),
		fmt.Sprintf(`"limit":%d`, maxRootEpisodeSlotHeldFindings),
	} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("the root slot-held warning is %s, want it to carry %s", lines[0], want)
		}
	}
}

// cascadeFolder is one series folder of scenario 23's fixture.
type cascadeFolder struct {
	// name is the series folder.
	name string
	// blocked is how many of its season 2 files the cascade blocks.
	blocked int
}

// cascadeTop is the highest number season 2 of a cascadeFolder with blocked
// files is written with: the slot the lookalike twin claims, above every file
// the cascade blocks.
func cascadeTop(blocked int) int {
	return 5 + blocked
}

// seedCascadeFolder adds one cascadeFolder's first-scan files to current:
// season 1 written 1, 2 and 3, and season 2 written 5 through
// cascadeTop(blocked), which continues season 1's count and is read as
// absolute — stored at the number as written minus 3, the same shape as
// darkWithAbsoluteSeasonTwo at a size of the scenario's choosing.
func seedCascadeFolder(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile, folder cascadeFolder) {
	t.Helper()

	seasonEpisodes(t, s, lib, current, folder.name+"/Season 1", 1, 2, 3)
	numbers := make([]int, 0, folder.blocked+1)
	for n := 5; n <= cascadeTop(folder.blocked); n++ {
		numbers = append(numbers, n)
	}
	seasonEpisodes(t, s, lib, current, folder.name+"/Season 2", numbers...)
}

// armCascadeFolder turns one seeded cascadeFolder into scenario 18's second
// scan at scale: season 1's third file leaves current, so season 2's anchor
// falls from 3 to 2 and every season 2 file wants the slot one above its
// stored one, and a lookalike twin of the top file withholds that written slot
// from both its claimants. The top file's stale row then blocks the file below
// it, whose own unmoved row blocks the next, down to the file written 5 —
// folder.blocked files in all, each held by a parsed holder that wrote a
// different number.
func armCascadeFolder(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile, folder cascadeFolder) {
	t.Helper()

	delete(current, folder.name+"/Season 1/03 - Folge.mp4")
	addSeasonFile(t, s, lib, current, fmt.Sprintf("%s/Season 2/%02d - Folge.m4v", folder.name, cascadeTop(folder.blocked)))
}

// cascadeFindings is what one armed cascadeFolder reports when kept of its
// individual ReasonEpisodeSlotHeld entries survive: the twin's and the indexed
// claimant's lookalike findings, which no slot-held cap touches, then the
// first kept blocked files in path order. A caller whose folder folds or runs
// past the root budget appends the stand-in finding itself.
func cascadeFindings(folder cascadeFolder, kept int) []finding {
	top := cascadeTop(folder.blocked)
	// The lookalike pair leads despite sorting after the blocked files:
	// reconcileSeries appends a folder's unmatched findings before writeEpisodes'.
	want := []finding{
		{fmt.Sprintf("%s/Season 2/%02d - Folge.m4v", folder.name, top), naming.ReasonConfusableEpisode},
		{fmt.Sprintf("%s/Season 2/%02d - Folge.mp4", folder.name, top), ReasonConfusableEpisodeIndexed},
	}
	for n := 5; n < 5+kept; n++ {
		want = append(want, finding{fmt.Sprintf("%s/Season 2/%02d - Folge.mp4", folder.name, n), ReasonEpisodeSlotHeld})
	}
	return want
}

// TestReconcileSeriesCapsCascadeSlotHeldPerRoot covers #464 against the
// cascade #427 made reportable: a withheld lookalike's stale row blocking the
// sibling renumbered into it, whose own unmoved row blocks the next, so every
// file below the twin reports ReasonEpisodeSlotHeld. writeEpisodes folds one
// folder's cascade past maxEpisodeSlotHeldFindings; reconcileSeries then caps
// what several folders' cascades add up to at maxRootEpisodeSlotHeldFindings.
// See scenario 23 in the file header.
func TestReconcileSeriesCapsCascadeSlotHeldPerRoot(t *testing.T) {
	t.Parallel()

	dark := cascadeFolder{"Dark", maxEpisodeSlotHeldFindings + 1}
	alpha, bravo, charlie := cascadeFolder{"Alpha", 20}, cascadeFolder{"Bravo", 20}, cascadeFolder{"Charlie", 20}
	charlieTen := cascadeFolder{"Charlie", 10}

	tests := []struct {
		name    string
		folders []cascadeFolder
		want    []finding
		// warned is the findings attribute of the root slot-held warning, or
		// zero where none may be logged.
		warned int
	}{
		{
			name:    "one folder past the per-folder cap folds into its own aggregate and stays within the root's",
			folders: []cascadeFolder{dark},
			want:    append(cascadeFindings(dark, 0), finding{"Dark", ReasonEpisodeSlotHeldTruncated}),
			// warned left zero: the fold leaves one slot-held entry for the root.
		},
		{
			name:    "three folders of twenty keep the root's first fifty and name the folder the cap cut",
			folders: []cascadeFolder{alpha, bravo, charlie},
			want: slices.Concat(
				cascadeFindings(alpha, 20),
				cascadeFindings(bravo, 20),
				cascadeFindings(charlie, 10),
				[]finding{{"Charlie", ReasonEpisodeSlotHeldRootTruncated}},
			),
			warned: 60,
		},
		{
			name:    "folders adding up to exactly the root cap report every blocked file individually",
			folders: []cascadeFolder{alpha, bravo, charlieTen},
			want: slices.Concat(
				cascadeFindings(alpha, 20),
				cascadeFindings(bravo, 20),
				cascadeFindings(charlieTen, 10),
			),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact findings of the second
			// reconcileSeries, in order, and the root slot-held WARN line's
			// presence, level, library, findings and limit.
			t.Parallel()

			s, lib := reconciler(t)
			current := make(map[string]library.MediaFile)
			for _, folder := range tc.folders {
				seedCascadeFolder(t, s, lib, current, folder)
			}
			if findings := reconcile(t, s, lib, current); len(findings) != 0 {
				t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case "+
					"is about", findings)
			}

			for _, folder := range tc.folders {
				armCascadeFolder(t, s, lib, current, folder)
			}
			// Swapped in only now, so the warning checked below can only be the
			// second scan's.
			var log strings.Builder
			s.logger = slog.New(slog.NewJSONHandler(&log, nil))

			findings := rescan(t, s, lib, current)

			if !slices.Equal(findings, tc.want) {
				t.Errorf("the second scan reports %d findings %v, want %d %v", len(findings), findings,
					len(tc.want), tc.want)
			}
			checkRootSlotHeldWarning(t, log.String(), lib, tc.warned)
		})
	}
}

// floodFolder is one series folder of scenario 24's fixture.
type floodFolder struct {
	// name is the series folder.
	name string
	// blocked is how many replacement files the folder's flood blocks.
	blocked int
}

// floodFolders names count floodFolders "Serie 00", "Serie 01" and on, each
// blocking blocked files — zero-padded so their path order is their numeric
// one, and all sorting before "Z".
func floodFolders(count, blocked int) []floodFolder {
	folders := make([]floodFolder, count)
	for i := range folders {
		folders[i] = floodFolder{fmt.Sprintf("Serie %02d", i), blocked}
	}
	return folders
}

// floodPath is the nth replacement file of a floodFolder's flooded season.
func floodPath(folder string, n int) string {
	return fmt.Sprintf("%s/Season 1/%02d - Replacement.mp4", folder, n)
}

// floodFindings is the first kept individual ReasonEpisodeSlotHeld entries one
// floodFolder reports, in path order.
func floodFindings(folder string, kept int) []finding {
	want := make([]finding, 0, kept)
	for n := 1; n <= kept; n++ {
		want = append(want, finding{floodPath(folder, n), ReasonEpisodeSlotHeld})
	}
	return want
}

// floodRoot runs scenario 13's flood over every folder at once: a first scan
// indexes each folder's season 1 at episodes 1 through blocked, and a second
// replaces every one of those files with a same-numbered file current never
// held before, so each replacement collides with a stale row this scan never
// handed to naming.ParseSeries. It returns the second scan's findings, the
// JSON log that scan alone wrote, and the library both scans ran under, which
// checkRootSlotHeldWarning matches the log against.
func floodRoot(t *testing.T, folders []floodFolder) ([]finding, string, library.Library) {
	t.Helper()

	s, lib := reconciler(t)
	current := make(map[string]library.MediaFile)
	for _, folder := range folders {
		numbers := make([]int, folder.blocked)
		for i := range numbers {
			numbers[i] = i + 1
		}
		seasonEpisodes(t, s, lib, current, folder.name+"/Season 1", numbers...)
	}
	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing — the second scan is what this case is "+
			"about", findings)
	}

	current = make(map[string]library.MediaFile)
	for _, folder := range folders {
		for n := 1; n <= folder.blocked; n++ {
			addSeasonFile(t, s, lib, current, floodPath(folder.name, n))
		}
	}
	var log strings.Builder
	s.logger = slog.New(slog.NewJSONHandler(&log, nil))

	return rescan(t, s, lib, current), log.String(), lib
}

// TestReconcileSeriesSlotHeldRootCapIgnoresFolderCount covers the other half of
// #464: that the per-root bound is one number however many folders spend it,
// and that a folder's own ReasonEpisodeSlotHeldTruncated is spent against it
// like any individual entry — otherwise five hundred folders of fifty-one
// files would buy one aggregate each. See scenario 24 in the file header.
func TestReconcileSeriesSlotHeldRootCapIgnoresFolderCount(t *testing.T) {
	t.Parallel()

	// The first fifty entries of any root whose first three folders block
	// twenty files each.
	firstFifty := slices.Concat(
		floodFindings("Serie 00", 20),
		floodFindings("Serie 01", 20),
		floodFindings("Serie 02", 10),
		[]finding{{"Serie 02", ReasonEpisodeSlotHeldRootTruncated}},
	)

	var fiftySingles []finding
	for i := range 50 {
		fiftySingles = append(fiftySingles, floodFindings(fmt.Sprintf("Serie %02d", i), 1)...)
	}

	tests := []struct {
		name    string
		folders []floodFolder
		want    []finding
		// warned is the findings attribute the root slot-held warning must
		// carry: every slot-held entry the root produced, kept or dropped.
		warned int
	}{
		{
			name:    "three folders of twenty",
			folders: floodFolders(3, 20),
			want:    firstFifty,
			warned:  60,
		},
		{
			name:    "six folders of twenty report no more than three do",
			folders: floodFolders(6, 20),
			want:    firstFifty,
			warned:  120,
		},
		{
			name:    "a folder's own aggregate past the root cap is dropped like any entry",
			folders: append(floodFolders(50, 1), floodFolder{"Z", maxEpisodeSlotHeldFindings + 1}),
			want:    append(fiftySingles, finding{"Z", ReasonEpisodeSlotHeldRootTruncated}),
			// Fifty singles plus Z's aggregate once, not its fifty-one blocked files.
			warned: 51,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the exact findings of the second
			// reconcileSeries, in order — maxRootEpisodeSlotHeldFindings
			// slot-held entries and one stand-in — and the WARN line's findings
			// and limit.
			t.Parallel()

			findings, log, lib := floodRoot(t, tc.folders)

			if !slices.Equal(findings, tc.want) {
				t.Errorf("the second scan reports %d findings %v, want %d %v", len(findings), findings,
					len(tc.want), tc.want)
			}
			checkRootSlotHeldWarning(t, log, lib, tc.warned)
		})
	}
}

// TestReconcileSeriesNumberingOverride covers the wiring issue #45 adds: that
// s.numberingOverrides, keyed by library name and then by series folder name,
// reaches naming.ParseSeries in place of its own detection. The override rules
// themselves — a series-wide default, a season-specific entry winning over it —
// are naming's own subject, covered exhaustively in numbering_test.go's
// scenario 10; what this file adds is that the key reconcileSeries looks up
// with is the one Options.NumberingOverrides is documented to expect. It also
// pins the log lines logUnmatchedOverrides writes for an entry this scan never
// matched; see scenario 16 in the file header.
func TestReconcileSeriesNumberingOverride(t *testing.T) {
	t.Parallel()

	t.Run("a season override reaches the parser and is stored", func(t *testing.T) {
		t.Parallel()

		s, lib := reconciler(t)
		s.numberingOverrides = map[string]map[string]naming.Override{
			lib.Name: {
				"Dark": {Seasons: map[int]library.NumberingMode{2: library.NumberingSeasonRelative}},
			},
		}

		current := seriesFolders(lib.ID, nil)
		seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)
		// Without the override this resolves NumberingAbsolute: its minimum, 5,
		// is past season 1's highest as written, 3.
		seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6)

		reconcile(t, s, lib, current)

		checkStoredSeasons(t, s, lib, []storedSeasonWant{
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []storedEpisodeWant{
					{number: 1}, {number: 2}, {number: 3},
				},
			},
			{
				number: 2,
				mode:   library.NumberingSeasonRelative,
				episodes: []storedEpisodeWant{
					{number: 5}, {number: 6},
				},
			},
		})
	})

	t.Run("an override configured under a different library name does not apply", func(t *testing.T) {
		t.Parallel()

		s, lib := reconciler(t)
		s.numberingOverrides = map[string]map[string]naming.Override{
			"a different library": {
				"Dark": {Seasons: map[int]library.NumberingMode{2: library.NumberingSeasonRelative}},
			},
		}

		current := seriesFolders(lib.ID, nil)
		seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)
		seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6)

		reconcile(t, s, lib, current)

		checkStoredSeasons(t, s, lib, []storedSeasonWant{
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []storedEpisodeWant{
					{number: 1}, {number: 2}, {number: 3},
				},
			},
			{
				// Detection runs as though nothing were configured: the map
				// holds an entry, but not under this library's own name.
				number: 2,
				mode:   library.NumberingAbsolute,
				episodes: []storedEpisodeWant{
					{number: 2, absolute: ptrTo(5)},
					{number: 3, absolute: ptrTo(6)},
				},
			},
		})
	})

	t.Run("the key is the series folder name, not the title parsed out of it", func(t *testing.T) {
		// Attributes checked: the stored Season.NumberingMode for a folder
		// carrying a year, under an override keyed by the folder and under one
		// keyed by the title that folder parses to.
		t.Parallel()

		// A series folder is routinely "Dark (2017)" while the title the index
		// stores is "Dark", and the two are only the same string for a folder
		// with no year on it. The configuration documents the folder as the key
		// — "the same key the scanner already uses" — so a fixture whose folder
		// carries a year is the only one that can tell the two apart.
		const folder = "Dark (2017)"

		// The season numbers are what make the override observable: season 2's
		// minimum, 5, is above the threshold and below season 1's highest as
		// written, 10, so detection can place it in neither reading.
		seed := func(t *testing.T, key string) (*Scanner, library.Library) {
			t.Helper()

			s, lib := reconciler(t)
			s.numberingOverrides = map[string]map[string]naming.Override{
				lib.Name: {
					key: {Seasons: map[int]library.NumberingMode{2: library.NumberingSeasonRelative}},
				},
			}

			current := seriesFolders(lib.ID, nil)
			seasonEpisodes(t, s, lib, current, folder+"/Season 1", 1, 2, 10)
			seasonEpisodes(t, s, lib, current, folder+"/Season 2", 5, 6)

			reconcile(t, s, lib, current)
			return s, lib
		}

		byFolder, folderLib := seed(t, folder)
		checkStoredSeasons(t, byFolder, folderLib, []storedSeasonWant{
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []storedEpisodeWant{
					{number: 1}, {number: 2}, {number: 10},
				},
			},
			{
				number: 2,
				mode:   library.NumberingSeasonRelative,
				episodes: []storedEpisodeWant{
					{number: 5}, {number: 6},
				},
			},
		})

		byTitle, titleLib := seed(t, "Dark")
		checkStoredSeasons(t, byTitle, titleLib, []storedSeasonWant{
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []storedEpisodeWant{
					{number: 1}, {number: 2}, {number: 10},
				},
			},
			{
				// Nothing matched, so the season is left as detection found it.
				number: 2,
				mode:   library.NumberingAmbiguous,
				episodes: []storedEpisodeWant{
					{number: 5}, {number: 6},
				},
			},
		})
	})

	t.Run("a season an override resolves is no longer counted as ambiguous in the report", func(t *testing.T) {
		// Attributes checked: LibrarySummary.AmbiguousSeasons, with and
		// without the override that resolves the one ambiguous season.
		t.Parallel()

		// The count is the whole reason an operator reaches for an override:
		// the contract's scan report counts ambiguous seasons per root and has
		// nowhere to name them, so the count going to zero is how a household
		// sees that what it configured took effect. reconcileSeries is called
		// directly rather than through this file's reconcile helper, which
		// discards the summary that is the subject here.
		seed := func(t *testing.T, configured bool) int {
			t.Helper()

			s, lib := reconciler(t)
			if configured {
				s.numberingOverrides = map[string]map[string]naming.Override{
					lib.Name: {
						"Dark": {Seasons: map[int]library.NumberingMode{2: library.NumberingSeasonRelative}},
					},
				}
			}

			current := seriesFolders(lib.ID, nil)
			seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 10)
			// Minimum 5: above MaxSeasonRelativeStart and below season 1's
			// highest as written, which is neither reading.
			seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6)

			var summary LibrarySummary
			if _, err := (&rootPass{
				scanner: s, lib: lib,
				plan: (&rootPass{
					scanner: s, lib: lib, routes: routedFiles{episodes: current},
					walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: rootIndex{},
				}).planSeries(),
				routes: routedFiles{episodes: current}, removed: nil, index: rootIndex{}, images: nil, desc: nil,
				summary: &summary, reapable: nil,
			}).reconcileSeries(t.Context()); err != nil {
				t.Fatalf("reconcileSeries over %d files: %v", len(current), err)
			}
			if summary.AmbiguousSeasons == nil {
				t.Fatal("LibrarySummary.AmbiguousSeasons = nil, want a count — the field is the " +
					"report's only record that a season could not be classified, and a nil one " +
					"is indistinguishable from a root that was never scanned")
			}
			return *summary.AmbiguousSeasons
		}

		if got := seed(t, false); got != 1 {
			t.Fatalf("AmbiguousSeasons = %d with nothing configured, want 1 — this case is only "+
				"interesting if the fixture has a season detection cannot classify", got)
		}

		if resolved := seed(t, true); resolved != 0 {
			t.Errorf("AmbiguousSeasons = %d with season 2 overridden, want 0 — an override that "+
				"leaves the season counted in the report tells the household its configuration "+
				"did nothing", resolved)
		}
	})

	// The next three subtests cover #306: a configured override that never
	// matched a folder or a season during a scan is logged, once per entry,
	// rather than left silent — and an override that did match logs nothing,
	// which is what tells the two cases apart from the log alone.
	t.Run("an override naming a series this scan never found logs once, not as an error", func(t *testing.T) {
		t.Parallel()

		s, lib := reconciler(t)
		var log strings.Builder
		s.logger = slog.New(slog.NewJSONHandler(&log, nil))
		s.numberingOverrides = map[string]map[string]naming.Override{
			lib.Name: {
				"Ghost Series": {Series: library.NumberingSeasonRelative},
			},
		}

		current := seriesFolders(lib.ID, nil)
		seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)

		// reconcile itself fails the test on any error returned, which is what
		// stands in for "not a scan error" here: an unmatched override that
		// tripped one would never reach the assertions below.
		reconcile(t, s, lib, current)

		written := log.String()
		if !strings.Contains(written, `"msg":"a configured numbering override matched no series folder"`) {
			t.Errorf("log = %s, want a line naming the unmatched series override", written)
		}
		if !strings.Contains(written, `"series":"Ghost Series"`) {
			t.Errorf("log = %s, want the unmatched line to name the configured series %q", written, "Ghost Series")
		}
		if strings.Contains(written, "matched no season") {
			t.Errorf("log = %s, want no unmatched-season line — the series itself never matched, "+
				"so there is no matched folder for a season to be missing from", written)
		}
	})

	t.Run("an override naming a season its series does not have logs once, not as an error", func(t *testing.T) {
		t.Parallel()

		s, lib := reconciler(t)
		var log strings.Builder
		s.logger = slog.New(slog.NewJSONHandler(&log, nil))
		s.numberingOverrides = map[string]map[string]naming.Override{
			lib.Name: {
				"Dark": {Seasons: map[int]library.NumberingMode{5: library.NumberingSeasonRelative}},
			},
		}

		current := seriesFolders(lib.ID, nil)
		seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)

		reconcile(t, s, lib, current)

		written := log.String()
		if !strings.Contains(written, `"msg":"a configured numbering override matched no season"`) {
			t.Errorf("log = %s, want a line naming the unmatched season override", written)
		}
		if !strings.Contains(written, `"series":"Dark"`) || !strings.Contains(written, `"season":5`) {
			t.Errorf("log = %s, want the unmatched line to name series %q and season 5", written, "Dark")
		}
		if strings.Contains(written, "matched no series folder") {
			t.Errorf("log = %s, want no unmatched-series line — %q itself matched this scan's own "+
				"folder, only its season 5 entry did not", written, "Dark")
		}
	})

	t.Run("an override that matches both its series and its season logs nothing", func(t *testing.T) {
		t.Parallel()

		s, lib := reconciler(t)
		var log strings.Builder
		s.logger = slog.New(slog.NewJSONHandler(&log, nil))
		s.numberingOverrides = map[string]map[string]naming.Override{
			lib.Name: {
				"Dark": {Seasons: map[int]library.NumberingMode{2: library.NumberingSeasonRelative}},
			},
		}

		current := seriesFolders(lib.ID, nil)
		seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2, 3)
		seasonEpisodes(t, s, lib, current, "Dark/Season 2", 5, 6)

		reconcile(t, s, lib, current)

		if written := log.String(); strings.Contains(written, "matched no") {
			t.Errorf("log = %s, want nothing about an unmatched override — this scan's own folder "+
				"and season are exactly what the configured override names", written)
		}
	})

	// #461: naming.ParsedSeries leaves a withheld season out of Seasons, so a
	// season the scan found but would not place must still count as matched.
	// Season 5 is in every row's override as the control — it exists nowhere, so
	// its line is the one expected, and a log silenced altogether cannot pass.
	t.Run("an override for a season this scan withheld is not logged as unmatched", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// seed adds the row's files under "Dark", every one of them leaving
			// season 1 withheld rather than placed.
			seed func(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile)
		}{
			{
				// The case as reported: the two spellings of season 1 render
				// alike, so the season is withheld whole and the folder places
				// nothing at all.
				name: "lookalike season folders",
				seed: func(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile) {
					seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
					seasonEpisodes(t, s, lib, current, "Dark/ Season 1", 1, 2)
				},
			},
			{
				// Two files whose names differ only by extension claim episode 1,
				// so the slot is withheld as a lookalike and, being the season's
				// only one, leaves the season in WithheldEpisodes alone.
				name: "every episode slot withheld",
				seed: func(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile) {
					seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1)
					addSeasonFile(t, s, lib, current, "Dark/Season 1/01 - Folge.m4v")
				},
			},
			{
				// A placed season 2 gets the series written, so season 1 is missed
				// by the per-season loop rather than by the early continue.
				name: "withheld beside a placed season",
				seed: func(t *testing.T, s *Scanner, lib library.Library, current map[string]library.MediaFile) {
					seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
					seasonEpisodes(t, s, lib, current, "Dark/ Season 1", 1, 2)
					seasonEpisodes(t, s, lib, current, "Dark/Season 2", 1, 2)
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the number of "matched no" lines logged, and
				// the message and season the one expected line carries.
				t.Parallel()

				s, lib := reconciler(t)
				var log strings.Builder
				s.logger = slog.New(slog.NewJSONHandler(&log, nil))
				s.numberingOverrides = map[string]map[string]naming.Override{
					lib.Name: {
						"Dark": {Seasons: map[int]library.NumberingMode{
							1: library.NumberingSeasonRelative,
							5: library.NumberingSeasonRelative,
						}},
					},
				}

				current := seriesFolders(lib.ID, nil)
				tc.seed(t, s, lib, current)

				reconcile(t, s, lib, current)

				written := log.String()
				if got := strings.Count(written, "matched no"); got != 1 {
					t.Errorf("log = %s, want exactly one unmatched-override line (%d found) — season 1 "+
						"is in this scan, only withheld, and the scan report already says why", written, got)
				}
				if !strings.Contains(written, `"msg":"a configured numbering override matched no season"`) {
					t.Errorf("log = %s, want a line naming the unmatched season override", written)
				}
				if !strings.Contains(written, `"season":5`) {
					t.Errorf("log = %s, want the unmatched line to name season 5", written)
				}
			})
		}
	})
}

// TestLoadRootGroupsEverySeriesInTheRoot covers the regrouping #61 moved into
// Go: the seasons and the episodes of a whole root arrive as one flat slice
// each, and loadRoot has to file them back under the series they belong to.
// See scenario 10 in the file header.
//
// Three series rather than one, which is the whole of what makes this
// falsifiable. Every other scenario in this file holds a single series folder,
// so a regrouping keyed on anything at all — the last series iterated, a shared
// bucket, a loop variable — would still produce exactly the right index for
// them. Here it cannot: the three carry a different number of seasons each,
// one of them a season number the others do not have, and every episode is
// looked up by the file it plays from, so a series whose rows were overwritten
// by the next one's shows up as a missing key rather than as a count that
// happens to add up.
func TestLoadRootGroupsEverySeriesInTheRoot(t *testing.T) {
	// Attributes checked: the folder names index.series is keyed by and each
	// Series.FolderName, len(index.seasons) and each bucket's season numbers and
	// Season.SeriesID, and the Episode.MediaFileID, SeriesID, SeasonID,
	// SeasonNumber and EpisodeNumber index.episodes holds per file.
	t.Parallel()

	s, lib := reconciler(t)

	type seasonFixture struct {
		// number is the season folder's number, which is also the season number
		// every episode below it resolves against.
		number int
		// episodes are the numbers the files under it are named with. Each set
		// starts at 1, so every season here resolves season-relative and the
		// stored numbers are the ones written below — this scenario is about
		// which series a row lands under, not about how it was numbered.
		episodes []int
	}
	type seriesFixture struct {
		// folder is the series folder, and the key index.series is built on.
		folder string
		// seasons are the season folders under it.
		seasons []seasonFixture
	}

	fixtures := []seriesFixture{
		{folder: "Babylon Berlin", seasons: []seasonFixture{
			{number: 1, episodes: []int{1, 2}},
			{number: 2, episodes: []int{1, 2, 3}},
		}},
		{folder: "Dark", seasons: []seasonFixture{
			{number: 1, episodes: []int{1, 2, 3}},
			{number: 2, episodes: []int{1, 2}},
			// A season number no other series in this root has, so a bucket
			// handed to the wrong series is a wrong season number and not
			// merely a wrong count.
			{number: 3, episodes: []int{1}},
		}},
		{folder: "Der Tatortreiniger", seasons: []seasonFixture{
			{number: 1, episodes: []int{1}},
		}},
	}

	current := make(map[string]library.MediaFile)
	total := 0
	for _, series := range fixtures {
		for _, season := range series.seasons {
			seasonEpisodes(t, s, lib, current,
				fmt.Sprintf("%s/Season %d", series.folder, season.number), season.episodes...)
			total += len(season.episodes)
		}
	}

	// A real pass writes the rows, so what loadRoot reads back is the index a
	// scan would actually have left rather than rows this test wrote straight
	// into the tables.
	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the scan reports %v, want nothing — every file here is an ordinary numbered "+
			"episode under a season folder, and the index it leaves behind is the subject", findings)
	}

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loadRoot() = %v, want the root's index", err)
	}

	if len(index.series) != len(fixtures) {
		t.Fatalf("index.series holds %d series, want %d — a rescan compares each folder against "+
			"this map, and a series missing from it is one written again from scratch",
			len(index.series), len(fixtures))
	}
	if len(index.seasons) != len(fixtures) {
		t.Errorf("index.seasons holds %d series' worth of seasons, want %d — one bucket per "+
			"series, and a grouping keyed on anything but the season's own SeriesID collapses "+
			"them into fewer", len(index.seasons), len(fixtures))
	}
	if len(index.episodes) != total {
		t.Errorf("index.episodes holds %d episodes, want %d — the map spans the whole root and is "+
			"keyed by MediaFileID, so a short one is a series whose rows never arrived",
			len(index.episodes), total)
	}
	if len(index.files) != total {
		t.Errorf("index.files holds %d files, want %d", len(index.files), total)
	}

	for _, fixture := range fixtures {
		series, ok := index.series[fixture.folder]
		if !ok {
			t.Errorf("index.series has no entry for %q; it is keyed by folder name", fixture.folder)
			continue
		}
		if series.FolderName != fixture.folder {
			t.Errorf("index.series[%q].FolderName = %q, want the key it was filed under",
				fixture.folder, series.FolderName)
		}

		byNumber := index.seasons[series.ID]
		if len(byNumber) != len(fixture.seasons) {
			t.Errorf("index.seasons[%q] holds %d seasons, want %d — %q's own, and no other "+
				"series'", fixture.folder, len(byNumber), len(fixture.seasons), fixture.folder)
		}

		for _, wantSeason := range fixture.seasons {
			season, ok := byNumber[wantSeason.number]
			if !ok {
				t.Errorf("index.seasons[%q] has no season %d; a season missing from the bucket is "+
					"one the next scan writes again and renumbers from nothing",
					fixture.folder, wantSeason.number)
				continue
			}
			if season.Number != wantSeason.number {
				t.Errorf("index.seasons[%q][%d] is season %d — the inner map is keyed by the "+
					"season's own number", fixture.folder, wantSeason.number, season.Number)
			}
			if season.SeriesID != series.ID {
				t.Errorf("index.seasons[%q][%d] belongs to series %q, want %q — a season filed "+
					"under the wrong series is one a scan then compares a different series' "+
					"folders against", fixture.folder, wantSeason.number, season.SeriesID, series.ID)
			}

			for _, number := range wantSeason.episodes {
				path := fmt.Sprintf("%s/Season %d/%02d - Folge.mp4",
					fixture.folder, wantSeason.number, number)
				file, seeded := current[path]
				if !seeded {
					t.Fatalf("the fixture holds no file at %q; the paths here and in "+
						"seasonEpisodes have to agree or nothing below is checking anything", path)
				}
				if stored, ok := index.byPath[path]; !ok || stored.ID != file.ID {
					t.Errorf("index.byPath[%q] = %q, want the seeded %q", path, stored.ID, file.ID)
				}

				episode, ok := index.episodes[file.ID]
				if !ok {
					t.Errorf("index.episodes has no entry for %q — the map is keyed by the file an "+
						"episode plays from, and a missing key reads as a new episode, so the next "+
						"scan rewrites the row and moves its timestamps", path)
					continue
				}
				if episode.MediaFileID != file.ID {
					t.Errorf("index.episodes[%q].MediaFileID = %q; the key and the row have to name "+
						"the same file", file.ID, episode.MediaFileID)
				}
				if episode.SeriesID != series.ID {
					t.Errorf("%q is filed under series %q, want %q", path, episode.SeriesID, series.ID)
				}
				if episode.SeasonID != season.ID {
					t.Errorf("%q is filed under season %q, want %q", path, episode.SeasonID, season.ID)
				}
				if episode.SeasonNumber != wantSeason.number || episode.EpisodeNumber != number {
					t.Errorf("%q is S%02dE%02d in the index, want S%02dE%02d", path,
						episode.SeasonNumber, episode.EpisodeNumber, wantSeason.number, number)
				}
			}
		}
	}
}

// TestLoadRootOnAnUnscannedRoot covers the state every root is in on its first
// scan. See scenario 11 in the file header.
func TestLoadRootOnAnUnscannedRoot(t *testing.T) {
	// Attributes checked: loadRoot's error, and the length of index.files,
	// index.series, index.seasons and index.episodes.
	t.Parallel()

	// Both by-library listings come back empty here and the grouping loops over
	// nothing. That still has to leave an index every later pass can read from:
	// a first scan reaches this before a single row has been written, and an
	// error here would abandon the root on the one run that has the most to do.
	s, lib := reconciler(t)

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loadRoot() over a root nothing has scanned = %v, want an empty index — this is "+
			"every root's first scan", err)
	}

	for _, tc := range []struct {
		name string
		got  int
	}{
		{name: "index.files", got: len(index.files)},
		{name: "index.series", got: len(index.series)},
		{name: "index.seasons", got: len(index.seasons)},
		{name: "index.episodes", got: len(index.episodes)},
	} {
		if tc.got != 0 {
			t.Errorf("%s holds %d entries, want none", tc.name, tc.got)
		}
	}
}

// TestLoadRootRefusesAnIndexOverTheCap covers maxIndexedFiles (#233): the
// boundary at which loadRoot still reads a root whole, and what it does the
// row past it. See scenario 12 in the file header.
func TestLoadRootRefusesAnIndexOverTheCap(t *testing.T) {
	// Attributes checked: loadRoot's error and index.files at exactly
	// maxIndexedFiles rows already indexed, then again one row past it, and
	// that a second call over the cap answers the same way rather than
	// self-healing.
	t.Parallel()

	s, lib := reconciler(t)

	// Seeded straight through Upsert rather than through a real scan of a
	// walked root: this bound is about the row count loadRoot finds already
	// indexed, not about how those rows got there or what a truncated walk
	// left behind — status_test.go's own scenario 9 is where a real,
	// two-hundred-thousand-entry walk belongs. Paying that same cost again
	// here, for a claim the walk has nothing to do with, would only double
	// this package's slowest fixture for no further coverage.
	for i := range maxIndexedFiles {
		if _, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID:    lib.ID,
			RelativePath: fmt.Sprintf("Film-%06d.mp4", i),
			Playable:     true,
		}); err != nil {
			t.Fatalf("seeding file %d of %d: %v", i, maxIndexedFiles, err)
		}
	}

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loadRoot() at exactly maxIndexedFiles rows = %v, want nil — the bound is a "+
			"ceiling on what loadRoot will read, not on what an index is allowed to hold, and "+
			"an off-by-one here would refuse a household's own honestly large library", err)
	}
	if len(index.files) != maxIndexedFiles {
		t.Fatalf("loadRoot() at exactly maxIndexedFiles rows returned %d files, want %d",
			len(index.files), maxIndexedFiles)
	}

	if _, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: "Film-one-too-many.mp4",
		Playable:     true,
	}); err != nil {
		t.Fatalf("seeding the row that crosses the cap: %v", err)
	}

	index, err = (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if !errors.Is(err, errRootIndexTooLarge) {
		t.Fatalf("loadRoot() one row past maxIndexedFiles = %v, want errRootIndexTooLarge — this "+
			"is #233's own bound: an index a repeatedly-truncated root grew past what one scan "+
			"will read has to refuse loudly rather than materialize it", err)
	}
	if len(index.files) != 0 || index.byPath != nil {
		t.Errorf("loadRoot() over the cap returned %+v, want the zero rootIndex — anything else "+
			"in it would mean the oversized read ran before the bound was checked, which is "+
			"exactly the unbounded materialization #233 is about", index)
	}

	// The refusal does not self-heal. Nothing below loadRoot in scanRoot ever
	// runs for a root that trips it — scanRoot returns on this error before
	// probeAll or removeVanished are reached — so nothing this package writes
	// can ever bring the count back under the cap on its own, and a second
	// call gets the identical answer rather than succeeding because the
	// first one already paid the cost of finding out.
	if _, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context()); !errors.Is(err, errRootIndexTooLarge) {
		t.Errorf("loadRoot() called again over the cap = %v, want errRootIndexTooLarge again — "+
			"an ordinary rescan does not get a root past this bound on its own", err)
	}
}

// byteCapRows is how many rows TestLoadRootRefusesAnIndexOverTheByteCap
// spreads maxIndexedBytes across: few enough that the row count stays far
// below maxIndexedFiles, so only the byte bound can be what refuses the read.
const byteCapRows = 1024

// multibytePath is a unique relative path for the ith row that is exactly
// width bytes of UTF-8 long, spelled mostly in "ü" — two bytes, one rune each —
// so its byte length is roughly twice its rune count.
//
// width must be at least the 14 bytes of its ASCII frame, "Film-NNNN-" and
// ".mp4"; an odd remainder is made up with a single ASCII "x".
func multibytePath(t *testing.T, i, width int) string {
	t.Helper()

	prefix := fmt.Sprintf("Film-%04d-", i)
	const suffix = ".mp4"
	fill := width - len(prefix) - len(suffix)
	if fill < 0 {
		t.Fatalf("multibytePath(%d, %d): width is below the %d-byte ASCII frame",
			i, width, len(prefix)+len(suffix))
	}
	path := prefix + strings.Repeat("ü", fill/2) + strings.Repeat("x", fill%2) + suffix
	if len(path) != width {
		t.Fatalf("multibytePath(%d, %d) built %d bytes", i, width, len(path))
	}
	return path
}

// TestLoadRootRefusesAnIndexOverTheByteCap covers maxIndexedBytes (#524): the
// boundary at which loadRoot still reads a root whole by the raw UTF-8 bytes
// of its stored relative paths, and what it does one path past it, for an
// index whose row count alone is nowhere near maxIndexedFiles. See scenario
// 28 in the file header.
func TestLoadRootRefusesAnIndexOverTheByteCap(t *testing.T) {
	// Attributes checked: loadRoot's error and index.files at exactly
	// maxIndexedBytes of stored path, then again one short path past it, and
	// that a second call over the cap answers the same way rather than
	// self-healing.
	t.Parallel()

	if byteCapRows+1 > maxIndexedFiles {
		t.Fatalf("byteCapRows+1 = %d is past maxIndexedFiles = %d, so the row cap rather than "+
			"the byte cap would be what this test observes", byteCapRows+1, maxIndexedFiles)
	}

	s, lib := reconciler(t)

	// Seeded straight through Upsert for the reason the row-count test gives:
	// the bound is about what loadRoot finds already indexed. A few long,
	// "ü"-heavy paths reach the byte cap with a thousandth of the rows a
	// walk-shaped fixture would need, and because each is about twice as
	// many bytes as runes, the over-cap index below is only about half the
	// cap in runes — a bound built on SQLite's character length() would load
	// it, which is exactly the undercount #524 closes.
	width := maxIndexedBytes / byteCapRows
	seededBytes, seededRunes := 0, 0
	for i := range byteCapRows {
		w := width
		if i == byteCapRows-1 {
			w = maxIndexedBytes - seededBytes
		}
		path := multibytePath(t, i, w)
		if _, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID:    lib.ID,
			RelativePath: path,
			Playable:     true,
		}); err != nil {
			t.Fatalf("seeding file %d of %d: %v", i, byteCapRows, err)
		}
		seededBytes += len(path)
		seededRunes += utf8.RuneCountInString(path)
	}
	if seededBytes != maxIndexedBytes {
		t.Fatalf("seeded %d path bytes, want exactly maxIndexedBytes = %d", seededBytes, maxIndexedBytes)
	}

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loadRoot() at exactly maxIndexedBytes of stored path = %v, want nil — the bound "+
			"is a ceiling on what loadRoot will read, and an off-by-one here would refuse a root "+
			"sitting exactly on it", err)
	}
	if len(index.files) != byteCapRows {
		t.Fatalf("loadRoot() at exactly maxIndexedBytes of stored path returned %d files, want %d",
			len(index.files), byteCapRows)
	}

	const overflow = "Film-one-byte-too-many.mp4"
	if _, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: overflow,
		Playable:     true,
	}); err != nil {
		t.Fatalf("seeding the row that crosses the byte cap: %v", err)
	}
	if runes := seededRunes + utf8.RuneCountInString(overflow); runes > maxIndexedBytes {
		t.Fatalf("the over-cap index spells %d runes, past maxIndexedBytes = %d, so a rune-counting "+
			"bound would refuse it too and the fixture no longer tells the two apart",
			runes, maxIndexedBytes)
	}

	index, err = (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if !errors.Is(err, errRootIndexTooLarge) {
		t.Fatalf("loadRoot() one path past maxIndexedBytes (%d bytes in %d rows) = %v, want "+
			"errRootIndexTooLarge — #524's bound: an index whose paths alone would cost more "+
			"than one scan's walk is allowed to spend has to refuse loudly rather than "+
			"materialize them, however few rows that takes",
			seededBytes+len(overflow), byteCapRows+1, err)
	}
	if len(index.files) != 0 || index.byPath != nil {
		t.Errorf("loadRoot() over the byte cap returned an index of %d files (byPath nil: %v), want "+
			"the zero rootIndex — anything else in it would mean the oversized read ran before "+
			"the bound was checked", len(index.files), index.byPath == nil)
	}

	// The refusal does not self-heal, for the reason the row-count test
	// gives: nothing scanRoot runs after a refused loadRoot can shrink the
	// stored paths.
	if _, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context()); !errors.Is(err, errRootIndexTooLarge) {
		t.Errorf("loadRoot() called again over the byte cap = %v, want errRootIndexTooLarge again — "+
			"an ordinary rescan does not get a root past this bound on its own", err)
	}
}

// TestLoadRootReapsTombstonesOverTheByteCapOldestFirst covers #376: a root
// whose stored paths are over maxIndexedBytes only because of tombstones a
// scan marked days ago is read after its oldest tombstones are reaped, rather
// than refused until mediaFileReapAfter lets the ordinary reap take them. See
// scenario 30 in the file header.
func TestLoadRootReapsTombstonesOverTheByteCapOldestFirst(t *testing.T) {
	// Attributes checked: loadRoot's error, the oldest tombstone's absence
	// from index.byPath and ErrNotFound from MediaFiles().Get for it, the two
	// newer tombstones in index.byPath with DeletedAt set, and
	// len(index.files); then errRootIndexTooLarge, the zero rootIndex and the
	// two remaining tombstones' DeletedAt once live rows alone are over.
	t.Parallel()

	s, lib := reconciler(t)

	// Every row is tw bytes of multibyte path, as in the byte-cap test above.
	// The live rows leave room for exactly two tombstones; the third pushes the
	// root one row's worth over, so reaping the oldest one brings it back to
	// exactly maxIndexedBytes, which loads.
	tw := maxIndexedBytes / byteCapRows
	liveRows := byteCapRows - 2
	if liveRows*tw != maxIndexedBytes-2*tw {
		t.Fatalf("%d live rows of %d bytes are %d bytes, want maxIndexedBytes - 2*tw = %d",
			liveRows, tw, liveRows*tw, maxIndexedBytes-2*tw)
	}
	live := make([]library.MediaFile, liveRows)
	for i := range live {
		live[i] = library.MediaFile{LibraryID: lib.ID, RelativePath: multibytePath(t, i, tw), Playable: true}
	}
	if _, err := s.db.MediaFiles().UpsertMany(t.Context(), live); err != nil {
		t.Fatalf("seeding %d live rows: %v", liveRows, err)
	}

	// All three are well inside mediaFileReapAfter, so ReapTombstoned would
	// take none of them, and they are inserted newest first so the oldest is
	// not the first row the table holds.
	now := time.Now().UTC().Truncate(time.Second)
	stage := func(i int, age time.Duration) library.MediaFile {
		t.Helper()

		at := now.Add(-age)
		stored, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID:    lib.ID,
			RelativePath: multibytePath(t, 9000+i, tw),
			Playable:     true,
			DeletedAt:    &at,
		})
		if err != nil {
			t.Fatalf("seeding tombstone %d: %v", i, err)
		}
		readBack, err := s.db.MediaFiles().Get(t.Context(), stored.ID)
		if err != nil || readBack.DeletedAt == nil {
			t.Fatalf("tombstone %d read back as %+v, %v; want it stored with DeletedAt set", i,
				readBack.DeletedAt, err)
		}
		return readBack
	}
	newest := stage(0, 1*24*time.Hour)
	oldest := stage(1, 3*24*time.Hour)
	middle := stage(2, 2*24*time.Hour)

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loadRoot() over maxIndexedBytes by one tombstone's worth = %v, want nil — #376: "+
			"three tombstones a few days old are not a reason to refuse the root for thirty days "+
			"when reaping the oldest one brings it back within the bound", err)
	}
	if _, ok := index.byPath[oldest.RelativePath]; ok {
		t.Errorf("index.byPath still holds the oldest tombstone, want it reaped before the read")
	}
	if _, err := s.db.MediaFiles().Get(t.Context(), oldest.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("MediaFiles().Get() for the oldest tombstone = %v, want ErrNotFound", err)
	}
	for _, kept := range []library.MediaFile{middle, newest} {
		entry, ok := index.byPath[kept.RelativePath]
		if !ok {
			t.Errorf("index.byPath lacks the tombstone %s, want it kept — only as many as the bound "+
				"needs are reaped, oldest first", kept.ID)
			continue
		}
		if entry.DeletedAt == nil {
			t.Errorf("index.byPath[%s].DeletedAt = nil, want it still set", kept.ID)
		}
	}
	if len(index.files) != liveRows+2 {
		t.Errorf("loadRoot() returned %d files, want %d — every live row and the two newer tombstones",
			len(index.files), liveRows+2)
	}

	// Live rows alone over the cap: no prefix of the tombstones fits, so
	// nothing is reaped and the refusal stands. 2*tw+2 puts the live rows alone
	// at maxIndexedBytes+2, so even both tombstones gone would not fit.
	if _, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
		LibraryID:    lib.ID,
		RelativePath: multibytePath(t, 9100, 2*tw+2),
		Playable:     true,
	}); err != nil {
		t.Fatalf("seeding the wide live row: %v", err)
	}

	index, err = (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if !errors.Is(err, errRootIndexTooLarge) {
		t.Fatalf("loadRoot() with the live rows alone over maxIndexedBytes = %v, want "+
			"errRootIndexTooLarge — reaping every tombstone would not bring it within the bound", err)
	}
	if len(index.files) != 0 || index.byPath != nil {
		t.Errorf("loadRoot() over the byte cap returned an index of %d files (byPath nil: %v), want "+
			"the zero rootIndex", len(index.files), index.byPath == nil)
	}
	for _, kept := range []library.MediaFile{middle, newest} {
		stored, err := s.db.MediaFiles().Get(t.Context(), kept.ID)
		if err != nil || stored.DeletedAt == nil {
			t.Errorf("the tombstone %s read back as DeletedAt %v, %v; want it kept and still marked — "+
				"a reap that cannot make the root fit must take nothing", kept.ID, stored.DeletedAt, err)
		}
	}
}

// TestLoadRootSparesTombstonesTheWalkFoundAgain covers the case the early reap
// must not get wrong: a mount that has just come back, whose tombstones this
// scan's walk found present again and is about to resurrect. See scenario 31
// in the file header.
func TestLoadRootSparesTombstonesTheWalkFoundAgain(t *testing.T) {
	// Attributes checked: loadRoot's error, the oldest and middle tombstones
	// still in index.byPath with DeletedAt set, and the newest one's absence
	// from index.byPath and ErrNotFound from MediaFiles().Get.
	t.Parallel()

	s, lib := reconciler(t)

	// The same shape as the test above: room for two tombstones, three
	// stored, so one has to go.
	tw := maxIndexedBytes / byteCapRows
	live := make([]library.MediaFile, byteCapRows-2)
	for i := range live {
		live[i] = library.MediaFile{LibraryID: lib.ID, RelativePath: multibytePath(t, i, tw), Playable: true}
	}
	if _, err := s.db.MediaFiles().UpsertMany(t.Context(), live); err != nil {
		t.Fatalf("seeding %d live rows: %v", len(live), err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	stage := func(i int, age time.Duration) library.MediaFile {
		t.Helper()

		at := now.Add(-age)
		stored, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID:    lib.ID,
			RelativePath: multibytePath(t, 9000+i, tw),
			Playable:     true,
			DeletedAt:    &at,
		})
		if err != nil {
			t.Fatalf("seeding tombstone %d: %v", i, err)
		}
		return stored
	}
	newest := stage(0, 1*24*time.Hour)
	oldest := stage(1, 3*24*time.Hour)
	middle := stage(2, 2*24*time.Hour)

	// The oldest was walked and statted, the middle seen but unreadable: both
	// count as present, exactly as applyProbes and removeVanished treat them.
	walked := walkResult{
		files:    []walkedFile{{relPath: oldest.RelativePath}},
		retained: []string{middle.RelativePath},
	}
	index, err := (&rootPass{scanner: s, lib: lib, walked: walked}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loadRoot() = %v, want nil — the one unspared tombstone is enough to fit", err)
	}
	for _, kept := range []library.MediaFile{oldest, middle} {
		entry, ok := index.byPath[kept.RelativePath]
		if !ok || entry.DeletedAt == nil {
			t.Errorf("index.byPath[%s] = %v, present %v; want the tombstone kept for this scan to "+
				"resurrect — reaping it would cost its identifiers for space the scan takes straight back",
				kept.ID, entry.DeletedAt, ok)
		}
	}
	if _, ok := index.byPath[newest.RelativePath]; ok {
		t.Errorf("index.byPath still holds the newest tombstone, want it reaped as the only one the walk did not see")
	}
	if _, err := s.db.MediaFiles().Get(t.Context(), newest.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("MediaFiles().Get() for the newest tombstone = %v, want ErrNotFound", err)
	}
}

// episodesOfSeason returns one season's live episodes, ordered by resolved
// episode number.
//
// The index has no per-season listing (#1475), so this is
// EpisodeRepo.ListBySeries for the season's series, cut down to the rows filed
// under the season. That listing leaves out an episode whose file is
// tombstoned, which is the filter the per-season query these scenarios used to
// call applied, and it orders by season and then by episode number, so one
// season's rows already arrive ascending; the sort restates that order rather
// than leaning on the season number every row of a season shares.
func episodesOfSeason(ctx context.Context, s *Scanner, season library.Season) ([]library.Episode, error) {
	all, err := s.db.Episodes().ListBySeries(ctx, season.SeriesID)
	if err != nil {
		return nil, err
	}

	var episodes []library.Episode
	for _, episode := range all {
		if episode.SeasonID == season.ID {
			episodes = append(episodes, episode)
		}
	}
	slices.SortStableFunc(episodes, func(a, b library.Episode) int {
		return cmp.Compare(a.EpisodeNumber, b.EpisodeNumber)
	})
	return episodes, nil
}

// storedSeriesIDs is what the index holds for one series row: its own
// identifier and those of every episode below it, sorted.
type storedSeriesIDs struct {
	// id is the series row's identifier, which the API exposes and a client's
	// bookmarks and watch history hang off.
	id string
	// episodes are the identifiers of every episode row below the series,
	// across all its seasons, sorted so two snapshots compare by value.
	episodes []string
}

// storedSeriesByFolder snapshots every series row in lib, keyed by folder name.
//
// Identifiers rather than numbers, because what #414's rescan must not do is
// replace a series the household already watches: a series rewritten under a
// fresh ID, or its episodes re-created, loses every watch position hanging off
// the old ones even when every number comes out the same.
func storedSeriesByFolder(t *testing.T, s *Scanner, lib library.Library) map[string]storedSeriesIDs {
	t.Helper()

	series, err := s.db.Series().List(t.Context(), lib.ID)
	if err != nil {
		t.Fatalf("listing the series: %v", err)
	}

	stored := make(map[string]storedSeriesIDs, len(series))
	for _, sr := range series {
		seasons, err := s.db.Seasons().ListBySeries(t.Context(), sr.ID)
		if err != nil {
			t.Fatalf("listing %q's seasons: %v", sr.FolderName, err)
		}
		var episodeIDs []string
		for _, season := range seasons {
			episodes, err := episodesOfSeason(t.Context(), s, season)
			if err != nil {
				t.Fatalf("listing %q season %d's episodes: %v", sr.FolderName, season.Number, err)
			}
			for _, episode := range episodes {
				episodeIDs = append(episodeIDs, episode.ID)
			}
		}
		slices.Sort(episodeIDs)
		stored[sr.FolderName] = storedSeriesIDs{id: sr.ID, episodes: episodeIDs}
	}
	return stored
}

// sameStoredSeries reports whether two snapshots from storedSeriesByFolder hold
// the same series and episode identifiers under the same folder names.
func sameStoredSeries(a, b map[string]storedSeriesIDs) bool {
	return maps.EqualFunc(a, b, func(x, y storedSeriesIDs) bool {
		return x.id == y.id && slices.Equal(x.episodes, y.episodes)
	})
}

// TestReconcileSeriesLookalikeFolders covers what reconcileSeries does with two
// series folders whose names render the same (#414). See scenario 17 in the
// file header.
//
// The pair is a composed and a decomposed "Die Anfänge" — the spelling a Mac
// writes over SMB beside the one every other client writes. That is the one
// variant this file can use and rescan_test.go cannot: APFS folds the two into
// one name on disk, but nothing here touches a disk, and an SMB share or a
// Linux NAS keeps them apart. Which runes count as a lookalike is
// naming.ClaimSeriesFolders' subject and confusable_internal_test.go's table;
// this is the wiring.
func TestReconcileSeriesLookalikeFolders(t *testing.T) {
	t.Parallel()

	const (
		// precomposedADiaeresis is U+00E4, the single-rune "ä".
		precomposedADiaeresis = string(rune(0x00E4))
		// composed is the folder as most clients write it.
		composed = "Die Anf" + precomposedADiaeresis + "nge"
		// decomposed is the same name with a plain "a" and U+0308 after it.
		// A plain "a" sorts below the lead byte of "ä", so its rows come first.
		decomposed = "Die Anfa" + combiningDiaeresis + "nge"
	)

	// episodePaths is where seasonEpisodes puts a folder's season 1 files.
	episodePaths := func(folder string, numbers ...int) []string {
		paths := make([]string, 0, len(numbers))
		for _, number := range numbers {
			paths = append(paths, fmt.Sprintf("%s/Season 1/%02d - Folge.mp4", folder, number))
		}
		return paths
	}
	// reported builds the findings expected for paths under one reason.
	reported := func(reason string, paths ...string) []finding {
		findings := make([]finding, 0, len(paths))
		for _, path := range paths {
			findings = append(findings, finding{path, reason})
		}
		return findings
	}

	t.Run("a first scan of both spellings withholds both and writes no series", func(t *testing.T) {
		// Attributes checked: the findings reconcileSeries returns, their paths,
		// reasons and order, and the number of series rows written.
		t.Parallel()

		s, lib := reconciler(t)
		current := make(map[string]library.MediaFile)
		seasonEpisodes(t, s, lib, current, composed+"/Season 1", 1, 2)
		seasonEpisodes(t, s, lib, current, decomposed+"/Season 1", 1, 2)

		findings := reconcile(t, s, lib, current)

		want := slices.Concat(
			reported(naming.ReasonConfusableSeriesFolder, episodePaths(decomposed, 1, 2)...),
			reported(naming.ReasonConfusableSeriesFolder, episodePaths(composed, 1, 2)...),
		)
		if !slices.Equal(findings, want) {
			t.Errorf("findings = %q, want %q — every file below either spelling has to be reported, "+
				"since the household cannot tell from the share which folder is the duplicate",
				findings, want)
		}
		if stored := storedSeriesByFolder(t, s, lib); len(stored) != 0 {
			t.Errorf("the pass wrote series rows %v, want none — two folders that look the same "+
				"indexed as two series is #414 itself", slices.Sorted(maps.Keys(stored)))
		}
	})

	t.Run("a twin added beside an indexed series withholds it without touching its rows", func(t *testing.T) {
		// Attributes checked: the findings of the rescan with the twin present —
		// paths, reasons and order — the series and episode identifiers after it,
		// and both again once the twin is gone.
		t.Parallel()

		s, lib := reconciler(t)
		current := make(map[string]library.MediaFile)
		seasonEpisodes(t, s, lib, current, composed+"/Season 1", 1, 2)

		if findings := reconcile(t, s, lib, current); len(findings) != 0 {
			t.Fatalf("the first scan reports %v, want nothing — a lone folder is an ordinary series", findings)
		}
		before := storedSeriesByFolder(t, s, lib)
		if _, ok := before[composed]; !ok || len(before) != 1 || len(before[composed].episodes) != 2 {
			t.Fatalf("the first scan stored %v, want one series %q with two episodes", before, composed)
		}

		rescan := func(t *testing.T) []finding {
			t.Helper()

			index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
			if err != nil {
				t.Fatalf("loading the index before a rescan: %v", err)
			}
			var summary LibrarySummary
			findings, err := (&rootPass{
				scanner: s, lib: lib,
				plan: (&rootPass{
					scanner: s, lib: lib, routes: routedFiles{episodes: current},
					walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
				}).planSeries(),
				routes: routedFiles{episodes: current}, removed: nil, index: index, images: nil, desc: nil,
				summary: &summary, reapable: nil,
			}).reconcileSeries(t.Context())
			if err != nil {
				t.Fatalf("reconcileSeries on a rescan: %v", err)
			}
			return findings
		}

		seasonEpisodes(t, s, lib, current, decomposed+"/Season 1", 1, 2)
		want := slices.Concat(
			reported(naming.ReasonConfusableSeriesFolder, episodePaths(decomposed, 1, 2)...),
			reported(ReasonConfusableSeriesFolderIndexed, episodePaths(composed, 1, 2)...),
		)
		if got := rescan(t); !slices.Equal(got, want) {
			t.Errorf("findings with the twin present = %q, want %q — the files the library already "+
				"plays carry the Indexed reason, so the household knows which spelling not to delete",
				got, want)
		}
		if after := storedSeriesByFolder(t, s, lib); !sameStoredSeries(after, before) {
			t.Errorf("series rows with the twin present = %v, want %v unchanged — a withheld folder's "+
				"existing rows are left alone, so its watch history survives the household tidying up",
				after, before)
		}

		for _, path := range episodePaths(decomposed, 1, 2) {
			delete(current, path)
		}
		if got := rescan(t); len(got) != 0 {
			t.Errorf("findings once the twin is gone = %q, want none — the series stands alone again", got)
		}
		if after := storedSeriesByFolder(t, s, lib); !sameStoredSeries(after, before) {
			t.Errorf("series rows once the twin is gone = %v, want %v — the series resumes under its "+
				"original identifiers", after, before)
		}
	})

	t.Run("an unrelated series beside a withheld pair is indexed as though alone", func(t *testing.T) {
		// Attributes checked: the findings, the folder names of the series rows
		// written, and the stored seasons and episode numbers of the unrelated one.
		t.Parallel()

		s, lib := reconciler(t)
		current := make(map[string]library.MediaFile)
		seasonEpisodes(t, s, lib, current, composed+"/Season 1", 1, 2)
		seasonEpisodes(t, s, lib, current, decomposed+"/Season 1", 1, 2)
		seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)

		findings := reconcile(t, s, lib, current)

		want := slices.Concat(
			reported(naming.ReasonConfusableSeriesFolder, episodePaths(decomposed, 1, 2)...),
			reported(naming.ReasonConfusableSeriesFolder, episodePaths(composed, 1, 2)...),
		)
		if !slices.Equal(findings, want) {
			t.Errorf("findings = %q, want %q — only the lookalike pair is reported", findings, want)
		}
		if got := slices.Sorted(maps.Keys(storedSeriesByFolder(t, s, lib))); !slices.Equal(got, []string{"Dark"}) {
			t.Errorf("series rows written for folders %q, want only %q", got, "Dark")
		}
		checkStoredSeasonsForFolder(t, s, lib, "Dark", []storedSeasonWant{
			{
				number:   1,
				mode:     library.NumberingSeasonRelative,
				episodes: []storedEpisodeWant{{number: 1}, {number: 2}},
			},
		})
	})

	t.Run("an override keyed by a withheld spelling is not logged as unmatched", func(t *testing.T) {
		// Attributes checked: the number of "matched no" lines logged, and the
		// series the one expected line names.
		t.Parallel()

		s, lib := reconciler(t)
		var log strings.Builder
		s.logger = slog.New(slog.NewJSONHandler(&log, nil))
		// One override per spelling, a series-level and a season-level one, so
		// that both log lines are shown to be skipped; and one naming a folder
		// that does not exist, so that a log silenced altogether cannot pass.
		s.numberingOverrides = map[string]map[string]naming.Override{
			lib.Name: {
				composed:       {Series: library.NumberingSeasonRelative},
				decomposed:     {Seasons: map[int]library.NumberingMode{1: library.NumberingSeasonRelative}},
				"Ghost Series": {Series: library.NumberingSeasonRelative},
			},
		}

		current := make(map[string]library.MediaFile)
		seasonEpisodes(t, s, lib, current, composed+"/Season 1", 1, 2)
		seasonEpisodes(t, s, lib, current, decomposed+"/Season 1", 1, 2)

		reconcile(t, s, lib, current)

		written := log.String()
		if got := strings.Count(written, "matched no"); got != 1 {
			t.Errorf("log = %s, want exactly one unmatched-override line (%d found) — an override "+
				"naming a withheld folder did match it, and the scan report already says why its "+
				"series went unwritten", written, got)
		}
		if !strings.Contains(written, `"series":"Ghost Series"`) {
			t.Errorf("log = %s, want the one unmatched line to name %q", written, "Ghost Series")
		}
	})
}

// TestReconcileSeriesCappedLookalikeFolders covers the report rows two capped
// lookalike series folders leave behind (#444). See scenario 26 in the file
// header.
//
// Each folder holds one file past the cap, so each earns a folder-named
// ReasonSeriesFolderTruncated row; both are withheld, so each is also a
// lookalike claimant. The truncation row is the one row of the pair whose path
// is the bare folder name, and the one dedupeFindings could not tell was a
// lookalike from its reason alone.
func TestReconcileSeriesCappedLookalikeFolders(t *testing.T) {
	t.Parallel()

	// Named limit rather than cap, which is a builtin the rows would
	// otherwise shadow — the same restatement TestReconcileSeriesFolderCap
	// makes.
	const limit = maxSeriesFolderFiles

	tests := []struct {
		name string
		// twins are the two folders' raw names, in either order.
		twins [2]string
		// wantEscaped is the truncation rows' paths after dedupeFindings, in
		// the order it returns them.
		wantEscaped []string
	}{
		{
			// The #444 case: the ordinary escape leaves decomposed text as
			// written, so without the withheld set the two rows draw alike.
			name:        "a composed folder beside its decomposed twin",
			twins:       [2]string{composedSeriesFolder, decomposedSeriesFolder},
			wantEscaped: []string{decomposedSeriesFolderEscaped, composedSeriesFolder},
		},
		{
			// Already apart before #444, since the ordinary escape writes a
			// zero-width space out too; kept so that the fix is seen to leave it so.
			name:        "a folder beside its zero-width-space twin",
			twins:       [2]string{"Dark", "Dark" + zeroWidthSpace},
			wantEscaped: []string{"Dark", `Dark\u{200B}`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the keys of plan.withheld, the paths of the
			// ReasonSeriesFolderTruncated rows in plan.findings and their order,
			// and the same rows' paths and order after reconcileSeries and
			// dedupeFindings, and that the two differ.
			t.Parallel()

			s, lib := reconciler(t)
			current := seriesFolders(lib.ID, map[string]int{tc.twins[0]: limit + 1, tc.twins[1]: limit + 1})

			// planSeries is called directly rather than through reconcile, because
			// the plan's withheld set is what scanRoot hands dedupeFindings.
			plan := (&rootPass{
				scanner: s, lib: lib, routes: routedFiles{episodes: current},
				walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: rootIndex{},
			}).planSeries()

			wantRaw := slices.Sorted(slices.Values(tc.twins[:]))
			if got := slices.Sorted(maps.Keys(plan.withheld)); !slices.Equal(got, wantRaw) {
				t.Fatalf("plan.withheld = %q, want %q — a capped folder is compared on its name "+
					"like any other", got, wantRaw)
			}
			// planSeries itself leaves the paths raw: the escape belongs to
			// dedupeFindings alone, and a path escaped twice would decode wrong.
			if got := truncatedFolders(plan.findings); !slices.Equal(got, wantRaw) {
				t.Errorf("plan.findings' truncation rows = %q, want the raw folder names %q in folder order",
					got, wantRaw)
			}

			var summary LibrarySummary
			findings, err := (&rootPass{
				scanner: s, lib: lib, plan: plan,
				routes: routedFiles{episodes: current}, removed: nil, index: rootIndex{}, images: nil, desc: nil,
				summary: &summary, reapable: nil,
			}).reconcileSeries(t.Context())
			if err != nil {
				t.Fatalf("reconcileSeries over %d files: %v", len(current), err)
			}

			got := truncatedFolders(dedupeFindings(findings, plan.withheldFolders()))
			if !slices.Equal(got, tc.wantEscaped) {
				t.Errorf("the stored truncation rows read %q, want %q — a capped twin's row has to "+
					"read apart from the other spelling's, like every file below it does", got, tc.wantEscaped)
			}
			if len(got) == 2 && got[0] == got[1] {
				t.Errorf("both truncation rows read %q — the household cannot tell which folder each "+
					"one names", got[0])
			}
		})
	}
}

// TestSeriesPlanWithheldFolders pins what seriesPlan.withheldFolders hands
// scanRoot for dedupeFindings. See scenario 27 in the file header.
func TestSeriesPlanWithheldFolders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// plan is the receiver, nil for a movie root's plan.
		plan *seriesPlan
		// want is nil when the plan must hand over no set at all.
		want map[string]struct{}
	}{
		{
			// A movie root has no plan, and scanRoot asks it all the same.
			name: "a nil plan",
			plan: nil,
			want: nil,
		},
		{
			name: "a plan that withheld nothing",
			plan: &seriesPlan{},
			want: nil,
		},
		{
			name: "a plan that withheld a pair",
			plan: &seriesPlan{withheld: map[string]struct{}{composedSeriesFolder: {}, decomposedSeriesFolder: {}}},
			want: map[string]struct{}{composedSeriesFolder: {}, decomposedSeriesFolder: {}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the returned map is nil, and its keys.
			t.Parallel()

			got := tc.plan.withheldFolders()
			if (got == nil) != (tc.want == nil) {
				t.Errorf("withheldFolders() == nil is %t, want %t", got == nil, tc.want == nil)
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("withheldFolders() = %v, want %v — dedupeFindings escapes a capped "+
					"folder's row by this set, so a folder missing from it draws like its twin",
					slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(tc.want)))
			}
		})
	}
}

// scannerPackagePrefix is how every function of this package, the tests
// included, is named in a runtime stack frame's Function, up to and including
// the dot that ends the import path, so a package merely sharing the prefix is
// not mistaken for this one. Taken from a type declared here rather than
// spelled out, so a renamed module cannot leave it matching nothing.
var scannerPackagePrefix = reflect.TypeFor[syncCountdownContext]().PkgPath() + "."

// syncCountdownContext is countdownContext for a subject that also queries the
// index: it counts, and cancels on, only the Err calls made synchronously from
// the goroutine running this package's code.
//
// countdownContext alone does not survive a pass that writes rows. database/sql
// starts one watcher goroutine per query, Rows.awaitDone, which calls Err once
// the rows close, so the count would measure the queries rather than the loop,
// move with every query the storage layer adds, and race with the test
// goroutine that reads it. Telling the two apart by stack keeps the cut where
// the loop puts it: the watcher's stack holds no frame of this package, and
// every call the scan makes itself does — including any Err the storage layer
// reads synchronously on the scan's behalf, which the subject's call-count
// check would then catch as a moved cut.
//
// Like countdownContext, only Err is overridden, so Done never closes on the
// countdown's account. Err itself may be called from any goroutine, since a
// watcher's call never touches calls; calls is read back only once the subject
// has returned.
type syncCountdownContext struct {
	// Context supplies Done, Deadline and Value, and the error Err reports
	// until the countdown runs out — and, to a watcher goroutine, always.
	context.Context
	// calls is how many synchronous Err calls have been made so far. Only the
	// goroutine running the subject ever writes it.
	calls int
	// limit is how many synchronous calls to Err still report the embedded
	// Context's own state; the next one, and every one after it, reports
	// context.Canceled.
	limit int
}

// Err reports the embedded Context's own error, uncounted, to a caller with no
// frame of this package on its stack, and otherwise counts the call and
// reports context.Canceled once calls passes limit.
func (c *syncCountdownContext) Err() error {
	if !calledFromScanner() {
		return c.Context.Err()
	}
	c.calls++
	if c.calls > c.limit {
		return context.Canceled
	}
	return c.Context.Err()
}

// calledFromScanner reports whether its caller's caller — the code that called
// Err — or any frame above that belongs to this package, which is true on the
// goroutine running a test and false on a watcher goroutine database/sql
// started for itself. Only the nearest 64 of those frames are read; the scan's
// own frames sit well inside that window.
func calledFromScanner() bool {
	pcs := make([]uintptr, 64)
	// 3 skips runtime.Callers, this function and Err. Err is itself in this
	// package, so keeping its frame would match on every goroutine, watchers too.
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasPrefix(frame.Function, scannerPackagePrefix) {
			return true
		}
		if !more {
			return false
		}
	}
}

// TestReconcileSeriesStopsParsingOnCancellation pins that a cancelled scan
// stops reconcileSeries' folder loop before its next naming.ParseSeries call
// rather than parsing, and writing, every series folder on the way to an error
// nothing will use (#511). See scenario 29 in the file header.
//
// The partial state a cancel leaves is the claim: every folder before the cut
// is written in full — its series, season and episode rows — and nothing from
// the cut on is parsed or written at all. Neither the Touch of changed series,
// the prune, nor LibrarySummary.AmbiguousSeasons is reached, since all three
// come after the loop.
func TestReconcileSeriesStopsParsingOnCancellation(t *testing.T) {
	// Attributes checked: syncCountdownContext.calls, the error returned, the
	// findings returned, the series folders in the plan's lookalike collisions,
	// the folder names of the stored series rows and the episode rows below
	// each, and LibrarySummary.AmbiguousSeasons.
	t.Parallel()

	// combiningGraphemeJoiner is U+034F, which draws nothing, so a season folder
	// with it appended renders like the one without.
	const combiningGraphemeJoiner = string(rune(0x034F))

	folders := []string{"Alpha", "Bravo", "Charlie", "Delta"}

	s, lib := reconciler(t)
	current := make(map[string]library.MediaFile)
	for _, folder := range folders {
		seasonEpisodes(t, s, lib, current, folder+"/Season 1", 1, 2)
		// A lookalike pair of season folders, both withheld, so parsing the
		// folder leaves a trace in the plan's collisions that the writes do
		// not: it tells a folder that was parsed but not written apart from
		// one never parsed at all.
		seasonEpisodes(t, s, lib, current, folder+"/Season 2", 1)
		seasonEpisodes(t, s, lib, current, folder+"/Season 2"+combiningGraphemeJoiner, 1)
	}
	plan := (&rootPass{
		scanner: s, lib: lib, routes: routedFiles{episodes: current},
		walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: rootIndex{},
	}).planSeries()

	// Two Err calls pass and the third reports the cancellation. The loop
	// visits folders in sorted order, so the calls land before Alpha's parse,
	// Bravo's, and then Charlie's, which is where the pass has to stop. The
	// synchronous variant, because the pass queries the index between those
	// calls; see syncCountdownContext.
	ctx := &syncCountdownContext{Context: t.Context(), limit: 2}

	var summary LibrarySummary
	findings, err := (&rootPass{
		scanner: s, lib: lib, plan: plan,
		routes: routedFiles{episodes: current}, removed: nil, index: rootIndex{}, images: nil, desc: nil,
		summary: &summary, reapable: nil,
	}).reconcileSeries(ctx)

	// First and fatal: every assertion below reads the cut's position off this
	// count, and a different one means either the loop never polls Err or
	// something else between its iterations does too.
	if ctx.calls != 3 {
		t.Fatalf("Err was called synchronously %d times, want 3 — once before each of Alpha, "+
			"Bravo and Charlie; fewer means the folder loop does not poll the context, more means "+
			"something else in reconcileSeries polls Err as well and moves the cut", ctx.calls)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("reconcileSeries() error = %v, want context.Canceled — the scan was cancelled before "+
			"Charlie was parsed, and a parse past that point is work nothing will use", err)
	}
	if findings != nil {
		t.Errorf("reconcileSeries() returned %d findings, want nil — a pass that stopped partway "+
			"has no complete report to hand on", len(findings))
	}

	// The collisions are keyed by escaped path, whose series folder part is
	// plain ASCII here and so survives the escape unchanged.
	collided := make(map[string]struct{})
	for key := range plan.lookalikeCollisions() {
		folder, _, _ := strings.Cut(key, "/")
		collided[folder] = struct{}{}
	}
	if got, want := slices.Sorted(maps.Keys(collided)), []string{"Alpha", "Bravo"}; !slices.Equal(got, want) {
		t.Errorf("the folders with recorded lookalike collisions are %q, want %q — every folder carries "+
			"a lookalike season pair, so a folder missing here was never parsed, and one from the cut "+
			"on present here was parsed after the cancellation", got, want)
	}

	stored := storedSeriesByFolder(t, s, lib)
	if got, want := slices.Sorted(maps.Keys(stored)), []string{"Alpha", "Bravo"}; !slices.Equal(got, want) {
		t.Errorf("the stored series folders are %q, want %q — the folders before the cut are written "+
			"in full and none from the cut on is written at all", got, want)
	}
	for _, folder := range []string{"Alpha", "Bravo"} {
		if got := len(stored[folder].episodes); got != 2 {
			t.Errorf("%q holds %d episode rows, want 2 — a folder the loop finished before the cut "+
				"keeps every episode it wrote", folder, got)
		}
	}
	if summary.AmbiguousSeasons != nil {
		t.Errorf("LibrarySummary.AmbiguousSeasons = %d, want nil — the count is set only once the "+
			"whole loop has run, and a cancelled one has not", *summary.AmbiguousSeasons)
	}
}
