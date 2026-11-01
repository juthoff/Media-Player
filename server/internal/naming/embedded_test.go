// Tests for the numbers and titles a file embeds about itself — tvsn, tves
// and ©nam — which ParseSeries takes through Override.Embedded ahead of
// whatever the season folder and the filename say (#599).
//
// Scenarios:
//  1. both tags place a file wherever its path says it sits — checks:
//     ParsedSeason.Number, .FolderName, .Title and .NumberingMode of a season
//     no folder claims, and the episode's SeasonNumber, EpisodeNumber,
//     AbsoluteNumber and Title, for a file in another season's folder, one
//     whose name has no leading digits and one loose in the series folder
//  2. one tag alone overrides its own field and leaves the other to the path
//     — checks: SeasonNumber and EpisodeNumber
//  3. a tagged episode number is season-relative and does not decide the
//     folder's mode — checks: NumberingMode and AbsoluteNumber of an absolute
//     season holding one tagged file, and the mode of a wholly tagged one
//  4. a tagged file and a path-numbered one claiming one slot are settled by
//     path order — checks: the winner's Path and the loser's Unmatched.Reason
//  5. a tag cannot carry a file out of, or into, a withheld season — checks:
//     Unmatched.Reason, ParsedSeries.Seasons and WithheldSeasons
//  6. a wholly tagged season still anchors the next — checks: the next
//     season's NumberingMode and resolved numbers
//  7. a title tag outranks the title after the number, and one that renders
//     as nothing does not — checks: ParsedEpisode.Title
//  8. the result does not depend on the order paths arrive in, and every path
//     comes back exactly once — checks: the whole ParsedSeries and the
//     unmatched set across two orders
//  9. a tag never moves the anchor off the number as written: a tagged season
//     with numbered names anchors on its names, and a file tagged into a
//     withheld season still counts toward it — checks: the next season's
//     NumberingMode and resolved number
//  10. a folder whose files are all tagged into another season makes no bid
//     for its own number — checks: the unmatched set and each file's season
//     and FolderName
package naming_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// tags builds the Embedded entry for a file from the numbers it carries; a
// negative argument stands for a tag the file does not carry.
func tags(season, episode int) naming.Embedded {
	var e naming.Embedded
	if season >= 0 {
		e.Season = ptr(season)
	}
	if episode >= 0 {
		e.Episode = ptr(episode)
	}
	return e
}

// episodeAt returns the episode parsed for path, failing the test when the
// series does not hold it.
func episodeAt(t *testing.T, parsed naming.ParsedSeries, path string) (naming.ParsedSeason, naming.ParsedEpisode) {
	t.Helper()

	for _, season := range parsed.Seasons {
		for _, episode := range season.Episodes {
			if episode.Path == path {
				return season, episode
			}
		}
	}
	t.Fatalf("ParseSeries placed no episode at %q; seasons = %+v", path, parsed.Seasons)
	return naming.ParsedSeason{}, naming.ParsedEpisode{}
}

