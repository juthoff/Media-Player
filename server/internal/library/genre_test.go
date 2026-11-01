// Tests for RollupGenres, the rule that gives a series the genres of its
// episodes (#600), and GenreKey, the comparison it and naming.SplitGenres share.
//
// Package library_test: both functions are exported and are the whole subject.
//
// Scenarios, in TestRollupGenres:
//  1. every genre any episode carries is in the result, ordered by how many
//     episodes carry it and then alphabetically — checks: the returned slice
//  2. one genre in different cases is one genre, spelled as the earliest
//     episode spells it — checks: the returned slice and its spelling
//  3. no episodes, or episodes with no genres, roll up to nil — checks: nil
//     rather than an empty slice
//  4. an episode that names a genre twice counts it once — checks: the order a
//     double count would have changed
//  6. the alphabetical tie-break collates rather than compares bytes — checks:
//     an umlauted genre sorted beside its base letter, not after "Z"
//  7. a series is cut to MaxGenres however many distinct genres its episodes
//     carry between them — checks: the length, and that the cut keeps the most
//     carried genres
//
// And in TestGenreKey:
//  5. two spellings that differ only in case share a key, beyond ASCII too —
//     full case folding, so ß and SS are one — and two different genres do
//     not — checks: the equality of the returned keys
package library_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestRollupGenres covers scenarios 1 to 4. See the file header.
func TestRollupGenres(t *testing.T) {
	t.Parallel()

	// Seventeen episodes, each with two genres of its own beside the one they
	// all share: thirty-five distinct genres between them, more than twice the
	// cap. The shared one is carried most and so must survive the cut; the rest
	// tie at one and are cut alphabetically.
	var crowded [][]string
	for i := range library.MaxGenres + 1 {
		crowded = append(crowded, []string{"Drama", fmt.Sprintf("A%02d", i), fmt.Sprintf("B%02d", i)})
	}
	wantCrowded := []string{"Drama"}
	for i := range library.MaxGenres - 1 {
		wantCrowded = append(wantCrowded, fmt.Sprintf("A%02d", i))
	}

	tests := []struct {
		name     string
		episodes [][]string
		want     []string
	}{
		// Scenario 1.
		{
			name:     "one episode",
			episodes: [][]string{{"Krimi", "Drama"}},
			want:     []string{"Drama", "Krimi"},
		},
		{
			name: "by count, then alphabetically",
			episodes: [][]string{
				{"Thriller", "Mystery"},
				{"Mystery", "Drama"},
				{"Mystery", "Drama"},
				{"Abenteuer"},
			},
			want: []string{"Mystery", "Drama", "Abenteuer", "Thriller"},
		},
		{
			name:     "episodes without genres beside ones with",
			episodes: [][]string{nil, {"Drama"}, {}},
			want:     []string{"Drama"},
		},
		// Scenario 2.
		{
			name:     "case merges, the earliest spelling wins",
			episodes: [][]string{{"science fiction"}, {"Science Fiction"}, {"Drama"}},
			want:     []string{"science fiction", "Drama"},
		},
		{
			name:     "the alphabetical tie-break ignores case",
			episodes: [][]string{{"drama", "Abenteuer", "Comedy"}},
			want:     []string{"Abenteuer", "Comedy", "drama"},
		},
		// Scenario 3.
		{name: "no episodes", episodes: nil, want: nil},
		{name: "episodes without genres", episodes: [][]string{nil, {}}, want: nil},
		// Scenario 4.
		{
			name:     "a repeat within one episode counts once",
			episodes: [][]string{{"Krimi", "krimi", "KRIMI"}, {"Drama"}, {"Drama"}},
			want:     []string{"Drama", "Krimi"},
		},
		// Scenario 6.
		{
			name:     "an umlaut sorts beside its base letter",
			episodes: [][]string{{"Zombie", "Ärzte", "Abenteuer", "Krimi"}},
			want:     []string{"Abenteuer", "Ärzte", "Krimi", "Zombie"},
		},
		// Scenario 7.
		{name: "past the cap", episodes: crowded, want: wantCrowded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := library.RollupGenres(tc.episodes)

			if !slices.Equal(got, tc.want) {
				t.Errorf("RollupGenres(%q) = %q, want %q", tc.episodes, got, tc.want)
			}
			if tc.want == nil && got != nil {
				t.Errorf("RollupGenres(%q) = %#v, want nil rather than an empty slice", tc.episodes, got)
			}
		})
	}
}

// TestGenreKey covers scenario 5. See the file header.
func TestGenreKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a, b string
		same bool
	}{
		{name: "the same word in another case", a: "Drama", b: "DRAMA", same: true},
		{name: "an umlaut in another case", a: "Komödie", b: "KOMÖDIE", same: true},
		{name: "a sharp s against its capital form", a: "Straße", b: "STRASSE", same: true},
		{name: "two different genres", a: "Drama", b: "Krimi", same: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := library.GenreKey(tc.a) == library.GenreKey(tc.b); got != tc.same {
				t.Errorf("GenreKey(%q) == GenreKey(%q) is %v, want %v", tc.a, tc.b, got, tc.same)
			}
		})
	}
}
