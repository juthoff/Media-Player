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
// scanEpisode reads them. Unqualified: used both as upsertOne's INSERT column
// list, where a table-qualified name would not parse, and by
// ListByLibraryIncludingTombstoned's query, which joins nothing and so has no
// ambiguity to resolve.
const episodeColumns = `id, series_id, season_id, media_file_id, season_number,
	episode_number, absolute_number, title, duration_seconds, image_id, description,
	added_at, updated_at`

// episodeSelectColumns is episodeColumns qualified against the e alias, for a
// query that joins media_file — episode and media_file both have an id
// column, so an unqualified select through that join would be ambiguous.
// Built from episodeColumns rather than written out beside it, so the two
// cannot drift and scanEpisode reads either (#1417).
// Being a var, it trips gosec G202 where a database/sql call concatenates it
// directly: Get, hence its nolint, but not a query handed on to list.
var episodeSelectColumns = qualifyColumns("e", episodeColumns)

// EpisodeRepo reads and writes episodes.
//
// A cheap value built on demand by DB.Episodes rather than a handle to hold on
// to, and safe for concurrent use because the DB behind it is: reads go to the
// reader pool, writes serialise on the single writer connection.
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
// the caller to record against the file rather than resolve. So does an
// episode whose SeriesID is not the series its SeasonID belongs to, which the
// schema refuses rather than storing a row the by-series listings would file
// under the wrong title.
//
// This is the one-row form, and a conflict takes the whole call with it: the
// transaction rolls back and nothing is written. A pass with a series' worth
// of rows in hand wants UpsertMany instead, which reports a conflict against
// the row that caused it and keeps the rest of the batch.
//
// Nothing outside a test calls this, and the all-or-nothing conflict behaviour
// above is why: scanner.writeEpisodes has to know which row lost a slot in
// order to report it, which only UpsertMany's per-row outcomes give it. Kept as
// the single-row half of the pair — both run upsertOne — for a caller writing
// one episode with no batch to salvage.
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
	// stale reference to any of those three, or a SeriesID that is not the
	// series of the row's SeasonID, arrives wrapping the same sentinel, since
	// translate collapses every constraint into it. No other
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
				// A failed genre write is never a taken slot, whatever constraint
				// it names: the row before it was already written, so carrying
				// on would commit a title without the genres it was given.
				if translated := translate(err); errors.Is(translated, ErrConflict) && !errors.Is(err, errGenreWrite) {
					results[i] = EpisodeUpsertResult{Err: translated}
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
//
// episode.Genres replaces the episode's genre rows whole, written only once
// the row itself has been accepted, so a row refused for its slot leaves no
// genres behind; a nil Genres clears them.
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
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			series_id = excluded.series_id,
			season_id = excluded.season_id,
			season_number = excluded.season_number,
			episode_number = excluded.episode_number,
			absolute_number = excluded.absolute_number,
			title = excluded.title,
			duration_seconds = excluded.duration_seconds,
			image_id = excluded.image_id,
			description = excluded.description,
			updated_at = excluded.updated_at`,
		stored.ID, stored.SeriesID, stored.SeasonID, stored.MediaFileID,
		stored.SeasonNumber, stored.EpisodeNumber, nullInt(stored.AbsoluteNumber),
		stored.Title, nullFloat64(stored.DurationSeconds), nullString(stored.ImageID),
		nullString(stored.Description),
		formatTime(stored.AddedAt), formatTime(stored.UpdatedAt))
	if err != nil {
		return library.Episode{}, err
	}
	// After the row, so a row refused for its slot returns above and writes no
	// genres: UpsertMany's per-statement rollback undoes only the statement
	// that failed, and genres written first would outlive the episode they were
	// written for.
	if err := replaceGenres(ctx, tx, episodeGenres, stored.ID, existingID != "", stored.Genres); err != nil {
		return library.Episode{}, fmt.Errorf("%w: %w", errGenreWrite, err)
	}

	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	return stored, nil
}

// Get returns one episode by identifier, or ErrNotFound — including for one
// whose file is currently tombstoned, which reads as unknown rather than as
// found-but-unplayable. See MovieRepo.Get's own doc for why.
func (r *EpisodeRepo) Get(ctx context.Context, id string) (library.Episode, error) {
	//nolint:gosec // episodeSelectColumns is built once from a constant; every value is bound
	row := r.db.reader.QueryRowContext(ctx, `
		SELECT `+episodeSelectColumns+`
		FROM episode e
		JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
		WHERE e.id = ?`, id)

	episode, err := scanEpisode(row)
	if err != nil {
		return library.Episode{}, fmt.Errorf("reading an episode: %w", translate(err))
	}
	genres, err := loadGenres(ctx, r.db.reader,
		`SELECT episode_id, genre FROM episode_genre WHERE episode_id = ? ORDER BY position`, id)
	if err != nil {
		return library.Episode{}, fmt.Errorf("reading an episode's genres: %w", translate(err))
	}
	episode.Genres = genres[episode.ID]
	return episode, nil
}

// ListBySeason returns a season's episodes, ordered by resolved episode
// number rather than by filename, excluding one whose file is currently
// tombstoned — see Get's own doc for why.
//
// Nothing outside a test calls this. The contract serves a series and its
// seasons in one response, so internal/api reads the whole series through
// ListBySeries and groups by season itself rather than issuing a query per
// season; the scanner reads a root through ListByLibraryIncludingTombstoned.
// Kept as the per-season slice of ListBySeries, filtered on the same terms, for
// a caller that has a season identifier and nothing above it.
func (r *EpisodeRepo) ListBySeason(ctx context.Context, seasonID string) ([]library.Episode, error) {
	return r.list(ctx, `e.season_id = ?`, `
		SELECT `+episodeSelectColumns+`
		FROM episode e
		JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
		WHERE e.season_id = ?
		ORDER BY e.episode_number`,
		seasonID)
}

// ListBySeries returns every episode of a series, ordered by season and then
// by resolved episode number, excluding one whose file is currently
// tombstoned — see Get's own doc for why. This is the order the supporting
// index is built for, so the whole listing comes back without a sort.
func (r *EpisodeRepo) ListBySeries(ctx context.Context, seriesID string) ([]library.Episode, error) {
	return r.list(ctx, `e.series_id = ?`, `
		SELECT `+episodeSelectColumns+`
		FROM episode e
		JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
		WHERE e.series_id = ?
		ORDER BY e.season_number, e.episode_number`,
		seriesID)
}

// ListByLibraryIncludingTombstoned returns every episode under a root,
// tombstoned ones included, grouped by series and ordered by season and then
// by resolved episode number within each — the whole-root counterpart to
// ListBySeries, for scanner.loadRoot's own pre-removal snapshot, which must
// see a tombstone-backed row to resurrect it correctly. See
// MovieRepo.ListIncludingTombstoned's own doc for why; nothing outside the
// scanner should call this.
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
// carries a library_id of its own. The subquery qualifies the column against
// series for the reason SeasonRepo.ListByLibrary's own doc gives (#322).
//
// Scoping on series_id is sound because 0008_episode_series_matches_season.sql
// holds it to the season's own series with a composite foreign key: a row
// filed under one series' season and naming another cannot be written (#321).
func (r *EpisodeRepo) ListByLibraryIncludingTombstoned(ctx context.Context, libraryID string) ([]library.Episode, error) {
	return r.list(ctx, `e.series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)`,
		`SELECT `+episodeColumns+` FROM episode
		  WHERE series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)
		  ORDER BY series_id, season_number, episode_number`,
		libraryID)
}

// list runs an episode query and collects the rows, each with its genres. The
// listings above differ only in their WHERE and ORDER BY clauses, so the loop
// is written once.
//
// genreScope is the listing's own filter restated against the episode alias e,
// taking the same args, and scopes the one genre query beside it. Like
// MovieRepo.list's, it takes no notice of tombstones: a genre of an episode
// the listing left out is never looked up.
func (r *EpisodeRepo) list(ctx context.Context, genreScope, query string, args ...any) ([]library.Episode, error) {
	rows, err := r.db.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing episodes: %w", translate(err))
	}
	defer rows.Close()

	var episodes []library.Episode
	for rows.Next() {
		episode, err := scanEpisode(rows)
		if err != nil {
			return nil, fmt.Errorf("listing episodes: %w", translate(err))
		}
		episodes = append(episodes, episode)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing episodes: %w", translate(err))
	}

	genres, err := loadGenres(ctx, r.db.reader, `
		SELECT g.episode_id, g.genre
		  FROM episode_genre g
		  JOIN episode e ON e.id = g.episode_id
		 WHERE `+genreScope+`
		 ORDER BY g.episode_id, g.position`, args...)
	if err != nil {
		return nil, fmt.Errorf("listing episodes' genres: %w", translate(err))
	}
	for i := range episodes {
		episodes[i].Genres = genres[episodes[i].ID]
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
		desc     sql.NullString
		addedAt  string
		updated  string
	)
	err := row.Scan(&episode.ID, &episode.SeriesID, &episode.SeasonID, &episode.MediaFileID,
		&episode.SeasonNumber, &episode.EpisodeNumber, &absolute, &episode.Title,
		&duration, &imageID, &desc, &addedAt, &updated)
	if err != nil {
		return library.Episode{}, err
	}

	episode.AbsoluteNumber = intPtr(absolute)
	episode.DurationSeconds = float64Ptr(duration)
	episode.ImageID = stringPtr(imageID)
	episode.Description = stringPtr(desc)

	if episode.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Episode{}, err
	}
	if episode.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Episode{}, err
	}
	return episode, nil
}
