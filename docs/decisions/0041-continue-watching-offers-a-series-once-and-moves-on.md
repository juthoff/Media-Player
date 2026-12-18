# 0041. Continue watching offers a series once, moves on to the next episode, and borrows its cover

## Status

Accepted 2026-12-17, for [#54](https://github.com/juthoff/Media-Player/issues/54). Extends
[0036](0036-model-the-web-client-on-a-streaming-service-ui.md), which stands: the home page opens
with a Continue watching row of 16:9 frame cards, and there is no poster art. Extended by
[0042](0042-the-series-button-follows-an-episode-left-at-zero.md), which settles what the series'
button does with an episode left at 0 and accepts one same-second tie between the two rules.
Extended by [0043](0043-read-season-posters-and-compose-them-into-covers.md), which takes up the
poster files this record left as a follow-up: a season with one shows it, composed into a 16:9
cover, and a season without keeps the borrowed frame decided here.

## Context

The Continue watching row listed every partially watched episode as its own card. A series the
household was working through filled the row with several of its episodes, each shown as an
episode (its own frame, no way to the series' detail), and a series dropped out of the row the
moment an episode was finished, until someone started the next one by hand.

`listContinueWatching` returned exactly the unfinished positions. Its item named the series' title
but not its id, and carried only the episode's own frame. A season has no image in the index, and
the scanner reads no artwork from the library: every image is a frame grabbed from a video
(0036, [0012](0012-keep-the-image-id-as-the-cache-filename.md)).

Three questions were open on the issue: what a season's cover is, whether the row should move on
once an episode is finished, and whether the server or the client reduces the row to one card per
series.

## Decision

**The listing names the series and carries a cover.** `ContinueWatchingItem` gains `seriesId` and
`seasonImageId`. The cover of a season is the frame of its earliest episode that has one, else the
series' frame, which is itself its earliest episode's. It is derived when the listing is read;
nothing new is stored, and no table gains an image column.

**The listing moves on to the next episode.** When the position written last among a series'
episodes is a finished one, the listing also holds the episode to watch next, in the finished
episode's place in the order. Next is the rule the player's Up next and the detail page's primary
button already follow (`episodeChain`, `primaryEpisode` in the web client): the next by number,
crossing into the next numbered season, specials only among themselves, passing over episodes
already finished, and the one directly after when every later one is. The episode is listed once,
with its own position if it had been started and 0 otherwise. Nothing is added after a series'
last episode.

**The client shows a series once.** The server keeps listing every partially watched episode; the
web client keeps, per `seriesId`, the first item it meets, which is the most recent.

## Consequences

- A card in the row is the series: its title, its season's cover, the episode's `S2:E4` and
  progress as secondary information, a click that plays the episode, and More info that opens the
  series' detail.
- The listing is no longer only "partially watched": an item may stand at position 0. A client
  that treats it as a resume point must read 0 as "from the start", which the web client's
  `resumePosition` already does.
- Every other reader of the listing (the detail page's primary button, the episode list, the
  billboard) still sees every partially watched episode, because the reduction to one card happens
  where the row is built.
- The next-episode rule now exists twice, in SQL and in the web client. They are pinned against
  the same cases by tests on both sides; a change to one is a change to both.
- A cover is a frame, not a poster, so two seasons of a series can look alike. That is 0036's
  accepted cost of having no artwork.

## Alternatives considered

- **Read poster files from the library** (`season01-poster.jpg`, `poster.jpg`). It needs the
  scanner to recognise artwork, a copy into the image cache under a new recipe, an image column on
  `season`, and its arms in the cache's ownership queries. Not ruled out; it is a change to what
  `getImage` serves (0012 names it) and is tracked as a follow-up. `seasonImageId` is where such a
  poster would arrive, with no change to the client.
- **Reduce the row on the server.** Every client would get one item per series, but the listing
  would stop saying which other episodes are in progress, which the detail page and the billboard
  read from it today.
- **Keep the row to partially watched titles.** Simpler, and what the listing meant before, but a
  series then leaves the row exactly when the viewer is most likely to want its next episode.
