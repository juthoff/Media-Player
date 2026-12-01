# shellcheck shell=bash
#
# Sourced by every PreToolUse hook that can deny or ask — makes the hook fail closed.
#
# Claude Code treats a hook that exits non-zero (other than 2) as a non-blocking error: the call goes
# on to the normal permission flow as if the hook had not run, so a broken jq or perl would turn a
# deny into a prompt. Sourcing this file right after the hook's `set` line installs an EXIT trap that
# turns any non-zero exit into a deny, printed with printf because jq may be the thing that failed.
#
# EXIT rather than ERR: an ERR trap is not inherited by functions without `set -E`, so a jq failure
# inside a hook's deny()/decide() would still fail open, and `set -E` would also run the trap inside
# `$(…)`, where the deny JSON would become the captured value. ERR also misses a `set -u` abort. An
# EXIT trap fires on every non-zero end of the hook's own shell and is not carried into command
# substitutions. The hook must run under `set -e` (and pipefail) for a failing step to end it.
#
# A trap cannot help when Claude Code kills the hook at its settings.json timeout: that is a
# non-blocking error too, and SIGKILL runs no trap (#923), so a hanging `gh pr checks` or a command
# padded to slow the per-token loops would pass silently. So, once the trap is set, the hook runs
# itself again as a child of lib/deadline.pl, which kills it at a deadline below the timeout and
# denies. The deadline is the argument the hook sources this file with (`. …/lib/fail-closed.sh 25`),
# else 4 s for the usual 5 s timeout. It is an argument, not a variable, so nothing in the
# environment can raise it (#927); Claude Code runs hooks with no arguments, so without one `$1` is
# empty. test/lint-deadlines.pl keeps it below the hook's settings.json timeout, and lib/deadline.pl
# lets the tests' HOOK_DEADLINE_SECONDS only lower it. The wrapper runs as a child, not through
# `exec`, so that this shell keeps its trap: a missing perl or a wrapper that does not compile exits
# non-zero and is denied here. Its own answer is forwarded as is, then this shell
# exits 0. The wrapped copy runs on only when HOOK_DEADLINE_WRAPPER_PID equals $PPID (the
# wrapper's pid) and `ps` shows that parent running this lib/deadline.pl; a launcher that exports
# its own pid and starts the hook as its child fails the second check, so the hook is still wrapped
# (#929). This stops a stray or naively inherited HOOK_DEADLINE_WRAPPER_PID, not someone who
# controls the whole environment: PATH, BASH_ENV or PERL5OPT already run their code inside every
# hook.
#
# INVARIANT: source this before the hook reads stdin. The wrapped copy reads the hook input from
# the same stdin, and everything above the source line runs twice.
#

# fail_closed is the EXIT trap. With exit status 0 it does nothing, so a hook's own decision or
# silent pass stands; otherwise it prints a PreToolUse deny naming the hook and the status, and
# exits 0 so Claude Code reads the deny.
#
#   . "$(dirname "$0")/lib/fail-closed.sh"      # 4 s deadline; → jq exits 1 → {"hookSpecificOutput":{…"deny"…}}
fail_closed() {
  local status=$?
  [ "$status" -eq 0 ] && return 0
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s could not check this call (it exited %s: jq, perl or another step failed), so it is refused rather than let through to a prompt."}}' \
    "${0##*/}" "$status"
  exit 0
}

trap fail_closed EXIT

# The same string the outer copy runs the wrapper by, so the wrapped copy can recognise it in its
# parent's command line: deadline.pl execs the hook by the same "$0", so dirname yields the same path.
_fail_closed_wrapper="$(dirname "${BASH_SOURCE[0]}")/deadline.pl"
_fail_closed_wrapped=
if [ "${HOOK_DEADLINE_WRAPPER_PID:-}" = "$PPID" ]; then
  # The parent must also be this deadline.pl (#929), whose argv (through the env shebang) is
  # `perl <wrapper> <seconds> <hook>`. -ww: BSD ps would otherwise cut args at the terminal width.
  # A failing ps ends the hook here (a deny by the trap), never reads as "not wrapped": wrapping
  # again on every failure could recurse without end.
  _fail_closed_parent=$(ps -ww -o args= -p "$PPID") || exit
  # Drop argv[0] (perl, under whatever name or path), then require the wrapper path as a whole word.
  case "${_fail_closed_parent#* }" in
    "$_fail_closed_wrapper "*) _fail_closed_wrapped=1 ;;
  esac
fi
if [ -z "$_fail_closed_wrapped" ]; then
  # test/lint-deadlines.pl reads the default deadline from the next line; keep it the only default
  # of the first argument in this file.
  "$_fail_closed_wrapper" "${1:-4}" "$0" || exit
  exit 0
fi
