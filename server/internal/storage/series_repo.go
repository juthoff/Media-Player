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
// season_count is tombstone-aware for the identical reason episode_count is:
// a season survives its every episode being tombstoned — see
// SeasonRepo.DeleteEmptyForLibrary's own doc for why that row now has to
// outlive them — so counting every season row here would count one nothing
// under it can currently play, the same gap SeasonRepo.ListBySeries closes
// for the listing itself (#98). Not a bare live-episode EXISTS, for the
// identical reason ListBySeries' own filter is not: a season with no episode
// row at all yet is a real, older case that still counts, and only a season
// with episode rows that are all tombstoned does not.
//
// newest_episode_added_at is a third aggregate, filtered as episode_count is,
// so a series is never held up by an episode the household cannot play.
// max() over the stored text is the latest time because timeLayout is fixed
// width, UTC and most-significant first. A series with no live episode falls
// back to its own added_at rather than to NULL, so the column always scans.
const seriesColumns = `s.id, s.library_id, s.folder_name, s.title, s.year, s.image_id,
	s.description, s.added_at, s.updated_at,
	COALESCE((SELECT max(episode.added_at) FROM episode
	   JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
	  WHERE episode.series_id = s.id), s.added_at) AS newest_episode_added_at,
	(SELECT count(*) FROM season
	  WHERE season.series_id = s.id
	    AND (
	      NOT EXISTS (SELECT 1 FROM episode WHERE episode.season_id = season.id)
	      OR EXISTS (
	        SELECT 1 FROM episode
	        JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
	        WHERE episode.season_id = season.id
	      )
	    )) AS season_count,
	(SELECT count(*) FROM episode
	   JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
	  WHERE episode.series_id = s.id) AS episode_count`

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
//
// series.FolderGenres replaces the series' stored folder genres whole, in the
// same transaction as its row. series.Genres is ignored: the list a client
// sees is resolved when the series is read (effectiveSeriesGenres), and the
// returned value carries whatever Genres it was given.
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

		// Spelled out rather than built from seriesColumns, which is alias-qualified
		// and computes both counts: a column added there is never written unless added here.
		_, err = tx.ExecContext(ctx, `
			INSERT INTO series (id, library_id, folder_name, title, year, image_id, description, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				title = excluded.title,
				year = excluded.year,
				image_id = excluded.image_id,
				description = excluded.description,
				updated_at = excluded.updated_at`,
			stored.ID, stored.LibraryID, stored.FolderName, stored.Title,
			nullInt(stored.Year), nullString(stored.ImageID), nullString(stored.Description),
			formatTime(stored.AddedAt), formatTime(stored.UpdatedAt))
		if err != nil {
			return err
		}
		return replaceGenres(ctx, tx, seriesGenres, stored.ID, existingID != "", stored.FolderGenres)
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
// that: Upsert rewrites title, year, image, description and folder genres, so
// re-stamping through it would make the scanner write values it did not intend
// to write in order to move the one it did, and would report an episode having moved as a change to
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
//
// Unlike the season prune it needs no subquery to find the root: library_id is
// series' own column and the statement has no outer row to resolve it against,
// so a migration moving that column off series makes this call fail rather than
// widen to every root (#322).
func (r *SeriesRepo) DeleteEmptyForLibrary(ctx context.Context, libraryID string) (int, error) {
	var removed int64

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			DELETE FROM series
			 WHERE series.library_id = ?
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

// liveEpisodeExists is the clause every series-level query that must not
// surface a series with episode rows and every one of them tombstoned uses —
// a series survives that exactly as a season does, for the identical reason
// (see SeasonRepo.DeleteEmptyForLibrary), so hiding one is a read-time
// filter rather than a row that stops existing. Not a bare EXISTS: a series
// whose folder structure names it but that has no episode row at all yet —
// an empty show just added — is a real, older case than #98 and must keep
// showing exactly as it always did, the same distinction
// SeasonRepo.ListBySeries draws for the identical reason.
const liveEpisodeExists = `(
	NOT EXISTS (SELECT 1 FROM episode WHERE episode.series_id = s.id)
	OR EXISTS (
		SELECT 1 FROM episode
		JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
		WHERE episode.series_id = s.id
	)
)`

// Get returns one series by identifier, with its counts, or ErrNotFound —
// excluding one with no live episode. See liveEpisodeExists.
func (r *SeriesRepo) Get(ctx context.Context, id string) (library.Series, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+seriesColumns+` FROM series s WHERE s.id = ? AND `+liveEpisodeExists, id)

	series, err := scanSeries(row)
	if err != nil {
		return library.Series{}, fmt.Errorf("reading a series: %w", translate(err))
	}
	genres, err := seriesGenreRollup(ctx, r.db.reader, `e.series_id = ?`, id)
	if err != nil {
		return library.Series{}, err
	}
	folder, err := r.loadFolderGenres(ctx, `g.series_id = ?`, id)
	if err != nil {
		return library.Series{}, err
	}
	series.FolderGenres = folder[series.ID]
	series.Genres = effectiveSeriesGenres(genres[series.ID], series.FolderGenres)
	return series, nil
}

