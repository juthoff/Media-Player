# Ranks GitHub issues the way the roadmap wants them worked and prints one line per issue,
# best first. Called by every issue skill (next-issue, next-milestone-issue, finish-issue,
# ship-issue, next-frontend-issue, next-server-issue, next-refactor-issue) as
#   .claude/bin/gh issue list ... --json number,title,labels,milestone,assignees | ... | jq -r -f .claude/jq/rank-issues.jq
# The first row it prints is the issue to work.
#
# The ranking, first key that discriminates:
#   1. priority:high from any milestone (it means "blocks the current milestone", so it outranks the roadmap)
#   2. lower milestone number first, read off the M<n> prefix of the title; no milestone sorts last (999)
#   3. higher priority within the milestone: medium > low > very-low > unlabelled
#   4. lowest issue number
# Labels may arrive as objects ({name}) or as plain strings; both are accepted.
def names: [.labels[] | if type == "string" then . else .name end];
def prio: names as $l
  | if   $l | index("priority:high")     then 0
    elif $l | index("priority:medium")   then 1
    elif $l | index("priority:low")      then 2
    elif $l | index("priority:very-low") then 3
    else 4 end;
def ms: if .milestone == null then 999
        else (.milestone.title | capture("^M(?<n>[0-9]+)").n | tonumber)? // .milestone.number
        end;
map({number, title, p: prio, m: ms})
| sort_by(if .p == 0 then [0, .m, .number] else [1, .m, .p, .number] end)
| .[] | "M\(.m)  p\(.p)  #\(.number)  \(.title)"
