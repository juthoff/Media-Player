# A title's detail

The More info view of
[ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md) (#1306):
a modal dialog opened at `#/title/{movie|series}/{id}` over the page it came from, with the
title's frame as a backdrop, its facts and description, the button that plays it, and for a series
a season picker and the episode list.

## What's in here

| Path | |
|---|---|
| `TitleDetail.tsx` | `TitleDetail({ type, id, onClose })`: fetches the title, shows the skeleton while it loads under one hidden status that stays mounted and says `Loading…` only then (as `../library/LibraryGate` does, #1385), then the backdrop, name, year, runtime or season and episode counts, genres and description paragraphs; Play, or Resume from the position plus Start over (a movie's routed and worded by `../library/movieAction`, #1420); a notice for a title not in the library, a failure (Try again) or an unpaired browser. Owns the dialog's focus, Escape (not its auto-repeats) and `has-modal`; the inert page beside it is `App`'s. |
| `TitleDetail.css` | The dimmed page and the raised panel rising into place, the backdrop faded into the panel, the hero's title and actions, the facts beside the genres, the episode rows, and the full-screen layout on a narrow screen. |
| `TitleDetail.test.tsx` | Loading, the one persistent status (empty in the first render, `Loading…` a frame later, the very same node emptied once loaded, not found or failed, #1385), the dialog's name, one abortable fetch, Close and Escape, focus in and back out, `has-modal`, a movie's facts and description, Play versus Resume and Start over, the position set apart in the Resume link, a series' counts, the season picker and its isolated titles, the initial season, the episode list and each episode's parts, absolute numbers, progress (a hidden bar, the percentage in the link's name, from continue-watching or the episode's own, full when finished, an entry at 0 for the episode a series moved on to never hiding its own progress, #54), the series' primary button (including the episode after the last finished), a series with no episodes (no Episodes section), empty seasons left out of the picker, seasons and episodes in number order, and the three failure notices. |
| `TitleDetail.stories.tsx` | A movie unstarted and started, a series with several seasons, a series with finished episodes (full bars, `Play S1:E4`, #1387), a season with a title, an absolute-numbered season, loading, and not found. |
| `TitleDetail.stories.test.tsx` | The story names, one dialog each, the state each story is about, `data:` frames and no web storage. |
| `TitleDetailFocus.stories.tsx` | A card on an `inert`-while-open page, as `App` lays it out; its play function, run in Chromium by `make test-stories`, checks that closing the detail returns focus to the card once `inert` is lifted, which jsdom cannot. |
| `EpisodeList.tsx` | `EpisodeList({ series, initialSeasonId, continueWatching })`: the season picker over the seasons that have episodes, in number order, and the picked season's episodes in number order (nothing when no season has one), each a link that plays it with its number (and absolute number), frame, title, runtime, progress (a decorative bar, the percentage at the end of the link's name; its continue-watching entry where that carries a position, else its own `progress`, full when finished) and description. `seasonName(season)` is an option's text. |
| `watchedOf.ts` | `watchedOf(progress)`: the percentage an episode's bar shows — 100 when finished, the rounded share of the duration otherwise, null without progress or for a zero duration (#1395). |
| `watchedOf.test.ts` | No progress, a zero duration, a finished episode wherever it stopped, an unfinished own record and a continue-watching entry. |

## How it works

```
App ── #/title/{type}/{id} ──► <div .app-shell inert/>  +  <TitleDetail type id onClose/>
                                                                ├── useTitle: getMovie | getSeries (abortable, retryable)
                                                                ├── useLibrary(): client, continueWatching
                                                                ├── movie: movieAction(movie) ──► Play | Resume from 31:20 + Start over
                                                                └── series: primaryEpisode(series, continueWatching)
                                                                            ──► pickAction(pick): Play S1:E1 | Resume S2:E4 + Start over
                                                                            <EpisodeList/> on the pick's season
```

`App` closes the detail with `history.back()` when a page was shown before it in this tab, so the
viewer's own Back button agrees with Close; a detail opened directly from a link replaces its
hash with the page beneath (home) instead, since there is nothing to go back to.

## Design

- **A dialog drawn over the page, not a page of its own.** The page keeps its scroll position and
  its rows, so closing the detail lands the viewer where they were. `App` passes `inert` to its
  `.app-shell` (the top bar and the page) while a title is open, so Tab and assistive technology
  stay inside the dialog, and the dialog moves focus to Close. A browser refuses focus inside an
  inert subtree, which orders the rest: the dialog reads the focused card in its first render,
  before the commit that makes the page inert, and returns focus to it from a passive effect's
  clean-up, which React runs only after the commit that removes the dialog has lifted `inert`. A
  layout effect's clean-up would be too early: React runs it while deleting the dialog, before it
  updates the sibling's attribute. One path ends with focus on the document body instead: a hash
  that moves straight from one title to another (an edited URL, or back and forward between two
  details). `App` keys the detail by title, so the second mounts while the first's Close still has
  focus, takes that button as its opener, and finds it gone on close. Nothing in the app links one
  detail to another.
- **Resume and Start over are routes.** `#/play/{type}/{id}?start=resume` and `?start=begin`
  (`route.ts`) say where playback starts, so the buttons are plain links the player reads (#1309).
- **The primary episode is a pure function.** `library/primaryEpisode` picks the episode in
  progress, unless one was finished since and another follows it (#54), else the one after the
  last finished, else the first regular episode. Finished
  episodes are known from each episode's own `progress`, which `getSeries` carries (#1329);
  continue-watching drops them.
- **The picker offers only seasons with episodes, by number.** `EpisodeList` lists
  `library/seasonOrder`'s `orderedSeasons(series)` — the order `primaryEpisode` and the player's
  next episode follow, never the answer's own (#1340) — minus every season with no episodes, so the
  picker never lands on an empty list. A series with no episodes at all gets no Episodes section,
  only the hero's `No episodes yet.` (#1326). The season shown first is the primary episode's;
  without one, the first regular season (1 and up), so the specials that sort first are not where
  the list opens.
- **Untrusted text in an `<option>` is isolated with FSI and PDI.** An option holds plain text only,
  so a season's title is wrapped in U+2068 and U+2069 — the text form of `<bdi>` — and cannot
  reorder the season number before it. Titles and genres elsewhere go through `IsolatedText`;
  descriptions are paragraphs of their own with `dir="auto"`.
- **An episode's progress is in its link's name.** The watched bar on the frame is `aria-hidden`
  and only draws; the link's name ends with visually hidden text, so it reads `E3 Title 50 min,
  40% watched` (#1323). A `progressbar` inside the link would nest a widget in a widget and leak
  into its name — the same rule as `TitleCard` in [`../ui/`](../ui/). The position is the episode's
  continue-watching entry, else its own `progress` (#1329), so a finished episode, which
  continue-watching drops, draws a full bar and reads `100% watched` wherever it stopped. An entry
  at 0 is passed over: the listing holds the episode a series moved on to there (#54, ADR 0041),
  which says nothing about how far that episode got and must not hide its own progress.
- **Full-screen on a phone.** Below 40rem the panel fills the screen and the episode rows stack.

## Not covered here

The routes and the page beneath: [`../App.tsx`](../App.tsx) and [`../route.ts`](../route.ts). The
listings and the primary episode: [`../library/`](../library/). The skeleton, notice and icons:
[`../ui/`](../ui/). Playback from `?start=`: [`../player/`](../player/).
