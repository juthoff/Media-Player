// Tests for qualifyColumns and the five select lists built with it — the
// helper that turns a column-list constant into its alias-prefixed form for a
// join, and the prefixed copies of progressColumns (#1400), movieColumns and
// episodeColumns (#1417), seasonBareColumns and seriesBareColumns (#1431) that
// the queries select.
//
// Placement note: like mediafile_args_internal_test.go, this is written as
// `package storage` rather than `package storage_test`, because every symbol
// under test is unexported, and the point of TestSelectColumns is to catch a
// column constant and its prefixed copy drifting apart — something only an
// internal test can see, since no external caller can read either list.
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
//  7. movieSelectColumns names exactly movieColumns' columns, in order, each
//     prefixed with "m." — checks: the number of columns and each one by
//     position, against an expectation derived from movieColumns itself
//  8. episodeSelectColumns names exactly episodeColumns' columns, in order,
//     each prefixed with "e." — checks: the number of columns and each one by
//     position, against an expectation derived from episodeColumns itself
//  9. seasonColumnsLean names exactly seasonBareColumns' columns, in order,
//     each prefixed with "s." — checks: as scenario 8, against
//     seasonBareColumns, the list Upsert's INSERT also names
//  10. seriesColumnsLean names exactly seriesBareColumns' columns, in order,
//     each prefixed with "s." — checks: as scenario 8, against
//     seriesBareColumns, the list Upsert's INSERT also names
//
// Scenarios 6 to 10 also pin the separator: each select list is joined by a
// comma and exactly one space, as qualifyColumns writes it, so a list
// hand-wrapped across lines no longer splits into one entry per column.
//
// Out of scope:
//   - An empty column list. No constant in this package is empty, and the
//     issue specifies no result for one.
//   - The queries that select these lists. Their rows are pinned through the
//     public surface: ListEpisodesBySeries' progress in repository_test.go
//     (scenario 53) and progress_written_at_test.go
//     (TestProgressWrittenAtListEpisodesBySeries), and the movie and episode
//     reads through the join with media_file in repository_test.go.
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

// TestSelectColumns checks that each alias-qualified select list is its bare
// column constant with every column prefixed by the alias and a dot, joined
// by a comma and one space. See the file header, scenarios 6 to 10.
func TestSelectColumns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// alias is the table alias the select list should carry.
		alias string
		// bareName and bare are the column constant the list is derived from.
		bareName, bare string
		// selectName and selected are the alias-qualified list under test.
		selectName, selected string
		// scanner is the function that reads both lists' columns in order.
		scanner string
	}{
		{
			name:       "progressSelectColumns names exactly progressColumns' columns, in order, prefixed with p.",
			alias:      "p",
			bareName:   "progressColumns",
			bare:       progressColumns,
			selectName: "progressSelectColumns",
			selected:   progressSelectColumns,
			scanner:    "scanProgress",
		},
		{
			name:       "movieSelectColumns names exactly movieColumns' columns, in order, prefixed with m.",
			alias:      "m",
			bareName:   "movieColumns",
			bare:       movieColumns,
			selectName: "movieSelectColumns",
			selected:   movieSelectColumns,
			scanner:    "scanMovie",
		},
		{
			name:       "episodeSelectColumns names exactly episodeColumns' columns, in order, prefixed with e.",
			alias:      "e",
			bareName:   "episodeColumns",
			bare:       episodeColumns,
			selectName: "episodeSelectColumns",
			selected:   episodeSelectColumns,
			scanner:    "scanEpisode",
		},
		{
			name:       "seasonColumnsLean names exactly seasonBareColumns' columns, in order, prefixed with s.",
			alias:      "s",
			bareName:   "seasonBareColumns",
			bare:       seasonBareColumns,
			selectName: "seasonColumnsLean",
			selected:   seasonColumnsLean,
			scanner:    "scanSeasonLean",
		},
		{
			name:       "seriesColumnsLean names exactly seriesBareColumns' columns, in order, prefixed with s.",
			alias:      "s",
			bareName:   "seriesBareColumns",
			bare:       seriesBareColumns,
			selectName: "seriesColumnsLean",
			selected:   seriesColumnsLean,
			scanner:    "scanSeries, ahead of the aggregates,",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the number of columns the select list names
			// and each one by position.
			t.Parallel()

			var want []string
			for column := range strings.SplitSeq(tc.bare, ",") {
				want = append(want, tc.alias+"."+strings.TrimSpace(column))
			}
			got := strings.Split(tc.selected, ", ")

			if !slices.Equal(got, want) {
				t.Errorf("%s names %q, want %q — it no longer matches %s, the order %s reads",
					tc.selectName, got, want, tc.bareName, tc.scanner)
			}
		})
	}
}
