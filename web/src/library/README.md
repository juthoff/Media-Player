# The library

The data every library page — home, the browse pages, search and a title's detail — is built from:
the three listings the server answers, loaded once and shared, and the pure functions that turn
them into rows, cards and a featured title
([ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)).
Nothing here draws anything; the pages that do are in [`../home/`](../home/) and beside it.

## What's in here

| Path | |
|---|---|
| `LibraryProvider.tsx` | `LibraryProvider({ client })` loads `listMovies`, `listSeries` and `listContinueWatching` in parallel, once, and shares their state (`loading`, `ready` with the data, or `error`), a `retry`, a per-session `seed` and the client through `useLibrary()`. |
| `LibraryProvider.test.tsx` | Loading first, one abortable call per listing, ready with each listing's items, no refetch on a re-render or a second consumer, the very error of any failing listing, retry through loading, abort on unmount, the seed drawn once, and `useLibrary` refused outside a provider. |
| `LibraryGate.tsx` | `LibraryGate({ children, skeleton })` (#1337): a library page's loading state (a hidden status and the page's skeleton) and failures (`ui/LoadFailure`: not paired, or Try again), and the children once the listings are ready. Home and the grid pages sit behind it. |
| `buildRows.ts` | `buildRows(data)`: the home page's rows — Continue watching, the genres carried by at least `MIN_GENRE_TITLES` titles (largest first, at most `MAX_GENRE_ROWS`), Movies, Series — `libraryTitles(data)`, every title tagged movie or series, `tagTitles(type, summaries)`, the one place a `LibraryTitle` is built, `TITLE_COLLATOR`, the one collator every page sorts titles and genres with, and `genreKey`, the trimmed lower-case spelling every genre is grouped by. Pure. |
| `buildRows.test.ts` | The empty library, row order, the threshold, spellings merged into one genre, a title once per row, ordering by size and then name, the cap, sorting within a row, inputs left alone, the tagger, and the collator's order. |
| `pickBillboard.ts` | `pickBillboard(titles, seed)`: the featured title — one with a frame when any has one — chosen by the seed, so it stays the same while the provider is mounted. |
| `pickBillboard.test.ts` | Null for nothing, framed titles preferred, every title when none is framed, the seed's mapping to a candidate, and determinism. |
| `browse.ts` | `titlesOfKind(data, kind)`, `genreOptions(titles)` and `filterByGenre(titles, key)`: a browse page's titles in reading order, its genre picker's choices, and the titles of one genre. Pure. |
| `browse.test.ts` | Each kind tagged and ordered, numbers as numbers, an empty listing, genre keys and first spellings, blank genres skipped, filtering by any spelling, and inputs left alone. |
| `matchTitle.ts` | `foldForSearch` and `searchTitles(titles, query)`: search that ignores case, accents and Hebrew or Arabic points, compares the query as text, and ranks titles starting with it first. Pure. |
| `matchTitle.test.ts` | Folding, blank queries, both directions of case and accents, matches anywhere, regex characters as text, right-to-left titles, ranking, numeric order, and inputs left alone. |
| `primaryEpisode.ts` | `primaryEpisode(series, continueWatching)`: the episode a series' Play or Resume starts — the one in progress, else the first regular episode, else the first at all — with its season and progress. Pure. |
| `primaryEpisode.test.ts` | The episode in progress (most recent first, other titles ignored), specials skipped, a season without episodes skipped, specials only, and no episodes. |
| `cards.ts` | `titleCardItem` and `continueCardItem`: a title, or a title in progress, as the props of a card in a row — its links, frame URL, details and progress — and `frameUrl`, which drops an id the client refuses instead of throwing. |
| `cards.test.ts` | Each card's links for a movie, a series, a movie in progress and an episode in progress, the episode's label, the progress fraction and a zero duration, and frames absent or refused. |

## How it works

```
App ──► <LibraryProvider client> ──listMovies, listSeries, listContinueWatching──► state
          └── useLibrary() ──► home/<HomePage/>: buildRows(data) ──► rows ──► cards.ts ──► ui/<TitleRow/>
                                              pickBillboard(libraryTitles(data), seed) ──► <Billboard/>
```

`App` puts the provider around the library pages only. Moving between them keeps the listings;
opening the player unmounts the provider, so coming back loads them afresh and Continue watching
shows where the viewer stopped. A 401 has already forgotten the device token through the client's
`onUnauthorized`, so a page shows "not paired" rather than offering a retry.

## Design

- **The rows are a pure function of the listings.** `buildRows` takes the three lists and returns
  plain data, so the ordering rules (#1305) are unit tests, not rendering tests, and a page only
  maps rows to components.
- **Genres are grouped case-insensitively, and shown as first spelled.** `Drama`, `drama` and
  ` Drama ` are one row, so a library tagged by hand does not split; a title listed twice under it
  still appears once. A genre name is server text: the row heading renders it through `IsolatedText`.
- **The featured title is stable while the provider stays mounted, not per render.** The provider
  draws one `Math.random()` when it mounts, and `pickBillboard` maps it to a candidate; coming back
  from the player remounts it, so a new title may be featured. The listings carry no
  description, so the billboard prefers a title with a frame and fetches the description itself.
- **A series plays from its detail.** A listing does not say which episode to start, so a series'
  card leads to its detail; the billboard, which fetches the series anyway, plays its first episode.
- **An episode in progress has no More info.** `ContinueWatchingItem` does not name the episode's
  series id, so there is no detail to link to; the card resumes the episode instead.
- **Frames never throw during a render.** `ApiClient.imageUrl` refuses an empty, `.` or `..` id;
  `frameUrl` turns that into "no frame", and the card draws its placeholder.

## Not covered here

The pages that draw this data: [`../home/`](../home/), [`../browse/`](../browse/) and
[`../detail/`](../detail/). The cards and rows themselves:
[`../ui/`](../ui/). The API operations: [`../api/`](../api/).
