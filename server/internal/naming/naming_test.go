// Tests for internal/naming.ParseMovie, and the helpers the other external test
// files in this package share.
//
// The package is pure: it takes path strings and returns values, touches no
// filesystem, reads no configuration and holds no clock. So every fixture here
// is a string literal in the table that uses it — there is no testdata
// directory, nothing is staged, and a case is readable end to end without
// looking anywhere else. That is the benefit the scanner bought by handing the
// parsing to a separate package, and testing it this way is what banks it.
//
// Package naming_test: ParseMovie, ParseSeries, the result types and the Reason
// constants are the entire surface, and asserting from outside proves the
// scanner can use them the way it will. Nothing unexported is reached for.
//
// Neither entry point returns an error, so a case asserts on one of two answers
// rather than on a value plus a failure: a ParsedMovie, or an Unmatched saying
// why the path could not be placed. Every case below says which of the two it
// expects.
//
// Scenarios:
//  1. a film whose name carries a bracketed year — checks: ParsedMovie.Title,
//     ParsedMovie.Year, and that no Unmatched came back with it
//  2. a bare trailing number is never read as a year — checks:
//     ParsedMovie.Title, ParsedMovie.Year
//  3. a name that is already spaced is left alone, nothing is stripped as a
//     release tag, and a trailing dot-segment that is not an extension is kept —
//     checks: ParsedMovie.Title, ParsedMovie.Year
//  4. a bracketed year lifted out of the middle of a name leaves no gap behind —
//     checks: ParsedMovie.Title, ParsedMovie.Year
//  5. a name that leaves no title behind — checks: Unmatched.Reason,
//     Unmatched.Path, ParsedMovie.Title
//  6. a path that is not below the library root — checks: Unmatched.Reason,
//     Unmatched.Path being empty rather than a piece of a mount point,
//     ParsedMovie.Title
//
// Out of scope:
//   - ParseSeries, which season_test.go drives for the folder shapes and the
//     reasons, and numbering_test.go for the numbering rules.
//   - The walk that produces these paths, which is the scanner's: this package
//     is handed strings and never looks at a disk.
//   - MaxSeasonRelativeStart as a number. numbering_test.go asserts the
//     behaviour at the threshold by deriving its cases from the constant, which
//     is the part of it that can actually be wrong.
package naming_test

import (
	"fmt"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// ptr returns a pointer to v. A release year and an absolute episode number are
// pointers because their absence is a fact this package reports, so building an
// expected result otherwise needs a named variable per field.
func ptr[T any](v T) *T { return &v }

// equalPtr reports whether two optional values agree, counting nil as a value:
// the difference between "the name carried no year" and "the name carried a
// year" is exactly what these fields exist to carry.
func equalPtr[T comparable](got, want *T) bool {
	switch {
	case got == nil && want == nil:
		return true
	case got == nil || want == nil:
		return false
	}

	return *got == *want
}

// showPtr renders an optional value for a failure message.
func showPtr[T any](p *T) string {
	if p == nil {
		return "nil"
	}

	return fmt.Sprintf("%v", *p)
}

// checkUnmatched compares a scan report against an expectation entry by entry,
// order included: the order is part of what ParseSeries promises, and an entry
// in the wrong place is one a person reading the report attributes to another
// file.
func checkUnmatched(t *testing.T, got, want []naming.Unmatched) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("ParseSeries() reported %d unmatched files %v, want %d %v — a file that is "+
			"neither indexed nor reported is one the household never finds out about",
			len(got), got, len(want), want)
	}

	for i := range want {
		if got[i].Path != want[i].Path {
			t.Errorf("Unmatched[%d].Path = %q, want %q — the report is ordered by path, and a "+
				"path in the wrong place is one a person cannot find the file from",
				i, got[i].Path, want[i].Path)
		}
		if got[i].Reason != want[i].Reason {
			t.Errorf("Unmatched[%d].Reason = %q, want %q — the reason is persisted and served to "+
				"clients, so a wrong one tells the household to fix the wrong thing",
				i, got[i].Reason, want[i].Reason)
		}
	}
}

