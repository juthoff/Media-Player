-- 0001_initial_schema.sql
--
-- What this changes: creates the whole initial index schema — library,
-- media_file, movie, series, season, episode, user, progress and
-- unmatched_file — plus the single household profile that playback progress
-- belongs to.
--
-- Why all of it at once: migrations here are append-only, so adding a table
-- later is cheap but reshaping one that has already run on the Pi is not. Every
-- table the server is known to need is therefore created now, even where the
-- code that fills it arrives with a later milestone. What is deliberately NOT
-- here is anything whose shape is still unknown: device tokens (they depend on
-- how pairing works) and the thumbnail cache (it depends on how images are
-- addressed) each get their own migration when their design is settled.
--
-- Ordering constraints: library is created before every table that references
-- it, series before season, season before episode, and user before progress.
-- There is no backfill: this migration runs against an empty database by
-- definition, since it is the one that creates it.
--
-- Conventions used throughout:
--
--   * STRICT on every table. Without it SQLite applies type affinity and will
--     quietly store the string "12" in an INTEGER column; with it, a scanner
--     bug surfaces as a failed insert instead of a row nobody can explain.
--   * Identifiers are TEXT, opaque, and match the contract's Id pattern.
--   * Timestamps are RFC 3339 UTC text. They sort lexicographically, so an
--     index on one orders correctly, and they are the exact form the API emits,
--     so nothing converts on the way out. The single exception is
--     media_file.mtime_unix_nano, which is only ever compared and never shown.
--   * Booleans are INTEGER with CHECK (x IN (0, 1)), which is as close to a
--     boolean as SQLite has.
--   * Durations are REAL, matching the contract's double.
--   * No triggers anywhere, deliberately. A trigger is behaviour that fires
--     invisibly from a table definition: it cannot be read where the write is,
--     and it cannot be tested without a database. This schema keeps its
--     behaviour in Go, where both are possible. (An earlier draft justified
--     this by the migration runner needing independently parseable statements.
--     That was a hedge written before modernc.org/sqlite was confirmed to
--     execute a multi-statement Exec; applyOne passes the whole file body to
--     one ExecContext, so the runner has never needed a statement splitter.)

