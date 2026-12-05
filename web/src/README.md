# The web client's source

The React components Vite bundles into `web/dist`. `index.html` loads `main.tsx`, which mounts
`App`; everything the browser runs starts here.

## What's in here

| Path | |
|---|---|
| `main.tsx` | Entry point. Imports the theme (`ui/theme.css`), then mounts `App` into `#root` inside `StrictMode`. |
| `vite-env.d.ts` | Vite's client types, so a `.css` or `?raw` import type-checks. |
| `App.tsx` | The application shell: the heading, then the admin screen when the hash is `#/admin/pairing`, else the pairing screen while no device token is stored, else the player page when the hash is `#/play/{movie\|episode}/{id}`. Builds the API client. |
| `App.test.tsx` | The heading, the pairing screen without a token, a pairing that leads to playback, the admin screen paired or not and an issue through it, the shell alone without a play hash, playing with the stored token, and unpairing on a 401. |
| `App.stories.tsx` | The shell's workshop story. |
| `App.stories.test.tsx` | Renders every App story and checks the heading. |
| `route.ts` | `parsePlayRoute(hash)`: the item a `#/play/...` hash names, or null. `isAdminPairingRoute(hash)`: whether it is exactly `#/admin/pairing`. |
| `route.test.ts` | Valid movie and episode routes, every malformed shape, and the admin route matched exactly. |
| `admin/` | The operator's screen that issues pairing codes. See [`admin/README.md`](admin/README.md). |
| `api/` | The typed API client and the device token. See [`api/README.md`](api/README.md). |
| `player/` | The player page, its playback state and the `<video>` component the subtitle and audio menus (#610) build on. |
| `pairing/` | The device-pairing screen. See [`pairing/README.md`](pairing/README.md). |
| `ui/` | The dark theme's tokens (`theme.css`) and shared primitives: `IsolatedText`, which every untrusted server string is rendered through. See [`ui/README.md`](ui/README.md). |

## How it works

```
index.html ──► main.tsx ──createRoot──► <App/> ──#/play/{type}/{id}──► player/<PlayerPage/> ──► <Player/>
                                           ├── #/admin/pairing ──► admin/<AdminPairingPage/>
                                           ├── no device token ──► pairing/<PairingPage/>
                                           └── api/createApiClient(fetch, readDeviceToken)
```

Routing is a hash parsed by `route.ts`; `App` re-renders on `hashchange`. It is deliberately not a
router library, and stays one as it grows to the library pages' routes — home, series, movies,
search and a title's detail ([ADR 0036](../../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)).

Tests sit beside the code they cover as `*.test.tsx` and run under jsdom with `npm -w web run
test`. Vitest globals are off, so each test file imports `describe`/`it`/`expect` and calls
`cleanup()` itself. jsdom does not play media, so player tests assert on the markup a `<video>` is
given, never on playback.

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
