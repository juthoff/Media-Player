package storage

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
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
// Being a var, it trips gosec G202 where a database/sql call concatenates it
// directly, but not in ListEpisodesBySeries' query, which goes to queryAll.
var progressSelectColumns = qualifyColumns("p", progressColumns)

// progressByKey selects one title's position by the table's primary key: what
// Get reads and what Upsert reads back inside its own write.
const progressByKey = `SELECT ` + progressColumns + ` FROM progress
	WHERE user_id = ? AND item_type = ? AND item_id = ?`

// defaultContinueWatchingLimit is how many titles to carry on with are returned
// when a caller asks for no particular number.
//
// A default is needed rather than taking the request as it comes, because a
// zero limit read literally is "no rows": a handler that defaulted a missing
// query parameter to its zero value would silently return an empty
// continue-watching row to somebody who had watched plenty.
const defaultContinueWatchingLimit = 50

// NoLimit asks a listing for every row rather than for a page of them.
//
// Naming it keeps that decision at the call site, where a reader can see that
// the caller meant it, rather than leaving a bare negative number to be read as
// one. ListContinueWatching applies its limit in Go, to the merged list, so
// there the value never reaches a LIMIT clause.
//
// ListContinueWatching is the one listing that takes a limit, and honours it.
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
	all, err := queryAll(ctx, r.db.reader, scanProgress, `
		SELECT `+progressSelectColumns+`
		FROM progress p
		JOIN episode e ON e.id = p.item_id
		WHERE p.user_id = ? AND p.item_type = 'episode' AND e.series_id = ?
		ORDER BY p.updated_at DESC`,
		userID, seriesID)
	if err != nil {
		return nil, fmt.Errorf("listing a series' playback progress: %w", translate(err))
	}
	return all, nil
}

// seasonCover is one row of ListCurrentSeasonCovers: a series and the pictures
// of the season the profile is in.
type seasonCover struct {
	// seriesID is the series the pictures are for.
	seriesID string
	// cover is what its current season carries.
	cover library.SeriesCover
}

// scanSeasonCover reads one ListCurrentSeasonCovers row.
func scanSeasonCover(row rowScanner) (seasonCover, error) {
	var (
		cover         seasonCover
		image, poster sql.NullString
	)
	if err := row.Scan(&cover.seriesID, &image, &poster); err != nil {
		return seasonCover{}, err
	}
	cover.cover = library.SeriesCover{ImageID: stringPtr(image), PosterID: stringPtr(poster)}
	return cover, nil
}

