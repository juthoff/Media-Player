package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// seasonBareColumns is the season table's own columns, unqualified, in the
// order scanSeasonLean reads them: Upsert's INSERT column list, and the one
// list both select lists below are built from, so a column added here is both
// written and read (#1431).
const seasonBareColumns = `id, series_id, number, folder_name, title,
	numbering_mode, description, added_at, updated_at, image_id, poster_id`

// seasonColumnsLean is seasonBareColumns qualified against the s alias — the
// season without the correlated episode_count subquery seasonColumns adds, for
// a caller that is never going to read library.Season.EpisodeCount.
//
// That subquery runs once per row a query returns, which for
// ListByLibraryLean's caller would be a real cost paid for a column it never
// reads. See ListByLibraryLean's own doc for the one caller this exists for
// (#320).
var seasonColumnsLean = qualifyColumns("s", seasonBareColumns)

// seasonColumns selects a season along with its episode count, which is counted
// rather than stored for the same reason the series counts are: seasonColumnsLean
// with that count appended, in the order scanSeason reads them.
var seasonColumns = seasonColumnsLean + `,
	(SELECT count(*) FROM episode
	   JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
	  WHERE episode.season_id = s.id) AS episode_count`

// SeasonRepo reads and writes seasons.
//
// A cheap value built on demand by DB.Seasons rather than a handle to hold on
// to, and safe for concurrent use because the DB behind it is: reads go to the
// reader pool, writes serialise on the single writer connection.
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

		var err error
		stored.ID, stored.AddedAt, _, err = existingIdentity(ctx, tx, library.PrefixSeason, now,
			`SELECT id, added_at FROM season WHERE series_id = ? AND number = ?`,
			season.SeriesID, season.Number)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO season (`+seasonBareColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				folder_name = excluded.folder_name,
				title = excluded.title,
				numbering_mode = excluded.numbering_mode,
				description = excluded.description,
				updated_at = excluded.updated_at,
				-- Overwritten, a NULL included: a season whose poster is gone
				-- loses its cover and its portrait with the write that says so
				-- (ADRs 0043 and 0046).
				image_id = excluded.image_id,
				poster_id = excluded.poster_id`,
			stored.ID, stored.SeriesID, stored.Number, stored.FolderName,
			nullString(stored.Title), string(stored.NumberingMode), nullString(stored.Description),
			formatTime(stored.AddedAt), formatTime(stored.UpdatedAt), nullString(stored.ImageID),
			nullString(stored.PosterID))
		return err
	})
	if err != nil {
		return library.Season{}, fmt.Errorf("writing a season: %w", err)
	}

	// Truncated like every other repository's returned timestamps, so a value from
	// here compares equal to the same row read back later.
	stored.AddedAt = storedTime(stored.AddedAt)
	stored.UpdatedAt = storedTime(stored.UpdatedAt)
	// EpisodeCount is read, never written; an upserted value reports what the
	// caller supplied rather than the count seasonColumns computes.
	return stored, nil
}

// ListBySeries returns a series' seasons, ordered by season number, excluding
// one that has episode rows and every one of them is tombstoned. It is the
// only read of a season with its EpisodeCount, and the only one a household is
// served from: the contract has no get-a-season operation, so there is no
// lookup by identifier beside it.
//
// Not "excluding one with no live episode": a season the household's folder
// structure names but has not put a single file under yet is a real, older
// case than #98 and has to keep showing exactly as it always did — it is the
// season with episode rows, all of them tombstoned, that #98 adds. A season
// survives its every episode being tombstoned — DeleteEmptyForLibrary only
// removes one whose episode rows are genuinely gone — so this is the filter
// that keeps that survival internal: a season nothing under it can currently
// play stays out of the API the same way a genuinely empty one it plays
// nothing from never stopped doing, and the same way this one did before its
// row was ever allowed to outlive its episodes.
func (r *SeasonRepo) ListBySeries(ctx context.Context, seriesID string) ([]library.Season, error) {
	// INVARIANT: liveSeasonEpisodeExists and seasonColumns' own episode_count
	// subquery must keep agreeing on what "live" means (mf.deleted_at IS NULL).
	// Together they guarantee a season this query returns has episode_count >= 1
	// or no episode rows at all — never episode_count = 0 with hidden rows
	// underneath. Change one without the other and that stops holding, silently.
	return r.list(ctx, scanSeason, `
		SELECT `+seasonColumns+` FROM season s
		WHERE s.series_id = ?
		  AND `+liveSeasonEpisodeExists+`
		ORDER BY s.number`,
		seriesID)
}

