package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// sidecarSubtitleColumns is the select list both reads share, aliased to s, in
// the order scanSidecarSubtitles scans.
const sidecarSubtitleColumns = `s.media_file_id, s.relative_path, s.codec, s.language, s.forced,
	s.hearing_impaired, s.size_bytes, s.mtime_unix_nano, s.unsupported_reason, s.webvtt_name,
	s.created_at, s.updated_at`

// SidecarSubtitleRepo reads and writes the subtitle files found beside indexed
// files (#606), the sidecar_subtitle table.
//
// Its one writer is the scanner's discovery pass, which hands it a root's
// whole set of changes at once through Apply. A probe of the video never
// reaches this table: MediaFileRepo's track sync is over subtitle_track alone,
// which is why the two kinds of subtitle live apart.
type SidecarSubtitleRepo struct {
	// db is the open index.
	db *DB
}

// ListByLibrary returns every sidecar subtitle recorded for a file under the
// root libraryID, keyed by the file's identifier, each file's list in path
// order. A file with none has no entry. Tombstoned files' sidecars are
// included: they are still the table's rows until the reap takes them, and
// the scanner decides which files it acts on.
//
// One read per root per scan, which is what the discovery pass compares the
// walk against.
func (r *SidecarSubtitleRepo) ListByLibrary(ctx context.Context, libraryID string) (map[string][]library.SidecarSubtitle, error) {
	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT `+sidecarSubtitleColumns+`
		  FROM sidecar_subtitle s
		  JOIN media_file f ON f.id = s.media_file_id
		 WHERE f.library_id = ?
		 ORDER BY s.media_file_id, s.relative_path`, libraryID)
	if err != nil {
		return nil, fmt.Errorf("reading a root's sidecar subtitles: %w", translate(err))
	}
	subs, err := scanSidecarSubtitles(rows)
	if err != nil {
		return nil, fmt.Errorf("reading a root's sidecar subtitles: %w", translate(err))
	}

	byFile := make(map[string][]library.SidecarSubtitle)
	for _, sub := range subs {
		byFile[sub.MediaFileID] = append(byFile[sub.MediaFileID], sub)
	}
	return byFile, nil
}

// ListByFile returns the sidecar subtitles of the live file mediaFileID in
// path order, or nil when it has none or is tombstoned — the same view
// MediaFileRepo.GetWithTracks gives of a file's embedded tracks.
func (r *SidecarSubtitleRepo) ListByFile(ctx context.Context, mediaFileID string) ([]library.SidecarSubtitle, error) {
	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT `+sidecarSubtitleColumns+`
		  FROM sidecar_subtitle s
		  JOIN media_file f ON f.id = s.media_file_id
		 WHERE s.media_file_id = ? AND f.deleted_at IS NULL
		 ORDER BY s.relative_path`, mediaFileID)
	if err != nil {
		return nil, fmt.Errorf("reading a file's sidecar subtitles: %w", translate(err))
	}
	subs, err := scanSidecarSubtitles(rows)
	if err != nil {
		return nil, fmt.Errorf("reading a file's sidecar subtitles: %w", translate(err))
	}
	return subs, nil
}

