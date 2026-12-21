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
// whole record of it is the image_id column on movie, series, episode and,
// for a cover composed from a poster (ADR 0043), season.
// server/migrations/README.md settles that and says what follows from it — the
// live set is still enumerable, and it is those four columns.
//
// So this is a repository over a set the index expresses rather than over a row
// it holds. The alternative shapes are both worse: a method on MovieRepo would
// give a film's repository a query that reads three other tables, and four List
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
// The four arms are deduplicated by SQLite rather than by the loop below: a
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
//
// A season speaks for its own cover on the terms SeasonRepo.ListBySeries lists
// it by (liveSeasonEpisodeExists): while it has an episode whose file is still
// there, or no episode rows at all.
func (r *ImageRepo) ReferencedIDs(ctx context.Context) (map[string]struct{}, error) {
	// INVARIANT: every table carrying an image_id needs an arm here. An
	// identifier missing from this set is not a short list — it is a file the
	// thumbnail sweep unlinks on the next scan that covered every root, so a
	// fourth title table added without a fourth arm deletes live frames
	// silently. 0001_initial_schema.sql's note on image_id having no foreign key
	// is where a new one would arrive from; season's, the fourth, came with
	// 0021. The same holds for a second image column on a table: series' and
	// season's poster_id (0022, ADR 0046) and movie's (0023, ADR 0047) have an
	// arm each, on their image_id's terms.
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
		 WHERE e.image_id IS NOT NULL
		UNION
		SELECT s.image_id FROM season s
		 WHERE s.image_id IS NOT NULL AND `+liveSeasonEpisodeExists+`
		UNION
		SELECT m.poster_id FROM movie m
		  JOIN media_file mf ON mf.id = m.media_file_id AND mf.deleted_at IS NULL
		 WHERE m.poster_id IS NOT NULL
		UNION
		SELECT s.poster_id FROM series s
		 WHERE s.poster_id IS NOT NULL AND `+liveEpisodeExists+`
		UNION
		SELECT s.poster_id FROM season s
		 WHERE s.poster_id IS NOT NULL AND `+liveSeasonEpisodeExists)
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

// OwningLibraries returns the identifier of every library root a title row
// carrying the image id lives under, each once and in no particular order, or
// none when no row carries it.
//
// getImage asks this before serving a cached frame, so that a frame only
// titles under a root this boot was not configured with carry is refused the
// way the catalog hides those titles (#639). A movie and a series answer with
// their own library_id; an episode and a season with their series', which is
// the column the API's configured check asks of every title.
//
// Every row counts, a title whose media file is tombstoned included, unlike
// ReferencedIDs: the question here is which roots a frame belongs to, not
// whether the title is still on screen, and the tombstone window is #374's.
func (r *ImageRepo) OwningLibraries(ctx context.Context, id string) ([]string, error) {
	// INVARIANT: an arm per table carrying an image_id, as in ReferencedIDs. A
	// table missing here leaves its titles' frames unowned, and an unowned
	// frame is served whichever roots are configured. Each arm is also an index
	// probe (0018's partial indexes on image_id, 0021's on season, 0022's on
	// the two poster_id columns and 0023's on movie's), because getImage runs this
	// unauthenticated for any id: a new carrying table needs an index as well
	// as an arm, which TestOwningLibrariesQueryPlan enforces.
	return owningLibraries(ctx, r.db, "the libraries a thumbnail belongs to", imageOwnersQuery, id)
}

// imageOwnersQuery is ImageRepo.OwningLibraries's statement, taking the image
// id as ?1. A constant rather than a literal so the query-plan test explains
// the statement the method runs instead of a copy that could drift from it.
const imageOwnersQuery = `
		SELECT library_id FROM movie WHERE image_id = ?1
		UNION
		SELECT library_id FROM series WHERE image_id = ?1
		UNION
		SELECT s.library_id FROM episode e
		  JOIN series s ON s.id = e.series_id
		 WHERE e.image_id = ?1
		UNION
		SELECT s.library_id FROM season sn
		  JOIN series s ON s.id = sn.series_id
		 WHERE sn.image_id = ?1
		UNION
		SELECT library_id FROM movie WHERE poster_id = ?1
		UNION
		SELECT library_id FROM series WHERE poster_id = ?1
		UNION
		SELECT s.library_id FROM season sn
		  JOIN series s ON s.id = sn.series_id
		 WHERE sn.poster_id = ?1`

// owningLibraries runs query, which must select one library_id column and
// take its single argument as ?1, with arg, and returns every identifier it
// yields. what names the set in the errors. Shared by ImageRepo's and
// WebVTTRepo's OwningLibraries, which differ only in the query.
func owningLibraries(ctx context.Context, db *DB, what, query, arg string) ([]string, error) {
	rows, err := db.reader.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", what, translate(err))
	}
	defer rows.Close()

	var owners []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("reading one of %s: %w", what, translate(err))
		}
		owners = append(owners, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the rest of %s: %w", what, translate(err))
	}
	return owners, nil
}
