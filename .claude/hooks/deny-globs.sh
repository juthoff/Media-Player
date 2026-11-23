#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no glob characters in a Bash command.
#
# An unquoted `*`, `?` or `[` is a pattern the shell may expand into file names
# before the command ever runs, so permissions.blockReadsOutsideWorkingDirectories
# cannot know what the command will read: `find -name .golangci*`,
# `grep --include=*.go` and `grep -E [[:space:]]0$` all became prompts. With
# deny-quotes.sh refusing quotes there is no way to make such an argument
# literal, so the argument has to go: name files literally, search a directory
# with `grep -r` and no `--include`, use `.` or repeated `-e` in regexes, pass
# `gh api` parameters as `-X GET -f key=value` rather than a `?query`, and read
# `--json` output whole rather than through a `--jq` filter.
#
# Before matching, every heredoc's delimiter quoting and its body are removed,
# the same way deny-quotes.sh does it, so a `*` in a commit message passes. The
# special parameters `$?`, `$*` and `$#` are not globs and pass too, which keeps
# `echo exit=$?` working.
#
# What remains is denied if it contains `*`, `?` or `[`, wherever it sits —
# backslash-escaped ones included, since the check does not credit the escape.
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
# operator's line, across line breaks; then the special parameters.
text=$(printf '%s\n' "$cmd" | perl -0pe '
  s/(?<!<)<<(-?)\s*(["\x27]?)(\w+)\2([^\n]*\n).*?^\t*\3$/<<$1$3$4/gms;
  s/\$[?*#]//g;
')

# A here-string, not `printf | grep -q`: under pipefail the printf that GNU grep -q stops reading
# at its first match dies of SIGPIPE, turning the match into a miss.
if grep -q '[*?[]' <<< "$text"; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
    "Do not use glob characters (* ? [) in Bash: the shell may expand them before the command runs, so the read block cannot check it. Name files literally, search a directory with grep -r and no --include, use . or repeated -e in regexes, pass gh api parameters as -X GET -f key=value, and read --json output without --jq."
  exit 0
fi

exit 0
