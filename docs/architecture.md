# Architecture

A map of the repository: what lives where, what generates what, and how a change
travels from the contract to a running add-on.

The [README](../README.md) remains canonical for *why* the system is shaped this
way, for the configuration model and for the episode-numbering rules. This
document does not restate them; it points at the code that implements them. The
reasoning behind each decision is recorded in full under
[`docs/decisions/`](decisions/README.md).

## Where things live

Most of these are placeholders today. The table describes what each path is
*for*, not what it currently contains — the scaffold created the directories so
that later milestones have somewhere to write, and all but the build tooling,
the contract and this documentation are still empty.

| Path | Responsibility |
|---|---|
| `contracts/openapi.yaml` | The API, and the only place it is defined. Everything under "Generated code" below comes from this file. |
| `server/cmd/mediaserver/` | Entrypoint. Wiring only: read config, open the index, start the HTTP server. |
| `server/internal/api/` | HTTP handlers, implementing the interfaces generated from the contract. |
| `server/internal/config/` | Library roots, paths and secrets, as supplied by the add-on options. |
| `server/internal/library/` | The domain: movies, series, seasons, episodes. No I/O. |
| `server/internal/media/` | `ffprobe` and `ffmpeg` wrappers — metadata inspection and thumbnail extraction. |
| `server/internal/naming/` | Path and episode-number parsing, including the per-season absolute-versus-relative detection. |
| `server/internal/scanner/` | The incremental walk: reconcile what is on disk against what is in the index. |
| `server/internal/storage/` | SQLite, migrations and repositories. |
| `server/internal/streaming/` | HTTP range serving and HMAC-signed stream URLs. |
| `server/internal/webui/` | `go:embed` of the built web assets. |
| `server/migrations/` | Schema migrations. |
| `server/*_test.go` | Repo-level checks — the contract and the codegen script. They sit at the module root rather than in a package because their subject is a repository artefact, and this is the only Go module `make test` runs. |
| `packages/api-client/` | Generated TypeScript client. An npm workspace. |
| `web/` | The React + Vite PWA. Reaches the server only through `packages/api-client`. |
| `ios/` | Placeholder for a future SwiftUI client — see [0004](decisions/0004-react-pwa-instead-of-native-ios.md). |
| `deploy/addon/` | Home Assistant add-on: `config.yaml` and Dockerfile. |
| `deploy/docker-compose.yml` | Local development only — not how the add-on runs. |
| `tools/` | Codegen entrypoint (`generate.sh`). |
| `docs/decisions/` | Architecture decision records. |

## Generated code

`contracts/openapi.yaml` is the source of truth. `make generate` runs
`tools/generate.sh`, which rewrites three trees:

```
                              ┌─► oapi-codegen             ─► server/internal/api/gen/
contracts/openapi.yaml ───────┼─► openapi-typescript       ─► packages/api-client/
                              └─► swift-openapi-generator  ─► ios/            (future)
```

The contract exists; the generators do not yet. Until they are wired up
(issue #3), `make generate` fails deliberately rather than reporting success it
has not earned — a silent no-op would let a contract change ship without the
client updates that belong with it. That failure is the expected state today,
not a broken build.

What the contract itself is guarded by is `server/contract_test.go`, which
`make test` runs: it checks that every endpoint is present with a unique
`operationId`, that every operation, schema, property, response, parameter and
header carries the prose [0007](decisions/0007-openapi-as-the-shared-contract.md)
requires, that each list response resolves to a named component, and that the
only unauthenticated operations are the two intended ones.

Two rules follow from this. Both are conventions, not mechanisms — nothing
prevents breaking either one:

- **Generated trees are never hand-edited.**
  `.claude/hooks/allow-tracked-source-edits.sh` declines to auto-approve writes
  to `server/internal/api/gen/**` or `packages/api-client/**`, which makes an
  accidental edit prompt rather than pass silently. It does not deny the write.
- **Generated output is committed**, alongside the contract change that produced
  it. A clone therefore builds without running any generator, and a diff shows
  what a contract change did to each client. Enforcing that the committed output
  matches the contract needs a CI step that regenerates and diffs; there is not
  one yet.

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
before the compiler can see it. `make clean` already removes that copy; the
target that creates it arrives with the PWA.

`make build` runs both halves in that order — the web bundle first, because the
server binary embeds it. `.NOTPARALLEL:` in the `Makefile` is what guarantees
the ordering, since prerequisites of one target would otherwise run
concurrently under `make -j`. The add-on ships as one artifact containing server
and UI.

Two constraints hold across the whole pipeline:

- **`CGO_ENABLED=0`, always.** The add-on binary is a static `linux/arm64`
  executable, which is why SQLite goes through `modernc.org/sqlite`. The
  `Makefile` exports this for every `go` invocation so a cgo dependency fails on
  a developer machine rather than at cross-compile time — see
  [0003](decisions/0003-write-the-server-in-go.md).
- **npm workspaces, never pnpm or yarn.** `web/` and `packages/*` are workspaces
  of the root `package.json`; a second package manager would produce a second
  lockfile and resolve them differently.

`make build-linux-arm64` cross-compiles the deployment target directly, with no
Docker and no emulation, so the arm64 constraint is verifiable anywhere.

## Request paths

Two kinds of traffic reach the server, and they are deliberately unalike.

**Metadata** — browsing the library, fetching a detail page, recording playback
position — is ordinary JSON over the generated API. Small responses, served from
the SQLite index, never touching the NAS mount.

**Media bytes** are served by `server/internal/streaming/` straight from the
read-only mount with HTTP range support, and are never re-encoded. Seeking is
the client asking for the byte ranges it wants. Stream URLs carry an HMAC
signature with an expiry, because the LAN runs plain HTTP and a URL travelling
over it is observable — see
[0005](decisions/0005-direct-play-only.md) and
[0006](decisions/0006-lan-only-plain-http.md).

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

Both derived stores are disposable — a rescan rebuilds them from the files.
