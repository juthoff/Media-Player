# 0008. Use npm workspaces, never pnpm or yarn

## Status

Accepted, 2026-08-14. Taken when the monorepo was scaffolded and recorded only
in `.npmrc` and `docs/architecture.md`, never in the project README; written up
here on 2026-08-18 for [#24](https://github.com/juthoff/Media-Player-archive/issues/24).
Follows from [0004](0004-react-pwa-instead-of-native-ios.md) and
[0007](0007-openapi-as-the-shared-contract.md), which are why the repository
holds TypeScript workspaces at all.
Corrected 2026-12-07 for
[#1440](https://github.com/juthoff/Media-Player-archive/issues/1440): the decision
stands, but the Node version it names does not — see **Corrections** at the end.

## Context

The repository holds two JavaScript packages — the PWA in `web/` and the
client in `packages/api-client/`, generated from the contract on demand. Both
are workspaces of a single root `package.json`, they install from a single
committed `package-lock.json`, and every command that touches them runs from
the repository root.

That layout is not a preference; two build steps depend on its result.
`tools/generate.sh` and the `typecheck-web` recipe each locate their tool by
probing `node_modules/.bin/` at the root rather than assuming it is installed,
and what puts it there is hoisting: npm lifts `packages/api-client`'s
devDependency out of the workspace into the root bin. A package manager that
lays out `node_modules` differently leaves those probes finding nothing, and
`make generate` then reports a missing generator on a fully installed tree.

The usual argument for reaching past npm no longer applies: npm has had
workspaces since v7, and at two of them install speed costs nobody here
anything.

## Decision

npm is the only supported package manager. `web/` and `packages/*` are
workspaces of the root `package.json`, `package-lock.json` is the only lockfile
that may be committed, and every npm command runs from the repository root.
Node 22 or newer and npm 10 or newer are required, enforced by `engines` and
`engine-strict=true`.

## Alternatives considered and rejected

- **pnpm.** The content-addressed store and its strict, non-flat `node_modules`
  are the point of pnpm, and they are exactly what breaks here: neither probe
  finds its tool, so two build steps fail on a correctly installed tree. It
  would also write `pnpm-lock.yaml` beside a `package-lock.json` this
  repository commits on purpose.
- **Yarn, Berry or classic.** Berry's Plug'n'Play removes `node_modules`
  altogether, breaking the same probes and falsifying every instruction here
  that says to run `npm ci` from the root. Classic hoists compatibly, but still
  writes `yarn.lock` and buys nothing that npm workspaces do not already give.
- **No workspaces — install each package separately.** Each would carry its
  own dependency tree and lockfile, with `web` reaching the client over a
  relative path. That duplicates TypeScript across two trees and turns the
  single install `make generate` depends on into two that can drift apart.

## Consequences

- One `npm ci` from the root installs every workspace, and its hoisting is
  what lets the generator and the typecheck recipe probe for their tools
  instead of assuming them.
- A new directory under `packages/` becomes a workspace on the next `npm ci`.
  Nothing needs registering.
- `.npmrc` only takes effect when npm runs from the root: npm resolves project
  config against the nearest `package.json`, so an install started inside
  `web/` silently gets the defaults. That is why nothing here documents a
  command run from inside a workspace.
- The root scripts already fan out with `--workspaces --if-present`, so
  `.npmrc` must not set `workspaces=true` or `include-workspace-root=true` —
  including the root would make `npm run build` recurse into itself.
- Nothing enforces any of this. There is no hook, no test and no CI, and
  `.gitignore` names neither `pnpm-lock.yaml` nor `yarn.lock`, so a second
  lockfile would be committed without complaint. This is a convention, not a
  mechanism, and review is the only gate on it.

## Corrections

Corrected 2026-12-07 for
[#1440](https://github.com/juthoff/Media-Player-archive/issues/1440). The decision above
stands: npm workspaces are still the only supported layout, with one root
lockfile and every command run from the root. One statement of fact in it does
not.

- **"Node 22 or newer and npm 10 or newer are required, enforced by `engines`
  and `engine-strict=true`."** Node 22 reaches end of life on 2027-04-30, so the
  root `package.json` now declares `engines.node >=26`, the Active LTS line, and
  every workflow's `setup-node` installs 26. npm 10 or newer is still the npm
  requirement. `server/ci_workflow_test.go` (`TestNodeLineIsOneEverywhere`)
  keeps the workflows and `engines.node` on the same line.
