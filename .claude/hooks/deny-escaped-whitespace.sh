#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no backslash-escaped whitespace in a Bash command.
#
# deny-quotes.sh refuses quote characters, and the obvious way around it for a
# pattern with a space in it — `grep -n func\ beatsClaim` — is exactly what
# permissions.blockReadsOutsideWorkingDirectories cannot analyze: it reports
# "Contains backslash-escaped whitespace" and turns the call into a prompt.
# Matching the space with `.` (`func.beatsClaim`), passing one `-e` per term,
# or feeding patterns that need real spaces through a heredoc
# (`grep -f - <file> <<'EOF'`) does the same job in a form the check can read.
#
# Before matching, every heredoc's delimiter quoting and its body are removed,
# the same way deny-quotes.sh does it, so whitespace in a commit message passes.
#
# What remains is denied on either of:
#   1. A backslash followed by a space or a tab. An escaped backslash (`\\`)
#      followed by a real space is not an escape of the space and passes.
#   2. A backslash-newline glued to the word before it (`func\` at the end of a
#      line), which splices the next line into that word. An ordinary line
#      continuation — whitespace, then `\`, then the newline — passes.
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# Drop every heredoc body and its delimiter quoting, keeping the rest of the
# operator's line, across line breaks.
text=$(printf '%s\n' "$cmd" | perl -0pe '
  s/(?<!<)<<(-?)\s*(["\x27]?)(\w+)\2([^\n]*\n).*?^\t*\3$/<<$1$3$4/gms;
')

# An odd run of backslashes before a blank escapes it; one glued to a word
# before a newline splices lines inside that word. Exit 1 means no match; any other non-zero
# status is a perl that failed (#1098), which as an `if` condition would read as no match and
# pass, so it ends the hook here and the fail-closed trap denies.
match=0
printf '%s\n' "$text" | perl -0ne '
  exit((/(?<!\\)(?:\\\\)*\\[ \t]/ || /(?<![\s\\])\\\n/) ? 0 : 1);
' || match=$?
case "$match" in
  0) ;;
  1) exit 0 ;;
  *) exit "$match" ;;
esac

printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
  "Do not escape whitespace in Bash: the read block cannot analyze it. Match a space with . (func.beatsClaim), pass one -e per term, or put patterns that need spaces in a quoted-delimiter heredoc with grep -f - <file> <<'EOF'."
exit 0