// checkSeriesInvariants asserts what ParseSeries promises for every input,
// whatever the scenario it is called from is about: nothing is dropped, no empty
// season is emitted, and everything comes back in the documented order.
//
// It is called from every scenario that runs ParseSeries, so that a rule
// adjusted in one place cannot quietly break the ordering or lose a path
// somewhere else.
func checkSeriesInvariants(t *testing.T, in []string, series naming.ParsedSeries, unmatched []naming.Unmatched) {
	t.Helper()

	placed := 0
	for i, season := range series.Seasons {
		placed += len(season.Episodes)

		if len(season.Episodes) == 0 {
			t.Errorf("season %d came back with no episodes — a season folder that yielded nothing "+
				"is not emitted at all, so an empty one is a row nothing can be shown under",
				season.Number)
		}
		if i > 0 && series.Seasons[i-1].Number >= season.Number {
			t.Errorf("Seasons[%d].Number = %d follows %d — seasons come back ascending however the "+
				"caller walked the disk, and any other order is one the anchor chain was not "+
				"resolved in", i, season.Number, series.Seasons[i-1].Number)
		}

		for j, episode := range season.Episodes {
			if episode.Path == "" {
				t.Errorf("season %d episode %d came back with an empty Path — the scanner keys a "+
					"media_file row by it, so an empty one reconciles with nothing",
					season.Number, episode.EpisodeNumber)
			}
			if j > 0 && season.Episodes[j-1].EpisodeNumber >= episode.EpisodeNumber {
				t.Errorf("season %d Episodes[%d].EpisodeNumber = %d follows %d — a season's episodes "+
					"come back ascending, which is the order they are watched in",
					season.Number, j, episode.EpisodeNumber, season.Episodes[j-1].EpisodeNumber)
			}
		}
	}

	for i, entry := range unmatched {
		if i > 0 && unmatched[i-1].Path > entry.Path {
			t.Errorf("Unmatched[%d].Path = %q follows %q — the scan report is ordered by path, and "+
				"an unordered one is a list nobody can scan", i, entry.Path, unmatched[i-1].Path)
		}
	}

	if got, want := placed+len(unmatched), len(in); got != want {
		t.Errorf("ParseSeries() accounted for %d of the %d paths handed in (%d indexed, %d "+
			"reported), want all of them — a path that comes back neither way vanishes from the "+
			"library with nothing to notice it", got, want, placed, len(unmatched))
	}
}

// checkParsedSeries compares a whole series tree field by field, so that one
// wrong field does not hide the rest. It is what the full-shape scenario asserts
// with and what the determinism scenario compares two runs by.
func checkParsedSeries(t *testing.T, got, want naming.ParsedSeries) {
	t.Helper()

	if got.FolderName != want.FolderName {
		t.Errorf("ParsedSeries.FolderName = %q, want %q — the folder is the series' natural key, "+
			"so a different one is a different series", got.FolderName, want.FolderName)
	}
	if got.Title != want.Title {
		t.Errorf("ParsedSeries.Title = %q, want %q — the title is the whole of what the index "+
			"knows about a series beyond its files", got.Title, want.Title)
	}
	if !equalPtr(got.Year, want.Year) {
		t.Errorf("ParsedSeries.Year = %s, want %s — a year invented from a title renames the "+
			"series on every scan", showPtr(got.Year), showPtr(want.Year))
	}

	if len(got.Seasons) != len(want.Seasons) {
		t.Fatalf("ParsedSeries.Seasons has %d entries, want %d — a season folder that yields "+
			"episodes has to be emitted, and one that yields none must not be",
			len(got.Seasons), len(want.Seasons))
	}

	for i := range want.Seasons {
		checkParsedSeason(t, got.Seasons[i], want.Seasons[i])
	}
}

// checkParsedSeason compares one season and every episode below it.
func checkParsedSeason(t *testing.T, got, want naming.ParsedSeason) {
	t.Helper()

	if got.Number != want.Number {
		t.Errorf("ParsedSeason.Number = %d, want %d — the number comes from the folder and nothing "+
			"in a filename overrides it", got.Number, want.Number)
	}
	if got.FolderName != want.FolderName {
		t.Errorf("season %d FolderName = %q, want %q — it is the directory as it is on disk, which "+
			"is what a person has to rename to fix anything", want.Number, got.FolderName, want.FolderName)
	}
	if !equalPtr(got.Title, want.Title) {
		t.Errorf("season %d Title = %s, want %s — whatever the folder carried beyond the number is "+
			"the only season title there is", want.Number, showPtr(got.Title), showPtr(want.Title))
	}
	if got.NumberingMode != want.NumberingMode {
		t.Errorf("season %d NumberingMode = %q, want %q — the mode is stored per season and says "+
			"how every number below it was read, so a wrong one renumbers the whole folder",
			want.Number, got.NumberingMode, want.NumberingMode)
	}

	if len(got.Episodes) != len(want.Episodes) {
		t.Fatalf("season %d has %d episodes, want %d — every file that yielded a number is indexed "+
			"and every one that did not is reported", want.Number, len(got.Episodes), len(want.Episodes))
	}

	for i := range want.Episodes {
		checkParsedEpisode(t, got.Episodes[i], want.Episodes[i])
	}
}

