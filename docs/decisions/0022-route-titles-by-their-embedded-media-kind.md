# 0022. A file's embedded media kind decides whether it is a film or an episode

## Status

Accepted 2026-11-01, for [#601](https://github.com/juthoff/Media-Player-archive/issues/601), part of
[#597](https://github.com/juthoff/Media-Player-archive/issues/597). Amends
[0021](0021-embedded-tags-take-precedence.md) in part. 0021 rejected keying a series by its
`tvsh`; that rejection still holds for every file inside a series folder, and is lifted only for a
TV-Show-tagged file that sits in no series folder. Everything else in 0021 stands.

## Context

Until now a root's configured `type` was the only thing that decided movie-versus-episode. Every
file in a movie root was a film, and every file in a series root an episode. A file that says what
it is through the MP4 `stik` atom (ffprobe's `media_type`) was not listened to. A tagged episode
filed in a film library became a film called by its filename, and a music video became a film too.

The probe has decoded and stored `stik` since #598. The household wants it to outrank the root's
type, in the same spirit as 0021: what a file says about itself wins.

## Decision

**A root's `type` is now the default kind. A file's embedded `stik` outranks it.**

| `stik` | What the file becomes |
|---|---|
| 9 Movie | A film, in either kind of root. |
| 10 TV Show, with `tvsh`, `tvsn` and `tves` | An episode, in either kind of root. |
| 10 TV Show, lacking any of the three | The root's type, plus a warning naming the missing atoms. |
| 1 Music, 2 Audiobook, 5 Whacked Bookmark, 6 Music Video, 11 Booklet, 14 Ringtone, 21 Podcast, 23 iTunes U | Not indexed. |
| Missing, 0, or any other byte | The root's type. |

- **The table follows mp4v2's `MP4ItmfStik`**, as Subler and AtomicParsley name the bytes.
- **Short Film has no byte of its own.** The taggers that offer it write 9, so it is a film.
- **0 (Home Video) is read as unrecognised, not skipped.** Taggers from before iTunes 9 wrote 0 for
  every film, and skipping them would empty a library tagged a decade ago. This departs from the
  issue's list on the owner's decision.
- **Only `stik` moves a file.** `tvsh`, `tvsn` and `tves` alone change nothing about where a file
  goes, so every library tagged before #601 indexes exactly as it did.

**An episode in no series folder is keyed by its show.** A file inside a series folder joins that
folder's series as before, with 0021's majority-`tvsh` title. A file anywhere in a movie root, or
loose in a series root, joins the series keyed `"/" + tvsh`. That key is stored in
`series.folder_name`, which is never served, never joined into a path and never matched against a
sidecar, and the leading slash means no folder name can ever equal it.

- **Seasons and episodes of a show come from the tags alone.** `naming.ParseShow` places them, every
  season is season-relative, and no season has a folder.
- **A show has no `tvshow.nfo`.** There is no folder for one to sit in. Its image is its earliest
  episode's frame, as for any series.
- **Shows are bounded like folders.** A show is cut at `maxSeriesFolderFiles` files, with one
  truncation row at its first file. Shows whose names render alike are withheld whole, under
  `ReasonConfusableShow`, as lookalike series folders are.
- **A loose file tagged with a folder's own show name is a second series** beside the folder's,
  not a member of it. The two can carry the same title.

**A file whose kind changes between scans moves cleanly.**

- **Progress moves with it.** The playback positions recorded against the old title are re-keyed
  onto the new one in the same transaction that deletes the old title. Where a profile already has
  a position on both, the more recently written wins.
- **A refused new title keeps the old one.** If the new title cannot be written (a film with no
  title, an episode withheld or blocked), the old title and its positions stay until a scan can
  place the file. This is the rule 0021 and #443 already apply to withheld scopes.
- **A retag from one show to another keeps the episode id and its progress.** Episodes are keyed
  by their media file, so only the empty old series is pruned. That answers 0021's objection that
  keying by `tvsh` would make "a retag move every progress row".

**A skipped kind is logged, not reported.** The file's `media_file` row is kept so it is not probed
again on every scan, but it gets no title and no unmatched-report row. An Info line naming the file
and its kind is written each time the file is probed: once per changed file, and again on a full
scan. A movie or episode row it already had is deleted. The positions recorded against that title
stay in the table, unreachable, because a position is never destroyed (ProgressRepo's rule).

**`ambiguousSeasons` is reported whenever a run reconciled series** in a library, a movie library
included, and is omitted only when none were.

**Every root's walk is charged the lookalike width.** A movie root can now raise lookalike rows,
so the #547 exemption that charged it the narrower ordinary width is withdrawn.

## Alternatives considered and rejected

- **Merge a loose tagged file into a series folder of the same name.** That would let files outside
  a folder contend for its episode slots. It would also extend the folder lookalike protections to
  every file in the root.
- **A readable key prefix such as `tvsh:`.** That is a legal folder name, so a folder could collide
  with a show.
- **Delete the old title when the new one is refused.** That loses the positions on a file the next
  scan might still place.
- **Report every skipped kind.** A music-video collection beside the films would bury every real
  finding under one row per clip.
- **Skip `stik` 0 as the issue listed.** That silently empties libraries tagged by older tools.
- **Charge a movie root the wide width only once a TV-Show file turns up.** The walk spends its
  budget before the probe has said anything about kinds.

## Consequences

- A root's `type` in the configuration and the contract means "default kind". A movie root can
  list series, and a series root films.
- An untagged library, and one tagged without `stik`, index exactly as before.
- `loadRoot` reads every title table for every root: five queries rather than a movie root's two,
  the extra three empty for an untagged one.
- A film library named wholly in Cyrillic, Greek or Arabic now truncates at roughly 70,000 files
  rather than 200,000, as a series library already did.
- A full scan of a library holding many skipped files writes one Info line per file.
- The header comment of `server/migrations/0001_initial_schema.sql` says a series is its folder.
  Migrations are checksummed and cannot be edited, so this record is where a series keyed by show
  is documented.
