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

# fail_closed is the EXIT trap. With exit status 0 it does nothing, so a hook's own decision or
# silent pass stands; otherwise it prints a PreToolUse deny naming the hook and the status, and
# exits 0 so Claude Code reads the deny.
#
#   . "$(dirname "$0")/lib/fail-closed.sh"   # → jq exits 1 → {"hookSpecificOutput":{…"deny"…}}
fail_closed() {
  local status=$?
  [ "$status" -eq 0 ] && return 0
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s could not check this call (it exited %s: jq, perl or another step failed), so it is refused rather than let through to a prompt."}}' \
    "${0##*/}" "$status"
  exit 0
}

trap fail_closed EXIT
