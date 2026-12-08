// Tests for how the removal pass asks a series plan whether a vanished row sits
// in a scope a lookalike name withheld (#443): seriesPlan.holds, branch by
// branch, removeVanished with and without a plan, and the context check
// removeVanished makes before each of those questions (#446).
//
// Package scanner, not scanner_test: holds and removeVanished are unexported,
// two of holds' answers — a nil plan, and a root-level row that backs an
// episode — cannot be staged through a directory on disk at all, and a
// cancellation landing between two particular questions needs the pass's own
// context in hand rather than a running scan's. The end-to-end
// claims, a deletion or rename inside a withheld series, season or slot keeping
// its row and its progress, are tombstone_test.go's TestWithheldScopesKeepVanishedRows.
//
// Scenarios:
//  1. holds answers each kind of stored row — checks: the bool holds returns,
//     asked in order of one plan, and seriesPlan.kept afterwards, for a nil
//     plan; a row backing no episode inside a withheld series folder; a
//     root-level row backing an episode; a row in a withheld series folder; a
//     row in a folder renamed to a third lookalike spelling of a withheld one;
//     a row in a series folder this scan did not group at all; a row in a
//     withheld season; a row in a sibling season of it that is not withheld;
//     a row in a withheld episode slot; a row in another slot of the same
//     season, asked second so the folder's parse is read from the cache; a
//     row in a folder that withheld nothing; a second row in the third
//     spelling, held and counted like the first; and rows in a withheld slot
//     of an absolutely numbered season stored as resolved today, as written
//     under an ambiguous reading, and against an older anchor, all matched on
//     the number as written, beside a row in another slot of that season
//  2. removeVanished keeps the rows a plan holds and tombstones the rest —
//     checks: the removed and survivors slices by path,
//     LibrarySummary.FilesRemoved, seriesPlan.kept, and each row's stored
//     MediaFile.DeletedAt, with a plan whose series folder is withheld and a
//     vanished row both with and without an episode below it
//  3. removeVanished with a nil plan, as a movie root has, tombstones every
//     vanished row exactly as before #443 — checks: the same attributes as 2
//     over the same staging
//  4. removeVanished stops before the next folder parse once the scan is
//     cancelled, tombstoning and counting nothing (#446) — checks: the error
//     returned unwraps to context.Canceled, the removed and survivors slices
//     are nil, the folders seriesPlan.scopes cached, LibrarySummary.FilesRemoved,
//     seriesPlan.kept, and each vanished row's stored MediaFile.DeletedAt
//  5. removeVanished names as reapable exactly the rows whose file is absent
//     and tombstoned once it returns: one it tombstones this scan and one an
//     earlier scan tombstoned, but not a present row, an earlier tombstone
//     whose path is present again, a row under a skipped prefix or a row the
//     plan holds (#375) — checks: the paths of the reapable set's
//     identifiers, the removed and survivors slices by path, and that the
//     plan held the withheld row
//  6. holds answers the rows of a series keyed by show (#601) — checks: the
//     bool holds returns for a vanished row in a slot ParseShow withheld, one
//     in a slot it did not, and one of a show the scan grouped nothing for
//  7. planSeries withholds shows whose names render alike and cuts a show at
//     maxSeriesFolderFiles (#601) — checks: the shows left grouped, the
//     capped show's file count, the plan's findings (one truncation row at
//     the capped show's first file, one lookalike row per withheld file), and
//     that holds keeps a vanished row of a withheld show
//
// Out of scope: which names count as lookalikes, internal/naming's subject,
// and logWithheld's line, which TestWithheldScopesKeepVanishedRows asserts
// through a recording logger.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// TestSeriesPlanHolds pins every answer seriesPlan.holds gives. See scenario 1
// in the file header.
func TestSeriesPlanHolds(t *testing.T) {
	t.Parallel()

	const (
		// combiningGraphemeJoiner is U+034F, which draws nothing, so a folder
		// name with it appended renders like the name without it, and a file
		// name with it before a combining diaeresis renders like the
		// precomposed letter.
		combiningGraphemeJoiner = string(rune(0x034F))
		// zeroWidthSpace is U+200B, which also draws nothing: a third spelling
		// of a name beside the two above.
		zeroWidthSpace = string(rune(0x200B))
	)

	// current is what this scan indexed: a withheld pair of series folders
	// (Fringe and its twin), a series with a lookalike season-folder pair
	// (Lost, season 1), a series with a lookalike file pair claiming one slot
	// (Dark, season 1 slot 2), and a series that withheld nothing (Lupin).
	current := map[string]library.MediaFile{}
	for _, relPath := range []string{
		"Fringe/Season 1/01 - Pilot.mp4",
		"Fringe" + combiningGraphemeJoiner + "/Season 1/01 - Pilot.mp4",
		"Lost/Season 1/01 - Absturz.mp4",
		"Lost/ Season 1/01 - Kopie.mp4",
		"Lost/Season 2/01 - Luke.mp4",
		"Dark/Season 1/01 - Geheimnisse.mp4",
		"Dark/Season 1/02 - Lügen.mp4",
		"Dark/Season 1/02 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
		"Lupin/Season 1/01 - Kapitel.mp4",
		// Monk's season 2 continues season 1's count, so it resolves absolute
		// today and its withheld slot is episode 2, written as 12.
		"Monk/Season 1/01 - Anfang.mp4",
		"Monk/Season 1/10 - Ende.mp4",
		"Monk/Season 2/11 - Neubeginn.mp4",
		"Monk/Season 2/12 - Lügen.mp4",
		"Monk/Season 2/12 - Lu" + combiningGraphemeJoiner + combiningDiaeresis + "gen.mp4",
	} {
		current[relPath] = library.MediaFile{ID: "current " + relPath, RelativePath: relPath}
	}

	// stored is one vanished row per question, each with the episode it backs,
	// or none when episode is nil.
	tests := []struct {
		name    string
		path    string
		episode *library.Episode
		want    bool
	}{
		{
			name: "a row backing no episode inside a withheld series folder",
			path: "Fringe/Season 1/Trailer.mp4",
			want: false,
		},
		{
			// Never produced by a real scan — a root-level file has no series
			// folder to be parsed under — but holds must not mistake its name
			// for one.
			name:    "a root-level row backing an episode",
			path:    "Fringe",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 1},
			want:    false,
		},
		{
			name:    "a row in a withheld series folder",
			path:    "Fringe/Season 1/02 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 2},
			want:    true,
		},
		{
			name:    "a row in a folder renamed to a third spelling of a withheld one",
			path:    "Fringe" + zeroWidthSpace + "/Season 1/01 - Pilot.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 1},
			want:    true,
		},
		{
			name:    "a row in a series folder this scan did not group",
			path:    "Heroes/Season 1/01 - Genesis.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 1},
			want:    false,
		},
		{
			name:    "a row in a withheld season",
			path:    "Lost/Season 1/02 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 2},
			want:    true,
		},
		{
			name:    "a row in a sibling season that is not withheld",
			path:    "Lost/Season 2/02 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 2, EpisodeNumber: 2},
			want:    false,
		},
		{
			name:    "a row in a withheld episode slot",
			path:    "Dark/Season 1/02 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 2},
			want:    true,
		},
		{
			// Asked after the row above, so Dark's withheld scope is read from
			// the plan's cache rather than parsed again.
			name:    "a row in another slot of the same season",
			path:    "Dark/Season 1/03 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 3},
			want:    false,
		},
		{
			name:    "a row in a folder that withheld nothing",
			path:    "Lupin/Season 1/02 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 2},
			want:    false,
		},
		{
			// A second row below the third spelling is held too, and
			// counted in kept on its own.
			name:    "a second row in the third spelling",
			path:    "Fringe" + zeroWidthSpace + "/Season 1/02 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 1, EpisodeNumber: 2},
			want:    true,
		},
		{
			name:    "a row in a withheld slot of an absolute season, stored as resolved today",
			path:    "Monk/Season 2/12 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 2, EpisodeNumber: 2, AbsoluteNumber: ptrTo(12)},
			want:    true,
		},
		{
			// Stored while the season read as ambiguous, say under a truncated
			// parse or an override since removed, so its episode number is the
			// written 12 where today's withheld slot is resolved as 2. Matched on
			// the written number, it is held all the same.
			name:    "a row in a withheld slot stored under a different numbering",
			path:    "Monk/Season 2/12 - Ambiguous.mp4",
			episode: &library.Episode{SeasonNumber: 2, EpisodeNumber: 12},
			want:    true,
		},
		{
			// Stored absolute against an anchor that has since moved: resolved
			// as 5 then, 2 today, but written 12 both times.
			name:    "a row in a withheld slot stored against an older anchor",
			path:    "Monk/Season 2/12 - Anchor.mp4",
			episode: &library.Episode{SeasonNumber: 2, EpisodeNumber: 5, AbsoluteNumber: ptrTo(12)},
			want:    true,
		},
		{
			name:    "a row in another slot of an absolute season",
			path:    "Monk/Season 2/11 - Alt.mp4",
			episode: &library.Episode{SeasonNumber: 2, EpisodeNumber: 2, AbsoluteNumber: ptrTo(11)},
			want:    false,
		},
	}

	index := rootIndex{episodes: map[string]library.Episode{}}
	for _, tc := range tests {
		if tc.episode != nil {
			index.episodes["stored "+tc.path] = *tc.episode
		}
	}

	plan := (&rootPass{
		scanner: &Scanner{}, lib: library.Library{Name: "Serien"}, routes: routedFiles{episodes: current},
		walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
	}).planSeries()

	t.Run("a nil plan", func(t *testing.T) {
		// Attributes checked: the bool holds returns.
		t.Parallel()

		var none *seriesPlan
		stored := library.MediaFile{ID: "stored Fringe/Season 1/02 - Alt.mp4", RelativePath: "Fringe/Season 1/02 - Alt.mp4"}
		if none.holds(stored) {
			t.Error("(*seriesPlan)(nil).holds() = true, want false — a movie root builds no plan, and " +
				"nothing there is ever withheld")
		}
	})

	// Not parallel and in order: the questions share one plan, and the
	// cache-hit row is only a cache hit after the row before it.
	wantKept := 0
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool holds returns.
			stored := library.MediaFile{ID: "stored " + tc.path, RelativePath: tc.path}
			if got := plan.holds(stored); got != tc.want {
				t.Errorf("holds(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
		if tc.want {
			wantKept++
		}
	}

	t.Run("the rows held are counted", func(t *testing.T) {
		// Attributes checked: seriesPlan.kept.
		if plan.kept != wantKept {
			t.Errorf("seriesPlan.kept = %d after the questions above, want %d — it is the kept count "+
				"the withheld warning reports, one per row held", plan.kept, wantKept)
		}
	})
}

