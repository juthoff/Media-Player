#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — pre-approve tsc / tsx runs on plan-named temp directories.
#
# A tsc or tsx invocation whose paths all lie in directories listed in .claude/tmp-subdirs.allow
# (named in the plan first; relative entries = project tmp subdirs, absolute entries = anywhere
# under /private/tmp/claude-<uid>/) runs without a prompt. The accepted command shapes are in
# lib/scratch-ts.sh. Anything else gets no decision from this hook, so the other hooks and the
# permission rules decide as usual; a deny from another hook still wins over this allow.
#
# tsc comes from the npm workspaces' hoisted devDependency (node_modules/.bin/tsc after `npm ci`);
# tsx is not a repo dependency, so it runs as `npx tsx` (fetched from the registry on first use).
#
set -euo pipefail
set -f

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# shellcheck source=lib/scratch-ts.sh
. "$(dirname "$0")/lib/scratch-ts.sh"

if is_scratch_ts_command "$cmd"; then
  jq -cn '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"allow",permissionDecisionReason:"tsc/tsx on directories listed in .claude/tmp-subdirs.allow — pre-approved."}}'
fi

exit 0
