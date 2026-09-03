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
//
// This is the one-row form. A pass with a whole batch of newly probed or
// re-probed files in hand wants UpsertMany instead, which writes the set in one
// transaction rather than one per file.
func (r *MediaFileRepo) Upsert(ctx context.Context, file library.MediaFile) (library.MediaFile, error) {
	var stored library.MediaFile

	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		stored, err = upsertMediaFileOne(ctx, tx, file, time.Now())
		return err
	})
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("writing an indexed file: %w", err)
	}
	return stored, nil
}

// UpsertMany writes a set of files in one transaction rather than one per file
// — the batch counterpart to Upsert, for a probe pass that has a whole batch of
// newly probed or re-probed rows in hand at once. The results come back
// index-aligned with files and the same length, so a caller reads a row's
// stored identifier and timestamps straight back onto the entry it came from.
// An empty or nil files returns nil, nil without opening a transaction, which
// is what keeps the rescan where nothing was re-probed off the single writer
// connection entirely.
//
// Unlike EpisodeRepo.UpsertMany, this is all-or-nothing, the same shape
// DeleteMany uses: a failure rolls the whole batch back rather than leaving
// some rows written and reporting a per-row outcome for the rest.
//
// That is sound here in a way it is not for episodes, because of what each
// call's own Upsert conflicts on. Episode's ON CONFLICT target is id, but the
// constraint two independently-computed rows can genuinely collide on is a
// different, secondary one — the unique (season_id, episode_number) slot two
// files can both resolve to — which is why that batch needs a per-row outcome
// to report the loser rather than abort over it.
//
// A file has no equivalent secondary constraint. Its ON CONFLICT target, id,
// is also the only uniqueness the table enforces beyond it, and a batch's own
// rows can never contend for the same one: each row's id is decided by the
// per-row lookup on media_file_location_unique (library_id, relative_path)
// that upsertMediaFileOne performs before it writes — reusing the one id that
// unique index already ties to that path, or minting a fresh one with
// library.NewID's 128 bits of randomness otherwise. Two rows of one batch
// never share a relative_path — the walk that built them visited each path
// once — so two rows can never resolve to the same existing id, and two freshly
// minted ids colliding is the same astronomically unlikely event Upsert's own
// single-row form already lives with. A failure here is therefore a genuine
// fault — a missing library row, a disk error — and not a condition the batch
// is expected to partially succeed through.
func (r *MediaFileRepo) UpsertMany(ctx context.Context, files []library.MediaFile) ([]library.MediaFile, error) {
	if len(files) == 0 {
		return nil, nil
	}
	stored := make([]library.MediaFile, len(files))
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// One instant for the whole call, not one per row: a batch's rows share
		// an updated_at instead of spreading across the loop's own wall time —
		// the same reasoning EpisodeRepo.UpsertMany's own now documents.
		now := time.Now()
		for i, file := range files {
			var err error
			stored[i], err = upsertMediaFileOne(ctx, tx, file, now)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("writing indexed files: %w", err)
	}
	return stored, nil
}

// placeholders returns the "?,?,...,?" VALUES list for n bound parameters,
// so a caller sizes it off the argument slice it is about to bind rather than
// hand-counting a separate literal that can drift from that count.
func placeholders(n int) string {
	if n == 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// mediaFileArgs returns f's fields as bound arguments, in mediaFileColumns
// order. It is the one place upsertMediaFileOne's INSERT builds its argument
// list from, so that list and the VALUES placeholder count derived from it
// cannot drift apart the way three independently hand-kept lists could.
func mediaFileArgs(f library.MediaFile) []any {
	return []any{
		f.ID, f.LibraryID, f.RelativePath, f.SizeBytes, f.ModTime.UnixNano(),
		nullString(f.Container), nullString(f.VideoCodec), nullString(f.AudioCodec),
		nullFloat64(f.DurationSeconds), nullInt(f.Width), nullInt(f.Height),
		nullString(f.PixFmt), nullInt64(f.BitsPerRawSample), nullInt(f.VideoStreamIndex),
		nullInt64(f.BitrateBps), nullBool(f.Faststart), f.Playable,
		nullString(f.PlayabilityReason), nullTime(f.ProbedAt),
		formatTime(f.CreatedAt), formatTime(f.UpdatedAt),
	}
}

// upsertMediaFileOne writes one file inside a transaction the caller has
// already opened — the shared body Upsert and UpsertMany both run per row, so
// the statement and its column list live in exactly one place.
//
// now is a parameter rather than a clock read here, so that every row of one
// UpsertMany batch is stamped with the same time, and so a single-row Upsert
// stamps created_at and updated_at from the same instant. Errors come back as
// the driver reported them: both callers run inside writeTx, which translates
// on the way out.
func upsertMediaFileOne(ctx context.Context, tx *sql.Tx, file library.MediaFile, now time.Time) (library.MediaFile, error) {
	stored := file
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
		return library.MediaFile{}, err
	default:
		stored.ID = existingID
		if stored.CreatedAt, err = parseTime(existingCreatedAt); err != nil {
			return library.MediaFile{}, err
		}
	}

	// Three lists in lockstep, two of them by hand: mediaFileColumns, this
	// SET clause and mediaFileArgs' return order. The VALUES placeholders
	// are no longer a fourth — they're sized off len(args), so they cannot
	// drift from the argument count. mediaFileColumns and the SET clause
	// still have to be kept in sync with mediaFileArgs by hand: the SET
	// clause fails silently on a mismatch — a column left out of it inserts
	// correctly on a new row and then never updates again, so a re-probe of
	// an existing file keeps the stale value silently. id, library_id,
	// relative_path and created_at are missing from it on purpose: Upsert's
	// own contract above is that those survive a re-probe unchanged.
	args := mediaFileArgs(stored)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO media_file (`+mediaFileColumns+`)
		VALUES (`+placeholders(len(args))+`)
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
		args...)
	if err != nil {
		return library.MediaFile{}, err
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

// CountByLibrary returns how many files the index holds under a root, without
// reading a single one of them.
//
// scanner.loadRoot calls this before ListByLibrary, to bound its own read: the
// query touches media_file_location_unique's leading column rather than
// decoding a row per file, so checking the count first costs a small fraction
// of what listing every row already indexed would, however large that table
// has grown. See that package's maxIndexedFiles for what the count is checked
// against and why.
func (r *MediaFileRepo) CountByLibrary(ctx context.Context, libraryID string) (int, error) {
	var count int
	err := r.db.reader.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_file WHERE library_id = ?`, libraryID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting indexed files: %w", err)
	}
	return count, nil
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
var deleteManyPlaceholders = placeholders(deleteManyChunkSize)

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
			idPlaceholders := deleteManyPlaceholders
			if len(chunk) != deleteManyChunkSize {
				idPlaceholders = placeholders(len(chunk))
			}
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM media_file WHERE id IN (`+idPlaceholders+`)`, args[:len(chunk)]...); err != nil {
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
