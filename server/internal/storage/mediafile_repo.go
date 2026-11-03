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
	playability_reason, probed_at, created_at, updated_at, deleted_at, tag_title,
	tag_year, tag_genre, tag_description, tag_show, tag_season, tag_episode,
	tag_episode_id, tag_media_kind`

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
// playback progress recorded against the title this file belongs to. That
// includes a row Tombstone/TombstoneMany previously marked gone: the lookup
// this runs is unconditional on deleted_at, so a file reappearing at a path
// that still holds a tombstoned row resurrects it — same identifier, same
// created_at, deleted_at cleared — rather than minting a fresh one alongside
// it. The returned value carries the identifier and timestamps as stored.
//
// A write with TracksProbed set also makes file's AudioTracks and
// SubtitleTracks the file's live tracks, in the same transaction; a track the
// probe no longer lists is retired rather than deleted. A write without it
// leaves the stored tracks as they were, whatever its lists hold.
//
// This is the one-row form, and nothing outside a test calls it: the scanner's
// probe pass collects a root's rows and writes them through UpsertMany, which
// puts the set in one transaction rather than one per file. Kept as the
// single-row half of that pair — both run the same upsertMediaFileOne body, so
// the resurrection contract above holds identically either way — but a pass
// with a batch in hand wants UpsertMany.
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
// connection entirely. Each probed row's tracks are synced as Upsert describes,
// inside the same transaction, so a rollback takes them with the rows.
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
		formatTime(f.CreatedAt), formatTime(f.UpdatedAt), nullTime(f.DeletedAt),
		nullString(f.TagTitle), nullInt(f.TagYear), nullString(f.TagGenre),
		nullString(f.TagDescription), nullString(f.TagShow), nullInt(f.TagSeason),
		nullInt(f.TagEpisode), nullString(f.TagEpisodeID), nullInt(f.TagMediaKind),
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
//
// When file.TracksProbed is set, the row is followed by syncTracks in the same
// transaction; the lookup's result tells it whether the row already existed,
// so a brand-new file skips retiring tracks it cannot have, and whether the
// stored size or modification time differs from the file's, which is what
// decides whether its subtitle tracks lose their cached WebVTT names and
// recorded conversion failures (#607).
//
// The lookup and the INSERT below are two statements, not one, and nothing
// makes them atomic against each other except that they always run this way:
// the writer pool is pinned to a single connection (DB.writer), the scanner
// is single-flight, and this package is the only writer of media_file at
// all — so no row can appear at (library_id, relative_path) between the
// SELECT and the INSERT for the lookup to have missed. That is an extrinsic
// guarantee, not one this function or media_file_location_unique enforces on
// their own: a second writer of this table, or a second connection to the
// writer pool, would need ON CONFLICT (library_id, relative_path) as the
// actual conflict target to stay correct, and this statement conflicts on id
// instead — chosen because id is what the caller already resolved the
// lookup to, live or tombstoned, not because it is the constraint doing the
// work.
func upsertMediaFileOne(ctx context.Context, tx *sql.Tx, file library.MediaFile, now time.Time) (library.MediaFile, error) {
	stored := file
	stored.UpdatedAt = now

	// The stored fingerprint comes back with the lookup so syncTracks can tell
	// a file that changed from one merely re-probed, without a second read.
	var (
		existingID, existingCreatedAt string
		existingSize, existingMtime   int64
	)
	err := tx.QueryRowContext(ctx,
		`SELECT id, created_at, size_bytes, mtime_unix_nano FROM media_file WHERE library_id = ? AND relative_path = ?`,
		file.LibraryID, file.RelativePath).Scan(&existingID, &existingCreatedAt, &existingSize, &existingMtime)

	var changed bool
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
		changed = existingSize != file.SizeBytes || existingMtime != file.ModTime.UnixNano()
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
	//
	// deleted_at is in the SET clause deliberately, unlike those four: a
	// walked file's library.MediaFile never sets DeletedAt (only Tombstone/
	// TombstoneMany do, and neither builds one), so excluded.deleted_at is
	// always NULL on every call this package issues — writing it every time
	// is what clears a tombstoned row's marker the moment the same path is
	// walked again, with no separate resurrection branch needed.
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
			updated_at = excluded.updated_at,
			deleted_at = excluded.deleted_at,
			tag_title = excluded.tag_title,
			tag_year = excluded.tag_year,
			tag_genre = excluded.tag_genre,
			tag_description = excluded.tag_description,
			tag_show = excluded.tag_show,
			tag_season = excluded.tag_season,
			tag_episode = excluded.tag_episode,
			tag_episode_id = excluded.tag_episode_id,
			tag_media_kind = excluded.tag_media_kind`,
		args...)
	if err != nil {
		return library.MediaFile{}, err
	}

	// Only a write that carries a probe's whole track set replaces the stored
	// one. Any other row has nil lists because nothing looked — a walk-only
	// row, or one read back through ListByLibrary or Get — not because the
	// file has none, and must not retire what the last probe stored.
	if file.TracksProbed {
		existed := existingID != ""
		if err := syncTracks(ctx, tx, stored.ID, existed, changed, file.AudioTracks, file.SubtitleTracks, now); err != nil {
			return library.MediaFile{}, err
		}
	}

	// Return the timestamps as they were stored rather than as they were
	// computed, so a caller comparing a returned value against a later read
	// does not trip over the sub-second precision that storage discards.
	stored.CreatedAt = stored.CreatedAt.UTC().Truncate(time.Second)
	stored.UpdatedAt = stored.UpdatedAt.UTC().Truncate(time.Second)
	return stored, nil
}