// TestSeriesPlanHoldsShowKeyedRows pins holds for the rows of a series keyed
// by show rather than folder (#601). See scenario 6 in the file header.
func TestSeriesPlanHoldsShowKeyedRows(t *testing.T) {
	t.Parallel()

	const combiningGraphemeJoiner = string(rune(0x034F))
	stik, season := 10, 1
	text := func(v string) *string { return &v }
	tv := func(id, relPath, show string, episode int) library.MediaFile {
		return library.MediaFile{ID: id, RelativePath: relPath, TagMediaKind: &stik, TagShow: text(show),
			TagSeason: &season, TagEpisode: &episode}
	}

	// Two lookalike files claim Dark's season 1 slot 2 in a movie root, so the
	// slot is withheld; slot 1 is not.
	current := map[string]library.MediaFile{}
	for _, file := range []library.MediaFile{
		tv("current 1", "Dark S1E1.mp4", "Dark", 1),
		tv("current 2", "Lügen.mp4", "Dark", 2),
		tv("current 3", "Lu"+combiningGraphemeJoiner+combiningDiaeresis+"gen.mp4", "Dark", 2),
	} {
		current[file.RelativePath] = file
	}

	tests := []struct {
		name   string
		stored library.MediaFile
		want   bool
	}{
		{name: "a row in the withheld slot", stored: tv("stored a", "alt/Dark Alt.mp4", "Dark", 2), want: true},
		{name: "a row in a slot that is not withheld", stored: tv("stored b", "Dark S1E3.mp4", "Dark", 3)},
		{name: "a row of a show this scan grouped nothing for", stored: tv("stored c", "Other.mp4", "Other", 2)},
	}
	index := rootIndex{episodes: map[string]library.Episode{}}
	for _, tc := range tests {
		index.episodes[tc.stored.ID] = library.Episode{SeasonNumber: 1, EpisodeNumber: *tc.stored.TagEpisode}
	}
	plan := (&rootPass{
		scanner: &Scanner{}, lib: library.Library{Name: "Filme", Type: library.TypeMovie},
		routes: routedFiles{episodes: current},
		walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
	}).planSeries()

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the bool holds returns.
			if got := plan.holds(tc.stored); got != tc.want {
				t.Errorf("holds(%q) = %v, want %v", tc.stored.RelativePath, got, tc.want)
			}
		})
	}
}

