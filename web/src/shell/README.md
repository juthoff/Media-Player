# The app shell

What frames every library page: the fixed top bar with the app's name, the primary links and the
search field ([ADR 0036](../../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)),
the scroll signal that turns it from transparent to solid, and, in a Safari tab, the dismissible
Add to Home Screen banner below the bar (#1298). `../App.tsx` picks the page; this directory draws
what sits around it.

## What's in here

| Path | |
|---|---|
| `TopBar.tsx` | `TopBar({ current, query, solid, onQueryChange, approveLink })`: a `<header>` with the name as a text link home, a `<nav>` named "Primary" holding Home, Series and Movies, and Approve a device when `approveLink` is set (the app sets it where the Home Assistant identity let it in, #5), and a Search toggle that opens a field and reports what was typed 300 ms after the last keystroke. |
| `TopBar.css` | The bar's look: fixed, transparent over a scrim at the top, solid with a shadow once scrolled; the current link bold and bright, the others muted. |
| `TopBar.test.tsx` | The landmarks, the links and their order, `aria-current` per page, the solid class, opening and focusing the field, the query on the search page, the debounce, Escape closing an empty field, no report after unmount, and the Approve a device link only with `approveLink`. |
| `TopBar.stories.tsx` | Transparent, Scrolled and SearchOpen. |
| `TopBar.stories.test.tsx` | Renders every story and checks its landmark, class and field. |
| `useScrolled.ts` | `useScrolled()`: whether `window.scrollY` is above zero, re-rendering only when that flips. |
| `useScrolled.test.ts` | False at the top, true after a scroll, true when mounted scrolled, and the listener removed on unmount. |
| `HomeScreenBanner.tsx` | `HomeScreenBanner({ onDismiss })`: an `<aside>` named "Add to Home Screen" holding the pairing screen's `HOME_SCREEN_HINT` and a Dismiss button (#1298). Stateless; stores nothing. |
| `HomeScreenBanner.css` | Fixed just below the bar, across the gutters, over the page; the hint's accent edge on the solid surface colour, so it reads over artwork. |
| `HomeScreenBanner.test.tsx` | The named landmark and its exact text, Dismiss reported once, no live region, nothing stored. |
| `HomeScreenBanner.stories.tsx` | BelowTopBar: the banner under a solid bar. |
| `HomeScreenBanner.stories.test.tsx` | The story's name, the banner after the bar's header, nothing stored. |
| `homeScreenHintDismissal.ts` | `HOME_SCREEN_HINT_DISMISSED_KEY` (`media-player.home-screen-hint-dismissed`), `readHomeScreenHintDismissed()` and `writeHomeScreenHintDismissed()`, each surviving a storage that refuses. |
| `homeScreenHintDismissal.test.ts` | The pinned key, unset and other values reading as not dismissed, the write read back and nothing else stored, and refusing storage on read and write. |

## How it works

```
App ── route (route.ts) ──► page route? ──► <TopBar current solid query/> + <main> page </main>
                              │                   │ typing ──300 ms──► onQueryChange(q)
                              │                   ▼
                              │             App.showSearch(q) ──► #/search?q=… (replace while on search)
                              └── play ──► <main> player </main>   (no bar)
useScrolled() ──► solid = scrolled || page ≠ home
page route + suggest Home Screen + not dismissed ──► <HomeScreenBanner/> below the bar
                                                      │ Dismiss
                                                      ▼
                            writeHomeScreenHintDismissed() + hidden (refused write: hidden until reload)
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
- **The Home Screen banner goes where the bar goes** (#1298). Safari can clear a tab's stored
  device token after a week without a visit, unless the page runs from the Home Screen
  ([ADR 0026](../../../docs/decisions/0026-keep-the-device-token-in-localstorage.md)), so the
  paired app repeats the pairing card's hint, word for word (`HOME_SCREEN_HINT` from
  `../pairing/standalone.ts`). `App` decides once at mount whether to show it and draws it after
  the bar on every library page; the player and the admin screen have no bar and no banner.
- **Over the page, not in its flow.** Fixed at `--topbar-height`, under the bar and under a title's
  detail, so home's hero keeps its place under the transparent bar and no page's padding changes.
- **Dismissed once, per browser.** Dismiss stores `1` under `media-player.home-screen-hint-dismissed`
  and nothing else. A storage that refuses the read or the write is not an error: the banner hides
  for this page and comes back on the next load, the same tolerance `api/deviceToken.ts` shows.
  Clearing site data, which is what Safari's cleanup does, brings it back too, and by then the
  device has to pair again anyway.
- **Advice, not news.** A `complementary` landmark, never an `alert` or a `status`.

## Not covered here

The routes themselves: `../route.ts`. The pages under the bar: their own directories. The tokens
the stylesheet reads: [`../ui/README.md`](../ui/README.md).
