// Tests for the one thing writeEpisodes' slot-held cap must not do: withdraw a
// finding that is not the kind it bounds.
//
// Package scanner, not scanner_test. writeEpisodes takes its two lookups as
// function parameters — holders and parsedPaths — precisely so a caller can
// supply them, and that is what makes this scenario a fixture rather than a
// staging problem: driven through a scan, arranging for one blocked file's slot
// to be held by a path the same scan parsed and that wrote the same number,
// alongside fifty-one whose holders it did not parse, means building two whole
// libraries' worth of collisions and hoping the parser resolves them the way
// the scenario needs.
//
// The index is real. What blocks each queued episode is the schema's own unique
// index on (season_id, episode_number), so a stubbed repository would prove the
// stub rather than the constraint.
//
// Scenarios:
//  1. a duplicate-episode finding survives the slot-held cap that withdraws its
//     neighbours — checks: the number of ReasonEpisodeSlotHeld findings, the
//     single ReasonEpisodeSlotHeldTruncated finding and the folder it names,
//     the surviving naming.ReasonDuplicateEpisode finding and the path it
//     names, and that writeEpisodes reported no change
//  2. isSameScanRival, the stall branch's rival check, table-driven: an
//     unheld slot, a holder with a different number as written, a holder this
//     run did not parse, a holder this run parsed, and a parsed holder matched
//     through an absolutely numbered blocked row's AbsoluteNumber — checks: the
//     returned verdict, and the number of parsedPaths calls, which must be zero
//     whenever the cheap checks already decide
//  3. a stalled slot whose holder's file is tombstoned and named in reapable
//     is freed by reaping that file, and nothing else is (#375), table-driven:
//     a tombstoned holder in reapable, a tombstoned holder with reapable nil, a
//     live holder named in reapable, a live same-scan rival, and two blocked
//     files of which only one has a reapable holder — checks: the findings by
//     path and reason, the changed flag, ErrNotFound from MediaFiles().Get for
//     a reaped holder and its DeletedAt for a kept one, and which file's
//     episode row each slot holds afterwards
//
// Out of scope:
//   - writeEpisodes' errors.Is(result.Err, storage.ErrConflict) arm, the
//     per-row error that is not a conflict.
//     MediaFileRepo's and EpisodeRepo's contract is that ErrConflict is the only
//     error UpsertMany reports per row — internal/storage collapses every SQLite
//     constraint into it — so no row this fixture can write reaches that arm. It
//     is a check on that contract rather than a branch a caller can take.
//   - The cap's own boundary, which TestWriteEpisodesAggregatesSlotHeldFloodPerFolder
//     in series_internal_test.go already drives at and one past
//     maxEpisodeSlotHeldFindings.
package scanner

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// TestWriteEpisodesKeepsADuplicateFindingPastTheSlotHeldCap covers the cap
// withdrawing only what it bounds: one past maxEpisodeSlotHeldFindings
// slot-held findings fold into the folder's aggregate, while the one blocked
// file whose holder is a same-number rival this run parsed keeps its
// naming.ReasonDuplicateEpisode finding. See scenario 1 in the file header.
func TestWriteEpisodesKeepsADuplicateFindingPastTheSlotHeldCap(t *testing.T) {
	// Attributes checked: the counts and contents of the three finding kinds,
	// and the changed flag.
	t.Parallel()

	s, lib := reconciler(t)

	// One folder's worth of slots, all of them already held. The count is one
	// past the cap so the truncation actually runs, plus the one whose holder
	// this run parsed and that wrote the same number — which is what the cap
	// must not take with it.
	const (
		folder = "Dark"
		held   = maxEpisodeSlotHeldFindings + 1
	)

	series, err := s.db.Series().Upsert(t.Context(), library.Series{
		LibraryID: lib.ID, FolderName: folder, Title: folder,
	})
	if err != nil {
		t.Fatalf("seeding the series: %v", err)
	}
	season, err := s.db.Seasons().Upsert(t.Context(), library.Season{
		SeriesID: series.ID, Number: 1, FolderName: "Season 1",
		NumberingMode: library.NumberingSeasonRelative,
	})
	if err != nil {
		t.Fatalf("seeding the season: %v", err)
	}

	// The rows that hold the slots. Every one of them is a real episode over a
	// real media_file, so the conflicts below are the schema's rather than a
	// stub's.
	holderPaths := make([]string, held+1)
	holderRows := make([]library.Episode, 0, held+1)
	for i := range holderPaths {
		holderPaths[i] = fmt.Sprintf("%s/Season 1/%02d - Folge.mp4", folder, i+1)
		file, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID: lib.ID, RelativePath: holderPaths[i], Playable: true,
		})
		if err != nil {
			t.Fatalf("seeding the holder %q: %v", holderPaths[i], err)
		}
		holderRows = append(holderRows, library.Episode{
			SeriesID: series.ID, SeasonID: season.ID, MediaFileID: file.ID,
			SeasonNumber: 1, EpisodeNumber: i + 1, Title: "Folge",
		})
	}
	for i, result := range mustUpsertEpisodes(t, s, holderRows) {
		if result.Err != nil {
			t.Fatalf("seeding the holding episode at slot %d: %v", i+1, result.Err)
		}
	}

	// The batch that wants those same slots: different files, same season and
	// same numbers, so every one of them is refused by the unique index.
	queue := make([]pendingEpisode, 0, held+1)
	for i := range holderPaths {
		relPath := fmt.Sprintf("%s/Season 1/%02d - Ersatz.mp4", folder, i+1)
		file, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
			LibraryID: lib.ID, RelativePath: relPath, Playable: true,
		})
		if err != nil {
			t.Fatalf("seeding the challenger %q: %v", relPath, err)
		}
		queue = append(queue, pendingEpisode{relPath, library.Episode{
			SeriesID: series.ID, SeasonID: season.ID, MediaFileID: file.ID,
			SeasonNumber: 1, EpisodeNumber: i + 1, Title: "Ersatz",
		}})
	}

	// The distinction the cap must respect. Slot 1's holder is a path this run
	// parsed that wrote the same number, 1, as the file it blocks, so its loser
	// is a duplicate the parser itself would have rejected — a different
	// condition with a different explanation. Every other slot's holder is a
	// path this run never handed to the parser, which is the slot-held flood
	// the cap exists against.
	duplicatePath := queue[0].path
	holders := func() map[episodeSlot]slotHolder {
		return map[episodeSlot]slotHolder{{season.ID, 1}: {path: holderPaths[0], written: 1}}
	}
	parsed := func() map[string]struct{} {
		return map[string]struct{}{holderPaths[0]: {}}
	}

	findings, changed, err := (&rootPass{
		scanner: s, lib: library.Library{ID: lib.ID}, reapable: nil,
	}).writeEpisodes(t.Context(), folder, queue, holders, parsed)
	if err != nil {
		t.Fatalf("writeEpisodes() = %v, want nil: every refusal here is a slot conflict, which is "+
			"a finding rather than a failed scan", err)
	}
	if changed {
		t.Error("writeEpisodes() reported a change, want none — every row in the batch was " +
			"refused, so nothing was written and no series' updated_at should move for it")
	}

	var slotHeld, aggregate, duplicate []finding
	for _, f := range findings {
		switch f.reason {
		case ReasonEpisodeSlotHeld:
			slotHeld = append(slotHeld, f)
		case ReasonEpisodeSlotHeldTruncated:
			aggregate = append(aggregate, f)
		case naming.ReasonDuplicateEpisode:
			duplicate = append(duplicate, f)
		default:
			t.Errorf("writeEpisodes() reported %v, which is none of the three reasons a blocked "+
				"batch can produce", f)
		}
	}

	if len(slotHeld) != 0 {
		t.Errorf("%d individual ReasonEpisodeSlotHeld findings survived past the cap, want none — "+
			"the aggregate entry replaces every one of them", len(slotHeld))
	}
	if want := []finding{{folder, ReasonEpisodeSlotHeldTruncated}}; len(aggregate) != 1 ||
		aggregate[0] != want[0] {
		t.Errorf("the aggregate findings are %v, want %v — added exactly once, naming the series "+
			"folder rather than any one file", aggregate, want)
	}
	if want := []finding{{duplicatePath, naming.ReasonDuplicateEpisode}}; len(duplicate) != 1 ||
		duplicate[0] != want[0] {
		t.Errorf("the surviving duplicate findings are %v, want %v — the cap bounds the "+
			"slot-held flood and nothing else, so a file whose slot is held by something this "+
			"run itself parsed keeps its own, different explanation", duplicate, want)
	}
}

