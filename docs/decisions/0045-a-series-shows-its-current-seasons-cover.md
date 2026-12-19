# 0045. A series shows the cover of the season the household is in

## Status

Accepted 2026-12-18, for [#86](https://github.com/juthoff/Media-Player/issues/86). Extends
[0044](0044-read-a-series-poster-as-the-series-image.md), which stands: a series' own poster is
still read and stored as its image; this record adds what a series without one stores, and what is
put ahead of the stored image when the series is read. Extends
[0043](0043-read-season-posters-and-compose-them-into-covers.md), which stands: the covers are
0043's, composed and cached as it says. Extends
[0041](0041-continue-watching-offers-a-series-once-and-moves-on.md), which stands: the specials
are no part of a series' run here either. Extended by
[0046](0046-a-series-card-is-portrait-and-shows-the-poster.md): a portrait picture of the same
poster is stored beside the cover and chosen by the same rule.

## Context

0044 was built for a library with one poster per series. The first household library it met has
none: every poster sits in a season folder, one per season. Each season got its cover, and every
series card went on showing a video frame, because a series only ever looked in its own folder.

Asked where the series' picture should come from, the household's answer was the season being
watched: season 1's cover until season 1 is finished, then season 2's.

That depends on what has been watched, which changes with every finished episode and without a
scan. `series.image_id` is written by a scan.

## Decision

**A series with no poster of its own stores its first season's.** At scan time the series' image
is its own poster's cover (0044), else the cover of the first poster found among its seasons:
the regular seasons in ascending number, then the specials; within a season its folder's poster
before the numbered one in the series' folder. The first poster that is there decides, also when
it cannot be composed, as 0043 and 0044 have it. Only then does the series borrow a frame.

**When a series is read, the current season's cover goes ahead of the stored image.** `listSeries`
and `getSeries` answer `imageId` with the cover of the current season where that season row has
one, and with the stored image otherwise.

The current season is the lowest-numbered regular season with an episode that can still play and
that the household has not completed. Once every such episode is completed it is the
highest-numbered regular season that has one, so the card stays where the household stopped. An
episode whose file is gone counts neither way. The specials are never the current season.

A season's stored cover is already its own poster, else its numbered one, else the series' (0044),
so a series with only its own poster shows that, whatever is watched. Where a series and its
season both have a poster, the season's shows.

## Alternatives considered and rejected

- **Store only; show the first season's cover for good.** No read-time work. It is not what was
  asked for, and a series ten seasons in would be recognised by a cover long left behind.
- **A second field, `currentSeasonImageId`, and let the client choose.** It keeps `imageId` a
  stored value. Every surface would choose the same way, the client would have to be changed in
  five places, and a client that did not would show the old picture. One field, decided once.
- **Work it out in the client from `getSeries`.** The cards are drawn from `listSeries`, which
  carries no seasons and no progress; a request per card is what the list exists to avoid.
- **Follow the episode Continue watching would offer (0041).** That moves by the position written
  last, so rewatching an old episode would move the cover back. The cover follows what is left to
  watch.
- **Borrow an episode frame for a current season with no cover.** A series would flip between a
  poster and a frame as the seasons go by. The stored image is steadier.

## Consequences

- A library with posters per season shows them on the series cards, the billboard and the detail
  backdrop, and they move on as seasons are finished.
- `imageId` on a series is no longer only what a scan stored. The contract says so; its shape is
  unchanged and the web client needed no change.
- `listSeries` costs a second query and `getSeries` a fifth, each one query whatever the number of
  series or episodes.
- The image a series shows can change without `updatedAt` moving. Images are fetched by id, so a
  cached listing is the only thing that can show the previous cover.
- Progress is the household's (0026), so the cover is the same on every device.
- A series whose seasons have covers only in part shows the stored image while the household is in
  a season without one.
