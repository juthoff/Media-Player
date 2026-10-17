// Tests for incumbentReason, which picks the reason a lookalike claimant of a
// withheld series folder, season or episode slot is reported under: its own, or
// the scanner's *Indexed variant when the file already backs an episode in the
// index (#424, #414).
//
// Package scanner, not scanner_test: incumbentReason is unexported, and the
// combinations below — a file present without an episode row, a path the walk
// did not hand over, a reason that is not a lookalike one — are each one branch
// that a real scan reaches only through a fixture built for that branch alone.
// rescan_test.go drives the two shapes a household meets end to end; this pins
// the decision itself.
//
// Scenarios:
//  1. a lookalike episode claimant that backs an episode — checks: the returned
//     reason is ReasonConfusableEpisodeIndexed
//  2. a lookalike season-folder claimant that backs an episode — checks: the
//     returned reason is ReasonConfusableSeasonFolderIndexed
//  3. a lookalike claimant whose file is current but backs no episode, for
//     all three reasons — checks: the returned reason is the base reason
//     unchanged
//  4. a lookalike claimant whose path is not in current, for all three reasons, even
//     though index holds an episode under an identifier — checks: the returned
//     reason is the base reason unchanged
//  5. a claimant whose file backs an episode but whose reason is not a
//     lookalike one — checks: the returned reason passes through unchanged
//  6. a lookalike series-folder claimant that backs an episode (#414) —
//     checks: the returned reason is ReasonConfusableSeriesFolderIndexed
//
// Out of scope: how ParseSeries decides a slot is withheld (internal/naming's
// numbering_test.go) and what the report then does with the reason
// (dedupe_internal_test.go, rescan_test.go).
package scanner

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestIncumbentReason pins which lookalike claimant is reported as the one the
// library currently plays. See the file header for the scenario list.
func TestIncumbentReason(t *testing.T) {
	t.Parallel()

	const (
		playingPath = "Dark/Season 01/02 - Lügen.mp4"
		idlePath    = "Dark/Season 01/02 - Lügen" + zeroWidthSpace + ".mp4"
		missingPath = "Dark/Season 01/02 - Weg.mp4"
		playingID   = "file-playing"
		idleID      = "file-idle"
	)

	// current is the shape the probe pass hands over: relative path to the
	// file's row as of this scan. index.episodes is keyed by the file an
	// episode plays from. missingPath is absent from current altogether.
	current := map[string]library.MediaFile{
		playingPath: {ID: playingID, RelativePath: playingPath},
		idlePath:    {ID: idleID, RelativePath: idlePath},
	}
	index := rootIndex{
		episodes: map[string]library.Episode{
			playingID: {MediaFileID: playingID, EpisodeNumber: 2},
		},
	}

	tests := []struct {
		name string
		item naming.Unmatched
		want string
	}{
		{
			name: "an episode claimant backing an episode is the indexed one",
			item: naming.Unmatched{Path: playingPath, Reason: naming.ReasonConfusableEpisode},
			want: ReasonConfusableEpisodeIndexed,
		},
		{
			name: "a season-folder claimant backing an episode is the indexed one",
			item: naming.Unmatched{Path: playingPath, Reason: naming.ReasonConfusableSeasonFolder},
			want: ReasonConfusableSeasonFolderIndexed,
		},
		{
			// #414: the file's path is the same whichever level of the tree
			// the lookalike sits at — here the series folder.
			name: "a series-folder claimant backing an episode is the indexed one",
			item: naming.Unmatched{Path: playingPath, Reason: naming.ReasonConfusableSeriesFolder},
			want: ReasonConfusableSeriesFolderIndexed,
		},
		{
			name: "an episode claimant present but backing nothing keeps its reason",
			item: naming.Unmatched{Path: idlePath, Reason: naming.ReasonConfusableEpisode},
			want: naming.ReasonConfusableEpisode,
		},
		{
			name: "a season-folder claimant present but backing nothing keeps its reason",
			item: naming.Unmatched{Path: idlePath, Reason: naming.ReasonConfusableSeasonFolder},
			want: naming.ReasonConfusableSeasonFolder,
		},
		{
			name: "a series-folder claimant present but backing nothing keeps its reason",
			item: naming.Unmatched{Path: idlePath, Reason: naming.ReasonConfusableSeriesFolder},
			want: naming.ReasonConfusableSeriesFolder,
		},
		{
			name: "an episode claimant missing from current keeps its reason",
			item: naming.Unmatched{Path: missingPath, Reason: naming.ReasonConfusableEpisode},
			want: naming.ReasonConfusableEpisode,
		},
		{
			name: "a season-folder claimant missing from current keeps its reason",
			item: naming.Unmatched{Path: missingPath, Reason: naming.ReasonConfusableSeasonFolder},
			want: naming.ReasonConfusableSeasonFolder,
		},
		{
			name: "a series-folder claimant missing from current keeps its reason",
			item: naming.Unmatched{Path: missingPath, Reason: naming.ReasonConfusableSeriesFolder},
			want: naming.ReasonConfusableSeriesFolder,
		},
		{
			// A duplicate loser that happens to back an episode is not a
			// lookalike, and has no Indexed variant to be reported under.
			name: "a non-lookalike reason passes through even for a playing file",
			item: naming.Unmatched{Path: playingPath, Reason: naming.ReasonDuplicateEpisode},
			want: naming.ReasonDuplicateEpisode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: incumbentReason's returned reason.
			t.Parallel()

			if got := incumbentReason(tc.item, current, index); got != tc.want {
				t.Errorf("incumbentReason(%+v) = %q, want %q — the Indexed variant is how a "+
					"household tells which of two identical-looking files the library plays, so "+
					"marking the wrong one invites deleting the episode", tc.item, got, tc.want)
			}
		})
	}
}
