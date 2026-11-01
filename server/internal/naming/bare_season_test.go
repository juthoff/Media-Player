// Tests for the bare-number season folder — "04 - The Final Case" — that
// ParseSeries reads as a season only when Override.BareSeasonFolders opts the
// call in (#613).
//
// The word form ("Season 04", "Staffel 04") is season_test.go's subject and is
// untouched by the opt-in; this file pins the second shape and the three
// guards that keep it from reading folders nobody meant as seasons: its
// grammar, the per-series rule that a word-form folder anywhere in the series
// turns every bare one away, and the opt-in itself.
//
// Scenarios:
//  1. the bare grammar with the opt-in on — checks: ParsedSeason.Number,
//     ParsedSeason.FolderName and ParsedSeason.Title for a folder it reads, and
//     Unmatched.Reason and Unmatched.Path for one it declines: accepted are one
//     and two digits as written, season zero, each kind of separator and a
//     whitespace one; declined are a lone number, three digits however padded,
//     a year, a resolution, a number glued to letters, and a separator with no
//     title after it; the word form still reads the same with the opt-in on
//  2. the bare grammar with the opt-in off — checks: that no season is read and
//     every file comes back ReasonNoSeasonFolder, exactly as before the shape
//     existed
//  3. a series holding a word-form folder turns every bare one away, including
//     a word-form folder with no file directly inside it — checks:
//     ParsedSeries.Seasons (only the word-form season), Unmatched.Reason
//     (ReasonBareSeasonBesideExplicit for the bare folders' files,
//     ReasonNoSeasonFolder for a folder that is neither shape) and
//     Unmatched.Path
//  4. a series laid out wholly in the bare form numbers and anchors like a
//     word-form one — checks: every season's Number, Title and NumberingMode,
//     and every episode's EpisodeNumber and AbsoluteNumber, over a specials
//     folder that does not anchor, a season-relative first season and an
//     absolute second one
//  5. two bare folders claiming one number under lookalike titles are withheld
//     — checks: ParsedSeries.Seasons, ParsedSeries.WithheldSeasons and every
//     file coming back ReasonConfusableSeasonFolder
//  6. a truncated call withholds an all-bare series' seasons, since a
//     word-form folder could be among the files it was not handed, while a
//     word-form folder it was handed still turns the bare ones away — checks:
//     ParsedSeries.Seasons, ParsedSeries.WithheldSeasons, Unmatched.Reason
//     (ReasonBareSeasonIncomplete, ReasonBareSeasonBesideExplicit) and
//     Unmatched.Path
package naming_test

