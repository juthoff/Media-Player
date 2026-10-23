# Scope filter for next-frontend-issue: keeps the issues that carry `area:frontend` and carry
# neither `area:server` nor `area:contract`. A contract change regenerates the TypeScript client,
# so an issue that needs one is never frontend-only; those belong to a full /next-issue run.
# Issue shape is unchanged so the result pipes on into rank-issues.jq:
#   ... --json number,title,labels,milestone,assignees | jq -f .claude/jq/unassigned.jq | jq -f .claude/jq/frontend-only.jq | jq -r -f .claude/jq/rank-issues.jq
def names: [.labels[] | if type == "string" then . else .name end];
[ .[]
  | select(names | index("area:frontend"))
  | select(names | index("area:server")   | not)
  | select(names | index("area:contract") | not) ]
