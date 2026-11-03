-- 0017_subtitle_track_hearing_impaired.sql
--
-- What this changes: a new flag column on subtitle_track, hearing_impaired,
-- 0 or 1.
--
-- Why: issue #630, a follow-up from #625. 0016 gave sidecar_subtitle a
-- hearing_impaired flag read off names like Film.en.sdh.srt and noted that
-- embedded tracks had no counterpart. They have one now: the probe reads
-- ffprobe's hearing_impaired disposition, so an SDH track muxed into the file
-- is labelled the same way as one lying beside it. The column means what
-- sidecar_subtitle.hearing_impaired means.
--
-- The column takes DEFAULT 0, which 0012's flag columns do not: SQLite refuses
-- to ADD a NOT NULL column without a non-null default, since the rows already
-- in the table need a value. Every write after this one names the column, so
-- the default only ever fills rows written before it.
--
-- Backfill: none. A row stored before this migration reads 0 until its file is
-- probed again. An ordinary scan re-probes only a file whose size or
-- modification time moved; a full scan re-probes every file and so fills the
-- column for the whole library, the same route 0012 and 0014 left their own
-- columns to.
--
-- Ordering: after 0012, which creates the table, and 0014, which last added a
-- column to it. ADD COLUMN on a STRICT, WITHOUT ROWID table accepts a NOT NULL
-- column with a constant default and a CHECK, which SQLite verifies against the
-- existing rows; 0 passes it.

ALTER TABLE subtitle_track ADD COLUMN hearing_impaired INTEGER NOT NULL DEFAULT 0
    CHECK (hearing_impaired IN (0, 1));
