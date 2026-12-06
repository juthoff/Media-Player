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
#   Claude Code's own scratchpad, /private/tmp/claude-<uid>/s/<digits>/scratchpad (the one a
#   session's environment names), counts as listed too, for any session: the hook input does not
#   carry its digits (lib/allow-list.sh, is_claude_scratchpad).
#
#   Read            under the prefix or in a scratchpad → allow; elsewhere under /tmp or
#                   /private/tmp → deny
#   Edit / Write    in a listed subdir or a scratchpad → allow; elsewhere under the prefix → deny,
#                   naming the scratchpad and the allow-list as the places to write instead (an
#                   ask here stopped unattended agents on a path they could have changed);
#                   elsewhere under /tmp, /private/tmp or /var/folders → deny
#   (absolute allow-list entries elsewhere under /private/tmp/claude-<uid> are for tsc/tsx only:
#    writes there → ask; a tsc/tsx run on listed paths is let through, see lib/scratch-ts.sh)
#   Bash            never allows. A path token under /tmp, /private/tmp or /var/folders outside the
#                   prefix and the scratchpads → deny; `mktemp` → deny (its random name only works
#                   through a variable); a write-shaped command (mkdir/tee/cp/mv/touch/rm/ln/redirect)
#                   on a prefix path outside the listed subdirs and the session's own scratchpad →
#                   deny; into a listed subdir or a scratchpad → silent, so the allow rule decides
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
# shellcheck source=lib/match-status.sh
. "$hooks_dir/lib/match-status.sh"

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
# A bash regex, not grep: it cannot fail open (#1101), and its ^ and $ anchor the whole string
# rather than one line of it, so an id with a newline in it is no UUID.
if [[ "$session_id" =~ ^[0-9a-f-]{36}$ ]]; then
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

unlisted_reason() {
  printf "'%s' is in the project tmp dir but not in a listed subdirectory. Write it in your session scratchpad instead (the /private/tmp/claude-<uid>/s/<id>/scratchpad directory your environment names), or in a subdirectory of %s listed in .claude/tmp-subdirs.allow; a new subdirectory is named in the plan and added to that file first." "$1" "$prefix"
}

deny_reason() {
  printf "'%s' is outside the project tmp dir and the session scratchpad. Use your session scratchpad (the /private/tmp/claude-<uid>/s/<id>/scratchpad directory your environment names) or %s/<subdir named in the plan and listed in .claude/tmp-subdirs.allow>." "$1" "$prefix"
}

case "$tool" in
  Read|Edit|Write)
    file=$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty')
    [ -z "$file" ] && exit 0
    rel=$(relative_to_prefix "$file")
    if [ -n "$rel" ]; then
      [ "$tool" = Read ] && decide allow "Project tmp dir — reads are pre-approved."
      is_writable "$file" && decide allow "Listed subdirectory of the project tmp dir (.claude/tmp-subdirs.allow) or this session's scratchpad."
      decide deny "$(unlisted_reason "$file")"
    fi
    is_claude_scratchpad "$file" && decide allow "Claude Code's session scratchpad (/private/tmp/claude-<uid>/s/<id>/scratchpad)."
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

# Each match step below goes through match_status (lib/match-status.sh), so a failing grep or
# perl ends the hook rather than reading as no match (#1101).
if match_status "$text" grep_all -E '(^|[^A-Za-z0-9_.-])mktemp([^A-Za-z0-9_.-]|$)'; then
  decide deny "Refusing mktemp: its random name only works through a variable. Use a fixed subdirectory of $prefix that is named in the plan and listed in .claude/tmp-subdirs.allow, and write its path literally."
fi

writes=0
if match_status "$text" grep_all -E '(^|[;&|(`[:space:]])(mkdir|tee|cp|mv|touch|rm|rmdir|ln|install|rsync|unzip|tar|dd|truncate)([[:space:]]|$)'; then
  writes=1
elif match_status "$text" perl -0ne 'exit(m{>>?\s*(?!&|/dev/null)\S} ? 0 : 1)'; then
  # A redirect to anything but /dev/null or a duplicated descriptor.
  writes=1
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
      decide deny "$(unlisted_reason "$tok")"
    fi
    continue
  fi
  is_claude_scratchpad "$tok" && continue
  is_tmp_path "$tok" && decide deny "$(deny_reason "$tok")"
done

exit 0
