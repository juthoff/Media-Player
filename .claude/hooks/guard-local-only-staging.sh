#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — keep local-only and credential files out of git.
#
# The shared Claude Code config (.claude/agents, .claude/commands,
# .claude/hooks, .claude/settings.json) is tracked deliberately, so that every
# clone gets the same agents and slash commands. Two things under .claude/ are
# NOT shared and must never be staged:
#   - settings.local.json   — per-machine tool approvals Claude Code writes for
#                             this user; committing it puts every future local
#                             approval into a diff
#   - scheduled_tasks.lock  — runtime state
# Both are in .gitignore; this hook is the second layer, because an explicit
# `git add -f` or a path typed by hand slips past .gitignore.
#
# It also denies credential-shaped paths (mirroring the Read deny list in
# settings.json) and broad adds (git add/stage with . / :/ / -A, bundled or not /
# --all or an abbreviation / --no-ignore-removal) that would sweep in whatever
# happens to be dirty, and indirect staging (under xargs or with
# --pathspec-from-file), whose paths it cannot see. git aliases for a staging
# verb are expanded before any of it is matched, and defining one is denied
# (#1130).
#
# Line continuations are spliced before any of it is matched, so a path on the
# line after `git add -f … \` is checked like one on the same line. The bodies of
# quoted heredocs are dropped first, so a `git commit -F - <<'EOF'` message that
# mentions a staging shape is not denied (#1131).
#
# Emits a PreToolUse "deny" decision on a match; silent otherwise. It only ever
# denies, never allows.
#
set -euo pipefail
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/match-status.sh
. "$(dirname "$0")/lib/match-status.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

# Drop the bodies of quoted heredocs and splice every line continuation outside them, as bash does
# before it runs the command (lib/drop-quoted-heredoc-bodies.pl).
#   - A `<<'EOF'` body is data, so a commit message that mentions `git add -A`, `xargs git add` or
#     `alias.ap add` is not matched as if it ran (#1131).
#   - grep matches line by line, so `git add -f foo \` then `.env` on the next line would otherwise
#     slip past every site: neither line holds both `git` and the path (#1123).
# On anything the helper does not model it splices every continuation and drops nothing, which can
# only add a deny. A perl that fails ends the hook here, and the fail-closed trap denies.
cmd=$(printf '%s' "$cmd" | "$(dirname "$0")/lib/drop-quoted-heredoc-bodies.pl")

deny() {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}' "$1"
  exit 0
}

# matches reports whether the command matches the extended regex $1: status 0 on a match, 1 on none.
# Any other grep status is an error, not a miss (#925): match_status ends the hook with it, so the
# fail-closed EXIT trap denies. lib/match-status.sh says why the text is piped, not a here-string
# (#1108), and why the step is grep_all.
#
#   matches '\bgit\b'   # `git add x` → 0; `ls` → 1; grep crashes → hook exits 2 → deny
matches() {
  match_status "$cmd" grep_all -E -e "$1"
}

# Only consider commands that invoke git at all.
matches '\bgit\b' || exit 0

