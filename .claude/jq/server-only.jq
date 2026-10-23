# Scope filter for next-server-issue: keeps the issues that carry `area:server` and carry neither
# `area:frontend` nor `area:contract`. An OpenAPI change regenerates the TypeScript client too, so
# a contract issue is never server-only; those belong to a full /next-issue run.
# Issue shape is unchanged so the result pipes on into rank-issues.jq:
#   ... --json number,title,labels,milestone,assignees | jq -f .claude/jq/unassigned.jq | jq -f .claude/jq/server-only.jq | jq -r -f .claude/jq/rank-issues.jq
def names: [.labels[] | if type == "string" then . else .name end];
[ .[]
  | select(names | index("area:server"))
  | select(names | index("area:frontend") | not)
  | select(names | index("area:contract") | not) ]