// TestIsSameScanRival covers the rival check writeEpisodes runs on every
// stalled row: what it answers, and that it only builds parsedPaths once a
// holder has passed the cheap checks — the laziness reconcileSeries'
// sync.OnceValue relies on. See scenario 2 in the file header.
func TestIsSameScanRival(t *testing.T) {
	t.Parallel()

	// rivalPath is the holder path every case's parsed set may or may not
	// contain.
	const rivalPath = "Dark/Season 1/03 - Folge.mp4"

	// absolute is the number as written of the absolutely numbered case, kept
	// addressable for library.Episode.AbsoluteNumber.
	absolute := 103

	// tests is the table; each case names the holder, whether the slot was held
	// at all, the blocked row, and what the parsed set holds.
	tests := []struct {
		// name is the subtest name.
		name string
		// holder is the slot's pre-write holder.
		holder slotHolder
		// held is whether slotHolders had a row for the slot.
		held bool
		// blocked is the episode that wanted the slot.
		blocked library.Episode
		// parsed is the set parsedPaths returns.
		parsed map[string]struct{}
		// want is the expected verdict.
		want bool
		// wantCalls is how many times parsedPaths must have been called.
		wantCalls int
	}{
		{
			name:      "unheld slot",
			holder:    slotHolder{},
			held:      false,
			blocked:   library.Episode{EpisodeNumber: 3},
			parsed:    map[string]struct{}{rivalPath: {}},
			want:      false,
			wantCalls: 0,
		},
		{
			name:      "held, different number as written",
			holder:    slotHolder{path: rivalPath, written: 4},
			held:      true,
			blocked:   library.Episode{EpisodeNumber: 3},
			parsed:    map[string]struct{}{rivalPath: {}},
			want:      false,
			wantCalls: 0,
		},
		{
			name:      "held, same number, holder not parsed this run",
			holder:    slotHolder{path: rivalPath, written: 3},
			held:      true,
			blocked:   library.Episode{EpisodeNumber: 3},
			parsed:    map[string]struct{}{"Dark/Season 1/03 - Andere.mp4": {}},
			want:      false,
			wantCalls: 1,
		},
		{
			name:      "held, same number, holder parsed this run",
			holder:    slotHolder{path: rivalPath, written: 3},
			held:      true,
			blocked:   library.Episode{EpisodeNumber: 3},
			parsed:    map[string]struct{}{rivalPath: {}},
			want:      true,
			wantCalls: 1,
		},
		{
			// The blocked row's EpisodeNumber is its resolved, season-relative
			// number; its number as written lives in AbsoluteNumber, and that is
			// the one the holder must match.
			name:      "held, absolutely numbered blocked row matched by AbsoluteNumber",
			holder:    slotHolder{path: rivalPath, written: absolute},
			held:      true,
			blocked:   library.Episode{EpisodeNumber: 3, AbsoluteNumber: &absolute},
			parsed:    map[string]struct{}{rivalPath: {}},
			want:      true,
			wantCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned verdict, the number of parsedPaths calls.
			t.Parallel()

			calls := 0
			parsedPaths := func() map[string]struct{} {
				calls++
				return tc.parsed
			}

			if got := isSameScanRival(tc.holder, tc.held, tc.blocked, parsedPaths); got != tc.want {
				t.Errorf("isSameScanRival() = %v, want %v", got, tc.want)
			}
			if calls != tc.wantCalls {
				t.Errorf("parsedPaths called %d times, want %d — it must be built only once a "+
					"holder has passed the held and number-as-written checks", calls, tc.wantCalls)
			}
		})
	}
}

