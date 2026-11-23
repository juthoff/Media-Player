#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — refuse every `cd`, `pushd` and `popd`.
#
# Commands run from the repo root and point tools at their target with the tool's own directory
# flag (`go -C server`, `git -C <dir>`, `npm -w <workspace>`, `npm --prefix <dir>`) or with
# absolute path arguments. A `cd` buys nothing (the harness resets the cwd between calls), and it
# makes relative path arguments unresolvable for permissions.blockReadsOutsideWorkingDirectories,
# so a pre-approved tool chained behind it prompts anyway.
#
# Heredoc bodies and quoted strings are dropped first (lib/strip-shell-text.pl), so a commit
# message mentioning "cd" is not mistaken for a command. The rest is split on the operators Claude
# Code recognises as subcommand separators — `;`, `&`, `|`, `&&`, `||`, `|&` — and additionally on
# `{`, `}`, `(`, `)` and `$(`, so `{ cd x; }`, `(cd x && make)` and `$(cd x; pwd)` all unwrap into a
# segment whose first word is `cd`.
#
# Lexical guard only: never allows, only denies. Project hooks also fire for subagent tool calls.
#
set -euo pipefail
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

segments=$(printf '%s\n' "$cmd" \
  | "$(dirname "$0")/lib/strip-shell-text.pl" \
  | perl -pe 's/\$\(/\n/g; s/[(){}`]/\n/g; s/\|\||&&|\|&|;|\||&/\n/g')

while IFS= read -r seg; do
  seg="${seg#"${seg%%[![:space:]]*}"}"
  [ -z "$seg" ] && continue
  # skip leading VAR=value assignments and the `builtin`/`command` wrappers
  while [[ "$seg" =~ ^([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*|builtin|command)[[:space:]]+ ]]; do
    seg="${seg#"${BASH_REMATCH[0]}"}"
  done
  first="${seg%%[[:space:]]*}"
  case "$first" in
    cd|pushd|popd)
      deny "Refusing '$first': do not change the working directory. Stay in the repo root and pass the directory to the tool instead — go -C server, git -C <dir>, npm -w <workspace>, npm --prefix <dir>, or absolute path arguments; or use the Read/Grep/Glob tools. Blocked segment: $seg"
      ;;
  esac
done <<< "$segments"

exit 0
