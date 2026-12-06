# shellcheck shell=bash
#
# Sourced by tmp-dir-guard.sh, scratch-script-guard.sh and (through scratch-ts.sh)
# allow-scratch-ts.sh — the project temp directory and the
# .claude/tmp-subdirs.allow allow-list.
#
#   tmp_prefix                    this repo's project temp dir, derived rather than hard-coded so
#                                 the tracked hooks work on any clone:
#                                   /private/tmp/claude-<uid>/<project dir with / replaced by ->
#                                 e.g. /private/tmp/claude-501/-Users-someone-git-Media-Player
#   tmp_prefix_alias              the same directory under the /tmp alias (macOS symlinks /tmp to
#                                 /private/tmp, and Claude Code prints both forms)
#   is_listed_project <abs-path>  path lies in a RELATIVE entry (a subdir of the project tmp dir);
#                                 these are pre-approved for writes and for tsc/tsx
#   is_listed_any <abs-path>      path lies in a relative entry OR an ABSOLUTE entry under
#                                 /private/tmp/claude-<uid>/; absolute entries only pre-approve tsc/tsx
#   is_claude_scratchpad <path>   path is Claude Code's per-session scratchpad,
#                                 /private/tmp/claude-<uid>/s/<digits>/scratchpad, or lies inside it
#
# Both predicates accept the /tmp alias, refuse any path containing a `..` or `.` component, and
# ignore absolute entries that point at Claude Code's own state (the claude-<uid> root itself,
# bash-edit-diff, cache-break-state-*, tasks/, tool-results/).

# test/fixtures/allow-list-probe.sh overwrites this after sourcing the lib, so it stays a plain
# global that _allow_entries reads at call time.
ALLOW_LIST_FILE="$(dirname "${BASH_SOURCE[0]}")/../../tmp-subdirs.allow"

# The project root the prefix is derived from: CLAUDE_PROJECT_DIR when the harness sets it,
# otherwise the git toplevel of the hooks directory itself (the test harness and a shell run).
# A failing git returns non-zero rather than standing in a `.`, so the prefix built on it fails too
# (#1104).
_allow_project_root() {
  if [ -n "${CLAUDE_PROJECT_DIR:-}" ]; then
    printf '%s' "${CLAUDE_PROJECT_DIR%/}"
  else
    git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel 2>/dev/null
  fi
}

# Every builder below captures each part by assignment and returns 1 when it fails or is empty: a
# `printf '%s' "$(…)"` exits with printf's status, which hid a failing `id -u` behind the root
# /private/tmp/claude- (#1104). Hook callers capture them as `x=$(tmp_prefix)` under `set -e`, or with
# `|| return 1`, so a failure ends the hook (a deny by lib/fail-closed.sh) or reads as "not listed".

# Prints the uid, or returns 1 when `id -u` fails or prints nothing.
_allow_uid() {
  local uid
  uid=$(id -u) || return 1
  [ -n "$uid" ] || return 1
  printf '%s' "$uid"
}

# /private/tmp/claude-<uid>/ — the root every Claude Code temp dir on this machine lives under.
tmp_root() {
  local uid
  uid=$(_allow_uid) || return 1
  printf '/private/tmp/claude-%s' "$uid"
}
tmp_root_alias() {
  local uid
  uid=$(_allow_uid) || return 1
  printf '/tmp/claude-%s' "$uid"
}

# $1 = the root (tmp_root or tmp_root_alias output); appends the project dir with / replaced by -.
_allow_prefix_under() {
  local project
  project=$(_allow_project_root) || return 1
  [ -n "$project" ] || return 1
  printf '%s/%s' "$1" "${project//\//-}"
}

tmp_prefix() {
  local root
  root=$(tmp_root) || return 1
  _allow_prefix_under "$root"
}
tmp_prefix_alias() {
  local root
  root=$(tmp_root_alias) || return 1
  _allow_prefix_under "$root"
}

