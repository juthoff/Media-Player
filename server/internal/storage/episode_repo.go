package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// episodeColumns is the column list every episode query selects, in the order
// scanEpisode reads them.
const episodeColumns = `id, series_id, season_id, media_file_id, season_number,
	episode_number, absolute_number, title, duration_seconds, image_id, added_at, updated_at`

// EpisodeRepo reads and writes episodes.
type EpisodeRepo struct {
	// db is the open index.
	db *DB
}

// Upsert writes an episode, keyed on the media file it plays from.
//
// The file is the identity for the same reason it is for a movie: one file is
// one episode, and re-parsing a filename updates the row rather than adding a
// second. Note that this is not the same key as the unique (season, episode
// number) constraint the schema also enforces — a second file resolving to a
// slot that is already taken is a conflict, which surfaces as ErrConflict for
// the caller to record against the file rather than resolve.
//
// This is the one-row form, and a conflict takes the whole call with it: the
// transaction rolls back and nothing is written. A pass with a series' worth
// of rows in hand wants UpsertMany instead, which reports a conflict against
// the row that caused it and keeps the rest of the batch.
func (r *EpisodeRepo) Upsert(ctx context.Context, episode library.Episode) (library.Episode, error) {
	var stored library.Episode

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		stored, err = upsertOne(ctx, tx, episode, time.Now())
		return err
	})
	if err != nil {
		return library.Episode{}, fmt.Errorf("writing an episode: %w", err)
	}
	return stored, nil
}

// EpisodeUpsertResult is one row's outcome from UpsertMany: results[i] is what
// became of episodes[i], written or refused.
//
// An outcome per row rather than one error for the call, because the failure
// this batch expects is not a fault. A taken slot is a condition in the
// library that the caller resolves by writing the row again in a later pass,
// so it needs to know which rows lost rather than only that some row did.
type EpisodeUpsertResult struct {
	// Episode is the row as stored, carrying the identifier and the truncated
	// timestamps Upsert would have returned for it. It is the zero value when
	// Err is set, since nothing was written for that row.
	Episode library.Episode
	// Err is nil when the row was written, and wraps ErrConflict — check with
	// errors.Is, never equality — when it violated one of the schema's
	// constraints. For a batch whose series, season and media_file rows are
	// already in place — which is the scan's own ordering — that is the
	// unique (season, episode number) slot, held by another file's row; a
	// stale reference to any of those three arrives wrapping the same
	// sentinel, since translate collapses every constraint into it. No other
	// error ever appears here: anything else aborts the batch and comes back
	// as UpsertMany's own error return.
	Err error
}

// UpsertMany writes a set of episodes in one transaction rather than one per
// episode — the batch counterpart to Upsert, for a scan pass that has a whole
// series' rows in hand at once. The results come back index-aligned with
// episodes and the same length, so a caller reads a row's outcome straight
// back onto the queue entry it came from. An empty or nil episodes returns
// nil, nil without opening a transaction, which is what keeps the rescan where
// nothing changed off the single writer connection entirely.
//
// Unlike DeleteMany this is deliberately not all-or-nothing. A taken slot is a
// conflict the scanner expects and resolves by writing the row again in a
// later pass (see scanner.writeEpisodes), not a reason to discard what every
// other row in the same call wrote. The batch still commits once: SQLite's
// default constraint handling undoes the statement that violated the
// constraint and leaves the surrounding transaction intact, which is what
// makes recording the conflict and carrying on sound rather than a way of
// committing a half-failed write.
//
// Any failure that is not a constraint violation aborts the call, rolls the
// transaction back and returns a nil slice, the same as any failure aborts
// Upsert: nothing in the batch is written, and there are no per-row outcomes
// to read.
func (r *EpisodeRepo) UpsertMany(ctx context.Context, episodes []library.Episode) ([]EpisodeUpsertResult, error) {
	if len(episodes) == 0 {
		return nil, nil
	}
	results := make([]EpisodeUpsertResult, len(episodes))
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// One instant for the whole call, not one per row: a batch's rows share
		// an updated_at instead of spreading across the loop's own wall time.
		now := time.Now()
		for i, episode := range episodes {
			stored, err := upsertOne(ctx, tx, episode, now)
			if err != nil {
				// Translated here rather than left for writeTx: a conflict is
				// swallowed below instead of returned from the closure, so
				// writeTx's own translate on the closure's return never sees it.
				if translated := translate(err); errors.Is(translated, ErrConflict) {
					// Wrapped rather than the bare sentinel: translate already
					// discarded which constraint fired, and this is the last point
					// that still has the driver's own message to keep alongside it.
					results[i] = EpisodeUpsertResult{Err: fmt.Errorf("%w: %v", ErrConflict, err)}
					continue
				}
				return err
			}
			results[i] = EpisodeUpsertResult{Episode: stored}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("writing episodes: %w", err)
	}
	return results, nil
}

