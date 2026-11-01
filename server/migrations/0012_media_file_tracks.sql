-- 0012_media_file_tracks.sql
--
-- What this changes: two new tables, audio_track and subtitle_track, each
-- holding one row per stream of an indexed file, as its last probe listed it.
--
-- Why: issue #605, part of #602 and ADR 0019. The player picks an audio
-- language and a subtitle itself, so the index has to know every track a file
-- carries rather than the one media_file.audio_codec describes. Two tables
-- rather than one with a kind column, because the two carry different facts:
-- an audio track has a channel count and a direct-play verdict of its own, a
-- subtitle track has neither but gains the name of its cached WebVTT file once
-- #607 converts it. A shared table would hold columns that mean nothing for
-- half its rows.
--
-- A track is keyed by its file and ffprobe's absolute stream index, which is
-- what -map addresses it by and what stays the same across a re-probe of an
-- unchanged stream layout. A track a re-probe no longer finds is soft-deleted
-- the way media_file is — deleted_at set, the row kept — so its created_at and
-- its cached WebVTT name survive a stream that comes back. Sidecar subtitles
-- (#606) have no stream index and are deliberately not provided for here; they
-- need a shape of their own.
--
-- Backfill: none. Every existing file reads back with no tracks until it is
-- probed again: its size or modification time changes, or a full scan
-- re-probes every file. An ordinary rescan of an untouched library does not
-- fill them, the same stance 0010 took for the tag columns.
--
-- Ordering: after media_file, which both reference with ON DELETE CASCADE, so
-- reaping a tombstoned file takes its tracks with it. Tombstoning the file
-- touches neither table: the file's own deleted_at already hides them.
--
-- WITHOUT ROWID, because the primary key is the only way either table is read
-- — by file, in stream order. No index on deleted_at: every read is a prefix
-- scan of one file's handful of rows. The conventions of 0001 apply
-- otherwise: STRICT tables, booleans as 0 or 1 under a CHECK, timestamps as
-- RFC 3339 text, and no default on any column. The flag column is is_default
-- because DEFAULT is a keyword.

-- Both cascades are inert unless the connection turns foreign_keys on, which
-- internal/storage's dsn does for every connection the server opens.
CREATE TABLE audio_track (
  media_file_id      TEXT    NOT NULL REFERENCES media_file (id) ON DELETE CASCADE,
  stream_index       INTEGER NOT NULL CHECK (stream_index >= 0),
  codec              TEXT,
  language           TEXT,
  title              TEXT,
  is_default         INTEGER NOT NULL CHECK (is_default IN (0, 1)),
  forced             INTEGER NOT NULL CHECK (forced IN (0, 1)),
  channels           INTEGER,
  playable           INTEGER NOT NULL CHECK (playable IN (0, 1)),
  playability_reason TEXT,
  created_at         TEXT    NOT NULL,
  updated_at         TEXT    NOT NULL,
  deleted_at         TEXT,
  PRIMARY KEY (media_file_id, stream_index)
) STRICT, WITHOUT ROWID;

CREATE TABLE subtitle_track (
  media_file_id TEXT    NOT NULL REFERENCES media_file (id) ON DELETE CASCADE,
  stream_index  INTEGER NOT NULL CHECK (stream_index >= 0),
  codec         TEXT,
  language      TEXT,
  title         TEXT,
  is_default    INTEGER NOT NULL CHECK (is_default IN (0, 1)),
  forced        INTEGER NOT NULL CHECK (forced IN (0, 1)),
  webvtt_name   TEXT,    -- written only by the WebVTT conversion (#607); a re-probe leaves it
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL,
  deleted_at    TEXT,
  PRIMARY KEY (media_file_id, stream_index)
) STRICT, WITHOUT ROWID;
