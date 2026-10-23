# Prints one issue per line as "<number><TAB><state><TAB><title>". Works on `gh issue list --json
# number,state,title` output and on the REST sub_issues listing alike, so the followup-tracker and
# refactor-auditor agents and the issue skills can read a result without a quoted --jq program:
#   .claude/bin/gh issue list --state all --json number,state,title --limit 200 | jq -r -f .claude/jq/issue-lines.jq
#   .claude/bin/gh api repos/juthoff/Media-Player/issues/<number>/sub_issues | jq -r -f .claude/jq/issue-lines.jq
# The REST state is lower-case ("open"), the gh one upper-case ("OPEN"); both are printed as given.
.[] | "\(.number)\t\(.state)\t\(.title)"