// TestPlanSeriesWithholdsAndCapsShows pins planSeries' two bounds on a series
// keyed by show (#601). See scenario 7 in the file header.
func TestPlanSeriesWithholdsAndCapsShows(t *testing.T) {
	t.Parallel()

	stik, season := 10, 1
	tv := func(relPath, show string, episode int) library.MediaFile {
		return library.MediaFile{ID: "current " + relPath, RelativePath: relPath, TagMediaKind: &stik,
			TagShow: &show, TagSeason: &season, TagEpisode: &episode}
	}
	composed, decomposed := "Die Anfänge", "Die Anfa"+combiningDiaeresis+"nge"

	current := map[string]library.MediaFile{}
	for _, file := range []library.MediaFile{tv("a.mp4", composed, 1), tv("b.mp4", decomposed, 2)} {
		current[file.RelativePath] = file
	}
	for i := range maxSeriesFolderFiles + 1 {
		file := tv(fmt.Sprintf("big/%05d.mp4", i), "Big", i+1)
		current[file.RelativePath] = file
	}

	stored := tv("gone.mp4", composed, 3)
	index := rootIndex{episodes: map[string]library.Episode{stored.ID: {SeasonNumber: 1, EpisodeNumber: 3}}}
	plan := (&rootPass{
		scanner: &Scanner{}, lib: library.Library{Name: "Filme", Type: library.TypeMovie},
		routes: routedFiles{episodes: current},
		walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
	}).planSeries()

	if got := slices.Sorted(maps.Keys(plan.shows)); !slices.Equal(got, []string{naming.ShowKey("Big")}) {
		t.Errorf("shows = %v, want only the Big show, its lookalike neighbours withheld", got)
	}
	if got := len(plan.shows[naming.ShowKey("Big")]); got != maxSeriesFolderFiles {
		t.Errorf("Big holds %d files, want the cap of %d", got, maxSeriesFolderFiles)
	}
	want := []finding{
		{"big/00000.mp4", ReasonSeriesFolderTruncated},
		{"a.mp4", naming.ReasonConfusableShow},
		{"b.mp4", naming.ReasonConfusableShow},
	}
	if !slices.Equal(plan.findings, want) {
		t.Errorf("findings = %v, want %v", plan.findings, want)
	}
	if !plan.holds(stored) {
		t.Error("holds(a vanished row of a withheld show) = false, want true")
	}
}