import (
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// bareOn is the Override that opts a ParseSeries call into the bare form and
// forces nothing else.
var bareOn = naming.Override{BareSeasonFolders: true}

// TestParseSeriesBareSeasonFolders checks which folder names the bare form
// reads as a season once opted in. See scenario 1 in the file header.
func TestParseSeriesBareSeasonFolders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		folder     string
		wantSeason bool
		wantNumber int
		wantTitle  *string
	}{
		{
			name:       "two digits, a spaced dash and a title",
			folder:     "04 - The Final Case",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  ptr("The Final Case"),
		},
		{
			name:       "one digit and an underscore",
			folder:     "4_Title",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  ptr("Title"),
		},
		{
			// Season zero is specials in the bare form as in the word form.
			name:       "season zero",
			folder:     "00 - Specials",
			wantSeason: true,
			wantNumber: 0,
			wantTitle:  ptr("Specials"),
		},
		{
			name:       "a dot for a separator",
			folder:     "12.Title",
			wantSeason: true,
			wantNumber: 12,
			wantTitle:  ptr("Title"),
		},
		{
			name:       "a no-break space for a separator",
			folder:     "03" + noBreakSpace + "Rückkehr",
			wantSeason: true,
			wantNumber: 3,
			wantTitle:  ptr("Rückkehr"),
		},
		{
			// The opt-in adds a shape; it takes nothing away from the word form.
			name:       "the word form, unchanged by the opt-in",
			folder:     "Season 04 - X",
			wantSeason: true,
			wantNumber: 4,
			wantTitle:  ptr("X"),
		},
		{
			// A bare number with nothing after it is as often a disc or a part
			// as a season; the word form is there for an untitled season.
			name:   "a lone number",
			folder: "04",
		},
		{
			// Digits are counted as written, so padding cannot smuggle a third.
			name:   "three digits, one of them padding",
			folder: "004 - X",
		},
		{
			name:   "a year",
			folder: "2019 - Behind the Scenes",
		},
		{
			name:   "a resolution",
			folder: "1080p",
		},
		{
			// Separator and title are both there; only the digit cap refuses it.
			name:   "a resolution with a title",
			folder: "1080 - Extras",
		},
		{
			name:   "a number glued to letters",
			folder: "4K",
		},
		{
			name:   "a separator with no title after it",
			folder: "04-",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: ParsedSeason.Number, ParsedSeason.FolderName
			// and ParsedSeason.Title for a folder that is read as a season, and
			// Unmatched.Reason and Unmatched.Path for one that is not.
			t.Parallel()

			files := []string{tc.folder + "/01 - Titel.mp4"}

			series, unmatched := naming.ParseSeries("Serie", files, false, bareOn)
			checkSeriesInvariants(t, files, series, unmatched)

			if !tc.wantSeason {
				if len(series.Seasons) != 0 {
					t.Fatalf("ParseSeries() read %q as season %d, want it declined — the bare form "+
						"is narrow so that years, resolutions and disc folders stay out",
						tc.folder, series.Seasons[0].Number)
				}
				checkUnmatched(t, unmatched, []naming.Unmatched{{
					Path:   "Serie/" + tc.folder + "/01 - Titel.mp4",
					Reason: naming.ReasonNoSeasonFolder,
				}})

				return
			}

			if len(series.Seasons) != 1 {
				t.Fatalf("ParseSeries() returned %d seasons for %q, want 1", len(series.Seasons), tc.folder)
			}
			checkUnmatched(t, unmatched, nil)

			season := series.Seasons[0]
			if season.Number != tc.wantNumber {
				t.Errorf("ParsedSeason.Number = %d, want %d", season.Number, tc.wantNumber)
			}
			if season.FolderName != tc.folder {
				t.Errorf("ParsedSeason.FolderName = %q, want %q — the directory as it is on disk",
					season.FolderName, tc.folder)
			}
			if !equalPtr(season.Title, tc.wantTitle) {
				t.Errorf("ParsedSeason.Title = %s, want %s", showPtr(season.Title), showPtr(tc.wantTitle))
			}
		})
	}
}

// TestParseSeriesBareSeasonFoldersOff checks that without the opt-in a bare
// folder is declined exactly as it was before the shape existed. See scenario
// 2 in the file header.
func TestParseSeriesBareSeasonFoldersOff(t *testing.T) {
	t.Parallel()

	// Attributes checked: ParsedSeries.Seasons, Unmatched.Reason and
	// Unmatched.Path.
	files := []string{
		"01 - Anfang/01 - Titel.mp4",
		"02 - Ende/01 - Titel.mp4",
	}

	series, unmatched := naming.ParseSeries("Serie", files, false, naming.Override{})
	checkSeriesInvariants(t, files, series, unmatched)

	if len(series.Seasons) != 0 {
		t.Fatalf("ParseSeries() read %d seasons without the opt-in, want none — a library that "+
			"never asked for the bare form must index exactly as it did", len(series.Seasons))
	}
	checkUnmatched(t, unmatched, []naming.Unmatched{
		{Path: "Serie/01 - Anfang/01 - Titel.mp4", Reason: naming.ReasonNoSeasonFolder},
		{Path: "Serie/02 - Ende/01 - Titel.mp4", Reason: naming.ReasonNoSeasonFolder},
	})
}

