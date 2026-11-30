#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — keep local-only and credential files out of git.
#
# The shared Claude Code config (.claude/agents, .claude/commands,
# .claude/hooks, .claude/settings.json) is tracked deliberately, so that every
# clone gets the same agents and slash commands. Two things under .claude/ are
# NOT shared and must never be staged:
#   - settings.local.json   — per-machine tool approvals Claude Code writes for
#                             this user; committing it puts every future local
#                             approval into a diff
#   - scheduled_tasks.lock  — runtime state
# Both are in .gitignore; this hook is the second layer, because an explicit
# `git add -f` or a path typed by hand slips past .gitignore.
#
# It also denies credential-shaped paths (mirroring the Read deny list in
# settings.json) and broad adds (git add . / -A / --all) that would sweep in
# whatever happens to be dirty.
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

deny() {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' "$1"
  exit 0
}

# matches reports whether the command matches the extended regex $1: status 0 on a match, 1 on none.
# Any other grep status is an error, not a miss (#925), so it ends the hook with that status and the
# fail-closed EXIT trap denies; it exits rather than returns because `set -e` is off in the `if` and
# `||` contexts every caller uses.
# Here-string, not `printf | grep -q`: GNU grep -q exits at the first match, and under pipefail the
# printf it leaves writing to a closed pipe dies of SIGPIPE, which turns a match into a miss.
#
#   matches '\bgit\b'   # `git add x` → 0; `ls` → 1; grep crashes → hook exits 2 → deny
matches() {
  local status=0
  grep -Eq "$1" <<< "$cmd" || status=$?
  [ "$status" -le 1 ] || exit "$status"
  return "$status"
}

# Only consider commands that invoke git at all.
matches '\bgit\b' || exit 0

# Does this command stage, commit, or remove anything? If not, nothing to guard.
matches 'git\b[^|;&]*\b(add|stage|commit|rm)\b' || exit 0

# Per-machine Claude Code state — tracked siblings are fine, these are not.
if matches 'git\b[^|;&]*\b(add|stage|commit|rm)\b[^|;&]*(settings\.local\.json|scheduled_tasks\.lock)'; then
  deny "settings.local.json and scheduled_tasks.lock are per-machine state and stay out of git. Stage the shared config (.claude/agents, .claude/commands, .claude/hooks, .claude/settings.json) instead."
fi

# Credential-shaped paths, mirroring the Read deny list in settings.json.
if matches 'git\b[^|;&]*\b(add|stage|commit|rm)\b[^|;&]*(\.env([^[:alnum:]]|$)|\.env\.|\.key([^[:alnum:]]|$)|\.pem([^[:alnum:]]|$)|\.pfx([^[:alnum:]]|$)|id_rsa|\.smbcredentials|addon/[^[:space:]]*options\.json)'; then
  deny "That path looks like a credential or secret (.env, key/cert, SMB credentials, add-on options). Do not commit it."
fi

# Broad add (git add . / -A / --all) that would sweep in whatever is dirty.
if matches 'git\b[^|;&]*\badd\b[^|;&]*([[:space:]](-A|--all)([[:space:]]|$)|[[:space:]]\.([[:space:]]|$))'; then
  deny "Broad 'git add' sweeps in unrelated and local-only files. Stage explicit paths instead."
fi

exit 0
