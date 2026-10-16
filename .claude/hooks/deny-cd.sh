#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — never change directory inside a Bash command.
#
# permissions.blockReadsOutsideWorkingDirectories refuses any read whose path
# it cannot prove stays inside the working directory. The check reads the
# command without running it, so after a `cd <dir>;` every relative path is
# "computed at run time" and the whole command is refused — `cd` followed by
# relative reads is the single pattern that trips it. The repo already works
# without changing directory (CLAUDE.md: "no recipe ever changes directory"):
# Go runs as `go -C server`, git as `git -C <dir>`, and reads take absolute
# paths or go through the Read/Grep/Glob tools.
#
# A match is `cd` or `pushd` in command position: at the start of a line or
# after ; & | ( { ` or $( — so words such as `abcd`, `cdk` or `--cd` pass.
# Quoting is not parsed, so a `; cd` inside a quoted string is also denied;
# rephrasing the command is the fix.
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

if printf '%s\n' "$cmd" | grep -Eq '(^|[;&|({`]|\$\()[[:space:]]*(cd|pushd)([[:space:]]|$)'; then
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
    "Do not cd in Bash: the read block cannot check relative paths after it. Use absolute paths, go -C server, git -C <dir>, or the Read/Grep/Glob tools."
  exit 0
fi

exit 0