// TestParseSeriesBareBesideExplicit checks that one word-form folder in a
// series turns every bare folder in it away. See scenario 3 in the file
// header.
func TestParseSeriesBareBesideExplicit(t *testing.T) {
	t.Parallel()

	// Attributes checked: ParsedSeries.Seasons by Number and FolderName,
	// Unmatched.Reason and Unmatched.Path.
	files := []string{
		"01 - Extras/01 - Making of.mp4",
		"02 - Zweite/01 - Titel.mp4",
		"Season 01/01 - Pilot.mp4",
		"Specials/01 - Weihnachten.mp4",
	}

	series, unmatched := naming.ParseSeries("Serie", files, false, bareOn)
	checkSeriesInvariants(t, files, series, unmatched)

	if len(series.Seasons) != 1 || series.Seasons[0].Number != 1 || series.Seasons[0].FolderName != "Season 01" {
		t.Fatalf("ParseSeries() = %+v, want Season 01 alone — an extras folder named like a bare "+
			"season must never compete with the word-form season beside it", series.Seasons)
	}
	checkUnmatched(t, unmatched, []naming.Unmatched{
		{Path: "Serie/01 - Extras/01 - Making of.mp4", Reason: naming.ReasonBareSeasonBesideExplicit},
		{Path: "Serie/02 - Zweite/01 - Titel.mp4", Reason: naming.ReasonBareSeasonBesideExplicit},
		{Path: "Serie/Specials/01 - Weihnachten.mp4", Reason: naming.ReasonNoSeasonFolder},
	})
}

// TestParseSeriesBareBesideNestedExplicit checks that a word-form folder turns
// the bare form away even when no file sits directly inside it. See scenario 3
// in the file header.
func TestParseSeriesBareBesideNestedExplicit(t *testing.T) {
	t.Parallel()

	// Attributes checked: ParsedSeries.Seasons, Unmatched.Reason and
	// Unmatched.Path.
	files := []string{
		"01 - Extras/01 - Making of.mp4",
		"Season 01/Disc 1/01 - Pilot.mp4",
	}

	series, unmatched := naming.ParseSeries("Serie", files, false, bareOn)
	checkSeriesInvariants(t, files, series, unmatched)

	if len(series.Seasons) != 0 {
		t.Fatalf("ParseSeries() = %+v, want no season — Season 01 is a word-form folder whether or "+
			"not a file sits directly in it, so 01 - Extras must not be read as season 1", series.Seasons)
	}
	checkUnmatched(t, unmatched, []naming.Unmatched{
		{Path: "Serie/01 - Extras/01 - Making of.mp4", Reason: naming.ReasonBareSeasonBesideExplicit},
		{Path: "Serie/Season 01/Disc 1/01 - Pilot.mp4", Reason: naming.ReasonNoSeasonFolder},
	})
}

// TestParseSeriesBareTruncated checks that a series whose file list may be
// incomplete withholds its bare seasons rather than reading them, since a
// word-form folder could be among the files it was not handed. See scenario 6
// in the file header.
func TestParseSeriesBareTruncated(t *testing.T) {
	t.Parallel()

	t.Run("an all-bare series withholds every bare season", func(t *testing.T) {
		// Attributes checked: ParsedSeries.Seasons, ParsedSeries.WithheldSeasons,
		// Unmatched.Reason and Unmatched.Path.
		t.Parallel()

		files := []string{
			"01 - Anfang/01 - Eins.mp4",
			"02 - Ende/05 - Fünf.mp4",
		}

		series, unmatched := naming.ParseSeries("Serie", files, true, bareOn)
		checkSeriesInvariants(t, files, series, unmatched)

		if len(series.Seasons) != 0 {
			t.Fatalf("ParseSeries() = %+v, want no season resolved — the cut-off files may hold a "+
				"Season folder that would turn every bare one away", series.Seasons)
		}
		if !slices.Equal(series.WithheldSeasons, []int{1, 2}) {
			t.Errorf("ParsedSeries.WithheldSeasons = %v, want [1 2] — withheld, so what an earlier "+
				"complete scan indexed is kept rather than churned", series.WithheldSeasons)
		}
		checkUnmatched(t, unmatched, []naming.Unmatched{
			{Path: "Serie/01 - Anfang/01 - Eins.mp4", Reason: naming.ReasonBareSeasonIncomplete},
			{Path: "Serie/02 - Ende/05 - Fünf.mp4", Reason: naming.ReasonBareSeasonIncomplete},
		})
	})

	t.Run("a word-form folder in the files handed in still decides", func(t *testing.T) {
		// Attributes checked: ParsedSeries.Seasons, ParsedSeries.WithheldSeasons,
		// Unmatched.Reason and Unmatched.Path.
		t.Parallel()

		files := []string{
			"01 - Extras/01 - Making of.mp4",
			"Season 01/01 - Pilot.mp4",
		}

		series, unmatched := naming.ParseSeries("Serie", files, true, bareOn)
		checkSeriesInvariants(t, files, series, unmatched)

		if len(series.Seasons) != 1 || series.Seasons[0].FolderName != "Season 01" {
			t.Fatalf("ParseSeries() = %+v, want Season 01 alone", series.Seasons)
		}
		if len(series.WithheldSeasons) != 0 {
			t.Errorf("ParsedSeries.WithheldSeasons = %v, want none — a word-form folder seen is "+
				"certain, so nothing is left to hold", series.WithheldSeasons)
		}
		checkUnmatched(t, unmatched, []naming.Unmatched{
			{Path: "Serie/01 - Extras/01 - Making of.mp4", Reason: naming.ReasonBareSeasonBesideExplicit},
		})
	})
}

