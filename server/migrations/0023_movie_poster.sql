-- 0023_movie_poster.sql
--
-- What this changes: movie gains a nullable poster_id column, and a partial
-- index on it. No existing row is altered.
--
-- Why: issue #109, ADR 0047. A film's poster file — <video name>-poster beside
-- it, or poster, folder or cover in a folder that holds no other film — is
-- composed into the same 2:3 portrait a series' poster is (0022, ADR 0046),
-- for a client that shows every title as a portrait card. A film keeps its
-- frame in image_id, which the landscape surfaces show, so the portrait needs
-- a column of its own. Like image_id it carries no foreign key: the file on
-- disk named by the identifier is the whole of the image.
--
-- The index is 0022's, for one more column: getImage, which is
-- unauthenticated (ADR 0010), asks ImageRepo.OwningLibraries which roots own
-- an id before it serves the file, and every arm of that lookup has to be an
-- index probe or any well-formed id a client makes up walks the table (#680).
-- Partial on poster_id IS NOT NULL because most films have no poster and a
-- NULL is never asked for.
--
-- Backfill: none. Every film starts with no portrait and gains one at the
-- next scan that finds its poster.
--
-- Ordering: after 0001, which creates movie.

ALTER TABLE movie ADD COLUMN poster_id TEXT;

CREATE INDEX movie_poster_id ON movie (poster_id)
    WHERE poster_id IS NOT NULL;
