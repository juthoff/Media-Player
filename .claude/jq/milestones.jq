# Prints every milestone as "<number><TAB><exact title><TAB><open issues><TAB><description>", one per
# line, so a follow-up can be matched against the descriptions and filed with the exact milestone
# (the titles carry a spaced hyphen, `M3 - Serving`, so a remembered `M3` fails; the REST issue
# payload takes the number). Called by the follow-up step of every issue skill and by the
# followup-tracker and refactor-auditor agents:
#   .claude/bin/gh api repos/juthoff/Media-Player/milestones | jq -r -f .claude/jq/milestones.jq
# The repo is written literally: `:owner/:repo` and `{owner}/{repo}` placeholders are denied.
.[] | "\(.number)\t\(.title)\t\(.open_issues)\t\(.description // "")"
