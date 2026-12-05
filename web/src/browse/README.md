# Browse and search

The Movies, Series and Search pages of
[ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md) (#1307):
every title of one kind, or every title matching the top bar's query, as a grid of cards. All
three are drawn from the listings `LibraryProvider` already loaded; none makes a request of its
own.

## What's in here

| Path | |
|---|---|
| `BrowsePage.tsx` | `BrowsePage({ kind, initialGenre })`: the page's heading with a genre picker beside it, then every movie or every series in reading order, narrowed to the picked genre; "No movies yet." or "No series yet." for a library without any. |
| `BrowsePage.css` | The header, the picker, the search summary and the notices of the browse and search pages. |
| `BrowsePage.test.tsx` | The heading in every state, loading, both failures, the empty kind, the grid's order and links, the picker's options, no picker without genres, filtering and back, and the initial genre known or not. |
| `BrowsePage.stories.tsx` | Movies, Series, Movies opened on film noir, loading, and a library with no movies. |
| `BrowsePage.stories.test.tsx` | The story names, each story's state, `data:` frames and no web storage. |
| `SearchPage.tsx` | `SearchPage({ query })`: the titles matching the query, prefix matches first, with their count as a status; "Search the library." for a blank query; "No titles match." echoing the query. |
| `SearchPage.test.tsx` | The heading in every state, a blank query in any library state, loading, both failures, the count's wording, the results' order and links, markup in the query shown as text, and no match. |
| `SearchPage.stories.tsx` | Results, no results, and no query. |
| `SearchPage.stories.test.tsx` | The story names, each story's state, `data:` frames and no web storage. |
| `TitleGrid.tsx` | `TitleGrid({ label, items })`: cards in wrapping rows, a list named by `label`, every card its own tab stop. |
| `TitleGrid.css` | The grid's columns, matching the grid skeleton, and a growing card raised above its neighbours. |
| `LibraryGate.tsx` | `LibraryGate({ children })`: the grid pages' loading state (a status and the grid skeleton) and failures (not paired, or Try again), and the children once the listings are ready. |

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
- **The query is shown back as isolated text.** The count and the no-match notice render it
  through `IsolatedText`, so markup is shown literally and a right-to-left query cannot reorder
  the quotes around it.
- **Genre options are plain text.** An option holds only the genre's name, so there is no
  neighbouring number for a right-to-left name to reorder; the season picker, which has one,
  isolates its titles instead (`../detail/`).
- **A genre the library no longer has means all genres.** The picker's value is derived from the
  current options, so a stale or unknown key never shows an empty grid.

## Not covered here

The listings and the pure functions: [`../library/`](../library/). The cards:
[`../ui/`](../ui/). The search box: [`../shell/`](../shell/). The routes:
[`../route.ts`](../route.ts).
