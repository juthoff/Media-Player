package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// movieColumns is the column list every movie query selects, in the order
// scanMovie reads them. Unqualified: used both as Upsert's INSERT column
// list, where a table-qualified name would not parse, and by
// ListIncludingTombstoned's query, which joins nothing and so has no
// ambiguity to resolve.
const movieColumns = `id, library_id, media_file_id, title, year, duration_seconds,
	image_id, description, added_at, updated_at`

// movieSelectColumns is movieColumns qualified against the m alias, for a
// query that joins media_file — movie and media_file both have an id and a
// library_id column, so an unqualified select through that join would be
// ambiguous. Built from movieColumns rather than written out beside it, so
// the two cannot drift and scanMovie reads either (#1417).
// Being a var, it trips gosec G202 where a database/sql call concatenates it
// directly: Get, hence its nolint, but not a query handed on to list.
var movieSelectColumns = qualifyColumns("m", movieColumns)

// MovieRepo reads and writes films.
type MovieRepo struct {
	// db is the open index.
	db *DB
}

// Upsert writes a film, keyed on the media file it plays from.
//
// The file is the identity: one file is one film, and re-parsing a filename
// must update the existing row rather than create a second one beside it. The
// returned value carries the identifier and timestamps as stored.
//
// movie.Genres replaces the film's genre rows whole, in its order, in the same
// transaction as the row itself, so a nil Genres clears them; a reader never
// sees the film beside another write's genres.
func (r *MovieRepo) Upsert(ctx context.Context, movie library.Movie) (library.Movie, error) {
	var stored library.Movie

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now()
		stored = movie
		stored.UpdatedAt = now

		var existingID, existingAddedAt string
		err := tx.QueryRowContext(ctx,
			`SELECT id, added_at FROM movie WHERE media_file_id = ?`,
			movie.MediaFileID).Scan(&existingID, &existingAddedAt)

		switch {
		case errors.Is(err, sql.ErrNoRows):
			stored.ID = library.NewID(library.PrefixMovie)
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
			INSERT INTO movie (`+movieColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				library_id = excluded.library_id,
				title = excluded.title,
				year = excluded.year,
				duration_seconds = excluded.duration_seconds,
				image_id = excluded.image_id,
				description = excluded.description,
				updated_at = excluded.updated_at`,
			stored.ID, stored.LibraryID, stored.MediaFileID, stored.Title,
			nullInt(stored.Year), nullFloat64(stored.DurationSeconds), nullString(stored.ImageID),
			nullString(stored.Description),
			formatTime(stored.AddedAt), formatTime(stored.UpdatedAt))
		if err != nil {
			return err
		}
		return replaceGenres(ctx, tx, movieGenres, stored.ID, existingID != "", stored.Genres)
	})
	if err != nil {
		return library.Movie{}, fmt.Errorf("writing a movie: %w", err)
	}

	stored.AddedAt = stored.AddedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	return stored, nil
}

// Get returns one film by identifier, or ErrNotFound — including for one
// whose file is currently tombstoned, which reads as unknown rather than as
// found-but-unplayable: a household should not be able to open a title for a
// file the mount no longer has, any more than it could before issue #98, when
// the row would already have been gone.
func (r *MovieRepo) Get(ctx context.Context, id string) (library.Movie, error) {
	//nolint:gosec // movieSelectColumns is built once from a constant; every value is bound
	row := r.db.reader.QueryRowContext(ctx, `
		SELECT `+movieSelectColumns+`
		FROM movie m
		JOIN media_file mf ON mf.id = m.media_file_id AND mf.deleted_at IS NULL
		WHERE m.id = ?`, id)

	movie, err := scanMovie(row)
	if err != nil {
		return library.Movie{}, fmt.Errorf("reading a movie: %w", translate(err))
	}
	genres, err := loadGenres(ctx, r.db.reader,
		`SELECT movie_id, genre FROM movie_genre WHERE movie_id = ? ORDER BY position`, id)
	if err != nil {
		return library.Movie{}, fmt.Errorf("reading a movie's genres: %w", translate(err))
	}
	movie.Genres = genres[movie.ID]
	return movie, nil
}

