package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// seriesColumns selects a series along with its two aggregate counts.
//
// The counts are subqueries rather than columns because a stored counter has to
// be corrected on every scanner path that adds, removes or re-parents an
// episode, and this index holds tens of series. Correlated subqueries keep the
// whole listing one statement, rather than the query-per-row shape a join in
// application code would produce.
const seriesColumns = `s.id, s.library_id, s.folder_name, s.title, s.year, s.image_id,
	s.added_at, s.updated_at,
	(SELECT count(*) FROM season WHERE season.series_id = s.id) AS season_count,
	(SELECT count(*) FROM episode WHERE episode.series_id = s.id) AS episode_count`

// SeriesRepo reads and writes series.
type SeriesRepo struct {
	// db is the open index.
	db *DB
}

// Upsert writes a series, keyed on its folder under a root.
//
// The folder is the identity — a series is its folder — so renaming the folder
// creates a new series and leaves the old one for the scan's removal pass,
// which is the same thing that happens on disk.
func (r *SeriesRepo) Upsert(ctx context.Context, series library.Series) (library.Series, error) {
	var stored library.Series

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now()
		stored = series
		stored.UpdatedAt = now

		var existingID, existingAddedAt string
		err := tx.QueryRowContext(ctx,
			`SELECT id, added_at FROM series WHERE library_id = ? AND folder_name = ?`,
			series.LibraryID, series.FolderName).Scan(&existingID, &existingAddedAt)

		switch {
		case errors.Is(err, sql.ErrNoRows):
			stored.ID = library.NewID(library.PrefixSeries)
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
			INSERT INTO series (id, library_id, folder_name, title, year, image_id, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				title = excluded.title,
				year = excluded.year,
				image_id = excluded.image_id,
				updated_at = excluded.updated_at`,
			stored.ID, stored.LibraryID, stored.FolderName, stored.Title,
			nullInt(stored.Year), nullString(stored.ImageID),
			formatTime(stored.AddedAt), formatTime(stored.UpdatedAt))
		return err
	})
	if err != nil {
		return library.Series{}, fmt.Errorf("writing a series: %w", err)
	}

	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	// The counts are read, never written; an upserted value reports what the
	// caller supplied rather than inventing a number.
	return stored, nil
}

// Get returns one series by identifier, with its counts, or ErrNotFound.
func (r *SeriesRepo) Get(ctx context.Context, id string) (library.Series, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+seriesColumns+` FROM series s WHERE s.id = ?`, id)

	series, err := scanSeries(row)
	if err != nil {
		return library.Series{}, fmt.Errorf("reading a series: %w", translate(err))
	}
	return series, nil
}

// List returns series ordered by title. An empty libraryID lists every series
// in the collection.
func (r *SeriesRepo) List(ctx context.Context, libraryID string) ([]library.Series, error) {
	query := `SELECT ` + seriesColumns + ` FROM series s`
	var args []any
	if libraryID != "" {
		query += ` WHERE s.library_id = ?`
		args = append(args, libraryID)
	}
	query += ` ORDER BY s.title, s.id`

	rows, err := r.db.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing series: %w", err)
	}
	defer rows.Close()

	var all []library.Series
	for rows.Next() {
		series, err := scanSeries(rows)
		if err != nil {
			return nil, fmt.Errorf("listing series: %w", err)
		}
		all = append(all, series)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing series: %w", err)
	}
	return all, nil
}

// scanSeries reads one series row in seriesColumns order.
func scanSeries(row rowScanner) (library.Series, error) {
	var (
		series  library.Series
		year    sql.NullInt64
		imageID sql.NullString
		addedAt string
		updated string
	)
	err := row.Scan(&series.ID, &series.LibraryID, &series.FolderName, &series.Title,
		&year, &imageID, &addedAt, &updated, &series.SeasonCount, &series.EpisodeCount)
	if err != nil {
		return library.Series{}, err
	}

	series.Year = intPtr(year)
	series.ImageID = stringPtr(imageID)

	if series.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Series{}, err
	}
	if series.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Series{}, err
	}
	return series, nil
}