// ListCurrentSeasonCovers returns, by series identifier, the cover and the
// portrait of the season a profile is in (ADRs 0045 and 0046), for one series
// or, with an empty seriesID, for all of them. A series is absent where its
// current season has neither, and where it has no regular season at all: its
// caller then shows what the series row stores. The portrait may be nil beside
// a cover: on a row no scan has visited since 0022 added the column, and where
// the portrait's composition failed and the cover's did not.
//
// The current season is the lowest-numbered regular season with an episode
// that can still play and that the profile has not finished, and, once every
// such episode is finished, the highest-numbered regular season that has one —
// where the profile stopped. A special (season 0) is never it, on ADR 0041's
// rule that the specials are no part of a series' run. An episode whose file
// is tombstoned counts neither as watched nor as still to watch, as in
// listNextEpisodes, so a season that has lost every file is passed over.
//
// One query whatever the number of series: a listing overlays the result on
// the rows it already holds instead of asking per series. It reads the cover a
// season row stores and nothing else — a season with no poster borrows no
// frame here, unlike seasonCoverColumn, because the series' own stored image
// is the better fallback for a series card.
func (r *ProgressRepo) ListCurrentSeasonCovers(ctx context.Context, userID, seriesID string) (map[string]library.SeriesCover, error) {
	scope, args := "", []any{userID}
	if seriesID != "" {
		scope = ` AND e.series_id = ?`
		args = append(args, seriesID)
	}
	covers, err := queryAll(ctx, r.db.reader, scanSeasonCover, `
		WITH regular AS (
			-- One row per regular season that still has a file. finished is 1
			-- only when every one of its playable episodes is completed: p is
			-- NULL for an episode never played, which counts as unfinished.
			SELECT e.series_id, e.season_id, e.season_number,
			       MIN(COALESCE(p.completed, 0)) AS finished
			FROM episode e
			JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
			LEFT JOIN progress p
			  ON p.user_id = ? AND p.item_type = 'episode' AND p.item_id = e.id
			WHERE e.season_number >= 1`+scope+`
			GROUP BY e.series_id, e.season_id, e.season_number
		),
		ranked AS (
			SELECT series_id, season_id,
			       ROW_NUMBER() OVER (
			           PARTITION BY series_id
			           -- Unfinished seasons first, the lowest of them; among
			           -- finished ones the highest. season_id settles two
			           -- folders that claim one number.
			           ORDER BY finished,
			                    CASE WHEN finished = 0 THEN season_number ELSE -season_number END,
			                    season_id
			       ) AS choice
			FROM regular
		)
		SELECT pick.series_id, sn.image_id, sn.poster_id
		FROM ranked pick
		JOIN season sn ON sn.id = pick.season_id
		WHERE pick.choice = 1 AND (sn.image_id IS NOT NULL OR sn.poster_id IS NOT NULL)`,
		args...)
	if err != nil {
		return nil, fmt.Errorf("listing the current seasons' covers: %w", translate(err))
	}
	bySeries := make(map[string]library.SeriesCover, len(covers))
	for _, cover := range covers {
		bySeries[cover.seriesID] = cover.cover
	}
	return bySeries, nil
}

// ListContinueWatching returns the titles a profile has to carry on with, the
// title itself joined on, most recently watched first, at most limit of them:
// its unfinished titles and, for every series last left on a finished episode,
// the episode that follows (listNextEpisodes, ADR 0041). Completed titles are
// excluded rather than sorted to the bottom.
//
// An episode names its series and carries its season's cover
// (seasonCoverColumn), which is what lets a client show a series as one card.
// Every unfinished episode is still listed; reducing them to one per series is
// the client's, because other readers of the listing want them all.
//
// It is the only listing of unfinished positions, and what the API serves. A
// continue-watching row has to show a title, and for an episode its series
// and its numbers, none of which the progress table holds:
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
// A zero limit selects the package default and NoLimit returns every title,
// which is what the unpaginated continue-watching endpoint asks for. The limit
// is applied to the merged list (mergeContinueWatching), not to either query.
func (r *ProgressRepo) ListContinueWatching(ctx context.Context, userID string, limit int) ([]library.ContinueWatchingItem, error) {
	if limit == 0 {
		limit = defaultContinueWatchingLimit
	}

	unfinished, err := queryAll(ctx, r.db.reader, scanContinueWatching, `
		SELECT p.item_type, p.item_id,
		       COALESCE(m.title, e.title),
		       s.title, e.series_id,
		       e.season_number, e.episode_number,
		       COALESCE(m.image_id, e.image_id),
		       `+seasonCoverColumn("e", "s")+`,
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
		ORDER BY p.updated_at DESC`,
		userID)
	if err != nil {
		return nil, fmt.Errorf("listing continue-watching: %w", translate(err))
	}

	next, err := r.listNextEpisodes(ctx, userID)
	if err != nil {
		return nil, err
	}
	return mergeContinueWatching(unfinished, next, limit), nil
}

