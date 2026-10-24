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
# Fails closed: if jq or perl cannot run, the ERR trap denies instead of exiting non-zero, which
# Claude Code would treat as a non-blocking error and let the call through to a prompt.
#
# Deny only; never allows. Project hooks also fire for subagent tool calls.
#
set -euo pipefail
set -f

trap 'printf %s "{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"deny\",\"permissionDecisionReason\":\"deny-bare-parens.sh could not check this command (jq or perl failed), so it is refused rather than let through to a prompt.\"}}"; exit 0' ERR

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

lib="$(dirname "$0")/lib"
reason=$(printf '%s\n' "$cmd" | "$lib/strip-shell-text.pl" --heredoc-only | "$lib/paren-check.pl")

if [ -n "$reason" ]; then
  jq -cn --arg reason "$reason" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
fi

exit 0
