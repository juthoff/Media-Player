#!/usr/bin/env bash
#
# PreToolUse(Read|Grep|Bash) hook — keep Claude out of the data files kept in scripts/ folders.
#
# A path lies in a scripts folder when one of its directory components is `scripts`
# (`server/scripts/seed.csv`, `.github/scripts/y.mjs`, `web/__tests__/scripts/z.spec.ts`; not
# `web/src/scripts.ts`). Inside one, only code, shell scripts and Markdown may be read: files
# ending in .sh .go .ts .tsx .js .mjs .cjs .md (which covers .d.ts and .spec.ts). Everything else
# there — .csv, .numbers, .sql, .json, ... — is seed or export data and is denied. The check is on
# the extension only, so it works whether the file exists or not.
#
# Per tool:
#   Read  file_path inside a scripts folder with a disallowed extension → deny.
#   Grep  a path that is such a file → deny; a path that is a scripts folder (or below one) →
#         deny unless `glob`/`type` limits the search to the allowed extensions; a glob that
#         itself names scripts/ with a disallowed extension → deny. A Grep without a path still
#         passes: it would only show matching lines, and that limit is accepted.
#   Bash  tokens are split like block-sensitive-paths.sh (quotes removed; split on `:=<>();$`),
#         and every quoted string is also checked whole (file names with spaces). A token naming
#         a file inside a scripts folder with a disallowed extension → deny (`cat`, `head`,
#         `git show HEAD:...`). An rg/grep/ugrep segment searching a scripts folder → deny unless
#         -t/--type (or -g/--glob/--include, which the quote and glob hooks refuse anyway) limit it
#         to the allowed extensions. The command word is found behind what introduces it
#         (`command rg`, `timeout -s KILL 5 rg`, `env -u HOME rg`, `(rg …)`, `! rg`, `if rg`) with
#         lib/lead-words.sh, shared with block-sensitive-paths.sh (#1199). Listing a scripts folder (`ls`, `git ls-files`) and running a
#         .sh in it still pass.
# Glob is not checked (it lists names only); Edit and Write are out of scope.
#
# This is a lexical guard, not a sandbox: a path assembled at runtime is not caught. It only ever
# denies, never allows, so the permission rules still apply to whatever passes.
#
set -euo pipefail
# No pathname expansion: tokens such as `*.ts` must stay literal.
set -f
shopt -s nocasematch
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/lead-words.sh
. "$(dirname "$0")/lib/lead-words.sh"

input=$(cat)
# INVARIANT (#1122): no here-string (`<<<`) in a hook. bash 5.1+ writes one above the pipe buffer
# to a temp file, which fails on a full disk and denies every long command. jq reads a pipe, a loop
# reads `< <(printf …)`; neither producer can fail on a string already in memory.
tool=$(printf '%s' "$input" | jq -r '.tool_name // empty')
root="${CLAUDE_PROJECT_DIR:-.}"

allowed_ext_re='\.(sh|go|ts|tsx|js|mjs|cjs|md)$'
allowed_list='.sh .go .ts .tsx .js .mjs .cjs .md'

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

# The file's directory has a `scripts` component.
file_in_scripts() {
  local dir
  case "$1" in
    */*) dir="${1%/*}" ;;
    *) return 1 ;;
  esac
  [[ "/$dir/" == */scripts/* ]]
}

# The path is a scripts folder or lies below one.
dir_in_scripts() {
  [[ "/${1%/}/" == */scripts/* ]]
}

# The last path component carries an extension.
has_ext() {
  local base="${1##*/}"
  [[ "$base" == ?*.* ]]
}

is_regular_file() {
  [ -f "$1" ] || [ -f "$root/$1" ]
}

# A file inside a scripts folder that may not be read.
blocked_file() {
  file_in_scripts "$1" || return 1
  if has_ext "$1"; then
    [[ ! "$1" =~ $allowed_ext_re ]]
  else
    is_regular_file "$1"
  fi
}

# A glob whose extension part is limited to the allowed extensions (`*.ts`, `**/*.{ts,sh}`).
glob_allowed() {
  local g="$1" ext alt
  [[ "$g" == *.* ]] || return 1
  ext="${g##*.}"
  if [[ "$ext" == \{*\} ]]; then
    ext="${ext#\{}"
    ext="${ext%\}}"
    local IFS=','
    for alt in $ext; do
      [[ ".$alt" =~ $allowed_ext_re ]] || return 1
    done
    return 0
  fi
  [[ ".$ext" =~ $allowed_ext_re ]]
}

# An rg file type made of the allowed extensions only.
type_allowed() {
  case "$1" in
    go|ts|js|sh|md|markdown) return 0 ;;
    *) return 1 ;;
  esac
}

reason_file() {
  printf "Refusing to read '%s': only %s files may be read inside a scripts/ folder; the rest there is data." "$1" "$allowed_list"
}

reason_dir() {
  printf "Refusing to search the scripts folder '%s' without a filter: limit it to %s files (the Grep tool with type or glob, or rg -t go / rg -t ts / rg -t sh / rg -t md)." "$1" "$allowed_list"
}

