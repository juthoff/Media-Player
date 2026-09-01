// Tests for numberingOverrides, the conversion that turns a configured
// per-library numbering-mode override into the shape internal/scanner reads.
//
// Placement note: this file is `package main`, which is forced rather than
// chosen — a main package cannot be imported, so an external test package in
// this directory could reach none of these functions. main_test.go records the
// same constraint for run, signingkey_test.go for the key file, and
// withoutpath_test.go for its own helper.
//
// A file of its own, and numbered from 1 rather than continuing main_test.go's
// sequence, for the reason withoutpath_test.go gives about itself: the subject
// there is run and what a whole server does on the way up, while this is one
// pure function over a config.Config, reached without a listener, an index or a
// data directory.
//
// What is worth testing in a nested loop is that the two key levels are the
// ones the reader on the other side looks up with. internal/scanner reads
// s.numberingOverrides[lib.Name][folder] and takes the zero Override for a
// miss, so a wrong key at either level is not a failure anywhere — it is an
// override that silently never applies, which is the same symptom as detection
// simply disagreeing with the household. Nothing else in this binary would
// notice: Config.Validate has already accepted the document, and the scanner
// cannot tell an override that matched nothing from one that was never
// configured.
//
// Scenarios:
//  1. a library with no overrides configured is absent from the map — checks:
//     the map's length, that the library's own name is not a key, and that the
//     lookup the scanner performs still yields the zero Override
//  2. each entry is keyed by library name and then by series folder name —
//     checks: Override.Series and Override.Seasons, by season number, for two
//     series under one library and one under another, including a series-wide
//     default with no seasons beneath it
//  3. a configuration with no libraries at all yields an empty map — checks:
//     the map's length and that it is not nil
//
// Out of scope:
//   - Which mode wins for a given season, which is internal/naming's own
//     subject: this function copies modes across without reading them.
//   - Whether the modes are legal at all. config.Validate refuses anything but
//     season-relative and absolute before run reaches this function, and
//     config_test.go tables every rejection.
package main

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestNumberingOverrides checks the conversion from configuration to the
// scanner's two-level map. See the file header for the scenario list.
func TestNumberingOverrides(t *testing.T) {
	t.Parallel()

	t.Run("a library with no overrides configured is absent from the map", func(t *testing.T) {
		// Attributes checked: the length of the returned map, the presence of
		// the library's name as a key, and the Override a scanner lookup for a
		// folder under it yields.
		t.Parallel()

		cfg := config.Config{Libraries: []config.Library{
			{Name: "Filme", Type: library.TypeMovie, Path: "/media/filme"},
			{Name: "Serien", Type: library.TypeSeries, Path: "/media/serien"},
		}}

		got := numberingOverrides(cfg)

		if len(got) != 0 {
			t.Errorf("numberingOverrides() = %v, want no entries — a root nobody configured an "+
				"override for has nothing to key", got)
		}

		// The lookup the scanner actually performs, spelled out: two levels of
		// map, both allowed to miss, yielding the zero Override that overrides
		// nothing. This is why an absent entry is a correct answer rather than a
		// gap the scanner has to guard against.
		if override := got["Serien"]["Irgendeine Serie"]; override.Series != "" || override.Seasons != nil {
			t.Errorf("the scanner's own lookup yielded %+v, want the zero Override — a missing "+
				"entry has to read as \"detect it\", since that is the only thing the scanner "+
				"does with one", override)
		}
	})

	t.Run("each entry is keyed by library name and then by series folder name", func(t *testing.T) {
		// Attributes checked: Override.Series and Override.Seasons, looked up
		// by library name and series folder name, for three series across two
		// libraries.
		t.Parallel()

		cfg := config.Config{Libraries: []config.Library{
			{
				Name: "Serien",
				Type: library.TypeSeries,
				Path: "/media/serien",
				NumberingOverrides: []config.SeriesNumberingOverride{
					{
						// The folder is the key, year and all: it is what the
						// scanner cuts out of a path, not the title the parser
						// derives from it.
						Series: "Dark (2017)",
						Mode:   library.NumberingAbsolute,
						Seasons: []config.SeasonNumberingOverride{
							{Number: 0, Mode: library.NumberingSeasonRelative},
							{Number: 3, Mode: library.NumberingSeasonRelative},
						},
					},
					{
						// A series-wide default and nothing below it, which is
						// the ordinary shape: the seasons map is empty rather
						// than absent, and every season falls through to Series.
						Series: "Der Tatortreiniger",
						Mode:   library.NumberingSeasonRelative,
					},
				},
			},
			{
				Name: "Kinderserien",
				Type: library.TypeSeries,
				Path: "/media/kinderserien",
				NumberingOverrides: []config.SeriesNumberingOverride{
					{
						// The same folder name as no other entry here, but the
						// same season number as the first library's: both are
						// scoped by the key above them.
						Series:  "Die Sendung mit der Maus",
						Seasons: []config.SeasonNumberingOverride{{Number: 3, Mode: library.NumberingAbsolute}},
					},
				},
			},
		}}

		got := numberingOverrides(cfg)

		if len(got) != 2 {
			t.Fatalf("numberingOverrides() = %v, want an entry for each of the two configured "+
				"roots", got)
		}

		checkOverride(t, got, "Serien", "Dark (2017)", naming.Override{
			Series: library.NumberingAbsolute,
			Seasons: map[int]library.NumberingMode{
				0: library.NumberingSeasonRelative,
				3: library.NumberingSeasonRelative,
			},
		})
		checkOverride(t, got, "Serien", "Der Tatortreiniger", naming.Override{
			Series:  library.NumberingSeasonRelative,
			Seasons: map[int]library.NumberingMode{},
		})
		checkOverride(t, got, "Kinderserien", "Die Sendung mit der Maus", naming.Override{
			Seasons: map[int]library.NumberingMode{3: library.NumberingAbsolute},
		})
	})

	t.Run("a configuration with no libraries at all yields an empty map", func(t *testing.T) {
		// Attributes checked: the length of the returned map and that it is
		// not nil.
		t.Parallel()

		got := numberingOverrides(config.Config{})

		if got == nil {
			t.Error("numberingOverrides() = nil, want an empty map — the scanner indexes into " +
				"this value, and a nil map reading as \"no overrides\" is a property of the " +
				"language rather than of this function")
		}
		if len(got) != 0 {
			t.Errorf("numberingOverrides() = %v, want no entries", got)
		}
	})
}

