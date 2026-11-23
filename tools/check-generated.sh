#!/usr/bin/env bash
#
# Proves the committed generated trees are exactly what contracts/openapi.yaml
# produces: regenerates them with tools/generate.sh, then fails if git sees any
# difference under server/internal/api/gen or packages/api-client/src/generated.
#
# Invoked by `make check-generated`, which CI runs on every push and pull
# request (#36). server/generated_output_test.go covers the cheap, offline half
# of the drift problem; this is the byte-for-byte half, and it needs the same
# prerequisites `make generate` does (go, and `npm ci` for openapi-typescript).
#
# It empties and rewrites the trees in place, which is why it is not part of
# `make test`: on a checkout whose trees match, that changes nothing; on one
# whose trees drifted, it leaves the regenerated output behind to commit. If the
# generator fails, the trees are left emptied; `make generate` restores them.
#
# `git status --porcelain` rather than `git diff --exit-code`: a diff of the
# working tree against the index misses a file the generator newly writes,
# because that file is untracked. Status also reports staged changes, so on a
# developer's machine regenerated output that is staged but not yet committed
# still fails — the check compares against what is committed.
#
# Exit contract:
#   0  the regenerated trees match what is committed
#   1  they differ, the paths and the diff are on stderr; or there is no
#      contracts/openapi.yaml to check them against; or the root is not a git
#      work tree's top, or a tree's path runs through a symlink
#   *  the generator failed (its own status), or a later git command failed
#      (a directory that is not a repository already ends at status 1 above)
#
set -euo pipefail

# Resolved from the script's own location, like generate.sh, so the check runs
# the same however it was invoked.
repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)

# The trees tools/generate.sh writes. server/generated_trees_test.go keeps the
# repository's other lists of these trees in step; this script is not one of
# them, so a new tree has to be added here by hand.
trees=(server/internal/api/gen packages/api-client/src/generated)

# generate.sh treats a missing contract as nothing to do and exits 0, which
# here would read as matching trees without anything having been regenerated.
if [ ! -f "$repo_root/contracts/openapi.yaml" ]; then
  echo "check-generated: no contracts/openapi.yaml — nothing to check the generated trees against." >&2
  exit 1
fi

# Each generator overwrites only the file it names and never prunes, so a
# stale or hand-added file committed inside a tree would survive regeneration
# and pass. Emptying the trees first makes such a file show up as deleted. The
# trees hold only generated output (never hand-edited), so nothing is lost
# that `make generate` does not write back.
#
# Before anything is deleted, the root must be the top of a git work tree and
# no component of a tree's path may be a symlink: rm -rf resolves intermediate
# links, so a linked packages/api-client/src would empty a directory outside
# the repository.
if [ "$(git -C "$repo_root" rev-parse --show-toplevel)" != "$(cd -P -- "$repo_root" && pwd -P)" ]; then
  echo "check-generated: $repo_root is not the top of a git work tree; refusing to empty the generated trees." >&2
  exit 1
fi
for tree in "${trees[@]}"; do
  path=$repo_root
  IFS=/ read -ra parts <<<"$tree"
  for part in "${parts[@]}"; do
    path=$path/$part
    if [ -L "$path" ]; then
      echo "check-generated: $path is a symlink; refusing to empty $tree through it." >&2
      exit 1
    fi
  done
done
for tree in "${trees[@]}"; do
  rm -rf -- "${repo_root:?}/$tree"
  mkdir -p -- "$repo_root/$tree"
done

bash "$repo_root/tools/generate.sh"

# Captured first so a failing git (not a repository) ends the script through
# set -e instead of reading as an empty, matching status.
changes=$(git -C "$repo_root" status --porcelain --untracked-files=all -- "${trees[@]}")

if [ -z "$changes" ]; then
  echo "check-generated: generated trees match the contract"
  exit 0
fi

{
  echo "check-generated: the committed generated trees do not match contracts/openapi.yaml:"
  echo "$changes"
  echo
  git -C "$repo_root" --no-pager diff HEAD -- "${trees[@]}"
  echo
  echo "Run 'make generate' and commit the regenerated trees with the contract."
} >&2
exit 1
