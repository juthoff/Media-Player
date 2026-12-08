#!/usr/bin/env bash
#
# Regenerates every client from contracts/openapi.yaml — the Go server types and
# handler interfaces under server/internal/api/gen, and the TypeScript types in
# packages/api-client/src/generated.
#
# Invoked by `make generate`. The generated output is committed, so run this and
# commit its result together with the contract change that produced it. The
# generated trees are never hand-edited; anything written there is overwritten on
# the next run.
#
# There is no Swift step. swift-openapi-generator is a SwiftPM build plugin: it
# generates into .build/ at compile time and commits nothing, so there is no ios/
# tree for this script to write. See ios/README.md.
#
# Generator versions are pinned where each toolchain can verify them — the `tool`
# directive in server/go.mod for oapi-codegen, devDependencies in
# packages/api-client/package.json for openapi-typescript — rather than here.
#
# Exit contract:
#   0  both generators ran and rewrote their trees
#   1  there is no contract to generate from, a prerequisite is missing, or a
#      generator failed
#
set -euo pipefail

# Resolved from the script's own location rather than $PWD, so `make generate`
# behaves the same however it was invoked.
repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
cd "$repo_root"

contract="contracts/openapi.yaml"

# The contract and both generated trees are committed, so a checkout without the
# contract is broken and reporting success would hide it. tools/check-generated.sh
# relies on this failure rather than looking for the contract itself.
if [ ! -f "$contract" ]; then
  echo "generate: $contract is missing — there is nothing to generate from." >&2
  exit 1
fi

# Both generators are checked before either one runs. Each rewrites a whole tree,
# so discovering the second prerequisite is missing after the first has already
# written would leave the Go types regenerated against a contract the TypeScript
# types no longer match — a half-updated pair is worse than an untouched one.
missing=()
command -v go >/dev/null 2>&1 \
  || missing+=("go — install it from https://go.dev/dl/")
command -v npm >/dev/null 2>&1 \
  || missing+=("npm — install Node from https://nodejs.org/")
# npm workspaces hoist packages/api-client's devDependency to the root bin, which
# is why this probes here rather than in packages/api-client/node_modules.
[ -x node_modules/.bin/openapi-typescript ] \
  || missing+=("node_modules — run 'npm ci' from the repository root")

if [ ${#missing[@]} -ne 0 ]; then
  echo "generate: cannot run, missing prerequisites:" >&2
  printf '  - %s\n' "${missing[@]}" >&2
  exit 1
fi

# Go: request/response types and handler interfaces.
#
# `go tool` builds oapi-codegen from the version pinned by the `tool` directive in
# server/go.mod, so nothing has to be installed globally and no generator binary
# is vendored — tools/check-binaries.sh would reject one.
#
# -C server because the `tool` directive lives in server/go.mod and the repository
# root is not a Go module. It has to stay in first position: cmd/go only honours
# -C there, and written after the tool name it is passed to oapi-codegen instead.
#
# -o is absolute because -C makes server/ the working directory, which is also
# why tools/oapi-codegen.yaml deliberately carries no `output:` key. oapi-codegen
# creates the parent directory itself.
echo "generate: oapi-codegen -> server/internal/api/gen/gen.go"
go tool -C server oapi-codegen \
  -config "$repo_root/tools/oapi-codegen.yaml" \
  -o "$repo_root/server/internal/api/gen/gen.go" \
  "$repo_root/$contract"

# TypeScript: the types the PWA consumes.
#
# Delegated to the workspace's own `generate` script so the flags live next to the
# dependency that implements them and a developer can reproduce the run from
# packages/api-client alone.
echo "generate: openapi-typescript -> packages/api-client/src/generated/schema.ts"
npm run generate --workspace=@media-player/api-client --silent
