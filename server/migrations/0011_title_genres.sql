-- 0011_title_genres.sql
--
-- What this changes: two new tables, movie_genre and episode_genre, each
-- holding a title's genres one row apiece, in the order its source lists them
-- (position 0 first). A series has no table of its own: its genres are its
-- episodes' rolled up when it is read, the same way its counts are.
--
-- Why: issue #600, the last step of #597. A file's ©gen tag — stored on
-- media_file.tag_genre by 0010 — and failing that its .nfo sidecar's <genre>
-- elements give a title its genres, and both routinely name more than one
-- ("Drama; Thriller"). A list kept in a single column would have to be split
-- again by every reader, so it is a join table, the first in this schema. No
-- index on genre: nothing filters by one yet, and the migration that adds such
-- a filter is the one to add the index it needs. Both reference their title with ON DELETE
-- CASCADE, so every path that deletes a title — a reaped file, a file whose
-- media kind moved it from film to episode — takes its genres with it and no
-- caller has to remember to.
--
-- Backfill: none. Every existing title has no rows, which reads back as no
-- genres; the next scan writes them for every title whose tag or sidecar names
-- any, without re-probing a file, because the tag is already on its media_file
-- row. A title is only rewritten when its genres differ, so the no-op rescan
-- stays a no-op once it has.
--
-- WITHOUT ROWID, because the primary key is the only way either table is read
-- — by title, in position order — and is the whole of each row besides the
-- genre. No UNIQUE on (title, genre): internal/naming drops a repeated genre
-- before it is written, and a constraint here could only turn a slip in that
-- into a refused title write. The conventions of 0001 apply otherwise: STRICT
-- tables, and no default on any column.

-- Both cascades are inert unless the connection turns foreign_keys on, which
-- internal/storage's dsn does for every connection the server opens.
CREATE TABLE movie_genre (
  movie_id TEXT    NOT NULL REFERENCES movie (id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  genre    TEXT    NOT NULL,
  PRIMARY KEY (movie_id, position)
) STRICT, WITHOUT ROWID;

CREATE TABLE episode_genre (
  episode_id TEXT    NOT NULL REFERENCES episode (id) ON DELETE CASCADE,
  position   INTEGER NOT NULL,
  genre      TEXT    NOT NULL,
  PRIMARY KEY (episode_id, position)
) STRICT, WITHOUT ROWID;
