#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — `gh` only through .claude/bin/gh.
#
# A bare `gh` runs as whichever account ~/.config/gh/hosts.yml marks active, and on a machine with
# more than one login that account may not see this private repo: GitHub answers 404, `gh pr list`
# prints "Could not resolve to a Repository" and still exits 0. .claude/bin/gh pins every call to
# the owner of `origin`. ensure-gh-account.sh cannot catch the bypass — it only checks that *some*
# token exists, and `gh auth token --user <owner>` succeeding says nothing about which account a
# bare `gh` will actually use — so this hook refuses the bare call itself.
#
# A match is a segment whose command word has the basename `gh` (behind `VAR=…`, `env`, `command`,
# `builtin` or `exec` included) and is not the shim — `.claude/bin/gh`, `./.claude/bin/gh` or
# `$CLAUDE_PROJECT_DIR/.claude/bin/gh`. `gh auth …` passes: it is about account state itself and
# must stay unpinned. Heredoc bodies and quoted text are stripped first, so a commit message that
# says "gh pr create" passes.
#
# Deny only; never allows.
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

shim_abs="${CLAUDE_PROJECT_DIR:-.}/.claude/bin/gh"

segments=$(printf '%s\n' "$cmd" | "$(dirname "$0")/lib/strip-shell-text.pl" | perl -pe 's/\|\||&&|\|&|;|\||&/\n/g')
while IFS= read -r seg; do
  seg="${seg#"${seg%%[![:space:]]*}"}"
  [ -z "$seg" ] && continue
  while [[ "$seg" =~ ^([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*|env|command|builtin|exec)[[:space:]]+ ]]; do
    seg="${seg#"${BASH_REMATCH[0]}"}"
  done
  first="${seg%%[[:space:]]*}"
  [ "${first##*/}" = gh ] || continue
  case "$first" in
    .claude/bin/gh | ./.claude/bin/gh | "$shim_abs") continue ;;
  esac
  [[ "$seg" =~ ^[^[:space:]]+[[:space:]]+auth([[:space:]]|$) ]] && continue
  deny "Call .claude/bin/gh, not bare gh: the active gh account may not see this private repo, and gh answers its 404 with exit 0 — a silent wrong result. .claude/bin/gh takes the same arguments and pins the token to the owner of origin. Only gh auth stays bare."
done < <(printf '%s\n' "$segments")

exit 0