// seasonCoverColumn is the SQL expression for the cover of an episode's season:
// the season's own image where it has one, a cover composed from its poster
// file (ADR 0043); else the frame of the season's lowest-numbered episode that
// has one and whose file is still there, else the series' own frame (ADR
// 0041). It is NULL where the episode alias matched nothing, which is every
// movie row.
//
// Most seasons have no image of their own, and the borrowed frame is why they
// need none: it is read off the episodes when a listing asks for it. The first
// subquery is a primary-key lookup on season; the second runs once per listed
// row over episode_number_unique, whose leading column is season_id.
//
// The two arguments are the aliases the calling query gave the episode and the
// series, never anything from a request.
func seasonCoverColumn(episodeAlias, seriesAlias string) string {
	// INVARIANT: neither alias may be cs, c or cf, the subqueries' own: it
	// would shadow the caller's and the season would be compared with itself.
	return `COALESCE((
		SELECT cs.image_id FROM season cs WHERE cs.id = ` + episodeAlias + `.season_id), (
		SELECT c.image_id
		FROM episode c
		JOIN media_file cf ON cf.id = c.media_file_id AND cf.deleted_at IS NULL
		WHERE c.season_id = ` + episodeAlias + `.season_id AND c.image_id IS NOT NULL
		ORDER BY c.episode_number
		LIMIT 1), ` + seriesAlias + `.image_id)`
}

// listNextEpisodes returns, for every series the user last left on a finished
// episode, the episode to watch next (ADR 0041), in scanContinueWatching's
// column order and with the finished episode's time as its own.
//
// It reads in three steps, one CTE each:
//
//   - watched ranks a series' positions by when they were written. A position
//     whose file is tombstoned is left out before the ranking, so a finished
//     episode that can no longer play does not count as where the series was
//     left.
//   - Only a series whose newest position is a finished one goes on.
//   - candidate lists the episodes after that one that still have a file: later
//     in its season, or in any later season unless it is a special (season 0),
//     which leads only to later specials. They are ranked unfinished first, then
//     by number, so rank 1 is the first episode not yet finished and, when every
//     later one is finished, the one directly after.
//
// Which episode follows is the rule the web client's episodeChain and
// primaryEpisode follow for Up next and the detail page's primary button. It
// is written twice because the two run in different places; the tests on both
// sides pin the same cases. When a series moves on is decided here alone: by
// the position written last, whatever older unfinished ones the series has.
//
// The offered episode carries its own position where it has an unfinished one,
// with the runtime that position was recorded against, and otherwise starts at
// 0 with the episode's runtime (0 where a probe never found one).
func (r *ProgressRepo) listNextEpisodes(ctx context.Context, userID string) ([]library.ContinueWatchingItem, error) {
	next, err := queryAll(ctx, r.db.reader, scanContinueWatching, `
		WITH watched AS (
			SELECT e.series_id, e.season_number, e.episode_number,
			       p.completed, p.updated_at,
			       ROW_NUMBER() OVER (
			           PARTITION BY e.series_id
			           -- The numbers only settle a tie between two positions
			           -- written in the same second, in favour of the later episode.
			           ORDER BY p.updated_at DESC, e.season_number DESC, e.episode_number DESC
			       ) AS recency
			FROM progress p
			JOIN episode e ON p.item_type = 'episode' AND e.id = p.item_id
			JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
			WHERE p.user_id = ?
		),
		candidate AS (
			SELECT n.id, n.title, n.series_id, n.season_id, n.season_number,
			       n.episode_number, n.image_id, n.duration_seconds AS runtime,
			       np.completed, np.position_seconds, np.duration_seconds,
			       w.updated_at AS finished_at, nf.library_id,
			       ROW_NUMBER() OVER (
			           PARTITION BY n.series_id
			           -- np is NULL for an episode never played, which ranks with
			           -- the unfinished: it is still to watch.
			           ORDER BY COALESCE(np.completed, 0), n.season_number, n.episode_number
			       ) AS choice
			FROM watched w
			JOIN episode n ON n.series_id = w.series_id
			-- >= 1 keeps a special (season 0) from leading into the regular
			-- seasons: SPECIALS in web/src/library/episodeChain.ts, kept in step.
			 AND ((n.season_number = w.season_number AND n.episode_number > w.episode_number)
			   OR (w.season_number >= 1 AND n.season_number > w.season_number))
			JOIN media_file nf ON nf.id = n.media_file_id AND nf.deleted_at IS NULL
			LEFT JOIN progress np
			  ON np.user_id = ? AND np.item_type = 'episode' AND np.item_id = n.id
			WHERE w.recency = 1 AND w.completed = 1
		)
		SELECT 'episode', pick.id, pick.title,
		       s.title, pick.series_id,
		       pick.season_number, pick.episode_number,
		       pick.image_id,
		       `+seasonCoverColumn("pick", "s")+`,
		       -- completed is NULL where the episode was never played, and NULL = 0
		       -- is not true: ELSE takes that row as well as a finished one, which
		       -- is what keeps a NULL position out of a scan into a plain float64.
		       CASE WHEN pick.completed = 0 THEN pick.position_seconds ELSE 0 END,
		       CASE WHEN pick.completed = 0 THEN pick.duration_seconds ELSE COALESCE(pick.runtime, 0) END,
		       pick.finished_at, pick.library_id
		FROM candidate pick
		JOIN series s ON s.id = pick.series_id
		WHERE pick.choice = 1`,
		userID, userID)
	if err != nil {
		return nil, fmt.Errorf("listing the next episodes to continue with: %w", translate(err))
	}
	return next, nil
}

