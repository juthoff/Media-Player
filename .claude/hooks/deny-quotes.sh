#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no quote characters in a Bash command.
#
# A quoted string is where a command hides what it really does: an inline
# `bash -c '…'`, `python -c "…"` or `perl -e '…'` program, an awk or sed script,
# or an argument whose spaces and metacharacters only the shell's quote rules
# make sense of. The permission rules and the sibling hooks read the command
# without running it and do not parse quoting (deny-cd.sh and
# deny-variables-and-loops.sh both say so), and a reviewer reading the
# transcript has to do the same. Unquoted literal arguments, one command per
# item, or the Read/Grep/Glob/Edit/Write tools do the same job in plain sight.
#
# Heredocs are the escape hatch for text that needs spaces or newlines, such as
# a commit message passed as `git commit -F - <<'EOF'`. Before matching, every
# heredoc's delimiter quoting and its body are removed — quoted (`<<'EOF'`,
# `<<"EOF"`) and unquoted (`<<EOF`, `<<-EOF`) alike — keeping the rest of the
# operator's line, so a quote in a heredoc body passes and one after it does
# not. Here-strings (`<<<`) are not heredocs and get no exemption.
#
# What remains is denied if it contains a single quote (') or a double
# quote ("), wherever it sits. Backslash-escaped quotes are denied too.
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
if grep -q "[\"']" <<< "$text"; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
    "Do not use quotes in Bash commands. Pass literal unquoted arguments, put text with spaces or newlines in a quoted-delimiter heredoc (<<'EOF'), or use the Read/Grep/Glob/Edit/Write tools."
  exit 0
fi

exit 0