// List returns series ordered by title, excluding one with no live episode.
// An empty libraryID lists every series in the collection. See
// liveEpisodeExists. Each carries its genres, rolled up by one query for the
// whole listing — see seriesGenreRollup — and its folder genres by one more,
// the first winning wherever it names anything (effectiveSeriesGenres).
func (r *SeriesRepo) List(ctx context.Context, libraryID string) ([]library.Series, error) {
	query := `SELECT ` + seriesColumns + ` FROM series s WHERE ` + liveEpisodeExists
	var args []any
	// The rollup's scope: every episode for an empty libraryID, so a
	// tautology rather than a missing WHERE.
	genreScope := `1 = 1`
	if libraryID != "" {
		query += ` AND s.library_id = ?`
		args = append(args, libraryID)
		genreScope = `e.series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)`
	}
	query += ` ORDER BY s.title, s.id`

	rows, err := r.db.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing series: %w", translate(err))
	}
	defer rows.Close()

	var all []library.Series
	for rows.Next() {
		series, err := scanSeries(rows)
		if err != nil {
			return nil, fmt.Errorf("listing series: %w", translate(err))
		}
		all = append(all, series)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing series: %w", translate(err))
	}

	// genreScope is bound with the listing's args as they stand, so it must take
	// exactly the placeholders the query does; a filter added above is restated there.
	genres, err := seriesGenreRollup(ctx, r.db.reader, genreScope, args...)
	if err != nil {
		return nil, err
	}
	scope, scopeArgs := folderScope(libraryID)
	folder, err := r.loadFolderGenres(ctx, scope, scopeArgs...)
	if err != nil {
		return nil, err
	}
	for i := range all {
		all[i].FolderGenres = folder[all[i].ID]
		all[i].Genres = effectiveSeriesGenres(genres[all[i].ID], all[i].FolderGenres)
	}
	return all, nil
}

// ListIncludingTombstoned is List without the live-episode filter, for
// scanner.loadRoot's own snapshot, which matches series by folder name and
// needs every series row that exists — including one whose episodes are all
// currently tombstoned — to tell a genuinely new series from one whose files
// have merely vanished and may yet return. See MovieRepo.ListIncludingTombstoned
// for the identical reasoning applied to films. FolderGenres are filled, because
// the scanner compares them to decide whether a series changed; Genres are left
// nil, because it never compares the rolled-up list, so the rollup would be a
// query per scan for nothing.
func (r *SeriesRepo) ListIncludingTombstoned(ctx context.Context, libraryID string) ([]library.Series, error) {
	query := `SELECT ` + seriesColumns + ` FROM series s`
	var args []any
	if libraryID != "" {
		query += ` WHERE s.library_id = ?`
		args = append(args, libraryID)
	}
	query += ` ORDER BY s.title, s.id`

	rows, err := r.db.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing series: %w", translate(err))
	}
	defer rows.Close()

	var all []library.Series
	for rows.Next() {
		series, err := scanSeries(rows)
		if err != nil {
			return nil, fmt.Errorf("listing series: %w", translate(err))
		}
		all = append(all, series)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing series: %w", translate(err))
	}

	scope, scopeArgs := folderScope(libraryID)
	folder, err := r.loadFolderGenres(ctx, scope, scopeArgs...)
	if err != nil {
		return nil, err
	}
	for i := range all {
		all[i].FolderGenres = folder[all[i].ID]
	}
	return all, nil
}

// loadFolderGenres reads the stored tvshow.nfo genres of every series a query
// scopes to, keyed by series. scope is a WHERE condition on the genre alias g
// and the series alias s, and args are its parameters — the same shape
// seriesGenreRollup takes, so Get and the listings share one statement. Like
// MovieRepo.list's genre query it takes no notice of tombstones: a series the
// listing left out is simply never looked up.
func (r *SeriesRepo) loadFolderGenres(ctx context.Context, scope string, args ...any) (map[string][]string, error) {
	folder, err := loadGenres(ctx, r.db.reader, `
		SELECT g.series_id, g.genre
		  FROM series_genre g
		  JOIN series s ON s.id = g.series_id
		 WHERE `+scope+`
		 ORDER BY g.series_id, g.position`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading series' folder genres: %w", translate(err))
	}
	return folder, nil
}

// folderScope is loadFolderGenres' scope and arguments for a listing: every
// series under libraryID, or under every root for an empty one — a tautology
// rather than a missing WHERE, as List's rollup scope is.
func folderScope(libraryID string) (string, []any) {
	if libraryID == "" {
		return `1 = 1`, nil
	}
	return `s.library_id = ?`, []any{libraryID}
}

// scanSeries reads one series row in seriesColumns order.
func scanSeries(row rowScanner) (library.Series, error) {
	var (
		series  library.Series
		year    sql.NullInt64
		imageID sql.NullString
		desc    sql.NullString
		addedAt string
		updated string
		newest  string
	)
	err := row.Scan(&series.ID, &series.LibraryID, &series.FolderName, &series.Title,
		&year, &imageID, &desc, &addedAt, &updated, &newest, &series.SeasonCount, &series.EpisodeCount)
	if err != nil {
		return library.Series{}, err
	}

	series.Year = intPtr(year)
	series.ImageID = stringPtr(imageID)
	series.Description = stringPtr(desc)

	if series.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Series{}, err
	}
	if series.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Series{}, err
	}
	if series.NewestEpisodeAddedAt, err = parseTime(newest); err != nil {
		return library.Series{}, err
	}
	return series, nil
}
