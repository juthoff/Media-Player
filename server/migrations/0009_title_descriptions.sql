-- 0009_title_descriptions.sql
--
-- What this changes: movie, series, season and episode each gain a nullable
-- description TEXT column, holding the plot text of the Kodi-style .nfo
-- sidecar that sat beside the title on the last scan — the file's own .nfo
-- for a movie or an episode, tvshow.nfo in the series folder, season.nfo in
-- the season folder.
--
-- Why: issue #583. The index had a thumbnail per title but no descriptive
-- text anywhere, and the household wants episode and season plots. They come
-- from sidecars already on the share rather than from any network lookup
-- (docs/decisions/0016); plot is the only field read, so one column per
-- table is the whole of the schema change. Titles, years and numbering stay
-- parsed from paths.
--
-- Backfill: none. NULL is the correct value for every existing row — nothing
-- has read a sidecar yet — and the next scan fills the column for every
-- title that has one. A row is only rewritten when the text differs, so the
-- no-op rescan stays a no-op once it has.
--
-- The conventions of 0001 apply unchanged: STRICT tables, and a bare TEXT
-- column with no default, so the absence of a sidecar is NULL rather than an
-- empty string the API would have to special-case.

ALTER TABLE movie ADD COLUMN description TEXT;
ALTER TABLE series ADD COLUMN description TEXT;
ALTER TABLE season ADD COLUMN description TEXT;
ALTER TABLE episode ADD COLUMN description TEXT;