// TestParseSeriesEmbeddedNumbers covers scenarios 1 and 2. See the file header.
func TestParseSeriesEmbeddedNumbers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		file        string
		embedded    naming.Embedded
		wantSeason  int
		wantFolder  string
		wantEpisode int
		wantTitle   string
		// wantMode is the season's NumberingMode, season-relative when empty.
		wantMode library.NumberingMode
	}{
		{
			name:        "both tags outrank another season's folder and the leading digits",
			file:        "Season 01/05 - Pilot.mp4",
			embedded:    tags(2, 3),
			wantSeason:  2,
			wantEpisode: 3,
			wantTitle:   "Pilot",
		},
		{
			name:        "both tags place a name with no leading digits",
			file:        "Season 01/Pilot.mp4",
			embedded:    tags(1, 1),
			wantSeason:  1,
			wantFolder:  "Season 01",
			wantEpisode: 1,
			wantTitle:   "Pilot",
		},
		{
			name:        "both tags place a file loose in the series folder",
			file:        "Pilot.mp4",
			embedded:    tags(4, 2),
			wantSeason:  4,
			wantEpisode: 2,
			wantTitle:   "Pilot",
		},
		{
			name:        "an episode tag alone keeps the folder's season",
			file:        "Season 03/09 - Pilot.mp4",
			embedded:    tags(-1, 4),
			wantSeason:  3,
			wantFolder:  "Season 03",
			wantEpisode: 4,
			wantTitle:   "Pilot",
		},
		{
			// The leading digits take part in mode detection as any path
			// number does, so a first season starting at 9 is ambiguous.
			name:        "a season tag alone keeps the leading digits",
			file:        "Season 03/09 - Pilot.mp4",
			embedded:    tags(5, -1),
			wantSeason:  5,
			wantEpisode: 9,
			wantTitle:   "Pilot",
			wantMode:    library.NumberingAmbiguous,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			parsed, unmatched := naming.ParseSeries("Show", []string{tt.file}, false,
				naming.Override{Embedded: map[string]naming.Embedded{tt.file: tt.embedded}})
			if len(unmatched) != 0 {
				t.Fatalf("unmatched = %+v, want the tagged file placed", unmatched)
			}

			season, episode := episodeAt(t, parsed, "Show/"+tt.file)
			if season.Number != tt.wantSeason || episode.SeasonNumber != tt.wantSeason {
				t.Errorf("season = %d (episode says %d), want %d", season.Number, episode.SeasonNumber, tt.wantSeason)
			}
			if season.FolderName != tt.wantFolder {
				t.Errorf("ParsedSeason.FolderName = %q, want %q — a season no folder claims has none",
					season.FolderName, tt.wantFolder)
			}
			if tt.wantFolder == "" && season.Title != nil {
				t.Errorf("ParsedSeason.Title = %q, want nil for a season no folder claims", *season.Title)
			}
			wantMode := tt.wantMode
			if wantMode == "" {
				wantMode = library.NumberingSeasonRelative
			}
			if season.NumberingMode != wantMode {
				t.Errorf("ParsedSeason.NumberingMode = %q, want %q", season.NumberingMode, wantMode)
			}
			if episode.EpisodeNumber != tt.wantEpisode || episode.AbsoluteNumber != nil {
				t.Errorf("episode = E%d (absolute %v), want E%d with no absolute number",
					episode.EpisodeNumber, episode.AbsoluteNumber, tt.wantEpisode)
			}
			if episode.Title != tt.wantTitle {
				t.Errorf("ParsedEpisode.Title = %q, want %q", episode.Title, tt.wantTitle)
			}
		})
	}
}