// liveSeasonEpisodeExists is the test ListBySeries lists a season by, written
// against the alias s: the season has no episode rows at all, or at least one
// whose media file is not tombstoned. ImageRepo.ReferencedIDs holds a season's
// own cover to the same test, so a cover is kept exactly as long as its season
// would still be shown (#374's rule for a frame, applied to a cover); a season
// whose every episode is tombstoned loses its cover to the next sweep, and a
// file that comes back costs one composition.
//
// The mf in it is its own alias, a separate scope from the mf seasonColumns'
// correlated subquery introduces for episode_count — the two never collide
// today only because both stay correlated subqueries. A rewrite that joins
// media_file AS mf at a query's top level instead would still parse, but
// silently stop being the same join seasonColumns computes its count from.
const liveSeasonEpisodeExists = `(
	NOT EXISTS (SELECT 1 FROM episode WHERE episode.season_id = s.id)
	OR EXISTS (
		SELECT 1 FROM episode
		JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
		WHERE episode.season_id = s.id
	)
)`

// ListByLibraryLean returns every season under a root, grouped by series and
// ordered by season number within each, without EpisodeCount — the whole-root
// counterpart to ListBySeries, for a caller that would otherwise ask once per
// series.
//
// The series come back in identifier order, and an identifier is minted rather
// than derived, so nothing may be read into which series comes first: the
// ordering exists to keep one series' seasons together, not to rank them.
//
// A season carries no library_id of its own — its series does — so the root is
// reached through the same series-scoped subquery DeleteEmptyForLibrary
// already uses, with library_id qualified against series so that a migration
// moving the column off it fails the query instead of widening it to every
// root (#322).
//
// It is unfiltered on tombstone state where ListBySeries is not: it lists
// every season row under the root, including one whose episode rows are all
// tombstoned. A caller that must not surface such a season wants ListBySeries.
//
// reconcileSeries (internal/scanner/series.go, via upsertSeason) is the one
// caller: it reads a root's seasons to detect what changed since the last
// scan, and never reads library.Season.EpisodeCount — internal/api/convert.go
// is the only reader of that field, for API responses, and reaches seasons
// through ListBySeries instead. seasonColumns' correlated episode_count
// subquery runs once per row regardless of whether anything reads it, so
// paying for it here bought the scanner's read path nothing (#320).
//
// A zero library.Season.EpisodeCount on every returned row, not a meaningful
// count — the same "don't read this from here" contract a caller relying on
// the wrong Season.EpisodeCount could get wrong silently, which is why the
// method is named for the leaner shape: a caller has to opt into it by name,
// not by a default it could forget to set.
func (r *SeasonRepo) ListByLibraryLean(ctx context.Context, libraryID string) ([]library.Season, error) {
	// INVARIANT: library_id stays qualified as series.library_id; unqualified, a
	// column moved off series binds to the outer row instead of failing (#322).
	return r.list(ctx, scanSeasonLean,
		`SELECT `+seasonColumnsLean+` FROM season s
		  WHERE s.series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)
		  ORDER BY s.series_id, s.number`,
		libraryID)
}

// list runs a season query and collects the rows, scanning each with scan —
// seasonColumns and seasonColumnsLean need different scan functions, since
// they select a different number of columns, so list takes one as a parameter
// and hands it to queryAll rather than being written once per column shape.
func (r *SeasonRepo) list(
	ctx context.Context,
	scan func(rowScanner) (library.Season, error),
	query string,
	args ...any,
) ([]library.Season, error) {
	seasons, err := queryAll(ctx, r.db.reader, scan, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing seasons: %w", translate(err))
	}
	return seasons, nil
}

