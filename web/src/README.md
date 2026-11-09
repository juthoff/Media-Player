# The web client's source

The React components Vite bundles into `web/dist`. `index.html` loads `main.tsx`, which mounts
`App`; everything the browser runs starts here.

## What's in here

| Path | |
|---|---|
| `main.tsx` | Entry point. Mounts `App` into `#root` inside `StrictMode`. |
| `App.tsx` | The application shell. Today a heading only; the library and player pages mount here. |
| `App.test.tsx` | Vitest + Testing Library: the shell renders its heading. |
| `player/` | The `<video>` playback component the subtitle and audio menus (#610) build on. |

## How it works

```
index.html ──► main.tsx ──createRoot──► <App/> ──► pages ──► player/<Player/>
```

Tests sit beside the code they cover as `*.test.tsx` and run under jsdom with `npm -w web run
test`. Vitest globals are off, so each test file imports `describe`/`it`/`expect` and calls
`cleanup()` itself. jsdom does not play media, so player tests assert on the markup a `<video>` is
given, never on playback.

## Design

- **One directory per feature, not per kind.** `player/` holds the component, its tests and later
  its menus, rather than a `components/` and a `hooks/` split that scatters one feature across the
  tree.
- **Nothing here talks to the server yet.** When it does, it goes through
  `@media-player/api-client`'s generated types and nowhere else ([`../README.md`](../README.md)).
- **`StrictMode` stays on.** It double-runs effects in development, which is how a Blob URL or a
  listener that never gets cleaned up shows itself before it leaks in Safari.

## Not covered here

The build, the embed into the server binary and the client's design constraints:
[`../README.md`](../README.md).
