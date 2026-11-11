package storage

import (
	"context"
	"fmt"
)

// ImageRepo reads which cached thumbnails the index still refers to.
//
// The one repository here that is not a table's. There is no image table and
// there is deliberately none: an image is a file on the server's own disk named
// by an identifier derived from the file it was taken from, and the index's
// whole record of it is the image_id column on movie, series and episode.
// server/migrations/README.md settles that and says what follows from it — the
// live set is still enumerable, and it is those three columns.
//
// So this is a repository over a set the index expresses rather than over a row
// it holds. The alternative shapes are both worse: a method on MovieRepo would
// give a film's repository a query that reads two other tables, and three List
// calls merged by the caller would put "which tables carry an image" above this
// package, which is the one thing internal/storage's documentation says nothing
// above it knows.
type ImageRepo struct {
	// db is the open index.
	db *DB
}

// ReferencedIDs returns every image identifier a title row still carries.
//
// A set rather than a slice, because the only caller asks it one question per
// file in the thumbnail cache and would otherwise build this map itself.
//
// The three arms are deduplicated by SQLite rather than by the loop below: a
// series carries the identifier of one of its own episodes, so the same value
// legitimately appears twice, and a plain UNION — not UNION ALL — is what a set
// wants and costs nothing at this size.
//
// The NULLs are filtered in SQL rather than skipped while scanning, and that is
// load-bearing rather than tidy. UNION would collapse them into a single row,
// and scanning a NULL into a string is an error — so a title that simply has no
// picture yet, which is the ordinary state of half a library, would fail the
// query and disable the sweep entirely rather than merely omitting a name.
//
// What this answers is "is this frame still spoken for", and the answer has to
// come from the rows rather than from whatever a scan just extracted: a title
// whose file was untouched, or whose extraction failed, keeps the identifier it
// already had without any frame being produced for it this time round.
//
// Only a title the API still shows speaks for a frame (#374). A movie or
// episode whose media_file is tombstoned keeps its row, and its image_id, until
// MediaFileRepo.ReapTombstoned removes it up to 30 days later (ADR 0011); the
// read paths already hide such a title, and this set hides it on the same
// terms, so its frame is swept by the next scan that covers every root rather
// than lingering for that whole window. That matters beyond disk space:
// getImage serves whatever the cache holds under an id, unauthenticated, so a
// frame left on disk is an id still redeemable by anyone who recorded it.
//
// A series counts while SeriesRepo would still list it (liveEpisodeExists),
// even when the frame it borrowed is a tombstoned episode's own, since the
// series itself is still on screen. A file that comes back at the same path
// costs one extraction: thumbnailAll finds its frame missing from the cache
// and grabs it again — and until that succeeds, carryImage leaves the row
// naming a frame that is no longer there.
func (r *ImageRepo) ReferencedIDs(ctx context.Context) (map[string]struct{}, error) {
	// INVARIANT: every table carrying an image_id needs an arm here. An
	// identifier missing from this set is not a short list — it is a file the
	// thumbnail sweep unlinks on the next scan that covered every root, so a
	// fourth title table added without a fourth arm deletes live frames
	// silently. 0001_initial_schema.sql's note on image_id having no foreign key
	// is where a new one would arrive from.
	//
	// The series arm reuses liveEpisodeExists rather than restating it, so this
	// set and SeriesRepo's listing cannot disagree about which series is shown.
	rows, err := r.db.reader.QueryContext(ctx, `
		SELECT m.image_id FROM movie m
		  JOIN media_file mf ON mf.id = m.media_file_id AND mf.deleted_at IS NULL
		 WHERE m.image_id IS NOT NULL
		UNION
		SELECT s.image_id FROM series s
		 WHERE s.image_id IS NOT NULL AND `+liveEpisodeExists+`
		UNION
		SELECT e.image_id FROM episode e
		  JOIN media_file mf ON mf.id = e.media_file_id AND mf.deleted_at IS NULL
		 WHERE e.image_id IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("reading the thumbnails still in use: %w", translate(err))
	}
	defer rows.Close()

	referenced := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("reading a thumbnail still in use: %w", translate(err))
		}
		referenced[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the rest of the thumbnails still in use: %w", translate(err))
	}
	return referenced, nil
}
