package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// progressColumns is the column list every progress query selects, in the order
// scanProgress reads them.
const progressColumns = `user_id, item_type, item_id, position_seconds,
	duration_seconds, completed, updated_at`

// defaultContinueWatchingLimit is how many unfinished titles are returned when
// a caller asks for no particular number.
//
// A default is needed rather than passing the request straight through, because
// SQLite reads a negative LIMIT as "no limit" and zero as "no rows" — so a
// handler that defaulted a missing query parameter to its zero value would
// silently return an empty continue-watching row to somebody who had watched
// plenty.
const defaultContinueWatchingLimit = 50

// ProgressRepo reads and writes playback positions.
//
// This is the one repository whose rows a rescan cannot rebuild. Nothing on
// disk records how far into a film somebody watched, so every method here is
// written on the assumption that losing a row is worse than keeping a stale
// one.
type ProgressRepo struct {
	// db is the open index.
	db *DB
}

// Upsert writes a playback position, replacing whatever was recorded for that
// profile and title.
//
// It is idempotent by construction rather than by care: (user, item type, item
// id) is the table's primary key, so the same position written twice is one row
// either way and the last write wins.
//
// It deliberately does not check that the title exists. A position can outlive
// the row it names — a rescan may have deleted and re-created it — and refusing
// the write would lose the only copy of something that cannot be recovered.
func (r *ProgressRepo) Upsert(ctx context.Context, progress library.Progress) (library.Progress, error) {
	stored := progress
	stored.UpdatedAt = time.Now()

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO progress (`+progressColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, item_type, item_id) DO UPDATE SET
				position_seconds = excluded.position_seconds,
				duration_seconds = excluded.duration_seconds,
				completed = excluded.completed,
				updated_at = excluded.updated_at`,
			stored.UserID, string(stored.ItemType), stored.ItemID,
			stored.PositionSeconds, stored.DurationSeconds, stored.Completed,
			formatTime(stored.UpdatedAt))
		return err
	})
	if err != nil {
		return library.Progress{}, fmt.Errorf("writing playback progress: %w", err)
	}

	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	return stored, nil
}

// Get returns the position recorded for one title, or ErrNotFound when the
// profile has not watched it.
func (r *ProgressRepo) Get(ctx context.Context, userID string, itemType library.ItemType, itemID string) (library.Progress, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+progressColumns+` FROM progress
		 WHERE user_id = ? AND item_type = ? AND item_id = ?`,
		userID, string(itemType), itemID)

	progress, err := scanProgress(row)
	if err != nil {
		return library.Progress{}, fmt.Errorf("reading playback progress: %w", translate(err))
	}
	return progress, nil
}

// ListUnfinished returns a profile's unfinished titles, most recently watched
// first, at most limit of them.
//
// This is continue-watching. Completed titles are excluded rather than sorted
// to the bottom, and the ordering and filter together are exactly what the
// supporting index is built for.
//
// A non-positive limit selects this package's default page size rather than
// reaching SQL, where the two non-positive values mean opposite things and
// neither is what a caller wants: zero returns no rows at all, and a negative
// limit means no limit. A handler that defaults an absent query parameter to
// the zero value therefore gets a page, not an empty list.
func (r *ProgressRepo) ListUnfinished(ctx context.Context, userID string, limit int) ([]library.Progress, error) {
	if limit <= 0 {
		limit = defaultContinueWatchingLimit
	}

	rows, err := r.db.reader.QueryContext(ctx,
		`SELECT `+progressColumns+` FROM progress
		 WHERE user_id = ? AND completed = 0
		 ORDER BY updated_at DESC
		 LIMIT ?`,
		userID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", err)
	}
	defer rows.Close()

	var all []library.Progress
	for rows.Next() {
		progress, err := scanProgress(rows)
		if err != nil {
			return nil, fmt.Errorf("listing continue-watching: %w", err)
		}
		all = append(all, progress)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", err)
	}
	return all, nil
}

// scanProgress reads one progress row in progressColumns order.
func scanProgress(row rowScanner) (library.Progress, error) {
	var (
		progress library.Progress
		itemType string
		updated  string
	)
	err := row.Scan(&progress.UserID, &itemType, &progress.ItemID,
		&progress.PositionSeconds, &progress.DurationSeconds, &progress.Completed, &updated)
	if err != nil {
		return library.Progress{}, err
	}

	progress.ItemType = library.ItemType(itemType)
	if progress.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Progress{}, err
	}
	return progress, nil
}
