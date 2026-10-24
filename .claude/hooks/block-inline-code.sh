#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — refuse inline code that no other hook can check.
#
# The other Bash guards drop quoted text before they look, so `node -e '…'`, `python3 -c "…"`,
# `perl -pi -e`, `bash -c`, `curl … | sh`, `python3 - <<'EOF'`, eval and source would carry
# loops, path variables and temp paths past them. Code must come from a file instead: written
# with the Write tool into a listed temp subdir (so scratch-script-guard.sh checks it) and run by
# its literal path. Here awk and sed are only refused for their exec/write features; that they
# prompt at all is block-prompt-shapes.sh's business. The rules live in lib/inline-code-check.pl.
#
# Fails closed: if jq or perl cannot run, the ERR trap denies instead of exiting non-zero, which
# Claude Code would treat as a non-blocking error and let the call through to a prompt.
#
# Deny only; never allows. Project hooks also fire for subagent tool calls.
#
set -euo pipefail
set -f

trap 'printf %s "{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"deny\",\"permissionDecisionReason\":\"block-inline-code.sh could not check this command (jq or perl failed), so it is refused rather than let through to a prompt.\"}}"; exit 0' ERR

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

lib="$(dirname "$0")/lib"
reason=$(printf '%s\n' "$cmd" | "$lib/strip-shell-text.pl" --heredoc-only | "$lib/inline-code-check.pl")

if [ -n "$reason" ]; then
  jq -cn --arg reason "$reason" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
fi

exit 0
