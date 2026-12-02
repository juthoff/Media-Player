#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — refuse every `cd`, `pushd` and `popd`, and `env -C`/`--chdir` (#1145).
#
# Commands run from the repo root and point tools at their target with the tool's own directory
# flag (`go -C server`, `git -C <dir>`, `npm -w <workspace>`, `npm --prefix <dir>`) or with
# absolute path arguments. A `cd` buys nothing (the harness resets the cwd between calls), and it
# makes relative path arguments unresolvable for permissions.blockReadsOutsideWorkingDirectories,
# so a pre-approved tool chained behind it prompts anyway.
#
# Heredoc bodies and quoted strings are dropped first (lib/strip-shell-text.pl, whose heredoc
# scanner keeps every line it is unsure of, #1140), so a commit
# message mentioning "cd" is not mistaken for a command. The rest is split on the operators Claude
# Code recognises as subcommand separators — `;`, `&`, `|`, `&&`, `||`, `|&` — and additionally on
# `{`, `}`, `(`, `)` and `$(`, so `{ cd x; }`, `(cd x && make)` and `$(cd x; pwd)` all unwrap into a
# segment whose first word is `cd`. The command word is found behind what introduces it with
# lib/lead-words.sh (#1190): assignments, `builtin`, `command`, `exec`, `time`, `nohup`, `xargs`,
# `nice`, `timeout`, `sudo` with their options, and keywords such as `then`; so `exec env -C server
# git status` and `time cd server` are refused too. The walk stops at an `env` without consuming
# it, because env_changes_dir reads env's own options.
#
# Lexical guard only: never allows, only denies. Project hooks also fire for subagent tool calls.
#
set -euo pipefail
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/lead-words.sh
. "$(dirname "$0")/lib/lead-words.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

# env_changes_dir reports whether the `env …` segment $1 changes directory before it runs its
# command (#1145): `env -C <dir>` or `--chdir=<dir>` is a `cd` the staging guard and the
# permission check never see. Only env's own options are read, up to its command word, so the
# `-C` of `env git -C x` is git's and passes. `-u`/`--unset` (any abbreviation) and BSD's `-P`,
# `-L` and `-U` take the next word, alone or ending a bundle (`-iu`); -C after flags that take no
# argument (`-iC`) and any long option getopt would take for --chdir (`--c…`) count. The string
# of -S/--split-string is read as more env arguments, so a C or `--c` in it counts too; and a
# nested `env` as the command has its own options read the same way.
#
#   env_changes_dir 'env -C server git ap .'     → 0
#   env_changes_dir 'env git -C server status'   → 1
env_changes_dir() {
  local -a words
  local i=1 w split=
  # shellcheck disable=SC2206 # split on whitespace on purpose; globbing is off (set -f above)
  words=($1)
  while ((i < ${#words[@]})); do
    w=${words[i]}
    i=$((i + 1))
    if [[ -n $split ]]; then
      split=
      [[ $w == *C* || $w == *--c* ]] && return 0
    fi
    [[ $w =~ ^(-[0iv]*C|--c) || $w =~ ^(-[0iv]*S|--s[^=]*=).*(C|--c) ]] && return 0
    if [[ $w =~ ^(-[0iv]*S|--s[^=]*)$ ]]; then
      split=1
      continue
    fi
    if [[ $w =~ ^(-[0iv]*[uPLU]|--u[^=]*)$ ]]; then
      i=$((i + 1))
      continue
    fi
    case $w in
      --) return 1 ;;
      -* | *=* | env | */env) ;;
      *) return 1 ;;
    esac
  done
  return 1
}

segments=$(printf '%s\n' "$cmd" \
  | "$(dirname "$0")/lib/strip-shell-text.pl" \
  | perl -0pe 's/(?<!\\)((?:\\\\)*)\\\n/$1/g; s/\$\(/\n/g; s/[(){}`]/\n/g; s/\|\||&&|\|&|;|\||&/\n/g')

while IFS= read -r seg; do
  # Line continuations were spliced above, as bash does (`env \` + newline + `-C x`). Backslashes
  # go here, as bash's quote removal drops them (`\cd`, `env -\-chdir=x`); can only add a deny.
  seg=${seg//\\/}
  seg="${seg#"${seg%%[![:space:]]*}"}"
  [ -z "$seg" ] && continue
  # Skip what introduces the command (#1190): VAR=value assignments, wrappers with their options
  # (`builtin`, `command`, `exec`, `time`, `nohup`, `xargs`, `nice`, `timeout`, …) and keywords
  # (`then`, `do`). The walk stops AT an `env`, which it does not peel, so env_changes_dir reads the
  # segment from there: `exec env -C server git status`. lib/lead-words.sh has the list.
  strip_lead_words "$seg" env
  seg="$lead_rest"
  first="$lead_first"
  case "$first" in
    cd|pushd|popd)
      deny "Refusing '$first': do not change the working directory. Stay in the repo root and pass the directory to the tool instead — go -C server, git -C <dir>, npm -w <workspace>, npm --prefix <dir>, or absolute path arguments; or use the Read/Grep/Glob tools. Blocked segment: $seg"
      ;;
    [Ee][Nn][Vv] | [Gg][Ee][Nn][Vv])
      if env_changes_dir "$seg"; then
        deny "Refusing 'env -C/--chdir': it changes the working directory like cd. Stay in the repo root and pass the directory to the tool instead — git -C <dir>, go -C server, npm --prefix <dir>, or absolute path arguments. Blocked segment: $seg"
      fi
      ;;
  esac
done < <(printf '%s\n' "$segments")

exit 0
