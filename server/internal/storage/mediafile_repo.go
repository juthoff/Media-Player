package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// mediaFileColumns is the column list every media_file query selects, in the
// order scanMediaFile reads them. Writing it once is what keeps that function
// and its callers from drifting apart as the table grows.
const mediaFileColumns = `id, library_id, relative_path, size_bytes, mtime_unix_nano,
	container, video_codec, audio_codec, duration_seconds, width, height, pix_fmt,
	bits_per_raw_sample, video_stream_index, bitrate_bps, faststart, playable,
	playability_reason, probed_at, created_at, updated_at`

// MediaFileRepo reads and writes the indexed files.
type MediaFileRepo struct {
	// db is the open index.
	db *DB
}

// Upsert writes a file, minting an identifier for one the index has not seen at
// that location and reusing the existing one otherwise.
//
// Reusing the identifier is the point. It is what makes an identifier stable
// across a rescan, and therefore what stops a re-probe from orphaning the
// playback progress recorded against the title this file belongs to. The
// returned value carries the identifier and timestamps as stored.
func (r *MediaFileRepo) Upsert(ctx context.Context, file library.MediaFile) (library.MediaFile, error) {
	var stored library.MediaFile

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now()
		stored = file
		stored.UpdatedAt = now

		var existingID, existingCreatedAt string
		err := tx.QueryRowContext(ctx,
			`SELECT id, created_at FROM media_file WHERE library_id = ? AND relative_path = ?`,
			file.LibraryID, file.RelativePath).Scan(&existingID, &existingCreatedAt)

		switch {
		case errors.Is(err, sql.ErrNoRows):
			stored.ID = library.NewID(library.PrefixMediaFile)
			stored.CreatedAt = now
		case err != nil:
			return err
		default:
			stored.ID = existingID
			if stored.CreatedAt, err = parseTime(existingCreatedAt); err != nil {
				return err
			}
		}

		// Four lists in lockstep by hand: mediaFileColumns, the VALUES
		// placeholders, this SET clause and the bound arguments below. Three of
		// the four fail loudly on a mismatched count; the SET clause does not —
		// a column left out of it inserts correctly on a new row and then never
		// updates again, so a re-probe of an existing file keeps the stale
		// value silently. id, library_id, relative_path and created_at are
		// missing from it on purpose: Upsert's own contract above is that
		// those survive a re-probe unchanged.
		_, err = tx.ExecContext(ctx, `
			INSERT INTO media_file (`+mediaFileColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				size_bytes = excluded.size_bytes,
				mtime_unix_nano = excluded.mtime_unix_nano,
				container = excluded.container,
				video_codec = excluded.video_codec,
				audio_codec = excluded.audio_codec,
				duration_seconds = excluded.duration_seconds,
				width = excluded.width,
				height = excluded.height,
				pix_fmt = excluded.pix_fmt,
				bits_per_raw_sample = excluded.bits_per_raw_sample,
				video_stream_index = excluded.video_stream_index,
				bitrate_bps = excluded.bitrate_bps,
				faststart = excluded.faststart,
				playable = excluded.playable,
				playability_reason = excluded.playability_reason,
				probed_at = excluded.probed_at,
				updated_at = excluded.updated_at`,
			stored.ID, stored.LibraryID, stored.RelativePath, stored.SizeBytes,
			stored.ModTime.UnixNano(),
			nullString(stored.Container), nullString(stored.VideoCodec), nullString(stored.AudioCodec),
			nullFloat64(stored.DurationSeconds), nullInt(stored.Width), nullInt(stored.Height),
			nullString(stored.PixFmt), nullInt64(stored.BitsPerRawSample), nullInt(stored.VideoStreamIndex),
			nullInt64(stored.BitrateBps), nullBool(stored.Faststart), stored.Playable,
			nullString(stored.PlayabilityReason), nullTime(stored.ProbedAt),
			formatTime(stored.CreatedAt), formatTime(stored.UpdatedAt))
		return err
	})
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("writing an indexed file: %w", err)
	}

	// Return the timestamps as they were stored rather than as they were
	// computed, so a caller comparing a returned value against a later read
	// does not trip over the sub-second precision that storage discards.
	stored.CreatedAt = stored.CreatedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	return stored, nil
}

// GetByLocation returns the file at a path under a root, or ErrNotFound.
//
// This is the lookup a scan performs per file, to decide from the stored size
// and modification time whether the file needs probing again.
func (r *MediaFileRepo) GetByLocation(ctx context.Context, libraryID, relativePath string) (library.MediaFile, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+mediaFileColumns+` FROM media_file WHERE library_id = ? AND relative_path = ?`,
		libraryID, relativePath)

	file, err := scanMediaFile(row)
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("reading an indexed file: %w", translate(err))
	}
	return file, nil
}

// Get returns one file by identifier, or ErrNotFound.
func (r *MediaFileRepo) Get(ctx context.Context, id string) (library.MediaFile, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+mediaFileColumns+` FROM media_file WHERE id = ?`, id)

	file, err := scanMediaFile(row)
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("reading an indexed file: %w", translate(err))
	}
	return file, nil
}

// ListByLibrary returns every indexed file under a root, ordered by path.
//
// A scan uses it to find the files that have disappeared: the paths the index
// holds, minus the paths the walk saw, are the rows to delete.
func (r *MediaFileRepo) ListByLibrary(ctx context.Context, libraryID string) ([]library.MediaFile, error) {
	rows, err := r.db.reader.QueryContext(ctx,
		`SELECT `+mediaFileColumns+` FROM media_file WHERE library_id = ? ORDER BY relative_path`,
		libraryID)
	if err != nil {
		return nil, fmt.Errorf("listing indexed files: %w", err)
	}
	defer rows.Close()

	var files []library.MediaFile
	for rows.Next() {
		file, err := scanMediaFile(rows)
		if err != nil {
			return nil, fmt.Errorf("listing indexed files: %w", err)
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing indexed files: %w", err)
	}
	return files, nil
}

// Delete removes a file and, by cascade, the movie or episode that played from
// it. Deleting one that is not there is not an error: a scan removing a file it
// has already removed has nothing to report.
func (r *MediaFileRepo) Delete(ctx context.Context, id string) error {
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM media_file WHERE id = ?`, id)
		return err
	})
	if err != nil {
		return fmt.Errorf("removing an indexed file: %w", err)
	}
	return nil
}

