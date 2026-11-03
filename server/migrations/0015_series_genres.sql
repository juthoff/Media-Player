-- 0015_series_genres.sql
--
-- What this changes: one new table, series_genre, holding the <genre> elements
-- of a series folder's tvshow.nfo one row apiece, in the order the file lists
-- them (position 0 first). It is not the series' genres as a client sees them:
-- those are still its live episodes' genres rolled up when it is read, and these
-- rows are consulted only when that rollup is empty.
--
-- Why: issue #619 and ADR 0024, which amends 0023 in part. A series whose
-- episode files carry no genre tag and no per-episode .nfo, but whose folder
-- holds a tvshow.nfo naming genres, showed none. The raw folder list is stored
-- rather than the result of weighing it against the episodes, because the
-- rollup moves whenever an episode is tagged, tombstoned or comes back; storing
-- the merged answer would rewrite the series row on every such scan. Same shape
-- as 0011's two tables and the same ON DELETE CASCADE, so the prune of an empty
-- series takes its rows with it and no caller has to remember to.
--
-- Backfill: none. Every existing series has no rows, which reads back as no
-- folder genres; the first scan after this migration writes them for every
-- folder series whose tvshow.nfo names any, so that series' updated_at moves
-- once — including one whose episodes' genres win anyway. A series is only
-- rewritten when the list differs after that, so the no-op rescan stays a no-op.
--
-- WITHOUT ROWID and STRICT, no UNIQUE on (series, genre) and no default on any
-- column, for the reasons 0011 gives for its tables.

-- The cascade is inert unless the connection turns foreign_keys on, which
-- internal/storage's dsn does for every connection the server opens.
CREATE TABLE series_genre (
  series_id TEXT    NOT NULL REFERENCES series (id) ON DELETE CASCADE,
  position  INTEGER NOT NULL,
  genre     TEXT    NOT NULL,
  PRIMARY KEY (series_id, position)
) STRICT, WITHOUT ROWID;
