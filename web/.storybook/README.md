# The component workshop

Storybook's configuration for `web/`. The workshop shows each component in each of its states, from
fixture data, before the component is wired to the API, so a visual change can be checked by eye in
isolation. It is a development tool only; nothing in it ships.

## What's in here

| Path | |
|---|---|
| `main.ts` | Framework `@storybook/react-vite`, the story glob `../src/**/*.stories.tsx`, the a11y addon, telemetry off. |
| `preview.ts` | Workshop-wide parameters: the a11y check, reporting without failing. No decorators. |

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

## Design

- **Storybook, chosen in #645** over Ladle (stale, and bundles its own older Vite) and React Cosmos
  (smaller ecosystem, no story-as-test path). Installed by hand at exact versions, not with
  `storybook init`, which rewrites files and adds example stories.
- **Fixture data only.** A stream URL is a credential that is never logged or persisted
  (`../../.claude/rules/web.md`), and a story is committed and shown to whoever opens the workshop.
  Stories pass a fixture path that is not `/stream/`-shaped.
- **Bound to `127.0.0.1`.** The workshop serves the source tree; the LAN has no business reaching it.
- **Telemetry off.** A self-hosted, LAN-only project sends nothing off the machine.
- **No decorators in `preview.ts`.** `composeStories` in the tests does not load this file, so a
  decorator would make the workshop and the tests render different trees. Adding one means adding a
  Vitest setup file that calls `setProjectAnnotations` with it.
- **Never embedded.** `storybook-static/` is gitignored and is not copied into
  `server/internal/webui/dist`; `make build` does not build it.

## Not covered here

The app's build and embed into the server binary: [`../README.md`](../README.md). Running stories as
browser-mode tests (`@storybook/addon-vitest`) is not set up; it needs Playwright browsers on the host
and in CI.
