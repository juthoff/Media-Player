-- 0008_episode_series_matches_season.sql
--
-- What this changes: episode.series_id is held to the series of the season
-- the episode is in, by a composite foreign key (season_id, series_id) ->
-- season (id, series_id). That key replaces the column-level season_id ->
-- season (id) one, which it implies, since season.id is the primary key on
-- its own; series_id -> series and media_file_id -> media_file are
-- unchanged. season gains season_id_series_unique, the unique index on the
-- parent columns that a composite foreign key requires.
--
-- Why: issue #321. 0001 stores series_id beside season_id so that
-- episode_series_order serves a series' episodes without a join, and says so
-- in its own comment on this table — but nothing made the two agree. Every
-- by-library and by-series read trusts the column as a boundary:
-- EpisodeRepo.ListBySeries and ListByLibraryIncludingTombstoned,
-- SeriesRepo's episode_count and live-episode test, and continue-watching's
-- join to the series title. A row whose series_id named another series
-- would be listed, counted and titled under that series without any error.
-- The only writer today keeps them in step; this makes the index refuse a
-- writer, or a hand fix-up, that does not. 0001's comment cannot be amended
-- (its checksum is recorded), so this header is where that paragraph is
-- superseded. season_number stays as 0001 left it: the scanner writes it
-- from the parsed filename, which is not always the season folder's number.
--
-- How: SQLite cannot add a foreign key to an existing table, so episode is
-- rebuilt by create, copy, drop, rename — the first table rebuild in this
-- tree. The usual recipe turns foreign_keys off first, which is a no-op
-- inside the transaction the runner wraps every migration in, and it does
-- not need to be off here: no table references episode (progress.item_id
-- deliberately carries no foreign key), so DROP TABLE's implicit delete has
-- no child row to check or cascade to, and no view or trigger names episode
-- for the rename to rewrite.
--
-- Backfill: series_id is taken from the season rather than copied, so a row
-- that had already drifted is reconciled to the season it is filed under —
-- season_id is the parent episode_number_unique and the cascade both key on,
-- and the one the scanner derived from the episode's own folder. id and
-- added_at are copied unchanged, so every progress row keeps resolving. The
-- inner join would drop an episode whose season is missing, which no index
-- can hold: foreign_keys is on for every connection the server opens, and a
-- rescan would recreate such a row from the file anyway.
--
-- Ordering: season_id_series_unique is created before any row is written to
-- episode_new, because SQLite looks for the parent key's index when a row is
-- checked, not when the table is created, and without it every insert fails
-- as a foreign key mismatch. episode's three indexes went with the DROP and
-- are recreated under their 0001 names after the rename.
--
-- The conventions of 0001 apply unchanged: STRICT, opaque TEXT identifiers,
-- RFC 3339 UTC text timestamps, named unique indexes, and no triggers.

-- Trivially unique, since id alone is, but the composite key needs an index
-- on exactly its parent columns to refer to. Must stay ahead of the INSERT
-- below (header, "Ordering").
CREATE UNIQUE INDEX season_id_series_unique ON season (id, series_id);

CREATE TABLE episode_new (
  id               TEXT    NOT NULL PRIMARY KEY,
  series_id        TEXT    NOT NULL REFERENCES series (id)     ON DELETE CASCADE,
  season_id        TEXT    NOT NULL,
  media_file_id    TEXT    NOT NULL REFERENCES media_file (id) ON DELETE CASCADE,
  season_number    INTEGER NOT NULL,
  episode_number   INTEGER NOT NULL,
  absolute_number  INTEGER,
  title            TEXT    NOT NULL,
  duration_seconds REAL,
  image_id         TEXT,
  added_at         TEXT    NOT NULL,
  updated_at       TEXT    NOT NULL,
  -- Cascades a season's removal onto its episodes, which the column-level key
  -- on season_id did before. Neither season column is ever updated in place
  -- (SeasonRepo.Upsert sets neither), so there is no ON UPDATE to choose.
  FOREIGN KEY (season_id, series_id) REFERENCES season (id, series_id) ON DELETE CASCADE
) STRICT;

INSERT INTO episode_new (id, series_id, season_id, media_file_id, season_number,
    episode_number, absolute_number, title, duration_seconds, image_id, added_at, updated_at)
  -- series_id from the season, not e.series_id: drifted rows are reconciled
  -- (header, "Backfill").
  SELECT e.id, s.series_id, e.season_id, e.media_file_id, e.season_number,
         e.episode_number, e.absolute_number, e.title, e.duration_seconds, e.image_id,
         e.added_at, e.updated_at
    FROM episode e
    JOIN season s ON s.id = e.season_id;

DROP TABLE episode;
ALTER TABLE episode_new RENAME TO episode;

CREATE UNIQUE INDEX episode_media_file_unique ON episode (media_file_id);
CREATE UNIQUE INDEX episode_number_unique ON episode (season_id, episode_number);
CREATE INDEX episode_series_order ON episode (series_id, season_number, episode_number);
