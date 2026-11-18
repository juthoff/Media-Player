#!/usr/bin/env bash
#
# PreToolUse(Edit|Write) hook — auto-allow edits to git-tracked source files.
#
# Emits a PreToolUse "allow" decision when the target is a source or config file
# this repo owns AND is ALREADY tracked by git, so editing existing sources never
# prompts. Untracked/new files and unrecognized file types fall through to the
# normal permission flow (this hook stays silent for them — it only ever allows,
# never denies).
#
# Covered types match the languages in the repo: Go (server), TypeScript/React
# (web PWA), Swift (optional iOS client), SQL (migrations), YAML (the OpenAPI
# contract, the Home Assistant add-on config, docker-compose), Markdown (docs and
# ADRs), plus Makefile and Dockerfile.
#
# Deliberately NOT auto-allowed, so an accidental edit still prompts:
#   - generated trees (server/internal/api/gen/**,
#     packages/api-client/src/generated/**), which are rewritten by
#     `make generate` and must never be hand-edited. Note the api-client pattern
#     covers only the generated subdirectory: that package's package.json,
#     tsconfig.json, src/index.ts and README.md are hand-maintained and cannot be
#     generated from the contract.
#   - go.sum and package-lock.json, which are tool-maintained
#
set -euo pipefail

file=$(jq -r '.tool_input.file_path // empty')
[ -z "$file" ] && exit 0

base=$(basename -- "$file")

# Recognized source/config types.
case "$file" in
  *.go|*.ts|*.tsx|*.js|*.jsx|*.swift|*.sql|*.yaml|*.yml|*.md|*.json|*.mod) ;;
  *)
    case "$base" in
      Makefile|makefile|Dockerfile|Dockerfile.*|.editorconfig|.gitignore) ;;
      *) exit 0 ;;
    esac
    ;;
esac

# Tool-maintained lockfiles: let the normal permission flow handle them.
case "$base" in
  go.sum|package-lock.json) exit 0 ;;
esac

# Generated trees are never hand-edited — don't smooth the path to doing so.
#
# .gitattributes (linguist-generated=true) is the registry of generated trees;
# these arms, format-on-edit.sh's skip arm, .claude/rules/contract.md's paths:,
# .gitignore's "Deliberately NOT ignored" block and docs/architecture.md must
# name exactly the trees it does, and
# server/generated_trees_test.go fails when one of them drifts. Keep each arm in
# the `*/<dir>/*|<dir>/*) exit 0 ;;` shape that test parses.
case "$file" in
  */server/internal/api/gen/*|server/internal/api/gen/*) exit 0 ;;
  */packages/api-client/src/generated/*|packages/api-client/src/generated/*) exit 0 ;;
esac

# Must already be tracked by git. Run inside the project so relative/absolute
# paths resolve against this repo.
cd "${CLAUDE_PROJECT_DIR:-.}" || exit 0
if git ls-files --error-unmatch -- "$file" >/dev/null 2>&1; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"Git-tracked source file — auto-allowed."}}'
fi

exit 0