// deleteManyChunkSize bounds how many ids DeleteMany binds into one DELETE
// statement. SQLite caps the bound parameters a single statement may carry —
// modernc.org/sqlite builds with a limit of 32766 — and a root's removal pass
// can legitimately hand DeleteMany every row maxWalkedFiles allows, which is
// well past that ceiling. Chunking well under it keeps one statement always
// valid, however large the batch, at the cost of more than one DELETE for a
// removal pass big enough to need it — which is still far fewer than the one
// per row this method exists to avoid.
const deleteManyChunkSize = 500

// deleteManyPlaceholders is the "?,?,...,?" placeholder list for a full
// deleteManyChunkSize chunk, built once rather than by every full chunk a
// large removal pass issues. DeleteMany only recomputes it for a batch's
// final, possibly shorter chunk.
var deleteManyPlaceholders = strings.Repeat("?,", deleteManyChunkSize-1) + "?"

// DeleteMany removes a set of files and, by cascade, the movies or episodes
// that played from them — the batch counterpart to Delete, for a removal pass
// that has a whole root's vanished rows in hand at once. The whole set goes in
// one transaction rather than one per id, so the call is all-or-nothing: a
// failure leaves every row standing rather than a root emptied partway
// through, however many statements the transaction took to issue.
//
// An id that is not there is not an error, for Delete's reason: a scan
// removing a file it has already removed has nothing to report. An empty or
// nil ids opens no transaction at all — not only a saving on the rescan where
// nothing vanished, which is the common case rather than the edge one, but a
// necessity, since a DELETE with an empty IN list does not parse.
//
// ids is split into deleteManyChunkSize-sized groups, each its own DELETE with
// an IN list, all inside the one transaction — so no single statement's bound
// parameters can cross SQLite's own limit on those, no matter how large ids
// is, while the whole call still commits or rolls back as one unit.
func (r *MediaFileRepo) DeleteMany(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// remaining is a cursor local to this call, deliberately not ids itself:
		// writeTx runs this closure once today, but a closure that consumed its
		// own captured parameter would issue no DELETEs and report success on a
		// hypothetical second run, rather than repeating the whole batch.
		remaining := ids
		// args' backing array is reused across chunks — sized once to the chunk
		// cap and resliced, rather than a fresh allocation per chunk.
		args := make([]any, min(len(ids), deleteManyChunkSize))
		for len(remaining) > 0 {
			chunk := remaining
			if len(chunk) > deleteManyChunkSize {
				chunk = chunk[:deleteManyChunkSize]
			}
			remaining = remaining[len(chunk):]

			for i, id := range chunk {
				args[i] = id
			}
			placeholders := deleteManyPlaceholders
			if len(chunk) != deleteManyChunkSize {
				placeholders = strings.Repeat("?,", len(chunk)-1) + "?"
			}
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM media_file WHERE id IN (`+placeholders+`)`, args[:len(chunk)]...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("removing indexed files: %w", err)
	}
	return nil
}

// scanMediaFile reads one media_file row in mediaFileColumns order.
func scanMediaFile(row rowScanner) (library.MediaFile, error) {
	var (
		file             library.MediaFile
		mtimeUnixNano    int64
		container        sql.NullString
		videoCodec       sql.NullString
		audioCodec       sql.NullString
		duration         sql.NullFloat64
		width, height    sql.NullInt64
		pixFmt           sql.NullString
		bitsPerRawSample sql.NullInt64
		videoStreamIndex sql.NullInt64
		bitrate          sql.NullInt64
		faststart        sql.NullInt64
		reason           sql.NullString
		probedAt         sql.NullString
		createdAt        string
		updatedAt        string
	)
	// A transposition inside either same-typed run below — the three
	// sql.NullStrings (container, videoCodec, audioCodec) or the four
	// sql.NullInt64s (bitsPerRawSample, videoStreamIndex, bitrate, faststart) —
	// scans cleanly with no error at all, and the wrong value simply reaches
	// whichever field it landed on. This order has to match mediaFileColumns exactly,
	// and nothing but this comment enforces that outside a test that reads a
	// row back and checks specific field values.
	err := row.Scan(
		&file.ID, &file.LibraryID, &file.RelativePath, &file.SizeBytes, &mtimeUnixNano,
		&container, &videoCodec, &audioCodec, &duration, &width, &height, &pixFmt,
		&bitsPerRawSample, &videoStreamIndex, &bitrate, &faststart, &file.Playable, &reason, &probedAt,
		&createdAt, &updatedAt)
	if err != nil {
		return library.MediaFile{}, err
	}

	file.ModTime = time.Unix(0, mtimeUnixNano).UTC()
	file.Container = stringPtr(container)
	file.VideoCodec = stringPtr(videoCodec)
	file.AudioCodec = stringPtr(audioCodec)
	file.DurationSeconds = float64Ptr(duration)
	file.Width = intPtr(width)
	file.Height = intPtr(height)
	file.PixFmt = stringPtr(pixFmt)
	file.BitsPerRawSample = int64Ptr(bitsPerRawSample)
	file.VideoStreamIndex = intPtr(videoStreamIndex)
	file.BitrateBps = int64Ptr(bitrate)
	file.Faststart = boolPtr(faststart)
	file.PlayabilityReason = stringPtr(reason)

	if file.ProbedAt, err = timePtr(probedAt); err != nil {
		return library.MediaFile{}, err
	}
	if file.CreatedAt, err = parseTime(createdAt); err != nil {
		return library.MediaFile{}, err
	}
	if file.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return library.MediaFile{}, err
	}
	return file, nil
}
