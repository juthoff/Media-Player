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
// the scanner to record against the file rather than resolve.
func (r *EpisodeRepo) Upsert(ctx context.Context, episode library.Episode) (library.Episode, error) {
	var stored library.Episode

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now()
		stored = episode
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
			return err
		default:
			stored.ID = existingID
			if stored.AddedAt, err = parseTime(existingAddedAt); err != nil {
				return err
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
		return err
	})
	if err != nil {
		return library.Episode{}, fmt.Errorf("writing an episode: %w", err)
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

// list runs an episode query and collects the rows. Both listings differ only
// in their WHERE and ORDER BY clauses, so the loop is written once.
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
