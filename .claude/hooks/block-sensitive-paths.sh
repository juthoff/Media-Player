#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — keep Claude away from the secret files listed in .rgignore.
#
# Emits a PreToolUse "deny" decision when a Bash command would read, print, copy, move or edit
# one of the files matched by the globs in .rgignore (which mirrors the secrets blocks of
# .gitignore), or when it disables the ignore files that keep grep/rg away from them. The Read
# tool, Grep, Glob, Edit and Write are covered by the Read(...) deny rules in settings.json;
# Bash is not gated by those rules, which is what this hook is for.
#
# Three checks, in order:
#   1. An rg/grep/ugrep subcommand carrying --no-ignore*, --ignore-files=, --unrestricted or -u
#      (alone or bundled, `-nuu`) is refused, also behind a wrapper such as `command`, `xargs` or
#      `env`, an opener such as `(`, `!` or `if`, a backslash or another letter case (`\rg`, `RG`):
#      those flags make the search read the ignored files.
#   2. Any token that is literally one of the globs (`.env`, `*.pem`, `id_rsa*`, ...) is refused —
#      this is how `find . -name '*.pem' -exec cat {} +` and `cat .env` are caught.
#   3. Any token whose basename matches a glob AND which exists on disk is refused — this is how
#      `cat server/config.yaml`, `cat deploy/addon/options.json`, `git show HEAD:.env` and
#      `cat ~/.ssh/id_rsa` are caught, while `grep -rn "process.env" web/src` stays allowed
#      (`process.env` matches `*.env` but is not a file). A path component equal to a directory
#      glob (`secrets/`) counts too.
#
# .rgignore is the fourth credential list beside .gitignore, the Read deny list in settings.json
# and guard-local-only-staging.sh; a path only one of them knows about can leak past the others.
#
# This is a lexical guard, not a sandbox: a path assembled at runtime is not caught. It only ever
# denies, never allows, so the permission rules still apply to whatever passes.
#
set -euo pipefail
# No pathname expansion: the tokens below contain `*.pem`-style patterns that must stay literal.
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/match-status.sh
. "$(dirname "$0")/lib/match-status.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

root="${CLAUDE_PROJECT_DIR:-.}"
list="$root/.rgignore"
[ -f "$list" ] || exit 0

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

# ── 1. load the globs ──────────────────────────────────────────────────────────────────────────
globs=()
dirs=()
while IFS= read -r line || [ -n "$line" ]; do
  line="${line%%#*}"
  # trim surrounding whitespace
  line="${line#"${line%%[![:space:]]*}"}"
  line="${line%"${line##*[![:space:]]}"}"
  [ -z "$line" ] && continue
  case "$line" in
    '!'*) continue ;;                 # negations (templates) carry no secret
    .claude/|.claude) continue ;;     # Claude Code config, not a secret
    */) dirs+=("${line%/}") ;;
    *) globs+=("$line") ;;
  esac
done < "$list"

# ── 2. ignore-file bypass flags on a search subcommand ─────────────────────────────────────────
# Split on the shell operators Claude Code itself recognises as subcommand separators.
segments=$(printf '%s\n' "$cmd" | perl -pe 's/\|\||&&|\|&|;|\||&/\n/g')
# One word before the command a segment runs: held in a variable because its `(` and `{` cannot
# stand bare inside `[[ =~ ]]`.
lead_re='^(([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*|([^[:space:]]*/)?(builtin|caffeinate|command|doas|env|exec|gtimeout|gxargs|nice|nohup|sudo|time|timeout|xargs)|if|elif|then|else|do|while|until|-[^[:space:]]*|[0-9][^[:space:]]*)[[:space:]]+|[({!]+[[:space:]]*)'
while IFS= read -r seg; do
  seg="${seg#"${seg%%[![:space:]]*}"}"
  [ -z "$seg" ] && continue
  # Skip leading VAR=value assignments and the wrappers that run their arguments as a command
  # (#1120), with the option and numeric words they take: `command rg …`, `xargs -0 rg …`,
  # `nice -n 10 grep …`, `env -i X=1 rg …`. A wrapper's option argument that is neither (`xargs -I
  # {}`) leaves that word as `first`, which can only miss, as before #1120. A subshell, group or
  # negation opener (`(rg`, `{ rg`, `! rg`) and a compound keyword (`if rg`, `then rg`) go too.
  while [[ "$seg" =~ $lead_re ]]; do
    seg="${seg#"${BASH_REMATCH[0]}"}"
  done
  first="${seg%%[[:space:]]*}"
  first="${first##*/}"
  # `\rg` and `r\g` run rg, and so does `RG` on the case-insensitive file system macOS defaults to.
  # nocasematch rather than a lowercasing fork per segment; step 3's globs need it off again.
  first="${first//\\/}"
  shopt -s nocasematch
  case "$first" in
    rg|grep|ugrep|ug|ugrep+|ug+)
      # -u alone or in a short-flag bundle (`-nuu`), unless a flag before it takes the rest of the
      # word as its value (`-truby`, `-gutil.go`); --unrestricted is -u spelled out (#1120). A `)`
      # ends a flag as whitespace does: `(rg x . --no-ignore)`.
      if match_status "$seg" grep_all -E -- '(^|[[:space:]])(--no-ignore[a-z-]*|--ignore-files=[^[:space:]]*|--unrestricted|-[^-tTgefmABCEjMdD[:space:]]*u[^[:space:]]*)([[:space:])]|$)'; then
        deny "Refusing '$first' with an ignore-file bypass flag: the search would read the secret files listed in .rgignore."
      fi
      ;;
  esac
  shopt -u nocasematch
