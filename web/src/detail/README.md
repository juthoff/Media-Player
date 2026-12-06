# A title's detail

The More info view of
[ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md) (#1306):
a modal dialog opened at `#/title/{movie|series}/{id}` over the page it came from, with the
title's frame as a backdrop, its facts and description, the button that plays it, and for a series
a season picker and the episode list.

## What's in here

| Path | |
|---|---|
| `TitleDetail.tsx` | `TitleDetail({ type, id, onClose })`: fetches the title, shows the skeleton while it loads, then the backdrop, name, year, runtime or season and episode counts, genres and description paragraphs; Play, or Resume from the position plus Start over; a notice for a title not in the library, a failure (Try again) or an unpaired browser. Owns the dialog's focus, Escape (not its auto-repeats), the inert page beside it and `has-modal`. |
| `TitleDetail.css` | The dimmed page and the raised panel rising into place, the backdrop faded into the panel, the hero's title and actions, the facts beside the genres, the episode rows, and the full-screen layout on a narrow screen. |
| `TitleDetail.test.tsx` | Loading, the dialog's name, one abortable fetch, Close and Escape, focus in and back out, `has-modal`, a movie's facts and description, Play versus Resume and Start over, a series' counts, the season picker and its isolated titles, the initial season, the episode list and each episode's parts, absolute numbers, progress, the series' primary button, a series with no episodes, and the three failure notices. |
| `TitleDetail.stories.tsx` | A movie unstarted and started, a series with several seasons, a season with a title, an absolute-numbered season, loading, and not found. |
| `TitleDetail.stories.test.tsx` | The story names, one dialog each, the state each story is about, `data:` frames and no web storage. |
| `EpisodeList.tsx` | `EpisodeList({ series, initialSeasonId, continueWatching })`: the season picker and the picked season's episodes, each a link that plays it with its number (and absolute number), frame, title, runtime, progress and description. `seasonName(season)` is an option's text. |

## How it works

```
App ── #/title/{type}/{id} ──► .app-shell (made inert by the detail)  +  <TitleDetail type id onClose/>
                                                                ├── useTitle: getMovie | getSeries (abortable, retryable)
                                                                ├── useLibrary(): client, continueWatching
                                                                ├── movie: resumePosition(progress) ──► Play | Resume + Start over
                                                                └── series: primaryEpisode(series, continueWatching)
                                                                            ──► Play S1:E1 | Resume S2:E4 + Start over
                                                                            <EpisodeList/> on the pick's season
```

`App` closes the detail with `history.back()` when a page was shown before it in this tab, so the
viewer's own Back button agrees with Close; a detail opened directly from a link replaces its
hash with the page beneath (home) instead, since there is nothing to go back to.

## Design

- **A dialog drawn over the page, not a page of its own.** The page keeps its scroll position and
  its rows, so closing the detail lands the viewer where they were. The dialog makes its siblings
  (`App`'s `.app-shell`: the top bar and the page) `inert` while open, so Tab and assistive
  technology stay inside it, and moves focus to Close. On close it lifts `inert` first and then
  returns focus to the card, in one effect: a browser refuses focus inside an inert subtree.
- **Resume and Start over are routes.** `#/play/{type}/{id}?start=resume` and `?start=begin`
  (`route.ts`) say where playback starts, so the buttons are plain links the player reads (#1309).
- **The primary episode is a pure function.** `library/primaryEpisode` picks the episode in
  progress, else the first regular episode. The listings say nothing of finished episodes, so
  "the one after the last finished" cannot be known yet.
- **Untrusted text in an `<option>` is isolated with FSI and PDI.** An option holds plain text only,
  so a season's title is wrapped in U+2068 and U+2069 — the text form of `<bdi>` — and cannot
  reorder the season number before it. Titles and genres elsewhere go through `IsolatedText`;
  descriptions are paragraphs of their own with `dir="auto"`.
- **Full-screen on a phone.** Below 40rem the panel fills the screen and the episode rows stack.

## Not covered here

The routes and the page beneath: [`../App.tsx`](../App.tsx) and [`../route.ts`](../route.ts). The
listings and the primary episode: [`../library/`](../library/). The skeleton, notice and icons:
[`../ui/`](../ui/). Playback from `?start=`: [`../player/`](../player/).
