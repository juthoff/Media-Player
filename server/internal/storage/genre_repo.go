package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// genreTable names one of the genre join tables — 0011_title_genres.sql's two
// and 0015_series_genres.sql's one — and the column in it that references the
// title. The two are spliced into SQL text, so they only ever come from the
// values below, never from a caller.
type genreTable struct {
	// table is the join table's name.
	table string
	// titleColumn is its column holding the title's identifier.
	titleColumn string
}

// errGenreWrite marks a failure in replaceGenres from upsertOne, so
// EpisodeRepo.UpsertMany can tell it apart from the slot conflict it carries on
// past. It wraps the driver's error rather than replacing it, so translate
// still sees the cause on the way out of writeTx.
var errGenreWrite = errors.New("storage: writing a title's genres")

var (
	// movieGenres is a film's genres.
	movieGenres = genreTable{table: "movie_genre", titleColumn: "movie_id"}
	// episodeGenres is an episode's genres.
	episodeGenres = genreTable{table: "episode_genre", titleColumn: "episode_id"}
	// seriesGenres is a series folder's tvshow.nfo genres — Series.FolderGenres,
	// not the rolled-up list a client sees.
	seriesGenres = genreTable{table: "series_genre", titleColumn: "series_id"}
)

// effectiveSeriesGenres is the one place a series' visible genres are chosen
// (ADR 0024): its episodes' rollup when that names anything, its folder's
// tvshow.nfo genres otherwise, and never the two merged. A non-nil check is
// enough because library.RollupGenres returns nil, never an empty list, for
// episodes that carry nothing.
func effectiveSeriesGenres(rolled, folder []string) []string {
	if rolled != nil {
		return rolled
	}
	return folder
}

// replaceGenres makes genres the whole of the title id's genre rows, in
// order, inside the caller's transaction — the same one that wrote the
// title's own row, so a reader never sees a title beside another write's
// genres. The old rows are deleted rather than diffed: a title holds a handful,
// and its row is only written at all when something about it changed.
//
// existed says whether the title's row was there before this write. A title
// just minted has no genre rows to delete, and an untagged one none to insert,
// so the common first scan of a large library costs no statement here at all —
// a scan of a few thousand episodes is otherwise measurably slower for a
// DELETE per row that never matches.
func replaceGenres(ctx context.Context, tx *sql.Tx, into genreTable, id string, existed bool, genres []string) error {
	if existed {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM `+into.table+` WHERE `+into.titleColumn+` = ?`, id); err != nil { //nolint:gosec // table and column come from this package's fixed genreTable values; the id is bound
			return err
		}
	}
	for position, genre := range genres {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO `+into.table+` (`+into.titleColumn+`, position, genre) VALUES (?, ?, ?)`, //nolint:gosec // table and column come from this package's fixed genreTable values; every value is bound
			id, position, genre); err != nil {
			return err
		}
	}
	return nil
}

// loadGenres runs a query selecting (title identifier, genre) pairs, ordered by
// title and then position, and groups them per title. A listing calls it once
// beside its own query and looks each row's genres up in the result, rather
// than asking per row; a title with none is simply absent from the map, which
// reads back as nil.
//
// It is a separate statement from the listing's own, not a join folded into
// it: movieColumns and episodeColumns double as INSERT column lists, and a
// list per row has no column shape SQLite can return without an aggregate
// whose order it does not promise. The scanner is the index's one writer and
// writes a title and its genres in one transaction, so the gap between the two
// statements can at worst show a title read during a scan beside genres one
// write newer — the same exposure internal/api's several reads per detail
// response already have.
func loadGenres(ctx context.Context, reader *sql.DB, query string, args ...any) (map[string][]string, error) {
	rows, err := reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	genres := make(map[string][]string)
	for rows.Next() {
		var id, genre string
		if err := rows.Scan(&id, &genre); err != nil {
			return nil, err
		}
		genres[id] = append(genres[id], genre)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return genres, nil
}

// seriesGenreRollup computes the episode half of Series.Genres for every series
// a query scopes to — effectiveSeriesGenres weighs it against FolderGenres: it
// reads the genres of their episodes whose file is not tombstoned, grouped
// per episode in season and episode order, and hands each series' episodes to
// library.RollupGenres. scope is a WHERE condition on the episode alias e, and
// args are its parameters.
//
// Rolled up in Go rather than in SQL because the rule compares genres by
// library.GenreKey, which folds case beyond ASCII where SQLite's NOCASE does
// not, and keeps the earliest episode's spelling — neither of which a GROUP BY
// expresses without restating the fold.
func seriesGenreRollup(ctx context.Context, reader *sql.DB, scope string, args ...any) (map[string][]string, error) {
	//nolint:gosec // scope is a condition this package writes as a literal, with its values in args
	rows, err := reader.QueryContext(ctx, `
		SELECT e.series_id, e.id, g.genre
		  FROM episode_genre g
		  JOIN episode e ON e.id = g.episode_id
		  JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
		 WHERE `+scope+`
		 ORDER BY e.series_id, e.season_number, e.episode_number, e.id, g.position`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading series genres: %w", translate(err))
	}
	defer rows.Close()

	// perSeries holds each series' episodes' genre lists in the order read.
	perSeries := make(map[string][][]string)
	lastEpisode := ""
	for rows.Next() {
		var seriesID, episodeID, genre string
		if err := rows.Scan(&seriesID, &episodeID, &genre); err != nil {
			return nil, fmt.Errorf("reading series genres: %w", translate(err))
		}
		// A change of episode is a new list, which holds only because e.id is in
		// the ORDER BY: the number is unique per season_id, not per season_number.
		episodes := perSeries[seriesID]
		if episodeID != lastEpisode {
			episodes = append(episodes, nil)
			lastEpisode = episodeID
		}
		episodes[len(episodes)-1] = append(episodes[len(episodes)-1], genre)
		perSeries[seriesID] = episodes
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading series genres: %w", translate(err))
	}

	rolled := make(map[string][]string, len(perSeries))
	for seriesID, episodes := range perSeries {
		rolled[seriesID] = library.RollupGenres(episodes)
	}
	return rolled, nil
}
