package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// seasonColumns selects a season along with its episode count, which is counted
// rather than stored for the same reason the series counts are.
const seasonColumns = `s.id, s.series_id, s.number, s.folder_name, s.title,
	s.numbering_mode, s.description, s.added_at, s.updated_at,
	(SELECT count(*) FROM episode
	   JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
	  WHERE episode.season_id = s.id) AS episode_count`

// seasonColumnsLean is seasonColumns without the correlated episode_count
// subquery, for a caller that is never going to read library.Season.EpisodeCount.
//
// That subquery runs once per row a query returns, on every one of
// ListByLibraryLean's callers' behalf otherwise — a real cost paid for a column
// nothing reads. See ListByLibraryLean's own doc for the one caller this exists
// for (#320).
const seasonColumnsLean = `s.id, s.series_id, s.number, s.folder_name, s.title,
	s.numbering_mode, s.description, s.added_at, s.updated_at`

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

		var existingID, existingAddedAt string
		err := tx.QueryRowContext(ctx,
			`SELECT id, added_at FROM season WHERE series_id = ? AND number = ?`,
			season.SeriesID, season.Number).Scan(&existingID, &existingAddedAt)

		switch {
		case errors.Is(err, sql.ErrNoRows):
			stored.ID = library.NewID(library.PrefixSeason)
			stored.AddedAt = now
		case err != nil:
			return err
		default:
			stored.ID = existingID
			if stored.AddedAt, err = parseTime(existingAddedAt); err != nil {
				return err
			}
		}

		// Spelled out rather than built from seasonColumns, which is alias-qualified
		// and computes episode_count: a column added there is never written unless added here.
		_, err = tx.ExecContext(ctx, `
			INSERT INTO season (id, series_id, number, folder_name, title, numbering_mode, description, added_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				folder_name = excluded.folder_name,
				title = excluded.title,
				numbering_mode = excluded.numbering_mode,
				description = excluded.description,
				updated_at = excluded.updated_at`,
			stored.ID, stored.SeriesID, stored.Number, stored.FolderName,
			nullString(stored.Title), string(stored.NumberingMode), nullString(stored.Description),
			formatTime(stored.AddedAt), formatTime(stored.UpdatedAt))
		return err
	})
	if err != nil {
		return library.Season{}, fmt.Errorf("writing a season: %w", err)
	}

	// Truncated like every other repository's returned timestamps, so a value from
	// here compares equal to the same row read back later.
	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	// EpisodeCount is read, never written; an upserted value reports what the
	// caller supplied rather than the count seasonColumns computes.
	return stored, nil
}

// Get returns one season by identifier, or ErrNotFound.
//
// Deliberately unfiltered on tombstone state, unlike ListBySeries: a season
// whose episode rows are all tombstoned still comes back from here, with the
// live-only EpisodeCount seasonColumns computes. The #98 filtering is a
// listing concern — it decides what a household is offered — and answering
// ErrNotFound here for a season the index plainly holds would collapse "no
// such identifier" and "nothing under it currently plays" into one answer no
// caller could then tell apart. A caller that must not surface an
// all-tombstoned season reaches it through ListBySeries rather than by
// filtering added here; if some future caller cannot, the filter belongs on
// the query that hands out the identifier, not on this lookup.
//
// Nothing outside a test calls this yet: the contract has no get-a-season
// operation, and internal/api reaches a series' seasons through ListBySeries.
func (r *SeasonRepo) Get(ctx context.Context, id string) (library.Season, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+seasonColumns+` FROM season s WHERE s.id = ?`, id)

	season, err := scanSeason(row)
	if err != nil {
		return library.Season{}, fmt.Errorf("reading a season: %w", translate(err))
	}
	return season, nil
}

// ListBySeries returns a series' seasons, ordered by season number, excluding
// one that has episode rows and every one of them is tombstoned.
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
	return r.list(ctx, scanSeason, `
		SELECT `+seasonColumns+` FROM season s
		WHERE s.series_id = ?
		  -- INVARIANT: this "live episode" test and seasonColumns' own episode_count
		  -- subquery must keep agreeing on what "live" means (mf.deleted_at IS NULL).
		  -- Together they guarantee a season this query returns has episode_count >= 1
		  -- or no episode rows at all — never episode_count = 0 with hidden rows
		  -- underneath. Change one without the other and that stops holding, silently.
		  AND (
		    NOT EXISTS (SELECT 1 FROM episode WHERE episode.season_id = s.id)
		    OR EXISTS (
		      -- mf here is this subquery's own alias, a separate scope from the mf
		      -- seasonColumns' correlated subquery introduces above for episode_count
		      -- — the two never collide today only because both stay correlated
		      -- subqueries. A rewrite that joins media_file AS mf at this query's top
		      -- level instead would still parse, but silently stop being the same join
		      -- seasonColumns computes its count from.
		      SELECT 1 FROM episode
		      JOIN media_file mf ON mf.id = episode.media_file_id AND mf.deleted_at IS NULL
		      WHERE episode.season_id = s.id
		    )
		  )
		ORDER BY s.number`,
		seriesID)
}