// checkParsedEpisode compares one episode field by field.
func checkParsedEpisode(t *testing.T, got, want naming.ParsedEpisode) {
	t.Helper()

	if got.Path != want.Path {
		t.Errorf("ParsedEpisode.Path = %q, want %q — the path is the scanner's key back to a "+
			"media_file row, so a wrong one attaches the episode to another file", got.Path, want.Path)
	}
	if got.SeasonNumber != want.SeasonNumber {
		t.Errorf("episode %q SeasonNumber = %d, want %d — an episode read on its own has to say "+
			"which season it belongs to", want.Path, got.SeasonNumber, want.SeasonNumber)
	}
	if got.EpisodeNumber != want.EpisodeNumber {
		t.Errorf("episode %q EpisodeNumber = %d, want %d — it is what the index stores and what a "+
			"client orders a season by", want.Path, got.EpisodeNumber, want.EpisodeNumber)
	}
	if !equalPtr(got.AbsoluteNumber, want.AbsoluteNumber) {
		t.Errorf("episode %q AbsoluteNumber = %s, want %s — it is kept only for an absolute season, "+
			"and it is the only record of the number the file actually carried",
			want.Path, showPtr(got.AbsoluteNumber), showPtr(want.AbsoluteNumber))
	}
	if got.Title != want.Title {
		t.Errorf("episode %q Title = %q, want %q — nothing is synthesised from the number, so the "+
			"title is whatever the household wrote or nothing at all", want.Path, got.Title, want.Title)
	}
}

