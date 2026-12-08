// Tests for the numbering half of internal/naming.ParseSeries: how one season
// folder's leading digits are read, what is carried from one season to the next,
// and what happens when two files claim one slot.
//
// This is the package's one piece of cross-file reasoning, and it is where a
// wrong answer is most expensive: a mode resolved wrongly renumbers a whole
// season, the result is persisted, and nothing downstream can tell it from a
// library that was named that way. So the cases are built as whole series rather
// than as single folders — the rules are not per file and not even per folder,
// and a case that handed over one folder would be exercising a function that
// does not exist.
//
// Each case is a list of paths and an expectation per season: the number, the
// resolved mode, and every episode's resolved number with the absolute number
// kept alongside it. Paths and titles are left out of that expectation on
// purpose; season_test.go asserts every field of the tree once, and repeating
// them here would bury the numbers these cases exist for. The scenarios that
// are about which file won a slot, or whether any did, spell the path out,
// because there it is the whole point.
//
// Scenarios:
//  1. a season's mode is resolved from its own minimum and the previous
//     season's highest — checks: ParsedSeason.NumberingMode,
//     ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber,
//     ParsedEpisode.SeasonNumber, over the ordinary shapes, the threshold, the
//     precedence between the two rules that both claim a short first season, the
//     ambiguous fallback, gaps, and a leading 103
//  2. the value carried between seasons is the highest number as written —
//     checks: the same attributes across two absolute seasons in a row, a season
//     zero, and a season whose files all failed to yield a number
//  3. one series carrying all three modes at once — checks: the same attributes
//     for six consecutive season folders
//  4. the season-relative threshold is exactly MaxSeasonRelativeStart — checks:
//     ParsedSeason.NumberingMode at the constant and one past it
//  5. two files resolving to one slot — checks: ParsedEpisode.Path of the file
//     that won it, Unmatched.Path and Unmatched.Reason for the ones that did
//     not, ParsedSeason.Episodes length
//  6. files that render the same claiming one episode slot (#419, #423,
//     #429, #439) — checks: ParsedSeason.Number, ParsedSeason.NumberingMode,
//     ParsedEpisode.Path, ParsedEpisode.EpisodeNumber,
//     ParsedEpisode.AbsoluteNumber, Unmatched.Path and Unmatched.Reason: when
//     the slot's byte-first file has a lookalike — a decomposed letter, a
//     combining grapheme joiner before the mark, a tab for a space, a tab
//     before the extension, a doubled space, one that sorts after it, a
//     trailing space after the extension, a twin the app shows identically
//     because it differs only by its extension (.mkv, .m4v, .MP4) or the
//     padding on its number (#423), or one the app shows under the same
//     title because it differs only in the separator after the number —
//     "01- ", "01. ", an en dash — in punctuation at the title's edges — a
//     trailing dot or hyphen, a leading hyphen — or, titleless, in a
//     dangling separator (#429) — or one whose title differs only by letters
//     of another script, a Cyrillic small ie for a Latin "e" or a title spelled
//     wholly in Cyrillic, or whose own title spells its letters in two scripts,
//     a Cyrillic small ie carrying a combining acute or a Cyrillic dotted i
//     beside a Latin capital I for an "l" (#439) — every claimant, a third
//     plainly different file included, is reported ReasonConfusableEpisode and
//     the slot is left empty, while a plain winner beside a lookalike pair, a
//     case-only difference in the title, punctuation inside the title, a
//     letter difference within one script and a mixed-script loser of another
//     length behind a plain winner stay ordinary duplicates; an absolute season with one
//     withheld slot keeps its mode, and a season whose every
//     slot is withheld yields no season yet still anchors the next one — except
//     on a truncated call or for season zero — and a series whose only season
//     is withheld comes back with no seasons and every path reported
//  7. two folders claiming one season number — checks: ParsedSeason.FolderName,
//     ParsedSeason.Title, Unmatched.Reason, and that the number appears once,
//     with the plain-form rule driven from both sort positions rather than
//     only the one where the titled folder happens to sort first, and with a
//     folder titled in nothing but a kept zero-width joiner counting as a
//     plain form rather than a titled one (#382); and, when the winning folder
//     has a lookalike — a carriage return, a leading space, a doubled space, a
//     directional override, a decomposed rather than precomposed letter
//     (#406) or a combining grapheme joiner spliced before that letter's mark
//     (#413) away from it — or, the winner carrying a title, when another
//     claimant's title differs from it only by letters of another script — a
//     Cyrillic homoglyph, or "Сар" in a "Staffel" folder beside "Cap" in a
//     "Season" one, and the other way round, where the Cyrillic spelling is
//     the one that wins on bytes — or the winner's own title mixes Latin and
//     Cyrillic letters (#502) — every file under every claimant reported as
//     ReasonConfusableSeasonFolder with no season written, while a lookalike
//     pair that lost to a plain folder, two script-twin titles that lost to a
//     third, plain title, a loser whose own title mixes scripts beside a
//     single-script winner, a case-only difference, a Cyrillic
//     title that lost to an untitled folder and a Japanese title beside a
//     different Latin one stay ordinary duplicates, a lone Cyrillic-titled
//     folder is indexed as written, a variation selector-16 in a winning
//     folder's title is kept in ParsedSeason.Title even though the lookalike
//     comparison drops it (#413), and the withheld number still anchors
//     the season after it exactly as an indexed one would: across claimants,
//     never for season zero, never on a truncated call, and not at all when it
//     yielded no number (#399) — checks additionally
//     ParsedSeason.NumberingMode, ParsedEpisode.EpisodeNumber and
//     ParsedEpisode.AbsoluteNumber of the season after the withheld one
//  8. the answer does not depend on the order the paths arrived in — checks: the
//     season order, the episode order, the unmatched order, the whole tree —
//     WithheldSeasons and WithheldEpisodes included (#443) — against a run
//     over permuted input, and that the caller's slice is not
//     reordered, with a lookalike season-folder pair and a lookalike episode
//     pair among the input so that which claimant is read first cannot change
//     what is withheld
//  9. every path handed in comes back exactly once — checks: the episode and
//     report counts against the input length, and the full report for a series
//     hitting every reason at once, ReasonConfusableSeasonFolder and
//     ReasonConfusableEpisode included
//  10. a call told its file list is incomplete resolves each season on its own —
//     checks: ParsedSeason.NumberingMode, ParsedEpisode.EpisodeNumber and
//     ParsedEpisode.AbsoluteNumber for one series parsed whole, parsed with a
//     season missing, and parsed with that season missing and truncated set
//  11. an Override forces the mode detection would otherwise reach — checks:
//     ParsedSeason.NumberingMode, ParsedEpisode.EpisodeNumber and
//     ParsedEpisode.AbsoluteNumber, for a series-wide default that cascades
//     to a season it does not name and resolves what would otherwise be
//     ambiguous, a season-specific entry that wins over that default, a
//     season-specific entry that forces season-relative over what detection
//     would resolve absolute, a forced absolute season with no anchor to
//     subtract, a forced absolute season whose numbers do not clear the
//     anchor, a season entry carrying no mode at all, an entry naming a
//     season the series does not have, and a forced season on a call whose
//     file list is incomplete. The anchor a forced season leaves behind is
//     checked alongside, since it is the one thing an override is documented
//     not to move
//
// Out of scope:
//   - The folder and filename shapes that feed these rules, in season_test.go.
//   - Matching an Override's series name against a folder, and converting
//     config.Library.NumberingOverrides into one: this package takes the
//     value as given, and both belong to whatever calls it.
package naming_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// seasonWant is the part of a ParsedSeason a numbering scenario is about.
type seasonWant struct {
	// number is the season number the folder is expected to yield.
	number int
	// folderName is the directory expected to have won that number. It is only
	// checked when set, because only the tie-breaking scenarios are about it.
	folderName string
	// mode is the numbering mode the folder is expected to resolve to.
	mode library.NumberingMode
	// episodes are the resolved episodes, in the order they are expected back.
	episodes []episodeWant
}

// episodeWant is one resolved episode, without the fields season_test.go already
// asserts in full.
type episodeWant struct {
	// number is the season-relative number the index stores.
	number int
	// absolute is the number as written, kept only for an absolute season.
	absolute *int
	// path is the file expected to have won this slot. It is only checked when
	// set, because only the tie-breaking scenarios are about it.
	path string
}

// checkSeasons compares the resolved seasons of a series against a scenario's
// expectation, reporting every disagreement separately so that one wrong number
// does not hide the rest.
func checkSeasons(t *testing.T, got []naming.ParsedSeason, want []seasonWant) {
	t.Helper()

	if len(got) != len(want) {
		numbers := make([]int, 0, len(got))
		for _, season := range got {
			numbers = append(numbers, season.Number)
		}
		t.Fatalf("ParseSeries() returned %d seasons %v, want %d — a folder that yields episodes has "+
			"to be emitted and one that yields none must not be", len(got), numbers, len(want))
	}

	for i, wantSeason := range want {
		gotSeason := got[i]

		if gotSeason.Number != wantSeason.number {
			t.Errorf("Seasons[%d].Number = %d, want %d — the number comes from the folder, and the "+
				"order they come back in is what the anchor chain was resolved in",
				i, gotSeason.Number, wantSeason.number)
		}
		if wantSeason.folderName != "" && gotSeason.FolderName != wantSeason.folderName {
			t.Errorf("season %d FolderName = %q, want %q — the folder that keeps a contested season "+
				"number decides which files are indexed at all",
				wantSeason.number, gotSeason.FolderName, wantSeason.folderName)
		}
		if gotSeason.NumberingMode != wantSeason.mode {
			t.Errorf("season %d NumberingMode = %q, want %q — the mode is stored per season and "+
				"says how every number below it was read, so a wrong one renumbers the whole folder",
				wantSeason.number, gotSeason.NumberingMode, wantSeason.mode)
		}

		if len(gotSeason.Episodes) != len(wantSeason.episodes) {
			t.Errorf("season %d has %d episodes, want %d — every file that yielded a number is "+
				"indexed and every one that did not is reported",
				wantSeason.number, len(gotSeason.Episodes), len(wantSeason.episodes))

			continue
		}

		for j, wantEpisode := range wantSeason.episodes {
			gotEpisode := gotSeason.Episodes[j]

			if gotEpisode.SeasonNumber != wantSeason.number {
				t.Errorf("season %d Episodes[%d].SeasonNumber = %d, want %d — an episode read on "+
					"its own has to say which season it belongs to",
					wantSeason.number, j, gotEpisode.SeasonNumber, wantSeason.number)
			}
			if gotEpisode.EpisodeNumber != wantEpisode.number {
				t.Errorf("season %d Episodes[%d].EpisodeNumber = %d, want %d — it is always "+
					"season-relative, whichever way the folder itself was numbered",
					wantSeason.number, j, gotEpisode.EpisodeNumber, wantEpisode.number)
			}
			if !equalPtr(gotEpisode.AbsoluteNumber, wantEpisode.absolute) {
				t.Errorf("season %d Episodes[%d].AbsoluteNumber = %s, want %s — it is kept only for "+
					"an absolute season, and it is the only record left of the number the file "+
					"actually carried", wantSeason.number, j,
					showPtr(gotEpisode.AbsoluteNumber), showPtr(wantEpisode.absolute))
			}
			if wantEpisode.path != "" && gotEpisode.Path != wantEpisode.path {
				t.Errorf("season %d Episodes[%d].Path = %q, want %q — when two files claim one slot "+
					"the one whose name sorts first is indexed, and which one that is has to be "+
					"the same on every run", wantSeason.number, j, gotEpisode.Path, wantEpisode.path)
			}
		}
	}
}