// ListByLibrary returns every season under a root, grouped by series and
// ordered by season number within each — the whole-root counterpart to
// ListBySeries, for a caller that would otherwise ask once per series.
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
// EpisodeCount included: this is the shape an API-facing caller needs. The
// scanner's own read of a root's seasons, which never reads EpisodeCount, goes
// through ListByLibraryLean instead (#320) — which leaves nothing outside a
// test calling this today, since internal/api reaches seasons one series at a
// time through ListBySeries. Note also that it is unfiltered on tombstone
// state where ListBySeries is not: it lists every season row under the root,
// with only its EpisodeCount reading live episodes. A caller that must not
// surface an all-tombstoned season wants ListBySeries.
func (r *SeasonRepo) ListByLibrary(ctx context.Context, libraryID string) ([]library.Season, error) {
	return r.list(ctx, scanSeason,
		`SELECT `+seasonColumns+` FROM season s
		  WHERE s.series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)
		  ORDER BY s.series_id, s.number`,
		libraryID)
}

// ListByLibraryLean is ListByLibrary without EpisodeCount.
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
// the wrong Season.EpisodeCount could get wrong silently, which is why this is
// a distinctly named method rather than a flag on ListByLibrary: a caller has
// to opt into the leaner shape by name, not by a default it could forget to
// set.
func (r *SeasonRepo) ListByLibraryLean(ctx context.Context, libraryID string) ([]library.Season, error) {
	// INVARIANT: library_id stays qualified as series.library_id, as in ListByLibrary;
	// unqualified, a column moved off series binds to the outer row instead of failing (#322).
	return r.list(ctx, scanSeasonLean,
		`SELECT `+seasonColumnsLean+` FROM season s
		  WHERE s.series_id IN (SELECT series.id FROM series WHERE series.library_id = ?)
		  ORDER BY s.series_id, s.number`,
		libraryID)
}

// list runs a season query and collects the rows, scanning each with scan —
// seasonColumns and seasonColumnsLean need different scan functions, since
// they select a different number of columns, so the loop takes one as a
// parameter rather than being written once per column shape.
func (r *SeasonRepo) list(
	ctx context.Context,
	scan func(rowScanner) (library.Season, error),
	query string,
	args ...any,
) ([]library.Season, error) {
	rows, err := r.db.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing seasons: %w", translate(err))
	}
	defer rows.Close()

	var seasons []library.Season
	for rows.Next() {
		season, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("listing seasons: %w", translate(err))
		}
		seasons = append(seasons, season)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing seasons: %w", translate(err))
	}
	return seasons, nil
}

// DeleteEmptyForLibrary removes every season under a root that holds no
// episode rows at all, and reports how many rows went.
//
// Deliberately "no episode rows", not "no episode with a live media file":
// an episode row survives its file being tombstoned, since issue #98 — the
// cascade from media_file only fires on a real DELETE, which Tombstone/
// TombstoneMany never issue — so a season every one of whose files has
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
// which is the only read here that does. SeasonRepo.Get deliberately does not;
// see its own doc.
//
// Scoped to a root because that is the unit a scan reconciles, and reached
// through the same series-scoped subquery as ListByLibrary, qualified against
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
		episodes int
	)
	err := row.Scan(&season.ID, &season.SeriesID, &season.Number, &season.FolderName,
		&title, &mode, &desc, &addedAt, &updated, &episodes)
	if err != nil {
		return library.Season{}, err
	}

	season.Title = stringPtr(title)
	season.NumberingMode = library.NumberingMode(mode)
	season.Description = stringPtr(desc)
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
	)
	err := row.Scan(&season.ID, &season.SeriesID, &season.Number, &season.FolderName,
		&title, &mode, &desc, &addedAt, &updated)
	if err != nil {
		return library.Season{}, err
	}

	season.Title = stringPtr(title)
	season.NumberingMode = library.NumberingMode(mode)
	season.Description = stringPtr(desc)

	if season.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Season{}, err
	}
	if season.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Season{}, err
	}
	return season, nil
}
