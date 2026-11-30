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
#
# Both predicates accept the /tmp alias, refuse any path containing a `..` or `.` component, and
# ignore absolute entries that point at Claude Code's own state (the claude-<uid> root itself,
# bash-edit-diff, cache-break-state-*, tasks/, tool-results/).

# test/fixtures/allow-list-probe.sh overwrites this after sourcing the lib, so it stays a plain
# global that _allow_entries reads at call time.
ALLOW_LIST_FILE="$(dirname "${BASH_SOURCE[0]}")/../../tmp-subdirs.allow"

# The project root the prefix is derived from: CLAUDE_PROJECT_DIR when the harness sets it,
# otherwise the git toplevel of the hooks directory itself (the test harness and a shell run).
_allow_project_root() {
  if [ -n "${CLAUDE_PROJECT_DIR:-}" ]; then
    printf '%s' "${CLAUDE_PROJECT_DIR%/}"
  else
    git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel 2>/dev/null || printf '.'
  fi
}

_allow_uid() { id -u; }

# /private/tmp/claude-<uid>/ — the root every Claude Code temp dir on this machine lives under.
tmp_root() { printf '/private/tmp/claude-%s' "$(_allow_uid)"; }
tmp_root_alias() { printf '/tmp/claude-%s' "$(_allow_uid)"; }

tmp_prefix() {
  printf '%s/%s' "$(tmp_root)" "$(_allow_project_root | tr / -)"
}
tmp_prefix_alias() {
  printf '%s/%s' "$(tmp_root_alias)" "$(_allow_project_root | tr / -)"
}

# /tmp/claude-<uid>/... → /private/tmp/claude-<uid>/...; prints nothing for a path with `..`/`.`.
_allow_canonical() {
  case "/$1/" in */../*|*/./*) return 0 ;; esac
  local alias
  alias=$(tmp_root_alias)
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
  # They see only printf's status, so a failing `id -u` or git inside tmp_root/tmp_prefix is not
  # caught yet (a follow-up of #925).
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
  done <<< "$entries"
  return 1
}

is_listed_project() { _allow_match project "$1"; }
is_listed_any() { _allow_match 'project abs' "$1"; }