// TestParseSeriesEmbeddedModes covers scenarios 3 and 6. See the file header.
func TestParseSeriesEmbeddedModes(t *testing.T) {
	t.Parallel()

	t.Run("a tagged number does not make an absolute season relative", func(t *testing.T) {
		// Attributes checked: season 2's NumberingMode, the untagged files'
		// resolved and absolute numbers, and the tagged file's.
		t.Parallel()

		files := []string{
			"Season 01/01 - A.mp4", "Season 01/60 - B.mp4",
			"Season 02/61 - C.mp4", "Season 02/62 - D.mp4", "Season 02/zz - Bonus.mp4",
		}
		parsed, unmatched := naming.ParseSeries("Show", files, false, naming.Override{
			Embedded: map[string]naming.Embedded{"Season 02/zz - Bonus.mp4": tags(-1, 3)},
		})
		if len(unmatched) != 0 {
			t.Fatalf("unmatched = %+v, want nothing", unmatched)
		}

		season, c := episodeAt(t, parsed, "Show/Season 02/61 - C.mp4")
		if season.NumberingMode != library.NumberingAbsolute {
			t.Fatalf("season 2 NumberingMode = %q, want %q — a tag says nothing about how the folder's "+
				"own names are numbered", season.NumberingMode, library.NumberingAbsolute)
		}
		if c.EpisodeNumber != 1 || !reflect.DeepEqual(c.AbsoluteNumber, ptr(61)) {
			t.Errorf("61 - C = E%d (absolute %v), want E1 (absolute 61)", c.EpisodeNumber, c.AbsoluteNumber)
		}
		_, bonus := episodeAt(t, parsed, "Show/Season 02/zz - Bonus.mp4")
		if bonus.EpisodeNumber != 3 || bonus.AbsoluteNumber != nil {
			t.Errorf("the tagged file = E%d (absolute %v), want E3 with no absolute number — tves is "+
				"season-relative by definition", bonus.EpisodeNumber, bonus.AbsoluteNumber)
		}
	})

	t.Run("a wholly tagged season is relative and still anchors the next", func(t *testing.T) {
		// Attributes checked: season 1's NumberingMode, and season 2's mode and
		// numbers, which only an anchor of 10 makes absolute.
		t.Parallel()

		files := []string{"Season 01/a.mp4", "Season 01/b.mp4", "Season 02/11 - X.mp4", "Season 02/12 - Y.mp4"}
		parsed, unmatched := naming.ParseSeries("Show", files, false, naming.Override{
			Embedded: map[string]naming.Embedded{
				"Season 01/a.mp4": tags(1, 9),
				"Season 01/b.mp4": tags(1, 10),
			},
		})
		if len(unmatched) != 0 {
			t.Fatalf("unmatched = %+v, want nothing", unmatched)
		}
		if len(parsed.Seasons) != 2 {
			t.Fatalf("seasons = %+v, want two", parsed.Seasons)
		}
		if parsed.Seasons[0].NumberingMode != library.NumberingSeasonRelative {
			t.Errorf("season 1 NumberingMode = %q, want %q", parsed.Seasons[0].NumberingMode, library.NumberingSeasonRelative)
		}
		second := parsed.Seasons[1]
		if second.NumberingMode != library.NumberingAbsolute || second.Episodes[0].EpisodeNumber != 1 {
			t.Errorf("season 2 = %q starting at E%d, want %q starting at E1 — anchored on the tagged 10",
				second.NumberingMode, second.Episodes[0].EpisodeNumber, library.NumberingAbsolute)
		}
	})
}

// TestParseSeriesEmbeddedAnchors covers scenario 9. See the file header.
func TestParseSeriesEmbeddedAnchors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		files    []string
		embedded map[string]naming.Embedded
	}{
		{
			// Season 2's names run 11 to 20 and its tags 1 to 2. Anchored on the
			// tags, season 3's 21 would read as E19.
			name:  "a tagged season with numbered names anchors on its names",
			files: []string{"Season 01/01 - A.mp4", "Season 01/10 - B.mp4", "Season 02/11 - C.mp4", "Season 02/20 - D.mp4", "Season 03/21 - E.mp4"},
			embedded: map[string]naming.Embedded{
				"Season 02/11 - C.mp4": tags(2, 1),
				"Season 02/20 - D.mp4": tags(2, 2),
			},
		},
		{
			// Season 2 is withheld for its lookalike folders, whose files wrote
			// 11 and 12. The file tagged into it is reported with them and its
			// 20 still counts toward the season's anchor.
			name: "a file tagged into a withheld season still anchors it",
			files: []string{
				"Season 01/01 - A.mp4", "Season 01/10 - B.mp4",
				"Season 02/11 - C.mp4", "Season" + noBreakSpace + "02/12 - D.mp4", "Extras/20 - X.mp4",
				"Season 03/21 - E.mp4",
			},
			embedded: map[string]naming.Embedded{"Extras/20 - X.mp4": tags(2, 9)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Attributes checked: season 3's NumberingMode and resolved number.
			t.Parallel()

			parsed, _ := naming.ParseSeries("Show", tt.files, false, naming.Override{Embedded: tt.embedded})
			season, episode := episodeAt(t, parsed, "Show/Season 03/21 - E.mp4")
			if season.NumberingMode != library.NumberingAbsolute || episode.EpisodeNumber != 1 {
				t.Errorf("season 3 = %q with 21 at E%d, want %q with 21 at E1 — anchored on season 2's "+
					"highest number as written, 20", season.NumberingMode, episode.EpisodeNumber, library.NumberingAbsolute)
			}
		})
	}
}

