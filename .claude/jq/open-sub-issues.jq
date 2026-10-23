# Counts the open sub-issues of an issue. Called by next-refactor-issue to skip tracking parents
# (the refactor-auditor files one parent issue per audit category with the findings as
# sub-issues; a parent with open sub-issues is not itself work):
#   .claude/bin/gh api repos/juthoff/Media-Player/issues/<number>/sub_issues | jq -f .claude/jq/open-sub-issues.jq
# A non-zero count means skip the candidate. The repo is written literally: placeholders are denied.
[ .[] | select(.state == "open") ] | length
