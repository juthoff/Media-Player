// Tests for 0024_media_file_cover_stream.sql, the migration that adds
// media_file.cover_stream_index — the absolute ffprobe index of a file's
// embedded cover picture — and clears probed_at on every film's file so the
// next scan probes each of them once and records it (#111).
//
// Adding a nullable column needs no rows to test against, but the backfill
// does: it is the first migration here to change what the scanner does with
// rows that already exist, and only an index that predates it can show which
// rows it touched. So the scenario stages an index at 0023 with migrationsBefore,
// seeds it in raw SQL, and runs the shipped set over it, as
// episode_series_migration_test.go does for 0008.
//
// Scenarios:
//  273. an index that predates 0024 has every film's probe stamp cleared and
//     nothing else touched — checks: that the run applies 0024 first; for a
//     live film's file, a tombstoned film's file, an episode's file and a file
//     no title plays from, probed_at, cover_stream_index, deleted_at and
//     updated_at as the migration leaves them; that foreign_key_check finds
//     nothing; and that Open accepts the migrated index and MediaFiles().Get
//     reads the film's ProbedAt as nil and the episode's as it was
//
// Out of scope:
//   - That a row with no probed_at is probed once on the next scan and then
//     left alone, which is the scanner's needsProbe and is covered by
//     internal/scanner's scan_test.go.
//   - The column's round trip through MediaFileRepo, which repository_test.go
//     covers as scenario 272.
package storage_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/migrations"
)

// coverStreamMigration is the version of the migration under test, and the
// cutoff migrationsBefore stages an older index at.
const coverStreamMigration = "0024_media_file_cover_stream.sql"

