# The server

A Go module that scans the library, keeps an index of it, and serves video over HTTP with range
requests. It also carries the built web assets, embedded into the binary, so the add-on ships as one
artifact.

**Status: the library is indexed, served, playable and behind a credential.** The server reads its
configuration, opens and migrates the SQLite index, reconciles the configured library roots into it,
and answers the contract's metadata operations: the movie and series listings, the three detail
operations, continue-watching, the progress write, and the admin scan trigger and its status. It
plays: `streaming/` issues short-lived HMAC-signed URLs and range-serves the original files behind
them, never re-encoding anything. And it now authenticates: `auth/` runs the contract's two-code
pairing flow, stores each device's token as a hash, and checks the credential on every request that
needs one, with the admin token kept separate from a device's. `config/`, `library/`, `storage/`,
`naming/`, `textsafe/`, `scanner/`, `api/`, `streaming/` and `auth/` are real, and so are the schema migrations
in `migrations/`.
`media/` inspects a file with `ffprobe` and rules on whether it can be direct-played, grabs a
frame with `ffmpeg` for the thumbnail a scan caches, and runs `ffmpeg` once more over each text
subtitle track — embedded or a `.srt`, `.vtt` or `.ass` sidecar — for the WebVTT a scan caches
beside it, named by its content so an unchanged track is never converted twice (#607). `scanner/`
collects those frames and subtitles again once a scan has covered every root and nothing about
the index is left unaccounted for — a root whose failure is known to have changed nothing does
not by itself stop that. `api/` serves those frames
back: `getImage` reads the cached file for an image id and serves it whole, unauthenticated
because issue #26 settled in
[ADR 0010](../docs/decisions/0010-image-ids-are-the-capability.md) that the content-addressed id is
itself the capability (issue #196). `getSubtitle` serves a track's cached WebVTT the same way,
confined to the subtitle cache, but behind the device token because a subtitle carries dialogue
([ADR 0025](../docs/decisions/0025-authorise-subtitle-fetches-with-the-device-token.md), #609).
Both handlers take the name of the file an id opens from `internal/cachefile`, which is where the
scanner takes the name it writes that file under, so the two cannot disagree about it.
Every operation the contract declares now has a real handler, and `internal/webui` embeds the built
web client, which every path no operation claims is served from
([ADR 0031](../docs/decisions/0031-serve-the-web-client-outside-the-contract.md)).

## What's in here

| Path | |
|---|---|
| `cmd/mediaserver/` | The entrypoint. Wiring only: read config, open the index, start the HTTP server. |
| `internal/` | Everything the server does. See [`internal/README.md`](internal/README.md). |
| `migrations/` | SQLite schema migrations, and the `go:embed` that carries them into the binary. |
| `go.mod`, `go.sum` | The module — `github.com/juthoff/Media-Player/server`, Go 1.27, with the toolchain pinned to an exact 1.27 patch release ([ADR 0034](../docs/decisions/0034-pin-the-go-toolchain.md)). The only Go module in the repository. |
| the `_test.go` files beside `go.mod` | Repository-level checks: the contract, the generated trees, the scripts, the workflows, the Dockerfiles, the Makefile and the toolchain pins. See below. |
| `testdata/openapi.yaml` | A committed symlink to `../../contracts/openapi.yaml`, through which every test that reads the contract opens it, so `go test`'s cache sees a contract edit (#33). See below. |

Four direct dependencies, all deliberate: `github.com/oapi-codegen/runtime` (parameter binding,
which the generated code is written against), `go.yaml.in/yaml/v3` (the configuration file, and the
tests that parse the contract — pure Go with no transitive dependencies), `golang.org/x/text`
(only `unicode/norm`, so `internal/textsafe` renders the series-folder, season-folder and episode
file names `internal/naming` compares in Unicode canonical form; the standard library's copy is vendored and cannot be imported) and
`modernc.org/sqlite` (the index). The last is the only one with a dependency tree of its own, and
every package in it is pure Go: that is the point of choosing it over the cgo driver, and
`make build-linux-arm64` is what proves it still holds. Everything else in `go.mod` is indirect,
pulled in by the `tool` directive for oapi-codegen; module graph pruning keeps it out of the binary.
golangci-lint is pinned in a modfile of its own, `golangci-lint.mod`, and run with
`go tool -modfile=golangci-lint.mod`, so its much larger graph never enters `go.mod`'s build list at
all (#17). govulncheck is pinned the same way, in `govulncheck.mod`, for `make audit` (#18).

## How it works

Every Go invocation runs as `go -C server`, because the repository root is not a Go module:

```sh
make run                # go run -C server ./cmd/mediaserver
make build-server       # -trimpath, into bin/mediaserver
make build-linux-arm64  # GOOS=linux GOARCH=arm64, into bin/mediaserver-linux-arm64
make test-server        # go test -C server -count=1 ./...
make test-race          # the same suite under -race — host-only, the one target that needs cgo
make test-root          # internal/media under sudo, so the root-only cases run — linux, needs passwordless sudo
make vet fmt fmt-check  # go vet, gofmt -w, gofmt -l
make lint-go            # golangci-lint, pinned by golangci-lint.mod, configured by ../.golangci.yml
make audit              # npm audit + govulncheck (pinned by govulncheck.mod) — opt-in, needs the network
make tidy               # go mod tidy — not part of `make test`; it reaches the network and edits go.mod
```

`build-linux-arm64` depends on `build-web`, and `.NOTPARALLEL:` in the Makefile is what guarantees
the ordering: `internal/webui` embeds the bundle, so a race there ships a binary with a stale UI.

`go test` drops opened paths outside the module root from its cache key while still caching the
result. The contract is therefore never opened at `../contracts/openapi.yaml`: the root tests and
the contract checks in `internal/api` and `internal/scanner` open it through `testdata/openapi.yaml`,
a symlink whose path lies inside the module. The root tests name that path themselves; the other two
reach it through `internal/contracttest`, which walks up to it from the directory the test runs in.
The cache records that path and stats it through the link, so a contract edit changes the key and a
bare `go test ./...` re-runs them (#33). Each of the three packages, and `internal/contracttest`
itself, checks that its contract path stays inside the module and names the same file as
`../contracts/openapi.yaml`, and the root package checks that the link is still a link, because a
regular-file copy would drift silently.

`-count=1` on `test-server` is still load-bearing for the files the root tests read outside the
module without such a link — `../tools/generate.sh`,
`../packages/api-client/src/generated/schema.ts`, and the seven files `generated_trees_test.go`
compares (`.gitattributes`, `.gitignore`, `.claude/hooks/allow-tracked-source-edits.sh`,
`.claude/hooks/format-on-edit.sh`, `.claude/rules/contract.md`, `docs/architecture.md`,
`tools/check-generated.sh`). A bare `go test ./...` can report a stale pass after editing any of those.

`go test` runs a fuzz target's seeds and nothing more, and no make target fuzzes. The module has two
fuzz targets, both in `internal/textsafe`: `FuzzEscapeLookalikePath` holds the lookalike-row escape to
its guarantees, and `FuzzEscapeControlAndBidi` holds the ordinary-row escape to its own and keeps the
two forms disjoint. Both also check the width bounds `internal/scanner`'s walk charges its byte
budgets by — neither form narrower than the path, the lookalike form never narrower than the ordinary
one, and neither past six times the path's length — and hold `EscapedLookalikeWidth`, the width the
walk actually reads, to the length of the lookalike form it stands for. `go test -fuzz` takes one
target at a time, so to explore beyond their seeds run

```sh
go test -C server -fuzz '^FuzzEscapeLookalikePath$' ./internal/textsafe
go test -C server -fuzz '^FuzzEscapeControlAndBidi$' ./internal/textsafe
```

until interrupted or for a set `-fuzztime`; a failing input lands in that package's
`testdata/fuzz/<target>/`, and every later run replays it. Everything else the fuzzer finds
interesting is kept in the build cache, where `go clean -cache` does not reach it:
`go clean -fuzzcache` does.

## The module-root tests

The `package server_test` files below sit at the module root rather than inside a package, because their
subject is a *repository* artifact rather than any Go code, and this is the only Go module `make
test` runs. Each walks up to the repository root and skips loudly if the module was checked out
without the surrounding repository.

The table is a sample, not the list: it covers the files that guard the contract and the generated
trees. The others follow the same pattern for the add-on and its manifest, the development image and
compose file, the CI, audit and publish workflows, Dependabot, the Makefile, the lint configurations,
the toolchain pins and the remaining scripts, and each one's file comment names what it checks. The
`_helpers_test.go` files hold what several of them share.

| File | Checks |
|---|---|
| `contract_test.go` | The contract describes *this* API: every v1 endpoint present, `operationId`s unique, prose on every node, exactly five unauthenticated operations, list responses resolve to named components. Parses into generic `yaml.Node`s on purpose — typed structs would silently drop the very fields a missing-description check is looking for. |
| `generated_output_test.go` | Drift. Every `operationId` appears in `ServerInterface` and in `schema.ts`'s `operations`, and the generator versions in both banners match what `go.mod` pins. Fully offline; it never runs a generator. |
| `generated_trees_test.go` | The list of generated trees. `.gitattributes`' `<dir>/** linguist-generated=true` lines are the registry; `allow-tracked-source-edits.sh`'s case arms, `format-on-edit.sh`'s skip arm, the `paths:` front matter of `.claude/rules/contract.md` (less `contracts/**`, the trees' source), `.gitignore`'s "Deliberately NOT ignored" block, `docs/architecture.md`'s "Generated code" section and the `trees=(…)` array of `tools/check-generated.sh` must each name the same set, compared in both directions. |
| `generate_script_test.go` | `tools/generate.sh`'s exit contract, by removing each prerequisite in turn from a stubbed `PATH` in a `t.TempDir()` copy. |
| `check_generated_script_test.go` | `tools/check-generated.sh`'s exit contract, run in a throwaway git repository beside a stub `generate.sh`: identical output passes, a changed, added or deleted file in either generated tree fails and is named, a change outside the trees passes, and a failing generator or a missing repository fails closed. |

The presence checks in `generated_output_test.go` are scoped to a single declaration block and
compared as sets **in both directions**. Scoped, because openapi-typescript copies contract prose
into `@description` JSDoc, so a whole-file grep finds `createStreamUrl` inside unrelated
documentation. Both directions, because a *removed* operation leaves a stale method behind that a
one-way check passes.

Byte-for-byte reproducibility is deliberately not checked here, because it means running both
generators. `make check-generated` does that in CI (#36), and `check_generated_script_test.go` pins
its script's contract.

## Design

**`CGO_ENABLED=0`, forced by the Makefile for every `go` invocation but one.** The add-on ships a
static `linux/arm64` binary, which is why SQLite goes through `modernc.org/sqlite` rather than the
cgo driver ([ADR 0003](../docs/decisions/0003-write-the-server-in-go.md)). Forcing the variable
everywhere means an accidental cgo dependency fails on a developer's machine rather than at
cross-compile time. The one exception is `make test-race`, which sets `CGO_ENABLED=1` on that
single recipe line because the race detector needs cgo. It is host-only and deliberately outside
the `make test` gate, so nothing that builds the shipped binary ever sees cgo enabled.

**The server never transcodes** ([ADR 0005](../docs/decisions/0005-direct-play-only.md)). It probes
each file once with `ffprobe`, stores the result, and thereafter reads bytes off the mount and serves
them with range requests. That is what keeps steady-state CPU near idle on a Pi 4 and removes the
codec matrix entirely.

**`internal/` everywhere.** Nothing outside this module can import any of it, which is the point:
the API surface of this repository is the HTTP contract, not a Go package tree.

**The generated tree is committed but never hand-edited.** `internal/api/gen/gen.go` is rewritten in
full by `make generate`. Fix the contract, not the output.

## Not covered here

The package layout and how the packages depend on each other is in
[`internal/README.md`](internal/README.md). The contract those handlers implement is in
[`../contracts/README.md`](../contracts/README.md), and the generators are in
[`../tools/README.md`](../tools/README.md).