// TestParseSeriesBareNumbering checks that a wholly bare series numbers and
// anchors the way a word-form one does. See scenario 4 in the file header.
func TestParseSeriesBareNumbering(t *testing.T) {
	t.Parallel()

	files := []string{
		"00 - Specials/01 - Weihnachten.mp4",
		"01 - Anfang/01 - Eins.mp4",
		"01 - Anfang/02 - Zwei.mp4",
		"01 - Anfang/03 - Drei.mp4",
		"01 - Anfang/04 - Vier.mp4",
		"02 - Ende/05 - Fünf.mp4",
		"02 - Ende/06 - Sechs.mp4",
	}

	series, unmatched := naming.ParseSeries("Serie", files, false, bareOn)
	checkSeriesInvariants(t, files, series, unmatched)
	checkUnmatched(t, unmatched, nil)

	type episode struct {
		number   int
		absolute string
	}
	type season struct {
		number   int
		title    string
		mode     library.NumberingMode
		episodes []episode
	}

	// Season 02 starts past MaxSeasonRelativeStart and past season 01's
	// highest, so it is absolute against an anchor that season 00 did not set.
	want := []season{
		{0, "Specials", library.NumberingSeasonRelative, []episode{{1, "nil"}}},
		{1, "Anfang", library.NumberingSeasonRelative, []episode{{1, "nil"}, {2, "nil"}, {3, "nil"}, {4, "nil"}}},
		{2, "Ende", library.NumberingAbsolute, []episode{{1, "5"}, {2, "6"}}},
	}

	// Attributes checked: every season's Number, Title and NumberingMode, and
	// every episode's EpisodeNumber and AbsoluteNumber.
	var got []season
	for _, s := range series.Seasons {
		var episodes []episode
		for _, e := range s.Episodes {
			episodes = append(episodes, episode{e.EpisodeNumber, showPtr(e.AbsoluteNumber)})
		}
		got = append(got, season{s.Number, showPtr(s.Title), s.NumberingMode, episodes})
	}

	if !slices.EqualFunc(got, want, func(a, b season) bool {
		return a.number == b.number && a.title == b.title && a.mode == b.mode && slices.Equal(a.episodes, b.episodes)
	}) {
		t.Errorf("ParseSeries() = %+v, want %+v — a bare season is a season like any other once read",
			got, want)
	}
}

// TestParseSeriesBareLookalikes checks that two bare folders claiming one
// number under titles that differ only by script are withheld rather than
// resolved. See scenario 5 in the file header.
func TestParseSeriesBareLookalikes(t *testing.T) {
	t.Parallel()

	// Attributes checked: ParsedSeries.Seasons, ParsedSeries.WithheldSeasons,
	// Unmatched.Reason and Unmatched.Path.
	files := []string{
		"01 - Anfang/01 - Titel.mp4",
		"01 - Anf" + cyrillicSmallA + "ng/01 - Titel.mp4",
	}

	series, unmatched := naming.ParseSeries("Serie", files, false, bareOn)
	checkSeriesInvariants(t, files, series, unmatched)

	if len(series.Seasons) != 0 {
		t.Fatalf("ParseSeries() resolved %+v, want season 1 withheld — the two folders draw alike",
			series.Seasons)
	}
	if !slices.Equal(series.WithheldSeasons, []int{1}) {
		t.Errorf("ParsedSeries.WithheldSeasons = %v, want [1]", series.WithheldSeasons)
	}
	for i, entry := range unmatched {
		if entry.Reason != naming.ReasonConfusableSeasonFolder {
			t.Errorf("Unmatched[%d] = %+v, want reason %q", i, entry, naming.ReasonConfusableSeasonFolder)
		}
	}
}
