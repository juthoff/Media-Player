#!/usr/bin/env bash
#
# Regenerates every client from contracts/openapi.yaml — the Go server types
# under server/internal/api/gen, the TypeScript client in packages/api-client,
# and (later) the Swift client in ios.
#
# Invoked by `make generate`. The generated output is committed, so run this and
# commit its result together with the contract change that produced it. The
# generated trees are never hand-edited; anything written there is overwritten
# on the next run.
#
# The generators themselves are wired up in issue #3. Until then this script
# exists so `make generate` is a real target rather than a promise, and so the
# contract-first workflow has one entrypoint that never moves.
#
# Exit contract: 0 while there is no contract to generate from, 1 once one
# exists but the generators do not, so a contract change cannot ship without
# the client updates that belong with it.
#
set -euo pipefail

# Resolved from the script's own location rather than $PWD, so `make generate`
# behaves the same however it was invoked.
repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
contract="$repo_root/contracts/openapi.yaml"

# No contract yet. `make generate` has to stay runnable on a fresh scaffold, so
# absence is success — only the half-wired state below is an error.
if [ ! -f "$contract" ]; then
  echo "generate: no contract at contracts/openapi.yaml yet — nothing to generate."
  exit 0
fi

# The contract landed but the generators have not. Fail loudly rather than
# report success: a silent no-op here would let a contract change ship without
# the client updates that are supposed to accompany it.
echo "generate: found $contract, but no generator is wired up yet." >&2
echo "generate: oapi-codegen, openapi-typescript and swift-openapi-generator are added in issue #3." >&2
exit 1
