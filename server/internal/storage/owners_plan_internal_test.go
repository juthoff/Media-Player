// Tests for the query plans of imageOwnersQuery and webvttOwnersQuery, the
// statements ImageRepo.OwningLibraries and WebVTTRepo.OwningLibraries run
// (#680).
//
// Placement note: this file is `package storage` rather than `package
// storage_test`, because both statements are unexported constants and the
// point is to explain the very text the methods run. An external test could
// only restate the SQL, and a restated copy would keep passing after the real
// statement drifted from it.
//
// Why a plan and not a result: getImage asks ImageRepo.OwningLibraries before
// serving a cached frame, unauthenticated, with whatever id the request names.
// Were image_id unindexed, every request with a random id would scan movie,
// series, season and episode end to end, so anyone could make the server walk
// its whole index per request (CWE-400). getSubtitle asks WebVTTRepo the same
// way with a cached name. No result can show the difference; only the plan can.
//
// Scenarios:
//  1. image owner lookup — checks: the plan's detail text names each of
//     movie_image_id, series_image_id, episode_image_id and season_image_id
//     (#75, ADR 0043: a season's composed cover is the fourth carrier, and its
//     arm probes 0021's partial index like the other three), and no step's
//     detail contains "SCAN ".
//     Since #86 the portrait poster is a fifth and sixth carrier, poster_id on
//     series and on season, so the plan must also name series_poster_id and
//     season_poster_id, the indexes the migration adding the column creates
//     (named after the table and column, as 0018's and 0021's are).
//     Since #109 (ADR 0047) a film's portrait poster is a seventh, poster_id
//     on movie, so the plan must also name movie_poster_id.
//  2. subtitle owner lookup — checks: the plan's detail text names each of
//     subtitle_track_webvtt_name and sidecar_subtitle_webvtt_name, and no
//     step's detail contains "SCAN ".
//  3. the poster_id columns are nullable and indexed partially (#86, and #109
//     for movie) — checks, for series, for season and for movie: that table_info lists a poster_id
//     column with notnull 0, and that sqlite_master holds an index on that
//     table whose SQL names poster_id and carries WHERE poster_id IS NOT NULL
//
// Out of scope:
//   - What either statement returns. image_test.go and webvtt_test.go pin
//     OwningLibraries' answers through the exported surface.
//   - The migration's file name and number: the next free one after 0021, which
//     the migration runner itself orders and migrate_test.go covers.
package storage

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// TestOwningLibrariesQueryPlan checks that each owner lookup reaches its rows
// through the partial indexes migrations 0018 and 0021 add rather than by
// scanning a table. See the file header for the scenario list and for why this
// test is in-package.
func TestOwningLibrariesQueryPlan(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		// query is the production statement under explanation.
		query string
		// arg is bound as ?1; its value is irrelevant to the plan, and a random
		// id is exactly what an unauthenticated caller would send.
		arg string
		// indexes are the index names the plan must name, one per arm.
		indexes []string
		// caller names the route whose unauthenticated requests run query, for
		// the failure messages.
		caller string
	}{
		{
			name:  "image owner lookup",
			query: imageOwnersQuery,
			arg:   "no-such-image-id",
			indexes: []string{
				"movie_image_id", "series_image_id", "episode_image_id", "season_image_id",
				"series_poster_id", "season_poster_id", "movie_poster_id",
			},
			caller: "getImage",
		},
		{
			name:    "subtitle owner lookup",
			query:   webvttOwnersQuery,
			arg:     "no-such-webvtt-name",
			indexes: []string{"subtitle_track_webvtt_name", "sidecar_subtitle_webvtt_name"},
			caller:  "getSubtitle",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the plan's detail text, for each named index and
			// for the absence of any "SCAN " step.
			t.Parallel()

			steps := explainOwnersQuery(t, tc.query, tc.arg)
			plan := strings.Join(steps, "\n  ")

			for _, index := range tc.indexes {
				if !strings.Contains(plan, index) {
					t.Errorf("the plan does not use index %s:\n  %s\n"+
						"%s runs this statement for any value an unauthenticated request names, "+
						"so without the index a random value costs a full table scan (CWE-400)",
						index, plan, tc.caller)
				}
			}
			for _, step := range steps {
				if strings.Contains(step, "SCAN ") {
					t.Errorf("the plan scans a table (%q):\n  %s\n"+
						"%s runs this statement for any value an unauthenticated request names, "+
						"so every such request would walk the whole table (CWE-400)",
						step, plan, tc.caller)
				}
			}
		})
	}
}

