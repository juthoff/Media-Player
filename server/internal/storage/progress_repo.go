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
	duration_seconds, completed, updated_at, written_at`

// progressSelectColumns is progressColumns qualified against the p alias, for
// a query that joins progress with another table. Built from progressColumns
// rather than written out beside it, so the two cannot drift and scanProgress
// reads either (#1400).
var progressSelectColumns = qualifyColumns("p", progressColumns)

// progressByKey selects one title's position by the table's primary key: what
// Get reads and what Upsert reads back inside its own write.
const progressByKey = `SELECT ` + progressColumns + ` FROM progress
	WHERE user_id = ? AND item_type = ? AND item_id = ?`

// defaultContinueWatchingLimit is how many unfinished titles are returned when
// a caller asks for no particular number.
//
// A default is needed rather than passing the request straight through, because
// SQLite reads a negative LIMIT as "no limit" and zero as "no rows" — so a
// handler that defaulted a missing query parameter to its zero value would
// silently return an empty continue-watching row to somebody who had watched
// plenty.
const defaultContinueWatchingLimit = 50

// NoLimit asks a listing for every row rather than for a page of them.
//
// It exists because the two ways SQL expresses "everything" are both traps
// here: omitting the clause means writing a second query, and a negative LIMIT
// is SQLite reading "no limit" from the same value another database reads as an
// error. Naming it keeps that decision at the call site, where a reader can see
// that the caller meant it.
//
// Both listings here honour it, and they have to: a constant that meant "every
// row" to one method taking a limit and "a default page" to the other beside it
// would be read once and misused thereafter.
const NoLimit = -1

// MinWrittenAt is the earliest Progress.WrittenAt Upsert stores: the first
// moment of 1970. One before it is refused with ErrWrittenAtRange.
//
// Exported so the bound is stated once (#1419): the API compares a client's
// writtenAt against this same value to answer 400 with the field named, and a
// second copy there that drifted would turn a value it let through into a 500.
// A variable only because a time.Time cannot be a constant; nothing assigns it.
//
// INVARIANT: the year is also spelled out in prose nothing ties to this value,
// and moves with it: ErrWrittenAtRange's text, the API's 400 message, and the
// upsertProgress and writtenAt descriptions in contracts/openapi.yaml.
var MinWrittenAt = time.Unix(0, 0).UTC()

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
// profile and title, and returns the position stored once it is done.
//
// It is idempotent by construction rather than by care: (user, item type, item
// id) is the table's primary key, so the same position written twice is one row
// either way.
//
// Writes are ordered by WrittenAt, the client's sample time (#1388): a write
// whose WrittenAt is older than the stored one is ignored, and the stored
// position comes back instead, so a request that arrives late cannot put a
// position back. A write without one, or onto a row stored without one, is
// applied as it arrives; one without keeps the stored WrittenAt. A WrittenAt
// ahead of the server's clock is stored as the server's present, so a device
// whose clock runs fast cannot hold every other device's writes off until its
// own time comes round. One before MinWrittenAt is refused with
// ErrWrittenAtRange and nothing is written (#1399): together the two bounds
// keep every stored written_at inside the four-digit years its text ordering
// depends on.
//
// It deliberately does not check that the title exists. A position can outlive
// the row it names — a rescan may have deleted and re-created it — and refusing
// the write would lose the only copy of something that cannot be recovered.
func (r *ProgressRepo) Upsert(ctx context.Context, progress library.Progress) (library.Progress, error) {
	written := progress.WrittenAt
	// The zero time is "none was sent", which formatWrittenAt stores as NULL.
	if !written.IsZero() && written.Before(MinWrittenAt) {
		return library.Progress{}, fmt.Errorf("writing playback progress: %w", ErrWrittenAtRange)
	}
	now := time.Now()
	if written.After(now) {
		written = now
	}

	var stored library.Progress
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// The WHERE on DO UPDATE is what orders the writes: an older sample
		// leaves the row as it is. written_at's fixed-width layout is what makes
		// the text comparison a time comparison; a NULL on either side passes.
		// An unstamped write keeps the stored written_at rather than clearing
		// it, or a late, older stamped write could land over it afterwards.
		// The >= is deliberate: an equal sample applies, so a repeated write
		// stays idempotent (ADR 0037).
		_, err := tx.ExecContext(ctx, `
			INSERT INTO progress (`+progressColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, item_type, item_id) DO UPDATE SET
				position_seconds = excluded.position_seconds,
				duration_seconds = excluded.duration_seconds,
				completed = excluded.completed,
				updated_at = excluded.updated_at,
				written_at = COALESCE(excluded.written_at, progress.written_at)
			WHERE excluded.written_at IS NULL
			   OR progress.written_at IS NULL
			   OR excluded.written_at >= progress.written_at`,
			progress.UserID, string(progress.ItemType), progress.ItemID,
			progress.PositionSeconds, progress.DurationSeconds, progress.Completed,
			formatTime(now), formatWrittenAt(written))
		if err != nil {
			return err
		}
		// Read back in the same transaction, so the answer is the row this write
		// left, whether it applied or was ignored.
		stored, err = scanProgress(tx.QueryRowContext(ctx, progressByKey,
			progress.UserID, string(progress.ItemType), progress.ItemID))
		return err
	})
	if err != nil {
		return library.Progress{}, fmt.Errorf("writing playback progress: %w", err)
	}
	return stored, nil
}

