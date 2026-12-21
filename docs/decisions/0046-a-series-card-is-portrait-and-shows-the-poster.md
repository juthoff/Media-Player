# 0046. A series card is portrait and shows the poster

## Status

Accepted 2026-12-19, for [#86](https://github.com/juthoff/Media-Player/issues/86). Supersedes one
sentence of [0036](0036-model-the-web-client-on-a-streaming-service-ui.md), "every card is a
landscape 16:9 card", for a list that holds only series; the rest of 0036 stands. Extends
[0043](0043-read-season-posters-and-compose-them-into-covers.md),
[0044](0044-read-a-series-poster-as-the-series-image.md) and
[0045](0045-a-series-shows-its-current-seasons-cover.md), which stand: the 16:9 cover is still
composed, stored and chosen as they say, and this record adds a second picture beside it, found and
chosen the same way.

Amended by [0047](0047-every-title-card-is-a-portrait-cover.md): a film has a portrait too, and
every list, mixed rows and search included, is drawn as portrait cards.

## Context

A poster is portrait and every card was 16:9. 0043 filled the difference with a blurred copy of the
poster behind it. On the household's own library that read as borders left and right of every
cover, and the household asked for them to go.

Asked how, it chose portrait cards for series, with the whole poster on them, over cropping the
poster into the landscape card.

The landscape cover cannot simply be replaced. The continue-watching row, the billboard and the
detail backdrop are landscape and show it, and a client handed one image cannot tell a poster from
an episode's frame, which a series without a poster still shows.

## Decision

**A poster is composed into two pictures.** Beside 0043's cover, a scan composes a portrait: the
poster cropped to its largest centred 2:3 region and scaled to 480x720, with nothing added around
it. It is made by the same unprivileged, memory-bounded ffmpeg run, under the same allow list and
limits, without the poster's colour profile, and cached under an identifier of its own
(`poster-portrait-v1`). The cover decides: the portrait of a poster whose cover was refused is not
attempted, and a poster whose portrait alone fails keeps its cover.

**A row names both.** `season.poster_id` and `series.poster_id` sit beside `image_id` and are
resolved with it: a season's from its folder's poster, else its numbered one, else the series'; a
series' from its own poster, else its first season's (0045). A row no poster reaches has none. Both
columns are read by the image sweep and by the owner lookup `getImage` runs, each through an index.

**The API serves it as `posterImageId`** on a series, chosen as `imageId` is (0045): the portrait
of the season the household is in, else the stored one, else omitted.

**A list of series alone is drawn as portrait cards** showing `posterImageId`; a series without one
shows its frame cropped to the card. A list that mixes films and series keeps 16:9 cards, so a row
has one height, and shows a series' portrait cropped to fill the card from its top. Search results
keep 16:9 cards whatever they hold: the list changes with every key, and its grid would otherwise
reflow while the household types.

**A scan names the posters nothing asked for.** Each poster file found in a place no indexed series
or season looks, at most twenty a root, is logged at INFO. A series left without a cover was until
now indistinguishable from one with no poster.

## Alternatives considered and rejected

- **Crop the poster into the 16:9 card.** No borders and no layout change. A 2:3 poster loses
  about two thirds of its height, which is usually where the title is. Offered, and not chosen.
- **Replace the 16:9 cover with the portrait.** One picture, no new column. The landscape surfaces
  would crop it as above, and a client could not tell a series that has a poster from one showing
  a frame.
- **Serve the portrait as a variant of the cover's id** (`getImage?shape=portrait`). No column, but
  the owner lookup, the sweep and the cache-name check would each need to know a second file hangs
  off an identifier, and the client would still need a flag to know the variant exists.
- **Keep the poster's own shape.** Scaled to fit 480x720 without cropping, a card would need bars
  or a client-side crop for every poster that is not 2:3. Cropping once, at scan time, gives every
  portrait card the same picture shape.
- **Portrait cards in mixed rows too.** At the same width they are more than twice as tall as a
  film's card; at the same height they are a third as wide. Either breaks the row.

## Consequences

- A poster costs two ffmpeg runs the first time it is seen, and none on a rescan while it is
  unchanged. The first scan after this ships composes the portrait of every poster already covered.
- The cache holds a second file per poster, about the size of the first.
- The continue-watching row, the billboard and the detail backdrop still show the 16:9 cover with
  its blurred sides.
- A poster that is not near 2:3, a landscape `folder.jpg` for one, loses its sides on a portrait
  card.
- `Season` in the contract still carries no image, so the season list of a series shows none.
