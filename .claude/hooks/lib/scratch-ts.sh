# shellcheck shell=bash
#
# Sourced by allow-scratch-ts.sh and tmp-dir-guard.sh.
#
#   is_scratch_ts_command <command>
#
# True when the command is ONE tsc/tsx invocation whose every absolute path lies in a directory
# listed in .claude/tmp-subdirs.allow (relative or absolute entry — see allow-list.sh), with at
# least one such path. Accepted shapes:
#   tsc ... | npx [-y|--yes] tsc|tsx ... | npm exec tsc|tsx ... | npm exec -- tsc|tsx ...
#   <project root>/node_modules/.bin/tsc|tsx ...
# optionally ending in `2>&1` and/or one `> path` / `>> path` into a listed project subdir.
# Refused: operators (&& || ; | &), subshells, substitutions, heredocs, and relative path
# arguments (anything containing `/` or ending in a source/config extension).

# shellcheck source=allow-list.sh
. "$(dirname "${BASH_SOURCE[0]}")/allow-list.sh"

is_scratch_ts_command() {
  local cmd="$1" text tok listed=0 redirect="" root
  local -a toks

  case "$cmd" in *'<<'*|*'`'*|*'$('*|*$'\n'*) return 1 ;; esac
  # quotes carry no meaning for the shapes below; drop them so '/p/a.ts' reads as /p/a.ts
  text=$(printf '%s' "$cmd" | tr -d '"'"'")
  text="${text%"${text##*[![:space:]]}"}"
  text="${text% 2>&1}"
  case "$text" in *'&'*|*'|'*|*';'*|*'('*|*')'*|*'<'*|*'$'*) return 1 ;; esac

  # one trailing output redirect, into a listed project subdir
  if [[ "$text" =~ ^(.*[^>])[[:space:]]*\>\>?[[:space:]]*([^[:space:]>]+)$ ]]; then
    text="${BASH_REMATCH[1]}"
    redirect="${BASH_REMATCH[2]}"
    is_listed_project "$redirect" || return 1
  fi
  case "$text" in *'>'*) return 1 ;; esac

  read -r -a toks < <(printf '%s\n' "$text")
  [ "${#toks[@]}" -gt 0 ] || return 1
  set -- "${toks[@]}"
  # A failing git reads as "not a scratch tsc" rather than an empty root (#1104).
  root=$(_allow_project_root) || return 1
  [ -n "$root" ] || return 1
  case "$1" in
    tsc|"$root"/node_modules/.bin/tsc|"$root"/node_modules/.bin/tsx) shift ;;
    npx)
      shift
      case "${1:-}" in -y|--yes) shift ;; esac
      case "${1:-}" in tsc|tsx) shift ;; *) return 1 ;; esac
      ;;
    npm)
      shift
      [ "${1:-}" = exec ] || return 1
      shift
      case "${1:-}" in --) shift ;; esac
      case "${1:-}" in tsc|tsx) shift ;; *) return 1 ;; esac
      ;;
    *) return 1 ;;
  esac

  for tok in "$@"; do
    # --opt=value → judge the value
    case "$tok" in --*=*) tok="${tok#*=}" ;; esac
    case "$tok" in
      /*) is_listed_any "$tok" || return 1; listed=$((listed + 1)) ;;
      -*) ;;
      */*|*.ts|*.tsx|*.mts|*.cts|*.js|*.mjs|*.cjs|*.json) return 1 ;;
    esac
  done
  [ "$listed" -gt 0 ]
}
