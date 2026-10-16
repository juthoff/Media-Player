#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no shell variables and no loops in a Bash command.
#
# A command with a variable or a loop in it computes its paths and arguments at
# run time. permissions.blockReadsOutsideWorkingDirectories reads the command
# without running it, so it cannot prove `cat $F` or `for f in …; do …; done`
# stays inside the working directory and turns the call into a prompt; a
# reviewer reading the transcript cannot see what actually ran either. Literal
# paths and values, one command per item (parallel tool calls are fine), or the
# Read/Grep/Glob tools always do the same job. It is the sibling of deny-cd.sh.
#
# Before matching, two kinds of text the shell never expands are removed, so
# their contents pass: the body of a heredoc whose delimiter is quoted
# (`<<'EOF'`), and every single-quoted string — which lets `awk '{print $NF}'`,
# `sed 's/x$//'` and `grep -E 'for|while'` through.
#
# What remains is denied on any of:
#   1. A variable expansion: `$NAME` or `${…}`, environment variables such as
#      `$HOME` included. `$(…)`, `$((…))`, `$?`, `$#`, `$$`, `$!`, `$@`, `$*`
#      and the positionals `$0`–`$9` are not variables of this shape and pass.
#   2. A variable binding in command position — at the start of a line or after
#      ; & | ( { ` — either `NAME=` / `NAME+=` (optionally after export, local,
#      declare, readonly or typeset) or one of those builtins or `read` on its
#      own. Arguments such as `--format=%H` are not in command position and pass.
#   3. A loop keyword in command position: for, while, until or select,
#      including straight after do, then or else.
# Double quotes are not parsed, so a `; for` inside a double-quoted string is
# also denied; rephrasing the command is the fix. deny-quotes.sh refuses quote
# characters outright, so the single-quote stripping here only still matters
# for text inside a heredoc body.
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# Drop quoted-delimiter heredoc bodies (keeping the rest of the operator's
# line), then every single-quoted string, across line breaks.
text=$(printf '%s\n' "$cmd" | perl -0pe '
  s/(<<-?\s*(["\x27])(\w+)\2)([^\n]*\n).*?^\t*\3$/$1$4/gms;
  s/\x27[^\x27]*\x27//g;
')

# deny prints the PreToolUse deny decision and ends the hook.
deny() {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' \
    "Do not use shell variables or loops in Bash commands. Write literal values and paths, run one command per item (parallel tool calls are fine), or use the Read/Grep/Glob tools."
  exit 0
}

# matches reports whether the stripped command matches an extended regex.
matches() {
  printf '%s\n' "$text" | grep -Eq "$1"
}

# Command position: start of a line or after ; & | ( { ` plus any blanks.
pos='(^|[;&|({`])[[:space:]]*'

# Shape 1: a variable expansion.
matches '\$(\{|[A-Za-z_])' && deny

# Shape 2: a variable binding.
matches "${pos}((export|local|declare|readonly|typeset)[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*\\+?=" && deny
matches "${pos}(export|local|declare|readonly|typeset|read)([[:space:]]|\$)" && deny

# Shape 3: a loop.
matches "${pos}((do|then|else)[[:space:]]+)?(for|while|until|select)([[:space:]]|\\(|\$)" && deny

exit 0
