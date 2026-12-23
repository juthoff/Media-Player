-- 0024_media_file_cover_stream.sql
--
-- What this changes: media_file gains a nullable cover_stream_index column,
-- and the probed_at of every file a film plays from is cleared. No other
-- column of any row is altered, and no row of a file that is not a film's.
--
-- Why: issue #111, the last part of #109 (ADR 0047). A film with no poster
-- file beside it takes the cover art its own file carries as its portrait: an
-- MP4 or M4V covr atom, which ffprobe reports as a video stream with the
-- attached_pic disposition. cover_stream_index is that stream's absolute
-- ffprobe index as the last probe found it, the number the extraction maps
-- by, as video_stream_index (0004) is the feature's. It is stored on the row
-- because it comes from the probe, and a probe runs only when a file is new
-- or changed: a rescan of an untouched library reads it back from here, so a
-- film without embedded art costs no ffmpeg run to find that out. NULL is a
-- file with no such stream, or one not probed since this migration.
--
-- Backfill: by re-probe, of films only. A stored row holds NULL until its file
-- is probed again, and an unchanged file never is, so without help the films
-- already in a library would show no embedded art until someone asked for a
-- full scan. The scanner probes any row whose probed_at is NULL however
-- unchanged it looks, so clearing it is what asks for that probe: every film's
-- file is probed once by the next scan, which moves that media_file row's
-- updated_at once, and not again. 0010 declined to clear probed_at, because
-- doing it for every row re-probes a whole library over SMB on the first start
-- of the build. This clears it only where the new column can matter: an
-- episode's file gains nothing from a cover stream, and is left alone. A file
-- that is no title's has no row in movie and is left alone too; it is probed
-- when it changes, as before.
--
-- A tombstoned film's file is cleared with the rest. Its deleted_at is not
-- touched, and if the file comes back it is probed rather than taken on trust,
-- under the identifier it always had.
--
-- No CHECK constraint and no default, following 0003, 0004 and 0010:
-- internal/media is what refuses a stream with no stated index, by leaving the
-- field NULL, and stream 0 is a real stream.
--
-- Ordering: after 0001, which creates media_file and movie.

ALTER TABLE media_file ADD COLUMN cover_stream_index INTEGER;

UPDATE media_file SET probed_at = NULL
    WHERE id IN (SELECT media_file_id FROM movie);
