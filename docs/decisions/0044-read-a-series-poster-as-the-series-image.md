# 0044. Read a series' poster file as the series' image

## Status

Accepted 2026-12-18, for [#86](https://github.com/juthoff/Media-Player/issues/86). Supersedes one
sentence of [0043](0043-read-season-posters-and-compose-them-into-covers.md), "a series' poster is
not read", and widens the names it reads in a season folder; the rest of 0043 stands, and this
record builds on it: the composition, the cache, the id and the unprivileged ffmpeg run are 0043's.
Extends [0036](0036-model-the-web-client-on-a-streaming-service-ui.md), which stands: every card
is still a landscape 16:9 card. Extended by
[0045](0045-a-series-shows-its-current-seasons-cover.md): a series with no poster of its own
stores its first season's rather than a frame, and the cover of the season the household is in is
shown ahead of the stored image. Superseded in part by
[0046](0046-a-series-card-is-portrait-and-shows-the-poster.md): a card in a list of series alone
is portrait, and shows a second picture composed from the same poster.

## Context

0043 gave a season a cover composed from its poster file, and left the series' own poster for a
decision of its own, because a composed poster among frame cards changes the look of every page
rather than of one row.

With 0043 deployed, that is what was missing. A library laid out for Kodi, Jellyfin or Plex nearly
always has one piece of artwork per series, `poster.jpg` or `folder.jpg` in the series' folder,
and seldom one per season. The series cards in the rows and the grid went on showing a video
frame, and the poster went on being reported as a file the server cannot play.

A frame is also a poor way to recognise a series: it is whatever was on screen a tenth of the way
into the first episode.

## Decision

**A series' poster file is read.** In a series library the scan recognises, without regard to
case and with the extensions `.jpg`, `.jpeg` and `.png`, a file named `poster`, `folder` or
`cover` directly inside the series' folder. Where a folder holds more than one, `poster` wins over
`folder`, and `folder` over `cover`. A season's folder accepts the same three names, where 0043
read `poster` alone, so one rule covers both places. A recognised file is no longer reported as
unmatched.

**The composed cover is the series' image.** It is composed and cached exactly as a season's is
(0043), and stored where the series' frame was: `series.image_id`. Everything that shows the
series therefore shows it: its cards, the billboard and the detail backdrop. A series with no
poster keeps the frame borrowed from its earliest episode. So does one whose poster is not a
picture this server will compose. A poster that could not be read at that moment leaves the
stored image in place, and a series with nothing stored takes the frame: unlike a season, a series
has nothing to fall back to when it is read, so it is never left without a picture it could have.

**A season without a poster of its own takes the series'.** A season's cover is its own folder's
poster, else the numbered poster in the series' folder, else the series' poster. Only after those
does a listing borrow an episode's frame for it (0041).

## Alternatives considered and rejected

- **Show the poster on cards only, and keep the frame for the billboard and the backdrop.** The
  large surfaces would stay sharp. It needs a second image on a series in the contract, a
  regenerated client and a client change, for a difference a household may not want: one series,
  two pictures.
- **Read `poster` only.** It matches 0043 to the letter. `folder.jpg` is what Kodi and Plex
  write, so a common library would show nothing.
- **Read landscape artwork (`landscape.jpg`, `fanart.jpg`) and prefer it.** It is already 16:9 and
  would fill a card without the blurred border. It is a different picture with a different job,
  usually without the title on it, and deciding between it and the poster per surface is the
  first alternative again. Left open.
- **Keep the season's borrowed frame ahead of the series' poster.** Seasons would stay easier to
  tell apart. A series with one poster would then show it on its card and a frame on the
  Continue watching card of the same series, which reads as two different titles.

## Consequences

- A series with a poster shows it everywhere. On the billboard and the detail backdrop the
  composed cover, a poster about 240 pixels wide over its own blur, is soft. Accepted.
- No migration, no query and no contract shape changes: the id sits in a column that already
  carries an image id, and a season that takes the series' cover stores the same id in its own.
  Both columns are already in the sweep's referenced set and in the owner lookup `getImage` asks.
- A series costs one more ffmpeg run, once, shared by every season that falls back to it.
  Composition stays on demand (0043, as built): nothing is composed for a file no series or
  season asks about.
- Two seasons of one series look alike again on Continue watching unless each has a poster of its
  own, which is what 0041 set out to avoid with frames. The label on the card still tells them
  apart.
- A scan whose walk was cut short cannot say which posters exist, and leaves every stored image
  as it is, frame or cover. A server without ffmpeg can say, and only cannot compose: a series
  whose poster is there keeps its stored image, and one with no poster follows its episodes'
  frames as it always did, so it does not go on naming the frame of an episode that has left.
- Posters for films, and landscape artwork, are still reported as unmatched.
