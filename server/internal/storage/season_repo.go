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

	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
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