// TestCoverStreamMigration checks 0024 against an index that predates it. See
// the file header for the scenario list.
func TestCoverStreamMigration(t *testing.T) {
	t.Parallel()

	t.Run("an index that predates 0024 has every film's probe stamp cleared and nothing else touched", func(t *testing.T) {
		// Attributes checked: the versions the run applies; probed_at,
		// cover_stream_index, deleted_at and updated_at of four media_file rows;
		// the rows foreign_key_check returns; and MediaFile.ProbedAt through Get
		// for the film's and the episode's file after Open.
		t.Parallel()

		path := filepath.Join(t.TempDir(), "index.db")
		raw := openEnforcing(t, path)
		if _, err := storage.Migrate(t.Context(), raw, migrationsBefore(t, coverStreamMigration),
			discardLogger()); err != nil {
			t.Fatalf("migrating to the schema before 0024: %v", err)
		}

		// mf_film plays a live film and mf_gone a film whose file a scan
		// tombstoned: both are films, so both lose their stamp, and the
		// tombstone has to survive that. mf_episode plays an episode and
		// mf_loose plays nothing — a file whose name yielded no title — so
		// neither is a film and neither may be re-probed for one.
		const (
			at     = "2024-03-01T12:00:00Z"
			probed = "2024-04-02T09:30:15Z"
			gone   = "2024-05-01T00:00:00Z"
		)
		execAll(t, raw,
			`INSERT INTO library (id, name, type, path, created_at, updated_at) VALUES
			 ('lb_filme', 'Filme', 'movie', '/media/filme', '`+at+`', '`+at+`'),
			 ('lb_serien', 'Serien', 'series', '/media/serien', '`+at+`', '`+at+`')`,
			`INSERT INTO media_file (id, library_id, relative_path, size_bytes, mtime_unix_nano,
			   video_stream_index, probed_at, created_at, updated_at, deleted_at) VALUES
			 ('mf_film', 'lb_filme', 'Casablanca (1942).mp4', 4096, 1, 0, '`+probed+`', '`+at+`', '`+at+`', NULL),
			 ('mf_gone', 'lb_filme', 'Metropolis (1927).mp4', 4096, 1, 0, '`+probed+`', '`+at+`', '`+at+`', '`+gone+`'),
			 ('mf_loose', 'lb_filme', 'Unbenannt.mp4', 4096, 1, 0, '`+probed+`', '`+at+`', '`+at+`', NULL),
			 ('mf_episode', 'lb_serien', 'Dark/Staffel 01/01 - Geheimnisse.mp4', 4096, 1, 0, '`+probed+`',
			  '`+at+`', '`+at+`', NULL)`,
			`INSERT INTO movie (id, library_id, media_file_id, title, added_at, updated_at) VALUES
			 ('mv_film', 'lb_filme', 'mf_film', 'Casablanca', '`+at+`', '`+at+`'),
			 ('mv_gone', 'lb_filme', 'mf_gone', 'Metropolis', '`+at+`', '`+at+`')`,
			`INSERT INTO series (id, library_id, folder_name, title, added_at, updated_at)
			 VALUES ('se_dark', 'lb_serien', 'Dark', 'Dark', '`+at+`', '`+at+`')`,
			`INSERT INTO season (id, series_id, number, folder_name, numbering_mode, added_at, updated_at)
			 VALUES ('sn_dark1', 'se_dark', 1, 'Staffel 01', 'season-relative', '`+at+`', '`+at+`')`,
			`INSERT INTO episode (id, series_id, season_id, media_file_id, season_number,
			   episode_number, title, added_at, updated_at)
			 VALUES ('ep_dark1', 'se_dark', 'sn_dark1', 'mf_episode', 1, 1, 'Geheimnisse', '`+at+`', '`+at+`')`,
		)

		applied, err := storage.Migrate(t.Context(), raw, migrations.FS, discardLogger())
		if err != nil {
			t.Fatalf("Migrate() over an index holding films and an episode = %v, want nil", err)
		}
		// Everything older was staged, so 0024 is the first migration this run
		// applies; whatever ships after it is not this scenario's concern.
		if got := versionsOf(applied); len(got) == 0 || got[0] != coverStreamMigration {
			t.Fatalf("Migrate() applied %v, want %s first", got, coverStreamMigration)
		}

		// id|probed_at|cover_stream_index|deleted_at|updated_at, NULL spelled
		// out so a cleared stamp cannot read as an empty string.
		want := []string{
			"mf_episode|" + probed + "|NULL|NULL|" + at,
			"mf_film|NULL|NULL|NULL|" + at,
			"mf_gone|NULL|NULL|" + gone + "|" + at,
			"mf_loose|" + probed + "|NULL|NULL|" + at,
		}
		got := pragmaRows(t, raw, `SELECT id, coalesce(probed_at, 'NULL'),
			coalesce(cover_stream_index, 'NULL'), coalesce(deleted_at, 'NULL'), updated_at
			FROM media_file ORDER BY id`)
		if !slices.Equal(got, want) {
			t.Errorf("media_file after 0024 = %v, want %v — a film's probed_at cleared so the next "+
				"scan probes it once, every other file's left as it was, no cover recorded yet, "+
				"and neither a tombstone nor updated_at moved", got, want)
		}
		if violations := pragmaRows(t, raw, `PRAGMA foreign_key_check`); len(violations) != 0 {
			t.Errorf("PRAGMA foreign_key_check = %v, want no violations", violations)
		}
		if err := raw.Close(); err != nil {
			t.Fatalf("closing the staging connection: %v", err)
		}

		// The scanner reads the stamp through the repository, so that is where
		// "never probed" has to show.
		db := openIndexAt(t, path)
		film, err := db.MediaFiles().Get(t.Context(), "mf_film")
		if err != nil {
			t.Fatalf("MediaFiles().Get(mf_film) = %v, want nil", err)
		}
		if film.ProbedAt != nil {
			t.Errorf("MediaFile{mf_film}.ProbedAt = %v, want nil — the scanner re-probes a file only "+
				"when its stamp is missing or its size or modification time moved", *film.ProbedAt)
		}
		episode, err := db.MediaFiles().Get(t.Context(), "mf_episode")
		if err != nil {
			t.Fatalf("MediaFiles().Get(mf_episode) = %v, want nil", err)
		}
		if episode.ProbedAt == nil || episode.ProbedAt.UTC().Format("2006-01-02T15:04:05Z") != probed {
			t.Errorf("MediaFile{mf_episode}.ProbedAt = %v, want %s — an episode has no poster to "+
				"cut, so its file must not be re-probed for one", episode.ProbedAt, probed)
		}
	})
}
