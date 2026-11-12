// Tests for 0008_episode_series_matches_season.sql, the migration that holds
// episode.series_id to the series of the season the episode is in (#321).
//
// 0001 stored series_id beside season_id so the series-ordered listing needs no
// join, and every by-library and by-series read scopes on it, but nothing in
// the schema made the two agree. 0008 rebuilds episode with a composite foreign
// key onto season (id, series_id). It is the first migration here to rebuild a
// table that already holds rows rather than add to one, so these scenarios
// drive it against an index that predates it, not only against a fresh one.
//
// The connections here are opened with foreign_keys on, the way dsn opens every
// connection the server holds. openRaw deliberately leaves the pragma off, and a
// migration that only holds up with foreign keys off is not the one production
// runs.
//
// Scenarios:
//  192. an index that predates 0008 has a drifted episode reconciled to its
//     season's series — checks: that the run applies 0008 alone, the drifted
//     row's ID, AddedAt, Title and corrected SeriesID, that a consistent row on
//     a tombstoned file is copied unchanged, that foreign_key_check finds
//     nothing, that Open then accepts the migrated index, that
//     ListByLibraryIncludingTombstoned lists the row under its season's series,
//     and that continue-watching still resolves the position recorded against
//     it, now under that series' title
//  193. the rebuilt episode table keeps its indexes and gains the composite key
//     — checks: the name and uniqueness of each index on episode, the parent
//     index on season, and every foreign key episode declares, with its
//     columns and ON DELETE action
//  194. deleting a season still takes its episodes with it — checks:
//     ErrNotFound from Get for the season's episode, and that an episode of
//     another season of the same series is still readable
//
// Out of scope:
//   - The refusal of a mismatched write through the repositories, which
//     repository_test.go covers as scenarios 188 to 191.
//   - An episode whose season does not exist at all. foreign_keys is on for
//     every connection the server opens, so no index can hold one to migrate.
package storage_test

import (
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/migrations"
)

// seriesKeyMigration is the version of the migration under test, and the
// cutoff migrationsBefore stages an older index at.
const seriesKeyMigration = "0008_episode_series_matches_season.sql"

// isForeignKeyRefusal reports whether err is ErrConflict raised by a foreign
// key in particular. translate collapses every constraint into ErrConflict, so
// a scenario about the composite key checks the driver's extended code as well:
// a fixture edited into a slot collision would otherwise still pass.
func isForeignKeyRefusal(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.Is(err, storage.ErrConflict) && errors.As(err, &sqliteErr) &&
		sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
}

// migrationsBefore copies the shipped migrations named before version into an
// in-memory filesystem, which is how a scenario builds the index an older
// build left behind without keeping a frozen copy of the schema in the test.
func migrationsBefore(t *testing.T, version string) fstest.MapFS {
	t.Helper()

	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("listing the shipped migrations: %v", err)
	}
	older := fstest.MapFS{}
	for _, entry := range entries {
		// Names are NNNN_-prefixed, so string order is the runner's apply order.
		if entry.Name() >= version {
			continue
		}
		body, err := fs.ReadFile(migrations.FS, entry.Name())
		if err != nil {
			t.Fatalf("reading %s: %v", entry.Name(), err)
		}
		older[entry.Name()] = &fstest.MapFile{Data: body}
	}
	return older
}

// openEnforcing opens a single connection to the index at path with foreign
// keys enforced, matching the pragma every pool Open builds carries. The
// connection is closed when the test ends; a scenario that hands the file to
// Open closes it first, which a second Close at cleanup tolerates.
func openEnforcing(t *testing.T, path string) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(on)")
	if err != nil {
		t.Fatalf("opening %s with foreign keys on: %v", path, err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the enforcing connection: %v", err)
		}
	})
	return db
}

// execAll runs each statement in order and fails the test on the first error,
// naming the statement, so a scenario can stage rows in raw SQL.
func execAll(t *testing.T, db *sql.DB, statements ...string) {
	t.Helper()

	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("staging %q: %v", statement, err)
		}
	}
}

