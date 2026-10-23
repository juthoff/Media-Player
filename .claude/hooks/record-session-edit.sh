#!/usr/bin/env bash
#
# PostToolUse(Edit|Write|MultiEdit|NotebookEdit) hook — remember which files this session edited.
#
# Appends the edited file, relative to the repo root, to
#   $SESSION_EDITS_DIR/<session_id>.txt   (default: the session-edits subdir of the project tmp
#                                          dir, see lib/allow-list.sh and .claude/tmp-subdirs.allow)
# review-nudge.sh (Stop) intersects the working tree's changes with this list, so the review
# pipeline only runs on this session's own work — not on another session's or the user's
# uncommitted changes in the same tree. Subagent tool calls carry the parent's session_id, so their
# edits count as this session's too.
#
# Never blocks and never prints: a failure here must not get in the way of an edit.
#
set -uo pipefail

input=$(cat)
session=$(printf '%s' "$input" | jq -r '.session_id // empty')
file=$(printf '%s' "$input" | jq -r '.tool_input.file_path // .tool_input.notebook_path // empty')
[ -n "$session" ] && [ -n "$file" ] || exit 0

root="${CLAUDE_PROJECT_DIR:-.}"
case "$file" in
  "$root"/*) file="${file#"$root"/}" ;;
  /*) exit 0 ;; # outside the repo: never part of its working tree
esac

# shellcheck source=lib/allow-list.sh
. "$(dirname "$0")/lib/allow-list.sh"

dir="${SESSION_EDITS_DIR:-$(tmp_prefix)/session-edits}"
mkdir -p "$dir" 2>/dev/null || exit 0
printf '%s\n' "$file" >> "$dir/$session.txt" 2>/dev/null
exit 0
