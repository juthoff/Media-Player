#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — the merge gate that branch protection would be.
#
# `main` has no branch protection on the repo's current GitHub plan, so nothing on the server stops
# a red PR from being merged. This hook stands in for it on the agent side, for every
# `gh pr merge` segment of a command, also behind `env`, `command` or `GH_REPO=…` and with `-R/--repo`:
#   - `--auto` / `--admin` → deny. No auto-merge (it would merge later, without a human), no bypass.
#   - checks red or pending → deny, naming the checks. `gh pr checks` exits 0 only when every check
#     passed (1 = failed, 8 = pending). The PR number and repo are taken from wherever they stand
#     among the flags, so the hook checks the PR that is merged, not the current branch's.
#   - checks green → ask. A human confirms every merge, and because this hook answers "ask", no
#     allow rule or standing approval (e.g. inside /loop) can turn the merge into a silent one.
# Merges through `gh api` (REST pulls/N/merge, pulls/N/merge-async or repos/O/R/merges, GraphQL
# mergePullRequest / enablePullRequestAutoMerge / mergeBranch) are denied outright: they go around
# `gh pr merge`. That includes the merge-async workaround for a PR that had a stack — such a PR is
# un-stacked first or merged by the user outside Claude. The parsing lives in lib/pr-merge-check.pl.
#
# GUARD_PR_MERGE_CHECKS_CMD overrides `gh pr checks` (the hook tests stub it with `true` / `false`
# and test/fixtures/checks-pass-only-12.sh). Project hooks also fire for subagent tool calls.
#
set -euo pipefail
set -f
# The argument is the deadline for lib/deadline.pl, below the 30 s timeout in settings.json: a
# hanging `gh pr checks` ends in a deny, never in a merge the timeout let through (#923, #927).
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh" 25

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

decide() {
  jq -cn --arg d "$1" --arg reason "$2" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:$d,permissionDecisionReason:$reason}}'
  exit 0
}

checks_cmd="${GUARD_PR_MERGE_CHECKS_CMD:-gh pr checks}"
lib="$(dirname "$0")/lib"

# Heredoc bodies go first (a PR body mentioning "gh pr merge" is not a command); quoted words stay,
# so a GraphQL query or an API path in quotes is still read.
merges=$(printf '%s\n' "$cmd" | "$lib/strip-shell-text.pl" --heredoc-only | "$lib/pr-merge-check.pl")
[ -z "$merges" ] && exit 0

asked=""
while IFS=$'\t' read -r kind a b; do
  [ "$kind" = "DENY" ] && decide deny "$a"
  pr="${a#-}"
  repo="${b#-}"
  # shellcheck disable=SC2086 # checks_cmd is a command plus its arguments
  if ! checks_out=$($checks_cmd $pr ${repo:+--repo "$repo"} 2>&1); then
    decide deny "Refusing to merge${pr:+ PR $pr}${repo:+ in $repo}: its checks are not all green (red or still pending). Red CI is never merged; main has no branch protection on the current plan, so this hook is the gate. Check output:
$(printf '%s\n' "$checks_out" | tail -n 15)"
  fi
  asked="${asked:+$asked, }${pr:-the PR of the current branch}"
done < <(printf '%s\n' "$merges")

decide ask "Checks are green for $asked. Merging to main is irreversible and always needs a human confirmation for this specific merge."
