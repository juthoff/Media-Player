// Tests for seasonFolderOf, the one filter claimSeasonFolders and groupBySeason
// share (#407), and for the seasonPath it returns.
//
// Package naming, not naming_test, because the contract asserted here is not
// observable through ParseSeries in full. groupBySeason turns a refusal into an
// Unmatched carrying only the reason and, for ReasonNoSeasonFolder, cleaned —
// so season_test.go and numbering_test.go already pin those two end to end. What
// no caller reads is the rest of the documented refusal: that a
// ReasonPathNotRelative refusal carries a zero seasonPath, that a
// ReasonNoSeasonFolder refusal carries cleaned and nothing else, and that the
// reason is "" on success. A future caller reading folderName or number off a
// refusal would get a partial answer the doc promises is not there; this file
// is what keeps that promise.
//
// Scenarios:
//  1. a path that does not clean as relative is refused with nothing set —
//     checks: the returned seasonPath (every field zero), the reason
//     (ReasonPathNotRelative) and ok, over the empty path, an absolute path,
//     ".", "..", a climb out with "../", and an interior ".." that climbs past
//     the series folder
//  2. a path with no season folder directly above its file is refused with only
//     cleaned set — checks: seasonPath.cleaned, every other seasonPath field
//     being zero, the reason (ReasonNoSeasonFolder) and ok, over a file loose in
//     the series folder, one buried a folder deeper, a folder that is not a
//     season word, a season word with no digits, a season number past
//     maxSeasonDigits, a season folder cleaned away by an interior "..", and a
//     non-season folder written with "./" and a doubled slash, which comes back
//     cleaned
//  3. a file directly inside a season folder is read in full — checks: every
//     seasonPath field (cleaned, folderName, fileName, number, title, and bare,
//     which stays false), the reason being "" and ok, over a German folder
//     with no title, an English one carrying a title, season zero, a padded
//     number, a folder name padded with whitespace, which is kept as written, a
//     path written with "./" and a doubled slash, which comes back cleaned,
//     non-ASCII folder and file names, and a file name yielding no episode
//     number, which this filter does not judge
//  4. allowBare decides whether a bare-number folder is a season (#613) —
//     checks: every seasonPath field, bare included, and ok, over a bare folder
//     with the shape allowed and not allowed, and a word-form folder with it
//     allowed, which is not marked bare
//
// Out of scope: anchorsNext and writtenNumber, the other two #407 helpers.
// Both are fully observable through ParseSeries — season zero and a truncated
// call not anchoring, and a withheld season anchoring from the numbers written
// on its files, are rows in numbering_test.go — so a direct test would only
// repeat those rows one level down. How groupBySeason reports each refusal is
// asserted end to end there too.
package naming

import (
	"fmt"
	"reflect"
	"testing"
)

// TestSeasonFolderOfRefusesNonRelative pins the first refusal: a path
// cleanRelative refuses never got far enough to have a cleaned form, so
// nothing of it may come back. See scenario 1 in the file header.
func TestSeasonFolderOfRefusesNonRelative(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		filePath string
	}{
		{name: "the empty path", filePath: ""},
		{name: "an absolute path", filePath: "/media/Serien/Dark/Staffel 01/01 - Geheimnisse.mp4"},
		{name: "the series folder itself", filePath: "."},
		{name: "the folder above the series", filePath: ".."},
		{name: "a climb out of the series folder", filePath: "../Other/Staffel 01/01.mp4"},
		{
			// Lexically below the series folder until it is cleaned, which is
			// why the refusal has to be judged on the cleaned form.
			name:     "an interior .. that climbs past the series folder",
			filePath: "Staffel 01/../../01.mp4",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned seasonPath (every field zero),
			// the reason and ok.
			t.Parallel()

			got, reason, ok := seasonFolderOf(tc.filePath, false)
			if ok {
				t.Fatalf("seasonFolderOf(%q) ok = true with %s, want a refusal — the path is not "+
					"below the series folder", tc.filePath, describeSeasonPath(got))
			}
			if reason != ReasonPathNotRelative {
				t.Errorf("seasonFolderOf(%q) reason = %q, want %q", tc.filePath, reason,
					ReasonPathNotRelative)
			}
			if !sameSeasonPath(got, seasonPath{}) {
				t.Errorf("seasonFolderOf(%q) returned %s alongside ReasonPathNotRelative, want the "+
					"zero seasonPath — a path that never cleaned has no piece safe to report, which "+
					"is why groupBySeason reports it with no path at all (#54)",
					tc.filePath, describeSeasonPath(got))
			}
		})
	}
}