// Get returns the position recorded for one title, or ErrNotFound when the
// profile has not watched it.
func (r *ProgressRepo) Get(ctx context.Context, userID string, itemType library.ItemType, itemID string) (library.Progress, error) {
	row := r.db.reader.QueryRowContext(ctx, progressByKey,
		userID, string(itemType), itemID)

	progress, err := scanProgress(row)
	if err != nil {
		return library.Progress{}, fmt.Errorf("reading playback progress: %w", translate(err))
	}
	return progress, nil
}

// ListEpisodesBySeries returns every position a profile has recorded in the
// episodes of one series, finished and unfinished alike, most recently watched
// first.
//
// It is what lets a series detail say which of its episodes are done (#1329):
// continue-watching drops a completed position, so the episode after the last
// one finished cannot be found from there. One query for the whole series
// rather than Get per episode, for the reason ListContinueWatching gives —
// a long series would otherwise be hundreds of reads for one page.
//
// The join against episode is only there to scope the positions to the
// series; progress itself carries no series. It does not filter tombstoned
// files the way ListContinueWatching does, because its caller attaches each
// row to an episode it has already listed, and a position whose episode it did
// not list simply finds nothing to attach to.
func (r *ProgressRepo) ListEpisodesBySeries(ctx context.Context, userID, seriesID string) ([]library.Progress, error) {
	//nolint:gosec // progressSelectColumns is built once from a constant; every value is bound
	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT `+progressSelectColumns+`
		FROM progress p
		JOIN episode e ON e.id = p.item_id
		WHERE p.user_id = ? AND p.item_type = 'episode' AND e.series_id = ?
		ORDER BY p.updated_at DESC`,
		userID, seriesID)
	if err != nil {
		return nil, fmt.Errorf("listing a series' playback progress: %w", translate(err))
	}
	defer rows.Close()

	var all []library.Progress
	for rows.Next() {
		progress, err := scanProgress(rows)
		if err != nil {
			return nil, fmt.Errorf("listing a series' playback progress: %w", translate(err))
		}
		all = append(all, progress)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing a series' playback progress: %w", translate(err))
	}
	return all, nil
}

// ListUnfinished returns a profile's unfinished titles, most recently watched
// first, at most limit of them.
//
// This is continue-watching as the progress table alone can answer it.
// Completed titles are excluded rather than sorted to the bottom, and the
// ordering and filter together are exactly what the supporting index is built
// for.
//
// It joins nothing, so it cannot and does not drop a position whose title has
// gone — including one whose file is currently tombstoned, which
// ListContinueWatching's own media_file join does drop (#98). That is not an
// oversight to correct here: a row this returns is still a real recorded
// position, and this method's contract is what the profile has watched, not
// what it can play right now. Nothing outside a test calls it; the API serves
// continue-watching from ListContinueWatching, which is what a caller
// rendering a shelf wants.
//
// A zero limit selects this package's default page size rather than reaching
// SQL, where zero returns no rows at all — so a handler that defaults an absent
// query parameter to the zero value gets a page, not an empty list. NoLimit
// returns every unfinished title, on the same terms as ListContinueWatching:
// one exported constant that meant a page here and everything there would be
// worse than either rule on its own.
func (r *ProgressRepo) ListUnfinished(ctx context.Context, userID string, limit int) ([]library.Progress, error) {
	if limit == 0 {
		limit = defaultContinueWatchingLimit
	}

	rows, err := r.db.reader.QueryContext(ctx,
		`SELECT `+progressColumns+` FROM progress
		 WHERE user_id = ? AND completed = 0
		 ORDER BY updated_at DESC
		 LIMIT ?`,
		userID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
	}
	defer rows.Close()

	var all []library.Progress
	for rows.Next() {
		progress, err := scanProgress(rows)
		if err != nil {
			return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
		}
		all = append(all, progress)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
	}
	return all, nil
}

// ListContinueWatching returns a profile's unfinished titles with the title
// itself joined on, most recently watched first, at most limit of them.
//
// It answers the same question as ListUnfinished and is what the API serves.
// The difference is that a continue-watching row has to show a title, and for an
// episode its series and its numbers, none of which the progress table holds:
// item_id names a movie or an episode and carries no foreign key, deliberately,
// so that a position survives a rescan that deletes and re-creates the row. So
// the join has to be written out by hand, once, here — the alternative is a
// caller fetching each title in turn, which is one query per unfinished title
// against a database with a single writer and a household's worth of SD-card IO.
//
// Two left joins rather than one because item_type decides which table item_id
// points into, and a third for the series an episode belongs to. A row whose
// title has since been deleted matches neither, and the WHERE clause drops it:
// the position is still in the index and still correct, but there is nothing to
// show for it until a scan brings the file back.
//
// A fourth join, against media_file, is what makes "brings the file back"
// true rather than aspirational (#98). Tombstoning a file's row leaves its
// movie or episode row standing — the cascade that used to remove it only
// fires on a real DELETE — so the two left joins above keep matching a title
// whose file is gone, and without this join the row would stay in
// continue-watching pointing at something that no longer plays. Plain JOIN
// rather than LEFT, unlike the two above it: movie.media_file_id and
// episode.media_file_id are both NOT NULL with their own foreign key to
// media_file, so a movie or episode row that matched above always has a real
// media_file row to find, and the row this progress entry names is dropped
// from the result the same way an unmatched title already is — by finding no
// match at all — the moment that file is tombstoned.
//
// The same join supplies each row's LibraryID: the root of the file the title
// plays from, which is the root streaming checks before it will serve it, and
// what the API holds a row to when it leaves out a library this boot was not
// configured with (#350). Unfiltered here, like every other read in this
// package — which roots are configured is a property of the boot, not of the
// index.
//
// A zero limit selects the package default and NoLimit returns every unfinished
// title, which is what the unpaginated continue-watching endpoint asks for.
func (r *ProgressRepo) ListContinueWatching(ctx context.Context, userID string, limit int) ([]library.ContinueWatchingItem, error) {
	if limit == 0 {
		limit = defaultContinueWatchingLimit
	}

	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT p.item_type, p.item_id,
		       COALESCE(m.title, e.title),
		       s.title,
		       e.season_number, e.episode_number,
		       COALESCE(m.image_id, e.image_id),
		       p.position_seconds, p.duration_seconds, p.updated_at,
		       mf.library_id
		FROM progress p
		-- The item_type tests belong in ON rather than WHERE. In WHERE they
		-- would stop being join conditions and start filtering the result,
		-- which discards every episode row, since m.* is NULL for those.
		LEFT JOIN movie m ON p.item_type = 'movie' AND m.id = p.item_id
		LEFT JOIN episode e ON p.item_type = 'episode' AND e.id = p.item_id
		LEFT JOIN series s ON s.id = e.series_id
		JOIN media_file mf ON mf.id = COALESCE(m.media_file_id, e.media_file_id) AND mf.deleted_at IS NULL
		WHERE p.user_id = ? AND p.completed = 0
		-- Also what keeps the COALESCE above non-null: the title is scanned
		-- into a plain string, so an orphaned position must not reach it. The
		-- plain JOIN above already drops a row whose title matched neither
		-- left join or whose file is tombstoned; this is belt and braces for
		-- the same condition, kept because it is what the title columns
		-- being scanned into non-nullable strings actually depends on.
		  AND (m.id IS NOT NULL OR e.id IS NOT NULL)
		ORDER BY p.updated_at DESC
		LIMIT ?`,
		userID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
	}
	defer rows.Close()

	var all []library.ContinueWatchingItem
	for rows.Next() {
		item, err := scanContinueWatching(rows)
		if err != nil {
			return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
		}
		all = append(all, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
	}
	return all, nil
}

