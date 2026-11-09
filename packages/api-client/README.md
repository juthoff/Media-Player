# `@media-player/api-client`

The TypeScript view of [`contracts/openapi.yaml`](../../contracts/openapi.yaml): request and
response types, path shapes and per-operation types for every endpoint the server exposes. The PWA
reaches the server only through these types, never through hand-written request or response shapes
([ADR 0007](../../docs/decisions/0007-openapi-as-the-shared-contract.md)).

There is no client *object* here — no configured fetch wrapper, no query hooks. The package is
types. What issues the request is the web workspace's own code, type-checked against these shapes.

## Generated and hand-written

Only `src/generated/` is generated. It is committed and reviewable, but it is overwritten in full
on every run and must never be hand-edited; `.claude/hooks/allow-tracked-source-edits.sh` declines
to auto-approve writes there, and `.gitattributes` marks it `linguist-generated`.

| Path | |
|---|---|
| `src/generated/schema.ts` | Written by `openapi-typescript`. Do not edit. |
| `src/index.ts` | Hand-written. The public surface. |
| `package.json`, `tsconfig.json` | Hand-written. Neither is derivable from the contract. |

That split is why the package is not generated wholesale into a single directory: everything
outside `src/generated/` carries decisions the contract has nothing to say about.

## Regenerating

From the repository root, never from here:

```sh
make generate
```

It rewrites both generated trees — this one and `server/internal/api/gen/` — from the same
contract, so the Go and TypeScript views cannot drift apart in a commit. Run it and commit its
output together with the contract change that produced it.

`npm ci` must have run first: `openapi-typescript` is a devDependency of this workspace rather than
something the script installs for you, and the pinned version lives in `package.json` so an
upgrade is a reviewable diff. `typescript` is the exception: the `typecheck` script's `tsc` comes
from the workspace root's `devDependencies`, pinned once there and hoisted, so this package and
`web/` cannot drift onto two compiler versions.

The workspace also defines `npm run generate`, which is what `make generate` delegates to. Use it
only to reproduce the TypeScript half in isolation — on its own it leaves the Go tree behind.

## Using it

```ts
import type { components, operations } from "@media-player/api-client";

type Movie = components["schemas"]["Movie"];
type ContinueWatching = operations["listContinueWatching"]["responses"][200]["content"]["application/json"];
```

`src/index.ts` re-exports the generated module wholesale rather than aliasing each schema to a
friendlier name. A hand-maintained alias list is a second copy of the contract, and it rots quietly
when the contract moves; reaching through `components` cannot.

## The one wart: binary bodies are typed `string`

`BinaryBody` — the response body of `streamMedia` (`video/mp4`, `video/x-m4v`) and `getImage`
(`image/jpeg`) — is `type: string, format: binary` in the contract, and `openapi-typescript` emits
it as `string`. Not `Blob`, not `ArrayBuffer`: the generator has no binary handling and falls back
to the base type. The Go side does not share the problem, because `tools/oapi-codegen.yaml` maps
the same format to `[]byte`.

This is harmless here, and deliberately left alone rather than patched. The PWA never pulls those
bytes through a typed call — it hands the signed stream URL to `<video src>` and the image URL to
`<img src>`, and the browser fetches them. The bodies the typed client does touch are all JSON.

It stops being harmless the moment something does `fetch` one of them. If that happens, read the
body as a `Blob` and treat the declared `string` as the generator artefact it is; do not let the
type talk you into `await response.text()`.

## Two things that would fail silently

`src/index.ts` re-exports with `export type *`, which drops anything carrying runtime value. Today
that is exactly right: `openapi-typescript` emits only `interface` and `type` declarations, so there
is nothing to drop. It stops being right if anyone adds `--enum` or `--enum-values` to the
`generate` script — the enums would simply not reach consumers, with no error anywhere. Switch to a
plain `export *` in the same breath as that flag.

Adding a hand-written *value* here — a fetch wrapper, a helper function — needs more than a new
file. `exports` points at `./src/index.ts` and there is no build, so consumers get TypeScript source
that only a bundler can load. A runtime export means introducing a build step and an emitted entry
point first.

## Checking it

```sh
npm run typecheck --workspace=@media-player/api-client
npm run lint --workspace=@media-player/api-client
```

Type-check only — the package never emits. See the comments in `tsconfig.json` for why. `lint` is
ESLint plus `prettier --check`, configured at the repository root (see `web/README.md`); both skip
`src/generated/`, which `make generate` owns. `make test` runs it via `make lint-web`, guarded on
`node_modules` the same way as `typecheck-web` below.

`make test` runs it too, via `make typecheck-web`. That target is guarded on `node_modules` rather
than on `npm`, so a contributor who has never run `npm ci` gets a skip and a green `make test` — the
package deliberately defines no `test` script, which is why `make test-web` alone would never reach
this.
