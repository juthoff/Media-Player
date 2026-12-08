package storage

import (
	"context"
	"database/sql"
	"slices"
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
// first probe that missed it, for MediaFileRepo.TombstoneMany's reason.
//
// existed says whether the file's row was there before this write, so the
// first scan of a large library spends no UPDATE per new file retiring
// tracks it cannot yet have.
//
// changed says whether the file's size or modification time moved in this
// write, and decides webvtt_name: a cached WebVTT file was converted from the
// file as it was, so a changed file's tracks lose their names in the same
// transaction that records the new fingerprint, and the conversion names them
// again (#607). An unchanged file keeps them, which is what lets a full scan
// re-probe every file without reconverting one — pulling a track out of an
// interleaved MP4 can mean reading most of it over the share, and a re-probe
// alone proves nothing about the track. Clearing here rather than in the
// conversion pass is what keeps a scan interrupted between the two from
// leaving a new fingerprint beside a stale name for ever.
//
// unsupported_reason follows the same split. A changed file takes the probe's
// verdict from the codec, which clears a conversion failure the old bytes
// earned; an unchanged file keeps whatever is stored — the probe's own
// verdict, or a failure the conversion recorded, which a re-probe alone is no
// reason to retry. A stored verdict can go stale when a later build widens the
// convertible codecs; the scanner does not trust it (scanner.recordedFailure, #676).
func syncTracks(ctx context.Context, tx *sql.Tx, id string, existed, changed bool,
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

	// webvtt_name is never inserted and is updated only to be cleared: the
	// conversion that names the cache file owns it (#607). A re-probe of an
	// unchanged file keeps it, and a changed file's goes with the fingerprint
	// that made it; see the function comment. unsupported_reason moves with
	// it: the probe's verdict replaces a stored value only for a changed file,
	// and COALESCE keeps a conversion failure on an unchanged one. Both
	// fragments are fixed literals, never data.
	conversion := `unsupported_reason = COALESCE(subtitle_track.unsupported_reason, excluded.unsupported_reason),`
	if changed {
		conversion = `webvtt_name = NULL, unsupported_reason = excluded.unsupported_reason,`
	}
	for _, track := range subs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO subtitle_track (media_file_id, stream_index, codec, language, title,
				is_default, forced, hearing_impaired, unsupported_reason, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)
			ON CONFLICT (media_file_id, stream_index) DO UPDATE SET
				codec = excluded.codec,
				language = excluded.language,
				title = excluded.title,
				is_default = excluded.is_default,
				forced = excluded.forced,
				hearing_impaired = excluded.hearing_impaired,
				`+conversion+`
				updated_at = excluded.updated_at,
				deleted_at = NULL`,
			id, track.Index, nullString(track.Codec), nullString(track.Language),
			nullString(track.Title), track.Default, track.Forced, track.HearingImpaired,
			nullString(track.UnsupportedReason), stamp, stamp); err != nil {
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
	return queryAll(ctx, tx, scanAudioTrack, `
		SELECT stream_index, codec, language, title, is_default, forced, channels,
		       playable, playability_reason
		  FROM audio_track
		 WHERE media_file_id = ? AND deleted_at IS NULL
		 ORDER BY stream_index`, id)
}

// scanAudioTrack reads one row of loadAudioTracks' query, in the order it
// selects. Errors come back as the driver reported them.
func scanAudioTrack(row rowScanner) (library.AudioTrack, error) {
	var (
		track                  library.AudioTrack
		codec, language, title sql.NullString
		channels               sql.NullInt64
		reason                 sql.NullString
	)
	if err := row.Scan(&track.Index, &codec, &language, &title, &track.Default,
		&track.Forced, &channels, &track.Playable, &reason); err != nil {
		return library.AudioTrack{}, err
	}
	track.Codec, track.Language, track.Title = stringPtr(codec), stringPtr(language), stringPtr(title)
	track.Channels = intPtr(channels)
	track.PlayabilityReason = stringPtr(reason)
	return track, nil
}

// subtitleTrackColumns is the select list every subtitle_track read shares,
// aliased to t, in the order scanSubtitleTrack scans.
const subtitleTrackColumns = `t.stream_index, t.codec, t.language, t.title, t.is_default, t.forced,
	t.hearing_impaired, t.unsupported_reason, t.webvtt_name`

// loadSubtitleTracks reads the live subtitle tracks of the file id, for
// loadTracks. scanSubtitleTrack is variadic, so it is not a scan function
// queryAll accepts as it stands; the literal passes it no leading destinations.
func loadSubtitleTracks(ctx context.Context, tx *sql.Tx, id string) ([]library.SubtitleTrack, error) {
	return queryAll(ctx, tx, func(row rowScanner) (library.SubtitleTrack, error) {
		return scanSubtitleTrack(row)
	}, `
		SELECT `+subtitleTrackColumns+`
		  FROM subtitle_track t
		 WHERE t.media_file_id = ? AND t.deleted_at IS NULL
		 ORDER BY t.stream_index`, id)
}

// scanSubtitleTrack reads one row of a query selecting subtitleTrackColumns,
// preceded by whatever extra columns the caller passes destinations for in
// leading — SubtitleTrackRepo.ListByLibrary selects the file's identifier in
// front. Errors come back as the driver reported them.
func scanSubtitleTrack(row rowScanner, leading ...any) (library.SubtitleTrack, error) {
	var (
		track                                  library.SubtitleTrack
		codec, language, title, reason, webvtt sql.NullString
	)
	// Cloned rather than appended to: a caller's slice with spare capacity
	// would otherwise have this function's destinations written into it.
	dest := append(slices.Clone(leading), &track.Index, &codec, &language, &title, &track.Default,
		&track.Forced, &track.HearingImpaired, &reason, &webvtt)
	if err := row.Scan(dest...); err != nil {
		return library.SubtitleTrack{}, err
	}
	track.Codec, track.Language, track.Title = stringPtr(codec), stringPtr(language), stringPtr(title)
	track.UnsupportedReason, track.WebVTTName = stringPtr(reason), stringPtr(webvtt)
	return track, nil
}
