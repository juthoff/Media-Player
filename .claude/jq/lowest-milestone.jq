# Scope filter for next-milestone-issue: keeps only the issues of the lowest-numbered milestone
# present in the input and drops every issue with no milestone. The number is read off the M<n>
# prefix of the title, falling back to the milestone number, exactly as rank-issues.jq does. Run it
# after unassigned.jq, so a milestone whose issues are all assigned or blocked yields to the next.
# Issue shape is unchanged so the result pipes on into rank-issues.jq:
#   ... --json number,title,labels,milestone,assignees | jq -f .claude/jq/unassigned.jq | jq -f .claude/jq/lowest-milestone.jq | jq -r -f .claude/jq/rank-issues.jq
def ms: (.milestone.title | capture("^M(?<n>[0-9]+)").n | tonumber)? // .milestone.number;
[ .[] | select(.milestone != null) ] as $all
| if ($all | length) == 0 then []
  else ($all | map(ms) | min) as $low | [ $all[] | select(ms == $low) ]
  end