// checkOverride compares one converted entry against what a series was
// configured with, reporting each disagreement separately.
//
// It looks the entry up the way internal/scanner does — library name, then
// series folder name — rather than ranging over the map, because the keys are
// half of what this conversion is: an Override under a key nothing looks up is
// indistinguishable from no override at all.
func checkOverride(
	t *testing.T,
	got map[string]map[string]naming.Override,
	libraryName, folderName string,
	want naming.Override,
) {
	t.Helper()

	override, configured := got[libraryName][folderName]
	if !configured {
		t.Errorf("no override under [%q][%q] — the scanner looks one up by library name and "+
			"series folder name, so an entry under any other key never applies to anything",
			libraryName, folderName)
		return
	}

	if override.Series != want.Series {
		t.Errorf("[%q][%q].Series = %q, want %q — this is the mode every season the entry does "+
			"not name takes", libraryName, folderName, override.Series, want.Series)
	}

	if len(override.Seasons) != len(want.Seasons) {
		t.Errorf("[%q][%q].Seasons = %v, want %v", libraryName, folderName,
			override.Seasons, want.Seasons)
		return
	}
	for number, wantMode := range want.Seasons {
		gotMode, named := override.Seasons[number]
		if !named {
			t.Errorf("[%q][%q].Seasons has no entry for season %d — a season list is keyed by "+
				"the season's own number, which is what the parser looks it up by",
				libraryName, folderName, number)
			continue
		}
		if gotMode != wantMode {
			t.Errorf("[%q][%q].Seasons[%d] = %q, want %q", libraryName, folderName,
				number, gotMode, wantMode)
		}
	}
}