// List returns films ordered by title, excluding one whose file is currently
// tombstoned — see Get's own doc for why. libraryID is optional: an empty one
// lists every film in the collection, which is what the API's movie listing
// asks for. The ordering is by title across all roots rather than within
// each, which is why the supporting index is not scoped to a library.
func (r *MovieRepo) List(ctx context.Context, libraryID string) ([]library.Movie, error) {
	query := `SELECT ` + movieSelectColumns + `
		FROM movie m
		JOIN media_file mf ON mf.id = m.media_file_id AND mf.deleted_at IS NULL`
	var args []any
	if libraryID != "" {
		query += ` WHERE m.library_id = ?`
		args = append(args, libraryID)
	}
	query += ` ORDER BY m.title, m.id`
	return r.list(ctx, libraryID, query, args...)
}

// ListIncludingTombstoned is List without the tombstone filter, for
// scanner.loadRoot's own pre-removal snapshot, which must see a
// tombstone-backed row to resurrect it correctly — carrying its cached
// ImageID forward rather than clearing it, and skipping a redundant write —
// the same reason MediaFileRepo.ListByLibrary stays unfiltered. Nothing
// outside the scanner should call this: an API caller wants List.
func (r *MovieRepo) ListIncludingTombstoned(ctx context.Context, libraryID string) ([]library.Movie, error) {
	query := `SELECT ` + movieColumns + ` FROM movie`
	var args []any
	if libraryID != "" {
		query += ` WHERE library_id = ?`
		args = append(args, libraryID)
	}
	query += ` ORDER BY title, id`
	return r.list(ctx, libraryID, query, args...)
}

// list runs a movie query and collects the rows, each with its genres. The two
// listings above differ only in their filter, so the loop — and the one genre
// query beside it, scoped to the same root, or to every root for an empty
// libraryID — is written once. The genre query takes no notice of tombstones:
// a genre of a film the listing left out is simply never looked up.
func (r *MovieRepo) list(ctx context.Context, libraryID, query string, args ...any) ([]library.Movie, error) {
	rows, err := r.db.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing movies: %w", translate(err))
	}
	defer rows.Close()

	var movies []library.Movie
	for rows.Next() {
		movie, err := scanMovie(rows)
		if err != nil {
			return nil, fmt.Errorf("listing movies: %w", translate(err))
		}
		movies = append(movies, movie)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing movies: %w", translate(err))
	}

	genreQuery := `SELECT g.movie_id, g.genre FROM movie_genre g JOIN movie m ON m.id = g.movie_id`
	var genreArgs []any
	if libraryID != "" {
		genreQuery += ` WHERE m.library_id = ?`
		genreArgs = append(genreArgs, libraryID)
	}
	genres, err := loadGenres(ctx, r.db.reader, genreQuery+` ORDER BY g.movie_id, g.position`, genreArgs...)
	if err != nil {
		return nil, fmt.Errorf("listing movies' genres: %w", translate(err))
	}
	for i := range movies {
		movies[i].Genres = genres[movies[i].ID]
	}
	return movies, nil
}

// scanMovie reads one movie row in movieColumns order.
func scanMovie(row rowScanner) (library.Movie, error) {
	var (
		movie    library.Movie
		year     sql.NullInt64
		duration sql.NullFloat64
		imageID  sql.NullString
		desc     sql.NullString
		addedAt  string
		updated  string
	)
	err := row.Scan(&movie.ID, &movie.LibraryID, &movie.MediaFileID, &movie.Title,
		&year, &duration, &imageID, &desc, &addedAt, &updated)
	if err != nil {
		return library.Movie{}, err
	}

	movie.Year = intPtr(year)
	movie.DurationSeconds = float64Ptr(duration)
	movie.ImageID = stringPtr(imageID)
	movie.Description = stringPtr(desc)

	if movie.AddedAt, err = parseTime(addedAt); err != nil {
		return library.Movie{}, err
	}
	if movie.UpdatedAt, err = parseTime(updated); err != nil {
		return library.Movie{}, err
	}
	return movie, nil
}
