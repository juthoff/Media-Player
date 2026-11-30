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
# whatever happens to be dirty, and indirect staging (under xargs or with
# --pathspec-from-file), whose paths it cannot see.
#
# Line continuations are spliced before any of it is matched, so a path on the
# line after `git add -f … \` is checked like one on the same line.
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/match-status.sh
. "$(dirname "$0")/lib/match-status.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# Splice every line continuation, as bash does before it runs the command (#1123). grep matches line
# by line, so `git add -f foo \` then `.env` on the next line would otherwise slip past every site:
# neither line holds both `git` and the path. An escaped `\\` before a newline is spliced too, which
# can only add a deny, never lose one.
cmd=${cmd//$'\\\n'/}

deny() {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' "$1"
  exit 0
}

# matches reports whether the command matches the extended regex $1: status 0 on a match, 1 on none.
# Any other grep status is an error, not a miss (#925): match_status ends the hook with it, so the
# fail-closed EXIT trap denies. lib/match-status.sh says why the text is piped, not a here-string
# (#1108), and why the step is grep_all.
#
#   matches '\bgit\b'   # `git add x` → 0; `ls` → 1; grep crashes → hook exits 2 → deny
matches() {
  match_status "$cmd" grep_all -E -e "$1"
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

# Indirect staging (#1126): under xargs, or with --pathspec-from-file, the paths arrive on stdin or
# from a file, so none of the checks above can see a `-A`, a `.` or a local-only path among them.
# Refused outright rather than parsed: the paths can come from any pipe or file, which no pattern
# over the command text can follow.
#
# git takes any unambiguous prefix of a long option, so `--pathspec-fr` (the shortest that is not
# also `--pathspec-file-nul`) matches `--pathspec-from-file` and every abbreviation git accepts.
#
#   echo . | xargs git add                     → deny
#   git add --pathspec-from-file=- <<'EOF' …   → deny
#   git add --pathspec-from=- <<'EOF' …        → deny
if matches '\bxargs\b[^|;&]*\bgit\b[^|;&]*\b(add|stage|commit|rm)\b|git\b[^|;&]*\b(add|stage|commit|rm)\b[^|;&]*--pathspec-fr'; then
  deny "Broad or indirect git staging: xargs and --pathspec-from-file stage paths this hook cannot see. Stage explicit paths instead."
fi

exit 0