# /tmp/claude-<uid>/... → /private/tmp/claude-<uid>/...; prints nothing for a path with `..`/`.`.
_allow_canonical() {
  case "/$1/" in */../*|*/./*) return 0 ;; esac
  local alias
  # Nothing printed reads as refused, the same as a `..` path.
  alias=$(tmp_root_alias) || return 0
  case "$1" in
    "$alias"|"$alias"/*) printf '/private%s' "${1%/}" ;;
    *) printf '%s' "${1%/}" ;;
  esac
}

# Prints each usable entry as an absolute, canonical directory, tagged `project` or `abs`.
_allow_entries() {
  local entry dir root prefix
  [ -f "$ALLOW_LIST_FILE" ] || return 0
  # Explicit returns: _allow_match runs this as `$(…) || return 1`, where `set -e` is off (#925).
  # tmp_root and tmp_prefix return 1 when `id -u` or git fails (#1104), so these fire then.
  root=$(tmp_root) || return 1
  prefix=$(tmp_prefix) || return 1
  while IFS= read -r entry || [ -n "$entry" ]; do
    entry="${entry%%#*}"
    entry="${entry#"${entry%%[![:space:]]*}"}"
    entry="${entry%"${entry##*[![:space:]]}"}"
    [ -z "$entry" ] && continue
    case "$entry" in
      /*)
        dir=$(_allow_canonical "$entry")
        case "$dir" in
          "$root"/?*) ;;
          *) continue ;;
        esac
        case "/$dir/" in
          */bash-edit-diff/*|*/cache-break-state-*|*/tasks/*|*/tool-results/*) continue ;;
        esac
        printf 'abs\t%s\n' "$dir"
        ;;
      *)
        dir=$(_allow_canonical "$prefix/$entry")
        # An `if`, not `&&`: a refused last entry must not leave the loop, and so this function,
        # with status 1, which _allow_match reads as a failure and lists nothing at all.
        if [ -n "$dir" ]; then printf 'project\t%s\n' "$dir"; fi
        ;;
    esac
  done < "$ALLOW_LIST_FILE"
}

# $1 = kinds to accept (`project` or `project abs`), $2 = path.
_allow_match() {
  local kinds="$1" path kind dir entries
  path=$(_allow_canonical "$2")
  [ -z "$path" ] && return 1
  # Captured by assignment rather than read from `< <(…)`, whose failure is never checked (#925): a
  # failing entry list reads as "not listed", which is the safe answer.
  entries=$(_allow_entries) || return 1
  while IFS=$'\t' read -r kind dir; do
    [ -z "$kind" ] && continue
    case " $kinds " in *" $kind "*) ;; *) continue ;; esac
    case "$path" in
      "$dir"|"$dir"/*) return 0 ;;
    esac
  done < <(printf '%s\n' "$entries")
  return 1
}

is_listed_project() { _allow_match project "$1"; }
is_listed_any() { _allow_match 'project abs' "$1"; }

# Claude Code's own scratchpad: the harness hands each session
# /private/tmp/claude-<uid>/s/<digits>/scratchpad and names it in the session's environment. The
# digits are not in the hook input (its session_id is a UUID), so any session's scratchpad passes,
# not only the caller's; every one of them belongs to this uid. The /tmp alias is accepted, a `..`
# or `.` component or a newline is not, and the uid must be this user's.
#
#   is_claude_scratchpad /private/tmp/claude-501/s/458530993931/scratchpad/issue.json   # → 0
#   is_claude_scratchpad /private/tmp/claude-501/s/458530993931/tool-results/r.txt      # → 1
is_claude_scratchpad() {
  local path root pattern
  case "$1" in *$'\n'*) return 1 ;; esac
  path=$(_allow_canonical "$1")
  [ -z "$path" ] && return 1
  root=$(tmp_root) || return 1
  # The root is /private/tmp/claude-<digits>: no character in it is special to a regex.
  pattern="^$root/s/[0-9]+/scratchpad(/.*)?\$"
  [[ "$path" =~ $pattern ]]
}
