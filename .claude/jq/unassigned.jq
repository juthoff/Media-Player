# Keeps only the issues nobody is assigned to and that are not parked as `blocked`, unchanged in
# shape, so the result pipes on into the scope filters and rank-issues.jq. Called by next-issue,
# next-milestone-issue, ship-issue, next-frontend-issue, next-server-issue and next-refactor-issue
# on the "pick up new work" query:
#   .claude/bin/gh issue list --state open --json number,title,labels,milestone,assignees --limit 100 | jq -f .claude/jq/unassigned.jq
# The query carries no --search string (a quoted search is refused by the shell hooks); the
# assignee and label tests run here instead, on the --json output.
def names: [.labels[] | if type == "string" then . else .name end];
[ .[]
  | select((.assignees // []) | length == 0)
  | select(names | index("blocked") | not) ]