// reapSlot is one slot in a TestWriteEpisodesReapsTombstonedHolder case: a
// holder already in it and a challenger queued for it.
type reapSlot struct {
	// tombstoned is whether the holder's media_file row is tombstoned before
	// writeEpisodes runs.
	tombstoned bool
	// reapable is whether the holder's media_file ID is in the reapable set.
	reapable bool
	// parsed is whether the holder's path is in parsedPaths, which makes it a
	// same-scan rival.
	parsed bool
	// want is the reason the challenger is reported under, or "" when it is
	// placed.
	want string
}

// TestWriteEpisodesReapsTombstonedHolder covers the early reap (#375): a slot
// whose only holder is a tombstoned file a fresh file is now claiming is freed
// by reaping that file, and only a holder that is both tombstoned and named in
// reapable is. See scenario 3 in the file header.
func TestWriteEpisodesReapsTombstonedHolder(t *testing.T) {
	t.Parallel()

	const folder = "Dark"

	tests := []struct {
		// name is the subtest name.
		name string
		// slots are the season's slots, numbered from 1 in order.
		slots []reapSlot
		// wantChanged is the changed flag writeEpisodes must return.
		wantChanged bool
	}{
		{
			name:        "a tombstoned holder in reapable is reaped and its slot filled",
			slots:       []reapSlot{{tombstoned: true, reapable: true}},
			wantChanged: true,
		},
		{
			// The pre-#375 behaviour, still right when the removal pass did not
			// vouch for the row: a tombstone alone is not enough.
			name:  "a tombstoned holder missing from reapable keeps its slot",
			slots: []reapSlot{{tombstoned: true, want: ReasonEpisodeSlotHeld}},
		},
		{
			// reapable is only ever built from tombstoned rows, but the reap
			// must not trust that: deleting a live row would take a title away.
			name:  "a live holder named in reapable is not reaped",
			slots: []reapSlot{{reapable: true, want: ReasonEpisodeSlotHeld}},
		},
		{
			name:  "a live same-scan rival is a duplicate and is not reaped",
			slots: []reapSlot{{parsed: true, want: naming.ReasonDuplicateEpisode}},
		},
		{
			name: "only the reapable holder of two blocked files is reaped",
			slots: []reapSlot{
				{tombstoned: true, reapable: true},
				{want: ReasonEpisodeSlotHeld},
			},
			wantChanged: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the findings by path and reason, the changed
			// flag, each holder's media_file row afterwards, and which file's
			// episode each slot holds.
			t.Parallel()

			s, lib := reconciler(t)
			series, err := s.db.Series().Upsert(t.Context(), library.Series{
				LibraryID: lib.ID, FolderName: folder, Title: folder,
			})
			if err != nil {
				t.Fatalf("seeding the series: %v", err)
			}
			season, err := s.db.Seasons().Upsert(t.Context(), library.Season{
				SeriesID: series.ID, Number: 1, FolderName: "Season 1",
				NumberingMode: library.NumberingSeasonRelative,
			})
			if err != nil {
				t.Fatalf("seeding the season: %v", err)
			}

			// Real rows on both sides, so the conflict is the schema's unique
			// index and the reap is the real cascade from media_file to episode.
			holderRows := make([]library.Episode, 0, len(tc.slots))
			holderIDs := make([]string, len(tc.slots))
			challengerIDs := make([]string, len(tc.slots))
			queue := make([]pendingEpisode, 0, len(tc.slots))
			holderMap := make(map[episodeSlot]slotHolder, len(tc.slots))
			parsed := make(map[string]struct{})
			var reapable map[string]struct{}
			var tombstone []string
			var wantFindings []finding
			for i, slot := range tc.slots {
				number := i + 1
				holderPath := fmt.Sprintf("%s/Season 1/%02d - Alt.mp4", folder, number)
				holder, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
					LibraryID: lib.ID, RelativePath: holderPath, Playable: true,
				})
				if err != nil {
					t.Fatalf("seeding the holder %q: %v", holderPath, err)
				}
				holderIDs[i] = holder.ID
				holderRows = append(holderRows, library.Episode{
					SeriesID: series.ID, SeasonID: season.ID, MediaFileID: holder.ID,
					SeasonNumber: 1, EpisodeNumber: number, Title: "Alt",
				})
				holderMap[episodeSlot{season.ID, number}] = slotHolder{
					path: holderPath, written: number, fileID: holder.ID,
				}

				challengerPath := fmt.Sprintf("%s/Season 1/%02d - Neu.mp4", folder, number)
				challenger, err := storagetest.UpsertMediaFile(t.Context(), s.db, library.MediaFile{
					LibraryID: lib.ID, RelativePath: challengerPath, Playable: true,
				})
				if err != nil {
					t.Fatalf("seeding the challenger %q: %v", challengerPath, err)
				}
				challengerIDs[i] = challenger.ID
				queue = append(queue, pendingEpisode{challengerPath, library.Episode{
					SeriesID: series.ID, SeasonID: season.ID, MediaFileID: challenger.ID,
					SeasonNumber: 1, EpisodeNumber: number, Title: "Neu",
				}})

				if slot.tombstoned {
					tombstone = append(tombstone, holder.ID)
				}
				if slot.reapable {
					if reapable == nil {
						reapable = make(map[string]struct{})
					}
					reapable[holder.ID] = struct{}{}
				}
				if slot.parsed {
					parsed[holderPath] = struct{}{}
				}
				if slot.want != "" {
					wantFindings = append(wantFindings, finding{challengerPath, slot.want})
				}
			}
			for i, result := range mustUpsertEpisodes(t, s, holderRows) {
				if result.Err != nil {
					t.Fatalf("seeding the holding episode at slot %d: %v", i+1, result.Err)
				}
			}
			if err := s.db.MediaFiles().TombstoneMany(t.Context(), tombstone); err != nil {
				t.Fatalf("tombstoning the holders: %v", err)
			}

			holders := func() map[episodeSlot]slotHolder { return holderMap }
			parsedPaths := func() map[string]struct{} { return parsed }
			findings, changed, err := (&rootPass{
				scanner: s, lib: library.Library{ID: lib.ID}, reapable: reapable,
			}).writeEpisodes(t.Context(), folder, queue, holders, parsedPaths)
			if err != nil {
				t.Fatalf("writeEpisodes() = %v, want nil", err)
			}

			if !slices.Equal(findings, wantFindings) {
				t.Errorf("writeEpisodes() reported %v, want %v", findings, wantFindings)
			}
			if changed != tc.wantChanged {
				t.Errorf("writeEpisodes() changed = %v, want %v", changed, tc.wantChanged)
			}

			stored, err := s.db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), lib.ID)
			if err != nil {
				t.Fatalf("listing the episodes afterwards: %v", err)
			}
			playing := make(map[int]string, len(stored))
			for _, episode := range stored {
				playing[episode.EpisodeNumber] = episode.MediaFileID
			}

			for i, slot := range tc.slots {
				number := i + 1
				holder, err := s.db.MediaFiles().Get(t.Context(), holderIDs[i])
				if slot.want == "" {
					if !errors.Is(err, storage.ErrNotFound) {
						t.Errorf("slot %d: MediaFiles().Get() for the holder = %v, want ErrNotFound — "+
							"its slot was free only because the holder was reaped", number, err)
					}
					if playing[number] != challengerIDs[i] {
						t.Errorf("slot %d plays %q, want the challenger %q", number, playing[number],
							challengerIDs[i])
					}
					continue
				}
				if err != nil {
					t.Errorf("slot %d: MediaFiles().Get() for the holder = %v, want the row kept — "+
						"only a tombstoned holder the removal pass named may be reaped", number, err)
				} else if (holder.DeletedAt != nil) != slot.tombstoned {
					t.Errorf("slot %d: the holder's DeletedAt = %v, want tombstoned %v as staged",
						number, holder.DeletedAt, slot.tombstoned)
				}
				if playing[number] != holderIDs[i] {
					t.Errorf("slot %d plays %q, want the holder %q still in it", number,
						playing[number], holderIDs[i])
				}
			}
		})
	}
}

// mustUpsertEpisodes writes a batch of episode rows and fails the test if the
// call itself did not run.
//
// The per-row results are handed back rather than checked here: a caller
// staging holders wants every one of them to have succeeded, and a caller
// staging a conflict wants the opposite.
func mustUpsertEpisodes(t *testing.T, s *Scanner, episodes []library.Episode) []storage.EpisodeUpsertResult {
	t.Helper()

	results, err := s.db.Episodes().UpsertMany(t.Context(), episodes)
	if err != nil {
		t.Fatalf("writing %d episode rows: %v", len(episodes), err)
	}
	if len(results) != len(episodes) {
		t.Fatalf("UpsertMany returned %d results for %d rows; the whole batch has to be "+
			"accounted for", len(results), len(episodes))
	}
	return results
}
