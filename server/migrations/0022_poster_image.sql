-- 0022_poster_image.sql
--
-- What this changes: season and series each gain a nullable poster_id column,
-- and a partial index on it. No existing row is altered.
--
-- Why: issue #86, ADR 0046. A poster file is composed into two pictures: the
-- 16:9 cover image_id names (ADRs 0043 and 0044), which a landscape card
-- shows, and a 2:3 portrait of the poster alone, which a portrait series card
-- shows whole. The two are different files in the cache under different
-- identifiers, so a row that has a poster needs a second column to name the
-- second one. Like image_id it carries no foreign key: there is no image
-- table, the file on disk named by the identifier is the whole of the image.
--
-- The indexes are 0018's and 0021's, for two more columns: getImage, which is
-- unauthenticated (ADR 0010), asks ImageRepo.OwningLibraries which roots own
-- an id before it serves the file, and every arm of that lookup has to be an
-- index probe or any well-formed id a client makes up walks the table (#680).
-- Partial on poster_id IS NOT NULL because most rows have no poster and a NULL
-- is never asked for. Not UNIQUE: a series with no poster of its own names its
-- first season's portrait, and a season with none its series'.
--
-- Backfill: none. Every row starts with no portrait and gains one at the next
-- scan that finds its poster, which composes it then: the cover's cache hit
-- does not stand in for the portrait's.
--
-- Ordering: after 0001, which creates season and series.

ALTER TABLE season ADD COLUMN poster_id TEXT;

CREATE INDEX season_poster_id ON season (poster_id)
    WHERE poster_id IS NOT NULL;

ALTER TABLE series ADD COLUMN poster_id TEXT;

CREATE INDEX series_poster_id ON series (poster_id)
    WHERE poster_id IS NOT NULL;
