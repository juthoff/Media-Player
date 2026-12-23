# Architecture

A map of the repository: what lives where, what generates what, and how a change
travels from the contract to a running add-on.

The [README](../README.md) remains canonical for *why* the system is shaped this
way, for the configuration model and for the episode-numbering rules. This
document does not restate them; it points at the code that implements them. The
reasoning behind each decision is recorded in full under
[`docs/decisions/`](decisions/README.md).

## Where things live

Some of these are still placeholders. The table describes what each path is
*for*, not what it currently contains: the scaffold created the directories so
that later milestones have somewhere to write. Real today are the build tooling,
the contract, this documentation, and the whole metadata half of the server —
`config/`, `library/`, `storage/`, the migrations, `naming/`, `scanner/`
and `api/`, which now reads the index rather than only reporting health.
`streaming/` is real too: it signs expiring URLs and range-serves the files
behind them. So is `auth/`: it runs the pairing flow, keeps each device's token
as a hash and checks the credential on every request that needs one, with the
admin token kept separate from a device's. `media/` carries both halves: `ffprobe`
reads what is in a file, and `ffmpeg` grabs the frame a scan caches as that
title's thumbnail, composes a season's poster file into the 16:9 cover a scan
caches beside the frames
([0043](decisions/0043-read-season-posters-and-compose-them-into-covers.md), #75),
and a series' own poster file into the series' image
([0044](decisions/0044-read-a-series-poster-as-the-series-image.md), #86),
or, for a series without one, its first season's, ahead of which the API puts
the cover of the season the household is in when the series is read
([0045](decisions/0045-a-series-shows-its-current-seasons-cover.md), #86),
and composes each poster a second time into the 2:3 portrait a series' `posterImageId` names
([0046](decisions/0046-a-series-card-is-portrait-and-shows-the-poster.md), #86),
and a film's poster file into the same portrait, which a movie's `posterImageId` names
([0047](decisions/0047-every-title-card-is-a-portrait-cover.md), #109),
or, for a film with no poster file, the cover art its MP4 or M4V carries, which the probe
finds and records (#111),
and converts each text subtitle track — embedded or a
sidecar — to the WebVTT a scan caches beside it
([0019](decisions/0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md),
#607). Every operation the contract declares is now served:
`getImage` was the last one, and reads a cached frame back off the server's own
disk by its image id (issue #196), under the name `cachefile/` gives both the
handler and the scan that wrote it. It carries no bearer token, because an
`<img>` tag cannot send one: issue #26 settled that in
[0010](decisions/0010-image-ids-are-the-capability.md), which makes the
content-addressed id itself the capability. `webui/` embeds the bundle
`make build` copies from `web/dist`, which `api/` serves from its fallback route
([0031](decisions/0031-serve-the-web-client-outside-the-contract.md)); `web/src/` is
React, Vite and Vitest, and it is built too: a device pairs on the pairing
screen and keeps its token in `localStorage`
([0026](decisions/0026-keep-the-device-token-in-localstorage.md)) — except behind
Home Assistant Ingress, where it asks the server whether the Home Assistant
identity is accepted and then neither pairs nor keeps a token (#1583) — the paired app
offers a home page, Movies and Series grids, search and a title detail, and the
player page loads a title and a signed stream URL with that token, plays it, and
renews the URL once it expires. The library pages and the player's controls
follow a Netflix-inspired design
([0036](decisions/0036-model-the-web-client-on-a-streaming-service-ui.md)).

| Path | Responsibility |
|---|---|
| `contracts/openapi.yaml` | The API, and the only place it is defined. Everything under "Generated code" below comes from this file. |
| `server/cmd/mediaserver/` | Entrypoint. Wiring only: read config, open the index, start the HTTP server. |
| `server/internal/addrgroup/` | The key an address is counted by under a per-address-group cap: an IPv6 /64, or a single IPv4 address. |
| `server/internal/api/` | HTTP handlers, implementing the interfaces generated from the contract. |
| `server/internal/auth/` | Device tokens, the pairing flow that issues them, and the admin token. |
| `server/internal/cachefile/` | The layout of the thumbnail and subtitle caches: an entry's name from its id, the id shape that may name one, the pattern a half-written entry matches, and the owner rule a directory this server writes into is held to. `scanner/` writes and sweeps by it, `api/` serves by it, and `storage/` asks its owner rule of the data directory. A leaf: of the module's packages it imports `library/` alone. |
| `server/internal/config/` | Library roots, paths and secrets, as supplied by the add-on options. |
| `server/internal/contracttest/` | Test support only: finds and parses `contracts/openapi.yaml` for the contract checks of `api/`, `scanner/` and the module root, through a path inside the module so `go test`'s cache sees a contract edit. Never imported by shipped code. |
| `server/internal/fakeexec/` | Test support only: stages the stand-in `ffprobe` and `ffmpeg` scripts tests exec. Never imported by shipped code. |
| `server/internal/hostname/` | The rules for the name a request addresses the server by: ASCII-only lowercasing and the spelling names are compared in, the LAN-only zones public DNS cannot answer for, and which configured names sit under a public top-level domain. A leaf: it imports no other package of the module. |
| `server/internal/library/` | The domain: movies, series, seasons, episodes. No I/O. |
| `server/internal/media/` | `ffprobe` and `ffmpeg` wrappers — metadata inspection, including a file's embedded MP4 tags, thumbnail extraction, the composition of a season's poster file into a 16:9 cover, and the bounded conversion of a subtitle track or sidecar to WebVTT — and the bounded reader for a title's Kodi-style `.nfo` sidecar, which reads its plot and its `<genre>` elements, and the root-confined check of a subtitle file beside a video, which opens it without reading it. |
| `server/internal/memlimit/` | A re-exec trampoline that bounds a child process's total virtual memory. |
| `server/internal/naming/` | Path and episode-number parsing, including the per-season absolute-versus-relative detection, with a file's embedded season, episode and title taking precedence over its path, and the series keyed by an embedded show name for TV-Show files in no series folder; and the one rule for a track's language, embedded or a sidecar's filename suffix, which stores every code in its canonical BCP 47 form — de for de, deu and ger alike, pt-BR for pt-br with its script or region kept — so a language preference matches across the codes a file may carry (#623, #625). |
| `server/internal/realffmpeg/` | Test support only: the skip gates and the fixture the memory-ceiling tests of `media/` and `scanner/` share. Never imported by shipped code. |
| `server/internal/rootdir/` | Opens a library root or a cache directory as an `*os.Root`, refusing one that is a symlink or not the directory its Lstat saw. |
| `server/internal/scanner/` | The incremental walk: reconcile what is on disk against what is in the index, routing each file by its embedded media kind with the root's type as the default (ADR 0022), and taking each field from the file's embedded tag, then its `.nfo` sidecar, then its path (ADR 0021); recording the `.srt`, `.vtt` and `.ass` files beside each video as its subtitle tracks, with the language and forced or SDH flag their names give, compared in Unicode NFC, re-examining only the ones whose size or modification time changed (#606, #625); and converting every text subtitle track to a cached WebVTT file once, named by its content, reconverting only after a change and sweeping what no row names (#607). |
| `server/internal/schedule/` | A daily wall-clock time (`scan.schedule`, `HH:MM` local), the next instant it falls on across the clock changes, and the loop that waits for it behind an injectable clock; `cmd/mediaserver` starts the nightly rescan with it (#44). |
| `server/internal/storage/` | SQLite, migrations and repositories. |
| `server/internal/storage/storagetest/` | Test support only: the scratch index, the discarding logger, the one-row file and episode writes and the lookup of a file's row by path that tests outside `storage/` share. Never imported by shipped code. |
| `server/internal/streaming/` | HTTP range serving and HMAC-signed stream URLs. |
| `server/internal/textsafe/` | Makes untrusted text safe to show — a file or folder name, a tag, a pairing device's name, a Host header: strips control, bidi-formatting and other invisible characters, tests whether what is left draws anything, folds a name to what it looks like for the lookalike rules, and escapes a reported path so no such character is lost or hidden. A leaf: it imports no other package of the module. |
| `server/internal/webui/` | `go:embed` of the built web assets. |
| `server/migrations/` | Schema migrations. |
| `server/*_test.go` | Repo-level checks: the contract, the codegen script, the Makefile and the CI workflow. They sit at the module root rather than in a package because their subject is a repository artefact, and this is the only Go module `make test` runs. |
| `packages/api-client/` | The TypeScript types generated from the contract: types only, no client object. An npm workspace. |
| `web/` | The React + Vite PWA. Reaches the server only through its own client, `web/src/api/client.ts`, which is typed by `packages/api-client`. |
| `ios/` | Placeholder for a future SwiftUI client — see [0004](decisions/0004-react-pwa-instead-of-native-ios.md). |
| `deploy/addon/` | Home Assistant add-on: `config.yaml` and Dockerfile. |
| `deploy/image/` | The development image for `linux/arm64` and `linux/amd64`: a Dockerfile for running the server on a laptop. Not how the server is deployed. |
| `deploy/docker-compose.yml` | Local development only — not how the add-on runs. Starts the development image against one folder on this machine, configured by `deploy/mediaserver.compose.yaml`. |
| `tools/` | The codegen entrypoint (`generate.sh`) and its `oapi-codegen.yaml` config, the generated-tree drift check (`check-generated.sh`), the tracked-binary check (`check-binaries.sh`) and the browser playback check's driver (`playback-check.sh`). |
| `docs/decisions/` | Architecture decision records. |
| `.github/workflows/` | `ci.yml` runs `make test` and the jobs beside it on every push and pull request; `audit.yml` runs `make audit` weekly; `publish-addon.yml` publishes the add-on image when a version tag is pushed. |

Each of these directories carries the detail this table leaves out — how it
works and why it is arranged that way. For most that is a `README.md`. The Go
packages under `server/cmd/` and `server/internal/` are the exception: each
documents itself in its package comment, in a `doc.go` where it spans several
files, and [`../server/internal/README.md`](../server/internal/README.md)
covers them as a set. The table stays the index; the local documentation is the
place to go deeper. See [`README.md`](README.md) for the convention and its
exceptions.

## Generated code

`contracts/openapi.yaml` is the source of truth. `make generate` runs
`tools/generate.sh`, which rewrites two trees:

```
                              ┌─► oapi-codegen             ─► server/internal/api/gen/
contracts/openapi.yaml ───────┤
                              └─► openapi-typescript       ─► packages/api-client/src/generated/

                                  swift-openapi-generator  ─► .build/, at compile time  (future)
```

The Swift path is drawn apart because it works differently, not because it is
unfinished. `swift-openapi-generator` is a SwiftPM *build plugin*: it generates
during `swift build` and writes into `.build/`, so it commits nothing and there
is no `ios/` tree for `make generate` to rewrite. The contract still fans out to
three languages; only two of those fan-outs produce tracked files. See
[`ios/README.md`](../ios/README.md).

Each generator's version is pinned where its own toolchain can verify it — a
`tool` directive in `server/go.mod` for oapi-codegen, a `devDependencies` entry
in `packages/api-client/package.json` for openapi-typescript — so neither can
drift without a reviewable diff. `make generate` needs `npm ci` to have been run
first, and says so rather than failing obscurely.

What the contract itself is guarded by is `server/contract_test.go`, which
`make test` runs: it checks that every endpoint is present with a unique
`operationId`, that every operation, schema, property, response, parameter and
header carries the prose [0007](decisions/0007-openapi-as-the-shared-contract.md)
requires, that each list response resolves to a named component, and that the
only unauthenticated operations are the five intended ones — the health probe,
the signed stream route, the image route whose id is its own capability, and the
two pairing operations a device reaches before it has a token to send.

Two rules follow from this. Both are conventions, not mechanisms — nothing
prevents breaking either one:

- **Generated trees are never hand-edited.**
  `.claude/hooks/allow-tracked-source-edits.sh` declines to auto-approve writes
  to `server/internal/api/gen/**` or `packages/api-client/src/generated/**`,
  which makes an accidental edit prompt rather than pass silently. It does not
  deny the write. Note the second pattern names a subdirectory: the rest of
  `packages/api-client/` — its `package.json`, `tsconfig.json`, `src/index.ts`
  and `README.md` — is hand-maintained, because none of it is derivable from the
  contract. The list of trees, unlike the rule, is checked:
  `.gitattributes` registers each one as `linguist-generated`, and
  `server/generated_trees_test.go` fails when this hook, `format-on-edit.sh`,
  the `paths:` of `.claude/rules/contract.md`, `.gitignore`, this section or
  the `trees` array of `tools/check-generated.sh` names a different set.
- **Generated output is committed**, alongside the contract change that produced
  it. A clone therefore builds without running any generator, and a diff shows
  what a contract change did to each client. `server/generated_output_test.go`
  catches the cheap half of the drift problem offline: every `operationId` in the
  contract has to appear in both generated trees, and the version stamped in the
  Go output has to match the one `server/go.mod` pins. The byte-for-byte half is
  `make check-generated` (`tools/check-generated.sh`), which CI runs on every
  push and pull request: it regenerates both trees and fails if git sees any
  difference from what is committed.

An API change starts in the YAML. After regenerating, the Go and TypeScript
compilers point at every call site that needs updating. The reasoning behind
contract-first is recorded in
[0007](decisions/0007-openapi-as-the-shared-contract.md).

## Build pipeline

```
web/ ─(vite build)─► web/dist ─(copy)─► server/internal/webui/dist ─┐
                                                    (go:embed)      ├─► bin/mediaserver-linux-arm64 ─► add-on image
server/ ────────────────────────────────────────────────────────────┘
```

The copy step is not incidental: `go:embed` can only reach files inside its own
package directory, so the Vite output has to land under `server/internal/webui/`
before the compiler can see it. `make build-web` makes the copy, replacing the
previous one, and `make clean` removes it. The directory always holds a tracked,
empty `.gitkeep`, so a fresh clone and CI's `make test` compile without a web
build; a binary built that way embeds no client, logs so at startup, and
answers the root with a 404.

The server serves the bundle from the fallback route — the one every path no
contract operation claims reaches — for GET and HEAD, outside `/api/`,
`/healthz` and `/stream/`. The client is not in the contract and needs no
credential: those paths were already open and answered 404, and a device has
to load the client before it can pair
([0031](decisions/0031-serve-the-web-client-outside-the-contract.md)). Hashed
files under `assets/` are cached for good, everything else revalidates, and the
host check applies as it does to every route. There is no fallback to
`index.html`: the client routes on the URL fragment, so every deep link is a
request for `/`.

`make build` runs both halves in that order — the web bundle first, because the
server binary embeds it. `.NOTPARALLEL:` in the `Makefile` is what guarantees
the ordering, since prerequisites of one target would otherwise run
concurrently under `make -j`. The add-on ships as one artifact containing server
and UI.

Two constraints hold across the whole pipeline:

- **`CGO_ENABLED=0`, with one host-only exception.** The add-on binary is a
  static `linux/arm64` executable, which is why SQLite goes through
  `modernc.org/sqlite`. The `Makefile` exports this for every `go` invocation so
  a cgo dependency fails on a developer machine rather than at cross-compile
  time — see [0003](decisions/0003-write-the-server-in-go.md). Only
  `make test-race` opts cgo back in, on its own recipe line, because the race
  detector requires it; it is outside the `make test` gate and never touches the
  shipped binary.
- **npm workspaces, never pnpm or yarn.** `web/` and `packages/*` are workspaces
  of the root `package.json`; a second package manager would produce a second
  lockfile and resolve them differently — see
  [0008](decisions/0008-npm-workspaces.md).
- **The root `overrides` are patches, each with an exit.** JSON holds no
  comments, so their reasons live here (#912). `glob` 14.0.6 under
  `@joshwooding/vite-plugin-react-docgen-typescript` clears GHSA-3g3m-2fjr-6pw4,
  which no Storybook release fixes: every `@storybook/react-vite` up to 11.0.3
  names that plugin at `^0.7.0`. Since Storybook 11 it is an optional peer
  dependency, loaded only by the deprecated builder docgen
  (`typescript.reactDocgen: "react-docgen-typescript"`); `.storybook/main.ts`
  keeps the default server-side docgen, so nothing installs the plugin and the
  override is dormant until something does. Drop it once Storybook takes the
  plugin at 0.9 or later, which does not use glob, or stops naming it.
  `typescript` under `openapi-typescript` is `$typescript`, the root pin:
  openapi-typescript 7.13.0, the latest, declares a `typescript` peer range of
  `^5.x`, so without the override `npm ls` reports the hoisted 6.0.3 invalid.
  The generator runs on 6.0.3 unchanged, which `make check-generated` proves by
  regenerating the committed tree. Drop it once openapi-typescript's range
  admits TypeScript 6. `minimatch` needs no override:
  GHSA-g3hv-75wg-m249 and GHSA-3924-r96c-gp9w are fixed in 11.0.10 (#1292),
  and every minimatch 11 in the lockfile is at or above it. The dependents'
  own ranges (`^11.0.5`, `^11.0.1`) would still admit an older one, so it is
  the lockfile that holds the fix, and `make audit` fails on a lockfile that
  slips below — run weekly by `.github/workflows/audit.yml`, not as a merge
  gate. The `minimatch` 5 under Redocly predates the advisory's range and is
  deliberately left alone. `ws` and `cross-spawn` need no override either:
  their patched releases sit inside their dependents' ranges, so the lockfile
  alone carries them.

`make build-linux-arm64` cross-compiles the deployment target directly, with no
Docker and no emulation, so the arm64 constraint is verifiable anywhere.

CI runs `make test`, the same gate a contributor runs, on every push and pull
request ([`.github/workflows/`](../.github/workflows/README.md)). It installs
`ffmpeg` and the npm workspaces first, so no part of the gate skips there.

## Request paths

Two kinds of traffic reach the server, and they are deliberately unalike.

**Metadata** — browsing the library, fetching a detail page, recording playback
position — is ordinary JSON over the generated API. Small responses, served from
the SQLite index, never touching the NAS mount.

**Media bytes** are served by `server/internal/streaming/` straight from the
read-only mount with HTTP range support, and are never re-encoded. Seeking is
the client asking for the byte ranges it wants. Stream URLs carry an HMAC
signature with an expiry, because the LAN runs plain HTTP and a URL travelling
over it is observable. That expiry is a setting, bounded rather than free: the
contract caps it at an hour, and a configured value past the cap is refused at
startup instead of clamped. A second setting bounds a stream that has stopped
making progress, which the expiry does not — a token is checked once, when the
request arrives, and never again as the bytes are copied. See the
[README](../README.md#configuration) for both. That observability is also why the signing key is derived
from the configured value rather than used as typed, why a key below the
package's minimum length is refused for signing altogether instead of producing
a signature that only looks strong, and why an unconfigured key is generated
from `crypto/rand` and kept in the data directory rather than left to whatever
an operator would have typed — a length floor cannot measure entropy, so the
only way to guarantee it is to take the operator out of that path — see
[0005](decisions/0005-direct-play-only.md) and
[0006](decisions/0006-lan-only-plain-http.md).

The split runs through authentication too, and for the same reason: what the
client can carry. Metadata is fetched by code that will attach a header, so it
takes a bearer token — a per-device one for the library, a separate configured
one for `/api/v1/admin`, checked by `server/internal/auth/`. Media is fetched by
a video element that will not, so the credential is the signature in the URL.
Thumbnails are fetched by an `<img>` tag that will not either, and the same
reasoning lands somewhere else: the id in the path is itself the capability, with
no expiry and no separate issuing step, because a poster appears inline on every
list response and should stay cacheable — see
[0010](decisions/0010-image-ids-are-the-capability.md). Five operations need no
bearer token: the health probe the add-on supervisor uses, those two routes that
carry a credential of their own, and the two pairing operations, which are the
only route this API has from no credential to a credential and are rate-limited
for exactly that reason.

Ahead of every one of those credentials, a request is asked which server it was
addressed to. `server/internal/api/hostcheck.go` sits in the middleware chain
between the write deadline and authentication and refuses, with `421`, any
request whose `Host` names something public DNS could have produced — so a web
page that re-points its own domain at the server, and is therefore same-origin
to the browser, gets nothing back: not a route, not a `401`, and nothing against
the pairing rate limit. IP addresses, `localhost`, single-label names and names
under `.local`, `.home.arpa` and `.internal` are answered without configuration,
and anything else has to be listed; see
[0017](decisions/0017-answer-only-to-host-names-public-dns-cannot-produce.md)
and the [README](../README.md#configuration). The list of those zones and the
spelling a name is compared in are defined once, in
`server/internal/hostname/`, which the check, the configuration's validation
and the startup warning about a listed public name all read. The scanner
borrows its ASCII-only lowercasing for the file names it recognises (#90).

Both kinds of traffic share one listener, and it is bounded before either
credential is looked at, because a connection that never sends a request is
still memory on a 1 GB Pi and authentication is per request. Three caps, all
settings, enforced by one wrapper in `server/internal/api/connlimit.go`: a
per-address one and a looser per-address-group one (an IPv6 `/64`, since one
host can mint any number of addresses inside its own) that each refuse a
connection on the spot, checked first so one host cannot take the shared total
for itself, and a total one that lets an existing connection's own close free
the slot a new one is waiting on. See
the [README](../README.md#configuration) for the settings themselves.

## Data ownership

The NAS mount is **read-only**, and the server runs on separate hardware from
the files — see [0001](decisions/0001-server-does-not-run-on-the-nas.md) and
[0002](decisions/0002-run-as-a-home-assistant-add-on.md). Nothing the server
derives from the library is written next to the media:

| Data | Lives on |
|---|---|
| Video files | The NAS, over SMB, read-only |
| SQLite index | The Pi's SSD |
| Thumbnails | The Pi's SSD |
| Converted WebVTT subtitles | The Pi's SSD |
| Generated stream-URL signing key | The Pi's SSD |

The three derived stores are disposable — a rescan rebuilds them from the files.
The two caches are the more disposable: an image is named by an identifier
derived from the file it came from, so deleting one costs a single `ffmpeg` run
on the next scan, and deleting the directory costs one per title; a converted
subtitle is named by its own bytes under a key of its own, and the row that
names it is what tells the next scan it is gone, so deleting one costs one
`ffmpeg` run per text track. Both directories are self-limiting rather than
only self-healing — a scan that reconciled every root without failing collects
the files a changed or removed track left behind, so each cache tracks the
library instead of growing with it.
The signing key is not: nothing rebuilds it, and wiping the data directory
invalidates every stream URL outstanding at that moment, bounded by the one-hour
lifetime cap. It is the one thing in there nothing can regenerate, but it is not
the only credential a backup of that directory copies: since
[0010](decisions/0010-image-ids-are-the-capability.md) an image id is the
capability that fetches its thumbnail, and the directory holds every id twice —
in the index's rows and as the cache's own filenames.
[0012](decisions/0012-keep-the-image-id-as-the-cache-filename.md) records why the
second copy is accepted rather than renamed away: whoever can read the names can
already read the frames they name, or holds the key that mints them.

Because of what that directory holds, the server narrows it on every start
rather than trusting how it arrived: the directory loses group-write and
everything belonging to anyone else — the group keeps read and traverse on
purpose — and the index and the signing key are narrowed to their owner's access
alone; who that owner is, the server never changes. A
mode it had to change is reported rather than quietly repaired — a
directory that has been standing open may have been read already, and only the
person reading the log can decide whether the key needs replacing. A key file
that has become a symbolic link is refused outright rather than followed, and so
is one owned by another user: either is a key somebody else chose. Neither stops
the server — it signs with a key held only in memory instead, a new one every
boot, so each restart invalidates every outstanding stream URL and, through
[0010](decisions/0010-image-ids-are-the-capability.md), every thumbnail id, which
the next scan re-extracts in full. An index that has become a symbolic link does
stop the server: following it would write the
household's library into a file somebody else chose. So does anything at that
name that is not an ordinary file at all — a named pipe there would not fail the
start but suspend it, inside a syscall nothing cancels, leaving a container that
hangs with an empty log to explain it. Narrowing the directory is what stops any
of them from being plantable in the first place — so a directory the server
cannot narrow, or cannot even read the mode of, stops it too, rather than
costing a warning nobody may read. That
is the one mode anywhere in the tree that refuses a boot, and it is
refused because the checks above read what stands at a path and not what is
inside it: a rollback journal planted at `index.db-journal` is an ordinary file,
indistinguishable from the empty one a power cut leaves behind, and SQLite plays
it back into the index on the next start.