// GetByLocation returns the file at a path under a root, without its tracks,
// or ErrNotFound.
//
// This is the lookup a scan performs per file, to decide from the stored size
// and modification time whether the file needs probing again. Deliberately
// unfiltered on deleted_at, for the same reason ListByLibrary is: a scan has
// to see a tombstoned row to decide whether to leave it alone or resurrect
// it, which a filtered lookup would hide from it entirely.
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

// GetWithTracks returns one file by identifier as Get does, together with its
// live tracks, or ErrNotFound. The returned file has TracksProbed set, so
// writing it back keeps the tracks it carries.
//
// The row and both track lists are read in one read-only transaction, so they
// come from a single snapshot: a scan committing between the statements cannot
// pair the row with another probe's tracks.
func (r *MediaFileRepo) GetWithTracks(ctx context.Context, id string) (library.MediaFile, error) {
	tx, err := r.db.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("reading an indexed file: %w", translate(err))
	}
	// Nothing was written, so rolling back is how a read transaction ends;
	// its error after a successful read says nothing worth reporting.
	defer func() { _ = tx.Rollback() }()

	file, err := scanMediaFile(tx.QueryRowContext(ctx,
		`SELECT `+mediaFileColumns+` FROM media_file WHERE id = ?`, id))
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("reading an indexed file: %w", translate(err))
	}
	if file.AudioTracks, file.SubtitleTracks, err = loadTracks(ctx, tx, file.ID); err != nil {
		return library.MediaFile{}, fmt.Errorf("reading an indexed file's tracks: %w", translate(err))
	}
	file.TracksProbed = true
	return file, nil
}

// Get returns one file by identifier, without its tracks, or ErrNotFound.
// The stream route calls it on every range request, which is why the tracks
// are left to GetWithTracks.
//
// Deliberately unfiltered on deleted_at. Every caller that must not see a
// tombstoned file's row reaches it only through a movie or episode id an
// already-filtered lookup vouched for first (MovieRepo.Get, MovieRepo.List,
// EpisodeRepo.Get and its siblings all exclude a title whose file is
// tombstoned), so a miss here — id unknown to the table at all — stays what
// it has always been: an index inconsistency the schema's own foreign keys
// should make impossible, not an ordinary "vanished, try later" outcome. If
// that ever stops being true for some future caller, filtering belongs on
// the query that reaches media_file first, not here.
func (r *MediaFileRepo) Get(ctx context.Context, id string) (library.MediaFile, error) {
	row := r.db.reader.QueryRowContext(ctx,
		`SELECT `+mediaFileColumns+` FROM media_file WHERE id = ?`, id)

	file, err := scanMediaFile(row)
	if err != nil {
		return library.MediaFile{}, fmt.Errorf("reading an indexed file: %w", translate(err))
	}
	return file, nil
}

