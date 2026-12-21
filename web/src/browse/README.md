# Browse and search

The Movies, Series and Search pages of
[ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md) (#1307):
every title of one kind, or every title matching the top bar's query, as a grid of cards. All
three are drawn from the listings `LibraryProvider` already loaded; none makes a request of its
own.

## What's in here

| Path | |
|---|---|
| `BrowsePage.tsx` | `BrowsePage({ kind, initialGenre })`: the page's heading with a genre picker beside it, then every movie or every series in reading order, narrowed to the picked genre; "No movies yet." or "No series yet." for a library without any. Both pages draw portrait covers and a portrait skeleton ([ADR 0047](../../../docs/decisions/0047-every-title-card-is-a-portrait-cover.md)). |
| `BrowsePage.css` | The header, the picker, the search summary and the notices of the browse and search pages. |
| `BrowsePage.test.tsx` | The heading in every state, loading, both failures, the empty kind, the grid's order and links, the picker's options, no picker without genres, filtering and back, and the initial genre known or not. |
| `BrowsePage.stories.tsx` | Movies, Series, Movies opened on film noir, loading, and a library with no movies. |
| `BrowsePage.stories.test.tsx` | The story names, each story's state, `data:` frames and no web storage. |
| `SearchPage.tsx` | `SearchPage({ query })`: the titles matching the query, prefix matches first, under one persistent count status (#1322); "Search the library." for a blank query; "No titles match." echoing the query. Portrait covers and a portrait skeleton, as every library card is ([ADR 0047](../../../docs/decisions/0047-every-title-card-is-a-portrait-cover.md)). |
| `SearchPage.test.tsx` | The heading in every state, a blank query in any library state, loading, both failures, the count's wording, the results' order and links, markup in the query shown as text, no match, and the very same count status through a match, no match, a match again and a blank query. |
| `SearchPage.stories.tsx` | Results, no results, and no query. |
| `SearchPage.stories.test.tsx` | The story names, each story's state, `data:` frames and no web storage. |
| `TitleGrid.tsx` | `TitleGrid({ label, items })`: cards in wrapping rows, a list named by `label`, every card its own tab stop; `title-grid--portrait` where every card is portrait. |
| `TitleGrid.css` | The grid's columns, matching the grid skeleton, narrower ones (at least three across) for portrait cards, and a growing card raised above its neighbours. |
| `TitleGrid.test.tsx` | The list and its cards, and the portrait class for all-portrait, mixed and empty lists. |

## How it works

```
#/movies, #/series ──► <BrowsePage kind/> ──useLibrary()──► titlesOfKind ──► genreOptions ──► <select>
                                                                          └─► filterByGenre ──► <TitleGrid/>
#/search?q=…       ──► <SearchPage query/> ──useLibrary()──► searchTitles(libraryTitles(data), q) ──► <TitleGrid/>
```

The top bar debounces its input into `#/search?q=` (`../shell/`), so each settled keystroke
re-renders the page with a new query and the results follow without a request. `App` keys the
browse page by kind, so Series opens on all genres even after a genre was picked on Movies; a
title's detail opened from a grid is drawn over it, so the picked genre survives closing it.

## Design

- **No new operation.** The listings carry title, year, genres and frame, which is all a card
  and a filter need, so browse and search are pure functions over data already in memory
  (`../library/browse.ts`, `../library/matchTitle.ts`).
- **Matching folds, never compiles.** A title and a query are compared after `normalize("NFD")`,
  dropping combining marks and lower-casing, so `amelie` finds `Amélie` and an unpointed Hebrew
  word finds a pointed one. The query is a substring, never a regular expression, so `(` or `.*`
  mean themselves and no input can make matching slow.
- **One count status, never remounted (#1322).** A status inserted with its text already in it
  is often not announced, so the search page draws one `role="status"` paragraph right below its
  heading in every state — blank, loading, failed, matching, matching nothing — outside the
  branches that swap the notice, the gate and the grid, and only its text changes: `N titles
  match “q”.`, `No titles match “q”.`, or nothing for a blank query or while the library loads
  or has failed (the gate's own status and notices speak then, so no two polite regions say the
  same thing). Like `LibraryGate`'s, it is empty until the frame after its first paint
  (`../ui/useAfterFirstFrame.ts`). The paragraph is also the visible summary above the grid: it
  wears `browse__summary` while titles match and `visually-hidden` otherwise, where the
  no-match notice already says it on screen. One element rather than a hidden status plus a
  visible line, so a screen reader reading the page does not meet the count twice.
- **The query is shown back as isolated text.** The count and the no-match notice render it
  through `IsolatedText`, so markup is shown literally and a right-to-left query cannot reorder
  the quotes around it.
- **Genre options are plain text.** An option holds only the genre's name, so there is no
  neighbouring number for a right-to-left name to reorder; the season picker, which has one,
  isolates its titles instead (`../detail/`).
- **A genre the library no longer has means all genres.** The picker's value is derived from the
  current options, so a stale or unknown key never shows an empty grid.

## Not covered here

The listings, the pure functions and `LibraryGate`, which draws the pages' loading and failure
states: [`../library/`](../library/). The cards:
[`../ui/`](../ui/). The search box: [`../shell/`](../shell/). The routes:
[`../route.ts`](../route.ts).
