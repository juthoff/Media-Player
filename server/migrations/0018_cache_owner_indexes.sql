-- 0018_cache_owner_indexes.sql
--
-- What this changes: five partial indexes, one on every column that names a
-- cached file — image_id on movie, series and episode, and webvtt_name on
-- subtitle_track and sidecar_subtitle. No table or row is altered.
--
-- Why: issue #680, deferred from #639. Since #639 every getImage — which is
-- unauthenticated (ADR 0010) — and every getSubtitle asks the index which
-- library roots own the requested file before serving it
-- (ImageRepo.OwningLibraries, WebVTTRepo.OwningLibraries). Nothing indexed
-- those columns, so each lookup walked every row of all five tables, and any
-- well-formed id a client made up was enough to make it do so (CWE-400). With
-- these indexes every arm of both lookups is an index probe; a test in
-- internal/storage asserts that on the statements the methods run.
--
-- Partial on col IS NOT NULL: a title with no frame yet and a track nothing
-- converted are the ordinary state of much of a library, and a NULL is never
-- asked for. SQLite reads col = ? as implying col IS NOT NULL, so the lookups
-- still qualify for the partial index. Not UNIQUE: a series carries the image
-- id of one of its own episodes, and two identical sidecars share a converted
-- name — both are legitimate repeats.
--
-- The sweeps' ReferencedIDs and ReferencedNames read every value by design and
-- gain nothing here; these indexes are for the per-request lookup alone.
--
-- 0012's and 0013's headers give "the primary key is the only way the table
-- is read" as the reason those tables are WITHOUT ROWID. Since this migration
-- that is no longer the only way; WITHOUT ROWID still holds, since a secondary
-- index on such a table carries the primary key, which is all the owner
-- lookup needs from the row besides the indexed name. Those headers are
-- checksummed and stay as written; migrations/README.md records the change.
--
-- Backfill: none needed. CREATE INDEX builds each index from the rows already
-- in its table, inside the runner's transaction.
--
-- Ordering: after 0001, which creates movie, series and episode with image_id,
-- 0012, which creates subtitle_track, and 0013, which creates
-- sidecar_subtitle.

CREATE INDEX movie_image_id ON movie (image_id)
    WHERE image_id IS NOT NULL;

CREATE INDEX series_image_id ON series (image_id)
    WHERE image_id IS NOT NULL;

CREATE INDEX episode_image_id ON episode (image_id)
    WHERE image_id IS NOT NULL;

CREATE INDEX subtitle_track_webvtt_name ON subtitle_track (webvtt_name)
    WHERE webvtt_name IS NOT NULL;

CREATE INDEX sidecar_subtitle_webvtt_name ON sidecar_subtitle (webvtt_name)
    WHERE webvtt_name IS NOT NULL;
