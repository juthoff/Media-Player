// Tests for how a retagged file moves between scans once its embedded season
// and episode numbers outrank its path (#599).
//
// Both scenarios drive planSeries and reconcileSeries directly over a real
// index, with the Tag fields set on the current map the probe pass would hand
// over — the same fixture shape series_internal_test.go uses — because the
// claim is about the writes a second pass makes, not about the probe.
//
// Scenarios:
//  1. a file whose tags change between scans moves to the slot they name —
//     checks: the episode row's SeasonNumber and EpisodeNumber, that it is
//     still backed by the same media_file, that the season it left is pruned
//     and that the season it entered has no folder name
//  2. files trading or rotating their embedded episode numbers all move in one
//     scan, a slot cycle no path change could make — checks: the findings
//     (none) and each file's EpisodeNumber
package scanner

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// retag sets the embedded season and episode numbers on one file of a
// synthetic library, as a re-probe of a retagged file would leave them; a
// negative argument clears that tag.
func retag(current map[string]library.MediaFile, relPath string, season, episode int) {
	file := current[relPath]
	file.TagSeason, file.TagEpisode = nil, nil
	if season >= 0 {
		file.TagSeason = &season
	}
	if episode >= 0 {
		file.TagEpisode = &episode
	}
	current[relPath] = file
}

// TestRetaggedEpisodeMoves covers scenario 1. See the file header.
func TestRetaggedEpisodeMoves(t *testing.T) {
	// Attributes checked: the moved row's numbers and MediaFileID, the seasons
	// left behind, and the new season's FolderName.
	t.Parallel()

	s, lib := reconciler(t)
	current := make(map[string]library.MediaFile)
	const pilot = "Show/Season 01/05 - Pilot.mp4"
	addSeasonFile(t, s, lib, current, pilot)

	if findings := reconcile(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the first scan reports %v, want nothing", findings)
	}
	before, backs := storedEpisodeOf(t, s, lib, current[pilot])
	if !backs || before.SeasonNumber != 1 || before.EpisodeNumber != 5 {
		t.Fatalf("the first scan stored %+v (backed: %v), want S1E5 from the path", before, backs)
	}

	retag(current, pilot, 2, 3)
	if findings := rescan(t, s, lib, current); len(findings) != 0 {
		t.Fatalf("the rescan reports %v, want nothing — the tag names a free slot", findings)
	}

	after, backs := storedEpisodeOf(t, s, lib, current[pilot])
	if !backs || after.SeasonNumber != 2 || after.EpisodeNumber != 3 {
		t.Fatalf("after the retag the file backs %+v (backed: %v), want S2E3", after, backs)
	}
	if after.ID != before.ID || after.MediaFileID != current[pilot].ID {
		t.Errorf("the episode is {ID %s, MediaFileID %s}, want {%s, %s} — a move keeps the row and the "+
			"progress joined to it", after.ID, after.MediaFileID, before.ID, current[pilot].ID)
	}

	seasons, err := s.db.Seasons().ListBySeries(t.Context(), after.SeriesID)
	if err != nil {
		t.Fatalf("listing the seasons: %v", err)
	}
	if len(seasons) != 1 || seasons[0].Number != 2 || seasons[0].FolderName != "" {
		t.Errorf("seasons = %+v, want only season 2, with no folder name — season 1 is empty now and "+
			"pruned, and no folder claims season 2", seasons)
	}
}

// TestSwappedEmbeddedEpisodesMove covers scenario 2. See the file header.
func TestSwappedEmbeddedEpisodesMove(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// before and after are each file's embedded episode number on the two
		// scans, in the order files lists them.
		files  []string
		before []int
		after  []int
	}{
		{
			name:   "two files trading numbers",
			files:  []string{"Show/Season 01/a.mp4", "Show/Season 01/b.mp4"},
			before: []int{1, 2},
			after:  []int{2, 1},
		},
		{
			// Two disjoint cycles, both broken in the one parking round.
			name: "two independent pairs trading numbers",
			files: []string{
				"Show/Season 01/a.mp4", "Show/Season 01/b.mp4", "Show/Season 01/c.mp4", "Show/Season 01/d.mp4",
			},
			before: []int{1, 2, 3, 4},
			after:  []int{2, 1, 4, 3},
		},
		{
			name:   "three files rotating numbers",
			files:  []string{"Show/Season 01/a.mp4", "Show/Season 01/b.mp4", "Show/Season 01/c.mp4"},
			before: []int{1, 2, 3},
			after:  []int{2, 3, 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: the rescan's findings and every row's
			// EpisodeNumber.
			t.Parallel()

			s, lib := reconciler(t)
			current := make(map[string]library.MediaFile)
			for i, path := range tt.files {
				addSeasonFile(t, s, lib, current, path)
				retag(current, path, -1, tt.before[i])
			}
			if findings := reconcile(t, s, lib, current); len(findings) != 0 {
				t.Fatalf("the first scan reports %v, want nothing", findings)
			}

			for i, path := range tt.files {
				retag(current, path, -1, tt.after[i])
			}
			if findings := rescan(t, s, lib, current); len(findings) != 0 {
				t.Errorf("the rescan reports %v, want nothing — the moves free each other's slots", findings)
			}

			for i, path := range tt.files {
				episode, backs := storedEpisodeOf(t, s, lib, current[path])
				if !backs || episode.EpisodeNumber != tt.after[i] {
					t.Errorf("%s backs %+v (backed: %v), want episode %d", path, episode, backs, tt.after[i])
				}
			}
		})
	}
}
