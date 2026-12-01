#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — keep shell variables and loops out of Claude's commands.
#
# Paths are written out literally instead of being parked in a variable, and loops are written
# out step by step instead of `for`/`while`, so every command states exactly what it touches and
# can be read (and approved) without evaluating it — which is also what
# permissions.blockReadsOutsideWorkingDirectories needs to do its job. Denied:
#   - a segment that is only an assignment (`d=...`, `x=$(...)`)
#   - export / declare / typeset / local / readonly / read / let / mapfile / readarray / `set -a`
#   - the loop keywords for / while / until / select (also straight after do / then / else)
#   - a $NAME or ${...} reference outside single quotes ($HOME, $TMPDIR, $CLAUDE_PROJECT_DIR, ...);
#     special parameters ($?, $#, $1, $@, ...) stay allowed
#   - an inline env prefix whose value is a path (`FOO=/x cmd`); `FOO=false cmd` stays allowed
# The payload of `bash -c` / `sh -c` / `zsh -c` gets the same checks.
#
# Heredoc bodies and quoted text are removed first (lib/strip-shell-text.pl), so commit messages
# and PR bodies never trigger it. Lexical guard only: never allows, only denies.
#
set -euo pipefail
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/match-status.sh
. "$(dirname "$0")/lib/match-status.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

strip="$(dirname "$0")/lib/strip-shell-text.pl"

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

check() {
  local text="$1" visible segments seg first

  # $NAME / ${...} outside single quotes; heredoc bodies are dropped, "..." content kept. Stripped
  # in an assignment, so a failing strip ends the hook, and matched through match_status, so a
  # failing grep ends it too rather than reading as no match (#1101).
  visible=$(printf '%s\n' "$text" | "$strip" --keep-double)
  # shellcheck disable=SC2016  # a regex for a literal $, not an expansion
  if match_status "$visible" grep_all -E '\$(\{|[A-Za-z_])'; then
    deny "Refusing a shell variable reference: write the literal path or value instead of \$NAME / \${...} (the repository's absolute path, not \$CLAUDE_PROJECT_DIR)."
  fi

  segments=$(printf '%s\n' "$text" | "$strip" | tr -d '(){}' | perl -pe 's/\|\||&&|\|&|;|\||&/\n/g')
  while IFS= read -r seg; do
    seg="${seg#"${seg%%[![:space:]]*}"}"
    seg="${seg%"${seg##*[![:space:]]}"}"
    [ -z "$seg" ] && continue

    # leading VAR=value assignments: a bare one is a variable, a path-valued prefix holds a path
    if [[ "$seg" =~ ^[A-Za-z_][A-Za-z0-9_]*[+]?=[^[:space:]]*$ ]]; then
      deny "Refusing a variable assignment ('$seg'): write the value literally where it is used instead of storing it."
    fi
    while [[ "$seg" =~ ^([A-Za-z_][A-Za-z0-9_]*)=([^[:space:]]*)[[:space:]]+ ]]; do
      case "${BASH_REMATCH[2]}" in
        */*|'~'*|'$'*|'`'*) deny "Refusing env prefix ${BASH_REMATCH[1]}=${BASH_REMATCH[2]}: do not hold a path in a variable; pass the path as an argument instead." ;;
      esac
      seg="${seg#"${BASH_REMATCH[0]}"}"
    done

    # a loop keyword straight after do / then / else is still in command position
    while [[ "$seg" =~ ^(do|then|else)[[:space:]]+ ]]; do
      seg="${seg#"${BASH_REMATCH[0]}"}"
    done

    first="${seg%%[[:space:]]*}"
    case "$first" in
      for|while|until|select|do|done)
        deny "Refusing a '$first' loop: write each step out as its own command instead of looping (parallel tool calls are fine)." ;;
      export|declare|typeset|local|readonly|read|let|mapfile|readarray)
        deny "Refusing '$first': do not create shell variables; write values and paths literally." ;;
      set)
        if [[ "$seg" =~ (^|[[:space:]])-[a-zA-Z]*a ]]; then
          deny "Refusing 'set -a': do not export variables."
        fi ;;
    esac
  done < <(printf '%s\n' "$segments")
}

check "$cmd"

# Recurse once into `bash -c '...'` / `sh -c "..."` payloads, which the stripper removed above.
# Captured by assignment, so a failing perl ends the hook under `set -e` and the fail-closed trap
# denies; a `< <(…)` source's failure is never checked (#925). `$(…)` drops NUL bytes, so perl
# prints one payload per line instead, with `\` written as `\\` and a newline as `\n`, and
# `printf '%b'` decodes it: every backslash it sees is one of those two escapes, so the round trip
# is exact (a payload's own `\n` text arrives as `\\n` and decodes back to `\n`).
payloads=$(printf '%s' "$cmd" | perl -0ne 'while (/\b(?:ba|z)?sh\s+(?:-[a-z]+\s+)*-[a-z]*c\s+(?:\x27([^\x27]*)\x27|"((?:\\.|[^"\\])*)")/g) { my $p = defined $1 ? $1 : $2; $p =~ s/\\/\\\\/g; $p =~ s/\n/\\n/g; print "$p\n" }')
while IFS= read -r line; do
  [ -z "$line" ] && continue
  printf -v payload '%b' "$line"
  check "$payload"
done < <(printf '%s\n' "$payloads")

exit 0