// TestParseSeriesNumbering checks the rules that decide how one season folder's
// numbers are read. See the file header for the scenario list.
func TestParseSeriesNumbering(t *testing.T) {
	t.Parallel()

	t.Run("a season's mode is resolved from its own minimum and the previous season's highest", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			files []string
			want  []seasonWant
		}{
			{
				name: "a first season starting at one, which is the ordinary shape",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
				},
				want: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				}},
			},
			{
				// The reason the threshold is three rather than one: a household
				// library has holes in it, and a season whose first two episodes
				// were never ripped still starts its own count.
				name: "a first season whose first two episodes were never ripped",
				files: []string{
					"Season 01/03 - Der Fluss.mp4",
					"Season 01/04 - Das Dorf.mp4",
				},
				want: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 3}, {number: 4},
					},
				}},
			},
			{
				// One past the threshold with nothing to measure against: the
				// folder is indexed with its numbers as written and surfaced,
				// rather than guessed at in either direction.
				name: "a first season starting one past the threshold, with no previous season",
				files: []string{
					"Season 01/04 - Das Dorf.mp4",
					"Season 01/05 - Die Stadt.mp4",
				},
				want: []seasonWant{{
					number: 1,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 4}, {number: 5},
					},
				}},
			},
			{
				name: "a later season that restarts at one, which is not an anomaly",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 02/01 - Das Dorf.mp4",
					"Season 02/02 - Die Stadt.mp4",
				},
				want: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 3},
						},
					},
					{
						number: 2,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2},
						},
					},
				},
			},
			{
				name: "a season continuing the count from where the previous one stopped",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 02/04 - Das Dorf.mp4",
					"Season 02/05 - Die Stadt.mp4",
				},
				want: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 3},
						},
					},
					{
						number: 2,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 1, absolute: new(4)},
							{number: 2, absolute: new(5)},
						},
					},
				},
			},
			{
				// Both readings fit: season-relative starting at three, or
				// absolute continuing from two. The precedence is the
				// specification's order rather than whatever falls out of the
				// conditions, because the answer is persisted.
				name: "a two-episode first season followed by a season starting at the threshold",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 02/03 - Der Fluss.mp4",
					"Season 02/04 - Das Dorf.mp4",
				},
				want: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2},
						},
					},
					{
						number: 2,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 3}, {number: 4},
						},
					},
				},
			},
			{
				// The absolute rule needs the minimum to be strictly past the
				// previous maximum; equal to it is the episode number appearing
				// twice, which is not a continuing count.
				name: "a season starting exactly at the previous season's highest",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/05 - Die Nacht.mp4",
					"Season 02/05 - Das Dorf.mp4",
					"Season 02/06 - Die Stadt.mp4",
				},
				want: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 5},
						},
					},
					{
						number: 2,
						mode:   library.NumberingAmbiguous,
						episodes: []episodeWant{
							{number: 5}, {number: 6},
						},
					},
				},
			},
			{
				name: "a season starting below the previous season's highest but above the threshold",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/10 - Die Nacht.mp4",
					"Season 02/05 - Das Dorf.mp4",
					"Season 02/06 - Die Stadt.mp4",
				},
				want: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 10},
						},
					},
					{
						number: 2,
						mode:   library.NumberingAmbiguous,
						episodes: []episodeWant{
							{number: 5}, {number: 6},
						},
					},
				},
			},
			{
				// Every rule keys on the minimum rather than on run length or
				// completeness, so a season missing three episodes in the middle
				// detects exactly as one that is not.
				name: "gaps inside both seasons, which detection looks past",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/07 - Der Fluss.mp4",
					"Season 01/08 - Das Moor.mp4",
					"Season 02/09 - Das Dorf.mp4",
					"Season 02/12 - Die Stadt.mp4",
					"Season 02/15 - Der Berg.mp4",
				},
				want: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 7}, {number: 8},
						},
					},
					{
						number: 2,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 1, absolute: new(9)},
							{number: 4, absolute: new(12)},
							{number: 7, absolute: new(15)},
						},
					},
				},
			},
			{
				name:  "a single-file season starting at one",
				files: []string{"Season 01/01 - Der Wald.mp4"},
				want: []seasonWant{{
					number:   1,
					mode:     library.NumberingSeasonRelative,
					episodes: []episodeWant{{number: 1}},
				}},
			},
			{
				// Read as S01E03 this would be episode 3 of season 1. It is
				// episode 103 of a season nothing anchors, and the mode is what
				// discloses that the number may be wrong.
				name:  "a single file numbered a hundred and three",
				files: []string{"Season 01/103 - Der Wald.mp4"},
				want: []seasonWant{{
					number:   1,
					mode:     library.NumberingAmbiguous,
					episodes: []episodeWant{{number: 103}},
				}},
			},
			{
				name: "a hundred and three continuing an absolute count",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 02/103 - Das Dorf.mp4",
				},
				want: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2},
						},
					},
					{
						number:   2,
						mode:     library.NumberingAbsolute,
						episodes: []episodeWant{{number: 101, absolute: new(103)}},
					},
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedSeason.Number,
				// ParsedSeason.NumberingMode, ParsedEpisode.SeasonNumber,
				// ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber.
				t.Parallel()

				series, unmatched := naming.ParseSeries("Serie", tc.files, false, naming.Override{})
				checkSeriesInvariants(t, tc.files, series, unmatched)
				checkUnmatched(t, unmatched, nil)
				checkSeasons(t, series.Seasons, tc.want)
			})
		}
	})

	t.Run("the value carried between seasons is the highest number as written", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name          string
			files         []string
			wantSeasons   []seasonWant
			wantUnmatched []naming.Unmatched
		}{
			{
				// The single most natural way to get this wrong is to chain the
				// resolved numbers, which works perfectly until the second
				// absolute season in a row: season 3 would then be compared
				// against season 2's resolved 3 rather than its written 6, and
				// come out numbered from 4.
				name: "two absolute seasons in a row",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 02/04 - Das Dorf.mp4",
					"Season 02/05 - Die Stadt.mp4",
					"Season 02/06 - Der Berg.mp4",
					"Season 03/07 - Die Insel.mp4",
					"Season 03/08 - Der Hafen.mp4",
				},
				wantSeasons: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 3},
						},
					},
					{
						number: 2,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 1, absolute: new(4)},
							{number: 2, absolute: new(5)},
							{number: 3, absolute: new(6)},
						},
					},
					{
						number: 3,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 1, absolute: new(7)},
							{number: 2, absolute: new(8)},
						},
					},
				},
			},
			{
				// Specials are numbered independently of the run of episodes, so
				// letting a bonus disc set the anchor would make season 1
				// answerable to it. Here that would read season 1 as an absolute
				// continuation of the specials.
				name: "a season zero, which is indexed but never anchors the chain",
				files: []string{
					"Season 0/01 - Weihnachten.mp4",
					"Season 0/02 - Silvester.mp4",
					"Season 01/05 - Der Wald.mp4",
					"Season 01/06 - Die Nacht.mp4",
					"Season 01/07 - Der Fluss.mp4",
				},
				wantSeasons: []seasonWant{
					{
						number: 0,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2},
						},
					},
					{
						number: 1,
						mode:   library.NumberingAmbiguous,
						episodes: []episodeWant{
							{number: 5}, {number: 6}, {number: 7},
						},
					},
				},
			},
			{
				// The folder produced no number, so it produces no season and no
				// anchor: season 3 compares against season 1, which is the last
				// season that did produce one. Resetting the anchor instead
				// would leave season 3 ambiguous.
				name: "a season whose files all failed to yield a number",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 02/Hinter den Kulissen.mp4",
					"Season 02/Trailer.mp4",
					"Season 03/04 - Das Dorf.mp4",
					"Season 03/05 - Die Stadt.mp4",
				},
				wantSeasons: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 3},
						},
					},
					{
						number: 3,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 1, absolute: new(4)},
							{number: 2, absolute: new(5)},
						},
					},
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 02/Hinter den Kulissen.mp4", Reason: naming.ReasonNoEpisodeNumber},
					{Path: "Serie/Season 02/Trailer.mp4", Reason: naming.ReasonNoEpisodeNumber},
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedSeason.Number,
				// ParsedSeason.NumberingMode, ParsedEpisode.EpisodeNumber,
				// ParsedEpisode.AbsoluteNumber, Unmatched.Path,
				// Unmatched.Reason.
				t.Parallel()

				series, unmatched := naming.ParseSeries("Serie", tc.files, false, naming.Override{})
				checkSeriesInvariants(t, tc.files, series, unmatched)
				checkUnmatched(t, unmatched, tc.wantUnmatched)
				checkSeasons(t, series.Seasons, tc.wantSeasons)
			})
		}
	})

	t.Run("one series carrying all three modes at once", func(t *testing.T) {
		// Attributes checked: ParsedSeason.Number, ParsedSeason.NumberingMode,
		// ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber, for six
		// consecutive season folders of one series.
		t.Parallel()

		// Modes are resolved per season folder rather than per series, and this
		// is the shape that proves it: a specials folder, two season-relative
		// seasons that are not adjacent, two absolute seasons in a row, a gap,
		// and a season that overlaps its predecessor and is therefore ambiguous.
		files := []string{
			"Season 0/01 - Weihnachtsspecial.mp4",
			"Season 01/01 - Der Wald.mp4",
			"Season 01/02 - Die Nacht.mp4",
			"Season 01/03 - Der Fluss.mp4",
			"Season 02/04 - Das Dorf.mp4",
			"Season 02/05 - Die Stadt.mp4",
			"Season 02/06 - Der Berg.mp4",
			"Season 03/07 - Die Insel.mp4",
			"Season 03/08 - Der Hafen.mp4",
			"Season 04/01 - Neustart.mp4",
			"Season 04/02 - Rückkehr.mp4",
			"Season 04/10 - Das Ende.mp4",
			"Season 05/05 - Der Verdacht.mp4",
			"Season 05/06 - Das Urteil.mp4",
		}

		series, unmatched := naming.ParseSeries("Tatort (1970)", files, false, naming.Override{})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)

		checkSeasons(t, series.Seasons, []seasonWant{
			{
				number:   0,
				mode:     library.NumberingSeasonRelative,
				episodes: []episodeWant{{number: 1}},
			},
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 1}, {number: 2}, {number: 3},
				},
			},
			{
				number: 2,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 1, absolute: new(4)},
					{number: 2, absolute: new(5)},
					{number: 3, absolute: new(6)},
				},
			},
			{
				number: 3,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 1, absolute: new(7)},
					{number: 2, absolute: new(8)},
				},
			},
			{
				number: 4,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 1}, {number: 2}, {number: 10},
				},
			},
			{
				number: 5,
				mode:   library.NumberingAmbiguous,
				episodes: []episodeWant{
					{number: 5}, {number: 6},
				},
			},
		})
	})

	t.Run("the season-relative threshold is exactly MaxSeasonRelativeStart", func(t *testing.T) {
		t.Parallel()

		// Derived from the constant rather than from the number three, because
		// the threshold is exported so that a scan report can name it: a case
		// that hard-coded the number would keep passing after the constant moved
		// and the report started saying something else.
		tests := []struct {
			name   string
			lowest int
			want   library.NumberingMode
		}{
			{
				name:   "a first season whose lowest number is the threshold itself",
				lowest: naming.MaxSeasonRelativeStart,
				want:   library.NumberingSeasonRelative,
			},
			{
				name:   "a first season whose lowest number is one past the threshold",
				lowest: naming.MaxSeasonRelativeStart + 1,
				want:   library.NumberingAmbiguous,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedSeason.NumberingMode.
				t.Parallel()

				files := []string{
					fmt.Sprintf("Season 01/%02d - Der Wald.mp4", tc.lowest),
					fmt.Sprintf("Season 01/%02d - Die Nacht.mp4", tc.lowest+1),
				}

				series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
				checkSeriesInvariants(t, files, series, unmatched)
				checkUnmatched(t, unmatched, nil)

				if len(series.Seasons) != 1 {
					t.Fatalf("ParseSeries() returned %d seasons, want 1", len(series.Seasons))
				}
				if got := series.Seasons[0].NumberingMode; got != tc.want {
					t.Errorf("NumberingMode for a season starting at %d = %q, want %q — the "+
						"threshold is exported so that a scan report can say which number "+
						"classified a season, and it has to be the number that actually did",
						tc.lowest, got, tc.want)
				}
			})
		}
	})

	t.Run("two files resolving to one slot", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name          string
			files         []string
			wantSeasons   []seasonWant
			wantUnmatched []naming.Unmatched
		}{
			{
				// The index makes (season, episode number) unique, so deciding
				// this here rather than letting the insert collide keeps the
				// whole series in one answer instead of a half-written
				// transaction.
				name: "two files carrying the same number",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				// The winner is decided by the path, not by which spelling looks
				// tidier, so the padded name wins here purely because "0" sorts
				// before "1".
				name: "a padded and an unpadded spelling of one number",
				files: []string{
					"Season 01/1 - Der Wald.mp4",
					"Season 01/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/1 - Der Wald.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				name: "a collision inside an absolute season, where the surviving numbers are the transformed ones",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 02/04 - Das Dorf.mp4",
					"Season 02/04 - Die Stadt.mp4",
					"Season 02/05 - Der Berg.mp4",
				},
				wantSeasons: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 3},
						},
					},
					{
						number: 2,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 1, absolute: new(4), path: "Serie/Season 02/04 - Das Dorf.mp4"},
							{number: 2, absolute: new(5), path: "Serie/Season 02/05 - Der Berg.mp4"},
						},
					},
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 02/04 - Die Stadt.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				name: "the same path handed in twice",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01 - Der Wald.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedEpisode.Path of the file that won
				// the slot, ParsedEpisode.EpisodeNumber,
				// ParsedEpisode.AbsoluteNumber, Unmatched.Path,
				// Unmatched.Reason.
				t.Parallel()

				series, unmatched := naming.ParseSeries("Serie", tc.files, false, naming.Override{})
				checkSeriesInvariants(t, tc.files, series, unmatched)
				checkUnmatched(t, unmatched, tc.wantUnmatched)
				checkSeasons(t, series.Seasons, tc.wantSeasons)
			})
		}
	})

	t.Run("files that render the same claiming one episode slot", func(t *testing.T) {
		t.Parallel()

		// Three spellings of one episode name that draw identically, built once
		// from the named runes so that no editor can normalise them into
		// identical literals (#406): composedAnfaenge with the precomposed "ä",
		// decomposedAnfaenge with a plain "a" and a combining diaeresis, and
		// splicedAnfaenge with a combining grapheme joiner between the two
		// (#413). Both twins sort before the composed spelling — "a" is below the
		// lead byte of "ä" — so by bytes alone either one wins the slot.
		const (
			composedAnfaenge   = "Die Anf" + precomposedADiaeresis + "nge"
			decomposedAnfaenge = "Die Anfa" + combiningDiaeresis + "nge"
			splicedAnfaenge    = "Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge"
		)

		tests := []struct {
			name          string
			files         []string
			truncated     bool
			wantSeasons   []seasonWant
			wantUnmatched []naming.Unmatched
		}{
			{
				// The #419 case. A Mac writes the name decomposed over SMB, another
				// client writes it composed, and the two draw identically; the
				// decomposed one would take the slot on bytes alone. Neither is
				// trusted, and the season keeps only the episode nobody contests.
				name: "a decomposed twin sorting before the precomposed spelling",
				files: []string{
					"Season 01/01 - " + decomposedAnfaenge + ".mp4",
					"Season 01/01 - " + composedAnfaenge + ".mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A combining grapheme joiner between the "a" and its mark draws
				// nothing but blocks composition, and the spliced name still sorts
				// first (#413). The comparison drops it before composing, so this is
				// a lookalike exactly as the plain decomposed spelling is.
				name: "a twin carrying a combining grapheme joiner before the mark",
				files: []string{
					"Season 01/01 - " + splicedAnfaenge + ".mp4",
					"Season 01/01 - " + composedAnfaenge + ".mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - " + splicedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A tab sorts below a space and draws as one, so the tab-spelled
				// name would win the slot on bytes while looking exactly like the
				// file the household put there.
				name: "a twin with a tab where the plain name has a space",
				files: []string{
					"Season 01/01 - Der" + controlTab + "Wald.mp4",
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der" + controlTab + "Wald.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The same tab moved to where the title ends: it sorts below the
				// dot, the episode title is trimmed to the same "Der Wald", and
				// only rendering the stem apart from the extension sees the twin.
				name: "a twin with a tab before the extension",
				files: []string{
					"Season 01/01 - Der Wald" + controlTab + ".mp4",
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald" + controlTab + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The twin a household makes by accident: two spaces render as one,
				// and the doubled name sorts first because a space is below "W".
				name: "a twin with a doubled interior space",
				files: []string{
					"Season 01/01 - Der  Wald.mp4",
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der  Wald.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The direction the attack does not need but the rule has to
				// cover: a zero-width space sorts above "a", so here the plain
				// name is the byte-first winner and the lookalike only a loser.
				// Withholding keys on the winner having a lookalike, not on the
				// lookalike having won, so the slot is withheld all the same — a
				// rule that only distrusted an odd-looking winner would index the
				// plain file here and leave the household guessing which twin it
				// was.
				name: "a lookalike that sorts after the plain name",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01 - Der W" + formatZeroWidthSpace + "ald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - Der W" + formatZeroWidthSpace + "ald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The whole slot is withheld, not just the lookalike pair:
				// "Zweitkopie" is plainly different from both, but indexing it
				// would hand the slot to whichever file the pair's collision left
				// standing. "Zweitkopie" carries the pair's own reason, so that
				// reason must read true for it too: it may name no count of
				// claimants, which scanner's
				// TestLookalikeReasonsHoldForAnyClaimantCount pins (#475).
				name: "a lookalike pair beside a third, plainly different file",
				files: []string{
					"Season 01/01 - " + decomposedAnfaenge + ".mp4",
					"Season 01/01 - " + composedAnfaenge + ".mp4",
					"Season 01/01 - Zweitkopie.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - Zweitkopie.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Only the winner's lookalikes count. "Der Wald" sorts before both
				// spellings of "Die Anfänge" and looks like neither, so who owns
				// the slot is not in doubt and the pair is two ordinary losers. A
				// rule that withheld the slot for any collision among its
				// claimants would drop a real episode here.
				name: "a plain winner beside a lookalike pair that looks alike only to itself",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01 - " + decomposedAnfaenge + ".mp4",
					"Season 01/01 - " + composedAnfaenge + ".mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonDuplicateEpisode},
					{Path: "Serie/Season 01/01 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				// The app shows neither extension, and nor does a default Finder or
				// Explorer view, so the .mkv — winning on bytes because "k" sorts
				// below "p" — would take the slot under the very title the
				// household expects. Neither is trusted (#423).
				name: "the same name under two extensions is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mkv",
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald.mkv", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The #423 report: "m4v" sorts below "mp4", so the twin wins the
				// slot on bytes.
				name: "a .m4v twin beside the .mp4 is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Lügen.m4v",
					"Season 01/02 - Lügen.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02 - Lügen.m4v", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// An upper-case extension sorts below its lower-case spelling and
				// is case the app never shows. A case-insensitive volume cannot
				// hold both, but the share a scan reads need not be one.
				name: "a .MP4 twin beside the .mp4 is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Lügen.MP4",
					"Season 01/02 - Lügen.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02 - Lügen.MP4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A zero sorts below every other digit, so the more heavily padded
				// spelling sorts first — before even episode 1 — and would take
				// slot 2 although the app shows it as the same episode.
				name: "a twin padded to three digits is withheld",
				files: []string{
					"Season 01/002 - Lügen.mp4",
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Lügen.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/002 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Whitespace after the extension keeps stripExtension from reading
				// "mp4 " as one, so only the whole-file-name comparison sees this
				// twin. It sorts after the plain name, which is the winner here, and
				// the slot is withheld all the same.
				name: "a twin with a trailing space after the extension is withheld",
				files: []string{
					"Season 01/01 - Pilot.mp4",
					"Season 01/01 - Pilot.mp4 ",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Pilot.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - Pilot.mp4 ", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Case within the title is visible on screen, so it is not folded,
				// unlike the case of an extension the app never shows.
				name: "two names differing only in case stay an ordinary duplicate",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01 - der wald.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - der wald.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				// Padding is not visible: the app shows the number it resolved,
				// never the digits as written, so "1" and "01" are one episode on
				// screen and the padded spelling, sorting first, would win it on
				// bytes (#423).
				name: "a padded and an unpadded spelling of one name are withheld",
				files: []string{
					"Season 01/1 - Der Wald.mp4",
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/1 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The separator after the number never reaches the screen: the app
				// shows the resolved number and the title titleAfterNumber trimmed
				// it from, so both are titled "Der Wald" there and neither is trusted
				// (#429). The share draws them apart, and so does a view hiding the
				// extension ("1 - Der Wald" against "1- Der Wald"), which is why
				// only the title comparison catches this pair.
				name: "two names differing only in the separator are withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01- Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01- Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A dot ending the stem is trimmed off the title, and it sorts
				// below the "m" of the plain name's extension, so the twin would
				// take the slot under the title the household expects (#429).
				name: "a twin with a trailing dot ending the title is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Lügen..mp4",
					"Season 01/02 - Lügen.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02 - Lügen..mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A hyphen sorts below the dot that starts the extension, so the
				// trailing-hyphen spelling is the byte-first winner (#429).
				name: "a twin with a trailing hyphen ending the title is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Lügen-.mp4",
					"Season 01/02 - Lügen.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02 - Lügen-.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The same punctuation at the title's other edge: a hyphen sorts
				// below "L", and the trim takes it off just the same (#429).
				name: "a twin with a hyphen opening the title is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - -Lügen.mp4",
					"Season 01/02 - Lügen.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02 - -Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A dot for the separator: "01." is as common a spelling as
				// "01 -", and the app shows both as "Der Wald" (#429). Here the
				// hyphenated name sorts first, a space being below a dot.
				name: "a dot separator beside a hyphen separator is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01. Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01. Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// An en dash is one of titleSeparators, so it comes off the title
				// as the hyphen does; on a share the two dashes are hard to tell
				// apart at all (#429).
				name: "an en dash separator beside a hyphen separator is withheld",
				files: []string{
					"Season 01/01 " + enDash + " Der Wald.mp4",
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 " + enDash + " Der Wald.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Two titleless files: the dangling separator is trimmed to
				// nothing, so the app shows both as episode 1 with no title and
				// cannot tell which was placed (#429).
				name: "two titleless names differing only in a dangling separator are withheld",
				files: []string{
					"Season 01/01 - .mp4",
					"Season 01/01.mp4",
					"Season 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - .mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Only the edges are trimmed: a hyphen inside the title is drawn
				// in the app, so "Der-Wald" and "Der Wald" are two titles a
				// household can tell apart, and the spaced one keeps the slot.
				name: "punctuation inside the title stays an ordinary duplicate",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01 - Der-Wald.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der-Wald.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				// The case #439 was reported for. The doubled space after the
				// number sorts below " - ", so the spelling with a Cyrillic
				// small ie is the byte-first claimant and would win the slot outright;
				// a title that differs from the winner's only by letters of
				// another script is one the app cannot tell apart, so neither
				// file is placed.
				name: "a cross-script twin sorting below the separator is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Lügen.mp4",
					"Season 01/02  Lüg" + cyrillicSmallIe + "n.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02  Lüg" + cyrillicSmallIe + "n.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Every letter of the second title is Cyrillic, yet the two
				// draw alike, so the only slot is withheld and the series comes
				// back with no seasons (#439).
				name: "an all-Cyrillic lookalike title is withheld",
				files: []string{
					"Season 01/01 - Cap.mp4",
					"Season 01/01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + ".mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Cap.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A diaeresis is a difference within one script that a household
				// can see, so the script check leaves it alone and the plain
				// spelling keeps the slot on bytes (#439).
				name: "a same-script letter difference stays an ordinary duplicate",
				files: []string{
					"Season 01/02 - Lugen.mp4",
					"Season 01/02 - Lügen.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 2, path: "Serie/Season 01/02 - Lugen.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02 - Lügen.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				// The comparison is positional: a Cyrillic small a in a title one
				// letter longer is not a twin. The title mixing two scripts is the
				// loser's, and only the winner's is asked, so the Latin spelling
				// keeps the slot on bytes (#439).
				name: "a cross-script title of another length stays an ordinary duplicate",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/01 - Der W" + cyrillicSmallA + "lde.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - Der W" + cyrillicSmallA + "lde.mp4", Reason: naming.ReasonDuplicateEpisode},
				},
			},
			{
				// A Cyrillic small ie with a combining acute has no precomposed
				// form, so the twin is one rune longer than "Café" and the
				// positional comparison cannot pair them. Its title spells its
				// letters in two scripts, though, and it is the byte-first
				// claimant, so the slot is withheld all the same (#439).
				name: "a mixed-script winner one rune longer is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Café.mp4",
					"Season 01/02  Caf" + cyrillicSmallIe + combiningAcuteAccent + ".mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02  Caf" + cyrillicSmallIe + combiningAcuteAccent + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Café.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// A Cyrillic dotted i for the "i" and a Latin capital "I" for the
				// first "l": the second swap is within Latin, so position by
				// position the two titles are not twins, but the winner's title
				// mixes scripts and the slot is withheld (#439).
				name: "a mixed-script winner with a same-script swap is withheld",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Little.mp4",
					"Season 01/02  L" + cyrillicSmallDottedI + "ttIe.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/02  L" + cyrillicSmallDottedI + "ttIe.mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/02 - Little.mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Slots are keyed on the resolved number, and withholding one
				// changes nothing about how the season was read: season 2 still
				// starts at 4 above season 1's 3, so it is still absolute, and its
				// other two episodes are numbered from that.
				name: "an absolute season with one withheld slot",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 02/04 - " + decomposedAnfaenge + ".mp4",
					"Season 02/04 - " + composedAnfaenge + ".mp4",
					"Season 02/05 - Die Stadt.mp4",
					"Season 02/06 - Der Berg.mp4",
				},
				wantSeasons: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 3},
						},
					},
					{
						number: 2,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 2, absolute: new(5), path: "Serie/Season 02/05 - Die Stadt.mp4"},
							{number: 3, absolute: new(6), path: "Serie/Season 02/06 - Der Berg.mp4"},
						},
					},
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 02/04 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 02/04 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Season 1's only slot is withheld, so it yields no season at all —
				// but its files were written with a 4, and that is what season 2
				// continues. Had the anchor been taken only from a season that
				// came back, season 2 would have nothing to continue from and be
				// ambiguous with 5 and 6 as written; withholding one season must
				// never renumber the next (#419).
				name: "a season whose every slot is withheld still anchors the season after it",
				files: []string{
					"Season 01/04 - " + decomposedAnfaenge + ".mp4",
					"Season 01/04 - " + composedAnfaenge + ".mp4",
					"Season 02/05 - Die Stadt.mp4",
					"Season 02/06 - Der Berg.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 2,
					mode:   library.NumberingAbsolute,
					episodes: []episodeWant{
						{number: 1, absolute: new(5)},
						{number: 2, absolute: new(6)},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/04 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/04 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// The same series on a call whose file list is incomplete: no
				// season anchors another, withheld or not, so season 2 comes back
				// ambiguous with its numbers as written.
				name: "a season whose every slot is withheld anchors nothing on a truncated call",
				files: []string{
					"Season 01/04 - " + decomposedAnfaenge + ".mp4",
					"Season 01/04 - " + composedAnfaenge + ".mp4",
					"Season 02/05 - Die Stadt.mp4",
					"Season 02/06 - Der Berg.mp4",
				},
				truncated: true,
				wantSeasons: []seasonWant{{
					number: 2,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 5},
						{number: 6},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/04 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/04 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Season zero never anchors, so a fully withheld specials folder
				// written with a 4 must not make season 1's 5 and 6 absolute:
				// season 1 has no anchor and is ambiguous, exactly as it would be
				// with the specials indexed.
				name: "a fully withheld season zero does not anchor season 1",
				files: []string{
					"Season 00/04 - " + decomposedAnfaenge + ".mp4",
					"Season 00/04 - " + composedAnfaenge + ".mp4",
					"Season 01/05 - Der Wald.mp4",
					"Season 01/06 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 5},
						{number: 6},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 00/04 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 00/04 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
			{
				// Nothing is placed at all, and the series comes back with no
				// seasons — but every path is still in the report, which
				// checkSeriesInvariants holds to.
				name: "the only season fully withheld",
				files: []string{
					"Season 01/01 - " + decomposedAnfaenge + ".mp4",
					"Season 01/01 - " + composedAnfaenge + ".mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/01 - " + decomposedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
					{Path: "Serie/Season 01/01 - " + composedAnfaenge + ".mp4", Reason: naming.ReasonConfusableEpisode},
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedSeason.Number,
				// ParsedSeason.NumberingMode, ParsedEpisode.Path,
				// ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber,
				// Unmatched.Path, Unmatched.Reason, and that every path comes
				// back exactly once.
				t.Parallel()

				series, unmatched := naming.ParseSeries("Serie", tc.files, tc.truncated, naming.Override{})
				checkSeriesInvariants(t, tc.files, series, unmatched)
				checkUnmatched(t, unmatched, tc.wantUnmatched)
				checkSeasons(t, series.Seasons, tc.wantSeasons)
			})
		}
	})

	t.Run("two folders claiming one season number", func(t *testing.T) {
		t.Parallel()

		// Titles in scripts other than Latin, named rune by rune so an editor
		// cannot normalise or transliterate the very letters a case is about.
		const (
			// cyrillicWoina is "Война" ("War"), spelled wholly in Cyrillic:
			// U+0412 CAPITAL VE, U+043E SMALL O, U+0439 SMALL SHORT I, U+043D
			// SMALL EN and cyrillicSmallA. A title in one script under a Latin
			// season word, which a whole-name script check would misread as
			// mixed (#502).
			cyrillicWoina = string(rune(0x0412)) + string(rune(0x043E)) + string(rune(0x0439)) +
				string(rune(0x043D)) + cyrillicSmallA
			// japaneseTitle is U+732B (Han, "cat"), U+306E (Hiragana "no") and
			// U+30CD (Katakana "ne") followed by a Latin " TV": the scripts
			// Japanese is ordinarily written in, together, which UTS #39's
			// Highly Restrictive level allows in one title (#502).
			japaneseTitle = string(rune(0x732B)) + string(rune(0x306E)) + string(rune(0x30CD)) + " TV"
		)

		tests := []struct {
			name          string
			files         []string
			truncated     bool
			wantSeasons   []seasonWant
			wantTitle     *string
			wantUnmatched []naming.Unmatched
		}{
			{
				// A series numbers each season once, so a bilingual library that
				// grew both spellings of one season is a condition to surface
				// rather than one to resolve silently.
				name: "an English and a German spelling of one season number",
				files: []string{
					"Season 1/01 - Der Wald.mp4",
					"Staffel 01/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 1",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 1/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// Two spellings of the same word, to show the tie is broken by
				// sort order rather than by which language the folder is in.
				name: "two German spellings of one season number",
				files: []string{
					"Staffel 1/01 - Der Wald.mp4",
					"Staffel 01/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Staffel 01",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Staffel 01/01 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 1/01 - Der Wald.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// The losing folder's files are reported even where they would
				// have fitted, because indexing them would attribute two
				// directories to one season and leave nothing saying so.
				name: "the losing folder holding an episode the winner does not",
				files: []string{
					"Season 1/01 - Der Wald.mp4",
					"Staffel 01/02 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 1",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 1/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01/02 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// The folder carrying no title of its own wins, whichever way
				// the two names sort: a "Season 1 extras" beside a "Season 1" is
				// season 1 as far as the grammar is concerned, and letting it
				// take the number would leave the real season reported.
				name: "a titled folder that sorts first, beside the plain form of the season",
				files: []string{
					"Season 01 - Die Anfänge/01 - Der Wald.mp4",
					"Staffel 01/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Staffel 01",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Staffel 01/01 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Die Anfänge/01 - Der Wald.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// The other half of the case above, and the reason it is a
				// separate one: there, the titled folder claimed the number
				// first and was beaten by the plain one; here the plain folder
				// claims it first and has to hold it against a titled challenger
				// arriving second. Both directions run through the same
				// comparison, and a rule that only asked "does the challenger
				// have a title" rather than comparing the two would pass the
				// case above and hand the number to "Staffel 01–Bonus" here.
				// The en dash is what puts the titled folder second: it sorts
				// after the "/" that ends the plain folder's own path segment,
				// where a space or a dash — the separators the case above uses —
				// sorts before it.
				name: "the plain form of the season claiming the number first",
				files: []string{
					"Staffel 01/01 - Die Nacht.mp4",
					"Staffel 01–Bonus/01 - Der Wald.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Staffel 01",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Staffel 01/01 - Die Nacht.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01–Bonus/01 - Der Wald.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// A folder whose title is nothing but a kept zero-width joiner
				// is a plain form too: the scrub keeps the joiner, but it
				// renders as nothing, and parseSeasonFolder measures a title by
				// what renders (#382). So this is two plain forms, not a titled
				// challenger beside a plain one, and the tie falls to the
				// earlier name — "Season 01 - " sorts before "Staffel 01" —
				// where a title-by-byte-count reading would have handed the
				// number to "Staffel 01" as the only untitled folder.
				name: "a folder titled in nothing but a zero-width joiner, beside the plain form of the season",
				files: []string{
					"Season 01 - " + zeroWidthJoiner + "/01 - Der Wald.mp4",
					"Staffel 01/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01 - " + zeroWidthJoiner,
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01 - " + zeroWidthJoiner + "/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// With no plain form to prefer, the earlier name wins and the
				// season keeps that folder's title.
				name: "two titled folders, where the tie falls back to the earlier name",
				files: []string{
					"Season 01 - Die Anfänge/01 - Der Wald.mp4",
					"Staffel 01 - Der Anfang/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01 - Die Anfänge",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01 - Die Anfänge/01 - Der Wald.mp4"},
					},
				}},
				wantTitle: new("Die Anfänge"),
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01 - Der Anfang/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// Which folder owns the number is settled before any file is
				// placed, so the winner keeps it even when nothing below it
				// yields an episode. Demoting it afterwards would mean
				// re-reporting files already indexed.
				name: "the winning folder holding nothing that yields a number",
				files: []string{
					"Season 01/Trailer.mp4",
					"Staffel 01/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01/Trailer.mp4", Reason: naming.ReasonNoEpisodeNumber},
					{Path: "Serie/Staffel 01/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// The case #399 was filed for. A carriage return sorts below a
				// space, so the byte tie-break hands the number to "Season\r01"
				// — a name that draws exactly like "Season 01" and that anyone
				// with write access to the share can create to win it. Neither
				// folder is trusted: every file under both is reported and no
				// season is written for the number.
				name: "a folder spelled with a carriage return where the plain one has a space",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season" + controlCarriageReturn + "01/01 - Der Wald.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season" + controlCarriageReturn + "01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/02 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// The twin a household can make by accident as easily as on
				// purpose, and portable to every filesystem the scanner runs on:
				// parseSeasonFolder trims the leading space, a file manager
				// barely shows it, and it sorts before the plain name.
				name: "a twin folder with a leading space",
				files: []string{
					" Season 01/01 - Der Wald.mp4",
					"Season 01/01 - Der Wald.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/ Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// Interior whitespace rather than an edge or a control
				// character: two spaces collapse to one on screen, and the
				// doubled name sorts first because a space sorts below "0".
				name: "a German folder with a doubled interior space",
				files: []string{
					"Staffel  01/01 - Der Wald.mp4",
					"Staffel 01/01 - Der Wald.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel  01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Staffel 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// The lookalike rule is not only about plain forms. With no
				// untitled folder, beatsClaim falls straight to the byte
				// comparison between two titled names, and a directional
				// override inside the title draws nothing — so the winner has
				// a lookalike exactly as an untitled one would, and the number
				// is withheld rather than handed to the earlier bytes.
				name: "two titled folders differing only by a directional override",
				files: []string{
					"Season 01 - Die Anfänge/01 - Der Wald.mp4",
					"Season 01 - Die " + bidiOverride + "Anfänge/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Die Anfänge/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01 - Die " + bidiOverride + "Anfänge/01 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// The #406 case, and one nobody has to contrive: a Mac writes
				// the title decomposed over SMB, another client writes it
				// composed, and the two draw identically. The decomposed one
				// sorts first ("a" is below the lead byte of "ä") and so would
				// win the byte tie-break; instead the number is withheld.
				name: "two titled folders differing only in canonical composition",
				files: []string{
					"Season 01 - Die Anf" + precomposedADiaeresis + "nge/01 - Der Wald.mp4",
					"Season 01 - Die Anfa" + combiningDiaeresis + "nge/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Die Anfa" + combiningDiaeresis + "nge/01 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01 - Die Anf" + precomposedADiaeresis + "nge/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// The #413 case: a combining grapheme joiner spliced between
				// the "a" and its diaeresis draws nothing and is not category
				// Cf, so the title rules keep it — and it blocks composition, so
				// without being dropped first the pair would stay decomposed
				// and the spliced folder, which sorts first, would win.
				name: "two titled folders differing by a combining grapheme joiner before the mark",
				files: []string{
					"Season 01 - Die Anf" + precomposedADiaeresis + "nge/01 - Der Wald.mp4",
					"Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Die Anfa" + combiningGraphemeJoiner + combiningDiaeresis + "nge/01 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01 - Die Anf" + precomposedADiaeresis + "nge/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// The other side of #413: the lookalike rule drops a variation
				// selector only when comparing folder names. In the title it
				// is content choosing the emoji presentation of the heart, so
				// the season that wins keeps it exactly as written.
				name: "a winning folder whose title carries a variation selector-16",
				files: []string{
					"Season 01 - Herz " + heavyBlackHeart + variationSelector16 + "/01 - Der Wald.mp4",
					"Staffel 01 - Der Anfang/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01 - Herz " + heavyBlackHeart + variationSelector16,
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01 - Herz " + heavyBlackHeart + variationSelector16 + "/01 - Der Wald.mp4"},
					},
				}},
				wantTitle: new("Herz " + heavyBlackHeart + variationSelector16),
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01 - Der Anfang/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// The #502 case. A Cyrillic "а" is not canonically equivalent to
				// the Latin "a", so the two names do not render alike — but the
				// titles differ only by a letter of another script, the same
				// twin #439 withholds an episode slot for. Two season folders
				// claiming one number can never both be indexed either, so the
				// byte-first spelling is not trusted to own it: the number is
				// withheld and every file under both is reported.
				name: "two titled folders differing only by a Cyrillic homoglyph withhold the number",
				files: []string{
					"Season 01 - Der Wald/01 - Der Wald.mp4",
					"Season 01 - Der W" + cyrillicSmallA + "ld/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Der Wald/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01 - Der W" + cyrillicSmallA + "ld/01 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// Titles, not whole names, are compared (#502): "Season 01 - Cap"
				// and "Staffel 01 - Сар" differ in their season word too, so no
				// whole-name comparison lines them up, yet the app shows the
				// season under a title that reads the same either way.
				name: "a Latin title in a Season folder beside its Cyrillic twin in a Staffel folder",
				files: []string{
					"Season 01 - Cap/01 - Der Wald.mp4",
					"Staffel 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Cap/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Staffel 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/01 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// The guard on the title-only comparison: the season word is
				// always Latin, so a whole-name mixed-script check would withhold
				// every Cyrillic-titled season. A lone claimant has no rival to
				// be confused with and is indexed as written.
				name: "a lone folder with a Cyrillic title",
				files: []string{
					"Season 01 - " + cyrillicWoina + "/01 - Der Wald.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01 - " + cyrillicWoina,
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01 - " + cyrillicWoina + "/01 - Der Wald.mp4"},
					},
				}},
				wantTitle: new(cyrillicWoina),
			},
			{
				// The winner's own title mixes Latin and Cyrillic letters, and
				// it is a different length from its rival's, so no position-by-
				// position pairing catches it; textsafe.MixedScripts does (#502). "Season"
				// sorts before "Staffel", so the mixed title is beatsClaim's
				// winner.
				name: "a winner whose title mixes Latin and Cyrillic letters beside another titled folder",
				files: []string{
					"Season 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Der Wald.mp4",
					"Staffel 01 - Andere/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Staffel 01 - Andere/01 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// An untitled winner has no title to compare, so the script
				// checks never run: beatsClaim already prefers the plain form
				// over any titled folder, and who owns the number is not in
				// doubt.
				name: "an untitled folder beside one titled in Cyrillic",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// Japanese writes Han, Hiragana and Katakana side by side with a
				// Latin acronym, one of UTS #39's Highly Restrictive
				// combinations, so the winner's title is not mixed; and the
				// rival's title is another title altogether, not a twin. The
				// pair stays an ordinary duplicate.
				name: "a winner titled in Japanese beside a different Latin title",
				files: []string{
					"Season 01 - " + japaneseTitle + "/01 - Der Wald.mp4",
					"Staffel 01 - Andere/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01 - " + japaneseTitle,
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01 - " + japaneseTitle + "/01 - Der Wald.mp4"},
					},
				}},
				wantTitle: new(japaneseTitle),
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01 - Andere/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// The attacker's direction of the Cap/Сар pair: here the Cyrillic
				// spelling sits in the "Season" folder, so it is the one that
				// wins beatsClaim on bytes. Its rival's title is still its
				// script twin, so the number is withheld rather than handed to
				// the spelling that won the byte comparison.
				name: "a Cyrillic twin that wins on bytes beside its Latin spelling",
				files: []string{
					"Season 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/01 - Der Wald.mp4",
					"Staffel 01 - Cap/01 - Die Nacht.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Staffel 01 - Cap/01 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// Only the winner's title is asked whether it mixes scripts: a
				// loser whose own title mixes Latin and Cyrillic changes nothing
				// about who owns the number, so it stays an ordinary duplicate
				// and the plain winner is indexed.
				name: "a single-script winner beside a loser whose title mixes Latin and Cyrillic",
				files: []string{
					"Season 01 - Andere/01 - Der Wald.mp4",
					"Staffel 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01 - Andere",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01 - Andere/01 - Der Wald.mp4"},
					},
				}},
				wantTitle: new("Andere"),
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01 - Der W" + cyrillicSmallA + "ld und Nacht/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// Only twins of the winner's title count: two losers that are
				// script twins of each other but not of the winner leave its
				// claim undisputed, the same rule as a lookalike pair that lost
				// to a plain folder. Both stay ordinary duplicates.
				name: "two losers that are script twins of each other but not of the winner",
				files: []string{
					"Season 01 - Andere/01 - Der Wald.mp4",
					"Staffel 01 - Cap/01 - Die Nacht.mp4",
					"Staffel 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/02 - Der Fluss.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01 - Andere",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01 - Andere/01 - Der Wald.mp4"},
					},
				}},
				wantTitle: new("Andere"),
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Staffel 01 - Cap/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
					{Path: "Serie/Staffel 01 - " + cyrillicCapitalEs + cyrillicSmallA + cyrillicSmallEr + "/02 - Der Fluss.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// The whole number is withheld, not just the lookalike pair:
				// "Staffel 01" is plainly different from both, but it is still
				// a claimant to a number nobody can say who owns, and indexing
				// it would hand the season to whichever folder the pair's
				// collision happened to leave standing. The file below
				// "Staffel 01" carries the pair's own reason, so that reason must read true
				// for it too: it may name no count of claimants, which scanner's
				// TestLookalikeReasonsHoldForAnyClaimantCount pins (#475).
				name: "a lookalike pair beside a third, plainly different folder",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					" Season 01/02 - Die Nacht.mp4",
					"Staffel 01/03 - Der Fluss.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/ Season 01/02 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Staffel 01/03 - Der Fluss.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// Only the winner's lookalikes count. The two titled folders
				// render the same as each other, but the plain folder beats
				// both on the plain-form rule before any byte is compared, so
				// who owns the number is not in doubt and the pair is an
				// ordinary duplicate. A rule that withheld the number for any
				// collision among its claimants would drop a real season here.
				name: "a plain winner beside two titled folders that look alike only to each other",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01 - Extras/01 - Making-of.mp4",
					"Season 01 - Ex" + formatZeroWidthSpace + "tras/01 - Interview.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/Season 01 - Extras/01 - Making-of.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
					{Path: "Serie/Season 01 - Ex" + formatZeroWidthSpace + "tras/01 - Interview.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// Case is visible, so it is not a lookalike: textsafe.RenderedName folds
				// nothing, and two names a household can tell apart on screen
				// stay an ordinary duplicate with the byte tie-break deciding.
				name: "two folders differing only in case",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"season 01/01 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number:     1,
					folderName: "Season 01",
					mode:       library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/season 01/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
				},
			},
			{
				// Every file under a withheld number is reported for the
				// collision, including one that would otherwise have been
				// reported for having no number: the collision is what the
				// household has to fix first, and one reason per file is all
				// the report carries.
				name: "a file with no leading number under a withheld season number",
				files: []string{
					" Season 01/01 - Der Wald.mp4",
					"Season 01/Trailer.mp4",
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/ Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/Trailer.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// Withholding season 1 must not renumber season 2 as well. Had
				// season 1 been indexed its highest number would be 4, and
				// season 2 starting at 5 would resolve absolute as episodes 1
				// and 2; that is the answer here too. The lookalike that sorts
				// first and so won the tie holds only episode 1, so an anchor
				// read off the winner alone would number season 2 from 4 to 5,
				// and one skipped with the withheld season would leave season 2
				// with no anchor and so ambiguous.
				name: "a withheld season still anchors the season after it",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 01/04 - Das Dorf.mp4",
					" Season 01/01 - Der Wald.mp4",
					"Season 02/05 - Die Stadt.mp4",
					"Season 02/06 - Der Berg.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 2,
					mode:   library.NumberingAbsolute,
					episodes: []episodeWant{
						{number: 1, absolute: new(5)},
						{number: 2, absolute: new(6)},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/ Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/02 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/03 - Der Fluss.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/04 - Das Dorf.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// The same series on a call whose file list is incomplete. A
				// withheld season anchors exactly as a resolved one would, and
				// on a truncated call a resolved one anchors nothing, so season
				// 2 has no anchor and comes back ambiguous with its numbers as
				// written.
				name: "a withheld season on a truncated call anchors nothing",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 01/04 - Das Dorf.mp4",
					" Season 01/01 - Der Wald.mp4",
					"Season 02/05 - Die Stadt.mp4",
					"Season 02/06 - Der Berg.mp4",
				},
				truncated: true,
				wantSeasons: []seasonWant{{
					number: 2,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 5},
						{number: 6},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/ Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/01 - Der Wald.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/02 - Die Nacht.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/03 - Der Fluss.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 01/04 - Das Dorf.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// Season zero never anchors, withheld or not: specials are
				// numbered on their own, so a lookalike pair of specials
				// folders must not decide how season 1 reads. Season 1 starts
				// at 5 with no anchor and so is ambiguous, exactly as it would
				// be with the specials indexed.
				name: "a withheld season zero does not anchor season 1",
				files: []string{
					"Season 00/01 - Rückblick.mp4",
					"Season 00/02 - Vorschau.mp4",
					"Season 00/03 - Interview.mp4",
					"Season 00/04 - Making-of.mp4",
					" Season 00/01 - Rückblick.mp4",
					"Season 01/05 - Der Wald.mp4",
					"Season 01/06 - Die Nacht.mp4",
				},
				wantSeasons: []seasonWant{{
					number: 1,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 5},
						{number: 6},
					},
				}},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/ Season 00/01 - Rückblick.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 00/01 - Rückblick.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 00/02 - Vorschau.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 00/03 - Interview.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 00/04 - Making-of.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
			{
				// A season whose files yield no number at all leaves the anchor
				// where the season before it put it — resolve's own doc says so
				// for an indexed one, and an indexed season 2 holding only
				// trailers produces no group and moves nothing. Withholding it
				// has to leave the anchor in the same place, or season 3 below
				// loses season 1's highest and turns ambiguous instead of
				// continuing it as absolute.
				name: "a withheld season that yielded no number leaves the anchor where it was",
				files: []string{
					"Season 01/01 - Der Wald.mp4",
					"Season 01/02 - Die Nacht.mp4",
					"Season 01/03 - Der Fluss.mp4",
					"Season 01/04 - Das Dorf.mp4",
					"Season 02/Trailer.mp4",
					" Season 02/Trailer.mp4",
					"Season 03/05 - Die Stadt.mp4",
					"Season 03/06 - Der Berg.mp4",
				},
				wantSeasons: []seasonWant{
					{
						number: 1,
						mode:   library.NumberingSeasonRelative,
						episodes: []episodeWant{
							{number: 1}, {number: 2}, {number: 3}, {number: 4},
						},
					},
					{
						number: 3,
						mode:   library.NumberingAbsolute,
						episodes: []episodeWant{
							{number: 1, absolute: new(5)},
							{number: 2, absolute: new(6)},
						},
					},
				},
				wantUnmatched: []naming.Unmatched{
					{Path: "Serie/ Season 02/Trailer.mp4", Reason: naming.ReasonConfusableSeasonFolder},
					{Path: "Serie/Season 02/Trailer.mp4", Reason: naming.ReasonConfusableSeasonFolder},
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedSeason.FolderName,
				// ParsedSeason.Number, ParsedSeason.NumberingMode,
				// ParsedSeason.Title, ParsedEpisode.Path,
				// ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber,
				// Unmatched.Path, Unmatched.Reason.
				t.Parallel()

				series, unmatched := naming.ParseSeries("Serie", tc.files, tc.truncated, naming.Override{})
				checkSeriesInvariants(t, tc.files, series, unmatched)
				checkUnmatched(t, unmatched, tc.wantUnmatched)
				checkSeasons(t, series.Seasons, tc.wantSeasons)

				if len(series.Seasons) == 1 && !equalPtr(series.Seasons[0].Title, tc.wantTitle) {
					t.Errorf("ParsedSeason.Title = %s, want %s — the season takes its title from the "+
						"folder that won the number, not from the one that lost it",
						showPtr(series.Seasons[0].Title), showPtr(tc.wantTitle))
				}
			})
		}
	})
}

// TestParseSeriesDeterminism checks that the answer is a function of the paths
// and not of the order they arrived in. The scanner's walk order is whatever the
// filesystem gave it, and a library that indexed differently on a rescan would
// renumber itself for no reason anybody could see.
func TestParseSeriesDeterminism(t *testing.T) {
	t.Parallel()

	// Every ordering here is observable: sorted by path the seasons would come
	// out 1, 10, 2 and season 1's episodes 1, 10, 2, while the duplicate is
	// discovered last and would be reported last if the report were not sorted.
	// The season 3 pair look alike, and the one handed in first is the one that
	// loses the byte tie-break, so the permutations below hand them over in
	// both orders: whichever claimant arrives first, both are reported and
	// season 3 is withheld (#399). The season 2 pair is the same one level down:
	// two spellings of one episode name, the composed one handed in first though
	// the decomposed one wins the byte tie-break, so whichever arrives first
	// slot 2 is withheld and slot 1 beside it is not (#419).
	files := []string{
		"Season 1/10 - Zehn.mp4",
		"Season 2/2 - Anf" + precomposedADiaeresis + "nge.mp4",
		"Season 1/2 - Zwei.mp4",
		"Season 3/1 - Eins.mp4",
		"Season 1/1 - Eins.mp4",
		"Season 1/01 - Eins doppelt.mp4",
		"Season 2/1 - Eins.mp4",
		" Season 3/1 - Kopie.mp4",
		"Season 10/1 - Eins.mp4",
		"Season 2/2 - Anfa" + combiningDiaeresis + "nge.mp4",
		"Zzz Trailer.mp4",
		"Extras/Aaa Featurette.mp4",
	}

	wantSeasons := []seasonWant{
		{
			number: 1,
			mode:   library.NumberingSeasonRelative,
			episodes: []episodeWant{
				{number: 1, path: "Serie/Season 1/01 - Eins doppelt.mp4"},
				{number: 2, path: "Serie/Season 1/2 - Zwei.mp4"},
				{number: 10, path: "Serie/Season 1/10 - Zehn.mp4"},
			},
		},
		{
			number:   2,
			mode:     library.NumberingSeasonRelative,
			episodes: []episodeWant{{number: 1, path: "Serie/Season 2/1 - Eins.mp4"}},
		},
		{
			number:   10,
			mode:     library.NumberingSeasonRelative,
			episodes: []episodeWant{{number: 1, path: "Serie/Season 10/1 - Eins.mp4"}},
		},
	}

	wantUnmatched := []naming.Unmatched{
		{Path: "Serie/ Season 3/1 - Kopie.mp4", Reason: naming.ReasonConfusableSeasonFolder},
		{Path: "Serie/Extras/Aaa Featurette.mp4", Reason: naming.ReasonNoSeasonFolder},
		{Path: "Serie/Season 1/1 - Eins.mp4", Reason: naming.ReasonDuplicateEpisode},
		{Path: "Serie/Season 2/2 - Anfa" + combiningDiaeresis + "nge.mp4", Reason: naming.ReasonConfusableEpisode},
		{Path: "Serie/Season 2/2 - Anf" + precomposedADiaeresis + "nge.mp4", Reason: naming.ReasonConfusableEpisode},
		{Path: "Serie/Season 3/1 - Eins.mp4", Reason: naming.ReasonConfusableSeasonFolder},
		{Path: "Serie/Zzz Trailer.mp4", Reason: naming.ReasonNoSeasonFolder},
	}

	t.Run("seasons, episodes and report entries come back in the documented order", func(t *testing.T) {
		// Attributes checked: the order of ParsedSeries.Seasons by Number, of
		// ParsedSeason.Episodes by EpisodeNumber, and of the report by Path,
		// plus ParsedEpisode.Path for each slot.
		t.Parallel()

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
		checkSeriesInvariants(t, files, series, unmatched)
		checkSeasons(t, series.Seasons, wantSeasons)
		checkUnmatched(t, unmatched, wantUnmatched)
	})

	t.Run("a permuted input produces the identical tree", func(t *testing.T) {
		// Attributes checked: every field of ParsedSeries, ParsedSeason and
		// ParsedEpisode, and every Unmatched, against the answer for the same
		// paths in a different order.
		t.Parallel()

		baseline, baselineUnmatched := naming.ParseSeries("Serie", files, false, naming.Override{})

		// Rotations and a reversal rather than a random shuffle: a seed would
		// have to be pinned to keep a failure reproducible, and these already
		// move every path to a different position.
		permutations := [][]string{slices.Clone(files)}
		slices.Reverse(permutations[0])
		for offset := 1; offset < len(files); offset++ {
			permutations = append(permutations, append(slices.Clone(files[offset:]), files[:offset]...))
		}

		for i, permuted := range permutations {
			t.Run(fmt.Sprintf("permutation %d, beginning with %q", i, permuted[0]), func(t *testing.T) {
				t.Parallel()

				handedIn := slices.Clone(permuted)

				series, unmatched := naming.ParseSeries("Serie", permuted, false, naming.Override{})
				checkSeriesInvariants(t, permuted, series, unmatched)
				checkParsedSeries(t, series, baseline)
				checkUnmatched(t, unmatched, baselineUnmatched)

				if !slices.Equal(permuted, handedIn) {
					t.Errorf("ParseSeries() reordered the slice it was handed to %v, want it left "+
						"as %v — the caller's slice is the scanner's own walk, and sorting it in "+
						"place changes what the scanner sees next", permuted, handedIn)
				}
			})
		}
	})
}

// TestParseSeriesAccountsForEveryPath checks the promise that makes the scan
// report trustworthy: nothing is dropped. A file that is neither indexed nor
// reported is one the household never finds out about, and no other assertion in
// this package would notice it.
func TestParseSeriesAccountsForEveryPath(t *testing.T) {
	t.Parallel()

	t.Run("a series with nothing below it", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			files []string
		}{
			{name: "a nil slice, which is what a caller with nothing to hand over passes", files: nil},
			{name: "an empty slice", files: []string{}},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedSeries.Seasons, the report length,
				// and that the series itself still came back named.
				t.Parallel()

				series, unmatched := naming.ParseSeries("Serie", tc.files, false, naming.Override{})
				checkSeriesInvariants(t, tc.files, series, unmatched)

				if len(series.Seasons) != 0 || len(unmatched) != 0 {
					t.Errorf("ParseSeries() = %d seasons and %d report entries, want none of either "+
						"— an empty season folder is invisible to this package, because there is no "+
						"file to report", len(series.Seasons), len(unmatched))
				}
				if series.Title != "Serie" {
					t.Errorf("ParsedSeries.Title = %q, want %q — the folder is parsed whether or not "+
						"anything below it could be placed", series.Title, "Serie")
				}
			})
		}
	})

	t.Run("a series hitting every reason at once", func(t *testing.T) {
		// Attributes checked: the full report — Unmatched.Path and
		// Unmatched.Reason for each of the nine reasons a series can produce,
		// the tenth being ReasonNoTitle, which only a film's name reaches — the
		// one episode that survived, and the count of both against the input.
		t.Parallel()

		files := []string{
			"Season 01/01 - Der Wald.mp4",
			"Season 01/01 - Die Nacht.mp4",
			"Season 01/04 - Die Anfa" + combiningDiaeresis + "nge.mp4",
			"Season 01/04 - Die Anf" + precomposedADiaeresis + "nge.mp4",
			"Season 01/S01E03.mp4",
			"Season 01/00 - Rückblick.mp4",
			"Season 01/20240115 - Nachrichten.mp4",
			"Season 01/Extras/Featurette.mp4",
			"Staffel 01/02 - Die Stadt.mp4",
			"Season 02/01 - Die Insel.mp4",
			"Season" + controlTab + "02/02 - Der Hafen.mp4",
			"Specials/01 - Weihnachten.mp4",
			"Extras/Featurette.mp4",
			"Trailer.mp4",
			"/mnt/nas/Serie/Season 01/02 - Die Nacht.mp4",
		}

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
		checkSeriesInvariants(t, files, series, unmatched)

		checkSeasons(t, series.Seasons, []seasonWant{{
			number:     1,
			folderName: "Season 01",
			mode:       library.NumberingSeasonRelative,
			episodes: []episodeWant{
				{number: 1, path: "Serie/Season 01/01 - Der Wald.mp4"},
			},
		}})

		// The report is ordered by path, which is why the one entry with no path
		// at all — the absolute one, of which not even the base name is kept,
		// since any part of it is a piece of a mount point in a row served to
		// clients — sorts to the front, and why the tab-spelled season 2 folder
		// sorts ahead of every "Season 01" entry while its lookalike sorts after
		// them: a tab is below a space, and a space below "0".
		checkUnmatched(t, unmatched, []naming.Unmatched{
			{Path: "", Reason: naming.ReasonPathNotRelative},
			{Path: "Serie/Extras/Featurette.mp4", Reason: naming.ReasonNoSeasonFolder},
			{Path: "Serie/Season" + controlTab + "02/02 - Der Hafen.mp4", Reason: naming.ReasonConfusableSeasonFolder},
			{Path: "Serie/Season 01/00 - Rückblick.mp4", Reason: naming.ReasonEpisodeNumberZero},
			{Path: "Serie/Season 01/01 - Die Nacht.mp4", Reason: naming.ReasonDuplicateEpisode},
			{Path: "Serie/Season 01/04 - Die Anfa" + combiningDiaeresis + "nge.mp4", Reason: naming.ReasonConfusableEpisode},
			{Path: "Serie/Season 01/04 - Die Anf" + precomposedADiaeresis + "nge.mp4", Reason: naming.ReasonConfusableEpisode},
			{Path: "Serie/Season 01/20240115 - Nachrichten.mp4", Reason: naming.ReasonEpisodeNumberTooLarge},
			{Path: "Serie/Season 01/Extras/Featurette.mp4", Reason: naming.ReasonNoSeasonFolder},
			{Path: "Serie/Season 01/S01E03.mp4", Reason: naming.ReasonNoEpisodeNumber},
			{Path: "Serie/Season 02/01 - Die Insel.mp4", Reason: naming.ReasonConfusableSeasonFolder},
			{Path: "Serie/Specials/01 - Weihnachten.mp4", Reason: naming.ReasonNoSeasonFolder},
			{Path: "Serie/Staffel 01/02 - Die Stadt.mp4", Reason: naming.ReasonDuplicateSeasonFolder},
			{Path: "Serie/Trailer.mp4", Reason: naming.ReasonNoSeasonFolder},
		})
	})
}

// TestParseSeriesTruncated checks what the truncated flag buys, and what it
// costs. See scenario 10 in the file header.
//
// The anchor chain is the one rule here that reads a folder other than the one
// it is numbering, and that makes it the one rule an incomplete file list can
// corrupt: a season handed over whole, readable and complete in itself, resolved
// against a neighbour that was silently left out. This package cannot tell a
// season that is genuinely absent from one that was never handed in, so the flag
// is how the caller says which it is.
func TestParseSeriesTruncated(t *testing.T) {
	t.Parallel()

	// Season 2 is the one a caller drops. Under a single series folder
	// "Season 10/..." sorts before "Season 2/...", so a bound on how many paths
	// are handed over in one call cuts by a lexical order that is not the numeric
	// one, and can take the whole of season 2 while season 10 arrives intact.
	// Season 10 is then a season nothing was wrong with, numbered against a
	// neighbour two seasons and one truncation away.
	whole := []string{
		"Season 1/01 - Der Wald.mp4",
		"Season 1/02 - Die Nacht.mp4",
		"Season 1/03 - Der Fluss.mp4",
		"Season 2/04 - Das Dorf.mp4",
		"Season 2/05 - Die Stadt.mp4",
		"Season 2/06 - Der Berg.mp4",
		"Season 10/07 - Die Insel.mp4",
		"Season 10/08 - Der Hafen.mp4",
	}

	// The same series as the parser sees it once season 2 has gone: seasons 1 and
	// 10 exactly as they are above, with nothing in between and nothing saying so.
	withoutSeasonTwo := []string{
		"Season 1/01 - Der Wald.mp4",
		"Season 1/02 - Die Nacht.mp4",
		"Season 1/03 - Der Fluss.mp4",
		"Season 10/07 - Die Insel.mp4",
		"Season 10/08 - Der Hafen.mp4",
	}

	// A series numbered from one in every season, to isolate the claim that the
	// flag changes nothing for a season-relative reading.
	restarting := []string{
		"Season 1/01 - Der Wald.mp4",
		"Season 1/02 - Die Nacht.mp4",
		"Season 2/01 - Das Dorf.mp4",
		"Season 2/02 - Die Stadt.mp4",
	}

	tests := []struct {
		name      string
		files     []string
		truncated bool
		want      []seasonWant
	}{
		{
			// The baseline the other rows are read against: with every file in
			// hand, season 10 does continue season 2's count, and chaining the
			// anchor forward is the only way to arrive at that.
			name:      "the whole series, where season 10 genuinely continues season 2's count",
			files:     whole,
			truncated: false,
			want: []seasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 2,
					mode:   library.NumberingAbsolute,
					episodes: []episodeWant{
						{number: 1, absolute: new(4)},
						{number: 2, absolute: new(5)},
						{number: 3, absolute: new(6)},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAbsolute,
					episodes: []episodeWant{
						{number: 1, absolute: new(7)},
						{number: 2, absolute: new(8)},
					},
				},
			},
		},
		{
			// The damage, spelled out rather than avoided: told nothing is
			// missing, the parser subtracts season 1's highest and numbers season
			// 10 from four. Nothing about the answer says it was derived from a
			// season the caller never handed over, which is why the caller has to
			// be the one to say so.
			name:      "season 2 left out of a call that was not told so, which numbers season 10 from four",
			files:     withoutSeasonTwo,
			truncated: false,
			want: []seasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAbsolute,
					episodes: []episodeWant{
						{number: 4, absolute: new(7)},
						{number: 5, absolute: new(8)},
					},
				},
			},
		},
		{
			// The same files, one flag apart. The anchor never leaves zero, so
			// season 10 has nothing to continue from and comes back ambiguous with
			// its numbers as written — the number the file carries, flagged as
			// unplaced, rather than a confident wrong one.
			name:      "season 2 left out of a truncated call, which resolves season 10 on its own",
			files:     withoutSeasonTwo,
			truncated: true,
			want: []seasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
		{
			// What the flag costs when it turns out nothing was missing after all.
			// A caller that bounded what it handed over cannot know it handed over
			// everything, so a series which is entirely present resolves the two
			// absolute seasons as ambiguous. That is the trade: every number here
			// is the number on the file, and the mode is what says so.
			name:      "the whole series through a truncated call, where nothing was missing after all",
			files:     whole,
			truncated: true,
			want: []seasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2}, {number: 3},
					},
				},
				{
					number: 2,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 4}, {number: 5}, {number: 6},
					},
				},
				{
					number: 10,
					mode:   library.NumberingAmbiguous,
					episodes: []episodeWant{
						{number: 7}, {number: 8},
					},
				},
			},
		},
		{
			name:      "a series restarting each season at one, parsed whole",
			files:     restarting,
			truncated: false,
			want: []seasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2},
					},
				},
				{
					number: 2,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2},
					},
				},
			},
		},
		{
			// Identical to the row above, which is the point: a folder whose
			// minimum is at or below the threshold is season-relative before the
			// anchor is consulted at all, so a truncated call costs the ordinary
			// household library — where every season starts at one — nothing.
			name:      "a series restarting each season at one, through a truncated call",
			files:     restarting,
			truncated: true,
			want: []seasonWant{
				{
					number: 1,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2},
					},
				},
				{
					number: 2,
					mode:   library.NumberingSeasonRelative,
					episodes: []episodeWant{
						{number: 1}, {number: 2},
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ParsedSeason.Number,
			// ParsedSeason.NumberingMode, ParsedEpisode.EpisodeNumber,
			// ParsedEpisode.AbsoluteNumber, and that nothing is reported.
			t.Parallel()

			series, unmatched := naming.ParseSeries("Serie", tc.files, tc.truncated, naming.Override{})
			checkSeriesInvariants(t, tc.files, series, unmatched)
			checkUnmatched(t, unmatched, nil)
			checkSeasons(t, series.Seasons, tc.want)
		})
	}
}

