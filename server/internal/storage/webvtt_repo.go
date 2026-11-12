package storage

import (
	"context"
	"fmt"
)

// WebVTTRepo reads which cached subtitle files the index still refers to.
//
// ImageRepo's counterpart for the second disposable cache (#607, ADR 0019),
// and a repository over a set the index expresses rather than a table it
// holds, for the same reason: a converted subtitle is a file on the server's
// own disk, and the index's whole record of it is the webvtt_name column on
// subtitle_track and on sidecar_subtitle. Two tables rather than ImageRepo's
// three, and two different lifetimes — see ReferencedNames.
type WebVTTRepo struct {
	// db is the open index.
	db *DB
}

// ReferencedNames returns every cached subtitle name a row still carries.
//
// A set, deduplicated by SQLite and with its NULLs filtered in SQL, for the
// reasons ImageRepo.ReferencedIDs gives — and here the deduplication earns its
// keep, since a name is derived from the converted bytes and two identical
// sidecars legitimately share one.
//
// The two arms count differently. A sidecar_subtitle row is the sidecar: it
// is hard-deleted when the file goes, so every name the table holds is spoken
// for. A subtitle_track row is retired rather than dropped when a re-probe no
// longer lists its stream, and a retired track's name is not spoken for — the
// stream it was converted from is no longer in the file. Should the stream
// come back, its restored row still carries the old name, which the
// conversion pass stats, misses and converts again. Leaving retired names in
// the set would keep a file for every stream a re-encode ever removed. A
// tombstoned media file's rows are in both arms, though: the file may come
// back, and the reap that decides it will not takes the rows, and with them
// the names, by cascade.
func (r *WebVTTRepo) ReferencedNames(ctx context.Context) (map[string]struct{}, error) {
	// INVARIANT: every table carrying a webvtt_name needs an arm here, on
	// ImageRepo.ReferencedIDs's reasoning — a name missing from this set is a
	// file the subtitle sweep unlinks on the next scan that covered every root.
	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT webvtt_name FROM subtitle_track   WHERE webvtt_name IS NOT NULL AND deleted_at IS NULL
		UNION
		SELECT webvtt_name FROM sidecar_subtitle WHERE webvtt_name IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("reading the subtitles still in use: %w", translate(err))
	}
	defer rows.Close()

	referenced := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("reading a subtitle still in use: %w", translate(err))
		}
		referenced[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the rest of the subtitles still in use: %w", translate(err))
	}
	return referenced, nil
}

// OwningLibraries returns the identifier of every library root a media file
// whose subtitle row carries the cached name lives under, each once and in no
// particular order, or none when no row carries it.
//
// getSubtitle asks this for ImageRepo.OwningLibraries's reason (#639). Every
// row counts, a retired track and a tombstoned file's included: the question
// is which roots a converted file belongs to, not whether it is still listed.
func (r *WebVTTRepo) OwningLibraries(ctx context.Context, name string) ([]string, error) {
	// INVARIANT: an arm per table carrying a webvtt_name, as in ReferencedNames,
	// and an index under each arm (0018), as ImageRepo.OwningLibraries says.
	return owningLibraries(ctx, r.db, "the libraries a subtitle belongs to", webvttOwnersQuery, name)
}

// webvttOwnersQuery is WebVTTRepo.OwningLibraries's statement, taking the
// cached name as ?1, held as a constant for imageOwnersQuery's reason.
const webvttOwnersQuery = `
		SELECT mf.library_id FROM subtitle_track t
		  JOIN media_file mf ON mf.id = t.media_file_id
		 WHERE t.webvtt_name = ?1
		UNION
		SELECT mf.library_id FROM sidecar_subtitle sc
		  JOIN media_file mf ON mf.id = sc.media_file_id
		 WHERE sc.webvtt_name = ?1`
