# 0047. Every title card is a portrait cover

## Status

Accepted 2026-12-21, for [#109](https://github.com/juthoff/Media-Player/issues/109). Amends
[0046](0046-a-series-card-is-portrait-and-shows-the-poster.md): its portrait picture, recipe and
cache stand, and so does how a series and a season choose theirs. Two of its sentences do not: "a
list that mixes films and series keeps 16:9 cards" and "search results keep 16:9 cards". Extends
[0043](0043-read-season-posters-and-compose-them-into-covers.md)'s rule that the nearest poster
decides to a film's own posters.

Lands in three parts: the film's sidecar poster and the contract field first, then the client,
then the art embedded in a video.

## Context

0046 drew portrait cards only where a list holds series alone. A film had no poster at all: a scan
read poster files for seasons and series only, so a `poster.jpg` beside a film was reported as
unmatched, and a row such as Recently added, which mixes the two, stayed landscape and cropped each
series' portrait from its top.

The household asked for every card to show the cover of the title it stands for, films included,
and for a mixed row to be portrait like any other. Its films carry their posters the way Kodi,
Jellyfin and Plex expect, as a sidecar file, and many MP4 and Matroska files also carry cover art
inside them.

## Decision

**A film's poster is a file beside it or in its folder.** In a movie library a scan reads
`<video name>-poster` beside the video, at any depth, and `poster`, `folder` or `cover` in a folder
below the root, ranked as 0044 ranks them. Each is a `.jpg`, `.jpeg` or `.png`. The extension,
`-poster` and the folder names compare with their ASCII letters lowercased, as the series names
do; the video name in `<video name>-poster` is matched as written, as the file system names it. A folder's poster belongs to the folder's
film only when the folder holds one: in a folder of several films it is no film's, and is named as
unmatched. A video the scan found in the folder and could not yet make a title of, an unreadable
file or one whose first probe failed for a reason that says nothing about it, counts as a film
there (#114), so a film does not take the folder's poster for one scan and lose it on the next. The nearer file decides, as in 0043. A `<video name>-poster` that is there decides even
when it is refused, and the folder's is not then tried. A film tagged Movie inside a series root
reads `<video name>-poster` beside it and nothing else (amended for #113; it first got no poster):
`poster`, `folder` and `cover` there are the series' and the season's, and a name that is both,
`season01-poster` in the series folder, stays the season's. A scan cannot tell which file is a
film until it has probed it, so every other `-poster` image in a series root is set aside as a
film's, and one no film asks for is named in the log as unmatched instead of being reported as an
unmatched file.

**A film's poster becomes the portrait alone.** It is composed by 0046's recipe, cached under its
identifier and named by a new `movie.poster_id` column, which the sweep and the owner lookup read
as they read the series' and the season's. No 16:9 cover is composed for a film: its `imageId`
stays a frame of the video, which the billboard, the detail backdrop and the continue-watching row
show, so a poster costs a film one ffmpeg run.

**The API serves it as `posterImageId`** on `MovieSummary`, and so on `Movie`. It is omitted where
no poster reaches the film.

**Art embedded in the video is the fallback.** Where a film has no sidecar poster, a scan extracts
the cover its file carries: an MP4 or M4V `covr` atom, which `ffprobe` reports as a video stream
with `disposition.attached_pic`. It goes through the same bounded ffmpeg run into the same
portrait. Where both exist, the sidecar wins: it is what the household put beside the film, and
the same precedence Kodi and Jellyfin give local images over embedded ones.

As shipped for #111: the probe records the first attached picture that is a JPEG or a PNG as
`media_file.cover_stream_index`, so a film without one costs no ffmpeg run to find that out. The
portrait is cached under a recipe of its own and an identifier derived from the video's path, size
and modification time, so it is composed once and again only when the file changes. The embedded
cover is asked only when no poster file is found: a poster file that is there and refused leaves
the film with no portrait, as it does without embedded art. A Movie-tagged film in a series root
takes its embedded cover on the same terms; an episode's is not read. Migration `0024` clears
`probed_at` on every film's file, so the first scan after it probes each film once to find its
cover and composes one portrait per film that has one and no poster file.

This decision first named a Matroska attachment, `cover.jpg` or `cover.png`, as a second source.
That is dropped until the scanner indexes Matroska at all: it indexes `.mp4` and `.m4v` only, so
no film could reach it, and an attachment is read by another ffmpeg path than an attached picture.

**Every card is portrait.** The home rows and the Movies, Series and search grids draw every card
as a portrait showing the title's `posterImageId`, whatever the list holds. A title without one
shows its frame cropped to fill the portrait card, so a row keeps one shape.

## Alternatives considered and rejected

- **Compose a 16:9 cover for a film too, as for a series.** One more ffmpeg run and cache file per
  poster, and the landscape surfaces would trade a real frame for a poster with blurred sides,
  which 0046 already recorded as a cost.
- **Embedded art before the sidecar.** It travels with the file, but the household cannot change
  it without rewriting the video, while a sidecar is one file to replace.
- **Let a folder's poster reach every film in the folder.** A collection folder would show one
  film's poster on all of them.
- **Keep mixed rows landscape (0046).** It holds a row to one height, but the household chose
  covers over the films' frames, and a portrait row is one height too.

## Consequences

- A film's poster costs one ffmpeg run the first time it is seen, and none on a rescan while it is
  unchanged. The first scan after this ships composes the portrait of every film poster.
- A movie root's `poster.jpg` at the root itself, and a folder poster in a folder of several films,
  are still reported as unmatched.
- A film with embedded art and no poster file costs one ffmpeg run over its video the first time,
  which reads the file's index and the picture, not the film.
- The scan after migration `0024` probes every film again, once. A film ffprobe now refuses loses
  its title until a probe succeeds, as on a full scan.
- Until the client part lands, `posterImageId` on a film is served and not yet shown.
- Search results reflow as the household types, which 0046 avoided by keeping them landscape.
