-- 0021_season_image.sql
--
-- What this changes: season gains a nullable image_id column, and a partial
-- index on it. No existing row is altered.
--
-- Why: issue #75, ADR 0043. A season can have a cover of its own, composed
-- from a poster file in the library and cached like a frame. Until now a
-- season's cover was always borrowed from one of its episodes when a listing
-- asked for it (ADR 0041), so the table needed no column; a composed cover
-- belongs to the season and to nothing else, so the season row is what names
-- it. Like the image_id columns 0001 put on movie, series and episode, it
-- carries no foreign key: there is no image table, the file on disk named by
-- the identifier is the whole of the image.
--
-- The index is 0018's, for a fourth table: getImage, which is unauthenticated
-- (ADR 0010), asks ImageRepo.OwningLibraries which roots own an id before it
-- serves the file, and every arm of that lookup has to be an index probe or
-- any well-formed id a client makes up walks the table (#680). Partial on
-- image_id IS NOT NULL because most seasons have no poster and a NULL is
-- never asked for. Not UNIQUE, to match the other three; nothing shares a
-- season's cover today.
--
-- Backfill: none. Every season starts with no cover of its own and keeps the
-- borrowed frame until a scan finds a poster for it.
--
-- Ordering: after 0001, which creates season.

ALTER TABLE season ADD COLUMN image_id TEXT;

CREATE INDEX season_image_id ON season (image_id)
    WHERE image_id IS NOT NULL;