// TestPosterIDColumns covers scenario 3 in the file header: the migration
// that adds poster_id (#86 on series and season, #109 on movie) adds it
// nullable, with a partial index.
func TestPosterIDColumns(t *testing.T) {
	t.Parallel()

	for _, table := range []string{"series", "season", "movie"} {
		t.Run(table, func(t *testing.T) {
			// Attributes checked: the poster_id row of table_info and its notnull
			// flag, and the SQL of the indexes sqlite_master holds on the table.
			t.Parallel()

			db := openMigrated(t)

			var notNull int
			found := false
			rows, err := db.reader.QueryContext(t.Context(),
				`SELECT "notnull" FROM pragma_table_info(?) WHERE name = 'poster_id'`, table)
			if err != nil {
				t.Fatalf("reading the columns of %s: %v", table, err)
			}
			defer rows.Close()
			for rows.Next() {
				found = true
				if err := rows.Scan(&notNull); err != nil {
					t.Fatalf("reading %s.poster_id: %v", table, err)
				}
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("reading the columns of %s: %v", table, err)
			}
			if !found {
				t.Fatalf("%s has no poster_id column after every migration ran, want one: the portrait "+
					"poster of a %s is stored there", table, table)
			}
			if notNull != 0 {
				t.Errorf("%s.poster_id is NOT NULL, want it nullable: most rows have no poster", table)
			}

			indexes, err := db.reader.QueryContext(t.Context(),
				`SELECT sql FROM sqlite_master WHERE type = 'index' AND tbl_name = ? AND sql IS NOT NULL`, table)
			if err != nil {
				t.Fatalf("reading the indexes of %s: %v", table, err)
			}
			defer indexes.Close()
			partial := false
			var seen []string
			for indexes.Next() {
				var statement string
				if err := indexes.Scan(&statement); err != nil {
					t.Fatalf("reading an index of %s: %v", table, err)
				}
				seen = append(seen, statement)
				normalised := strings.Join(strings.Fields(statement), " ")
				if strings.Contains(normalised, "(poster_id)") &&
					strings.Contains(normalised, "WHERE poster_id IS NOT NULL") {
					partial = true
				}
			}
			if err := indexes.Err(); err != nil {
				t.Fatalf("reading the indexes of %s: %v", table, err)
			}
			if !partial {
				t.Errorf("%s has the indexes %q, want one on (poster_id) WHERE poster_id IS NOT NULL: "+
					"getImage asks OwningLibraries for any id unauthenticated, and a poster_id arm without "+
					"an index walks the table (#680)", table, seen)
			}
		})
	}
}

// openMigrated opens a freshly migrated index of the test's own and closes it
// when the test ends.
func openMigrated(t *testing.T) *DB {
	t.Helper()

	db, err := Open(t.Context(), Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("opening a migrated index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db
}

// explainOwnersQuery opens a freshly migrated index of the test's own and
// returns the detail text of each step of SQLite's plan for query with arg
// bound as ?1, in the order SQLite reports them.
//
// Through Open and db.reader rather than a raw connection, so the plan is the
// one the reader pool the methods use would choose, on the schema every
// migration has produced.
func explainOwnersQuery(t *testing.T, query, arg string) []string {
	t.Helper()

	db, err := Open(t.Context(), Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("opening a migrated index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})

	rows, err := db.reader.QueryContext(t.Context(), `EXPLAIN QUERY PLAN `+query, arg)
	if err != nil {
		t.Fatalf("explaining %q: %v", query, err)
	}
	defer rows.Close()

	var steps []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("reading a step of the plan for %q: %v", query, err)
		}
		steps = append(steps, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading the rest of the plan for %q: %v", query, err)
	}
	return steps
}
