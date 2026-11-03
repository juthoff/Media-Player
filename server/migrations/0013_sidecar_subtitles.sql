-- 0013_sidecar_subtitles.sql
--
-- What this changes: one new table, sidecar_subtitle, holding one row per
-- subtitle file a scan found beside an indexed file — Casablanca.en.srt next
-- to Casablanca.mp4.
--
-- Why: issue #606, part of #602 and ADR 0019. A household's subtitles are as
-- often a .srt, .vtt or .ass beside the video as a stream inside it, and the
-- player picks among both. 0012's subtitle_track cannot hold these: it is keyed
-- by a stream index a sidecar does not have, and every re-probe of the video
-- retires all of that file's subtitle_track rows before restoring the ones the
-- probe lists, which would retire every sidecar with them. A separate table is
-- written by the scanner's discovery pass alone, so a probe cannot reach it.
--
-- A row is keyed by its file and its own relative path, which is what the
-- WebVTT conversion (#607) opens it by. size_bytes and mtime_unix_nano are the
-- fingerprint a rescan compares, as media_file's pair is, so an unchanged
-- sidecar is neither opened again nor converted again.
--
-- Deleted outright, not soft-deleted the way subtitle_track and media_file
-- are: nothing reaps this table, and anyone who can write to the share could
-- leave one retired row behind per rename per scan for ever. Nothing is lost by
-- it either — #607 names the cached WebVTT file by its content, so a sidecar
-- that comes back is converted to the same name again.
--
-- Backfill: none. The first scan after this migration finds every sidecar new.
--
-- Ordering: after media_file, which it references with ON DELETE CASCADE, so
-- reaping a tombstoned file takes its sidecars with it.
--
-- WITHOUT ROWID, because the primary key is the only way the table is read —
-- by file, in path order. The conventions of 0001 apply otherwise: STRICT,
-- timestamps as RFC 3339 text, and no default on any column. codec carries
-- ffprobe's names for the three formats, so it reads like subtitle_track.codec.

-- The cascade is inert unless the connection turns foreign_keys on, which
-- internal/storage's dsn does for every connection the server opens.
CREATE TABLE sidecar_subtitle (
  media_file_id   TEXT    NOT NULL REFERENCES media_file (id) ON DELETE CASCADE,
  relative_path   TEXT    NOT NULL,
  -- INVARIANT: lists every value of internal/scanner's subtitleCodecs; a codec
  -- outside it fails the whole of a root's Apply, and with it the root's scan.
  codec           TEXT    NOT NULL CHECK (codec IN ('subrip', 'webvtt', 'ass')),
  language        TEXT,
  size_bytes      INTEGER NOT NULL CHECK (size_bytes >= 0),
  mtime_unix_nano INTEGER NOT NULL,
  webvtt_name     TEXT,    -- written only by the WebVTT conversion (#607); a rescan leaves it
  created_at      TEXT    NOT NULL,
  updated_at      TEXT    NOT NULL,
  PRIMARY KEY (media_file_id, relative_path)
) STRICT, WITHOUT ROWID;
