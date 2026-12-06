// Tests for qualifyColumns and progressSelectColumns — the helper that turns a
// column-list constant into its alias-prefixed form for a join, and the
// prefixed copy of progressColumns ListEpisodesBySeries selects (#1400).
//
// Placement note: like mediafile_args_internal_test.go, this is written as
// `package storage` rather than `package storage_test`, because both symbols
// under test are unexported, and the point of TestProgressSelectColumns is to
// catch progressColumns and its prefixed copy drifting apart — something only
// an internal test can see, since no external caller can read either list.
//
// Scenarios:
//  1. a list written across lines, with tabs and newlines between columns, is
//     prefixed — checks: the string qualifyColumns returns, each column with
//     the alias and a dot, joined by a comma and one space, no whitespace kept
//  2. a single column is prefixed — checks: the returned string, with no
//     separator added
//  3. another alias is used as given — checks: the returned string carries
//     that alias rather than "p"
//  4. the columns keep the order they were written in — checks: the returned
//     string for a list that is not in alphabetical order
//  5. spaces around every column, and a leading newline, are dropped —
//     checks: the returned string
//  6. progressSelectColumns names exactly progressColumns' columns, in order,
//     each prefixed with "p." — checks: the number of columns and each one by
//     position, against an expectation derived from progressColumns itself so
//     that adding a column there cannot leave the two out of step
//
// Out of scope:
//   - An empty column list. No constant in this package is empty, and the
//     issue specifies no result for one.
//   - The query ListEpisodesBySeries runs with progressSelectColumns. Its rows
//     are pinned through the public surface in repository_test.go (scenario 53)
//     and progress_written_at_test.go (TestProgressWrittenAtListEpisodesBySeries).
package storage

import (
	"slices"
	"strings"
	"testing"
)

// TestQualifyColumns checks that qualifyColumns prefixes every column of a
// comma-separated list with an alias. See the file header, scenarios 1 to 5.
func TestQualifyColumns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// alias is the table alias every column is prefixed with.
		alias string
		// columns is the comma-separated list, as a column constant writes it.
		columns string
		// want is the prefixed list, joined by a comma and one space.
		want string
	}{
		{
			name:    "a list across lines with tabs and newlines is prefixed",
			alias:   "p",
			columns: "user_id, item_type,\n\titem_id",
			want:    "p.user_id, p.item_type, p.item_id",
		},
		{
			name:    "a single column is prefixed with no separator",
			alias:   "p",
			columns: "user_id",
			want:    "p.user_id",
		},
		{
			name:    "another alias is used as given",
			alias:   "e",
			columns: "id, series_id",
			want:    "e.id, e.series_id",
		},
		{
			name:    "the columns keep the order they were written in",
			alias:   "p",
			columns: "written_at, user_id, completed",
			want:    "p.written_at, p.user_id, p.completed",
		},
		{
			name:    "spaces around every column and a leading newline are dropped",
			alias:   "p",
			columns: "\n  user_id ,  item_id  ,\t\tcompleted\n",
			want:    "p.user_id, p.item_id, p.completed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the string qualifyColumns returns.
			t.Parallel()

			if got := qualifyColumns(tc.alias, tc.columns); got != tc.want {
				t.Errorf("qualifyColumns(%q, %q) = %q, want %q", tc.alias, tc.columns, got, tc.want)
			}
		})
	}
}

// TestProgressSelectColumns checks that progressSelectColumns is
// progressColumns with every column prefixed by "p.". See the file header,
// scenario 6.
func TestProgressSelectColumns(t *testing.T) {
	t.Parallel()

	t.Run("names exactly progressColumns' columns, in order, prefixed with p.", func(t *testing.T) {
		// Attributes checked: the number of columns progressSelectColumns names
		// and each one by position.
		t.Parallel()

		var want []string
		for _, column := range strings.Split(progressColumns, ",") {
			want = append(want, "p."+strings.TrimSpace(column))
		}
		got := strings.Split(progressSelectColumns, ", ")

		if !slices.Equal(got, want) {
			t.Errorf("progressSelectColumns names %q, want %q — it no longer matches "+
				"progressColumns, the order scanProgress reads", got, want)
		}
	})
}
