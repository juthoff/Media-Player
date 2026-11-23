#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no bare parenthesis in an argument, no stripped-glob --include.
#
# deny-quotes.sh refuses `'writeEscapes('` and deny-globs.sh refuses `--include=*.go`, so the model
# wrote `grep -e writeEscapes(` and `--include=.go` instead. The first is a shell syntax error: the
# parser stops at the `(` and permissions.blockReadsOutsideWorkingDirectories asks about a command
# that would not run. The second runs but matches nothing. Denying both here turns a prompt into an
# instant refusal that names the form that works (`.` or `\(` in a pattern, `rg -t go` for a type).
# The rules live in lib/paren-check.pl.
#
# Fails closed through lib/fail-closed.sh: if jq or perl cannot run, it denies.
#
# Deny only; never allows. Project hooks also fire for subagent tool calls.
#
set -euo pipefail
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

lib="$(dirname "$0")/lib"
reason=$(printf '%s\n' "$cmd" | "$lib/strip-shell-text.pl" --heredoc-only | "$lib/paren-check.pl")

if [ -n "$reason" ]; then
  jq -cn --arg reason "$reason" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
fi

exit 0
