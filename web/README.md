# The web client

A React + Vite PWA that browses the library and plays it back in the browser. It is the only client
that exists ([ADR 0004](../docs/decisions/0004-react-pwa-instead-of-native-ios.md)), and it ships
inside the server binary rather than being served separately.

**Status: the streaming client.** React 19, Vite and Vitest are wired up. A device pairs on the
pairing screen and keeps its token in `localStorage`
([ADR 0026](../docs/decisions/0026-keep-the-device-token-in-localstorage.md)), except in the Home
Assistant sidebar, where the server accepts the Home Assistant identity and the client neither
pairs nor keeps a token (#1583); the paired app
offers a home page of a billboard and rows, Movies and Series grids, search and a title detail, and
`#/play/{movie|episode}/{id}` plays a title from a signed stream URL it renews once it expires,
records progress and counts down to the next episode. The client is M5.

**Design: Netflix-inspired.** Layout, interaction and player controls follow Netflix's patterns —
dark theme, a hero billboard and horizontal rows of landscape cards on home, a detail view with a
season picker, and a full-viewport player with auto-hiding overlay controls, resume and a
next-episode countdown — without its name, logo, artwork or colours
([ADR 0036](../docs/decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)). A screen
that does not follow it yet is waiting on its issue, not exempt.

## What's in here

| Path | |
|---|---|
| `package.json` | `@media-player/web`. Scripts `dev`, `build`, `test`, `test:playback`, `test:stories`, `typecheck`, `lint`, `storybook`, `build-storybook`; every version pinned exactly. |
| `index.html` | Vite's entry document: the `#root` div, the module script that loads `src/main.tsx`, and a `color-scheme` meta so the first paint is already dark ([`src/ui/README.md`](src/ui/README.md)). |
| `vite.config.ts` | One file for both tools: the React plugin for `vite build`, the jsdom environment for Vitest. The root `vitest.config.mts` names `web` as a project, so a Vitest run started at the repository root loads this file too rather than testing without a DOM. |
| `tsconfig.json` | Type-check only (`noEmit`). The same strictness as `packages/api-client`, plus the DOM lib and JSX. |
| `vitest.e2e.config.ts` | The browser playback check's own Vitest config: Node, and only `e2e/**/*.e2e.ts`, so `test` never needs Docker or a browser. |
| `vitest.storybook.config.ts` | Every Storybook story as a test in headless Chromium with a11y failing (`make test-stories`, #647); kept apart so `test` never needs a browser. See [`.storybook/README.md`](.storybook/README.md). |
| `src/` | The components. See [`src/README.md`](src/README.md). |
| `e2e/` | The one test that watches a title play in real Chrome against the dev container (`make test-playback`). See [`e2e/README.md`](e2e/README.md). |
| `.storybook/` | The component workshop's config. See [`.storybook/README.md`](.storybook/README.md). |
| `storybook-static/` | Output of `build-storybook`. Untracked, and never embedded in the server. |

`lint` runs ESLint and then `prettier --check` over the workspace. Neither tool has a config here:
the root `eslint.config.mjs` and `.prettierrc.json` serve every workspace, and the script passes the
root `.prettierignore` explicitly because Prettier only looks for one in its working directory.
ESLint applies the JavaScript and typescript-eslint recommended sets, typescript-eslint's
type-checked rules (`no-floating-promises`, `no-misused-promises`, the `no-unsafe-*` family; #652)
through the TypeScript project service, which is why lint takes a few seconds, plus eslint-plugin-react-hooks'
v7 `recommended` set, the React Compiler rules (`use-memo`, `set-state-in-effect`, `refs`, …)
included, every one raised to an error (#651); style is Prettier's alone. No file is exempt from
any of them. On top of those, eslint-plugin-import-x's `no-cycle` fails an import cycle between
sources (#1552), so the route, player and library cycles #1495 broke cannot come back. An
`import type` or `export type` is not counted, since TypeScript erases it; neither is an import
whose every specifier is inline `type`, which `verbatimModuleSyntax` keeps as a bare import — a
known gap. The plugin resolves relative imports with its own
node resolver, told TypeScript's extensions. And `no-restricted-imports` keeps `src/testing/` and
`src/api/fakeClient.ts` out of the app (#1551), with tests, stories and fixtures exempt.
`src/lint.test.ts` proves each of these rules against the root config.
Markdown is not formatted. `npm run format` at the root rewrites everything `lint` would reject.

`typescript`, `eslint` and `prettier` are not dependencies here. It is pinned once at the workspace root, so `web/` and
`packages/api-client` compile with the one hoisted copy and an editor's "Use Workspace Version" has
only one version to find. `@media-player/api-client` is declared as `"*"` — npm's form for a
workspace dependency; it does not understand pnpm's `workspace:*`.

## How it works

```
web/src ──vite build──► web/dist ──copy──► server/internal/webui/dist ──go:embed──► bin/mediaserver
```

The copy is not incidental: `go:embed` cannot reach outside its own package directory, so the bundle
has to be moved next to the directive rather than pointed at across the tree. `make build-web` makes
the copy after the Vite build, replacing the previous one; `make clean` removes both and puts back
the tracked `.gitkeep` the directive needs to compile without a bundle.

The server serves `/` and the exact files in the bundle, unauthenticated and outside the contract
([ADR 0031](../docs/decisions/0031-serve-the-web-client-outside-the-contract.md)): `assets/` with an
immutable `Cache-Control` because Vite hashes those names, everything else with `no-cache`. There is
no server-side fallback to `index.html` for an unknown path, which is safe only because the client
routes on the URL fragment (`#/play/…`). Switching to path routing would need one.

```sh
npm -w web run dev         # Vite dev server: the assembled app, checked by eye
npm -w web run storybook   # the workshop on 127.0.0.1:6006: one component per state
make storybook-web         # the same, from make
npm -w web run build-storybook   # static workshop build into web/storybook-static
make build-web       # npm run build --workspaces --if-present, then copy web/dist for go:embed
make typecheck-web   # tsc across the workspaces
make lint-web        # npm run lint --workspaces --if-present
make test-web        # npm run test --workspaces --if-present
npm run format       # prettier --write web packages, from the root
```

To check a visual change, open its component's stories in the workshop first: each state can be seen
there before anything is wired to the API, which the dev server cannot show yet. Then check the
assembled page with `dev`. `build-storybook` is not part of `build-web` (that fans out to `build`
scripts only), and nothing copies `storybook-static/` next to the `go:embed` directive, so the
workshop never ships in the binary.

`.NOTPARALLEL:` in the Makefile is what guarantees `build-web` finishes before `build-server` starts.
Without it, a `-j` build would race and ship a binary embedding a stale UI.

The targets guard differently, and the difference matters. `build-web` and `test-web` guard on
`command -v npm`; `typecheck-web` guards on `[ -x node_modules/.bin/tsc ]` and `lint-web` on
`[ -x node_modules/.bin/eslint ]` instead, because the `typecheck` and `lint` scripts *do* exist, so
`--if-present` would run them and fail on a missing tool rather than skip. All four skip rather than
fail so that a contributor who has never run `npm ci` still
gets a green `make test`.

## Design

**It reaches the server only through `@media-player/api-client`.** No hand-written request or
response shapes, anywhere. When the contract changes, `make generate` rewrites those types and
`tsc` points at every call site that no longer compiles — that is the entire mechanism keeping the
client honest, and a hand-written shape opts out of it silently. See
[`../packages/api-client/README.md`](../packages/api-client/README.md), including the one wart:
binary response bodies are typed `string`, and must be read as a `Blob` if anything ever fetches
one.

**No Service Worker, despite "PWA".** Service Workers require HTTPS, the LAN runs plain HTTP
([ADR 0006](../docs/decisions/0006-lan-only-plain-http.md)), and offline caching is pointless for a
server you can only reach from home. Nor is there a web app manifest today: `index.html` links
none, and nothing in the build emits one. What the app has of a PWA is that it runs from the Home
Screen. Safari's Add to Home Screen works on any page, the pairing card and a banner in the paired
app suggest it ([`src/shell/README.md`](src/shell/README.md), #1298), and a page opened that way
keeps its stored device token
([ADR 0026](../docs/decisions/0026-keep-the-device-token-in-localstorage.md)).

**Playback is a plain `<video src>` pointed at a signed stream URL.** The server never transcodes
([ADR 0005](../docs/decisions/0005-direct-play-only.md)); the library is already H.264/HEVC + AAC in
MP4, so Safari plays it natively and issues its own range requests for seeking. The client hands
over a URL and gets out of the way — it never pulls media bytes through a typed call.

Two consequences accepted rather than worked around: iOS pauses web media when the screen locks, so
there is no background playback, and offline downloads are out of reach. Both matter for music, not
for watching a film.

**Every human-readable string from the API is derived from a filename.** There is no metadata
scraping. Treat titles as untrusted input and render them as text.

**Same-origin, always.** The bundle is embedded and served by the same binary, so responses carry no
CORS headers and none should be added.

**The page is not always served at `/`.** Behind Home Assistant Ingress it is served at
`/api/hassio_ingress/<token>/`, a prefix that changes per session and that the proxy strips before
the server sees a request
([ADR 0032](../docs/decisions/0032-resolve-client-urls-against-the-page-directory.md)). Vite
therefore builds with `base: "./"`, and the API client prefixes `documentBase(location.pathname)` to
every path it sends and every stream URL it returns. A URL built anywhere outside the client, or
written root-absolute (`/…`), works on the LAN port and breaks in the sidebar.

**Under Ingress the device token shares Home Assistant's origin — an accepted risk.** The token in
`localStorage` ([ADR 0026](../docs/decisions/0026-keep-the-device-token-in-localstorage.md)) is
then readable by any script Home Assistant's frontend runs, custom cards and other panels included,
and the add-on's Content-Security-Policy governs only its own document, so it cannot help (#1271).
It is accepted rather than worked around: that script is installed by a Home Assistant
administrator who already holds the add-on's admin token, a leaked device token reads and streams
the library and nothing more, and `revokeDevice` ends it. The LAN port is a separate origin with its
own storage. The reasoning is in the consequences of ADR 0026 and
[ADR 0032](../docs/decisions/0032-resolve-client-urls-against-the-page-directory.md).

## Not covered here

The API surface is documented in the contract itself —
[`../contracts/README.md`](../contracts/README.md). The embedding step lives on the Go side, in
[`../server/internal/README.md`](../server/internal/README.md).
