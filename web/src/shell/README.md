# The app shell

What frames every library page: the fixed top bar with the app's name, the primary links and the
search field ([ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)),
and the scroll signal that turns it from transparent to solid. `../App.tsx` picks the page; this
directory draws what sits around it.

## What's in here

| Path | |
|---|---|
| `TopBar.tsx` | `TopBar({ current, query, solid, onQueryChange })`: a `<header>` with the name as a text link home, a `<nav>` named "Primary" holding Home, Series and Movies, and a Search toggle that opens a field and reports what was typed 300 ms after the last keystroke. |
| `TopBar.css` | The bar's look: fixed, transparent over a scrim at the top, solid with a shadow once scrolled; the current link bold and bright, the others muted. |
| `TopBar.test.tsx` | The landmarks, the links and their order, `aria-current` per page, the solid class, opening and focusing the field, the query on the search page, the debounce, Escape closing an empty field, and no report after unmount. |
| `TopBar.stories.tsx` | Transparent, Scrolled and SearchOpen. |
| `TopBar.stories.test.tsx` | Renders every story and checks its landmark, class and field. |
| `useScrolled.ts` | `useScrolled()`: whether `window.scrollY` is above zero, re-rendering only when that flips. |
| `useScrolled.test.ts` | False at the top, true after a scroll, true when mounted scrolled, and the listener removed on unmount. |

## How it works

```
App ── route (route.ts) ──► page route? ──► <TopBar current solid query/> + <main> page </main>
                              │                   │ typing ──300 ms──► onQueryChange(q)
                              │                   ▼
                              │             App.showSearch(q) ──► #/search?q=… (replace while on search)
                              └── play ──► <main> player </main>   (no bar)
useScrolled() ──► solid = scrolled || page ≠ home
```

The bar is presentational: `App` says which page is current, what was searched for and whether
the bar is solid, and turns a reported query into a hash. While the viewer types, the field shows
their text; a new `query` from navigation replaces it.

## Design

- **Links are hashes built by `routeHash`**, never assembled by hand, so the bar and the router
  cannot disagree about a page's address.
- **Debounced, not per keystroke.** Each pause in typing produces one hash change, and while on
  the search page that change replaces the history entry, so Back leaves search in one step
  instead of replaying every word.
- **Transparent only at the top of home**, where the hero runs up under the bar. Every other page
  starts below it (`--topbar-height`), so the bar is solid there from the start.
- **No logo art.** The name is text in the accent colour; ADR 0036 rules out borrowed branding.
- **Hidden on the player**, which owns the whole viewport and its own back arrow.

## Not covered here

The routes themselves: `../route.ts`. The pages under the bar: their own directories. The tokens
the stylesheet reads: [`../ui/README.md`](../ui/README.md).
