// Tests for the two Valid methods internal/library declares: Type (what a
// configured root holds) and ItemType (what can carry playback progress).
//
// They are tested together, in one file, because they are one behaviour rather
// than two: each is a closed set of strings that arrived from outside — a
// configuration file, a URL path segment — and each answers the same question
// about it. The declarations live in library.go and progress.go respectively;
// there is no valid.go to sit beside, and two files of six lines each would
// hide the shared shape.
//
// NumberingMode has no Valid: nothing the server ships ever asked whether a
// mode was one of the three, so the method was removed with its cases here
// (#1475). The question that is asked of a mode is Overridable, which
// overridable_test.go covers.
//
// The cases that earn their place are not the accepted values, which the
// compiler nearly proves on its own, but the rejected ones: the empty string
// that a missing column or an absent field produces, a value from a sibling
// enum, and a spelling that differs only in case. All three are reachable —
// SQLite's CHECK constraints and this package's Valid methods are the two
// independent places that stop one of them being stored or acted on.
//
// Scenarios:
//  1. Type accepts only movie and series — checks: Type.Valid for each declared
//     constant, the empty string, a differently-cased spelling, a value from a
//     sibling enum, and an unknown kind
//  2. ItemType accepts only movie and episode — checks: ItemType.Valid for the
//     same six shapes
//
// Out of scope:
//   - HouseholdUserID's shape, which id_test.go's contract pattern covers by
//     the same rule the minted identifiers are held to.
package library_test

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestValid checks the two closed string enums the package declares a Valid
// for. See the file header for why they share one test.
func TestValid(t *testing.T) {
	t.Parallel()

	t.Run("a library root holds either movies or series", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			value library.Type
			want  bool
		}{
			{name: "movie", value: library.TypeMovie, want: true},
			{name: "series", value: library.TypeSeries, want: true},
			{name: "the empty string, which is what an unset field reads as", value: "", want: false},
			{name: "a spelling that differs only in case", value: "Movie", want: false},
			{name: "a value belonging to the item enum", value: "episode", want: false},
			{name: "a kind of library this server does not have", value: "music", want: false},
			{name: "the plural a person might write", value: "movies", want: false},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Type.Valid's result.
				t.Parallel()

				if got := tc.value.Valid(); got != tc.want {
					t.Errorf("Type(%q).Valid() = %t, want %t", tc.value, got, tc.want)
				}
			})
		}
	})

	t.Run("progress belongs to a movie or an episode and nothing else", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			value library.ItemType
			want  bool
		}{
			{name: "movie", value: library.ItemMovie, want: true},
			{name: "episode", value: library.ItemEpisode, want: true},
			{name: "the empty string, which is what an unset field reads as", value: "", want: false},
			{name: "a spelling that differs only in case", value: "Episode", want: false},
			// A series and a season are not playable, so they cannot carry a
			// position. Accepting one would put a row in the progress table that no
			// continue-watching entry could ever be rendered from.
			{name: "a series, which is not a thing that can be played", value: "series", want: false},
			{name: "a season, which is not a thing that can be played", value: "season", want: false},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: ItemType.Valid's result.
				t.Parallel()

				if got := tc.value.Valid(); got != tc.want {
					t.Errorf("ItemType(%q).Valid() = %t, want %t", tc.value, got, tc.want)
				}
			})
		}
	})
}
