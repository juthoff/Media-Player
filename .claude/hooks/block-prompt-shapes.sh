#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — refuse command shapes that always end in a permission prompt.
#
# With blockReadsOutsideWorkingDirectories on, Claude Code asks a human about any command whose
# file access it can't read from the argv — even when an allow rule matches. In auto mode that
# stalls the session. sed scripts, awk programs, redirects into files, tee, find -exec/-delete and
# nvm all have that shape, and each has a prompt-free replacement (Edit/Write, Read/Grep, rg, cut,
# jq). Denying them here, with that replacement as the reason, lets the model retry at once.
# The rules live in lib/prompt-shape-check.pl; `source` is refused by block-inline-code.sh.
#
# Deny only; never allows. Project hooks also fire for subagent tool calls.
#
set -euo pipefail
set -f

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

lib="$(dirname "$0")/lib"
reason=$(printf '%s\n' "$cmd" | "$lib/strip-shell-text.pl" --heredoc-only | "$lib/prompt-shape-check.pl")

if [ -n "$reason" ]; then
  jq -cn --arg reason "$reason" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
fi

exit 0