// TestSeasonFolderOfRefusesNoSeasonFolder pins the second refusal: the path
// cleaned, so cleaned is set for the caller to report it at, and nothing else
// is, since no season folder was found to fill the rest from. See scenario 2
// in the file header.
func TestSeasonFolderOfRefusesNoSeasonFolder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		filePath    string
		wantCleaned string
	}{
		{
			name:        "a file loose in the series folder",
			filePath:    "01 - Pilot.mp4",
			wantCleaned: "01 - Pilot.mp4",
		},
		{
			name:        "a file buried a folder below the season",
			filePath:    "Season 01/Extras/01 - Making of.mp4",
			wantCleaned: "Season 01/Extras/01 - Making of.mp4",
		},
		{
			name:        "a folder that is not a season word",
			filePath:    "Specials/01 - Weihnachten.mp4",
			wantCleaned: "Specials/01 - Weihnachten.mp4",
		},
		{
			name:        "a season word with no digits after it",
			filePath:    "Staffel Eins/01 - Titel.mp4",
			wantCleaned: "Staffel Eins/01 - Titel.mp4",
		},
		{
			// The shape check passes; parseSeasonFolder, seasonFolderOf's third
			// check, refuses it: five significant digits exceed maxSeasonDigits.
			name:        "a season number past maxSeasonDigits",
			filePath:    "Season 12345/01 - Pilot.mp4",
			wantCleaned: "Season 12345/01 - Pilot.mp4",
		},
		{
			// Written with a season folder, but cleaning takes it away: the
			// shape is judged on the cleaned path, and cleaned reports that.
			name:        "a season folder cleaned away by an interior ..",
			filePath:    "Staffel 01/../01 - Titel.mp4",
			wantCleaned: "01 - Titel.mp4",
		},
		{
			name:        "a non-season folder written untidily",
			filePath:    "./Bonus//01 - Interview.mp4",
			wantCleaned: "Bonus/01 - Interview.mp4",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: seasonPath.cleaned, every other seasonPath
			// field being zero, the reason and ok.
			t.Parallel()

			got, reason, ok := seasonFolderOf(tc.filePath, false)
			if ok {
				t.Fatalf("seasonFolderOf(%q) ok = true with %s, want a refusal — there is no "+
					"season folder directly above the file", tc.filePath, describeSeasonPath(got))
			}
			if reason != ReasonNoSeasonFolder {
				t.Errorf("seasonFolderOf(%q) reason = %q, want %q", tc.filePath, reason,
					ReasonNoSeasonFolder)
			}

			want := seasonPath{cleaned: tc.wantCleaned}
			if !sameSeasonPath(got, want) {
				t.Errorf("seasonFolderOf(%q) returned %s, want %s — a ReasonNoSeasonFolder "+
					"refusal carries the cleaned path to report it at and nothing else, so no "+
					"caller can mistake a half-read folder for a season", tc.filePath,
					describeSeasonPath(got), describeSeasonPath(want))
			}
		})
	}
}

// TestSeasonFolderOfAccepts pins the success shape: every field filled from the
// one cleaned path, and no reason. See scenario 3 in the file header.
func TestSeasonFolderOfAccepts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		filePath string
		want     seasonPath
	}{
		{
			name:     "a German season folder with no title",
			filePath: "Staffel 01/01 - Geheimnisse.mp4",
			want: seasonPath{
				cleaned:    "Staffel 01/01 - Geheimnisse.mp4",
				folderName: "Staffel 01",
				fileName:   "01 - Geheimnisse.mp4",
				number:     1,
			},
		},
		{
			name:     "an English season folder carrying a title",
			filePath: "Season 2 extras/03 - Interview.mkv",
			want: seasonPath{
				cleaned:    "Season 2 extras/03 - Interview.mkv",
				folderName: "Season 2 extras",
				fileName:   "03 - Interview.mkv",
				number:     2,
				title:      stringPointer("extras"),
			},
		},
		{
			// Season zero is a season: the filter accepts it, and leaving it
			// out of the anchor chain is ParseSeries' rule, not this one's.
			name:     "season zero",
			filePath: "Season 0/01 - Pilot (unaired).mp4",
			want: seasonPath{
				cleaned:    "Season 0/01 - Pilot (unaired).mp4",
				folderName: "Season 0",
				fileName:   "01 - Pilot (unaired).mp4",
				number:     0,
			},
		},
		{
			name:     "a padded season number",
			filePath: "Staffel 0012/01.mp4",
			want: seasonPath{
				cleaned:    "Staffel 0012/01.mp4",
				folderName: "Staffel 0012",
				fileName:   "01.mp4",
				number:     12,
			},
		},
		{
			// parseSeasonFolder trims before it reads, but folderName is the
			// name as written: claimSeasonFolders tells folders apart by it,
			// and " Season 01 " beside "Season 01" is two folders on the share.
			name:     "a folder name padded with whitespace",
			filePath: " Season 01 /01 - Pilot.mp4",
			want: seasonPath{
				cleaned:    " Season 01 /01 - Pilot.mp4",
				folderName: " Season 01 ",
				fileName:   "01 - Pilot.mp4",
				number:     1,
			},
		},
		{
			name:     "a path written untidily",
			filePath: "./Season 03//07 - Finale.mp4",
			want: seasonPath{
				cleaned:    "Season 03/07 - Finale.mp4",
				folderName: "Season 03",
				fileName:   "07 - Finale.mp4",
				number:     3,
			},
		},
		{
			name:     "non-ASCII folder and file names",
			filePath: "Staffel 02 Rückkehr/04 - Lügen und Ängste.mp4",
			want: seasonPath{
				cleaned:    "Staffel 02 Rückkehr/04 - Lügen und Ängste.mp4",
				folderName: "Staffel 02 Rückkehr",
				fileName:   "04 - Lügen und Ängste.mp4",
				number:     2,
				title:      stringPointer("Rückkehr"),
			},
		},
		{
			// The filter reads the folder, not the file: a name yielding no
			// episode number is still inside a season folder, and it is
			// groupBySeason, through writtenNumber, that reports it.
			name:     "a file name yielding no episode number",
			filePath: "Season 01/notes.txt",
			want: seasonPath{
				cleaned:    "Season 01/notes.txt",
				folderName: "Season 01",
				fileName:   "notes.txt",
				number:     1,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: seasonPath.cleaned, .folderName, .fileName,
			// .number and .title, the reason and ok.
			t.Parallel()

			got, reason, ok := seasonFolderOf(tc.filePath, false)
			if !ok {
				t.Fatalf("seasonFolderOf(%q) refused it with reason %q, want it read as a file in "+
					"season %d", tc.filePath, reason, tc.want.number)
			}
			if reason != "" {
				t.Errorf("seasonFolderOf(%q) reason = %q alongside ok, want \"\" — a reason is only "+
					"ever an explanation for a refusal", tc.filePath, reason)
			}
			if !sameSeasonPath(got, tc.want) {
				t.Errorf("seasonFolderOf(%q) returned %s, want %s", tc.filePath,
					describeSeasonPath(got), describeSeasonPath(tc.want))
			}
		})
	}
}