// TestParseMovie checks the film half of the package: one path in, either a
// title and an optional year or a reason it could not be placed. See the file
// header for the scenario list.
func TestParseMovie(t *testing.T) {
	t.Parallel()

	t.Run("a film whose name carries a bracketed year", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				name: "a year in round brackets, which is the spelling the library uses",
				path: "Blade Runner (1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "a year in square brackets",
				path: "Blade Runner [1982].mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "a dotted name, whose separator is the dot rather than the space",
				path: "Blade.Runner.(1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "an underscored name, repaired the same way",
				path: "Blade_Runner_(1982).mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "a year written in front of the title",
				path: "(1982) Blade Runner.mkv",
				want: "Blade Runner",
				year: ptr(1982),
			},
			{
				name: "two bracketed years, of which the last one wins",
				path: "2001 (Remaster) (1968).mkv",
				want: "2001 (Remaster)",
				year: ptr(1968),
			},
			{
				name: "the earliest year a film can carry",
				path: "Roundhay Garden Scene (1888).mp4",
				want: "Roundhay Garden Scene",
				year: ptr(1888),
			},
			{
				name: "the latest year this parser accepts",
				path: "Zukunftsfilm (2999).mp4",
				want: "Zukunftsfilm",
				year: ptr(2999),
			},
			{
				name: "a German title with no year at all",
				path: "Der Räuber Hotzenplotz.mp4",
				want: "Der Räuber Hotzenplotz",
				year: nil,
			},
			{
				name: "a file with no extension, which is indexed on the caller's say-so",
				path: "Nosferatu (1922)",
				want: "Nosferatu",
				year: ptr(1922),
			},
			{
				name: "a film below a subdirectory of the movie root",
				path: "Klassiker/Metropolis (1927).mp4",
				want: "Metropolis",
				year: ptr(1927),
			},
			{
				// A movie root holds files, so the containing folder is never
				// reached for. Naming the folder well does not rescue a file
				// named badly, which is the documented cost of that choice.
				name: "a film whose folder carries the year its own name does not",
				path: "Blade Runner (1982)/movie.mp4",
				want: "movie",
				year: nil,
			},
			{
				name: "a path that needs cleaning but stays below the root",
				path: "Klassiker/Neu/../Metropolis (1927).mp4",
				want: "Metropolis",
				year: ptr(1927),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year, and
				// that no Unmatched came back alongside them.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film — a name this package can "+
						"read has to be indexed rather than sent to the scan report",
						tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — the title is the whole of what the "+
						"index knows about a film, so a wrong one is a film nobody can find",
						movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s — a year read out of the wrong digits "+
						"is a film relabelled on every scan", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a bare trailing number is never read as a year", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// The deliberate half of the rule: reading the trailing number
				// as a year gets this film wrong on every single scan.
				name: "a title that ends in a year-shaped number",
				path: "Blade Runner 2049.mkv",
				want: "Blade Runner 2049",
				year: nil,
			},
			{
				name: "a title that is nothing but a year-shaped number",
				path: "1917.mkv",
				want: "1917",
				year: nil,
			},
			{
				name: "a dotted scene name whose year is not bracketed",
				path: "Der.Untergang.2004.GERMAN.mkv",
				want: "Der Untergang 2004 GERMAN",
				year: nil,
			},
			{
				name: "a bracketed number from before the oldest surviving film",
				path: "Fundstück (1887).mp4",
				want: "Fundstück (1887)",
				year: nil,
			},
			{
				name: "a bracketed number past the last year this parser accepts",
				path: "Fundstück (3000).mp4",
				want: "Fundstück (3000)",
				year: nil,
			},
			{
				name: "a bracketed two-digit number, which is as likely a disc number",
				path: "Konzert (82).mp4",
				want: "Konzert (82)",
				year: nil,
			},
			{
				name: "a bracketed run of five digits",
				path: "Messung (19825).mp4",
				want: "Messung (19825)",
				year: nil,
			},
			{
				// Lifting the year out would leave no title, and a film indexed
				// under a blank is one nothing can be shown for.
				name: "a name that is nothing but a bracketed year, which keeps it as the title",
				path: "(1982).mp4",
				want: "(1982)",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — a number lifted out of a title is a "+
						"film renamed to something its own household would not recognise",
						movie.Title, tc.want)
				}
				if movie.Year != nil {
					t.Errorf("ParsedMovie.Year = %s, want nil — only a bracketed year counts, "+
						"because a trailing four-digit token is as likely part of the title",
						showPtr(movie.Year))
				}
			})
		}
	})

	t.Run("a name that is already spaced is left alone, and no release tag is stripped", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				// The guard that makes the dot rule safe: this name's dots and
				// underscores are punctuation the household meant.
				name: "a name that already has spaces keeps its dots and underscores",
				path: "Mr. Robot - 01_extended.mp4",
				want: "Mr. Robot - 01_extended",
				year: nil,
			},
			{
				name: "release tags are part of the title rather than noise to remove",
				path: "Film.1080p.x264.GERMAN.mkv",
				want: "Film 1080p x264 GERMAN",
				year: nil,
			},
			{
				name: "runs of whitespace are collapsed and the ends trimmed",
				path: "  Doppelte   Leerzeichen  .mkv",
				want: "Doppelte Leerzeichen",
				year: nil,
			},
			{
				// An accepted cost of repairing dotted names: an abbreviation
				// written without spaces cannot be told from a dotted title.
				name: "an abbreviation written with dots and no spaces is spaced out",
				path: "S.W.A.T..mkv",
				want: "S W A T",
				year: nil,
			},
			{
				name: "a colon inside a title survives, being trimmed only at the ends",
				path: "Solaris: Der Planet.mp4",
				want: "Solaris: Der Planet",
				year: nil,
			},
			{
				// A trailing dot-segment is only an extension when it is short
				// and unspaced. Without that bound this name loses its surname,
				// and no parser can tell an extension from a title by position.
				name: "a dot followed by a space, which is punctuation rather than an extension",
				path: "Mr. Robot",
				want: "Mr. Robot",
				year: nil,
			},
			{
				name: "a trailing dot-segment too long to be an extension",
				path: "Der Film.dokumentation",
				want: "Der Film.dokumentation",
				year: nil,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — an allowlist of tags to strip is a "+
						"list that is never finished, and a wrong entry mutilates a real title",
						movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a bracketed year lifted out of the middle of a name leaves no gap behind", func(t *testing.T) {
		t.Parallel()

		// The ordinary name carries its year last, where whatever the removal
		// leaves is trimmed off the end and nothing shows. These are the names
		// where it is not last: the year is replaced by a space and sits between
		// two it was already surrounded by, and only a second collapse after the
		// removal keeps that out of a string clients render as a display title.
		tests := []struct {
			name string
			path string
			want string
			year *int
		}{
			{
				name: "a year between the title and an edition",
				path: "Film (1982) Directors Cut.mkv",
				want: "Film Directors Cut",
				year: ptr(1982),
			},
			{
				name: "a dotted scene name whose bracketed year sits in the middle",
				path: "Der.Untergang.(2004).GERMAN.mkv",
				want: "Der Untergang GERMAN",
				year: ptr(2004),
			},
			{
				name: "a bracketed year followed by another bracketed word",
				path: "Film [1982] (Extended).mkv",
				want: "Film (Extended)",
				year: ptr(1982),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ParsedMovie.Title, ParsedMovie.Year.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched != nil {
					t.Fatalf("ParseMovie(%q) reported %q, want a film", tc.path, unmatched.Reason)
				}
				if movie.Title != tc.want {
					t.Errorf("ParsedMovie.Title = %q, want %q — the title is served as it is stored, "+
						"so whatever whitespace it comes out with is what a client renders",
						movie.Title, tc.want)
				}
				if !equalPtr(movie.Year, tc.year) {
					t.Errorf("ParsedMovie.Year = %s, want %s", showPtr(movie.Year), showPtr(tc.year))
				}
			})
		}
	})

	t.Run("a name that leaves no title behind is reported instead of yielding a film", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name     string
			path     string
			wantPath string
		}{
			{
				name:     "a name that is nothing but an extension",
				path:     ".mp4",
				wantPath: ".mp4",
			},
			{
				name:     "a name that is nothing but an extension, below a subdirectory",
				path:     "Extras/.mkv",
				wantPath: "Extras/.mkv",
			},
			{
				name:     "a name that is nothing but separators",
				path:     " - .mp4",
				wantPath: " - .mp4",
			},
			{
				name:     "a name of separators with nothing between them",
				path:     "- -.mp4",
				wantPath: "- -.mp4",
			},
			{
				name:     "a name whose dots and underscores tidy away to nothing",
				path:     "._.mkv",
				wantPath: "._.mkv",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Unmatched.Reason, Unmatched.Path, and that
				// ParsedMovie came back with no title.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched == nil {
					t.Fatalf("ParseMovie(%q) = %+v, want it reported — a film indexed under a blank "+
						"title is one no client can render a row for", tc.path, movie)
				}
				if unmatched.Reason != naming.ReasonNoTitle {
					t.Errorf("Unmatched.Reason = %q, want %q — the reason is what tells the "+
						"household which file to rename", unmatched.Reason, naming.ReasonNoTitle)
				}
				if unmatched.Path != tc.wantPath {
					t.Errorf("Unmatched.Path = %q, want %q — the path relative to the library root "+
						"is how a person finds the file the report is about",
						unmatched.Path, tc.wantPath)
				}
				if movie.Title != "" {
					t.Errorf("ParsedMovie.Title = %q, want the zero value — exactly one of the two "+
						"results is meaningful, and a caller reading both would index this file "+
						"twice", movie.Title)
				}
			})
		}
	})

	t.Run("a path that is not below the library root is refused rather than repaired", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
		}{
			{
				name: "an absolute path, which is what a mount point reaches",
				path: "/mnt/media/Filme/Blade Runner (1982).mkv",
			},
			{
				name: "a path climbing out of the root",
				path: "../Blade Runner (1982).mkv",
			},
			{
				name: "a path that climbs out and back in again",
				path: "../Filme/Blade Runner (1982).mkv",
			},
			{
				name: "the parent directory on its own",
				path: "..",
			},
			{
				name: "a path whose cleaning cancels out to the root itself",
				path: "Filme/..",
			},
			{
				name: "the root itself",
				path: ".",
			},
			{
				name: "the empty string, which is what an unset field reads as",
				path: "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Unmatched.Reason, Unmatched.Path being
				// empty, and that ParsedMovie came back with no title.
				t.Parallel()

				movie, unmatched := naming.ParseMovie(tc.path)
				if unmatched == nil {
					t.Fatalf("ParseMovie(%q) = %+v, want it refused — a path that is not below the "+
						"library root is one the index must not be able to reach", tc.path, movie)
				}
				if unmatched.Reason != naming.ReasonPathNotRelative {
					t.Errorf("Unmatched.Reason = %q, want %q",
						unmatched.Reason, naming.ReasonPathNotRelative)
				}
				if unmatched.Path != "" {
					t.Errorf("Unmatched.Path = %q, want the empty string — not even the base name "+
						"is kept, because any part of a path like this is a piece of a mount point "+
						"in a row that is served to clients, and the reason already says what "+
						"happened", unmatched.Path)
				}
				if movie.Title != "" {
					t.Errorf("ParsedMovie.Title = %q, want the zero value", movie.Title)
				}
			})
		}
	})
}