// TestParseSeriesEmbeddedFolderBids covers scenario 10. See the file header.
func TestParseSeriesEmbeddedFolderBids(t *testing.T) {
	// Attributes checked: the unmatched set (none), and which folder and season
	// each file lands in.
	t.Parallel()

	files := []string{"Season 1/01 - Weg.mp4", "Staffel 01/01 - Hier.mp4"}
	parsed, unmatched := naming.ParseSeries("Show", files, false, naming.Override{
		Embedded: map[string]naming.Embedded{"Season 1/01 - Weg.mp4": tags(2, 1)},
	})
	if len(unmatched) != 0 {
		t.Fatalf("unmatched = %+v, want nothing — a folder whose only file is tagged away does not "+
			"compete for its own number", unmatched)
	}
	if season, _ := episodeAt(t, parsed, "Show/Staffel 01/01 - Hier.mp4"); season.Number != 1 || season.FolderName != "Staffel 01" {
		t.Errorf("Hier is in season %d of %q, want season 1 of Staffel 01", season.Number, season.FolderName)
	}
	if season, _ := episodeAt(t, parsed, "Show/Season 1/01 - Weg.mp4"); season.Number != 2 || season.FolderName != "" {
		t.Errorf("Weg is in season %d of %q, want season 2 with no folder", season.Number, season.FolderName)
	}
}

// TestParseSeriesEmbeddedConflicts covers scenarios 4 and 5. See the file header.
func TestParseSeriesEmbeddedConflicts(t *testing.T) {
	t.Parallel()

	t.Run("a tagged file and a path file in one slot are settled by path order", func(t *testing.T) {
		// Attributes checked: the slot's winner and the loser's reason.
		t.Parallel()

		files := []string{"Season 01/02 - Zwei.mp4", "Season 01/aa - Getaggt.mp4"}
		parsed, unmatched := naming.ParseSeries("Show", files, false, naming.Override{
			Embedded: map[string]naming.Embedded{"Season 01/aa - Getaggt.mp4": tags(1, 2)},
		})
		episodeAt(t, parsed, "Show/Season 01/02 - Zwei.mp4")
		want := []naming.Unmatched{{Path: "Show/Season 01/aa - Getaggt.mp4", Reason: naming.ReasonDuplicateEpisode}}
		if !reflect.DeepEqual(unmatched, want) {
			t.Errorf("unmatched = %+v, want %+v", unmatched, want)
		}
	})

	t.Run("a tagged file inside a lookalike-withheld folder stays reported", func(t *testing.T) {
		// Attributes checked: Unmatched.Reason for the tagged file, and that no
		// season it names is indexed.
		t.Parallel()

		// The second folder spells "Season 01" with a no-break space (U+00A0), so the
		// two folders render alike and season 1 is withheld. The untagged 03 - C
		// keeps the plain folder's bid standing, so the tag on its sibling A is a
		// file trying to leave a withheld folder, not a folder tagged away whole.
		files := []string{"Season 01/01 - A.mp4", "Season 01/03 - C.mp4", "Season 01/02 - B.mp4"}
		parsed, unmatched := naming.ParseSeries("Show", files, false, naming.Override{
			Embedded: map[string]naming.Embedded{"Season 01/01 - A.mp4": tags(3, 1)},
		})
		if len(parsed.Seasons) != 0 {
			t.Errorf("seasons = %+v, want none — a tag must not lift a file out of a withheld scope", parsed.Seasons)
		}
		for _, row := range unmatched {
			if row.Reason != naming.ReasonConfusableSeasonFolder {
				t.Errorf("unmatched %q = %s, want %s", row.Path, row.Reason, naming.ReasonConfusableSeasonFolder)
			}
		}
		if len(unmatched) != len(files) {
			t.Errorf("unmatched = %+v, want every file", unmatched)
		}
	})

	t.Run("a tag pointing into a withheld season is reported", func(t *testing.T) {
		// Attributes checked: the tagged file's Unmatched.Reason, Seasons and
		// WithheldSeasons.
		t.Parallel()

		// As above: the second "Season 02" carries a no-break space (U+00A0), which
		// withholds season 2 for the tag on Extras/x.mp4 to point into.
		files := []string{"Season 02/01 - A.mp4", "Season 02/02 - B.mp4", "Extras/x.mp4"}
		parsed, unmatched := naming.ParseSeries("Show", files, false, naming.Override{
			Embedded: map[string]naming.Embedded{"Extras/x.mp4": tags(2, 5)},
		})
		if len(parsed.Seasons) != 0 {
			t.Errorf("seasons = %+v, want none", parsed.Seasons)
		}
		if !slices.Equal(parsed.WithheldSeasons, []int{2}) {
			t.Errorf("WithheldSeasons = %v, want [2]", parsed.WithheldSeasons)
		}
		var tagged *naming.Unmatched
		for i := range unmatched {
			if unmatched[i].Path == "Show/Extras/x.mp4" {
				tagged = &unmatched[i]
			}
		}
		if tagged == nil || tagged.Reason != naming.ReasonConfusableSeasonFolder {
			t.Errorf("the tagged file came back %+v, want %s", tagged, naming.ReasonConfusableSeasonFolder)
		}
	})
}

