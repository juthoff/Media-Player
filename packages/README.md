# Shared npm packages

npm workspaces that are not the application itself — TypeScript that `web/` consumes but does not
own. One package today.

## What's in here

| Package | |
|---|---|
| [`api-client/`](api-client/README.md) | `@media-player/api-client`. The TypeScript view of `contracts/openapi.yaml`: types only, no client object. Partly generated. |

## How it works

`packages/*` is a workspace glob in the root `package.json`, alongside `web`. A new directory here
becomes a workspace on the next `npm ci` — nothing needs registering.

Everything runs from the repository root, never from inside a package:

```sh
npm ci                                            # installs all workspaces
npm run typecheck --workspaces --if-present       # what `make typecheck-web` calls
npm run lint --workspaces --if-present            # what `make lint-web` calls
npm run typecheck --workspace=@media-player/api-client   # one of them
```

The fan-out commands here go with `--workspaces --if-present`, which is why a workspace that
defines no `test` script is skipped rather than failing. `.npmrc` sets `engine-strict=true` and
deliberately does **not** set `workspaces=true` or `include-workspace-root=true`: the root scripts
already fan out, and including the root would recurse.

## Adding a package

Match what `api-client/` already does, because each of these is load-bearing rather than stylistic:

| | |
|---|---|
| `"name": "@media-player/<name>"` | The scope is how `web/` imports it. |
| `"private": true` | Nothing here is published. |
| `"type": "module"` | ESM throughout; the PWA is bundled by Vite. |
| `"exports": { ".": "./src/index.ts" }` | Consumers import **TypeScript source** and their own bundler transpiles it. |
| No build step, `noEmit: true` | Follows from the line above. A package that needs to emit needs an entry point and a build target first. |
| Exact dependency versions | No `^`. An upgrade should be a reviewable diff, not something that happens on a Tuesday. |
| A `README.md` | Purpose, mechanics, design — see [`../docs/README.md`](../docs/README.md). |

## Design

**Why the generated client is its own package rather than a folder inside `web/`.** Three reasons,
in increasing order of how much they would hurt later:

- The generated tree needs to be isolated from application code so that `.gitattributes`,
  `.gitignore` and `.claude/hooks/allow-tracked-source-edits.sh` can name it precisely. A generated
  directory buried inside `web/src` would have to be excluded from every rule that covers the PWA.
- It is not the PWA's property. A second client — a diagnostic script, a native shell, anything —
  consumes the same types, and would otherwise import them out of another application's source tree.
- It keeps the boundary honest. `web/` reaching the server only through
  `@media-player/api-client` is a rule you can see in a `package.json` dependency list, not one you
  have to enforce by review.

## Not covered here

What is generated inside `api-client/` versus hand-written, how to regenerate it, and the
`BinaryBody`-typed-as-`string` wart are in [`api-client/README.md`](api-client/README.md). The
contract they come from is in [`../contracts/README.md`](../contracts/README.md).