case "$tool" in
  Read)
    path=$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty')
    [ -n "$path" ] && blocked_file "$path" && deny "$(reason_file "$path")"
    exit 0
    ;;

  Grep)
    path=$(printf '%s' "$input" | jq -r '.tool_input.path // empty')
    glob=$(printf '%s' "$input" | jq -r '.tool_input.glob // empty')
    type=$(printf '%s' "$input" | jq -r '.tool_input.type // empty')

    if [ -n "$glob" ] && [[ "/$glob" == */scripts/* ]] && ! glob_allowed "$glob"; then
      deny "$(reason_file "$glob")"
    fi
    [ -z "$path" ] && exit 0

    if has_ext "$path" || is_regular_file "$path"; then
      blocked_file "$path" && deny "$(reason_file "$path")"
      exit 0
    fi
    if dir_in_scripts "$path"; then
      if [ -n "$glob" ] && glob_allowed "$glob"; then exit 0; fi
      if [ -z "$glob" ] && [ -n "$type" ] && type_allowed "$type"; then exit 0; fi
      deny "$(reason_dir "$path")"
    fi
    exit 0
    ;;

  Bash) ;;
  *) exit 0 ;;
esac

cmd=$(printf '%s' "$input" | jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# ── 1. quoted strings, checked whole (file names containing spaces) ────────────────────────────
# Captured by assignment rather than read from `< <(…)`, whose failure bash never checks (#925),
# and piped rather than fed a here-string, which bash skips with status 1 when it cannot create its
# temp file (#1108). grep status 1 is "no quoted string"; 2 or more is an error and ends the hook,
# so the fail-closed trap denies. grep -o reads all of its input, so the printf cannot die of
# SIGPIPE, and pipefail keeps grep's own status.
quoted_all=$(printf '%s\n' "$cmd" | grep -oE "'[^']*'|\"[^\"]*\"") || [ "$?" -eq 1 ]
while IFS= read -r quoted; do
  # An empty capture still prints one empty line; slicing it would be a bash error.
  [ -z "$quoted" ] && continue
  quoted="${quoted:1:${#quoted}-2}"
  [ -n "$quoted" ] && blocked_file "$quoted" && deny "$(reason_file "$quoted")"
done < <(printf '%s\n' "$quoted_all")

# ── 2. single tokens naming a data file ────────────────────────────────────────────────────────
tokens=$(printf '%s' "$cmd" | tr -d '"'"'"'`' | tr ':=<>();$' '       ')

# shellcheck disable=SC2086  # word splitting is the point; globbing is off (set -f)
for tok in $tokens; do
  blocked_file "$tok" && deny "$(reason_file "$tok")"
done

# ── 3. recursive searches over a scripts folder ────────────────────────────────────────────────
# Split on the shell operators Claude Code itself recognises as subcommand separators.
segments=$(printf '%s\n' "$cmd" | perl -pe 's/\|\||&&|\|&|;|\||&/\n/g')
while IFS= read -r seg; do
  seg="${seg#"${seg%%[![:space:]]*}"}"
  [ -z "$seg" ] && continue
  # The command word behind its wrappers, openers and keywords (#1199): `command rg …`,
  # `(rg …`, `timeout 5 rg …`; lib/lead-words.sh has the list. nocasematch is on for this hook.
  strip_lead_words "$seg"
  seg="$lead_rest"
  first="$lead_first"
  case "$first" in
    rg|grep|egrep|ugrep|ug) ;;
    *) continue ;;
  esac

  words=$(printf '%s' "$seg" | tr -d '"'"'"'`')
  filters=0
  filters_ok=1
  target=""
  expect=""
  # shellcheck disable=SC2086  # word splitting is the point; globbing is off (set -f)
  for w in $words; do
    # A `)` closing a subshell is glued to the last word: `(rg foo server/scripts)`.
    while [[ "$w" == *")" ]]; do
      w="${w%")"}"
    done
    if [ -n "$expect" ]; then
      filters=$((filters + 1))
      if [ "$expect" = glob ]; then
        glob_allowed "$w" || filters_ok=0
      else
        type_allowed "$w" || filters_ok=0
      fi
      expect=""
      continue
    fi
    case "$w" in
      -g|--glob|--iglob) expect='glob' ;;
      -t|--type) expect='type' ;;
      --glob=*|--iglob=*|--include=*)
        filters=$((filters + 1))
        glob_allowed "${w#*=}" || filters_ok=0
        ;;
      --type=*)
        filters=$((filters + 1))
        type_allowed "${w#*=}" || filters_ok=0
        ;;
      -*) ;;
      *)
        if [ -z "$target" ] && ! has_ext "$w" && dir_in_scripts "$w"; then
          target="$w"
        fi
        ;;
    esac
  done

  if [ -n "$target" ] && { [ "$filters" -eq 0 ] || [ "$filters_ok" -eq 0 ]; }; then
    deny "$(reason_dir "$target")"
  fi
done < <(printf '%s\n' "$segments")

exit 0