// ListByLibrary returns every indexed file under a root, ordered by path,
// tombstoned rows included.
//
// A scan uses it to find the files that have disappeared: the paths the index
// holds, minus the paths the walk saw, are the rows to tombstone — and to
// find the ones that have come back: a tombstoned row still in this list is
// exactly what a resurrection needs to see. Deliberately unfiltered on
// deleted_at for that reason; nothing outside the scanner calls this.
//
// It does not load tracks: every row comes back with nil AudioTracks and
// SubtitleTracks and TracksProbed unset, the scanner having no use for them
// and loadRoot's ceiling bounding rows and path bytes rather than track text.
// Written back as it is, such a row leaves the stored tracks alone;
// GetWithTracks is the read that carries them.
func (r *MediaFileRepo) ListByLibrary(ctx context.Context, libraryID string) ([]library.MediaFile, error) {
	rows, err := r.db.reader.QueryContext(ctx,
		`SELECT `+mediaFileColumns+` FROM media_file WHERE library_id = ? ORDER BY relative_path`,
		libraryID)
	if err != nil {
		return nil, fmt.Errorf("listing indexed files: %w", translate(err))
	}
	defer rows.Close()

	var files []library.MediaFile
	for rows.Next() {
		file, err := scanMediaFile(rows)
		if err != nil {
			return nil, fmt.Errorf("listing indexed files: %w", translate(err))
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing indexed files: %w", translate(err))
	}
	return files, nil
}

// CountByLibrary returns how many files the index holds under a root,
// tombstoned rows included, without reading a single one of them.
//
// scanner.loadRoot calls this before ListByLibrary, to bound its own read: the
// query touches media_file_location_unique's leading column rather than
// decoding a row per file, so checking the count first costs a small fraction
// of what listing every row already indexed would, however large that table
// has grown. See that package's maxIndexedFiles for what the count is checked
// against and why. Unfiltered on deleted_at for the same reason ListByLibrary
// is: it has to bound what that call is about to read, tombstoned rows and
// all. A count alone does not bound the bytes of that read; PathBytesByLibrary
// is the byte half, and loadRoot reads the two together through
// MeasureByLibrary, ahead of an optional early reap
// (ReapOldestTombstonedToFit) and a recount after it.
func (r *MediaFileRepo) CountByLibrary(ctx context.Context, libraryID string) (int, error) {
	var count int
	err := r.db.reader.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_file WHERE library_id = ?`, libraryID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting indexed files: %w", translate(err))
	}
	return count, nil
}

// PathBytesByLibrary returns how many bytes of relative path the index holds
// under a root, tombstoned rows included, without materializing a row in Go.
//
// scanner.loadRoot checks this figure, through MeasureByLibrary, alongside
// CountByLibrary's, before ListByLibrary, because a count alone does not bound
// what that call decodes: every path it
// returns is a fresh copy, and a row's path can run to many kilobytes. See that
// package's maxIndexedBytes. octet_length rather than length, because length()
// counts characters for TEXT. Both columns it reads live in
// media_file_location_unique, so it is answered from that index alone — though
// still by a scan over every path stored under the root, which is cheap next
// to decoding and allocating each row, not free. Unfiltered on deleted_at for
// the same reason CountByLibrary is.
func (r *MediaFileRepo) PathBytesByLibrary(ctx context.Context, libraryID string) (int64, error) {
	var total int64
	// SUM over no rows is NULL, not 0; without the COALESCE every root's first
	// scan would fail scanning NULL into an int64.
	err := r.db.reader.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(OCTET_LENGTH(relative_path)), 0) FROM media_file WHERE library_id = ?`,
		libraryID).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("summing indexed path bytes: %w", translate(err))
	}
	return total, nil
}

