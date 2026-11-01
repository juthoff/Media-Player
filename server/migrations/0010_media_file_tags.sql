-- 0010_media_file_tags.sql
--
-- What this changes: media_file gains nine nullable columns holding the
-- descriptive metadata the file carries about itself, as the last probe read
-- it out of ffprobe's format.tags: tag_title (©nam), tag_year (the year ©day
-- starts with), tag_genre (©gen), tag_description (the first of ldes, desc
-- and ©cmt, in that order, that is not blank), tag_show (tvsh), tag_season
-- (tvsn), tag_episode (tves), tag_episode_id (tven) and tag_media_kind (stik).
--
-- Why: issue #598, the first step of #597, which weighs a file's own metadata
-- against its .nfo sidecar and its path; how they rank is decided where they
-- are indexed, not here, and ADR 0016 stands until that is recorded. The
-- values are stored on the file's row rather than re-read on demand because
-- they come from the probe, and a probe runs only when a file is new or
-- changed — so a rescan of an untouched library reads them back from here
-- rather than forking ffprobe again. Nothing indexes from them yet; that is #597's later steps.
--
-- Backfill: none. NULL is what every existing row holds until its file is
-- probed again, which happens when the file changes or on a full scan. Clearing
-- probed_at here to force that would re-probe a whole library over SMB on the
-- first start of this build, so an operator who wants the tags of files nobody
-- touched runs one full scan instead.
--
-- No CHECK constraints, following 0003 and 0004: internal/media is what
-- refuses an out-of-range number, by leaving the field NULL, and a constraint
-- here could only turn that same value into a failed scan. The conventions of
-- 0001 apply unchanged otherwise: STRICT tables, and bare columns with no
-- default, so a tag a file does not carry is NULL rather than an empty string
-- or a zero — season 0 is a real season.

ALTER TABLE media_file ADD COLUMN tag_title TEXT;
ALTER TABLE media_file ADD COLUMN tag_year INTEGER;
ALTER TABLE media_file ADD COLUMN tag_genre TEXT;
ALTER TABLE media_file ADD COLUMN tag_description TEXT;
ALTER TABLE media_file ADD COLUMN tag_show TEXT;
ALTER TABLE media_file ADD COLUMN tag_season INTEGER;
ALTER TABLE media_file ADD COLUMN tag_episode INTEGER;
ALTER TABLE media_file ADD COLUMN tag_episode_id TEXT;
ALTER TABLE media_file ADD COLUMN tag_media_kind INTEGER;
