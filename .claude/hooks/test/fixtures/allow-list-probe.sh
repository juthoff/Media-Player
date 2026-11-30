#!/usr/bin/env bash
#
# Drives lib/allow-list.sh against fixtures/allow-last-refused.allow instead of the real
# .claude/tmp-subdirs.allow (#925). The lib fixes ALLOW_LIST_FILE to its own location when it is
# sourced, so no hook can be pointed at a fixture list; this probe sources the real lib, then
# replaces that one global, and answers like a PreToolUse hook: "allow" when .tool_input.file_path
# lies in a relative entry (is_listed_project), nothing otherwise. A case names it as
# "hook":"test/fixtures/allow-list-probe" with "launch":"bash", so the file needs no exec bit. It
# is a probe, not a hook: it sources no fail-closed.sh, so a crash prints no decision and reads as
# "pass", which is the answer the allow cases rule out.
#
#   {"tool_input":{"file_path":"TMP_PREFIX/listed-dir/a.txt"}}   → allow
#   {"tool_input":{"file_path":"TMP_PREFIX/unlisted/a.txt"}}     → nothing
set -uo pipefail
here="$(dirname "$0")"
# shellcheck source=../../lib/allow-list.sh
. "$here/../../lib/allow-list.sh"
ALLOW_LIST_FILE="$here/allow-last-refused.allow"

path=$(jq -r '.tool_input.file_path // empty')
if is_listed_project "$path"; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}'
fi
exit 0
