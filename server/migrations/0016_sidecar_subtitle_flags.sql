-- 0016_sidecar_subtitle_flags.sql
--
-- What this changes: two new flag columns on sidecar_subtitle, forced and
-- hearing_impaired, each 0 or 1.
--
-- Why: issue #625, part of #602. Releases name a subtitle that carries only
-- the foreign passages Film.en.forced.srt, and one written for deaf and
-- hard-of-hearing viewers Film.en.sdh.srt or Film.en.cc.srt. Until now such a
-- name was an orphan the scan dropped; the scanner now reads the flag off the
-- name, and a player needs it to pick the forced track on its own and to label
-- the SDH one. forced means what subtitle_track.forced means for an embedded
-- track. hearing_impaired has no embedded counterpart yet: ffprobe reports a
-- hearing_impaired disposition, but reading it is a separate change.
--
-- The columns take DEFAULT 0, which 0013's columns do not: SQLite refuses to
-- ADD a NOT NULL column without a non-null default, since the rows already in
-- the table need a value. 0 is also the right value for them — a row stored
-- before this migration came from a name that carried no flag, because a
-- flagged name was an orphan then.
--
-- Backfill: none. Every stored row is correctly unflagged, as above. A
-- sidecar whose name the new rule reads differently — one previously orphaned
-- is a new row anyway — is relabelled by the next full scan, which compares
-- both flags with the language before it decides a row is unchanged.
--
-- Ordering: after 0013, which creates the table. ADD COLUMN on a STRICT,
-- WITHOUT ROWID table accepts a NOT NULL column with a constant default and a
-- CHECK, which SQLite verifies against the existing rows; 0 passes it.

ALTER TABLE sidecar_subtitle ADD COLUMN forced INTEGER NOT NULL DEFAULT 0 CHECK (forced IN (0, 1));

ALTER TABLE sidecar_subtitle ADD COLUMN hearing_impaired INTEGER NOT NULL DEFAULT 0
    CHECK (hearing_impaired IN (0, 1));