// pragmaRows reads every row of a PRAGMA query as text joined by "|", in the
// order SQLite returns them, so a scenario can compare a schema's shape
// without a struct per pragma.
func pragmaRows(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()

	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	var out []string
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		fields := make([]string, len(values))
		for i, value := range values {
			fields[i] = value.String
		}
		out = append(out, strings.Join(fields, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}

// TestEpisodeSeriesMigration checks 0008 against an index that predates it and
// the schema it leaves behind. See the file header for the scenario list.
func TestEpisodeSeriesMigration(t *testing.T) {
	t.Parallel()

	t.Run("an index that predates 0008 has a drifted episode reconciled to its season's series", func(t *testing.T) {
		// Attributes checked: the versions the run applies, the drifted row's ID,
		// AddedAt, Title and SeriesID, the tombstoned row's columns, the rows
		// foreign_key_check returns, that a later Open accepts the migrated
		// index, what ListByLibraryIncludingTombstoned reports, and the
		// continue-watching row for the drifted episode.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		raw := openEnforcing(t, path)
		if _, err := storage.Migrate(t.Context(), raw, migrationsBefore(t, seriesKeyMigration),
			discardLogger()); err != nil {
			t.Fatalf("migrating to the schema before 0008: %v", err)
		}

		// ep_drifted is the row 0001's schema allowed and 0008 exists to end:
		// its season sn_dark1 is under se_dark, but its series_id names
		// se_other. ep_kept is consistent, and plays from a tombstoned file, so
		// the copy is shown to carry rows the household cannot currently see.
		const at = "2024-03-01T12:00:00Z"
		execAll(t, raw,
			`INSERT INTO library (id, name, type, path, created_at, updated_at)
			 VALUES ('lb_serien', 'Serien', 'series', '/media/serien', '`+at+`', '`+at+`')`,
			`INSERT INTO series (id, library_id, folder_name, title, added_at, updated_at) VALUES
			 ('se_dark', 'lb_serien', 'Dark', 'Dark', '`+at+`', '`+at+`'),
			 ('se_other', 'lb_serien', 'Babylon Berlin', 'Babylon Berlin', '`+at+`', '`+at+`')`,
			`INSERT INTO season (id, series_id, number, folder_name, numbering_mode, added_at, updated_at)
			 VALUES ('sn_dark1', 'se_dark', 1, 'Staffel 1', 'season-relative', '`+at+`', '`+at+`')`,
			`INSERT INTO media_file (id, library_id, relative_path, size_bytes, mtime_unix_nano,
			   created_at, updated_at, deleted_at) VALUES
			 ('mf_drifted', 'lb_serien', 'Dark/101.mp4', 4096, 1, '`+at+`', '`+at+`', NULL),
			 ('mf_kept', 'lb_serien', 'Dark/102.mp4', 4096, 1, '`+at+`', '`+at+`', '`+at+`')`,
			`INSERT INTO episode (id, series_id, season_id, media_file_id, season_number,
			   episode_number, title, added_at, updated_at) VALUES
			 ('ep_drifted', 'se_other', 'sn_dark1', 'mf_drifted', 1, 1, 'Geheimnisse',
			  '2023-01-01T00:00:00Z', '`+at+`'),
			 ('ep_kept', 'se_dark', 'sn_dark1', 'mf_kept', 1, 2, 'Lügen', '`+at+`', '`+at+`')`,
			`INSERT INTO progress (user_id, item_type, item_id, position_seconds, duration_seconds,
			   completed, updated_at)
			 VALUES ('`+library.HouseholdUserID+`', 'episode', 'ep_drifted', 600, 3000, 0, '`+at+`')`,
		)

		applied, err := storage.Migrate(t.Context(), raw, migrations.FS, discardLogger())
		if err != nil {
			t.Fatalf("Migrate() over an index holding a drifted episode = %v, want nil", err)
		}
		// Everything older was staged, so 0008 is the first migration this run
		// applies; whatever shipped after it follows and is not this scenario's
		// concern.
		if got := versionsOf(applied); len(got) == 0 || got[0] != seriesKeyMigration {
			t.Fatalf("Migrate() applied %v, want %s first", got, seriesKeyMigration)
		}

		want := []string{
			"ep_drifted|se_dark|sn_dark1|mf_drifted|Geheimnisse|2023-01-01T00:00:00Z",
			"ep_kept|se_dark|sn_dark1|mf_kept|Lügen|" + at,
		}
		got := pragmaRows(t, raw, `SELECT id, series_id, season_id, media_file_id, title, added_at
			FROM episode ORDER BY id`)
		if !slices.Equal(got, want) {
			t.Errorf("episode after 0008 = %v, want %v — series_id taken from the season, "+
				"everything else copied as it was", got, want)
		}
		if violations := pragmaRows(t, raw, `PRAGMA foreign_key_check`); len(violations) != 0 {
			t.Errorf("PRAGMA foreign_key_check = %v, want no violations", violations)
		}
		if err := raw.Close(); err != nil {
			t.Fatalf("closing the staging connection: %v", err)
		}

		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("Open() on the migrated index = %v, want nil", err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Errorf("closing the index: %v", err)
			}
		})

		listed, err := db.Episodes().ListByLibraryIncludingTombstoned(t.Context(), "lb_serien")
		if err != nil {
			t.Fatalf("ListByLibraryIncludingTombstoned() = %v, want nil", err)
		}
		for _, episode := range listed {
			if episode.SeriesID != "se_dark" {
				t.Errorf("episode %q is listed under %q, want se_dark, its season's series",
					episode.ID, episode.SeriesID)
			}
		}
		if len(listed) != 2 {
			t.Errorf("ListByLibraryIncludingTombstoned() returned %d episodes, want 2", len(listed))
		}

		// The position is the one thing a rescan cannot rebuild, so the rebuild
		// must keep the episode's identifier for it to resolve at all.
		watching, err := db.Progress().ListContinueWatching(t.Context(), library.HouseholdUserID, 0)
		if err != nil {
			t.Fatalf("ListContinueWatching() = %v, want nil", err)
		}
		if len(watching) != 1 || watching[0].ItemID != "ep_drifted" ||
			watching[0].SeriesTitle == nil || *watching[0].SeriesTitle != "Dark" {
			t.Errorf("ListContinueWatching() = %+v, want ep_drifted under the series Dark", watching)
		}
	})

	t.Run("the rebuilt episode table keeps its indexes and gains the composite key", func(t *testing.T) {
		// Attributes checked: name and uniqueness of every index on episode, the
		// season_id_series_unique index on season, and the table, columns and
		// ON DELETE action of every foreign key on episode.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		raw := openEnforcing(t, path)
		if _, err := storage.Migrate(t.Context(), raw, migrations.FS, discardLogger()); err != nil {
			t.Fatalf("Migrate() = %v, want nil", err)
		}

		// index_list: seq|name|unique|origin|partial. Only name and unique are
		// the schema's to promise; seq is creation order.
		var indexes []string
		for _, row := range pragmaRows(t, raw, `PRAGMA index_list(episode)`) {
			fields := strings.Split(row, "|")
			// The TEXT primary key's implicit index, named by SQLite, not the schema.
			if strings.HasPrefix(fields[1], "sqlite_autoindex") {
				continue
			}
			indexes = append(indexes, fields[1]+"|"+fields[2])
		}
		slices.Sort(indexes)
		// Migrate runs every migration, so this is the episode table as the
		// latest schema leaves it: 0008's rebuild plus 0018's episode_image_id.
		wantIndexes := []string{
			"episode_image_id|0",
			"episode_media_file_unique|1",
			"episode_number_unique|1",
			"episode_series_order|0",
		}
		if !slices.Equal(indexes, wantIndexes) {
			t.Errorf("indexes on episode = %v, want %v", indexes, wantIndexes)
		}

		// index_info: seqno|cid|name.
		var parent []string
		for _, row := range pragmaRows(t, raw, `PRAGMA index_info(season_id_series_unique)`) {
			parent = append(parent, strings.Split(row, "|")[2])
		}
		if !slices.Equal(parent, []string{"id", "series_id"}) {
			t.Errorf("season_id_series_unique covers %v, want [id series_id] — the composite "+
				"key needs a unique index on exactly its parent columns", parent)
		}

		// foreign_key_list: id|seq|table|from|to|on_update|on_delete|match. A
		// composite key is one id across several seq rows, so the rows are
		// folded per id into table(from>to,...) on_delete.
		keys := map[string]string{}
		for _, row := range pragmaRows(t, raw, `PRAGMA foreign_key_list(episode)`) {
			fields := strings.Split(row, "|")
			column := fields[3] + ">" + fields[4]
			if existing, ok := keys[fields[0]]; ok {
				keys[fields[0]] = strings.Replace(existing, ")", ","+column+")", 1)
				continue
			}
			keys[fields[0]] = fields[2] + "(" + column + ") " + fields[6]
		}
		var foreign []string
		for _, key := range keys {
			foreign = append(foreign, key)
		}
		slices.Sort(foreign)
		wantForeign := []string{
			"media_file(media_file_id>id) CASCADE",
			"season(season_id>id,series_id>series_id) CASCADE",
			"series(series_id>id) CASCADE",
		}
		if !slices.Equal(foreign, wantForeign) {
			t.Errorf("foreign keys on episode = %v, want %v", foreign, wantForeign)
		}
	})

	t.Run("deleting a season still takes its episodes with it", func(t *testing.T) {
		// Attributes checked: ErrNotFound from Get for the deleted season's
		// episode, and a nil error for the episode of the season left standing.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		db, err := storage.Open(t.Context(), storage.Options{Path: path, Logger: discardLogger()})
		if err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Errorf("closing the index: %v", err)
			}
		})
		root := seedRoot(t, db, "Serien", "/media/serien", library.TypeSeries)
		dark := seedSeries(t, db, root.ID, "Dark")
		first := seedSeason(t, db, dark.ID, 1)
		second := seedSeason(t, db, dark.ID, 2)
		gone := seedEpisode(t, db, root.ID, dark.ID, first.ID, 1, 1, "Geheimnisse")
		kept := seedEpisode(t, db, root.ID, dark.ID, second.ID, 2, 1, "Anfänge und Enden")

		// 0008 replaced the column-level season_id key with the composite one,
		// so the composite key is now the only thing that cascades a season's
		// removal onto its episodes. Raw SQL because SeasonRepo only ever deletes
		// empty seasons, so no repository call reaches this cascade.
		execAll(t, openEnforcing(t, path), `DELETE FROM season WHERE id = '`+first.ID+`'`)

		if _, err := db.Episodes().Get(t.Context(), gone.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Episodes().Get(%q) after its season was deleted = %v, want ErrNotFound",
				gone.ID, err)
		}
		if _, err := db.Episodes().Get(t.Context(), kept.ID); err != nil {
			t.Errorf("Episodes().Get(%q) for the other season's episode = %v, want nil", kept.ID, err)
		}
	})
}
