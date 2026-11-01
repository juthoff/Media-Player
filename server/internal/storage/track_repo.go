package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// syncTracks makes audio and subs the live tracks of the file id, inside the
// caller's transaction — the one that wrote the file's own row, so a reader
// never sees a re-probed file beside the previous probe's tracks.
//
// Unlike replaceGenres it never deletes: every live track of the file is
// retired first, and each track the probe listed is then upserted back with
// deleted_at cleared. What the probe no longer lists is therefore left
// retired, keeping its created_at and any WebVTT name #607 cached for it, and
// a retired track that comes back is the same row again. Retiring first, rather
// than retiring whatever is missing from the new set, needs no NOT IN list to
// size against SQLite's bound-parameter ceiling, and is idempotent under one
// now: a repeated write retires and restores the same rows.
//
// The AND deleted_at IS NULL guard pins a retired track's deleted_at to the
// first probe that missed it, for MediaFileRepo.Tombstone's reason.
//
// existed says whether the file's row was there before this write, so the
// first scan of a large library spends no UPDATE per new file retiring
// tracks it cannot yet have.
func syncTracks(ctx context.Context, tx *sql.Tx, id string, existed bool,
	audio []library.AudioTrack, subs []library.SubtitleTrack, now time.Time) error {
	stamp := formatTime(now)
	if existed {
		if _, err := tx.ExecContext(ctx,
			`UPDATE audio_track SET deleted_at = ? WHERE media_file_id = ? AND deleted_at IS NULL`,
			stamp, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE subtitle_track SET deleted_at = ? WHERE media_file_id = ? AND deleted_at IS NULL`,
			stamp, id); err != nil {
			return err
		}
	}

	for _, track := range audio {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO audio_track (media_file_id, stream_index, codec, language, title,
				is_default, forced, channels, playable, playability_reason,
				created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)
			ON CONFLICT (media_file_id, stream_index) DO UPDATE SET
				codec = excluded.codec,
				language = excluded.language,
				title = excluded.title,
				is_default = excluded.is_default,
				forced = excluded.forced,
				channels = excluded.channels,
				playable = excluded.playable,
				playability_reason = excluded.playability_reason,
				updated_at = excluded.updated_at,
				deleted_at = NULL`,
			id, track.Index, nullString(track.Codec), nullString(track.Language),
			nullString(track.Title), track.Default, track.Forced, nullInt(track.Channels),
			track.Playable, nullString(track.PlayabilityReason), stamp, stamp); err != nil {
			return err
		}
	}

	// webvtt_name is neither inserted nor updated: the conversion that names
	// the cache file owns it (#607), and a re-probe of the same stream keeps
	// it. Whether a re-probe should invalidate it is that issue's to decide.
	for _, track := range subs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO subtitle_track (media_file_id, stream_index, codec, language, title,
				is_default, forced, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)
			ON CONFLICT (media_file_id, stream_index) DO UPDATE SET
				codec = excluded.codec,
				language = excluded.language,
				title = excluded.title,
				is_default = excluded.is_default,
				forced = excluded.forced,
				updated_at = excluded.updated_at,
				deleted_at = NULL`,
			id, track.Index, nullString(track.Codec), nullString(track.Language),
			nullString(track.Title), track.Default, track.Forced, stamp, stamp); err != nil {
			return err
		}
	}
	return nil
}

// loadTracks reads the live tracks of the file id, each list in stream order
// and nil when the file has none, inside the caller's read transaction so they
// share a snapshot with the file's row. Errors come back as the driver
// reported them, for the caller to translate.
func loadTracks(ctx context.Context, tx *sql.Tx, id string) ([]library.AudioTrack, []library.SubtitleTrack, error) {
	audio, err := loadAudioTracks(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}
	subs, err := loadSubtitleTracks(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}
	return audio, subs, nil
}

// loadAudioTracks reads the live audio tracks of the file id, for loadTracks.
func loadAudioTracks(ctx context.Context, tx *sql.Tx, id string) ([]library.AudioTrack, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT stream_index, codec, language, title, is_default, forced, channels,
		       playable, playability_reason
		  FROM audio_track
		 WHERE media_file_id = ? AND deleted_at IS NULL
		 ORDER BY stream_index`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tracks []library.AudioTrack
	for rows.Next() {
		var (
			track                  library.AudioTrack
			codec, language, title sql.NullString
			channels               sql.NullInt64
			reason                 sql.NullString
		)
		if err := rows.Scan(&track.Index, &codec, &language, &title, &track.Default,
			&track.Forced, &channels, &track.Playable, &reason); err != nil {
			return nil, err
		}
		track.Codec, track.Language, track.Title = stringPtr(codec), stringPtr(language), stringPtr(title)
		track.Channels = intPtr(channels)
		track.PlayabilityReason = stringPtr(reason)
		tracks = append(tracks, track)
	}
	return tracks, rows.Err()
}

// loadSubtitleTracks reads the live subtitle tracks of the file id, for
// loadTracks.
func loadSubtitleTracks(ctx context.Context, tx *sql.Tx, id string) ([]library.SubtitleTrack, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT stream_index, codec, language, title, is_default, forced, webvtt_name
		  FROM subtitle_track
		 WHERE media_file_id = ? AND deleted_at IS NULL
		 ORDER BY stream_index`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tracks []library.SubtitleTrack
	for rows.Next() {
		var (
			track                          library.SubtitleTrack
			codec, language, title, webvtt sql.NullString
		)
		if err := rows.Scan(&track.Index, &codec, &language, &title, &track.Default,
			&track.Forced, &webvtt); err != nil {
			return nil, err
		}
		track.Codec, track.Language, track.Title = stringPtr(codec), stringPtr(language), stringPtr(title)
		track.WebVTTName = stringPtr(webvtt)
		tracks = append(tracks, track)
	}
	return tracks, rows.Err()
}
