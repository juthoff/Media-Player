#!/usr/bin/env bash
#
# PreToolUse(Bash|Read|Edit|Write) hook — confine temporary files to the project tmp dir.
#
# The only temp location Claude uses is this repo's project tmp dir (lib/allow-list.sh derives it:
# /private/tmp/claude-<uid>/<project dir with / replaced by ->, alias /tmp/claude-<uid>/...) and
# inside it only the subdirectories listed in .claude/tmp-subdirs.allow — each one is named in the
# plan first, then added to that file (the edit to the list is the human approval).
#
#   The current session's own scratchpad, <prefix>/<session_id>/scratchpad, counts as listed
#   (session_id comes from the hook input and must look like a UUID); other sessions' do not.
#
#   Read            under the prefix → allow; elsewhere under /tmp or /private/tmp → deny
#   Edit / Write    in a listed subdir → allow; elsewhere under the prefix → ask;
#                   elsewhere under /tmp, /private/tmp or /var/folders → deny
#   (absolute allow-list entries elsewhere under /private/tmp/claude-<uid> are for tsc/tsx only:
#    writes there → ask; a tsc/tsx run on listed paths is let through, see lib/scratch-ts.sh)
#   Bash            never allows. A path token under /tmp, /private/tmp or /var/folders outside the
#                   prefix → deny; `mktemp` → deny (its random name only works through a
#                   variable); a write-shaped command (mkdir/tee/cp/mv/touch/rm/ln/redirect) on a
#                   prefix path outside the listed subdirs and the session's own scratchpad → ask;
#                   into a listed subdir or that scratchpad → silent, so the allow rule decides
#
# Lexical guard only: a path assembled at runtime is not caught.
#
set -euo pipefail
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"

input=$(cat)
tool=$(printf '%s' "$input" | jq -r '.tool_name // empty')

hooks_dir="$(dirname "$0")"
# shellcheck source=lib/scratch-ts.sh
. "$hooks_dir/lib/scratch-ts.sh"   # also sources lib/allow-list.sh

prefix=$(tmp_prefix)
prefix_alias=$(tmp_prefix_alias)

decide() {
  jq -cn --arg d "$1" --arg reason "$2" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:$d,permissionDecisionReason:$reason}}'
  exit 0
}

# Prints the path relative to the project tmp prefix, or nothing when it is not under it.
relative_to_prefix() {
  case "$1" in
    "$prefix"|"$prefix_alias") printf '.' ;;
    "$prefix"/*) printf '%s' "${1#"$prefix"/}" ;;
    "$prefix_alias"/*) printf '%s' "${1#"$prefix_alias"/}" ;;
  esac
}

session_id=$(printf '%s' "$input" | jq -r '.session_id // empty')
session_scratchpad=""
if printf '%s' "$session_id" | grep -Eq '^[0-9a-f-]{36}$'; then
  session_scratchpad="$session_id/scratchpad"
fi

# Listed in .claude/tmp-subdirs.allow, or inside this session's own scratchpad.
is_writable() {
  is_listed_project "$1" && return 0
  [ -n "$session_scratchpad" ] || return 1
  case "/$1/" in */../*|*/./*) return 1 ;; esac
  case "$(relative_to_prefix "$1")" in
    "$session_scratchpad"|"$session_scratchpad"/*) return 0 ;;
  esac
  return 1
}

is_tmp_path() {
  case "$1" in
    /tmp|/tmp/*|/private/tmp|/private/tmp/*|/var/folders/*|/private/var/folders/*) return 0 ;;
    *) return 1 ;;
  esac
}

ask_reason() {
  printf "'%s' is in the project tmp dir but not in a listed subdirectory. Name the subdirectory in the plan, add it (relative to %s) to .claude/tmp-subdirs.allow, then retry." "$1" "$prefix"
}

deny_reason() {
  printf "'%s' is outside the project tmp dir. Use only %s/<subdir named in the plan and listed in .claude/tmp-subdirs.allow>." "$1" "$prefix"
}

case "$tool" in
  Read|Edit|Write)
    file=$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty')
    [ -z "$file" ] && exit 0
    rel=$(relative_to_prefix "$file")
    if [ -n "$rel" ]; then
      [ "$tool" = Read ] && decide allow "Project tmp dir — reads are pre-approved."
      is_writable "$file" && decide allow "Listed subdirectory of the project tmp dir (.claude/tmp-subdirs.allow) or this session's scratchpad."
      decide ask "$(ask_reason "$file")"
    fi
    # an absolute allow-list entry (tsc/tsx scope) outside the project dir: writes still need a human
    is_listed_any "$file" && decide ask "'$file' is listed in .claude/tmp-subdirs.allow for tsc/tsx only; writing there needs approval."
    is_tmp_path "$file" && decide deny "$(deny_reason "$file")"
    exit 0
    ;;
  Bash) ;;
  *) exit 0 ;;
esac

cmd=$(printf '%s' "$input" | jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# A tsc/tsx run whose paths are all listed (see lib/scratch-ts.sh) is fine as it stands.
is_scratch_ts_command "$cmd" && exit 0

# Heredoc bodies go (they are data), quoted strings keep their content (they may be paths).
text=$(printf '%s\n' "$cmd" | "$hooks_dir/lib/strip-shell-text.pl" --keep-double)

# A here-string, not `printf | grep -q`: under pipefail the printf that GNU grep -q stops reading
# at its first match dies of SIGPIPE, turning the match into a miss.
if grep -Eq '(^|[^A-Za-z0-9_.-])mktemp([^A-Za-z0-9_.-]|$)' <<< "$text"; then
  decide deny "Refusing mktemp: its random name only works through a variable. Use a fixed subdirectory of $prefix that is named in the plan and listed in .claude/tmp-subdirs.allow, and write its path literally."
fi

writes=0
if grep -Eq '(^|[;&|(`[:space:]])(mkdir|tee|cp|mv|touch|rm|rmdir|ln|install|rsync|unzip|tar|dd|truncate)([[:space:]]|$)' <<< "$text"; then
  writes=1
else
  # Exit 1 means no redirect; any other non-zero status is a perl that failed (#1098). As an `if`
  # condition it would read as "no write" and let an unlisted prefix path pass, so it ends the
  # hook here and the fail-closed trap denies.
  redirect=0
  printf '%s\n' "$text" | perl -0ne 'exit(m{>>?\s*(?!&|/dev/null)\S} ? 0 : 1)' || redirect=$?
  case "$redirect" in
    0) writes=1 ;;
    1) ;;
    *) exit "$redirect" ;;
  esac
fi

# Split on whitespace and on the characters that glue a path to something else.
tokens=$(printf '%s' "$text" | tr ':=<>();|&' '         ')
# shellcheck disable=SC2086  # word splitting is the point; globbing is off (set -f)
for tok in $tokens; do
  case "$tok" in
    /*) ;;
    *) continue ;;
  esac
  rel=$(relative_to_prefix "$tok")
  if [ -n "$rel" ]; then
    if [ "$writes" = 1 ] && ! is_writable "$tok"; then
      decide ask "$(ask_reason "$tok")"
    fi
    continue
  fi
  is_tmp_path "$tok" && decide deny "$(deny_reason "$tok")"
done

exit 0