// TestRemoveVanishedConsultsTheSeriesPlan pins how removeVanished treats a
// vanished row with and without a series plan. See scenarios 2 and 3 in the
// file header.
func TestRemoveVanishedConsultsTheSeriesPlan(t *testing.T) {
	t.Parallel()

	const (
		// twin is "Dark" with U+034F appended, which renders like "Dark".
		twin = "Dark" + string(rune(0x034F))
		// extras is a file below Dark that no season folder holds, so it
		// backs no episode.
		extras = "Dark/Extras.mp4"
		// lies is the episode file that vanishes.
		lies = "Dark/Season 1/02 - Folge.mp4"
	)

	// stage indexes Dark's season 1 and its stray extras file, then returns
	// the index a rescan reads and the files that rescan still finds: Dark's
	// episode 1 and the twin's, with lies and extras both gone.
	stage := func(t *testing.T) (*Scanner, library.Library, rootIndex, map[string]library.MediaFile) {
		t.Helper()

		s, lib := reconciler(t)
		current := make(map[string]library.MediaFile)
		seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
		stored, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID:    lib.ID,
			RelativePath: extras,
			Playable:     true,
		})
		if err != nil {
			t.Fatalf("seeding %q: %v", extras, err)
		}
		current[extras] = stored
		reconcile(t, s, lib, current)

		index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
		if err != nil {
			t.Fatalf("loading the index: %v", err)
		}
		if len(index.episodes) != 2 {
			t.Fatalf("the first pass stored %d episodes, want Dark's two", len(index.episodes))
		}

		rescan := map[string]library.MediaFile{
			"Dark/Season 1/01 - Folge.mp4": current["Dark/Season 1/01 - Folge.mp4"],
			twin + "/Season 1/01 - Folge.mp4": {
				ID:           "twin",
				LibraryID:    lib.ID,
				RelativePath: twin + "/Season 1/01 - Folge.mp4",
			},
		}
		return s, lib, index, rescan
	}

	// remove runs the removal pass with plan and returns its two slices' paths.
	remove := func(t *testing.T, s *Scanner, index rootIndex, rescan map[string]library.MediaFile,
		plan *seriesPlan, summary *LibrarySummary,
	) (removed, survivors []string) {
		t.Helper()

		present := make(presentPaths, len(rescan))
		for relPath := range rescan {
			present[relPath] = struct{}{}
		}
		gone, kept, _, err := (&rootPass{
			scanner: s, index: index, present: present, skippedSet: nil, plan: plan, summary: summary,
		}).removeVanished(t.Context())
		if err != nil {
			t.Fatalf("removeVanished() = %v", err)
		}
		for _, file := range gone {
			removed = append(removed, file.RelativePath)
		}
		for _, file := range kept {
			survivors = append(survivors, file.RelativePath)
		}
		return removed, survivors
	}

	t.Run("a plan withholding the series keeps the episode's row and tombstones the rest", func(t *testing.T) {
		// Attributes checked: the removed and survivors paths,
		// LibrarySummary.FilesRemoved, seriesPlan.kept, and each vanished row's
		// MediaFile.DeletedAt.
		t.Parallel()

		s, lib, index, rescan := stage(t)
		plan := (&rootPass{
			scanner: s, lib: lib, routes: routedFiles{episodes: rescan},
			walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
		}).planSeries()

		var summary LibrarySummary
		removed, survivors := remove(t, s, index, rescan, plan, &summary)

		if want := []string{extras}; !slices.Equal(removed, want) {
			t.Errorf("removed = %q, want %q — only a row backing an episode is held; a stray file "+
				"below a withheld folder has no title or progress to protect", removed, want)
		}
		if want := []string{"Dark/Season 1/01 - Folge.mp4", lies}; !slices.Equal(survivors, want) {
			t.Errorf("survivors = %q, want %q — the held row is a survivor, so its frame stays "+
				"protected and nothing downstream reads it as gone", survivors, want)
		}
		if summary.FilesRemoved != 1 {
			t.Errorf("LibrarySummary.FilesRemoved = %d, want 1 — a held row was not removed", summary.FilesRemoved)
		}
		if plan.kept != 1 {
			t.Errorf("seriesPlan.kept = %d, want 1", plan.kept)
		}
		if deletedAt(t, s, lib, lies) {
			t.Errorf("%q is tombstoned, want it live while the twin stands (#443)", lies)
		}
		if !deletedAt(t, s, lib, extras) {
			t.Errorf("%q is live, want it tombstoned — it backs no episode", extras)
		}
	})

	t.Run("a nil plan tombstones every vanished row", func(t *testing.T) {
		// Attributes checked: the removed and survivors paths,
		// LibrarySummary.FilesRemoved, and each vanished row's
		// MediaFile.DeletedAt.
		t.Parallel()

		s, lib, index, rescan := stage(t)

		var summary LibrarySummary
		removed, survivors := remove(t, s, index, rescan, nil, &summary)

		if want := []string{extras, lies}; !slices.Equal(removed, want) {
			t.Errorf("removed = %q, want %q — with no plan nothing is withheld, so the pass is "+
				"exactly what it was before #443", removed, want)
		}
		if want := []string{"Dark/Season 1/01 - Folge.mp4"}; !slices.Equal(survivors, want) {
			t.Errorf("survivors = %q, want %q", survivors, want)
		}
		if summary.FilesRemoved != 2 {
			t.Errorf("LibrarySummary.FilesRemoved = %d, want 2", summary.FilesRemoved)
		}
		for _, relPath := range []string{extras, lies} {
			if !deletedAt(t, s, lib, relPath) {
				t.Errorf("%q is live, want it tombstoned", relPath)
			}
		}
	})
}

