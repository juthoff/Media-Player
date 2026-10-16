#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no `{` followed by a quote outside a quoted heredoc.
#
# Claude Code's own command analyzer reads `{"` or `{'` as possible brace-
# expansion obfuscation, and under permissions.blockReadsOutsideWorkingDirectories
# a command it cannot analyze asks the person. JSON fed to a hook test through an
# unquoted heredoc (`<<EOF` then `{"stop_hook_active":false}`) prompted every
# time: deny-quotes.sh exempts heredoc bodies, so nothing stopped it first.
#
# A quoted-delimiter heredoc (`<<'EOF'`, `<<"EOF"`) is never expanded by the
# shell, so its body is literal and is removed before matching, keeping the rest
# of the operator's line, the same way deny-quotes.sh does it. An unquoted
# heredoc (`<<EOF`, `<<-EOF`) is expanded, so its body is kept and checked.
#
# What remains is denied if it contains `{` immediately followed by `"` or `'`.
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# Drop the body and delimiter quoting of every quoted-delimiter heredoc, keeping
# the rest of the operator's line, across line breaks.
text=$(printf '%s\n' "$cmd" | perl -0pe '
  s/(?<!<)<<(-?)\s*(["\x27])(\w+)\2([^\n]*\n).*?^\t*\3$/<<$1$3$4/gms;
')

if printf '%s\n' "$text" | grep -q "{[\"']"; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
    "A { followed by a quote in an unquoted heredoc or in the command reads as brace-expansion obfuscation to the permission checker, which then prompts. Put JSON or other literal text in a quoted-delimiter heredoc (<<'EOF'), or Write it to a scratchpad file and redirect it in with <."
  exit 0
fi

exit 0
