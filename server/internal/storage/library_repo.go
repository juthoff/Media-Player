package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// LibraryRepo reads and writes the configured library roots.
type LibraryRepo struct {
	// db is the open index. Repositories hold nothing else: they are cheap
	// value wrappers built on demand rather than long-lived objects.
	db *DB
}

// Sync reconciles the configured roots into the index and returns them as
// stored, in the order they were configured.
//
// Matching is by path and then by name — see findRoot for why both, and what
// breaks with only the first. The configuration file has no identifier field,
// so a root matching neither is new and gets one minted; one that matches is
// updated in place, keeping the identifier every media_file, movie and series
// row already references.
//
// It never deletes. A root dropped from the configuration leaves its rows
// behind, deliberately: a typo in the add-on options would otherwise wipe an
// index, and the recovery path is a full rescan of the whole collection.
// Removing a root is an explicit administrative act, not a side effect of
// editing a form.
func (r *LibraryRepo) Sync(ctx context.Context, configured []library.Library) ([]library.Library, error) {
	synced := make([]library.Library, 0, len(configured))

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now()
		for _, want := range configured {
			stored, err := syncOne(ctx, tx, want, now)
			if err != nil {
				// Name the root rather than letting a bare constraint violation
				// reach the operator: this error surfaces at startup, and
				// "storage: constraint violated" with three roots configured
				// says nothing about which one to go and look at.
				return fmt.Errorf("library %q: %w", want.Name, err)
			}
			// Truncated like every other repository's returned timestamps, so a
			// value from here compares equal to the same row read back later.
			stored.CreatedAt = stored.CreatedAt.UTC().Truncate(time.Second)
			stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
			synced = append(synced, stored)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reconciling library roots: %w", err)
	}
	return synced, nil
}

// syncOne reconciles a single configured root inside an open transaction.
func syncOne(ctx context.Context, tx *sql.Tx, want library.Library, now time.Time) (library.Library, error) {
	stored, found, err := findRoot(ctx, tx, want)
	if err != nil {
		return library.Library{}, err
	}

	if !found {
		stamp := formatTime(now)
		stored = library.Library{
			ID:        library.NewID(library.PrefixLibrary),
			Name:      want.Name,
			Type:      want.Type,
			Path:      want.Path,
			CreatedAt: now,
			UpdatedAt: now,
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO library (id, name, type, path, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			stored.ID, stored.Name, string(stored.Type), stored.Path, stamp, stamp)
		if err != nil {
			return library.Library{}, err
		}
		return stored, nil
	}

	// Only write when something actually changed, so that restarting the server
	// does not touch updated_at on every root every time.
	if stored.Name == want.Name && stored.Type == want.Type && stored.Path == want.Path {
		return stored, nil
	}

	stamp := formatTime(now)
	_, err = tx.ExecContext(ctx,
		`UPDATE library SET name = ?, type = ?, path = ?, updated_at = ? WHERE id = ?`,
		want.Name, string(want.Type), want.Path, stamp, stored.ID)
	if err != nil {
		return library.Library{}, err
	}
	stored.Name = want.Name
	stored.Type = want.Type
	stored.Path = want.Path
	stored.UpdatedAt = now
	return stored, nil
}

// findRoot locates the row a configured root corresponds to, by path and then
// by name, reporting whether it found one.
//
// The two-step lookup is what makes a remount survivable. Path is tried first
// because it is a root's identity: the same directory declared under a new
// display name is plainly the same library. But a root can also keep its name
// and move — an operator repoints an unreliable NAS mount from /media/movies to
// /mnt/movies — and matching on path alone would treat that as a new library.
// Since Sync never deletes, the old row would still be holding that name, and
// library_name_unique would reject the insert. Sync would then fail, run would
// return, and the supervisor would restart the container into exactly the same
// failure: an unbootable server caused by an operator editing a path.
//
// Matching the name second, and updating the path in place, keeps the root's
// identifier stable through the move, so every media_file, movie and series row
// already pointing at it stays attached.
func findRoot(ctx context.Context, tx *sql.Tx, want library.Library) (library.Library, bool, error) {
	const query = `SELECT id, name, type, path, created_at, updated_at FROM library WHERE `

	for _, lookup := range []struct {
		where string
		arg   string
	}{
		{"path = ?", want.Path},
		{"name = ?", want.Name},
	} {
		stored, err := scanLibrary(tx.QueryRowContext(ctx, query+lookup.where, lookup.arg))
		switch {
		case errors.Is(err, sql.ErrNoRows):
			continue
		case err != nil:
			return library.Library{}, false, err
		}
		return stored, true, nil
	}
	return library.Library{}, false, nil
}

// List returns every root ever synced into the index, ordered by name — not
// only the ones this boot was configured with, since Sync never deletes a row.
// The configured set is what Sync returns, and a caller that must not reach a
// dropped root takes that instead.
func (r *LibraryRepo) List(ctx context.Context) ([]library.Library, error) {
	rows, err := r.db.reader.QueryContext(ctx,
		`SELECT id, name, type, path, created_at, updated_at FROM library ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("listing library roots: %w", translate(err))
	}
	defer rows.Close()

	var libraries []library.Library
	for rows.Next() {
		lib, err := scanLibrary(rows)
		if err != nil {
			return nil, fmt.Errorf("listing library roots: %w", translate(err))
		}
		libraries = append(libraries, lib)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing library roots: %w", translate(err))
	}
	return libraries, nil
}

// Get returns one root by identifier, or ErrNotFound.
func (r *LibraryRepo) Get(ctx context.Context, id string) (library.Library, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT id, name, type, path, created_at, updated_at FROM library WHERE id = ?`, id)

	lib, err := scanLibrary(row)
	if err != nil {
		return library.Library{}, fmt.Errorf("reading a library root: %w", translate(err))
	}
	return lib, nil
}

// rowScanner is the part of *sql.Row and *sql.Rows the scan helpers need. It
// lets one function serve both a single-row read and a loop over many, which is
// what keeps the column list in this file written exactly once per table.
type rowScanner interface {
	// Scan reads the current row's columns into dest, in the order the query
	// selected them, and reports sql.ErrNoRows when there is no row to read —
	// the behaviour *sql.Row and *sql.Rows already share.
	Scan(dest ...any) error
}

// scanLibrary reads one library row in the column order every query in this
// file selects.
func scanLibrary(row rowScanner) (library.Library, error) {
	var (
		lib                  library.Library
		libType              string
		createdAt, updatedAt string
	)
	if err := row.Scan(&lib.ID, &lib.Name, &libType, &lib.Path, &createdAt, &updatedAt); err != nil {
		return library.Library{}, err
	}
	lib.Type = library.Type(libType)

	var err error
	if lib.CreatedAt, err = parseTime(createdAt); err != nil {
		return library.Library{}, err
	}
	if lib.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return library.Library{}, err
	}
	return lib, nil
}
