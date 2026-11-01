// Tests for SplitGenres, which turns the genre text a file's ©gen tag or its
// .nfo sidecar carries into the list the index stores (#600).
//
// Scenarios, all in TestSplitGenres:
//  1. each of the three separators taggers use splits — checks: the returned
//     slice for ";", "/" and ",", alone and mixed, with the pieces trimmed
//  2. a genre named twice is kept once, compared without regard to case, the
//     first spelling winning — checks: the returned slice, within one line and
//     across several
//  3. text with nothing between its separators is no genre at all — checks: nil
//     for an empty line, whitespace, separators alone, and no lines
//  4. a piece that renders as nothing is dropped — checks: a Hangul filler
//     between separators leaves only the genres around it
//  5. the list is capped at MaxGenres — checks: the length and that the first
//     MaxGenres are what is kept, in order
//
// Out of scope: the cleaning that makes each line one line before it gets here,
// which is internal/media's (cleanTagLine), and choosing between a tag and a
// sidecar, which is internal/scanner's.
package naming_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/naming"
)

// TestSplitGenres covers scenarios 1 to 5. See the file header.
func TestSplitGenres(t *testing.T) {
	t.Parallel()

	// More distinct genres than the cap, so the cap and not a duplicate is what
	// shortens the list.
	var many, capped []string
	for i := range naming.MaxGenres + 4 {
		genre := fmt.Sprintf("Genre %d", i)
		many = append(many, genre)
		if i < naming.MaxGenres {
			capped = append(capped, genre)
		}
	}

	tests := []struct {
		name  string
		lines []string
		want  []string
	}{
		// Scenario 1.
		{name: "one genre", lines: []string{"Drama"}, want: []string{"Drama"}},
		{name: "a semicolon", lines: []string{"Drama; Krimi"}, want: []string{"Drama", "Krimi"}},
		{name: "a slash", lines: []string{"Action/Adventure"}, want: []string{"Action", "Adventure"}},
		{name: "a comma", lines: []string{"Drama ,Thriller"}, want: []string{"Drama", "Thriller"}},
		{
			name:  "separators mixed",
			lines: []string{" Action / Adventure, Science Fiction ;Drama "},
			want:  []string{"Action", "Adventure", "Science Fiction", "Drama"},
		},
		// Scenario 2.
		{name: "a repeat in another case", lines: []string{"Drama;drama;DRAMA"}, want: []string{"Drama"}},
		{
			name:  "a repeat across lines",
			lines: []string{"Krimi", "Drama", "krimi; Thriller"},
			want:  []string{"Krimi", "Drama", "Thriller"},
		},
		{name: "a repeat beyond ASCII", lines: []string{"Komödie; KOMÖDIE"}, want: []string{"Komödie"}},
		// Scenario 3.
		{name: "an empty line", lines: []string{""}, want: nil},
		{name: "whitespace", lines: []string{"   "}, want: nil},
		{name: "separators alone", lines: []string{" ; / , ;"}, want: nil},
		{name: "no lines", lines: nil, want: nil},
		// Scenario 4.
		{name: "a piece that draws nothing", lines: []string{"Drama;" + hangulFiller + ";Krimi"}, want: []string{"Drama", "Krimi"}},
		// Scenario 5.
		{name: "past the cap", lines: []string{strings.Join(many, ";")}, want: capped},
		{name: "past the cap across lines", lines: many, want: capped},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := naming.SplitGenres(tc.lines...)

			if !slices.Equal(got, tc.want) {
				t.Errorf("SplitGenres(%q) = %q, want %q", tc.lines, got, tc.want)
			}
			if tc.want == nil && got != nil {
				t.Errorf("SplitGenres(%q) = %#v, want nil rather than an empty slice", tc.lines, got)
			}
		})
	}
}
