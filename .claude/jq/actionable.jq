# Drops issues parked with the `blocked` label and keeps everything else unchanged, so the result
# can be piped on into frontend-only.jq / server-only.jq and rank-issues.jq. Called by ship-issue,
# next-frontend-issue, next-server-issue and next-refactor-issue on the "assigned to me" query:
#   .claude/bin/gh issue list --state open --assignee @me --json number,title,labels,milestone,assignees | jq -f .claude/jq/actionable.jq
# A `blocked` issue waits for a human decision and is never re-picked by a skill.
def names: [.labels[] | if type == "string" then . else .name end];
[ .[] | select(names | index("blocked") | not) ]