// MeasureByLibrary returns CountByLibrary's row count and PathBytesByLibrary's
// path bytes for a root in one query, tombstoned rows included, so the two
// figures come from one snapshot. It is what scanner.loadRoot bounds its read
// by, before and after an early reap, and what ReapOldestTombstonedToFit works
// out its excess from; keeping all of them on this one statement is what keeps
// the reap's arithmetic and the caller's recount agreeing.
func (r *MediaFileRepo) MeasureByLibrary(ctx context.Context, libraryID string) (int, int64, error) {
	var (
		count int
		total int64
	)
	// COALESCE for the same empty-root reason as PathBytesByLibrary's.
	err := r.db.reader.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(OCTET_LENGTH(relative_path)), 0) FROM media_file WHERE library_id = ?`,
		libraryID).Scan(&count, &total)
	if err != nil {
		return 0, 0, fmt.Errorf("measuring indexed files: %w", translate(err))
	}
	return count, total, nil
}

// Tombstone marks a file as no longer found, without deleting its row or
// disturbing the movie or episode that played from it — ON DELETE CASCADE
// only fires on a real DELETE, and this deliberately never issues one; see
// ReapTombstoned for where that eventually happens. Tombstoning one that is
// not there, or one already tombstoned, is not an error: a scan tombstoning a
// file it has already tombstoned has nothing to report.
//
// The file's track rows are left alone: the file's own deleted_at already
// hides them, and a resurrection finds them as they were.
//
// Nothing outside a test calls this. It is the one-row counterpart to
// TombstoneMany, which is what the scanner actually uses — a removal pass has
// a whole root's vanished rows in hand at once and wants them marked
// all-or-nothing, which a loop over this cannot give it. Kept for symmetry
// with Upsert/UpsertMany, so a future caller that genuinely has a single id
// need not reach for a one-element slice; a caller reconciling a root wants
// TombstoneMany.
func (r *MediaFileRepo) Tombstone(ctx context.Context, id string) error {
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// AND deleted_at IS NULL pins the timestamp to the *first* absence rather
		// than only skipping a redundant write: without it, a repeat call — a scan
		// finding the same still-offline mount vanished again — would push
		// deleted_at forward every time, and ReapTombstoned's own before comparison
		// (deleted_at < before) would then never see the row cross the retention
		// window, leaving a genuinely gone file's row indexed forever.
		_, err := tx.ExecContext(ctx,
			`UPDATE media_file SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`,
			formatTime(time.Now()), id)
		return err
	})
	if err != nil {
		return fmt.Errorf("tombstoning an indexed file: %w", err)
	}
	return nil
}

// tombstoneManyChunkSize bounds how many ids TombstoneMany binds into one
// UPDATE statement. SQLite caps the bound parameters a single statement may
// carry — modernc.org/sqlite builds with a limit of 32766 — and a root's
// removal pass can legitimately hand TombstoneMany every row maxWalkedFiles
// allows, which is well past that ceiling. Chunking well under it keeps one
// statement always valid, however large the batch, at the cost of more than
// one UPDATE for a removal pass big enough to need it — which is still far
// fewer than the one per row this method exists to avoid.
const tombstoneManyChunkSize = 500

// tombstoneManyPlaceholders is the "?,?,...,?" placeholder list for a full
// tombstoneManyChunkSize chunk's id list, built once rather than by every
// full chunk a large removal pass issues. TombstoneMany only recomputes it
// for a batch's final, possibly shorter chunk.
var tombstoneManyPlaceholders = placeholders(tombstoneManyChunkSize)

// TombstoneMany marks a set of files as no longer found — the batch
// counterpart to Tombstone, for a removal pass that has a whole root's
// vanished rows in hand at once. The whole set goes in one transaction rather
// than one per id, so the call is all-or-nothing: a failure leaves every row
// standing rather than a root half-tombstoned, however many statements the
// transaction took to issue.
//
// An id that is not there, or one already tombstoned, is not an error, and
// track rows are left alone, both for Tombstone's reasons. An empty or nil
// ids opens no transaction at all — not only a saving on the rescan where
// nothing vanished, which is the common case rather than the edge one, but a
// necessity, since an UPDATE with an empty IN list does not parse.
//
// ids is split into tombstoneManyChunkSize-sized groups, each its own UPDATE
// with an IN list, all inside the one transaction — so no single statement's
// bound parameters can cross SQLite's own limit on those, no matter how large
// ids is, while the whole call still commits or rolls back as one unit.
func (r *MediaFileRepo) TombstoneMany(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := formatTime(time.Now())
		// remaining is a cursor local to this call, deliberately not ids itself:
		// writeTx runs this closure once today, but a closure that consumed its
		// own captured parameter would issue no UPDATEs and report success on a
		// hypothetical second run, rather than repeating the whole batch.
		remaining := ids
		// args' backing array is reused across chunks — sized once to the chunk
		// cap plus the leading deleted_at bind and resliced, rather than a fresh
		// allocation per chunk.
		args := make([]any, min(len(ids), tombstoneManyChunkSize)+1)
		for len(remaining) > 0 {
			chunk := remaining
			if len(chunk) > tombstoneManyChunkSize {
				chunk = chunk[:tombstoneManyChunkSize]
			}
			remaining = remaining[len(chunk):]

			args[0] = now
			for i, id := range chunk {
				args[i+1] = id
			}
			idPlaceholders := tombstoneManyPlaceholders
			if len(chunk) != tombstoneManyChunkSize {
				idPlaceholders = placeholders(len(chunk))
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE media_file SET deleted_at = ? WHERE id IN (`+idPlaceholders+`) AND deleted_at IS NULL`,
				args[:len(chunk)+1]...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("tombstoning indexed files: %w", err)
	}
	return nil
}

