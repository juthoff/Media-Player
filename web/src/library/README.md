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
| `LibraryGate.tsx` | `LibraryGate({ children, skeleton })` (#1337): a library page's loading state (the page's skeleton) and failures (`ui/LoadFailure`: not paired, or Try again), and the children once the listings are ready, under one persistent hidden status that says "Loading the library…" while loading and nothing otherwise (#1321). Home and the grid pages sit behind it. |
| `LibraryGate.test.tsx` | The status and skeleton while loading, the status drawn empty in the first render, and the very same status node, emptied, once ready and through a failure and a retry. |
| `buildRows.ts` | `buildRows(data)`: the home page's rows — Continue watching (a series once, at the first, most recent of its listed episodes, #54), Recently added (the newest `RECENT_TITLES` titles by `addedAt`, movies and series mixed, #1313), the genres carried by at least `MIN_GENRE_TITLES` titles (largest first, at most `MAX_GENRE_ROWS`), Movies, Series — `seriesIdOf(item)`, the series an item to carry on with stands for, which the row and its cards both group and link by, `libraryTitles(data)`, every title tagged movie or series, `tagTitles(type, summaries)`, the one place a `LibraryTitle` is built, `TITLE_COLLATOR`, the one collator every page sorts titles and genres with, `byTitle(a, b)`, the one comparator of two titles by name in that order, `genreKey`, the trimmed lower-case spelling every genre is grouped by, and `groupByGenre(titles)`, the genres by key with their first spelling and their titles, which the genre rows and `browse.ts`'s picker both read. Pure. |
| `buildRows.test.ts` | The empty library, row order, the threshold, spellings merged into one genre, a title once per row, ordering by size and then name, the cap, sorting within a row, inputs left alone, the tagger, the collator's order, Recently added's order, cap, tie-break, placement and omission, the title comparator, the genres as grouped, and Continue watching reduced to one episode per series with movies and unnamed series kept and the listing left whole, and `seriesIdOf`: an episode's series, none for a movie or an episode naming none (#54). |
| `parseInstant.ts` | `parseInstant(timestamp)`: a contract timestamp as epoch milliseconds, `-Infinity` for one that cannot be read, so it sorts as the oldest — the one reading Recently added (`addedAt`) and `primaryEpisode` (`updatedAt`) compare by. Pure. |
| `parseInstant.test.ts` | Readable timestamps, with a fraction, an offset and before the epoch, unreadable ones, and an unreadable one below the earliest readable. |
| `pickBillboard.ts` | `pickBillboard(titles, seed)`: the featured title — one with a frame (an `imageId` that `ui/isNonEmpty` accepts) when any has one — chosen by the seed, so it stays the same while the provider is mounted. |
| `pickBillboard.test.ts` | Null for nothing, framed titles preferred, every title when none is framed, the seed's mapping to a candidate, and determinism. |
| `browse.ts` | `titlesOfKind(data, kind)`, `genreOptions(titles)` and `filterByGenre(titles, key)`: a browse page's titles in reading order, its genre picker's choices (the genres of `groupByGenre`, in reading order), and the titles of one genre. Pure. |
| `browse.test.ts` | Each kind tagged and ordered, numbers as numbers, an empty listing, genre keys and first spellings, blank genres skipped, filtering by any spelling, and inputs left alone. |
| `matchTitle.ts` | `foldForSearch` and `searchTitles(titles, query)`: search that ignores case, accents and Hebrew or Arabic points, compares the query as text, and ranks titles starting with it first. Pure. |
| `matchTitle.test.ts` | Folding, blank queries, both directions of case and accents, matches anywhere, regex characters as text, right-to-left titles, ranking, numeric order, and inputs left alone. |
| `primaryEpisode.ts` | `primaryEpisode(series, continueWatching)`: the episode a series' Play or Resume starts — the one most recently played and not finished (from the episode's own unfinished `progress` at any position, one left at 0 being offered from the start with no progress, #77, or from continue-watching at a position `resumePosition` would resume from, #1422; where an episode has both, the newer `updatedAt` stands for it and a tie keeps the entry, #1432), unless an episode was finished since and one follows it, which then wins (#54), else the one after the most recently finished (`episodeChain.ts`'s `nextEpisode`, #1329), walked past those finished too (#1386), else the first regular episode, else the first at all, by number — with its season and progress. Pure. |
| `primaryEpisode.test.ts` | The episode in progress (most recent first across both sources, other titles ignored, own progress left at 0, Infinity or below 0 counted and offered from the start, #77, a continue-watching entry at such a position not counted, which neither hides the episode's own progress nor beats a genuine one, #1422, and the issue's case of a series left at 0 after a finish, through `pickAction`), an entry against the episode's own newer progress — finished, at 0 or further on — and against own progress that is older, equal or unreadable (#1432), the episode after the last finished (across a season, by recency, none after the last regular or special), in progress over an older finish and moving on after a newer one, carrying the position of the episode moved on to (#54), specials skipped, a season without episodes skipped, specials only, no episodes, and an answer listed out of order. |
| `pickAction.ts` | `pickAction(pick)` (#1392): a series' primary button for its pick — `Resume S2:E3` resuming it with a Start over route beside, else `Play S1:E1` — the one wording the billboard and the detail share. Pure. |
| `pickAction.test.ts` | A pick without progress, one in progress by its own record and by a continue-watching entry, and a special's label. |
| `movieAction.ts` | `movieAction(movie)` (#1398): a movie's primary button — the route that resumes it, with the Start over route, when `resumePosition` says it is in progress, else the plain play route — and its words, `verb` (`Resume` or `Play`) and `from` (`from 31:20`, or null), which each caller composes (#1420): the one rule the billboard and the detail share. Pure. |
| `movieAction.test.ts` | A movie in progress, a fractional position, one past an hour, one unstarted, finished or with an unusable position, each with its words, and the routes of the movie given. |
| `playRoutes.ts` | `playRoutes(item, resuming)` (#1397): the play routes of a movie or an episode — the plain route, or the one that resumes it with the Start over route beside — built once for `pickAction` and `movieAction`. Pure. |
| `playRoutes.test.ts` | A movie and an episode, resuming and not, an id that needs encoding, and each route read back by `parseRoute`. |
| `seasonOrder.ts` | `orderedSeasons(series)` (#1340): the seasons by number, specials first, each with its episodes by number — the one order `primaryEpisode` and `nextEpisode` share. Pure. |
| `seasonOrder.test.ts` | Seasons and episodes shuffled in the answer come out ordered, other fields kept, the input left alone, and no seasons. |
| `episodeChain.ts` | `nextEpisode(series, episodeId)` (#1310): the episode after another — the next by number in its season, else the first of the next season with any; specials (season 0) chain only among themselves; numbers are ordered by `orderedSeasons`. The one chain `primaryEpisode` walks and the player's Up next offers. Pure. |
| `episodeChain.test.ts` | Gaps, season boundaries, empty seasons, the last episode, unknown ids, specials kept apart, seasons placed by embedded tags, and unsorted input left unchanged. |
| `resumePosition.ts` | `resumePosition(progress)` (#1340): where a title resumes — its position, or 0 when there is no progress, it is finished, or the position is not a finite, positive number. The player seeks by it; the detail shows Resume when it is above 0. It reads a continue-watching entry the same way (#1422). Pure. |
| `resumePosition.test.ts` | A started title's position, no progress, finished, zero, non-finite and negative positions, and a continue-watching entry at each. |
| `useTitle.ts` | `useTitle(client, type, id)` (#1340): fetches a title's detail with `getMovie` or `getSeries` and answers `loading`, `ready` with the title tagged movie or series, or `error`, with a `retry`. A new id aborts the old request. The billboard and the detail dialog both use it. |
| `useTitle.test.ts` | Loading with one abortable call, ready for a movie and a series, the very error, retry through loading, a new id aborting the old request and hiding its late answer, and abort on unmount. |
| `cards.ts` | `titleCardItem` and `continueCardItem`: a title, or a title in progress, as the props of a card in a row — its links, frame URL, details and progress; an episode to carry on with stands for its series, on its season's cover with More info on the series (#54); every library title is a portrait cover, its portrait poster (`posterImageId`, a movie's or a series') where it has one and its frame cropped to fill where not ([ADR 0047](../../../docs/decisions/0047-every-title-card-is-a-portrait-cover.md)) — `frameUrl`, which drops an id the client refuses instead of throwing, and `boundImageUrl(client)`, the one way a page hands the client's `imageUrl` on. |
| `cards.test.ts` | Each card's links for a movie, a series, a movie in progress and an episode in progress, the episode's label, the progress fraction and a zero duration, frames absent or refused, the bound URL builder, and an episode of a named series as the series: its season's cover and the fallbacks to its own frame, More info on the series, an empty bar where the listing moved on to it, and a movie left as it is (#54). |

## How it works

```
App ──► <LibraryProvider client> ──listMovies, listSeries, listContinueWatching──► state
          └── useLibrary() ──► home/<HomePage/>: buildRows(data) ──► rows ──► cards.ts ──► ui/<TitleRow/>
                                              pickBillboard(libraryTitles(data), seed) ──► <Billboard/>
```

`App` puts the provider around the library pages only. Moving between them keeps the listings;
opening the player unmounts the provider, so coming back loads them afresh and Continue watching
shows where the viewer stopped. The server's own 401 has already forgotten the device token through
the client's `onUnauthorized`, and `App` swaps the pages for the pairing screen (#1330); a page that
still shows such an error says "not paired" rather than offering a retry. A proxy's 401 (#1331) is
an ordinary failure, with Try again.

## Design

- **The rows are a pure function of the listings.** `buildRows` takes the three lists and returns
  plain data, so the ordering rules (#1305) are unit tests, not rendering tests, and a page only
  maps rows to components.
- **Recently added is by arrival, and a series arrives with each new episode.** The server's
  `addedAt` is when a movie was first indexed and, for a series, when its newest episode was, so a
  show that gains an episode moves up beside a newly added film (#1313). Titles added at the same
  instant fall back to `TITLE_COLLATOR` order, and an `addedAt` that cannot be read sorts last
  rather than breaking the sort (`parseInstant`).
- **Genres are grouped case-insensitively, and shown as first spelled.** `Drama`, `drama` and
  ` Drama ` are one row, so a library tagged by hand does not split; a title listed twice under it
  still appears once. A genre name is server text: the row heading renders it through `IsolatedText`.
- **The featured title is stable while the provider stays mounted, not per render.** The provider
  draws one `Math.random()` when it mounts, and `pickBillboard` maps it to a candidate; coming back
  from the player remounts it, so a new title may be featured. The listings carry no
  description, so the billboard prefers a title with a frame and fetches the description itself.
- **A series plays from its detail.** A listing does not say which episode to start, so a series'
  card leads to its detail; the billboard, which fetches the series anyway, plays its first episode.
- **Continue watching shows a series once, as the series** (#54, ADR 0041). The server lists every
  episode in progress and, once a series was last left on a finished episode, the one that
  follows, at 0. `buildRows` keeps the first item of each `seriesId`, the most recent, for the row
  only: the listing stays whole for the detail's button and the billboard. `continueCardItem`
  draws that episode as its series: the series' name, the season's cover (`seasonImageId`: the
  cover the server composed from the season's poster file or the series', or a borrowed frame; else the episode's
  own), the `S2:E4` label and the bar as secondary, a click that
  plays the episode, and More info that opens the series' detail. An episode that names no series
  keeps its own card with no More info.
- **The row and the detail's button offer the same episode.** `primaryEpisode` resumes the episode
  most recently in progress unless one was finished since and something follows it; it then moves
  on, as the listing does, and resumes the episode moved on to where that one had been started.
  An episode opened and left at 0 is where the series was left too, as it is for the listing,
  which leads the series with it (#77, ADR 0042): the button offers it from the start, as Play.
  One tie within a single second is accepted to differ (ADR 0042).
- **Frames never throw during a render.** `ApiClient.imageUrl` refuses an empty, `.` or `..` id;
  `frameUrl` turns that into "no frame", and the card draws its placeholder. The builder is always
  handed on as `boundImageUrl(client)`, never as `client.imageUrl` torn off its client.
- **One order, one resume rule.** A series' seasons and episodes are ordered by number
  (`orderedSeasons`), not trusted in the answer's order, so the episode a series starts with and
  the one the player offers next agree; and the detail's Resume follows the very rule the player
  seeks by (`resumePosition`).
- **"After the last finished" is the player's "next".** Continue-watching drops a finished title,
  so `primaryEpisode` reads finished episodes from the `progress` each episode of `getSeries`
  carries (#1329) and hands the most recent one to `nextEpisode` (`episodeChain.ts`), the rule
  the player's Up next follows too: a series opens on the very episode the Up next card would have
  offered when that one ended. Episodes along that chain that were finished too, watched out of
  order, are walked past to the first unfinished one; when all are finished, the one directly
  after is played again from the start (#1386). The rule lives here and the player imports it:
  nothing in this directory, tests included, imports from a page directory, so there is no cycle.
- **The loading status is a live region that is already there (#1321).** A `status` inserted with
  its text in it is often not announced, so `LibraryGate` draws one visually hidden status outside
  its branches, mounted through loading, failure and ready alike, and changes only its text. The
  provider starts in `loading`, so the gate's first render draws the region empty and an effect
  schedules the text for the next animation frame, after that render is painted: "Loading the
  library…" is then a change inside a region the screen reader already knows, as with the player's
  announcer. (Setting the state straight in the effect would also be lint-refused, by
  `react-hooks/set-state-in-effect`.) Tests therefore wait for the text rather than reading it right
  after the render. Once loading ends the text empties again; a failure is announced by its own
  alert.

## Not covered here

The pages that draw this data: [`../home/`](../home/), [`../browse/`](../browse/) and
[`../detail/`](../detail/). The cards and rows themselves:
[`../ui/`](../ui/). The API operations: [`../api/`](../api/).