// scanContinueWatching reads one joined continue-watching row.
func scanContinueWatching(row rowScanner) (library.ContinueWatchingItem, error) {
	// Nullable because of the joins, not because of the schema: series.title,
	// season_number and episode_number are all NOT NULL on their own tables, but
	// a movie row matches no episode and so matches no series either.
	var (
		item          library.ContinueWatchingItem
		itemType      string
		seriesTitle   sql.NullString
		seasonNumber  sql.NullInt64
		episodeNumber sql.NullInt64
		imageID       sql.NullString
		updated       string
	)
	err := row.Scan(&itemType, &item.ItemID, &item.Title, &seriesTitle,
		&seasonNumber, &episodeNumber, &imageID,
		&item.PositionSeconds, &item.DurationSeconds, &updated, &item.LibraryID)
	if err != nil {
		return library.ContinueWatchingItem{}, err
	}

	item.ItemType = library.ItemType(itemType)
	item.SeriesTitle = stringPtr(seriesTitle)
	item.SeasonNumber = intPtr(seasonNumber)
	item.EpisodeNumber = intPtr(episodeNumber)
	item.ImageID = stringPtr(imageID)
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return library.ContinueWatchingItem{}, err
	}
	return item, nil
}

// scanProgress reads one progress row in progressColumns order.
func scanProgress(row rowScanner) (library.Progress, error) {
	var (
		progress library.Progress
		itemType string
		updated  string
		written  sql.NullString
	)
	err := row.Scan(&progress.UserID, &itemType, &progress.ItemID,
		&progress.PositionSeconds, &progress.DurationSeconds, &progress.Completed,
		&updated, &written)
	if err != nil {
		return library.Progress{}, err
	}

	progress.ItemType = library.ItemType(itemType)
	if progress.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Progress{}, err
	}
	if progress.WrittenAt, err = parseWrittenAt(written); err != nil {
		return library.Progress{}, err
	}
	return progress, nil
}
