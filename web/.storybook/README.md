# The component workshop

Storybook's configuration for `web/`. The workshop shows each component in each of its states, from
fixture data, before the component is wired to the API, so a visual change can be checked by eye in
isolation. It is a development tool only; nothing in it ships.

## What's in here

| Path | |
|---|---|
| `main.ts` | Framework `@storybook/react-vite`, the story glob `../src/**/*.stories.tsx`, the a11y and Vitest addons, telemetry off. |
| `preview.ts` | Imports the app's theme (`../src/ui/theme.css`), so every story renders on the dark page. Workshop-wide parameters: the a11y check, failing a story on any violation (`test: "error"`). No decorators. |

The stories themselves live beside their components in `src/`, as `*.stories.tsx`.

## How it works

```
src/**/*.stories.tsx ──► main.ts ──@storybook/react-vite──► web/vite.config.ts ──► 127.0.0.1:6006
                                                                                └─► web/storybook-static
```

```sh
npm -w web run storybook         # dev server, localhost only, no browser opened
make storybook-web               # the same, from make
npm -w web run build-storybook   # static build into web/storybook-static (gitignored)
```

The Vite builder loads `web/vite.config.ts` itself, so the workshop compiles through the app's own
Vite 8 and React plugin; nothing here repeats that config. Each stories file also has a
`*.stories.test.tsx` that renders every story under Vitest through `composeStories`, which is how
`make test` notices a story that stopped rendering.

### Stories as browser tests

`make test-stories` runs every story as a test in headless Chromium (#647), through
`@storybook/addon-vitest` and `../vitest.storybook.config.ts`. Each story is rendered, its play
function run, and the a11y addon fails it on any axe violation. The plugin applies `preview.ts`
itself, so the browser run sees the same parameters as the workshop. CI's `stories` job runs it on
every push.

It needs Playwright's Chromium, once per machine and again after a `playwright` bump:

```sh
npm -w web exec -- playwright install chromium   # into Playwright's own cache, outside the repo
make test-stories                                # or: npm -w web run test:stories
```

A story that legitimately breaks an a11y rule opts out with
`parameters: { a11y: { test: "off" } }` and a comment saying why.

## Design

- **Storybook, chosen in #645** over Ladle (stale, and bundles its own older Vite) and React Cosmos
  (smaller ecosystem, no story-as-test path). Installed by hand at exact versions, not with
  `storybook init`, which rewrites files and adds example stories.
- **Fixture data only.** A stream URL is a credential that is never logged or persisted
  (`../../.claude/rules/web.md`), and a story is committed and shown to whoever opens the workshop.
  Stories pass a fixture path that is not `/stream/`-shaped.
- **Bound to `127.0.0.1`.** The workshop serves the source tree; the LAN has no business reaching it.
- **Telemetry off.** A self-hosted, LAN-only project sends nothing off the machine.
- **No decorators in `preview.ts`.** `composeStories` in the jsdom tests does not load this file,
  so a decorator would make the workshop and those tests render different trees. The browser run
  does load it.
- **The theme is a stylesheet import, not a decorator** (#1301). It changes how a story looks,
  never which elements it renders, so the rule above still holds, and the browser run's axe check
  judges colour contrast against the theme the app ships rather than the browser's white default.
- **Browser tests out of `make test`.** A separate config, not a project in `vite.config.ts`: the
  root `vitest.config.mts` loads that file for every root-level run (editors, pre-stop checks), which
  would then all need Chromium. The gate keeps working on a machine with no browser installed, and
  CI gates on a11y in its own job.
- **Playwright's bundled Chromium**, unlike the playback check's Google Chrome
  ([`../e2e/README.md`](../e2e/README.md)): stories play no media, so its missing H.264 decoder
  does not matter, and the version follows the pinned `playwright` package.
- **Never embedded.** `storybook-static/` is gitignored and is not copied into
  `server/internal/webui/dist`; `make build` does not build it.

## Not covered here

The app's build and embed into the server binary: [`../README.md`](../README.md). The CI job:
[`../../.github/workflows/README.md`](../../.github/workflows/README.md).
