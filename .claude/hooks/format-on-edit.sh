#!/usr/bin/env bash
#
# PostToolUse(Edit|Write) hook — format the file that was just edited.
#
# Runs the repo's formatter on the one file the tool wrote, so a hand edit never leaves a file
# that `make fmt-check` (gofmt) or the web workspaces' prettier would reject:
#   .go                                     gofmt -w
#   .ts .tsx .css .json under web/ or       node_modules/.bin/prettier --write — only when that
#   packages/                               binary exists (npm ci has run); otherwise skipped
# prettier is pinned in the root package.json and configured by the root .prettierrc.json, the
# same pair `make lint-web` checks against. Markdown is not formatted: .prettierignore leaves it to
# its authors, and this list matches. Generated trees (server/internal/api/gen/,
# packages/api-client/src/generated/) are left alone: they are rewritten by `make generate` and
# must never be touched by hand or by this hook.
#
# Never prints a decision and never fails: a formatter error must not undo or block the edit.
#
set -uo pipefail

input=$(cat)
file=$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty')
[ -n "$file" ] || exit 0

root="${CLAUDE_PROJECT_DIR:-.}"
case "$file" in
  /*) ;;
  *) file="$root/$file" ;;
esac
[ -f "$file" ] || exit 0

# .gitattributes (linguist-generated=true) is the registry of generated trees;
# server/generated_trees_test.go fails when this arm names a different set. Keep
# it one line of `*/<dir>/*` alternatives ending `) exit 0 ;;`, the shape that
# test parses.
case "$file" in
  */server/internal/api/gen/*|*/packages/api-client/src/generated/*) exit 0 ;;
esac

case "$file" in
  *.go)
    command -v gofmt >/dev/null 2>&1 && gofmt -w "$file" >/dev/null 2>&1
    ;;
  */web/*.ts|*/web/*.tsx|*/web/*.css|*/web/*.json|\
  */packages/*.ts|*/packages/*.tsx|*/packages/*.css|*/packages/*.json)
    # A case pattern's * crosses /, so the patterns above also match nested
    # dependency files such as web/node_modules/x/package.json.
    case "$file" in */node_modules/*) exit 0 ;; esac
    # --ignore-path: Prettier reads .prettierignore only from its cwd, which a
    # hook does not control, so build output is skipped only when named here.
    if [ -x "$root/node_modules/.bin/prettier" ]; then
      "$root/node_modules/.bin/prettier" --log-level silent \
        --ignore-path "$root/.prettierignore" --write "$file" >/dev/null 2>&1
    fi
    ;;
esac

exit 0
