# shellcheck shell=bash
#
# Sourced by the fail-closed hooks whose perl or grep match step decides by exit status (#1098,
# #1102, #1101, #1108).
#
# Such a step exits 0 on a match and 1 on none. Any other status is a step that failed, and read as
# an `if` or `||` condition it would count as "no match" and let the call pass. match_status tells
# the two apart and ends the hook on an error, so lib/fail-closed.sh's EXIT trap denies.
#
# It takes the text itself and pipes it in, rather than having the caller pipe or use a
# here-string: piped into, the function would run in a subshell whose `exit` ends only that
# subshell; and a here-string that bash cannot create its temp file for (disk full) skips the
# command with status 1, which no callee can tell from "no match". Inside the function the pipe
# runs in the hook's own shell and needs no temp file.
#
# INVARIANT: the step must read all of its input (perl -0 does). Then the pipe is never closed
# while printf still writes, so printf cannot fail on it. One that exits early, like `grep -q`,
# leaves printf writing to a closed pipe on a large text: killed by SIGPIPE (141) it ends the hook
# as an error, and with SIGPIPE ignored its status 1 would read as "no match".
#

# match_status runs the command "${@:2}" on the text $1 plus a newline, as `printf '%s\n'` would
# feed it, and returns its status when that is 0 (match) or 1 (no match). On any other status it
# exits the hook with it. It exits rather than returns because `set -e` is off in the `if` and `||`
# contexts every caller uses.
#
#   match_status ax perl -0ne 'exit(/x/ ? 0 : 1)'   # → 0
#   match_status ab perl -0ne 'exit(/x/ ? 0 : 1)'   # → 1
#   match_status ab perl -0ne 'exit 2'              # → hook exits 2 → fail-closed deny
match_status() {
  local status=0
  printf '%s\n' "$1" | "${@:2}" || status=$?
  [ "$status" -le 1 ] || exit "$status"
  return "$status"
}

# grep_all runs grep "$@" on stdin and returns grep's status (0 match, 1 none, 2 or more an error),
# discarding its output, so it is the grep step to hand match_status. It reads all of its input,
# which grep -q does not, and neither does a grep whose output is /dev/null: GNU grep detects that
# and stops at the first match, -c included. So the count goes to a command substitution, a pipe.
#
#   match_status ax grep_all -E 'x'   # → 0
#   match_status ab grep_all -E 'x'   # → 1
#   match_status ab grep_all -E '('   # → grep exits 2 → hook exits 2 → fail-closed deny
grep_all() {
  # Declared apart: `local count=$(…)` would return local's 0 rather than grep's status.
  local count
  # shellcheck disable=SC2034  # the count is only drained; the status is the answer
  count=$(grep -c "$@")
}