// DeleteEmptyForLibrary removes every season under a root that holds no
// episode rows at all, and reports how many rows went.
//
// Deliberately "no episode rows", not "no episode with a live media file":
// an episode row survives its file being tombstoned, since issue #98 — the
// cascade from media_file only fires on a real DELETE, which TombstoneMany
// never issues — so a season every one of whose files has
// merely vanished still has real episode rows under it, each carrying the
// identifier a resurrection depends on. Pruning the season on the strength
// of "no *live* episode" would fire season's own ON DELETE CASCADE onto
// those rows in the very same scan that tombstoned their files, destroying
// the identifiers and the progress that named them — the exact loss #98
// exists to prevent, reintroduced one join away from where the tombstone
// was written. This call only ever removes a season once
// MediaFileRepo.ReapTombstoned, or ReapTombstonedIDs, has already taken the
// last of its episode rows for good, so what "empty" means here never had to
// change; what changed is that a season with only tombstoned episodes is not
// empty by this measure, and callers who must not show such a season need to
// filter on live-episode existence at read time instead — see ListBySeries,
// which is the only read here that does. ListByLibraryLean deliberately does
// not; see its own doc.
//
// Scoped to a root because that is the unit a scan reconciles, and reached
// through the same series-scoped subquery as ListByLibraryLean, qualified against
// series for the same reason (#322): were library_id ever to leave series, this
// call fails rather than pruning the empty seasons of every root. It carries an
// obligation with it: a caller must already have settled which episodes under
// this root are gone, because an absent episode reads here as a season to
// delete and this call cannot tell "the episode was removed" from "nobody
// looked". Deleting on the strength of the second would take a season, then the
// series above it, and strand the progress recorded against both.
//
// The scanner discharges that in one of two ways — its removal pass has run for
// the root, or it deliberately skipped the pass because the walk was truncated
// and deleted nothing at all. A root abandoned for an unreadable directory
// never reaches this call.
func (r *SeasonRepo) DeleteEmptyForLibrary(ctx context.Context, libraryID string) (int, error) {
	var removed int64

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			DELETE FROM season
			 WHERE series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)
			   AND NOT EXISTS (SELECT 1 FROM episode WHERE episode.season_id = season.id)`,
			libraryID)
		if err != nil {
			return err
		}
		removed, err = result.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("removing empty seasons: %w", err)
	}
	return int(removed), nil
}

// scanSeason reads one season row in seasonColumns order.
func scanSeason(row rowScanner) (library.Season, error) {
	var (
		season   library.Season
		title    sql.NullString
		mode     string
		desc     sql.NullString
		addedAt  string
		updated  string
		image    sql.NullString
		poster   sql.NullString
		episodes int
	)
	err := row.Scan(&season.ID, &season.SeriesID, &season.Number, &season.FolderName,
		&title, &mode, &desc, &addedAt, &updated, &image, &poster, &episodes)
	if err != nil {
		return library.Season{}, err
	}

	season.Title = stringPtr(title)
	season.NumberingMode = library.NumberingMode(mode)
	season.Description = stringPtr(desc)
	season.ImageID = stringPtr(image)
	season.PosterID = stringPtr(poster)
	season.EpisodeCount = episodes

	if season.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Season{}, err
	}
	if season.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Season{}, err
	}
	return season, nil
}

// scanSeasonLean reads one season row in seasonColumnsLean order — scanSeason
// without the trailing episode_count column, for ListByLibraryLean. The
// returned library.Season.EpisodeCount is always zero; see ListByLibraryLean's
// own doc for why that is safe for its one caller.
func scanSeasonLean(row rowScanner) (library.Season, error) {
	var (
		season  library.Season
		title   sql.NullString
		mode    string
		desc    sql.NullString
		addedAt string
		updated string
		image   sql.NullString
		poster  sql.NullString
	)
	err := row.Scan(&season.ID, &season.SeriesID, &season.Number, &season.FolderName,
		&title, &mode, &desc, &addedAt, &updated, &image, &poster)
	if err != nil {
		return library.Season{}, err
	}

	season.Title = stringPtr(title)
	season.NumberingMode = library.NumberingMode(mode)
	season.Description = stringPtr(desc)
	season.ImageID = stringPtr(image)
	season.PosterID = stringPtr(poster)

	if season.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Season{}, err
	}
	if season.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Season{}, err
	}
	return season, nil
}
