# The web client's source

The React components Vite bundles into `web/dist`. `index.html` loads `main.tsx`, which mounts
`App`; everything the browser runs starts here.

## What's in here

| Path | |
|---|---|
| `main.tsx` | Entry point. Imports the theme (`ui/theme.css`), then mounts `App` into `#root` inside `StrictMode`. |
| `vite-env.d.ts` | Vite's client types, so a `.css` or `?raw` import type-checks. |
| `App.tsx` | The application shell: the admin screens on `#/admin/pairing` and `#/admin/scan` (#11) and the approval page on `#/approve` (#5), each outside the device-token gate, else the pairing screen while no device token is stored and the server does not accept the Home Assistant identity (#1583), else the screen the route names — the full-viewport player, or a library page under the top bar, with a title's detail drawn over the last page shown, which is `inert` meanwhile. Leaving the player goes back to the detail it was opened from, and the history entry's `state` keeps where the player was opened from and which page a detail was drawn over, so both ways back survive a reload (#31). Builds the API client, whose `onUnauthorized` (the server's own 401) forgets the token and shows the pairing screen at once, without a reload (#1330). Served under a path prefix it asks the server once whether the identity is accepted, and where it is, opens the routes without pairing and keeps no token; when the server could not be asked and no token is held, it offers a retry in place of pairing (#1588). Decides once whether to suggest the Home Screen and shows the dismissible banner below the top bar (#1298). |
| `App.css` | The page frames: library pages start below the fixed bar (home runs under it), the player is black and full-viewport. |
| `App.test.tsx` | The pairing screen without a token, a pairing that leads to playback, the admin screen paired or not and an issue through it, the approval page paired or not, an approval under Ingress with no `Authorization`, and its top-bar link only under the identity, the rescan screen paired or not, a rescan whose return to the library loads the new titles without a reload, and a refused admin token keeping the device token, home loading the three listings, a title's detail over the page with the page inert and Close leaving it by Back or by replacing the hash, the player's Back without a history loop, also after a reload on the player, full screen ended as the route leaves the player or a 401 puts the pairing screen over it, and kept from one episode to the next (#57), the Up next hand-over by Play now and by the countdown playing the next episode on the same, already started `<video>` under an autoplay policy that refuses a fresh one, the finished episode still recorded and the next resumed, and a fresh element once the player is left and opened again (#108), each library page under the bar, the Movies grid and the search results drawn from the listings, the bar hidden on the player, the page kept beneath a title, search navigation, playing with the stored token, the server's own 401 bringing the pairing screen back without a reload, and a proxy's 401 keeping the token and showing the ordinary failure, the Home Assistant identity under an Ingress prefix (the probe answered 200 opening the routes with no token kept and a left-over one removed, the server's refusal leading to pairing, a failure to ask offering a retry that asks once more, either leaving a stored token alone, the wait while it is pending, a later 401 bringing pairing back, no banner), and the Home Screen banner: where it shows, standalone or not, dismissed and remembered, and shown again when storage refuses the dismissal. |
| `App.stories.tsx` | The shell's workshop story. |
| `App.stories.test.tsx` | Renders every App story and checks the heading. |
| `route.ts` | `parseRoute(hash)`: the `Route` a hash names — home, series, movies, search, a title's detail, play (with `?start=resume` or `begin`), the two admin screens, approve — with home for anything else. `routeHash(route)` builds the hash back. `replaceRoute(href)` shows a hash by replacing the current history entry, never pushing one: the one way `App` and the player move on without leaving a way back (#32). These three functions are the module's whole behaviour; its patterns, one per route, the reader of the type and id that the title and play patterns share, and the admin hash are private to it. `PlaybackItem`, the movie or episode a play route carries, is defined here, so `library/` and `player/` both read it from the root and this file imports from neither. |
| `route.test.ts` | Every route shape and its malformed variants, all through `parseRoute`, the hashes `routeHash` builds, and the round trip. |
| `touchDevice.ts` | `isTouchDevice()`: whether this is a phone or tablet, by a coarse primary pointer, an iOS platform name, an iPad's touch points behind a Mac's platform, or touch points on an ARM Linux (Android) platform; never the user agent, and a touch-screen laptop stays a desktop. Where playback starts in full screen (#30, #57); read by `openInFullscreen` and the player. |
| `touchDevice.test.ts` | Each sign with and without `matchMedia`, its boundary, and the Mac, the touch-screen laptops and the bare user agent that do not count. |
| `fullscreen.ts` | The document's full screen, in one place (#76): `canRequestDocumentFullscreen()`, `requestDocumentFullscreen()` and `exitDocumentFullscreen()`, which pass by a browser without the function, tolerate one that returns no promise and ignore a refusal, and the two tests `isDocumentFullscreen()` (the document element is the full-screen element: the player's full screen) and `isAnythingFullscreen()` (any element is). Asking and leaving do not test first; the caller does. The only file that names `requestFullscreen`, `exitFullscreen` or `fullscreenElement`; called by `openInFullscreen`, `App` and `player/useFullscreen`. Imports nothing from the app. |
| `fullscreen.test.ts` | Each function with the API present and missing; a request and an exit that return no promise, are refused, or have nothing to check first; both tests with nothing, the document element and another element in full screen, and in a browser without `fullscreenElement`. |
| `openInFullscreen.ts` | `openInFullscreen(event)`: the `onClick` of every link that can open the player — a card's frame and play button, the billboard's and the detail's Play, Resume and Start over, an episode row. On a phone or tablet it asks for the document element's full screen inside that tap (#57), since a title that plays by itself has no press of its own to ask from; only for a play route, a plain click, a browser with element full screen, and nothing in full screen yet. Asks through `fullscreen.ts`. Never prevents the navigation; a refusal is ignored. |
| `openInFullscreen.test.ts` | A request for each form of play route; none for another route, a modified click, a desktop, a document already in full screen or a browser without element full screen; the default never prevented; a refused request swallowed. |
| `storage.ts` | `readItem`, `writeItem` and `removeItem`: the only code that touches `localStorage`. A storage that refuses access reads as nothing stored, and a refused write or removal answers false instead of throwing. The device token, the audio and subtitle preferences and the Home Screen banner's dismissal each keep their own key and go through these. |
| `storage.test.ts` | A value read back, nothing and an empty string read as null, keys kept apart, and a refused read, write and removal each survived and reported. |
| `stylesheets.test.ts` | Every component stylesheet loads nothing from elsewhere, writes no hex colour and declares no token of its own. |
| `admin/` | The operator's screens, behind the admin token: issuing pairing codes and rescanning the library (#11). See [`admin/README.md`](admin/README.md). |
| `approve/` | The page where a Home Assistant user approves a waiting device by its code (#5). See [`approve/README.md`](approve/README.md). |
| `api/` | The typed API client and the device token. See [`api/README.md`](api/README.md). |
| `browse/` | The Movies, Series and Search pages: grids of cards, a genre picker, and search over the loaded listings. See [`browse/README.md`](browse/README.md). |
| `detail/` | A title's detail, drawn as a modal over the page: backdrop, Play or Resume, season picker and episode list. See [`detail/README.md`](detail/README.md). |
| `home/` | The home page: the billboard and the rows of cards. See [`home/README.md`](home/README.md). |
| `library/` | The library's listings, loaded once and shared by the library pages, and the pure functions that turn them into rows, cards and a featured title. See [`library/README.md`](library/README.md). |
| `player/` | The full-viewport player: its playback state, the `<video>`, the client's own overlay and keyboard shortcuts, and the Audio & subtitles panel. See [`player/README.md`](player/README.md). |
| `pairing/` | The device-pairing screen. See [`pairing/README.md`](pairing/README.md). |
| `shell/` | The fixed top bar, its scroll signal, and the Add to Home Screen banner below it. See [`shell/README.md`](shell/README.md). |
| `testing/` | Test support, never imported by the app, which the lint enforces (#1551): promises settled by hand, readers of the rendered document, stand-ins for the server's answers, and a library's listings with the clients that answer them, shared by the tests of every directory here. See [`testing/README.md`](testing/README.md). |
| `ui/` | The dark theme's tokens (`theme.css`) and shared primitives: `IsolatedText`, which every untrusted server string is rendered through, and the client's own icons. See [`ui/README.md`](ui/README.md). |

## How it works

```
index.html ──► main.tsx ──createRoot──► <App/> ──#/play/{type}/{id}──► player/<PlayerPage/> ──► <Player/>
                                           ├── #/admin/pairing ──► admin/<AdminPairingPage/>
                                           ├── #/admin/scan ──► admin/<AdminScanPage/>
                                           ├── #/approve ──► approve/<ApprovePage/>
                                           ├── no device token, under a prefix ──► probeIdentity()
                                           │       ├── accepted ──► the routes, no token
                                           │       ├── refused ──► pairing/<PairingPage/>
                                           │       └── unreachable, or no answer ──► ui/<UnreachableCard/> ── Try again ──► probeIdentity()
                                           ├── no device token, at the root ──► pairing/<PairingPage/>
                                           ├── #/, #/series, #/movies, #/search?q= ──► library/<LibraryProvider/>
                                           │       └── shell/<TopBar/> + shell/<HomeScreenBanner/> (Safari tab, not dismissed)
                                           │           + the page (#/ is home/<HomePage/>,
                                           │           #/movies and #/series browse/<BrowsePage/>, #/search browse/<SearchPage/>)
                                           ├── #/title/{movie|series}/{id} ──► detail/<TitleDetail/> over the last page
                                           └── api/createApiClient(fetch, readDeviceToken, onUnauthorized)
                                                   └── server's own 401 ──► clearDeviceToken + access = unpaired ──► pairing/<PairingPage/>
```

`App` keeps one `access` state: `token` (a device token is stored), `identity` (the server
authorises this browser by the Home Assistant identity its proxy adds, ADR 0038), `unpaired` (the
pairing screen), `checking` (no token, and the server has not answered yet; the auth page shows
"Loading…") and `unreachable` (no token, and the server could not be asked; the auth page offers
to try again). Only a page served under a path prefix has a proxy in front that could name a user,
so only there does `App` ask, once at mount, with the client's token-less `probeIdentity`
(#1583). `accepted` means `identity`: a token an earlier version stored is removed, requests carry
no `Authorization`, and nothing writes a token because the pairing screen never mounts. The other
answers leave a stored token working as it did. A browser without one goes to pairing when the
server itself `refused` (which is also what a proxy the server does not trust gets), and to the
retry when the probe came back `unreachable` or failed outright: a proxy's 401, a 5xx, a page that
is not the server's, a network error (#1588). Pairing there would store a token on Home Assistant's
origin over a passing hiccup. Try again asks once more. At the root, the LAN port, nothing is
asked.

The pairing gate is also the revocation path (#1330): when the server refuses the device token
mid-session, or stops accepting the identity, `App` forgets the token and leaves whatever page or
player was showing for the pairing screen, in the same render tree, with no reload. A 401 from a proxy in front of the server (Home
Assistant Ingress, #1331) carries no `unauthorized` code, so it neither unpairs nor reads as "not
paired": the page or the player shows its ordinary could-not-load failure and the token is kept.

Safari may clear the stored token after a week without a visit unless the page runs from the Home
Screen (ADR 0026, #1298). `App` decides once, at mount, whether this browser should be told so
(`pairing/standalone.ts`; the `suggestHomeScreen` prop overrides it for tests and stories), and
passes the answer to the pairing screen and, on the library pages, shows
`shell/<HomeScreenBanner/>` below the top bar until the viewer dismisses it
(`shell/homeScreenHintDismissal.ts`). The player and the admin screen have no top bar, so no banner.
The admin screen's 401 judges the typed admin token, never the device's, so it unpairs nothing.

Routing is a hash parsed by `route.ts`; `App` re-renders on `hashchange`. It is deliberately not a
router library: the library pages' routes — home, series, movies, search and a title's detail
([ADR 0036](../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)) — are a
few more shapes in the same parser, and the server still needs no fallback for unknown paths
(ADR 0031).

Each component that needs styling imports its own stylesheet beside it (`TopBar.css`), written
only in the theme's tokens; Vite bundles every sheet into the one `assets/` stylesheet served from
`'self'` (see [`ui/README.md`](ui/README.md)).

Tests sit beside the code they cover as `*.test.tsx` and run under jsdom with `npm -w web run
test`. Vitest globals are off, so each test file imports `describe`/`it`/`expect` and calls
`cleanup()` itself. jsdom does not play media, so player tests assert on the markup a `<video>` is
given, never on playback. A helper more than one test file needs is defined once, in `testing/`,
and imported from there.

Stories sit beside their component as `*.stories.tsx` and show it in each of its states in the
Storybook workshop ([`../.storybook/README.md`](../.storybook/README.md)). Each stories file has a
`*.stories.test.tsx` that renders every story through `composeStories`, so a story that stops
rendering fails `make test` instead of only looking wrong by eye.

## Design

- **One directory per feature, not per kind.** `player/` holds the component, its tests and later
  its menus, rather than a `components/` and a `hooks/` split that scatters one feature across the
  tree.
- **Only `api/` talks to the server**, typed by `@media-player/api-client`'s generated types and
  nothing hand-written ([`../README.md`](../README.md)).
- **`StrictMode` stays on.** It double-runs effects in development, which is how a Blob URL or a
  listener that never gets cleaned up shows itself before it leaks in Safari.

## Not covered here

The build, the embed into the server binary and the client's design constraints:
[`../README.md`](../README.md).
