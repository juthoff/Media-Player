package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// UnmatchedFileRepo reads and writes the files a scan could not place.
type UnmatchedFileRepo struct {
	// db is the open index.
	db *DB
}

// ReplaceForLibrary replaces a root's whole set of unmatched files in one
// transaction.
//
// Replacing rather than merging is what makes the table a report of the last
// scan instead of an accumulating log. A file that has since been renamed
// correctly has to stop being listed, and a scan knows the complete set for the
// root it just walked, so working out which individual rows to retire would be
// more code for a worse answer.
//
// The whole thing is one transaction so that a scan which fails partway leaves
// the previous report intact rather than a half-erased one.
func (r *UnmatchedFileRepo) ReplaceForLibrary(ctx context.Context, libraryID string, files []library.UnmatchedFile) error {
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM unmatched_file WHERE library_id = ?`, libraryID); err != nil {
			return err
		}

		now := formatTime(time.Now())
		for _, file := range files {
			seenAt := now
			if !file.SeenAt.IsZero() {
				seenAt = formatTime(file.SeenAt)
			}
			id := file.ID
			if id == "" {
				id = library.NewID(library.PrefixUnmatched)
			}
			_, err := tx.ExecContext(ctx,
				`INSERT INTO unmatched_file (id, library_id, path, reason, seen_at)
				 VALUES (?, ?, ?, ?, ?)`,
				id, libraryID, file.Path, file.Reason, seenAt)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("recording unmatched files: %w", err)
	}
	return nil
}

// ListByLibrary returns a root's unmatched files, most recently seen first.
//
// Nothing the server ships calls it: the report a client is served comes from
// the scanner's own memory of its last run, not from this table. It is kept as
// the table's one reader because the tests of internal/scanner assert on the
// stored rows through a *DB alone, and this package hands out no SQL handle
// and no index path they could read the table with instead — removing it
// would mean exporting one of those, which is more surface than this (#1475).
func (r *UnmatchedFileRepo) ListByLibrary(ctx context.Context, libraryID string) ([]library.UnmatchedFile, error) {
	files, err := queryAll(ctx, r.db.reader, scanUnmatchedFile,
		`SELECT id, library_id, path, reason, seen_at FROM unmatched_file
		 WHERE library_id = ? ORDER BY seen_at DESC, path`, libraryID)
	if err != nil {
		return nil, fmt.Errorf("listing unmatched files: %w", translate(err))
	}
	return files, nil
}

// scanUnmatchedFile reads one unmatched-file row, in the column order
// ListByLibrary's SELECT selects them — there is no unmatchedColumns const to
// check that order against, because ListByLibrary is the table's only query.
func scanUnmatchedFile(row rowScanner) (library.UnmatchedFile, error) {
	var (
		file   library.UnmatchedFile
		libID  sql.NullString
		seenAt string
	)
	// path and reason are both NOT NULL TEXT, so transposing them scans without
	// error and silently swaps the values. Order must match the SELECT above.
	if err := row.Scan(&file.ID, &libID, &file.Path, &file.Reason, &seenAt); err != nil {
		return library.UnmatchedFile{}, err
	}
	file.LibraryID = stringPtr(libID)

	var err error
	if file.SeenAt, err = parseTime(seenAt); err != nil {
		return library.UnmatchedFile{}, err
	}
	return file, nil
}
