# 0021. A file's own tags take precedence over its sidecar and its path

## Status

Accepted 2026-11-01, for [#599](https://github.com/juthoff/Media-Player-archive/issues/599), part of
[#597](https://github.com/juthoff/Media-Player-archive/issues/597). Supersedes
[0016](0016-metadata-comes-from-sidecars-not-the-network.md) in part: its rule that a title's
description comes from the `.nfo` sidecar alone, its rejection of the description embedded in the
MP4 as the primary route, and its rule that titles, years and episode numbers come from paths
alone. Everything else in 0016 stands — nothing is fetched from the network, the sidecar is still
re-read on every scan and still the source for series and seasons, and its bounds and its
handling of an unreadable sidecar are unchanged.

Amended in part by [0022](0022-route-titles-by-their-embedded-media-kind.md): the rejected
alternative "Key a series by its `tvsh`" still holds inside a series folder, but a TV-Show-tagged
file in no series folder is keyed by its show.

Extended by [0023](0023-genres-are-a-list-read-from-the-tag-then-the-sidecar.md), which adds
genres to this record's table: `©gen` first, then the `.nfo` sidecar's `<genre>` elements.

## Context

Since [#598](https://github.com/juthoff/Media-Player-archive/issues/598) the probe decodes `format.tags` —
the MP4 atoms `©nam`, `©day`, `ldes`/`desc`/`©cmt`, `tvsh`, `tvsn`, `tves` and more — and stores
them on `media_file`. Nothing indexed from them. A title's name, year and numbers still came from
its path, its description from a sidecar.

That ordering puts the least specific source first. A path is written by whoever filed the file
and often only approximates the title (`casablanca_final_v2.mp4`); a sidecar is written by a
scraper beside the file; the tags are written into the file itself, usually by the same tool that
named the episode, and they travel with it when it is moved or renamed. The household wants what a
file says about itself to win.

ADR 0016 rejected letting a second source override titles and numbering because "a disagreement
between the two [would be] a question nobody has settled". This record settles it.

## Decision

**Each field is taken from the first of three sources that supplies it: the file's embedded tag,
then the `.nfo` sidecar beside it, then the path. Each field falls through on its own, and a file
with no tags indexes exactly as before.**

| Field | Tag | Then |
|---|---|---|
| Movie title | `©nam` | the filename |
| Movie year | `©day` (a year or a full timestamp) | the `(YYYY)` in the filename |
| Episode title | `©nam` | what follows the filename's number |
| Season number | `tvsn` | the season folder |
| Episode number | `tves` | the filename's leading digits |
| Description (movie, episode) | `ldes` → `desc` → `©cmt` | the `.nfo` sidecar's plot |
| Series title | the `tvsh` most of its placed episodes carry | the folder name |

- **A tag year outranks the filename's**, even when the two disagree.
- **A tag must render as something.** A title, show or description made only of characters that draw
  nothing (a Hangul filler, a lone joiner) is treated as absent, the rule a path-derived title is
  already held to.
- **A movie whose name yields no title is indexed from its `©nam`**, and is no longer reported.
  A path that is not relative to its root is never rescued: that refusal is about containment, not
  naming.
- **The series key stays the folder name.** Retagging a show renames the row, it does not mint a new
  one. When episodes disagree, the show name most of them carry wins, and a tie goes to the name
  whose first carrier sorts first by path, so the title is stable across scans. Series year and
  description stay the folder's and `tvshow.nfo`'s; there is no file to embed them into.
- **A season tag places a file wherever it sits** below the series folder — in another season's
  folder, loose, nested, or in `Extras/`. A season only tags name has no folder name and no title,
  and no `season.nfo`. A file tagged into another season does not bid for its own folder's number.
  A season tag with no episode tag keeps the filename's number; an episode tag with no season tag
  keeps the folder's season.
- **A tagged episode number is season-relative.** It never reads as absolute, takes no part in
  deciding the season's numbering mode, and a season of nothing but tagged files is season-relative
  whatever an override asks for. The next season's anchor is still the highest number *as written
  on the files*: a tagged file whose name carries a number anchors on that number, and only a name
  with none anchors on its tag, so tagging one season never renumbers the untouched season after it.
- **No tag escapes a withheld scope.** A file in a folder withheld for a lookalike name, or a bare
  season withheld on an incomplete scan, stays reported whatever its tags say, and a tag naming a
  withheld season number is reported with that season's reason. Two files claiming one slot are
  settled by path order, tagged or not, and the lookalike rules judge the title the app shows — the
  tag's when there is one.
- **Files trading numbers move in one scan.** Two files can now swap `tves` without either path
  changing, a slot cycle no path change could make. The episode writer parks one member of each
  cycle at a free number and retries, so the swap completes rather than stalling for ever.

## Alternatives considered and rejected

- **Keep the path first and let tags fill only what it lacks.** The least disruptive, and the
  inverse of what the household asked for: a well-tagged file in a badly named folder would keep
  the bad name.
- **Let tags fill titles and descriptions but never numbers.** Numbers are where paths are most
  often wrong for files that were tagged by a library tool and then dropped into a flat folder; it
  would leave the case that most needs the tags unhelped. Considered and declined by the owner
  when this was planned.
- **Key a series by its `tvsh`.** Would merge folders that share a show name and split one folder
  whose files disagree, and make a retag move every progress row. The folder stays the key.
- **Let a tag lift a file out of a lookalike-withheld folder.** A share writer could then pick which
  of two indistinguishable folders' files is trusted, which is what withholding exists to prevent.

## Consequences

- A household that tags its files gets their titles, years, numbers and descriptions without
  renaming anything. One that does not sees no change.
- A tag is as writable as a filename and is untrusted on the same terms. It is bounded and scrubbed
  by the probe, never reaches a path, and is refused where it would escape a withheld scope. A
  `tvsh` can repeat another series' title; displayed titles were never guaranteed distinct, since
  paths alone already allow it.
- Editing a description is now two places for a movie or episode with a tagged synopsis: the tag
  wins, so the sidecar edit shows only once the tag is removed.
- A rescan of an untouched library still writes nothing: tags are stored on `media_file` and read
  back without re-probing, and a file whose re-probe fails keeps its stored tags.
- While a slot cycle is being undone, a parked episode is briefly stored at its parking number
  between two writes of the same scan.
- The header comment of `server/migrations/0010_media_file_tags.sql` still says nothing indexes
  from the tags and that 0016 stands. It cannot be edited — migrations are checksummed, comments
  included, and an edited one would stop every index that applied it from opening — so this record
  is where that statement is corrected.
- The contract no longer says titles come only from filenames, that the season folder's number is
  never overridden, or that a season always has a folder name.