// Apply writes upserts and removes deletes in one transaction, so a reader
// never sees a root's sidecars half updated. Only the key — MediaFileID and
// RelativePath — of each entry in deletes is read.
//
// An upsert replaces everything but created_at, which is when the subtitle
// was first seen, and clears webvtt_name and unsupported_reason rather than
// setting them: the conversion owns both columns (#607) and writes them
// through RecordConversions. Clearing is right because a sidecar reaches
// upserts when it is new or changed — the scanner skips one whose fingerprint
// matches its row — so whatever name or failure the row held was earned by a
// file that is no longer there, and clearing them in the transaction that
// records the new fingerprint is what keeps an interrupted scan from leaving
// the two disagreeing for ever. The same rule syncTracks applies to an
// embedded track when its file's fingerprint moves.
//
// The one upsert with an unchanged fingerprint is a full scan's relabel: a row
// whose stored language or forced and hearing-impaired flags are not what the
// current build reads off its name (#623, #625). Its name and failure are
// cleared all the same. That costs one reconversion, which lands on the name
// the row already had, since a converted file is named by its bytes.
//
// forced and hearing_impaired are written on every upsert, so a relabel
// clears a flag as well as setting one.
//
// With nothing to write it returns nil without opening a transaction, which
// is what keeps a rescan with every sidecar unchanged off the single writer
// connection, as MediaFileRepo.UpsertMany does for unchanged files.
func (r *SidecarSubtitleRepo) Apply(ctx context.Context, upserts, deletes []library.SidecarSubtitle) error {
	if len(upserts) == 0 && len(deletes) == 0 {
		return nil
	}
	stamp := formatTime(time.Now())
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for _, sub := range deletes {
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM sidecar_subtitle WHERE media_file_id = ? AND relative_path = ?`,
				sub.MediaFileID, sub.RelativePath); err != nil {
				return err
			}
		}
		for _, sub := range upserts {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO sidecar_subtitle (media_file_id, relative_path, codec, language,
					forced, hearing_impaired, size_bytes, mtime_unix_nano, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (media_file_id, relative_path) DO UPDATE SET
					codec = excluded.codec,
					language = excluded.language,
					forced = excluded.forced,
					hearing_impaired = excluded.hearing_impaired,
					size_bytes = excluded.size_bytes,
					mtime_unix_nano = excluded.mtime_unix_nano,
					webvtt_name = NULL,
					unsupported_reason = NULL,
					updated_at = excluded.updated_at`,
				sub.MediaFileID, sub.RelativePath, sub.Codec, nullString(sub.Language),
				sub.Forced, sub.HearingImpaired, sub.SizeBytes, sub.ModTime.UnixNano(), stamp, stamp); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("writing sidecar subtitles: %w", err)
	}
	return nil
}

// RecordConversions writes the conversion's result for each sidecar, in one
// transaction: WebVTTName when it converted, UnsupportedReason when it did
// not, both written so neither outlives the other. Only the key — MediaFileID
// and RelativePath — and those two fields of each entry are read, and nothing
// else on the row moves but updated_at; a key no row carries is silently
// nothing, since a sidecar can vanish between the conversion's read and this
// write and the next scan's Apply settles it.
//
// With nothing to write it returns nil without opening a transaction, as Apply
// does and for the same reason.
func (r *SidecarSubtitleRepo) RecordConversions(ctx context.Context, results []library.SidecarSubtitle) error {
	if len(results) == 0 {
		return nil
	}
	stamp := formatTime(time.Now())
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for _, sub := range results {
			if _, err := tx.ExecContext(ctx, `
				UPDATE sidecar_subtitle SET webvtt_name = ?, unsupported_reason = ?, updated_at = ?
				 WHERE media_file_id = ? AND relative_path = ?`,
				nullString(sub.WebVTTName), nullString(sub.UnsupportedReason), stamp,
				sub.MediaFileID, sub.RelativePath); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("recording sidecar subtitle conversions: %w", err)
	}
	return nil
}

// scanSidecarSubtitles reads every row of a sidecar_subtitle query selecting
// sidecarSubtitleColumns, closing rows. Errors come
// back as the driver reported them, for the caller to translate.
func scanSidecarSubtitles(rows *sql.Rows) ([]library.SidecarSubtitle, error) {
	defer rows.Close()

	var subs []library.SidecarSubtitle
	for rows.Next() {
		var (
			sub                      library.SidecarSubtitle
			language, reason, webvtt sql.NullString
			mtimeUnixNano            int64
			createdAt, updated       string
		)
		if err := rows.Scan(&sub.MediaFileID, &sub.RelativePath, &sub.Codec, &language,
			&sub.Forced, &sub.HearingImpaired, &sub.SizeBytes, &mtimeUnixNano, &reason, &webvtt,
			&createdAt, &updated); err != nil {
			return nil, err
		}
		sub.Language, sub.UnsupportedReason, sub.WebVTTName = stringPtr(language), stringPtr(reason), stringPtr(webvtt)
		// Read back in UTC, as MediaFile.ModTime is, so a stored time compares
		// equal to the one the walk reports for the same instant.
		sub.ModTime = time.Unix(0, mtimeUnixNano).UTC()
		var err error
		if sub.CreatedAt, err = parseTime(createdAt); err != nil {
			return nil, err
		}
		if sub.UpdatedAt, err = parseTime(updated); err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}