# Expand git aliases (#1130). `git ap -A` after `git config alias.ap add` names no staging verb, so
# the gate below would let it through before any check ran. For every alias whose value names a
# staging verb, each `git … <alias> <args>` in the command gets a line `git <value> <args>` appended,
# and every check below then sees the expansion. Appending can only add a deny, never lose one.
#
# `git config --list`, not `--get-regexp`: the latter exits 1 both for "no alias" and for many real
# failures, so a broken git would read as no aliases. Here any non-zero status ends the hook, and the
# fail-closed trap denies. Read through a process substitution, not a here-string (#1108).
#
#   alias.ap=add,   `git -C server ap .`  → appends `git add  .`  → Broad deny
#   alias.aa=add -A, `git aa`             → appends `git add -A`  → Broad deny
#
# git looks an alias up case-insensitively (`git AA` runs alias.aa), hence nocasematch. An alias
# may also be `[alias "<name>"] command = <value>`, listed as alias.<name>.command, whose name can
# hold any character: it is matched quoted, so literally, never as regex. The alias ends at any
# character a name does not continue with, so `git aa>/dev/null` is a use too.
config=$(git config --list) || exit
# The alias as a whole word after `git` and any global options, then its arguments (group 3) up to
# the next command separator. In variables because a bash regex with spaces cannot be inline.
pre_re="(^|[^[:alnum:]_.-])git[[:space:]]([^|;&]*[[:space:]])?"
post_re="([^[:alnum:]_.|;&-][^|;&]*)?([|;&]|$)"
# On for the whole loop, so every [[ ]] in it ignores case: harmless for the entry and verb tests
# (git config --list prints keys in lower case, and over-matching a verb only adds a deny), but
# anything added inside the loop inherits it. The grep checks below never see it.
shopt -s nocasematch
while IFS= read -r entry; do
  # A plain alias name is a config key, so letters, digits and `-` only: that keeps
  # `alias.sa.command=add` from reading as an alias named `sa.command` in the first branch.
  [[ $entry =~ ^alias\.([[:alnum:]-]+)=(.*)$ || $entry =~ ^alias\.([^=]+)\.command=(.*)$ ]] || continue
  alias_name=${BASH_REMATCH[1]}
  alias_value=${BASH_REMATCH[2]}
  [[ $alias_value =~ (^|[^[:alnum:]_-])(add|stage|commit|rm)([^[:alnum:]_-]|$) ]] || continue
  rest=$cmd
  while [[ $rest =~ $pre_re"$alias_name"$post_re ]]; do
    # Group 2 is longest-match, so in `git ap -A notes ap` the alias it matched is the last `ap` and
    # the first one's `-A` sits in group 2; carrying it keeps that use's arguments in the expansion.
    # The spaces are load-bearing: the checks below need whitespace before a flag or path (`add -A`).
    # Group 2 also carries global options, so `git -C . ap x` expands to `git add -C . x` and is
    # denied as Broad: a known false positive, accepted because it errs towards a deny.
    cmd+=$'\n'"git ${alias_value} ${BASH_REMATCH[2]} ${BASH_REMATCH[3]}"
    rest=${rest#*"${BASH_REMATCH[0]}"}
  done
done < <(printf '%s\n' "$config")
shopt -u nocasematch

# Does this command stage, commit, or remove anything? If not, nothing to guard.
matches 'git\b[^|;&]*\b(add|stage|commit|rm)\b' || exit 0

# Defining an alias for a staging verb (#1130): a later `git <alias> -A` in this same call, as with
# `git -c alias.ap=add ap -A`, runs before the alias is in any config the expansion above reads, and
# one written with `git config` would let the next call name no verb at all.
# The section name is case-insensitive (`ALIAS.ap`), and `alias.<name>.command` defines one too.
# The `alias|` branch is redundant with the bracketed one on purpose: it puts the literal `alias` in
# grep's arguments, which is how the GREP_FAIL_ON=alias fail-closed case reaches this site.
if matches '\b(alias|[Aa][Ll][Ii][Aa][Ss])\.[^[:space:]=|;&]+(=|[[:space:]])[^|;&]*\b(add|stage|commit|rm)\b'; then
  deny "Defining a git alias for add, stage, commit or rm hides staging from this hook. Run the git verb itself with explicit paths."
fi

# Per-machine Claude Code state — tracked siblings are fine, these are not.
if matches 'git\b[^|;&]*\b(add|stage|commit|rm)\b[^|;&]*(settings\.local\.json|scheduled_tasks\.lock)'; then
  deny "settings.local.json and scheduled_tasks.lock are per-machine state and stay out of git. Stage the shared config (.claude/agents, .claude/commands, .claude/hooks, .claude/settings.json) instead."
fi

# Credential-shaped paths, mirroring the Read deny list in settings.json.
if matches 'git\b[^|;&]*\b(add|stage|commit|rm)\b[^|;&]*(\.env([^[:alnum:]]|$)|\.env\.|\.key([^[:alnum:]]|$)|\.pem([^[:alnum:]]|$)|\.pfx([^[:alnum:]]|$)|id_rsa|\.smbcredentials|addon/[^[:space:]]*options\.json)'; then
  deny "That path looks like a credential or secret (.env, key/cert, SMB credentials, add-on options). Do not commit it."
fi

# Broad add that would sweep in whatever is dirty, under `add` or its synonym `stage` (#1130):
#   -A, and any bundle of short flags holding it (-fA, -uA): no `git add` short flag takes an
#       argument, so an A in a bundle is always -A
#   --all and its abbreviations --al, --a; --no-ignore-removal (the same as --all) down to
#       --no-ignore-r, its shortest unambiguous prefix
#   the pathspecs `.` and `:/` (the root), each as a whole word, so `:/server/main.go` passes
# A word ends at anything a path does not continue with, not only whitespace: `git add -A;ls`,
# `git add .&&…` and `git add -A>/dev/null` stage the tree as surely as `git add -A`.
if matches 'git\b[^|;&]*\b(add|stage)\b[^|;&]*[[:space:]](-[[:alnum:]]*A[[:alnum:]]*|--al?l?|--no-ignore-r[[:alpha:]-]*|\.|:/)([^[:alnum:]_./~-]|$)'; then
  deny "Broad 'git add' sweeps in unrelated and local-only files. Stage explicit paths instead."
fi

# Indirect staging (#1126): under xargs, or with --pathspec-from-file, the paths arrive on stdin or
# from a file, so none of the checks above can see a `-A`, a `.` or a local-only path among them.
# Refused outright rather than parsed: the paths can come from any pipe or file, which no pattern
# over the command text can follow.
#
# git takes any unambiguous prefix of a long option, so `--pathspec-fr` (the shortest that is not
# also `--pathspec-file-nul`) matches `--pathspec-from-file` and every abbreviation git accepts.
#
#   echo . | xargs git add                     → deny
#   git add --pathspec-from-file=- <<'EOF' …   → deny
#   git add --pathspec-from=- <<'EOF' …        → deny
if matches '\bxargs\b[^|;&]*\bgit\b[^|;&]*\b(add|stage|commit|rm)\b|git\b[^|;&]*\b(add|stage|commit|rm)\b[^|;&]*--pathspec-fr'; then
  deny "Broad or indirect git staging: xargs and --pathspec-from-file stage paths this hook cannot see. Stage explicit paths instead."
fi

exit 0
