# 0030. Run no dependency install scripts

## Status

Accepted, 2026-11-14, for
[#19](https://github.com/juthoff/Media-Player-archive/issues/19). Extends
[0008](0008-npm-workspaces.md), which still stands and is why the setting lives
in the root `.npmrc`.
Corrected 2026-12-08 for
[#1552](https://github.com/juthoff/Media-Player-archive/issues/1552): the decision
stands, but the inventory test does not catch every installer — see
**Corrections** at the end.

## Context

By default `npm ci` runs the `preinstall`, `install` and `postinstall` scripts
of every package in the tree, transitive ones included. Arbitrary code running
at install time is how most npm supply-chain compromises reach a machine. It
runs on a developer's laptop and in CI with whatever that environment can
reach, before any test or review sees the package.

When the monorepo was scaffolded (#1) this was left alone, because esbuild, a
Vite dependency, used to download its platform binary from a `postinstall`
script. Turning scripts off seemed to need an allowlist for it.

Today `package-lock.json` marks two packages with `hasInstallScript`. Neither
needs a script to work:

- **`esbuild`**: its `postinstall` (`node install.js`) only checks the binary
  and swaps the JavaScript launcher in `bin/` for the native executable to save
  a process hop. The binary itself arrives as an optional dependency,
  `@esbuild/<platform>`, which npm installs without running anything, and
  esbuild's JavaScript API finds it there at runtime. (The script also falls
  back to downloading that package when optional dependencies were omitted;
  an install that omits them would now fail at first use instead.) Vite,
  Vitest and Storybook all call esbuild through that API, so nothing loses the
  binary.
- **`fsevents`**: macOS only, an optional dependency of the file watcher. The
  published package already contains the compiled `fsevents.node`, and the
  installed 2.3.3 manifest declares no `preinstall`, `install` or `postinstall`
  script and ships no `binding.gyp`, so there is nothing for `ignore-scripts`
  to skip.

None of this repository's own workspaces defines a `pre*`, `post*` or `prepare`
script that the setting would also suppress. A script invoked explicitly with
`npm run <name>` still runs under `ignore-scripts`.

## Decision

The root `.npmrc` sets `ignore-scripts=true`. The allowlist is empty: no
dependency's install script runs on any install, local or CI.

A package that really needs its script is handled case by case, never by
turning the setting off. Run `npm rebuild <package> --ignore-scripts=false`
(with `--foreground-scripts` to see what it does) as a documented build step,
and name the package in this record. The override is needed because
`ignore-scripts` exempts only commands that exist to run one named script
(`npm run`, `npm test`, `npm start` and the like), and even those without
their `pre`/`post` hooks; `npm rebuild` is not among them.

`server/npm_install_scripts_test.go` enforces the inventory. Every package that
`package-lock.json` marks with `hasInstallScript` must be named in this record
in backticks, so a dependency update that brings in a new installer fails
`make test` until someone has decided why skipping it is safe, or that it needs
a `npm rebuild` step.

## Alternatives considered and rejected

- **Keep running scripts and record why.** The reason to keep them has gone:
  the one installer that once mattered no longer needs its script. That would
  keep the risk while buying nothing.
- **Pass `--ignore-scripts` only in CI.** CI would be protected and every
  developer's laptop would not, and that is the machine holding the SSH keys
  and the Home Assistant credentials. It would also make CI install
  differently from the local build it is meant to mirror.
- **A per-package allowlist tool** (for example `@lavamoat/allow-scripts`). It
  is a new dependency and its own config file, built to manage an allowlist
  that is empty here. Worth revisiting if the list ever has more than one
  entry.

## Consequences

- `npm ci` and `npm install` execute no third-party code at install time. A
  compromised package still runs when it is imported by a build or a test, so
  this narrows the exposure; it does not remove it.
- `.npmrc` only applies when npm runs from the repository root (see 0008). An
  install started inside `web/` would run scripts again, one more reason
  nothing here documents a command run from inside a workspace.
- esbuild runs through its JavaScript launcher instead of the swapped-in
  native one, a few milliseconds per CLI call. Nothing here calls the esbuild
  CLI directly.
- Adding or updating a dependency can turn `make test` red on the inventory
  test. That is the point: the fix is a sentence here, or a `npm rebuild`
  step, not deleting the check.

## Corrections

Corrected 2026-12-08 for
[#1552](https://github.com/juthoff/Media-Player-archive/issues/1552). The decision above
stands: no dependency's install script runs, and the allowlist is still empty.
One statement of fact in it does not.

- **"A dependency update that brings in a new installer fails `make test`."**
  Only an installer that is a lifecycle script does. `unrs-resolver`, which
  eslint-plugin-import-x loads for the `no-cycle` rule, has none, so the
  lockfile marks no `hasInstallScript` for it. But when it loads and finds no
  native binding for the platform among its optional
  `@unrs/resolver-binding-*` dependencies, it calls `napi-postinstall` to
  fetch one from the registry, outside the lockfile, and loads it into the
  process. An install with optional dependencies omitted, or a `node_modules`
  copied across platforms, would hit that. The root `eslint.config.mjs` sets
  `SKIP_UNRS_RESOLVER_FALLBACK=1` before it loads the plugin, so a missing
  binding fails the lint instead, and `web/src/lint.test.ts` (scenario 14)
  checks that it does. A package that installs at run time like this is a
  review finding: the inventory test reads only the lockfile's flag.