// ClearTombstones resurrects a set of files, clearing deleted_at without
// touching anything else about the row — same identifier, same created_at,
// same probe-derived fields, exactly as they were before this call. It exists
// because Upsert's own resurrection only fires when a file's stat pair also
// changed enough to trigger a fresh probe: a file that comes back byte-for-
// byte identical to what was last indexed needs no probe at all, so nothing
// ever calls Upsert for it, and deleted_at would otherwise stay set forever
// on a file the walk plainly found (#98). The scanner calls this for exactly
// that residue — a present file whose stored row is still tombstoned once
// its own probe-or-no-probe pass has finished — rather than forcing every
// returning file through a probe it does not need.
//
// Track rows are not touched either way. Tombstoning never retired them, so
// clearing the file's marker is all it takes for its tracks to read back again.
//
// An id that is not there, or one that is not currently tombstoned, is not
// an error, for the same reason Tombstone's own is not: the caller is
// reporting what it found present, not asserting a prior state.
func (r *MediaFileRepo) ClearTombstones(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		remaining := ids
		args := make([]any, min(len(ids), tombstoneManyChunkSize))
		for len(remaining) > 0 {
			chunk := remaining
			if len(chunk) > tombstoneManyChunkSize {
				chunk = chunk[:tombstoneManyChunkSize]
			}
			remaining = remaining[len(chunk):]

			for i, id := range chunk {
				args[i] = id
			}
			idPlaceholders := tombstoneManyPlaceholders
			if len(chunk) != tombstoneManyChunkSize {
				idPlaceholders = placeholders(len(chunk))
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE media_file SET deleted_at = NULL WHERE id IN (`+idPlaceholders+`) AND deleted_at IS NOT NULL`,
				args[:len(chunk)]...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("clearing tombstoned files: %w", err)
	}
	return nil
}

// reapChunkSize bounds how many rows one ReapTombstoned transaction deletes.
//
// Unlike TombstoneMany's chunking, this is not about SQLite's bound-parameter
// ceiling — a reap binds two parameters regardless of how many rows match —
// it is about how long the single writer connection sits inside one
// transaction. A root that has accumulated a large backlog of tombstones can
// legitimately have tens of thousands of rows past the retention window all
// at once, and every other write this server makes — a progress update from
// a device mid-episode, a pairing claim — waits behind whichever transaction
// currently holds the writer. Chunking trades one large, uninterruptible
// DELETE plus cascade for several small ones, each its own transaction, so a
// write queued behind a reap is held for one chunk's cascade rather than the
// whole backlog's.
const reapChunkSize = 500

// ReapTombstoned permanently removes every tombstoned file under a root whose
// deleted_at is older than before, firing the schema's ON DELETE CASCADE onto
// the movie or episode that played from it and onto the file's audio and
// subtitle track rows, retired ones included — the cascade Tombstone/
// TombstoneMany deliberately never fire, deferred until a mount has had a
// full retention window to come back rather than skipped. It returns how many
// rows were reaped, for the caller to log.
//
// This is the age-based reap, not the only one: ReapTombstonedIDs removes
// named rows regardless of age, for a tombstoned file whose episode slot a
// present file claims (#375), and ReapOldestTombstonedToFit removes a root's
// oldest tombstones regardless of age when the root is over the scanner's
// index ceiling and reaping them can bring it back within (#376). None
// replaces another — a row nothing
// claims, under a root within its ceiling, still waits out the full window
// here.
//
// Progress rows referencing a reaped title are orphaned by this exactly as
// they already are by any write that deletes and re-creates a title's row:
// see ProgressRepo's own doc on why item_id carries no foreign key. Reaping
// does not create that cost, only defers when it lands.
//
// Deleted reapChunkSize rows at a time, each chunk its own transaction —
// deliberately not TombstoneMany's all-or-nothing shape, since the point
// here is the opposite: bounding how long any one transaction holds the
// writer connection rather than making the whole backlog atomic. A failure
// partway through leaves whatever chunks already committed reaped and
// reports the count reached so far, which is sound because reaping one
// eligible row is never wrong on its own — there is no partial state a
// caller would need to unwind, unlike a tombstoning pass that must not mark
// half a root vanished.
func (r *MediaFileRepo) ReapTombstoned(ctx context.Context, libraryID string, before time.Time) (int, error) {
	beforeText := formatTime(before)
	var reaped int
	for {
		var chunkReaped int64
		err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			// LIMIT lives inside the SELECT subquery deliberately, not on the DELETE
			// itself: DELETE ... LIMIT is not core SQLite syntax, only available on
			// builds compiled with SQLITE_ENABLE_UPDATE_DELETE_LIMIT, which is not a
			// guarantee modernc.org/sqlite's pure-Go build gives this project's
			// CGO_ENABLED=0 binary. Selecting the chunk's ids first and deleting by
			// IN (...) is the portable way to bound one DELETE's row count.
			result, err := tx.ExecContext(ctx, `
				DELETE FROM media_file WHERE id IN (
					SELECT id FROM media_file
					 WHERE library_id = ? AND deleted_at IS NOT NULL AND deleted_at < ?
					 LIMIT ?
				)`,
				libraryID, beforeText, reapChunkSize)
			if err != nil {
				return err
			}
			// RowsAffected reports media_file rows alone: SQLite's changes(), which
			// database/sql surfaces here, deliberately excludes rows a foreign-key
			// cascade removed. The movie, episode and track rows this DELETE cascades
			// onto never inflate chunkReaped, so both the count ReapTombstoned hands
			// back to the caller to log and this loop's own chunkReaped < reapChunkSize
			// exit test stay meaningful regardless of how many titles or tracks a
			// chunk's files cascaded away.
			chunkReaped, err = result.RowsAffected()
			return err
		})
		if err != nil {
			return reaped, fmt.Errorf("reaping tombstoned files: %w", err)
		}
		reaped += int(chunkReaped)
		if chunkReaped < reapChunkSize {
			return reaped, nil
		}
	}
}

// ReapTombstonedIDs permanently removes those of ids that belong to libraryID
// and are still tombstoned, firing the same ON DELETE CASCADE ReapTombstoned
// does — but regardless of how long ago they were tombstoned. It exists for
// one of the scanner's two cases where waiting out the retention window is
// wrong (ReapOldestTombstonedToFit is the other): a tombstoned file's episode
// still holding an episode slot that a file the walk found present is
// claiming (#375). The caller has proved the old file
// gone with a complete walk, and the present file is the better claim on the
// slot, so the resurrection window ADR 0011 keeps buys nothing there. It
// returns how many media_file rows were reaped, cascaded rows excluded.
//
// The deleted_at IS NOT NULL guard is what keeps a stale caller honest: an id
// whose row was resurrected since the caller decided to reap it is left
// alone, as is an id from another library or one that is not there at all.
// Progress on a reaped title is orphaned exactly as ReapTombstoned's is.
//
// Unlike ReapTombstoned, the whole call is one transaction, chunked by
// tombstoneManyChunkSize only to stay under SQLite's bound-parameter ceiling:
// ids is bounded by one series folder's blocked files rather than a root's
// backlog, so there is no long writer hold to break up, and a caller deciding
// whether to retry on the count never sees half a batch reaped. An empty or
// nil ids opens no transaction, since a DELETE with an empty IN list does not
// parse.
func (r *MediaFileRepo) ReapTombstonedIDs(ctx context.Context, libraryID string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var reaped int
	err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		// Reset rather than accumulated across runs of this closure, for the
		// same reason TombstoneMany's remaining is a fresh cursor.
		reaped = 0
		remaining := ids
		// args leads with the library_id bind and reuses its backing array
		// across chunks, as TombstoneMany's does.
		args := make([]any, min(len(ids), tombstoneManyChunkSize)+1)
		for len(remaining) > 0 {
			chunk := remaining
			if len(chunk) > tombstoneManyChunkSize {
				chunk = chunk[:tombstoneManyChunkSize]
			}
			remaining = remaining[len(chunk):]

			args[0] = libraryID
			for i, id := range chunk {
				args[i+1] = id
			}
			idPlaceholders := tombstoneManyPlaceholders
			if len(chunk) != tombstoneManyChunkSize {
				idPlaceholders = placeholders(len(chunk))
			}
			result, err := tx.ExecContext(ctx,
				`DELETE FROM media_file WHERE library_id = ? AND deleted_at IS NOT NULL AND id IN (`+idPlaceholders+`)`,
				args[:len(chunk)+1]...)
			if err != nil {
				return err
			}
			// As in ReapTombstoned, RowsAffected excludes the cascaded rows.
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			reaped += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("reaping tombstoned files by id: %w", err)
	}
	return reaped, nil
}

// ReapOldestTombstonedToFit permanently removes the oldest tombstoned files
// under a root — just enough of them, oldest deleted_at first and id breaking
// a tie, that what remains holds no more than maxRows rows and maxBytes bytes
// of relative path — firing the same ON DELETE CASCADE ReapTombstoned does.
// It returns how many media_file rows were reaped, cascaded rows excluded.
//
// It exists for scanner.loadRoot's ceiling (#376): CountByLibrary and
// PathBytesByLibrary count tombstoned rows because ListByLibrary reads them,
// so tombstones still inside the retention window could otherwise hold a root
// over that ceiling and have every scan refused until ReapTombstoned's age
// cutoff caught up. Oldest first, because those are the rows that have gone
// longest without their mount coming back.
//
// A tombstone for which spare reports true is never taken, however old: the
// scanner spares every path its walk just found present, since this scan is
// about to resurrect those rows and reaping one would cost its identifiers for
// space the same scan takes straight back. A nil spare spares nothing.
//
// A root already within both bounds is left alone, and so is one that no set
// of unspared tombstones can bring within them — its live rows alone exceed a
// bound, or would together with what is spared: the caller refuses it
// regardless, and reaping would only throw away resurrection windows for a
// scan that never runs.
//
// The rows to reap are chosen first, by streaming the root's tombstones in
// age order until the excess is covered, so only their identifiers are held,
// never the whole backlog. They are then deleted tombstoneManyChunkSize at a
// time — the bound-parameter ceiling an IN list of identifiers is held to —
// each chunk its own transaction for the writer-hold reason reapChunkSize
// documents, with
// ReapTombstoned's failure semantics. Re-checking deleted_at IS NOT NULL on
// every chunk means a row resurrected since it was chosen is never reaped.
func (r *MediaFileRepo) ReapOldestTombstonedToFit(
	ctx context.Context,
	libraryID string,
	maxRows int,
	maxBytes int64,
	spare func(relativePath string) bool,
) (int, error) {
	rows, bytes, err := r.MeasureByLibrary(ctx, libraryID)
	if err != nil {
		return 0, err
	}
	if rows <= maxRows && bytes <= maxBytes {
		return 0, nil
	}

	// One excess is negative when only the other bound is over; the covering
	// walk counts that half as already met.
	ids, err := r.oldestTombstonesCovering(ctx, libraryID, rows-maxRows, bytes-maxBytes, spare)
	if err != nil {
		return 0, err
	}

	var reaped int
	args := make([]any, min(len(ids), tombstoneManyChunkSize)+1)
	for len(ids) > 0 {
		chunk := ids[:min(len(ids), tombstoneManyChunkSize)]
		ids = ids[len(chunk):]

		args[0] = libraryID
		for i, id := range chunk {
			args[i+1] = id
		}
		idPlaceholders := tombstoneManyPlaceholders
		if len(chunk) != tombstoneManyChunkSize {
			idPlaceholders = placeholders(len(chunk))
		}
		var chunkReaped int64
		err := r.db.writeTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			result, err := tx.ExecContext(ctx,
				`DELETE FROM media_file WHERE library_id = ? AND deleted_at IS NOT NULL AND id IN (`+idPlaceholders+`)`,
				args[:len(chunk)+1]...)
			if err != nil {
				return err
			}
			// As in ReapTombstoned, RowsAffected excludes the cascaded rows.
			chunkReaped, err = result.RowsAffected()
			return err
		})
		if err != nil {
			return reaped, fmt.Errorf("reaping the oldest tombstoned files: %w", err)
		}
		reaped += int(chunkReaped)
	}
	return reaped, nil
}

// oldestTombstonesCovering returns the identifiers of a root's oldest
// unspared tombstones, in (deleted_at, id) order, stopping at the first prefix
// whose removal frees at least excessRows rows and excessBytes bytes of
// relative path. It returns nil when every unspared tombstone together is not
// enough, so ReapOldestTombstonedToFit reaps nothing for a root it cannot
// bring within its bounds.
//
// Paths are measured with len, the UTF-8 byte count, which is what
// OCTET_LENGTH reports for the TEXT column PathBytesByLibrary sums.
func (r *MediaFileRepo) oldestTombstonesCovering(
	ctx context.Context,
	libraryID string,
	excessRows int,
	excessBytes int64,
	spare func(relativePath string) bool,
) ([]string, error) {
	// Served by media_file_tombstoned, whose (library_id, deleted_at) order is
	// the one asked for; id only breaks ties within one second.
	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT id, relative_path FROM media_file
		 WHERE library_id = ? AND deleted_at IS NOT NULL
		 ORDER BY deleted_at, id`,
		libraryID)
	if err != nil {
		return nil, fmt.Errorf("listing tombstoned files to reap: %w", translate(err))
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id, relativePath string
		if err := rows.Scan(&id, &relativePath); err != nil {
			return nil, fmt.Errorf("listing tombstoned files to reap: %w", translate(err))
		}
		if spare != nil && spare(relativePath) {
			continue
		}
		ids = append(ids, id)
		excessRows--
		excessBytes -= int64(len(relativePath))
		if excessRows <= 0 && excessBytes <= 0 {
			return ids, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing tombstoned files to reap: %w", translate(err))
	}
	return nil, nil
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
		deletedAt        sql.NullString
		tagTitle         sql.NullString
		tagYear          sql.NullInt64
		tagGenre         sql.NullString
		tagDescription   sql.NullString
		tagShow          sql.NullString
		tagSeason        sql.NullInt64
		tagEpisode       sql.NullInt64
		tagEpisodeID     sql.NullString
		tagMediaKind     sql.NullInt64
	)
	// A transposition between same-typed neighbours below — the three
	// sql.NullStrings (container, videoCodec, audioCodec), the four
	// sql.NullInt64s (bitsPerRawSample, videoStreamIndex, bitrate, faststart),
	// or any two of the nine tag columns of one type —
	// scans cleanly with no error at all, and the wrong value simply reaches
	// whichever field it landed on. This order has to match mediaFileColumns exactly,
	// and nothing but this comment enforces that outside a test that reads a
	// row back and checks specific field values.
	err := row.Scan(
		&file.ID, &file.LibraryID, &file.RelativePath, &file.SizeBytes, &mtimeUnixNano,
		&container, &videoCodec, &audioCodec, &duration, &width, &height, &pixFmt,
		&bitsPerRawSample, &videoStreamIndex, &bitrate, &faststart, &file.Playable, &reason, &probedAt,
		&createdAt, &updatedAt, &deletedAt, &tagTitle, &tagYear, &tagGenre, &tagDescription,
		&tagShow, &tagSeason, &tagEpisode, &tagEpisodeID, &tagMediaKind)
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
	file.TagTitle = stringPtr(tagTitle)
	file.TagYear = intPtr(tagYear)
	file.TagGenre = stringPtr(tagGenre)
	file.TagDescription = stringPtr(tagDescription)
	file.TagShow = stringPtr(tagShow)
	file.TagSeason = intPtr(tagSeason)
	file.TagEpisode = intPtr(tagEpisode)
	file.TagEpisodeID = stringPtr(tagEpisodeID)
	file.TagMediaKind = intPtr(tagMediaKind)

	if file.ProbedAt, err = timePtr(probedAt); err != nil {
		return library.MediaFile{}, err
	}
	if file.CreatedAt, err = parseTime(createdAt); err != nil {
		return library.MediaFile{}, err
	}
	if file.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return library.MediaFile{}, err
	}
	if file.DeletedAt, err = timePtr(deletedAt); err != nil {
		return library.MediaFile{}, err
	}
	return file, nil
}
