#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no sed or awk in a Bash command.
#
# Both languages can open and write arbitrary files from inside their script
# (sed's `w` and `r`, awk's `>` and `getline <`), so
# permissions.blockReadsOutsideWorkingDirectories cannot vet a sed or awk call
# that is not on its allowlist and turns it into a prompt — `sed -n 120,160p`
# to read a line range did. `sed -i` is a file edit the Edit tool tracks and
# reviews properly. The Read tool reads a line range (offset/limit) and the
# Edit tool makes replacements (replace_all for a rename), so neither program
# is needed.
#
# A match is `sed`, `awk` or `gawk` in command position: at the start of a line
# or after ; & | ( { ` or $(, optionally behind xargs, env, command, exec, nice
# or time. Words such as `used`, `sedan` or `--awk` pass. Before matching,
# every heredoc's delimiter quoting and its body are removed, the same way
# deny-quotes.sh does it, so a commit message line starting with "sed" passes.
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

# A here-string, not `printf | grep -q`: under pipefail the printf that GNU grep -q stops reading
# at its first match dies of SIGPIPE, turning the match into a miss.
if grep -Eq '(^|[;&|({`]|\$\()[[:space:]]*((xargs|env|command|exec|nice|time)[[:space:]]+)?(sed|awk|gawk)([[:space:]]|$)' <<< "$text"; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
    "Do not use sed or awk in Bash: their scripts can read or write any file, so the read block cannot check them. Read line ranges with the Read tool (offset/limit) and make replacements with the Edit tool (replace_all for renames)."
  exit 0
fi

exit 0