// TestRemoveVanishedStopsParsingOnCancellation pins that a cancelled scan
// stops the removal pass before its next folder parse rather than parsing every
// series folder that lost a row on the way to a TombstoneMany that cannot
// commit anyway (#446). See scenario 4 in the file header.
func TestRemoveVanishedStopsParsingOnCancellation(t *testing.T) {
	// Attributes checked: the error returned, the removed and survivors
	// slices, the keys of seriesPlan.scopes, LibrarySummary.FilesRemoved,
	// seriesPlan.kept, and each vanished row's MediaFile.DeletedAt.
	t.Parallel()

	folders := []string{"Alpha", "Bravo", "Charlie", "Delta"}

	s, lib := reconciler(t)
	current := make(map[string]library.MediaFile)
	for _, folder := range folders {
		seasonEpisodes(t, s, lib, current, folder+"/Season 1", 1, 2)
	}
	reconcile(t, s, lib, current)

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index: %v", err)
	}
	if len(index.episodes) != 8 {
		t.Fatalf("the first pass stored %d episodes, want two for each of the four series", len(index.episodes))
	}

	// Each folder keeps its episode 1, so all four stay grouped and none is
	// withheld: every vanished episode 2 is a row holds must parse its folder
	// to answer for.
	rescan := make(map[string]library.MediaFile, len(folders))
	present := make(presentPaths, len(folders))
	for _, folder := range folders {
		relPath := folder + "/Season 1/01 - Folge.mp4"
		rescan[relPath] = current[relPath]
		present[relPath] = struct{}{}
	}
	plan := (&rootPass{
		scanner: s, lib: lib, routes: routedFiles{episodes: rescan},
		walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: nil, index: index,
	}).planSeries()

	// Two Err calls pass and the third reports the cancellation. index.files
	// is ordered by path, a present episode 1 is passed over before the check,
	// and so the calls land on Alpha's and Bravo's episode 2, then Charlie's.
	ctx := &countdownContext{Context: t.Context(), limit: 2}

	var summary LibrarySummary
	removed, survivors, reapable, err := (&rootPass{
		scanner: s, index: index, present: present, skippedSet: nil, plan: plan, summary: &summary,
	}).removeVanished(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("removeVanished() error = %v, want context.Canceled — the scan was cancelled before "+
			"Charlie's row was asked about, and a parse past that point is work nothing will use", err)
	}
	if removed != nil || survivors != nil || reapable != nil {
		t.Errorf("removeVanished() = %d removed, %d survivors, %d reapable, want all nil — a pass that "+
			"stopped partway has no complete partition to hand on", len(removed), len(survivors), len(reapable))
	}
	if got, want := slices.Sorted(maps.Keys(plan.scopes)), []string{"Alpha", "Bravo"}; !slices.Equal(got, want) {
		t.Errorf("seriesPlan.scopes holds %q, want %q — each cached folder is one ParseSeries call, and "+
			"none should run once the context reports the cancellation", got, want)
	}
	if summary.FilesRemoved != 0 {
		t.Errorf("LibrarySummary.FilesRemoved = %d, want 0 — nothing was tombstoned, so nothing "+
			"may be counted as removed", summary.FilesRemoved)
	}
	if plan.kept != 0 {
		t.Errorf("seriesPlan.kept = %d, want 0 — none of the four folders withheld anything", plan.kept)
	}
	for _, folder := range folders {
		relPath := folder + "/Season 1/02 - Folge.mp4"
		if deletedAt(t, s, lib, relPath) {
			t.Errorf("%q is tombstoned, want it live — a cancelled pass must not reach TombstoneMany", relPath)
		}
	}
}