// TestParseSeriesNumberingOverride checks that an Override forces the mode it
// names in place of resolveMode's own detection. See the file header's
// scenario 11.
func TestParseSeriesNumberingOverride(t *testing.T) {
	t.Parallel()

	t.Run("a series-wide default applies to a season it does not name, and can resolve what detection would leave ambiguous", func(t *testing.T) {
		t.Parallel()

		files := []string{
			"Season 01/01 - Der Wald.mp4",
			"Season 01/02 - Die Nacht.mp4",
			"Season 01/03 - Der Fluss.mp4",
			"Season 01/10 - Der Turm.mp4",
			"Season 02/05 - Die Stadt.mp4",
			"Season 02/06 - Der Berg.mp4",
		}

		// Without an override, season 2's minimum (5) is neither at or below the
		// threshold nor past season 1's highest as written (10), so it resolves
		// ambiguous. See resolveMode's own doc for the rule.
		baseline, _ := naming.ParseSeries("Serie", files, false, naming.Override{})
		if got := baseline.Seasons[1].NumberingMode; got != library.NumberingAmbiguous {
			t.Fatalf("baseline season 2 NumberingMode = %q, want %q — this case is only "+
				"interesting if the override is the reason it resolves cleanly",
				got, library.NumberingAmbiguous)
		}

		series, unmatched := naming.ParseSeries("Serie", files, false,
			naming.Override{Series: library.NumberingSeasonRelative})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)
		checkSeasons(t, series.Seasons, []seasonWant{
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 1}, {number: 2}, {number: 3}, {number: 10},
				},
			},
			{
				number: 2,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 5}, {number: 6},
				},
			},
		})
	})

	t.Run("a season-specific entry wins over the series-wide default", func(t *testing.T) {
		t.Parallel()

		files := []string{
			"Season 01/01 - Der Wald.mp4",
			"Season 01/02 - Die Nacht.mp4",
			"Season 01/03 - Der Fluss.mp4",
			"Season 02/05 - Die Stadt.mp4",
			"Season 02/06 - Der Berg.mp4",
		}

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{
			Series:  library.NumberingAbsolute,
			Seasons: map[int]library.NumberingMode{2: library.NumberingSeasonRelative},
		})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)
		checkSeasons(t, series.Seasons, []seasonWant{
			{
				// Season 1 is not named in Seasons, so it falls back to the
				// series-wide default: absolute rather than the season-relative
				// detection would have reached on its own.
				number: 1,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 1, absolute: new(1)},
					{number: 2, absolute: new(2)},
					{number: 3, absolute: new(3)},
				},
			},
			{
				// Season 2 is named in Seasons, so that entry wins over Series.
				number: 2,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 5}, {number: 6},
				},
			},
		})
	})

	t.Run("a season-specific entry forces season-relative over what detection would resolve absolute", func(t *testing.T) {
		t.Parallel()

		files := []string{
			"Season 01/01 - Der Wald.mp4",
			"Season 01/02 - Die Nacht.mp4",
			"Season 01/03 - Der Fluss.mp4",
			"Season 02/05 - Die Stadt.mp4",
			"Season 02/06 - Der Berg.mp4",
		}

		// Without an override, season 2's minimum (5) is past season 1's
		// highest as written (3), so it resolves absolute.
		baseline, _ := naming.ParseSeries("Serie", files, false, naming.Override{})
		if got := baseline.Seasons[1].NumberingMode; got != library.NumberingAbsolute {
			t.Fatalf("baseline season 2 NumberingMode = %q, want %q — this case is only "+
				"interesting if the override is what changes it",
				got, library.NumberingAbsolute)
		}

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{
			Seasons: map[int]library.NumberingMode{2: library.NumberingSeasonRelative},
		})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)
		checkSeasons(t, series.Seasons, []seasonWant{
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 1}, {number: 2}, {number: 3},
				},
			},
			{
				number: 2,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 5}, {number: 6},
				},
			},
		})
	})

	t.Run("a forced absolute season with no anchor keeps its numbers as written, and still anchors the next", func(t *testing.T) {
		// Attributes checked: ParsedSeason.NumberingMode,
		// ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber, for the
		// forced season and for the unforced one that follows it.
		t.Parallel()

		files := []string{
			"Season 01/10 - Der Wald.mp4",
			"Season 01/11 - Die Nacht.mp4",
			"Season 02/12 - Die Stadt.mp4",
			"Season 02/13 - Der Berg.mp4",
		}

		// Season 1 has nothing in front of it, so an absolute reading forced
		// here subtracts a prevMax of zero and changes no number at all — the
		// one shape where "absolute" is visible in AbsoluteNumber and nowhere
		// else. Detection calls it ambiguous, which is what makes the override
		// the reason for the answer below.
		baseline, _ := naming.ParseSeries("Serie", files, false, naming.Override{})
		if got := baseline.Seasons[0].NumberingMode; got != library.NumberingAmbiguous {
			t.Fatalf("baseline season 1 NumberingMode = %q, want %q — this case is only "+
				"interesting if the override is the reason it resolves cleanly",
				got, library.NumberingAmbiguous)
		}

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{
			Seasons: map[int]library.NumberingMode{1: library.NumberingAbsolute},
		})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)
		checkSeasons(t, series.Seasons, []seasonWant{
			{
				number: 1,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 10, absolute: new(10)},
					{number: 11, absolute: new(11)},
				},
			},
			{
				// Season 2 is not named by the override, and it resolves off
				// season 1's highest number all the same: a forced season is
				// still a link in the anchor chain. Were it skipped, season 2
				// would have no anchor either and come back ambiguous at 12 and
				// 13 rather than absolute at 1 and 2.
				number: 2,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 1, absolute: new(12)},
					{number: 2, absolute: new(13)},
				},
			},
		})
	})

	t.Run("forcing absolute below the anchor falls back to detection instead of resolving at or below zero", func(t *testing.T) {
		// Attributes checked: ParsedSeason.NumberingMode,
		// ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber, across
		// three seasons.
		t.Parallel()

		// resolveNumber's own doc says an absolute season's resolved number is
		// "at least 1 by construction, since the mode is only reached when the
		// folder's minimum exceeds prevMax". A forced NumberingAbsolute is the
		// one way to reach that mode without resolveMode's own guarantee behind
		// it, so resolve enforces the same condition itself: a series-wide
		// `mode: absolute` on a series that restarts each season at 1 leaves
		// season 2 unforced rather than resolving it to -2 and -1.
		files := []string{
			"Season 01/01 - Der Wald.mp4",
			"Season 01/02 - Die Nacht.mp4",
			"Season 01/03 - Der Fluss.mp4",
			"Season 02/01 - Die Stadt.mp4",
			"Season 02/02 - Der Berg.mp4",
			"Season 03/04 - Das Tal.mp4",
			"Season 03/05 - Der See.mp4",
		}

		series, unmatched := naming.ParseSeries("Serie", files, false,
			naming.Override{Series: library.NumberingAbsolute})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)
		checkSeasons(t, series.Seasons, []seasonWant{
			{
				number: 1,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 1, absolute: new(1)},
					{number: 2, absolute: new(2)},
					{number: 3, absolute: new(3)},
				},
			},
			{
				// The anchor is 3 and season 2's own minimum is 1, so honouring
				// the series-wide default here would resolve to -2 and -1.
				// Left unhonoured instead: with a minimum at or below the
				// threshold, detection reads this as season-relative, the same
				// answer it would reach with no override at all.
				number: 2,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 1}, {number: 2},
				},
			},
			{
				// Season 3 is still anchored off season 2's highest number as
				// written, 2 — unaffected by season 2's forced mode going
				// unhonoured, since the anchor never depended on which mode
				// won. It replaced season 1's 3 rather than accumulating past
				// it, which would put season 3 at 1 and 2.
				number: 3,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 2, absolute: new(4)},
					{number: 3, absolute: new(5)},
				},
			},
		})
	})

	t.Run("a season entry carrying no mode at all leaves detection in charge rather than the series-wide default", func(t *testing.T) {
		// Attributes checked: ParsedSeason.NumberingMode,
		// ParsedEpisode.EpisodeNumber, ParsedEpisode.AbsoluteNumber, for the
		// season the default reaches and the season the empty entry covers.
		t.Parallel()

		// Config validation refuses a season entry with no mode, so this shape
		// cannot come from a configuration file. It can come from any other
		// caller of this package, and the Seasons field is documented to win
		// over Series "regardless of what Series says" — so what an entry
		// holding the zero mode means has to be an answer rather than an
		// accident. It means detection, not the series-wide default.
		files := []string{
			"Season 01/05 - Der Wald.mp4",
			"Season 01/06 - Die Nacht.mp4",
			"Season 02/07 - Die Stadt.mp4",
			"Season 02/08 - Der Berg.mp4",
		}

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{
			Series:  library.NumberingSeasonRelative,
			Seasons: map[int]library.NumberingMode{2: ""},
		})
		checkSeriesInvariants(t, files, series, unmatched)
		checkUnmatched(t, unmatched, nil)
		checkSeasons(t, series.Seasons, []seasonWant{
			{
				// Named by nothing, so the series-wide default applies:
				// detection would have called this one ambiguous.
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 5}, {number: 6},
				},
			},
			{
				// Named with nothing to force. Had the empty entry fallen
				// through to Series, this would be season-relative at 7 and 8.
				number: 2,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 1, absolute: new(7)},
					{number: 2, absolute: new(8)},
				},
			},
		})
	})

	t.Run("an override naming a season the series does not have changes nothing", func(t *testing.T) {
		// Attributes checked: every field of ParsedSeries, ParsedSeason and
		// ParsedEpisode against the answer for the same paths with no override
		// at all, plus the report.
		t.Parallel()

		// An override is checked only against itself, never against a mount, so
		// a season number that matches no folder — a season not ripped yet, a
		// typo, a season that has been deleted — has to be inert rather than an
		// error or a season row of its own.
		files := []string{
			"Season 01/01 - Der Wald.mp4",
			"Season 01/02 - Die Nacht.mp4",
			"Season 01/03 - Der Fluss.mp4",
			"Season 02/05 - Die Stadt.mp4",
			"Season 02/06 - Der Berg.mp4",
		}

		baseline, baselineUnmatched := naming.ParseSeries("Serie", files, false, naming.Override{})

		series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{
			Seasons: map[int]library.NumberingMode{9: library.NumberingSeasonRelative},
		})
		checkSeriesInvariants(t, files, series, unmatched)
		checkParsedSeries(t, series, baseline)
		checkUnmatched(t, unmatched, baselineUnmatched)
	})

	t.Run("a call told its file list is incomplete withholds the anchor from a forced season too", func(t *testing.T) {
		// Attributes checked: ParsedSeason.NumberingMode,
		// ParsedEpisode.EpisodeNumber and ParsedEpisode.AbsoluteNumber for the
		// same fixture and override parsed whole and parsed truncated.
		t.Parallel()

		// The scanner sets both of these at once — a series folder past its own
		// cap, under a truncated walk or holding a pruned subtree, is still
		// looked up in the override map — so what the two do together is a
		// shape a real scan produces rather than a combination only a test can
		// build. Forcing "absolute" does not conjure back an anchor the
		// truncation withheld: the mode is the operator's, the anchor is not.
		files := []string{
			"Season 01/01 - Der Wald.mp4",
			"Season 01/02 - Die Nacht.mp4",
			"Season 01/03 - Der Fluss.mp4",
			"Season 02/05 - Die Stadt.mp4",
			"Season 02/06 - Der Berg.mp4",
		}
		override := naming.Override{
			Seasons: map[int]library.NumberingMode{2: library.NumberingAbsolute},
		}

		whole, wholeUnmatched := naming.ParseSeries("Serie", files, false, override)
		checkSeriesInvariants(t, files, whole, wholeUnmatched)
		checkUnmatched(t, wholeUnmatched, nil)
		checkSeasons(t, whole.Seasons, []seasonWant{
			{
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 1}, {number: 2}, {number: 3},
				},
			},
			{
				number: 2,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 2, absolute: new(5)},
					{number: 3, absolute: new(6)},
				},
			},
		})

		truncated, truncatedUnmatched := naming.ParseSeries("Serie", files, true, override)
		checkSeriesInvariants(t, files, truncated, truncatedUnmatched)
		checkUnmatched(t, truncatedUnmatched, nil)
		checkSeasons(t, truncated.Seasons, []seasonWant{
			{
				// Unaffected either way: a season-relative reading never
				// consults the anchor.
				number: 1,
				mode:   library.NumberingSeasonRelative,
				episodes: []episodeWant{
					{number: 1}, {number: 2}, {number: 3},
				},
			},
			{
				// Still absolute, because that is what the override says, but
				// resolved against a prevMax of zero — so the numbers come back
				// as written where the untruncated call had them two lower.
				number: 2,
				mode:   library.NumberingAbsolute,
				episodes: []episodeWant{
					{number: 5, absolute: new(5)},
					{number: 6, absolute: new(6)},
				},
			},
		})
	})
}
