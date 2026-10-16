# Working in this repository

A self-hosted media server: a Go service that indexes and range-serves a video library, and a React
PWA that plays it back. [`README.md`](README.md) is canonical for what it is and why it is shaped
that way; [`docs/architecture.md`](docs/architecture.md) is the map of what lives where.

Read the `README.md` of whichever directory you are working in before you change anything in it.
Each one covers that directory's purpose, mechanics and design.

## Documentation

**Every directory carries a `README.md`** covering its purpose, its mechanics and its design.
Creating a directory means writing its README in the same commit — not as a follow-up. The full
convention, its required sections and the exceptions to it are in
[`docs/README.md`](docs/README.md).

Code documentation is separate and stricter: every declaration is documented, exported and
unexported alike. That standard lives in [`.claude/agents/doc-author.md`](.claude/agents/doc-author.md).

## Generated code

`contracts/openapi.yaml` is the only place the API is defined. Two trees are generated from it,
committed, and **never hand-edited**:

- `server/internal/api/gen/`
- `packages/api-client/src/generated/`

Change an endpoint by editing the contract, running `make generate`, and committing the contract
and both regenerated trees together.

## Build

`make` with no arguments lists every target. Two toolchains, one entrypoint — no recipe ever changes
directory, so Go runs as `go -C server` and npm from the root with `--workspaces`.

`CGO_ENABLED=0` is forced for every Go invocation but one: the add-on ships a static `linux/arm64`
binary, so SQLite goes through `modernc.org/sqlite` and a cgo dependency must fail here rather than
at cross-compile time. `make test-race` is the sole exception, opting cgo back in on a host-only
basis so `go test -race` can run at all.

`make generate` needs `npm ci` to have run first — the TypeScript generator is a workspace
devDependency, not something the script installs.

Bash commands use no shell variables, no loops and no quotes — literal paths and values, one call
per item, a heredoc for text with spaces or newlines, or the Read/Grep/Glob tools.
`.claude/hooks/deny-variables-and-loops.sh` and `.claude/hooks/deny-quotes.sh` enforce it.
`permissions.blockReadsOutsideWorkingDirectories` prompts on any command it cannot analyze, so
there is also no backslash-escaped whitespace, no glob character (`*`, `?`, `[`), no `sed` or `awk`,
no path outside the repository or the scratchpad, and no `{` followed by a quote outside a
quoted-delimiter heredoc — JSON goes in `<<'EOF'`. A search is
`grep -n -e word -e two.words <literal paths>`, with `.` standing in for a space; a line range is
the Read tool with an offset; a rename is the Edit tool; module source is `go -C server doc`.
`deny-escaped-whitespace.sh`, `deny-globs.sh`, `deny-sed-awk.sh`, `deny-outside-paths.sh` and
`deny-brace-quote.sh` enforce that.

## Status

The library is indexed, served, playable and behind a credential. On top of the build tooling, the
contract, the two generated trees and the docs, `server/` reads its configuration, migrates a
SQLite index and answers the contract's metadata operations; `config/`, `library/`, `storage/`,
`api/`, `scanner/`, `streaming/` and `auth/` are real, `media/` probes a file with `ffprobe` and
rules on whether it can be direct-played and grabs the frame a scan caches as that title's
thumbnail, and `naming/` turns paths into titles, seasons and episode numbers. `streaming/` signs
expiring stream URLs and range-serves the files behind them. `auth/` runs the device-token pairing
lifecycle the contract specifies — two codes, an approval behind the admin token, one issuance,
and revocation — and stores every token and code as a hash; `api/` refuses any request that does
not carry what its route requires, with five operations deliberately exempt. A scan caches one
frame per title on the server's own disk, under a name derived from the file, so a rescan of a
library nothing has touched regenerates none of them and a clean scan of every root sweeps the
frames nothing points at any more. `getImage` serves those cached frames back, unauthenticated per
ADR 0010's settled auth question — the content-addressed id itself is the capability — `webui/` and
all of `web/src` are still empty, and the directory READMEs describe what each path is *for*, which
is not always what it currently contains.