// TestRemoveVanishedReportsReapableRows pins the reapable set removeVanished
// hands writeEpisodes: the media_file rows whose slot a fresh file may take by
// reaping them early, because nothing this scan saw can resurrect them into it
// (#375). See scenario 5 in the file header.
func TestRemoveVanishedReportsReapableRows(t *testing.T) {
	// Attributes checked: the paths of the identifiers in the reapable set,
	// the removed and survivors paths, and seriesPlan.kept.
	t.Parallel()

	const (
		// twin is "Dark" with U+034F appended, which renders like "Dark", so
		// Dark's series folder is withheld while both stand.
		twin = "Dark" + string(rune(0x034F))
		// held is the vanished episode inside the withheld Dark folder.
		held = "Dark/Season 1/02 - Folge.mp4"
		// vanishing is the file this scan finds gone.
		vanishing = "Lupin/Season 1/02 - Folge.mp4"
		// stillGone is the file an earlier scan already tombstoned and this
		// one still does not find.
		stillGone = "Lupin/Season 1/03 - Folge.mp4"
		// returned is the file an earlier scan tombstoned and this one finds
		// again.
		returned = "Lupin/Season 1/04 - Folge.mp4"
		// unseen is a file below a subtree this scan's walk skipped.
		unseen = "Heroes/Season 1/01 - Folge.mp4"
	)

	// Every row is a real media_file with a real episode, so the plan's
	// question about the withheld folder is answered from a real parse and
	// every one of them is a row whose reaping would free a slot.
	s, lib := reconciler(t)
	current := make(map[string]library.MediaFile)
	seasonEpisodes(t, s, lib, current, "Dark/Season 1", 1, 2)
	seasonEpisodes(t, s, lib, current, "Lupin/Season 1", 1, 2, 3, 4)
	seasonEpisodes(t, s, lib, current, "Heroes/Season 1", 1)
	reconcile(t, s, lib, current)

	if err := s.db.MediaFiles().TombstoneMany(t.Context(),
		[]string{current[stillGone].ID, current[returned].ID}); err != nil {
		t.Fatalf("tombstoning the earlier scan's rows: %v", err)
	}

	index, err := (&rootPass{scanner: s, lib: lib, walked: walkResult{}}).loadRoot(t.Context())
	if err != nil {
		t.Fatalf("loading the index: %v", err)
	}
	pathByID := make(map[string]string, len(index.files))
	for _, file := range index.files {
		pathByID[file.ID] = file.RelativePath
	}

	rescan := map[string]library.MediaFile{
		"Dark/Season 1/01 - Folge.mp4":  current["Dark/Season 1/01 - Folge.mp4"],
		"Lupin/Season 1/01 - Folge.mp4": current["Lupin/Season 1/01 - Folge.mp4"],
		returned:                        current[returned],
		twin + "/Season 1/01 - Folge.mp4": {
			ID:           "twin",
			LibraryID:    lib.ID,
			RelativePath: twin + "/Season 1/01 - Folge.mp4",
		},
	}
	present := make(presentPaths, len(rescan))
	for relPath := range rescan {
		present[relPath] = struct{}{}
	}
	skipped := skippedPrefixSet("Heroes")
	plan := (&rootPass{
		scanner: s, lib: lib, routes: routedFiles{episodes: rescan},
		walked: walkResult{truncated: false, prunedIncomplete: false}, skippedSet: skipped, index: index,
	}).planSeries()

	var summary LibrarySummary
	gone, kept, reapable, err := (&rootPass{
		scanner: s, index: index, present: present, skippedSet: skipped, plan: plan, summary: &summary,
	}).removeVanished(t.Context())
	if err != nil {
		t.Fatalf("removeVanished() = %v, want nil", err)
	}

	var reapablePaths []string
	for id := range reapable {
		relPath, known := pathByID[id]
		if !known {
			t.Errorf("reapable names %q, which is no row in the index", id)
			continue
		}
		reapablePaths = append(reapablePaths, relPath)
	}
	slices.Sort(reapablePaths)
	if want := []string{vanishing, stillGone}; !slices.Equal(reapablePaths, want) {
		t.Errorf("reapable holds %q, want %q — a row tombstoned this scan or still absent since "+
			"an earlier one is a file nothing this scan can resurrect; a present row, a tombstone "+
			"whose path came back, a row the walk never looked for and a row the plan holds are "+
			"all still spoken for", reapablePaths, want)
	}

	// The staging itself, so a wrong reapable set cannot be blamed on rows
	// that landed in the wrong partition.
	var removed, survivors []string
	for _, file := range gone {
		removed = append(removed, file.RelativePath)
	}
	for _, file := range kept {
		survivors = append(survivors, file.RelativePath)
	}
	if want := []string{vanishing}; !slices.Equal(removed, want) {
		t.Errorf("removed = %q, want %q", removed, want)
	}
	wantSurvivors := []string{
		"Dark/Season 1/01 - Folge.mp4", held, unseen,
		"Lupin/Season 1/01 - Folge.mp4", stillGone, returned,
	}
	if !slices.Equal(survivors, wantSurvivors) {
		t.Errorf("survivors = %q, want %q", survivors, wantSurvivors)
	}
	if plan.kept != 1 {
		t.Errorf("seriesPlan.kept = %d, want 1 — the withheld row has to have been held for its "+
			"absence from reapable to mean anything", plan.kept)
	}

	// The same pass with no plan, as a movie root runs it: movies hold no
	// episode slot, so there is nothing for a reapable set to free.
	_, _, movieReapable, err := (&rootPass{
		scanner: s, index: index, present: present, skippedSet: skipped, plan: nil, summary: &summary,
	}).removeVanished(t.Context())
	if err != nil {
		t.Fatalf("removeVanished() with a nil plan = %v, want nil", err)
	}
	if movieReapable != nil {
		t.Errorf("removeVanished() with a nil plan returned reapable = %v, want nil", movieReapable)
	}
}

// deletedAt reports whether the stored row at relPath is tombstoned, failing
// the test if the row cannot be read at all.
func deletedAt(t *testing.T, s *Scanner, lib library.Library, relPath string) bool {
	t.Helper()

	file, err := storagetest.MediaFileByLocation(t.Context(), s.db, lib.ID, relPath)
	if err != nil {
		t.Fatalf("reading %q: %v", relPath, err)
	}
	return file.DeletedAt != nil
}
