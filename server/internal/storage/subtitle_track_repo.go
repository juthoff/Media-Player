package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// SubtitleTrackRepo reads a root's embedded subtitle tracks and names their
// cached WebVTT files (#607), over the subtitle_track table.
//
// The table is otherwise MediaFileRepo's: a probe writes a file's tracks in
// the transaction that writes its row, and GetWithTracks reads one file's
// back. What this repository adds is the two things the conversion pass
// needs and a per-file read cannot give — every live track under a root in
// one query, and a batch write of the conversion's own two columns,
// webvtt_name and a failure's unsupported_reason, which the track sync
// deliberately never sets.
type SubtitleTrackRepo struct {
	// db is the open index.
	db *DB
}

// ListByLibrary returns the live subtitle tracks of every live file under the
// root libraryID, keyed by the file's identifier, each file's list in stream
// order. A file with none has no entry, and neither does a tombstoned file: a
// track that is not offered is not converted, and the row keeps whatever name
// it had for when the file comes back.
//
// One read per root per scan, which is what the conversion pass builds its
// work list from.
func (r *SubtitleTrackRepo) ListByLibrary(ctx context.Context, libraryID string) (map[string][]library.SubtitleTrack, error) {
	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT t.media_file_id, `+subtitleTrackColumns+`
		  FROM subtitle_track t
		  JOIN media_file f ON f.id = t.media_file_id
		 WHERE f.library_id = ? AND f.deleted_at IS NULL AND t.deleted_at IS NULL
		 ORDER BY t.media_file_id, t.stream_index`, libraryID)
	if err != nil {
		return nil, fmt.Errorf("reading a root's subtitle tracks: %w", translate(err))
	}
	defer rows.Close()

	byFile := make(map[string][]library.SubtitleTrack)
	for rows.Next() {
		var fileID string
		track, err := scanSubtitleTrack(rows, &fileID)
		if err != nil {
			return nil, fmt.Errorf("reading a root's subtitle track: %w", translate(err))
		}
		byFile[fileID] = append(byFile[fileID], track)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the rest of a root's subtitle tracks: %w", translate(err))
	}
	return byFile, nil
}

// RecordConversions writes the conversion's result for each track, in one
// transaction: the cached file's name, or the reason it has none. Both columns
// are written from the result, so a track that failed after an earlier
// success loses its stale name and one that converted after a recorded
// failure loses the reason. Nothing else on the row moves but updated_at; a
// result for a track that is not there, or that a re-probe retired between
// the conversion's read and this write, is silently nothing — the re-probe
// is the one to win, and a retired row keeps the name it had.
//
// With nothing to write it returns nil without opening a transaction, as
// SidecarSubtitleRepo.Apply does, so a root whose every track was already
// converted stays off the writer.
func (r *SubtitleTrackRepo) RecordConversions(ctx context.Context, results []library.TrackConversion) error {
	if len(results) == 0 {
		return nil
	}
	stamp := formatTime(time.Now())
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for _, result := range results {
			if _, err := tx.ExecContext(ctx, `
				UPDATE subtitle_track SET webvtt_name = ?, unsupported_reason = ?, updated_at = ?
				 WHERE media_file_id = ? AND stream_index = ? AND deleted_at IS NULL`,
				nullString(result.WebVTTName), nullString(result.UnsupportedReason), stamp,
				result.MediaFileID, result.StreamIndex); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("recording subtitle track conversions: %w", err)
	}
	return nil
}