done < <(printf '%s\n' "$segments")

# ── 3. tokens naming a secret file ─────────────────────────────────────────────────────────────
# Strip quotes, then split on whitespace and on the characters that glue a path to something
# else: `:` (git show HEAD:.env), `=` (--file=.env), redirections, parentheses, `$(`.
tokens=$(printf '%s' "$cmd" | tr -d '"'"'"'`' | tr ':=<>();$' '       ')

# shellcheck disable=SC2086  # word splitting is the point; globbing is off (set -f)
for tok in $tokens; do
  case "$tok" in
    "~"*) tok="$HOME${tok#\~}" ;;
  esac
  base="${tok##*/}"
  [ -z "$base" ] && continue

  # 3a. the token IS a glob from the list (a find -name pattern, or a bare `.env`)
  for g in "${globs[@]}"; do
    if [ "$base" = "$g" ] || [ "$tok" = "$g" ]; then
      deny "Refusing: '$tok' names a secret file pattern listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it."
    fi
  done
  for d in "${dirs[@]}"; do
    if [ "$base" = "$d" ] && { [ -d "$tok" ] || [ -d "$root/$tok" ]; }; then
      deny "Refusing: '$tok' is a secret directory listed in .rgignore; Claude must neither read nor touch it."
    fi
  done

  # 3b. the token is a concrete path to a matching file that exists. A glob with a `/` in it
  #     (`/server/config.yaml`, `**/addon/options.json`) is anchored, so it is matched against
  #     the whole token, relative or absolute, rather than against the basename. A glob with a
  #     leading `/` is anchored to the project root, as in .gitignore: `/config.yaml` is the root
  #     file only, never deploy/addon/config.yaml, so it matches the root-relative token, its
  #     `./` spelling or the absolute path under $root, and no `*/` suffix of anything else.
  if [ -e "$tok" ] || [ -e "$root/$tok" ]; then
    for g in "${globs[@]}"; do
      case "$g" in
        /*)
          anchored="${g#/}"
          # shellcheck disable=SC2254  # unquoted on purpose: $anchored is a glob pattern
          case "$tok" in
            $anchored|./$anchored|"$root"/$anchored) deny "Refusing: '$tok' is a secret file listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it." ;;
          esac
          ;;
        */*)
          anchored="${g#/}"
          # shellcheck disable=SC2254  # unquoted on purpose: $anchored is a glob pattern
          case "$tok" in
            $anchored|*/$anchored) deny "Refusing: '$tok' is a secret file listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it." ;;
          esac
          ;;
        *)
          # shellcheck disable=SC2254  # unquoted on purpose: $g is a glob pattern
          case "$base" in
            $g) deny "Refusing: '$tok' is a secret file listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it." ;;
          esac
          ;;
      esac
    done
    for d in "${dirs[@]}"; do
      case "/$tok/" in
        */"$d"/*) deny "Refusing: '$tok' lies in the secret directory '$d/' listed in .rgignore; Claude must neither read nor touch it." ;;
      esac
    done
  fi
done

exit 0