// TestSeasonFolderOfBare pins what allowBare changes: a bare-number folder is
// read, and marked bare, only when it is set, and a word-form folder reads the
// same either way. See scenario 4 in the file header.
func TestSeasonFolderOfBare(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		filePath  string
		allowBare bool
		wantOK    bool
		want      seasonPath
	}{
		{
			name:      "a bare folder with the shape allowed",
			filePath:  "04 - The Final Case/01 - Pilot.mp4",
			allowBare: true,
			wantOK:    true,
			want: seasonPath{
				cleaned:    "04 - The Final Case/01 - Pilot.mp4",
				folderName: "04 - The Final Case",
				fileName:   "01 - Pilot.mp4",
				number:     4,
				title:      stringPointer("The Final Case"),
				bare:       true,
			},
		},
		{
			// Refused exactly as before the shape existed: cleaned and nothing
			// else, so a caller cannot tell a disallowed bare folder from any
			// other folder that is not a season.
			name:      "a bare folder with the shape not allowed",
			filePath:  "04 - The Final Case/01 - Pilot.mp4",
			allowBare: false,
			want:      seasonPath{cleaned: "04 - The Final Case/01 - Pilot.mp4"},
		},
		{
			name:      "a word-form folder with the shape allowed",
			filePath:  "Season 04/01 - Pilot.mp4",
			allowBare: true,
			wantOK:    true,
			want: seasonPath{
				cleaned:    "Season 04/01 - Pilot.mp4",
				folderName: "Season 04",
				fileName:   "01 - Pilot.mp4",
				number:     4,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: every seasonPath field, bare included, and ok.
			t.Parallel()

			got, reason, ok := seasonFolderOf(tc.filePath, tc.allowBare)
			if ok != tc.wantOK {
				t.Fatalf("seasonFolderOf(%q, %t) ok = %t (reason %q), want %t", tc.filePath,
					tc.allowBare, ok, reason, tc.wantOK)
			}
			if !sameSeasonPath(got, tc.want) {
				t.Errorf("seasonFolderOf(%q, %t) returned %s, want %s", tc.filePath, tc.allowBare,
					describeSeasonPath(got), describeSeasonPath(tc.want))
			}
		})
	}
}

// sameSeasonPath reports whether two seasonPaths hold the same values, title
// compared by what it points at rather than by address, since every call to
// parseSeasonFolder or parseBareSeasonFolder allocates its own.
// reflect.DeepEqual rather than a field-by-field comparison, so a field added
// to seasonPath later — as bare was (#613) — is compared too instead of
// silently passing the every-other-field-zero checks.
func sameSeasonPath(a, b seasonPath) bool {
	return reflect.DeepEqual(a, b)
}

// describeSeasonPath renders a seasonPath for a failure message, title by value
// and nil spelled out, so two values that differ only in title read apart.
func describeSeasonPath(p seasonPath) string {
	title := "nil"
	if p.title != nil {
		title = fmt.Sprintf("%q", *p.title)
	}

	return fmt.Sprintf("seasonPath{cleaned: %q, folderName: %q, fileName: %q, number: %d, title: %s, bare: %t}",
		p.cleaned, p.folderName, p.fileName, p.number, title, p.bare)
}

// stringPointer returns a pointer to s, for a seasonPath.title in a table.
func stringPointer(s string) *string {
	return &s
}
