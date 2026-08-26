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
//
// A cheap value built on demand by DB.Series rather than a handle to hold on
// to, and safe for concurrent use because the DB behind it is: reads go to the
// reader pool, writes serialise on the single writer connection.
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

	// Truncated like every other repository's returned timestamps, so a value from
	// here compares equal to the same row read back later.
	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	// The counts are read, never written; an upserted value reports what the
	// caller supplied rather than inventing a number.
	return stored, nil
}

// Touch moves a series' updated_at to at, and changes nothing else.
//
// Series.UpdatedAt is specified as an aggregate — the last time the series or
// any of its episodes changed — so that a client can tell a series gained an
// episode without fetching it. Nothing else in this repository can express
// that: Upsert rewrites title, year and image, so re-stamping through it would
// make the scanner write three values it did not intend to write in order to
// move the one it did, and would report an episode having moved as a change to
// the series' own content.
//
// A series that is not there is not an error. The scanner only touches series
// it has just written, and a row that vanished underneath it has nothing left
// to stamp.
func (r *SeriesRepo) Touch(ctx context.Context, id string, at time.Time) error {
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`UPDATE series SET updated_at = ? WHERE id = ?`, formatTime(at), id)
		return err
	})
	if err != nil {
		return fmt.Errorf("stamping a series as changed: %w", err)
	}
	return nil
}

// DeleteEmptyForLibrary removes every series under a root that holds no
// seasons, and reports how many rows went.
//
// The counterpart of SeasonRepo.DeleteEmptyForLibrary, and it has to run after
// it: a series becomes empty only once its last season has gone, so pruning in
// the other order leaves every series whose seasons were about to be removed.
// It inherits that call's obligation on the caller unchanged — the episodes
// under this root must already have been reconciled — because it reaches the
// same rows one level further up.
func (r *SeriesRepo) DeleteEmptyForLibrary(ctx context.Context, libraryID string) (int, error) {
	var removed int64

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			DELETE FROM series
			 WHERE library_id = ?
			   AND NOT EXISTS (SELECT 1 FROM season WHERE season.series_id = series.id)`,
			libraryID)
		if err != nil {
			return err
		}
		removed, err = result.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("removing empty series: %w", err)
	}
	return int(removed), nil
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