// TestParseSeriesEmbeddedTitles covers scenario 7. See the file header.
func TestParseSeriesEmbeddedTitles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		title string
		want  string
	}{
		{name: "the title tag outranks the filename", title: "Die Ankunft", want: "Die Ankunft"},
		// The title is U+3164 HANGUL FILLER alone, a letter that draws nothing (#342).
		{name: "a title tag that renders as nothing is no title", title: "ㅤ", want: "Pilot"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			file := "Season 01/01 - Pilot.mp4"
			parsed, _ := naming.ParseSeries("Show", []string{file}, false, naming.Override{
				Embedded: map[string]naming.Embedded{file: {Title: ptr(tt.title)}},
			})
			if _, episode := episodeAt(t, parsed, "Show/"+file); episode.Title != tt.want {
				t.Errorf("ParsedEpisode.Title = %q, want %q", episode.Title, tt.want)
			}
		})
	}
}

// TestParseSeriesEmbeddedOrder covers scenario 8. See the file header.
func TestParseSeriesEmbeddedOrder(t *testing.T) {
	t.Parallel()

	files := []string{
		"Season 01/01 - A.mp4", "Season 01/02 - B.mp4", "Season 01/b.mp4",
		"loose.mp4", "Season 02/05 - C.mp4", "Season 01/xx.mp4",
	}
	embedded := map[string]naming.Embedded{
		"Season 01/b.mp4":      tags(1, 2),
		"loose.mp4":            tags(3, 1),
		"Season 02/05 - C.mp4": tags(1, 4),
	}

	forward, forwardUnmatched := naming.ParseSeries("Show", files, false, naming.Override{Embedded: embedded})
	reversed := slices.Clone(files)
	slices.Reverse(reversed)
	backward, backwardUnmatched := naming.ParseSeries("Show", reversed, false, naming.Override{Embedded: embedded})

	if !reflect.DeepEqual(forward, backward) || !reflect.DeepEqual(forwardUnmatched, backwardUnmatched) {
		t.Errorf("the parse moved with the input order:\nforward  %+v %+v\nbackward %+v %+v",
			forward, forwardUnmatched, backward, backwardUnmatched)
	}

	returned := len(forwardUnmatched)
	for _, season := range forward.Seasons {
		returned += len(season.Episodes)
	}
	if returned != len(files) {
		t.Errorf("%d paths came back, want %d — every path exactly once", returned, len(files))
	}
}
