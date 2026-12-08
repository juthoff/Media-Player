// Tests for NumberingMode.Overridable, the rule for which numbering modes an
// operator may force on a series or a season (#1464).
//
// Package library_test: the method is exported and is the whole subject.
//
// The rule used to be written out twice, once in internal/config and once in
// internal/scanner, and the two copies were kept equal by hand. These cases pin
// what both of them answered, so the one method that replaces them is held to
// the decisions config.Validate and scanner.New made before it existed.
//
// It is the only question the package answers about a mode. NumberingMode once
// had a Valid beside it — whether a value is one the index may store — which
// nothing the server ships ever asked and which was removed (#1475). The case
// that separated the two is ambiguous, which is stored and never asked for.
//
// Scenarios, in TestNumberingModeOverridable:
//  1. the two modes a folder can be read by are overridable — checks:
//     Overridable for season-relative and for absolute
//  2. ambiguous is not, although it is a mode the index stores — checks:
//     Overridable for NumberingAmbiguous
//  3. the empty string is not, so each caller keeps deciding for itself what an
//     unset mode means — checks: Overridable for ""
//  4. nothing else is: a different case, a different separator, an unknown
//     word, surrounding space — checks: Overridable for each
//
// Out of scope:
//   - What an empty mode means to each caller. config.Validate accepts it on a
//     series entry and refuses it on a season entry, and scanner.New leaves it
//     alone on both; those decisions are made around this method, and the
//     tests of those two packages hold them.
package library_test

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestNumberingModeOverridable covers scenarios 1 to 4. See the file header.
func TestNumberingModeOverridable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value library.NumberingMode
		want  bool
	}{
		// Scenario 1.
		{name: "season-relative", value: library.NumberingSeasonRelative, want: true},
		{name: "absolute", value: library.NumberingAbsolute, want: true},
		// Scenario 2. Ambiguous is what detection concludes when a folder fits
		// neither reading; forcing it would be asking for the absence of an
		// answer.
		{name: "ambiguous, which is a detection result and not a request", value: library.NumberingAmbiguous, want: false},
		// Scenario 3. Callers test for the empty string before they ask, because
		// it means "no override" in one place and "detect" in another — so the
		// method itself must not accept it on anyone's behalf.
		{name: "the empty string, which is what an unset mode reads as", value: "", want: false},
		// Scenario 4.
		{name: "a spelling that differs only in case", value: "Absolute", want: false},
		{name: "an upper-case spelling", value: "SEASON-RELATIVE", want: false},
		{name: "the underscore spelling a schema might tempt someone into", value: "season_relative", want: false},
		{name: "a mode this server does not resolve to", value: "bogus", want: false},
		{name: "a mode with a trailing space", value: "absolute ", want: false},
		{name: "a mode with a leading space", value: " absolute", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: NumberingMode.Overridable's result.
			t.Parallel()

			if got := tc.value.Overridable(); got != tc.want {
				t.Errorf("NumberingMode(%q).Overridable() = %t, want %t", tc.value, got, tc.want)
			}
		})
	}
}
