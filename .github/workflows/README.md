# GitHub Actions workflows

Continuous integration for the repository. GitHub runs `ci.yml` on every push and on every pull
request, and its result is the status check a pull request must pass before `guard-pr-merge.sh`
will let it merge. `audit.yml` runs on a weekly schedule and on demand instead, so it never gates a
merge. `publish-addon.yml` runs only when a version tag is pushed, and publishes the add-on image.

This README also covers its parent, `.github/`, and the one file that lives there,
[`dependabot.yml`](../dependabot.yml), which proposes the weekly bumps of the pinned actions and the
base images of the add-on and the development image (see "Pins are bumped by Dependabot" below). There is deliberately no `.github/README.md`:
GitHub renders a README in `.github/` on the repository's front page instead of the root
[`README.md`](../../README.md), so documenting the parent there would hide the project README.

## What's in here

| Path | |
|---|---|
| [`ci.yml`](ci.yml) | The `CI` workflow: a `test` job that prepares a runner and runs `make test`, then `make check-generated`, then `make test-root`, then `make check-webui-embedded`, and beside it a `race` job that runs `make test-race`, an `addon-image` job that runs `make addon-image`, an `image` job that runs `make image`, a `playback` job that runs `make test-playback` and a `stories` job that installs Playwright's Chromium and runs `make test-stories`. |
| [`audit.yml`](audit.yml) | The `Audit` workflow: one `audit` job that runs `make audit` (npm audit and the pinned govulncheck) every Monday and on manual dispatch. |
| [`publish-addon.yml`](publish-addon.yml) | The `Publish add-on` workflow, run when a `v*` tag is pushed: a read-only `build` job that runs `make addon-image` and uploads the saved image with its digest, then a `publish` job that verifies and loads it, logs in to ghcr.io and runs `make addon-tag-push`, which refuses a version already published; `build` first refuses a tag not on `main` (#776, #954, #1051, #955). |

## How it works

```
push / pull_request ─┬─► test:        checkout ─► setup-go (server/go.mod) ─► setup-node 26 ─► apt ffmpeg ─► npm ci ─► make test ─► make check-generated ─► make test-root ─► make check-webui-embedded
                     ├─► race:        checkout ─► setup-go (server/go.mod) ─► setup-node 26 ─► apt ffmpeg ─► npm ci ─► make test-race
                     ├─► addon-image: checkout ─► setup-go (server/go.mod) ─► setup-node 26 ─► npm ci ─► QEMU arm64 ─► make addon-image
                     ├─► image:       checkout ─► setup-go (server/go.mod) ─► setup-node 26 ─► npm ci ─► QEMU arm64 ─► buildx ─► make image
                     ├─► playback:    checkout ─► setup-go (server/go.mod) ─► setup-node 26 ─► npm ci ─► make test-playback
                     └─► stories:     checkout ─► setup-node 26 ─► npm ci ─► playwright install --with-deps chromium ─► make test-stories

schedule (Mon) / workflow_dispatch ─► audit: checkout ─► setup-go (server/go.mod) ─► setup-node 26 ─► npm ci ─► make audit

push of tag v* ─► build:   checkout (full history) ─► refuse unless an ancestor of origin/main ─► setup-go (server/go.mod) ─► setup-node 26 ─► npm ci ─► QEMU arm64 ─► make addon-image ─► docker save + sha256 ─► upload artifact
                     │ (needs: digest output, artifact)
                     └─► publish: checkout ─► download artifact ─► sha256sum -c ─► docker load ─► docker login ghcr.io ─► make addon-tag-push TAG=<tag>
```

The six `ci.yml` jobs run in parallel, so neither the race run, the image builds, the playback check
nor the story browser tests slow the gate down. `stories` runs every Storybook story in headless
Chromium with the a11y addon failing on any violation ([#647](https://github.com/juthoff/Media-Player-archive/issues/647),
[`web/.storybook/README.md`](../../web/.storybook/README.md)); it downloads Playwright's own Chromium
and its system libraries, since stories play no media and need no Chrome codecs.
`playback` plays a generated clip from the development image in headless Google Chrome ([#902](https://github.com/juthoff/Media-Player-archive/issues/902),
[`tools/README.md`](../../tools/README.md#how-playback-checksh-works)). The runner image already ships
Chrome and Docker Compose v2, so the job installs no browser.
`image` builds the development image ([`deploy/image/README.md`](../../deploy/image/README.md)) for `linux/arm64` and
`linux/amd64` in one buildx invocation; its Dockerfile carries the same `ffmpeg` check. `addon-image` builds
the Home Assistant add-on image the way a developer does locally: the arm64 cross-build, the web
bundle it embeds, then `docker build` of the flat add-on folder. The Dockerfile's own `RUN` steps
include the check that refuses an `ffmpeg` without `cc_dec` or `lavfi`, so that gate runs on every
push too ([#715](https://github.com/juthoff/Media-Player-archive/issues/715),
[`deploy/addon/README.md`](../../deploy/addon/README.md)). Because `make addon-image` reaches
`build-linux-arm64` through `addon-context`, this job is also CI's proof that the static, cgo-free
arm64 cross-build still works, and no separate step runs that target
([#700](https://github.com/juthoff/Media-Player-archive/issues/700)). `server/ci_workflow_test.go` pins
that chain, so dropping the prerequisite fails `make test` rather than silently ending the proof.

Every step before `make test` exists to make the gate actually run each part on this machine,
rather than reach a skip. `make test` decides what passes; each step that comes before it closes a
skip that would otherwise turn green without checking anything:

| Step | Without it |
|---|---|
| `setup-go` reading `server/go.mod` | The runner's preinstalled Go might be older than the `go` directive. |
| `setup-node` 26 | `package.json` declares `engines.node >=26`, and with `engine-strict=true` `npm ci` refuses any older Node. `server/ci_workflow_test.go` keeps every workflow's `node-version` and `engines.node` on the same line. |
| `apt-get install ffmpeg` | `server/internal/media/` integration tests skip because `ffprobe` and `ffmpeg` are not on PATH. |
| `npm ci` | `typecheck-web` and `lint-web` print "node_modules not installed" and skip, and `lint-contract` prints "@redocly/cli not installed" and skips. `check-generated` fails, because `tools/generate.sh` refuses to run without openapi-typescript. In `addon-image`, `build-web` fails because Vite is missing. |
| `setup-qemu-action` (`addon-image` and `image`) | The Dockerfile's `RUN` steps execute arm64 binaries, which an amd64 runner cannot run without binfmt emulation. |
| `setup-buildx-action` (`image` only) | The runner's default `docker` driver cannot build two platforms in one invocation; buildx needs a `docker-container` builder. |

Each job fails if any target in the gate fails, because `make` stops at the first non-zero recipe
and nothing in the workflow sets `continue-on-error`.

## Design

- **The Makefile is the single definition of the gate.** The workflow calls `make test` rather
  than listing `gofmt`, `go vet`, `go test` and the npm scripts itself. A second list would drift
  from the first, and a contributor's local `make test` would stop meaning what CI means.
- **The generated trees are regenerated and diffed after the gate.** `make check-generated` runs
  `make generate` and fails if git then sees any change under `server/internal/api/gen/` or
  `packages/api-client/src/generated/`, so a contract change committed without its regenerated
  output, or a hand edit to a generated file, turns the run red (#36). It is a separate step after
  `make test`, not part of the gate: it rewrites the trees in place, and every gate target only
  reads. It runs in the `test` job because that job already has Go and `node_modules`.
- **The race detector runs in a job of its own.** `make test` forces `CGO_ENABLED=0`, and `-race`
  needs cgo, so the detector can never run inside the gate. The `race` job runs `make test-race`,
  which opts cgo back in on its own recipe line; the workflow still sets no `CGO_ENABLED`, and the
  runner image already ships the `gcc` cgo needs (#699). It prepares the runner exactly as `test`
  does, so the race run covers the same suite instead of skipping the media and `node_modules`
  tests. It sits beside the gate rather than after it because it takes several times longer. Its
  `timeout-minutes: 45` stays above the target's `go test -timeout 30m`, so a hung test ends in
  go test's own panic and goroutine dump instead of a bare job cancellation.
- **A GitHub-hosted runner, never a container.** Hosted runners run as the non-root `runner`
  user. Several media and scanner tests skip under `os.Geteuid() == 0`, because root can read a
  file whose permission bits forbid it. A container job running as root would report green with
  those tests skipped (the concern raised on #16).
- **The root-only tests run as root through `sudo`, still not in a container.** The skip above
  has a mirror image: the child-uid, readability and descriptor-confirmation tests in
  `server/internal/media/` need uid 0 and skip for the `runner` user, so on CI they would never
  run. `make test-root` is `go test -exec sudo ./internal/media`: go test compiles as `runner`, so
  the build and module caches stay `runner`'s, and only the finished test binary runs as root, in
  the package directory (#1162). It is a step of the `test` job after `make check-generated`,
  not a job of its own, because that job already has the toolchain and ffmpeg, and the gate has
  reported by then. The tests that skip under root skip in this run and run in `make test`, so the
  two runs together skip nothing.
- **The embedded web client is proved by building it.** `make test` compiles the server against
  the empty placeholder under `server/internal/webui/dist`, and `build-web` only prints a message
  when the npm build leaves no `web/dist/index.html`, so neither would notice a bundle that never
  reaches the binary. The last step of the `test` job, `make check-webui-embedded`, runs `make
  build` and fails unless `index.html` landed in the embed directory (#723). The check lives in the
  Makefile, like every other one; the workflow only calls it.
- **Nothing in the environment overrides the Makefile.** No `CGO_ENABLED` is set: the Makefile
  forces it off itself, and the cgo-free build is what the arm64 add-on depends on
  ([0003](../../docs/decisions/0003-write-the-server-in-go.md)).
- **Least privilege, pinned actions.** The token gets `contents: read` and nothing more, and
  checkout does not keep it in the clone. Every `uses:` is pinned to a full commit SHA with the
  release tag in a comment, because a tag can be moved and a SHA cannot.
- **Pins are bumped by Dependabot, except the ones it cannot see.** A pin nothing moves goes stale
  silently, so [`dependabot.yml`](../dependabot.yml) checks every Monday (#701). The
  `github-actions` entry rewrites both the SHA and its `# vX.Y.Z` comment, which is why every
  `uses:` keeps that comment; all action bumps of a run arrive grouped in one pull request. The
  `docker` entry for `/deploy/addon` bumps the add-on's `FROM` digest in a pull request of its own,
  never grouped: the memory limits were measured against that exact image, so the bump is
  reviewed by hand and measured again ([`deploy/addon/README.md`](../../deploy/addon/README.md)).
  `server/addon_test.go` holds the exact `FROM` line, so that pull request stays red until a
  person updates the test. A second `docker` entry, for `/deploy/image`, bumps the development
  image's `debian:trixie-slim` digest, also in a pull request of its own (#941). Nothing was
  measured against that digest and `server/image_test.go` accepts any one, so its pull request is
  green and needs only a review ([`deploy/image/README.md`](../../deploy/image/README.md)). Every
  entry sets `cooldown.default-days: 7` (#942), so no version update proposes a release younger
  than a week (GitHub never delays a Dependabot security update):
  a compromised publisher's release (tj-actions/changed-files, March 2025) is usually detected and
  pulled within that window, and `server/dependabot_test.go` asserts it on every entry. The
  config enables no auto-merge and `guard-pr-merge.sh` refuses `--auto` from a Claude Code session, so every bump waits for a person to merge it. Dependabot does not
  read action inputs, so the `tonistiigi/binfmt` digest (in both `setup-qemu-action` steps) and the
  `moby/buildkit` digest (in `driver-opts`, with its tag comment) are bumped by hand: run `docker buildx imagetools inspect <image>:<tag>`, copy the
  top-level `Digest:` (the index, not a per-platform manifest), and replace every occurrence.
  The `gomod` and `npm` ecosystems are deliberately not covered (#943). A bump of the code
  generators or the tool modules changes the committed generated trees, and Dependabot cannot run
  `make generate`, so its pull requests would be red by construction. `make audit` already flags
  advisories (see "The dependency audit is scheduled" below), and those bumps are made by hand,
  followed by `make generate`.
- **`npm ci` runs no dependency install scripts.** The step is a bare `npm ci` because the root
  `.npmrc` sets `ignore-scripts=true`, so CI installs exactly as a local checkout does. The
  reasoning, and the test that makes a new installer fail `make test`, are in
  [0030](../../docs/decisions/0030-ignore-install-scripts.md).
- **CI builds the image; only a version tag publishes it.** `addon-image` only checks that the image
  builds and pushes it nowhere, so every `ci.yml` token stays at `contents: read`. Publishing is
  `publish-addon.yml`, a separate workflow, so the one token that may write packages exists only on a
  `v*` tag push, and only in its `publish` job (#776). That job widens to `packages: write`, restating
  `contents: read`, because a job-level block replaces the top-level one. The token reaches
  `docker login` on stdin, and the tag reaches `make` through `env`, never as `${{ … }}` inside a
  script, so a crafted tag name cannot inject shell. No build code runs in that job (#1051): a
  separate `build` job, with the read-only token, runs npm, Vite and the Go toolchain through
  `make addon-image`, writes the image out with `docker save`, uploads the archive as an artifact
  and records its sha256 as a job output. Build code sharing a job with the token could have
  poisoned `$GITHUB_ENV` or `$GITHUB_PATH` (a `DOCKER=` or a `docker` earlier on `PATH` that
  receives the password), added a `credsStore` to `~/.docker/config.json`, rewritten the Makefile
  that runs after the login, or read the token from the runner's memory; ordering the login after
  the build (#954) only kept it off disk during the build. `publish` downloads the archive into
  the runner's temp directory, outside the checkout, because the digest covers only the archive
  and any other file in the artifact (a `GNUmakefile`, say) must not land where `make` looks; it
  checks it with `sha256sum -c --strict` against the digest from `needs.build.outputs`, not from the artifact
  itself, loads it, logs in and runs `make addon-tag-push`, the push half of `make addon-publish`,
  which builds nothing. Its checkout is there only for the Makefile and the manifest that target
  reads. `make addon-tag-push` refuses a tag that is not `v` plus the manifest's `version` before it tags
  or pushes anything, and a version the registry already has (`docker manifest inspect` succeeds)
  before it retags it. The `build` job checks out the full history (`fetch-depth: 0`) and, in the
  step right after the checkout, refuses a tagged commit that is not an ancestor of `origin/main`.
  Both are accident guards, since a tag runs its own commit's copy of this file. The `v*` tag
  ruleset `deploy/addon/README.md` names is the real control (#955). The QEMU step pins the
  `tonistiigi/binfmt` image by digest too, because the action would otherwise pull `:latest`. Its `cache-image` is off, because
  a copy restored from the Actions cache is not checked against that digest again. `addon-image`
  has no `setup-buildx` step: the runner's `docker build` is already BuildKit, which is all
  `COPY --chmod` needs. `image` does have one, because only a `docker-container` builder builds two
  platforms at once. That builder's `moby/buildkit` image is pinned by digest through
  `driver-opts`, with the release tag in a comment, because the action would otherwise pull a
  movable tag. The step sets no `driver` other than `docker-container`, no `endpoint` and no
  `version`: the other drivers ignore `image=`, an endpoint runs the builder elsewhere, and
  `version` downloads a buildx binary nobody checksums (#905).
- **The dependency audit is scheduled, not gating.** `make audit` asks advisory databases over the
  network, so a newly published advisory turns it red with no change to the code. Inside `make test`
  or on every push, that would block every unrelated pull request at once. `audit.yml` runs it
  weekly and on demand instead, and GitHub reports a failed scheduled run to the workflow's owner.
  It follows the same permission, pinning and runner rules as `ci.yml` (#18).
- **Superseded pull request runs are cancelled.** A newer push to a pull request makes the older
  run's result meaningless, so the `concurrency` group cancels it. Push runs are never cancelled,
  so every commit on `main` keeps a pass or fail status instead of "cancelled".

`server/ci_workflow_test.go` pins every property in this list, so a change to `ci.yml` that
breaks one fails `make test` locally before it reaches GitHub. `server/audit_test.go` does the same
for `audit.yml`, `server/publish_workflow_test.go` for `publish-addon.yml`, `make addon-publish` and `make addon-tag-push`,
and `server/dependabot_test.go` for `dependabot.yml` and the version comments it
relies on.

## Not covered here

What the gate checks, and why each check is in it, is the [`Makefile`](../../Makefile)'s job.
`make test-hooks` is not run in CI yet. What goes into the add-on image, and
why, is in [`deploy/addon/README.md`](../../deploy/addon/README.md).
