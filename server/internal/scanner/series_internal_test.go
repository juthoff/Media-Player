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
// Scenario 4 is the exception, and has to be: what it is about is the numbers a
// truncation leaves behind, so its files are named as episodes, backed by real
// media_file rows, and read back off the season and episode rows the pass wrote.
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
//
// Out of scope:
//   - How the numbering rules themselves resolve, which is internal/naming's
//     subject and numbering_test.go's scenario 9. What scenario 4 adds is the
//     wiring: that reconcileSeries tells the parser its file list is incomplete,
//     for any of the three reasons it can be — its own folder cap, a truncated
//     walk, or a subtree the walk pruned — and that the answer reaches the
//     index.
//   - The rows a capped scan writes and the state it finishes in, which
//     status_test.go drives end to end against a real root.
//   - The walk's own cap, maxWalkedFiles, and what a truncated walk then leaves
//     in the index. status_test.go's scenario 9 drives that end to end, at its
//     real two-hundred-thousand-entry scale. What scenario 3 adds from this side
//     is the one thing about it that regresses silently here: that the walk's
//     cap stays above the cap this file is about, since a walk stopping first
//     would make every scenario above unreachable by a real scan.
package scanner

import (
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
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

	return reconcileWalk(t, s, lib, current, false, nil)
}

// reconcileWalk runs one pass over a synthetic library, saying whether the walk
// that produced it stopped short of the whole mount and which subtrees, if
// any, it skipped rather than enumerated.
//
// Separate from reconcile because neither is one of the cap scenarios' own
// business — they are about a bound this package applies to a complete file
// list — while scenario 4 needs every answer over one fixture, since any of
// the three is enough on its own to make a folder's file list an incomplete
// account of the series.
func reconcileWalk(
	t *testing.T,
	s *Scanner,
	lib library.Library,
	current map[string]library.MediaFile,
	walkTruncated bool,
	skipped skippedPrefixes,
) []finding {
	t.Helper()

	// An empty rootIndex makes this a first scan every time: nothing counts as
	// already stored, so every season and episode this pass finds is written
	// rather than compared away and dropped.
	var summary LibrarySummary
	findings, err := s.reconcileSeries(t.Context(), lib, current, nil, walkTruncated, skipped, rootIndex{}, nil, &summary)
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
		stored, err := s.db.MediaFiles().Upsert(t.Context(), library.MediaFile{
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
	// mode is the numbering mode stored against it, which is the whole of what
	// the index records about how its episode numbers were read.
	mode library.NumberingMode
	// episodes are the episode rows below it, in stored order.
	episodes []storedEpisodeWant
}

// storedEpisodeWant is one episode row below such a season.
type storedEpisodeWant struct {
	// number is the season-relative number the index stores and a client plays
	// in order of.
	number int
	// absolute is the number the file was actually named with, kept only for a
	// season read as an absolute count.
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

	seasons, err := s.db.Seasons().ListBySeries(t.Context(), series[0].ID)
	if err != nil {
		t.Fatalf("listing the seasons: %v", err)
	}
	if len(seasons) != len(want) {
		numbers := make([]int, 0, len(seasons))
		for _, season := range seasons {
			numbers = append(numbers, season.Number)
		}
		t.Fatalf("the pass wrote seasons %v, want %d of them — a season whose files never reached "+
			"the parser has no row, and one whose files did has to have one", numbers, len(want))
	}

	// Compared by position rather than by number: season_repo orders by
	// Number and episode_repo by EpisodeNumber, so the stored order already is
	// the expectation's order.
	for i, wantSeason := range want {
		gotSeason := seasons[i]

		if gotSeason.Number != wantSeason.number {
			t.Errorf("season row %d is number %d, want %d — the rows come back ascending, so a "+
				"different number here is a different season entirely",
				i, gotSeason.Number, wantSeason.number)
			continue
		}
		if gotSeason.NumberingMode != wantSeason.mode {
			t.Errorf("season %d NumberingMode = %q, want %q — this is the only thing the index "+
				"records about how the numbers below it were read, and the only warning a "+
				"household gets that they may be wrong",
				wantSeason.number, gotSeason.NumberingMode, wantSeason.mode)
		}

		episodes, err := s.db.Episodes().ListBySeason(t.Context(), gotSeason.ID)
		if err != nil {
			t.Fatalf("listing season %d's episodes: %v", wantSeason.number, err)
		}
		if len(episodes) != len(wantSeason.episodes) {
			t.Errorf("season %d has %d episode rows, want %d",
				wantSeason.number, len(episodes), len(wantSeason.episodes))
			continue
		}

		for j, wantEpisode := range wantSeason.episodes {
			gotEpisode := episodes[j]

			if gotEpisode.EpisodeNumber != wantEpisode.number {
				t.Errorf("season %d episode row %d is numbered %d, want %d — this is the number "+
					"the household sees and the slot the next episode is played from, and it is "+
					"persisted, so nothing downstream can tell a wrong one from a library that "+
					"was named that way", wantSeason.number, j, gotEpisode.EpisodeNumber,
					wantEpisode.number)
			}
			if !samePtr(gotEpisode.AbsoluteNumber, wantEpisode.absolute) {
				t.Errorf("season %d episode row %d has AbsoluteNumber %s, want %s — it is kept "+
					"only for a season read as an absolute count, and it is the only record left "+
					"of the number the file itself carried", wantSeason.number, j,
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
// third cause. Under one series folder the paths sort "Extras/…", "Season
// 1/…", "Season 10/…", "Season 2/…" — the cut is lexical and the seasons are
// numeric, so season 2 is dropped in full while season 10, which is
// numerically later and was never in any trouble, arrives intact. Season 10's
// files are numbered 7 and 8, which continue season 2's count. Chain the
// anchor forward without season 2 and they continue season 1's instead, and
// the household is shown episodes 4 and 5 of a season it has all of.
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
		// walkTruncated is what scanRoot passes from its own walkResult.
		walkTruncated bool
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

			findings := reconcileWalk(t, s, lib, current, tc.walkTruncated, tc.skipped)

			if got := truncatedFolders(findings); !slices.Equal(got, tc.wantTruncated) {
				t.Errorf("the folders reported as truncated are %v, want %v — which truncation "+
					"fired is what the rows below are the consequence of", got, tc.wantTruncated)
			}

			checkStoredSeasons(t, s, lib, tc.want)
		})
	}
}