// upsertOne writes one episode inside a transaction the caller has already
// opened, keyed on the media file it plays from — the shared body Upsert and
// UpsertMany both run per row, so the statement and the column list live in
// exactly one place.
//
// now is a parameter rather than a clock read here, so that every row of one
// batch is stamped with the same time. Errors come back as the driver reported
// them: both callers run inside writeTx, which translates on the way out, and
// UpsertMany translates a row's error itself to tell a taken slot from a
// failure worth abandoning the batch for.
func upsertOne(ctx context.Context, tx *sql.Tx, episode library.Episode, now time.Time) (library.Episode, error) {
	stored := episode
	stored.UpdatedAt = now

	var existingID, existingAddedAt string
	err := tx.QueryRowContext(ctx,
		`SELECT id, added_at FROM episode WHERE media_file_id = ?`,
		episode.MediaFileID).Scan(&existingID, &existingAddedAt)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		stored.ID = library.NewID(library.PrefixEpisode)
		stored.AddedAt = now
	case err != nil:
		return library.Episode{}, err
	default:
		stored.ID = existingID
		if stored.AddedAt, err = parseTime(existingAddedAt); err != nil {
			return library.Episode{}, err
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO episode (`+episodeColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			series_id = excluded.series_id,
			season_id = excluded.season_id,
			season_number = excluded.season_number,
			episode_number = excluded.episode_number,
			absolute_number = excluded.absolute_number,
			title = excluded.title,
			duration_seconds = excluded.duration_seconds,
			image_id = excluded.image_id,
			updated_at = excluded.updated_at`,
		stored.ID, stored.SeriesID, stored.SeasonID, stored.MediaFileID,
		stored.SeasonNumber, stored.EpisodeNumber, nullInt(stored.AbsoluteNumber),
		stored.Title, nullFloat64(stored.DurationSeconds), nullString(stored.ImageID),
		formatTime(stored.AddedAt), formatTime(stored.UpdatedAt))
	if err != nil {
		return library.Episode{}, err
	}

	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	return stored, nil
}

// Get returns one episode by identifier, or ErrNotFound.
func (r *EpisodeRepo) Get(ctx context.Context, id string) (library.Episode, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+episodeColumns+` FROM episode WHERE id = ?`, id)

	episode, err := scanEpisode(row)
	if err != nil {
		return library.Episode{}, fmt.Errorf("reading an episode: %w", translate(err))
	}
	return episode, nil
}

// ListBySeason returns a season's episodes, ordered by resolved episode number
// rather than by filename.
func (r *EpisodeRepo) ListBySeason(ctx context.Context, seasonID string) ([]library.Episode, error) {
	return r.list(ctx,
		`SELECT `+episodeColumns+` FROM episode WHERE season_id = ? ORDER BY episode_number`,
		seasonID)
}

// ListBySeries returns every episode of a series, ordered by season and then by
// resolved episode number. This is the order the supporting index is built for,
// so the whole listing comes back without a sort.
func (r *EpisodeRepo) ListBySeries(ctx context.Context, seriesID string) ([]library.Episode, error) {
	return r.list(ctx,
		`SELECT `+episodeColumns+` FROM episode WHERE series_id = ? ORDER BY season_number, episode_number`,
		seriesID)
}

// ListByLibrary returns every episode under a root, grouped by series and
// ordered by season and then by resolved episode number within each — the
// whole-root counterpart to ListBySeries, for a caller that would otherwise
// ask once per series.
//
// The series come back in identifier order, and an identifier is minted rather
// than derived, so nothing may be read into which series comes first: the
// ordering exists to keep one series' episodes together, not to rank them.
// Within a series it is ListBySeries' own order, and the whole of it is
// episode_series_order's own column order.
//
// An episode carries series_id directly, so a root's episodes need no join
// through season — only the series-scoped subquery SeasonRepo.ListByLibrary
// and SeasonRepo.DeleteEmptyForLibrary already use, since neither table
// carries a library_id of its own.
func (r *EpisodeRepo) ListByLibrary(ctx context.Context, libraryID string) ([]library.Episode, error) {
	return r.list(ctx,
		`SELECT `+episodeColumns+` FROM episode
		  WHERE series_id IN (SELECT id FROM series WHERE library_id = ?)
		  ORDER BY series_id, season_number, episode_number`,
		libraryID)
}

// list runs an episode query and collects the rows. The listings above differ
// only in their WHERE and ORDER BY clauses, so the loop is written once.
func (r *EpisodeRepo) list(ctx context.Context, query string, args ...any) ([]library.Episode, error) {
	rows, err := r.db.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing episodes: %w", err)
	}
	defer rows.Close()

	var episodes []library.Episode
	for rows.Next() {
		episode, err := scanEpisode(rows)
		if err != nil {
			return nil, fmt.Errorf("listing episodes: %w", err)
		}
		episodes = append(episodes, episode)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing episodes: %w", err)
	}
	return episodes, nil
}

// scanEpisode reads one episode row in episodeColumns order.
func scanEpisode(row rowScanner) (library.Episode, error) {
	var (
		episode  library.Episode
		absolute sql.NullInt64
		duration sql.NullFloat64
		imageID  sql.NullString
		addedAt  string
		updated  string
	)
	err := row.Scan(&episode.ID, &episode.SeriesID, &episode.SeasonID, &episode.MediaFileID,
		&episode.SeasonNumber, &episode.EpisodeNumber, &absolute, &episode.Title,
		&duration, &imageID, &addedAt, &updated)
	if err != nil {
		return library.Episode{}, err
	}

	episode.AbsoluteNumber = intPtr(absolute)
	episode.DurationSeconds = float64Ptr(duration)
	episode.ImageID = stringPtr(imageID)

	if episode.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Episode{}, err
	}
	if episode.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Episode{}, err
	}
	return episode, nil
}
