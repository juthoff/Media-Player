---
paths:
  - "web/**"
  - "packages/**"
---

# Web client and packages

- **npm workspaces only** — `npm`, never `pnpm` or `yarn`, run from the repository root with
  `--workspaces` or `-w web`. `web/` imports the API client by its workspace package name, not by a
  relative path across workspaces.
- **All server access goes through the generated client** in `packages/api-client/`. A hand-written
  `fetch` of `/api/v1/...` bypasses the contract and the types. If the API needs to change, that
  starts in `contracts/openapi.yaml` followed by `make generate` — and the issue is then no longer
  frontend-only.
- **Never hand-edit `packages/api-client/src/generated/`** — `make generate` overwrites it in full.
  The rest of that package (`package.json`, `tsconfig.json`, `src/index.ts`, `README.md`) is
  hand-maintained.
- **No Service Worker.** The deployment is LAN-only plain HTTP and Service Workers need HTTPS; a
  recorded decision, so adding one is a blocking review finding.
- **Direct play only.** No transcoding or codec fallback in the client. iOS pausing web media on
  screen lock is accepted, so no background-playback workarounds.
- **A stream URL is a short-lived signed credential.** It belongs in the `<video>` `src` and nowhere
  else: never log or persist one.
- **Playback is a `<video>` element in Safari**, React 18 + Vite PWA; tests run under Vitest with
  `npm -w web run test`, the build with `npm -w web run build`, lint and format check with
  `npm -w web run lint` (fix formatting with `npm run format`), and a visual change is checked by
  eye rather than by tests alone: a component in each of its states in the Storybook workshop
  (`npm -w web run storybook`), the assembled app in a dev serve (`npm -w web run dev`). Stories
  use fixture data, never a real signed stream URL.
- **Every declaration is documented**, exported and unexported alike (`.claude/agents/doc-author.md`),
  and every directory carries a `README.md` written in the same commit that creates it.
