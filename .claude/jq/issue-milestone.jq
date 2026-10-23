# Prints "<number><TAB><milestone title>" for one issue, or "<number><TAB>NO MILESTONE" when it has
# none. Used by the followup-tracker agent to read a milestone back after setting it (the agent
# verifies every milestone assignment rather than trusting the write):
#   .claude/bin/gh issue view <number> --json number,milestone | jq -r -f .claude/jq/issue-milestone.jq
"\(.number)\t\(.milestone.title // "NO MILESTONE")"
