#!/usr/bin/env bash
#
# PreToolUse(Bash) hook, registered with `if: Bash(git *)` and `if: Bash(gh *)` — make sure a
# GitHub credential exists before a command that talks to GitHub runs.
#
# `gh` resolves its account from ~/.config/gh/hosts.yml, not from the repository, and on a private
# repo an unauthorised account gets a 404 while `gh` still exits 0 — so a session with no usable
# token reads "no issues" for a repo full of them. .claude/bin/gh pins the account to the owner of
# `origin` for every call that goes through it; this hook is the backstop for the commands that do
# not (`git push`/`fetch`/`pull`, or a bare `gh`): it looks the owner's token up the same way the
# shim does (`gh auth token --user <owner>`), falls back to the active account, and denies with a
# clear message only when neither yields a token. Commands that do not reach GitHub, and `gh auth`
# itself, are never touched.
#
# ENSURE_GH_ACCOUNT_TOKEN_CMD overrides `gh auth token` (the hook tests stub it with `true`/`false`).
# Deny only; never allows.
#
set -euo pipefail
set -f
# The argument is the deadline for lib/deadline.pl, below the 10 s timeout in settings.json (#923, #927).
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh" 8

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

# Only commands that reach GitHub: a remote git operation, or gh other than `gh auth`.
reaches_github=0
segments=$(printf '%s\n' "$cmd" | "$(dirname "$0")/lib/strip-shell-text.pl" | perl -pe 's/\|\||&&|\|&|;|\||&/\n/g')
while IFS= read -r seg; do
  seg="${seg#"${seg%%[![:space:]]*}"}"
  [ -z "$seg" ] && continue
  while [[ "$seg" =~ ^([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*|env|command|builtin|exec)[[:space:]]+ ]]; do
    seg="${seg#"${BASH_REMATCH[0]}"}"
  done
  first="${seg%%[[:space:]]*}"
  first="${first##*/}"
  case "$first" in
    git)
      if [[ "$seg" =~ ^git([[:space:]]+-C[[:space:]]+[^[:space:]]+)?([[:space:]]+-[^[:space:]]+)*[[:space:]]+(push|fetch|pull|ls-remote)([[:space:]]|$) ]]; then
        reaches_github=1
      fi
      ;;
    gh)
      [[ "$seg" =~ ^gh[[:space:]]+auth([[:space:]]|$) ]] || reaches_github=1
      ;;
  esac
done < <(printf '%s\n' "$segments")
[ "$reaches_github" = 1 ] || exit 0

token_cmd="${ENSURE_GH_ACCOUNT_TOKEN_CMD:-gh auth token}"

# Owner of origin, from the https, ssh and scp-like remote forms (same parse as .claude/bin/gh).
owner=""
remote="$(git -C "${CLAUDE_PROJECT_DIR:-.}" remote get-url origin 2>/dev/null || true)"
if [ -n "$remote" ]; then
  owner="$(printf '%s' "$remote" | perl -pe 's#^(https?://|ssh://)?([^@]+@)?[^:/]+[:/]+([^/]+)/.*#$3#')"
  case "$owner" in
    "$remote" | *[:/]* | "") owner="" ;;
  esac
fi

token=""
if [ -n "$owner" ]; then
  # shellcheck disable=SC2086 # token_cmd is a command plus its arguments
  token="$($token_cmd --user "$owner" 2>/dev/null || true)"
fi
if [ -z "$token" ]; then
  # shellcheck disable=SC2086
  token="$($token_cmd 2>/dev/null || true)"
fi
[ -n "$token" ] && exit 0

deny "No GitHub credential for this repository: 'gh auth token${owner:+ --user $owner}' returned nothing and no account is active. Ask the user to run 'gh auth login' (or 'gh auth login --user ${owner:-<owner of origin>}'), then retry. Until then every GitHub call would silently read an empty result."