// mergeContinueWatching joins the unfinished titles with the episodes offered
// next into one list, newest first, cut to limit unless that is NoLimit.
//
// An episode offered next that also has an unfinished position of its own is
// in both lists. It is kept once, as the offered item, which already carries
// that position: its time is the finished episode's, the later of the two, so
// that is where the series belongs in the order.
//
// The limit is applied here and not in either query, because a page cut from
// one list before the merge could drop a title the other list would have
// placed below it.
func mergeContinueWatching(unfinished, next []library.ContinueWatchingItem, limit int) []library.ContinueWatchingItem {
	offered := make(map[string]struct{}, len(next))
	for _, item := range next {
		offered[item.ItemID] = struct{}{}
	}

	merged := make([]library.ContinueWatchingItem, 0, len(unfinished)+len(next))
	for _, item := range unfinished {
		// The type is tested with the id because progress is keyed by both: an
		// id alone does not say this row is the episode offered.
		if _, again := offered[item.ItemID]; again && item.ItemType == library.ItemEpisode {
			continue
		}
		merged = append(merged, item)
	}
	merged = append(merged, next...)

	slices.SortStableFunc(merged, func(a, b library.ContinueWatchingItem) int {
		// The id only settles two titles written in the same second, so that
		// a limit cutting between them cuts the same way on every request.
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ItemID, b.ItemID))
	})
	// Any negative limit is read as NoLimit, as SQLite read a negative LIMIT
	// when this cut was still one.
	if limit > 0 && len(merged) > limit {
		merged = merged[:limit]
	}
	return merged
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
		seriesID      sql.NullString
		seasonNumber  sql.NullInt64
		episodeNumber sql.NullInt64
		imageID       sql.NullString
		seasonImageID sql.NullString
		updated       string
	)
	// INVARIANT: the column order is shared by two queries, ListContinueWatching's
	// and listNextEpisodes'; a swap among the string columns scans without error.
	err := row.Scan(&itemType, &item.ItemID, &item.Title, &seriesTitle, &seriesID,
		&seasonNumber, &episodeNumber, &imageID, &seasonImageID,
		&item.PositionSeconds, &item.DurationSeconds, &updated, &item.LibraryID)
	if err != nil {
		return library.ContinueWatchingItem{}, err
	}

	item.ItemType = library.ItemType(itemType)
	item.SeriesTitle = stringPtr(seriesTitle)
	item.SeasonNumber = intPtr(seasonNumber)
	item.EpisodeNumber = intPtr(episodeNumber)
	item.ImageID = stringPtr(imageID)
	item.SeriesID = stringPtr(seriesID)
	item.SeasonImageID = stringPtr(seasonImageID)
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
