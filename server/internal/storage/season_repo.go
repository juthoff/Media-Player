package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// seasonColumns selects a season along with its episode count, which is counted
// rather than stored for the same reason the series counts are.
const seasonColumns = `s.id, s.series_id, s.number, s.folder_name, s.title,
	s.numbering_mode, s.added_at, s.updated_at,
	(SELECT count(*) FROM episode WHERE episode.season_id = s.id) AS episode_count`

// SeasonRepo reads and writes seasons.
//
// A cheap value built on demand by DB.Seasons rather than a handle to hold on
// to, and safe for concurrent use because the DB behind it is: reads go to the
// reader pool, writes serialise on the single writer connection.
type SeasonRepo struct {
	// db is the open index.
	db *DB
}

// Upsert writes a season, keyed on its number within the series.
//
// The number rather than the folder name is the key, because the folder is
// authoritative for the number and two folders claiming the same season is a
// condition the scanner reports rather than a second season. A season whose
// folder was renamed but still declares the same number keeps its identifier,
// and with it every episode already pointing at it.
func (r *SeasonRepo) Upsert(ctx context.Context, season library.Season) (library.Season, error) {
	var stored library.Season

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now()
		stored = season
		stored.UpdatedAt = now

		var existingID, existingAddedAt string
		err := tx.QueryRowContext(ctx,
			`SELECT id, added_at FROM season WHERE series_id = ? AND number = ?`,
			season.SeriesID, season.Number).Scan(&existingID, &existingAddedAt)

		switch {
		case errors.Is(err, sql.ErrNoRows):
			stored.ID = library.NewID(library.PrefixSeason)
			stored.AddedAt = now
		case err != nil:
			return err
		default:
			stored.ID = existingID
			if stored.AddedAt, err = parseTime(existingAddedAt); err != nil {
				return err
			}
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO season (id, series_id, number, folder_name, title, numbering_mode, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				folder_name = excluded.folder_name,
				title = excluded.title,
				numbering_mode = excluded.numbering_mode,
				updated_at = excluded.updated_at`,
			stored.ID, stored.SeriesID, stored.Number, stored.FolderName,
			nullString(stored.Title), string(stored.NumberingMode),
			formatTime(stored.AddedAt), formatTime(stored.UpdatedAt))
		return err
	})
	if err != nil {
		return library.Season{}, fmt.Errorf("writing a season: %w", err)
	}

	// Truncated like every other repository's returned timestamps, so a value from
	// here compares equal to the same row read back later.
	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	// EpisodeCount is read, never written; an upserted value reports what the
	// caller supplied rather than the count seasonColumns computes.
	return stored, nil
}

// Get returns one season by identifier, or ErrNotFound.
func (r *SeasonRepo) Get(ctx context.Context, id string) (library.Season, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+seasonColumns+` FROM season s WHERE s.id = ?`, id)

	season, err := scanSeason(row)
	if err != nil {
		return library.Season{}, fmt.Errorf("reading a season: %w", translate(err))
	}
	return season, nil
}

// ListBySeries returns a series' seasons, ordered by season number.
func (r *SeasonRepo) ListBySeries(ctx context.Context, seriesID string) ([]library.Season, error) {
	rows, err := r.db.reader.QueryContext(ctx,
		`SELECT `+seasonColumns+` FROM season s WHERE s.series_id = ? ORDER BY s.number`, seriesID)
	if err != nil {
		return nil, fmt.Errorf("listing seasons: %w", err)
	}
	defer rows.Close()

	var seasons []library.Season
	for rows.Next() {
		season, err := scanSeason(rows)
		if err != nil {
			return nil, fmt.Errorf("listing seasons: %w", err)
		}
		seasons = append(seasons, season)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing seasons: %w", err)
	}
	return seasons, nil
}

// ListByLibrary returns every season under a root, grouped by series and
// ordered by season number within each — the whole-root counterpart to
// ListBySeries, for a caller that would otherwise ask once per series.
//
// The series come back in identifier order, and an identifier is minted rather
// than derived, so nothing may be read into which series comes first: the
// ordering exists to keep one series' seasons together, not to rank them.
//
// A season carries no library_id of its own — its series does — so the root is
// reached through the same series-scoped subquery DeleteEmptyForLibrary
// already uses.
func (r *SeasonRepo) ListByLibrary(ctx context.Context, libraryID string) ([]library.Season, error) {
	rows, err := r.db.reader.QueryContext(ctx,
		`SELECT `+seasonColumns+` FROM season s
		  WHERE s.series_id IN (SELECT id FROM series WHERE library_id = ?)
		  ORDER BY s.series_id, s.number`, libraryID)
	if err != nil {
		return nil, fmt.Errorf("listing seasons: %w", err)
	}
	defer rows.Close()

	var seasons []library.Season
	for rows.Next() {
		season, err := scanSeason(rows)
		if err != nil {
			return nil, fmt.Errorf("listing seasons: %w", err)
		}
		seasons = append(seasons, season)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing seasons: %w", err)
	}
	return seasons, nil
}

// DeleteEmptyForLibrary removes every season under a root that holds no
// episodes, and reports how many rows went.
//
// Cascading from media_file is the only removal this index has, and it reaches
// an episode but not the season it hung from: a season folder emptied on the
// mount would otherwise leave a row behind that a series listing still counts.
// A season is emptied rather than deleted directly because nothing observes a
// folder disappearing — the walk only observes the files that are still there.
//
// Scoped to a root because that is the unit a scan reconciles. It carries an
// obligation with it: a caller must already have settled which episodes under
// this root are gone, because an absent episode reads here as a season to
// delete and this call cannot tell "the episode was removed" from "nobody
// looked". Deleting on the strength of the second would take a season, then the
// series above it, and strand the progress recorded against both.
//
// The scanner discharges that in one of two ways — its removal pass has run for
// the root, or it deliberately skipped the pass because the walk was truncated
// and deleted nothing at all. A root abandoned for an unreadable directory
// never reaches this call.
func (r *SeasonRepo) DeleteEmptyForLibrary(ctx context.Context, libraryID string) (int, error) {
	var removed int64

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			DELETE FROM season
			 WHERE series_id IN (SELECT id FROM series WHERE library_id = ?)
			   AND NOT EXISTS (SELECT 1 FROM episode WHERE episode.season_id = season.id)`,
			libraryID)
		if err != nil {
			return err
		}
		removed, err = result.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("removing empty seasons: %w", err)
	}
	return int(removed), nil
}

// scanSeason reads one season row in seasonColumns order.
func scanSeason(row rowScanner) (library.Season, error) {
	var (
		season   library.Season
		title    sql.NullString
		mode     string
		addedAt  string
		updated  string
		episodes int
	)
	err := row.Scan(&season.ID, &season.SeriesID, &season.Number, &season.FolderName,
		&title, &mode, &addedAt, &updated, &episodes)
	if err != nil {
		return library.Season{}, err
	}

	season.Title = stringPtr(title)
	season.NumberingMode = library.NumberingMode(mode)
	season.EpisodeCount = episodes

	if season.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Season{}, err
	}
	if season.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Season{}, err
	}
	return season, nil
}
