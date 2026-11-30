#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no `{` followed by a quote anywhere in the command.
#
# Claude Code's own command analyzer reads `{"` or `{'` as possible brace-
# expansion obfuscation, and under permissions.blockReadsOutsideWorkingDirectories
# a command it cannot analyze asks the person. JSON fed to a hook test through a
# heredoc (`{"tool_name":"Bash",…}`) prompted every time, and it made no
# difference whether the delimiter was quoted: the analyzer does not exempt a
# `<<'EOF'` body, so this hook does not either. deny-quotes.sh exempts heredoc
# bodies, so nothing else stops it first.
#
# The whole command, heredoc bodies included, is denied if it contains `{`
# immediately followed by `"` or `'`. JSON goes into a file in the session
# scratchpad with the Write tool and is redirected in with `<`.
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/match-status.sh
. "$(dirname "$0")/lib/match-status.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

if match_status "$cmd" grep_all "{[\"']"; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
    "A { followed by a quote reads as brace-expansion obfuscation to the permission checker, which then prompts, heredoc bodies included. Write the JSON or other literal text to a file in the session scratchpad with the Write tool and redirect it in with <."
  exit 0
fi

exit 0