-- library is one configured root of the collection.
--
-- A root's identity is its path: the configuration file has no id field, so
-- reconciling configuration against this table matches on path and mints an id
-- for a path it has not seen. That is why path is unique rather than merely
-- indexed — two roots pointing at the same directory would index every file
-- under it twice, once per root.
--
-- name is unique because it is what a scan report shows a human. Two roots
-- called "Movies" is a configuration mistake worth refusing at startup rather
-- than a display problem to solve later.
CREATE TABLE library (
  id         TEXT NOT NULL PRIMARY KEY,
  name       TEXT NOT NULL,
  type       TEXT NOT NULL CHECK (type IN ('movie', 'series')),
  path       TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX library_path_unique ON library (path);
CREATE UNIQUE INDEX library_name_unique ON library (name);

-- media_file is one file on the mount.
--
-- The walk and the probe are separate passes: a walk inserts the row knowing
-- only where the file is and what stat said about it, and ffprobe fills in the
-- rest later. Every probe-derived column is therefore nullable, and probed_at
-- is what distinguishes "never probed" from "probed, and the file reports no
-- bitrate". playable defaults to 0 so that a file which has only been walked is
-- not offered to a client; the safe direction for that default is the one where
-- an unexamined file is not playable.
--
-- size_bytes and mtime_unix_nano are NOT NULL because they are the pair change
-- detection compares against: a scan re-probes a file only when one of them
-- moved. They are used together rather than separately because neither is
-- trustworthy alone across SMB — a NAS-side copy can preserve mtime, and mtime
-- granularity is coarse enough to hide two edits in the same second. A stat
-- that failed produces no row at all, which is why neither can be null.
--
-- (library_id, relative_path) is the natural key. It is what makes an id stable
-- across a rescan: the scanner looks a file up by location and reuses whatever
-- id it already had, so a re-probe never orphans the progress recorded against
-- the title that file belongs to.
CREATE TABLE media_file (
  id                 TEXT    NOT NULL PRIMARY KEY,
  library_id         TEXT    NOT NULL REFERENCES library (id) ON DELETE CASCADE,
  relative_path      TEXT    NOT NULL,
  size_bytes         INTEGER NOT NULL,
  mtime_unix_nano    INTEGER NOT NULL,
  container          TEXT,
  video_codec        TEXT,
  audio_codec        TEXT,
  duration_seconds   REAL,
  width              INTEGER,
  height             INTEGER,
  bitrate_bps        INTEGER,
  faststart          INTEGER CHECK (faststart IN (0, 1)),
  playable           INTEGER NOT NULL DEFAULT 0 CHECK (playable IN (0, 1)),
  playability_reason TEXT,
  probed_at          TEXT,
  created_at         TEXT    NOT NULL,
  updated_at         TEXT    NOT NULL
) STRICT;

CREATE UNIQUE INDEX media_file_location_unique ON media_file (library_id, relative_path);

-- movie is a film: one media file standing on its own under a movie root.
--
-- The cascade from media_file is how a scan removes titles for files that have
-- disappeared: deleting the file rows deletes the movies, in one statement,
-- with no reconciliation pass to get wrong.
--
-- duration_seconds is copied from media_file rather than joined. The contract
-- requires it on every list entry, and a join per row is the shape that turns a
-- library listing into one query plus N.
--
-- image_id has no foreign key because there is no image table yet. Adding the
-- constraint later is a new migration, which is exactly the kind of change this
-- scheme makes cheap.
CREATE TABLE movie (
  id               TEXT NOT NULL PRIMARY KEY,
  library_id       TEXT NOT NULL REFERENCES library (id)    ON DELETE CASCADE,
  media_file_id    TEXT NOT NULL REFERENCES media_file (id) ON DELETE CASCADE,
  title            TEXT NOT NULL,
  year             INTEGER,
  duration_seconds REAL,
  image_id         TEXT,
  added_at         TEXT NOT NULL,
  updated_at       TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX movie_media_file_unique ON movie (media_file_id);

-- Listing movies is specified as ordered by title across every movie root, so
-- the index must not be scoped to one library.
CREATE INDEX movie_title ON movie (title);

-- series is a folder of seasons under a series root.
--
-- folder_name is the natural key — a series is its folder — and is kept apart
-- from title so that a parsed or configured title can change without anything
-- moving on disk.
--
-- There are deliberately no season_count or episode_count columns. They are the
-- only pure aggregates in the whole contract, a stored counter has to be
-- corrected on every scanner path that adds, removes or re-parents an episode,
-- and this index holds tens of series rather than millions of rows. They are
-- counted at read time. The asymmetry with movie.duration_seconds above is
-- intentional: a duration cannot be derived from anything in the index, a count
-- can.
CREATE TABLE series (
  id          TEXT NOT NULL PRIMARY KEY,
  library_id  TEXT NOT NULL REFERENCES library (id) ON DELETE CASCADE,
  folder_name TEXT NOT NULL,
  title       TEXT NOT NULL,
  year        INTEGER,
  image_id    TEXT,
  added_at    TEXT NOT NULL,
  updated_at  TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX series_location_unique ON series (library_id, folder_name);

-- Listing series is specified as ordered by title across every series root, so
-- this index is not scoped to a library, for the same reason movie_title is not.
CREATE INDEX series_title ON series (title);

-- season is one numbered folder inside a series.
--
-- (series_id, number) is unique because the containing folder is authoritative
-- for the season number. Two folders both claiming season 1 is a condition in
-- the library that the scanner has to report, not one it should silently
-- resolve by picking whichever it walked first.
--
-- numbering_mode is NOT NULL and has no default: every season has a resolved
-- mode, and 'ambiguous' is one of the three resolved values rather than the
-- absence of an answer.
CREATE TABLE season (
  id             TEXT    NOT NULL PRIMARY KEY,
  series_id      TEXT    NOT NULL REFERENCES series (id) ON DELETE CASCADE,
  number         INTEGER NOT NULL,
  folder_name    TEXT    NOT NULL,
  title          TEXT,
  numbering_mode TEXT    NOT NULL
                 CHECK (numbering_mode IN ('season-relative', 'absolute', 'ambiguous')),
  added_at       TEXT    NOT NULL,
  updated_at     TEXT    NOT NULL
) STRICT;

CREATE UNIQUE INDEX season_number_unique ON season (series_id, number);

-- episode is one media file inside a season folder.
--
-- series_id and season_number are both reachable through season_id, and are
-- stored anyway. Two reasons: episode_series_order below becomes a single-table
-- index, which is what orders a whole series by resolved episode number without
-- sorting in Go; and fetching one episode on its own has to return its season
-- number, which would otherwise need a join for one integer.
--
-- episode_number is always the season-relative number, whichever way the folder
-- was numbered. absolute_number keeps the number as written on the file, and
-- only when the season is numbered absolutely — null is the contract's stated
-- value for the ordinary case.
--
-- (season_id, episode_number) is unique so that two files resolving to the same
-- slot collide at insert. The loser is then recorded in unmatched_file with a
-- reason a human can act on, which is strictly better than one of them silently
-- overwriting the other and the household finding out during an evening.
CREATE TABLE episode (
  id               TEXT    NOT NULL PRIMARY KEY,
  series_id        TEXT    NOT NULL REFERENCES series (id)     ON DELETE CASCADE,
  season_id        TEXT    NOT NULL REFERENCES season (id)     ON DELETE CASCADE,
  media_file_id    TEXT    NOT NULL REFERENCES media_file (id) ON DELETE CASCADE,
  season_number    INTEGER NOT NULL,
  episode_number   INTEGER NOT NULL,
  absolute_number  INTEGER,
  title            TEXT    NOT NULL,
  duration_seconds REAL,
  image_id         TEXT,
  added_at         TEXT    NOT NULL,
  updated_at       TEXT    NOT NULL
) STRICT;

CREATE UNIQUE INDEX episode_media_file_unique ON episode (media_file_id);
CREATE UNIQUE INDEX episode_number_unique ON episode (season_id, episode_number);
CREATE INDEX episode_series_order ON episode (series_id, season_number, episode_number);

-- user is a profile that playback progress belongs to.
--
-- No request ever names one: the server resolves which profile a request
-- belongs to from the token that authenticated it. Today there is exactly one
-- household profile and every paired device shares it. Named profiles would
-- change which user a token resolves to and nothing else, which is the entire
-- reason progress carries a user_id from the first migration rather than
-- gaining one later — that later migration would have to rewrite the one table
-- whose contents cannot be reconstructed.
--
-- There are no token columns here. Device pairing is a separate concern with a
-- shape that is not settled, and adding a table is the cheap direction.
CREATE TABLE user (
  id         TEXT NOT NULL PRIMARY KEY,
  name       TEXT NOT NULL,
  created_at TEXT NOT NULL
) STRICT;

-- Two profiles with the same name is a mistake worth refusing, and the
-- constraint has to exist before there are two of them: adding uniqueness to a
-- populated table means finding and resolving the duplicates first, on the one
-- table whose contents cannot be reconstructed. It costs nothing while there is
-- exactly one profile.
CREATE UNIQUE INDEX user_name_unique ON user (name);

-- The household profile, inserted here rather than by startup code so that
-- progress.user_id has something to reference the moment migrations finish and
-- no ordering dependency exists anywhere in the server's wiring. The id is a
-- fixed literal because a randomly minted one would have to be discovered
-- before the first progress write; it still satisfies the contract's identifier
-- pattern.
INSERT INTO user (id, name, created_at)
VALUES ('usr_household', 'Household', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));

-- progress is how far into a title a profile has watched.
--
-- This is the one table in the index that a rescan cannot rebuild, because
-- nothing on disk records what it holds. Everything else here is derived state
-- that can be deleted and regenerated from the files. Three consequences, all
-- of which are the reason this table looks the way it does:
--
-- item_id carries NO foreign key, deliberately. A rescan can delete and
-- re-create the movie or episode row it names — a re-parse, a re-probe, a
-- library reconfigured. ON DELETE CASCADE would destroy the only copy of the
-- household's viewing history the moment a scan touched the title; ON DELETE
-- RESTRICT would make the scanner fail on a file somebody deleted on the NAS.
-- Neither is right, so there is no constraint at all, and progress rows that
-- outlive their title are accepted. Reads left-join and tolerate the miss.
--
-- The primary key IS the natural key, which is what makes the upsert idempotent
-- by construction rather than by remembering to write it carefully: the same
-- position written twice is one row either way.
--
-- ON DELETE RESTRICT on user_id is the opposite choice from item_id, for the
-- opposite reason: deleting a profile must be a deliberate act that first
-- decides what happens to its history, not something a cascade does quietly.
--
-- The two CHECKs reject negative seconds, which is the only thing that is
-- always wrong: a position cannot be before the start of a title, and a runtime
-- cannot be negative however the probe reported it. There is deliberately no
-- CHECK that position_seconds <= duration_seconds. The pair is written together
-- by a client, and a rescan can shorten a title's runtime underneath a position
-- already stored, so that constraint would reject a legitimate write of the one
-- thing in this index that cannot be recovered. Keeping a position that
-- overshoots is strictly better than losing it.
CREATE TABLE progress (
  user_id          TEXT NOT NULL REFERENCES user (id) ON DELETE RESTRICT,
  item_type        TEXT NOT NULL CHECK (item_type IN ('movie', 'episode')),
  item_id          TEXT NOT NULL,
  position_seconds REAL NOT NULL CHECK (position_seconds >= 0),
  duration_seconds REAL NOT NULL CHECK (duration_seconds >= 0),
  completed        INTEGER NOT NULL CHECK (completed IN (0, 1)),
  updated_at       TEXT NOT NULL,
  PRIMARY KEY (user_id, item_type, item_id)
) STRICT;

-- Matches the only query continue-watching runs: this profile's unfinished
-- titles, most recently watched first.
CREATE INDEX progress_continue_watching ON progress (user_id, completed, updated_at DESC);

-- unmatched_file records a file the scanner found but could not place.
--
-- Nothing is dropped silently. A library that is quietly smaller than the disk
-- it came from gives the household no way to discover what is missing, so a
-- file with no leading episode number, no season folder, an extension this
-- server cannot play, or one that could not be read at all is recorded with a
-- reason and surfaced in the scan report.
--
-- library_id is nullable because a walk can fail before it has attributed the
-- file to a root. Note what that does to the unique index: SQLite treats NULLs
-- as distinct, so two unattributed files sharing a path will not collide there.
-- That is accepted rather than worked around with a sentinel value, because the
-- index is a safety net and not the deduplication mechanism — the only write to
-- this table replaces a library's whole set inside one transaction.
CREATE TABLE unmatched_file (
  id         TEXT NOT NULL PRIMARY KEY,
  library_id TEXT REFERENCES library (id) ON DELETE CASCADE,
  path       TEXT NOT NULL,
  reason     TEXT NOT NULL,
  seen_at    TEXT NOT NULL
) STRICT;

CREATE UNIQUE INDEX unmatched_file_location_unique ON unmatched_file (library_id, path);

-- A scan report shows the most recently seen files first, across every root, so
-- the ordering column is indexed on its own rather than behind library_id.
CREATE INDEX unmatched_file_seen_at ON unmatched_file (seen_at DESC);
