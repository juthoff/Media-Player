# 0043. Read a season's poster file and compose it into a 16:9 cover

## Status

Accepted 2026-12-18, for [#75](https://github.com/juthoff/Media-Player/issues/75). Extends
[0041](0041-continue-watching-offers-a-series-once-and-moves-on.md), which stands: a season's
cover arrives as `seasonImageId`, and a season with no poster keeps the frame 0041 borrows for it.
Extends [0036](0036-model-the-web-client-on-a-streaming-service-ui.md), which stands: every card
is a landscape 16:9 card, and a series' own card is still a frame. Extends
[0012](0012-keep-the-image-id-as-the-cache-filename.md), which stands: the id is still the cached
file's name, and `getImage` still serves only JPEGs this server made. Superseded in part by
[0044](0044-read-a-series-poster-as-the-series-image.md): a series' poster is read after all and
becomes the series' image, a season without a poster of its own takes it, and a season's folder
accepts `folder` and `cover` beside `poster`. Extended by
[0046](0046-a-series-card-is-portrait-and-shows-the-poster.md): a poster is also composed into a
2:3 portrait with nothing around it, stored beside the cover. Clarified 2026-12-23: "a season's
folder" includes the folder of a season only embedded tags name
([0021](0021-embedded-tags-take-precedence.md)), such as `1 Season`, which the parser does not
read as a season folder. That season takes the poster in the one folder all of its episodes sit
in, directly below the series' folder, unless another season claims that folder or has an episode there, or the folder's
name declares a season itself (`Season 01` holding files tagged season 2). The season row still
records no folder.

## Context

0041 gave the Continue watching row a cover per season, borrowed from the season's earliest
episode. Two seasons of one series can look alike that way, and a frame is not what a viewer
recognises a season by. 0041 listed reading poster files as an alternative it did not rule out.

Libraries laid out for Kodi or Jellyfin usually carry that artwork already: `season01-poster.jpg`
beside the season folders, or `poster.jpg` inside one. The scanner treats such a file as any other
file it cannot play, and reports it as unmatched after every scan.

Two things stood in the way of simply serving those files.

- **A poster is portrait, 2:3. Every card is 16:9** (0036). Cropped to the card, a poster shows a
  band of a little over a third of its height, which usually cuts off both the title and the faces.
- **Everything `getImage` serves was made by this server.** The route answers without a credential
  (0010), with a fixed `image/jpeg` type, and every file in the cache is ffmpeg's own output. 0012
  rests its argument on the id naming "the frame" and nothing else, and names serving anything
  else as the point at which it would have to be reopened. A poster copied in as it is would put
  bytes written by whoever can write to the share behind that route.

A poster is also untrusted input in the way a sidecar is (0016): anyone who can write to the share
can write one.

## Decision

**A season's poster file is read.** The scan recognises, without regard to case and with the
extensions `.jpg`, `.jpeg` and `.png`:

- `poster.<ext>` directly inside a season's folder, and
- `season<NN>-poster.<ext>` and `season-specials-poster.<ext>` directly inside the series' folder,
  for season `NN` and for the specials (season 0).

Where a season has both, the file in its own folder wins. A recognised poster is no longer
reported as unmatched. Any other image file still is.

**The server composes the cover; it does not copy the poster.** ffmpeg decodes the poster and
writes one 640×360 JPEG: the whole poster, scaled to the card's height and centred, over a
blurred, enlarged copy of itself that fills the rest. That file is cached and served like a frame.
ffmpeg runs for it as it does for a frame: as the unprivileged child (0033), on a descriptor the
server opened inside the library root, with no path on its command line, and under an allow list
that admits still images only. The poster's size is capped before it is read.

**The cover is the season's, stored on the season.** `season` gains an `image_id`. Its id comes
from the same keyed derivation as a frame's (0010), under a recipe of its own and from the
poster's own path, size and modification time, so a changed poster gets a new id and an unchanged
one is found in the cache with one `stat`. `seasonImageId` is the season's own image where it has
one, else the borrowed frame, else the series' frame. A poster that is removed takes its cover
with it at the next scan; one that cannot be read at that moment leaves the stored cover in place.

**A series' poster is not read.** A series' card, the billboard and the detail backdrop stay
frames, as 0036 has them.

## Alternatives considered and rejected

- **Copy the poster into the cache as it is.** The least code, and the picture is untouched. But
  it makes `getImage` serve bytes a writer on the share chose, which is the case 0012 names; a PNG
  would need a second content type on a route that has one; and the card would still crop it.
- **Serve the poster in portrait and let the card letterbox it.** The picture is whole and sharp.
  The client would have to be told a cover is a poster, which is a new contract field, and the
  card would need a second layout. 0041 chose `seasonImageId` so that the client would not change.
- **Crop the poster on the card.** No composition step. A centred band of a portrait poster is
  rarely the part worth seeing.
- **Read the series' `poster.jpg` as well**, as a fallback for a season or as the series' own
  card. It would put composed posters among frame cards on every page, which reopens 0036's look
  as a whole rather than one row's cover. Left for its own decision.
- **Keep frames only.** 0041's position. It costs nothing and leaves seasons hard to tell apart,
  which is what the issue set out to change.

## Consequences

- A season with a poster file shows it on its Continue watching card. The web client and the shape
  of the contract do not change; the contract's prose about `seasonImageId` and `getImage` does.
- `getImage` serves a second kind of image. It is still a JPEG this server encoded, under the same
  id pattern, modes and checks, so 0010's and 0012's arguments carry over: the id names one cached
  picture, and whoever can list the cache can read it. What 0012 calls "the frame" is, from here
  on, a frame or a composed cover.
- ffmpeg now decodes still images the household wrote, where before it decoded only the MP4
  family. The poster run has its own argument list and its own allow list; the frame run's is
  unchanged, and a still image is refused there as before.
- A fourth table carries an image id. Both ownership queries (`ImageRepo.ReferencedIDs`, which the
  sweep trusts, and the owner lookup `getImage` asks) gain a season arm, and the owner lookup an
  index. A missing arm would let the sweep delete live covers.
- A cover costs one ffmpeg run per poster, once: a rescan of an untouched library finds every
  cover cached.
- A poster shown at card height inside a 16:9 box is small, about 240 pixels wide of 640. It is
  recognisable rather than detailed.
- `poster.jpg` in a series' folder, fanart and landscape artwork are still reported as unmatched.
