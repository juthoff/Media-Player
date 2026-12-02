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
# (#1130). Aliases are read from the cwd and from every `git -C` target, since
# git takes them from the directory it runs in (#1137), and from every
# `--git-dir` it is pointed at (#1147).
#
# An environment prefix that moves git's config (GIT_DIR, GIT_CONFIG*, HOME, XDG_CONFIG_HOME) before
# a git command word is denied outright, since the aliases it brings in cannot be read (#1176).
# Naming help.autocorrect after git (-c, --config-env, git config) is denied too: it makes git run
# the closest command for a misspelt verb, so `git stge -A` stages without naming a verb (#1135). A
# value already in a config file is not detected.
#
# The absolute repository root as a pathspec (the project dir, the cwd's repository, and the
# repository of every `git -C` target), alone or followed by only `.` and `/`, is the whole tree and
# is denied like `.` (#1188).
#
# A forced add (-f, --force or an abbreviation, bundled or not) beside the pathspec `.claude`,
# `.claude/` or `:/.claude` is denied, as that stages settings.local.json past .gitignore (#1187).
# Only those three spellings: -f with another directory or a path under .claude is not denied.
#
# Plumbing that stages paths from stdin is refused outright, as xargs and --pathspec-from-file are
# (#1128): `git update-index --stdin` and `--index-info`, and `git apply --cached`. `update-index`
# and `apply` join the staging verbs, so aliases for them are expanded and defined-alias checks apply.
# Both count only in the git subcommand position, and apply only with --cached, --index or --3way, so
# `git stash apply -- .env` and a plain `git apply x.env.patch` are judged as what they are (#1210).
#
# An alias whose value is another alias that stages (`aq = ap`, `ap = add`) is resolved to a fixed
# point, in at most ten passes; a chain longer than that, or an alias that refers to itself, is
# denied (#1189). An alias named like a verb the guard knows (`commit = commit -v`) shadows a
# built-in, which git ignores, so it is skipped and never counts toward the cap (#1140).
#
# Line continuations are spliced before any of it is matched, so a path on the
# line after `git add -f … \` is checked like one on the same line. The bodies of
# quoted heredocs are dropped first, so a `git commit -F - <<'EOF'` message that
# mentions a staging shape is not denied (#1131). Backslashes are then removed and the word `git` is
# lower-cased, so `g\it add -A`, `GIT add -A` and `git -\C dir ap -A` are matched as the shell and
# a case-insensitive filesystem run them (#1144, #1177).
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

# Normalise the command once, so every check below sees what the shell and the filesystem make of it
# (#1144, #1177). Quotes are refused repo-wide by deny-quotes.sh, so a backslash is the one way left
# to write a word the shell reads differently from the text:
#   - every backslash is removed, as bash removes the one before an ordinary character: `g\it` runs
#     git, and `git -\C dir ap -A` or `--git-dir=a\b` name a target the option peeling never read.
#     An escaped backslash loses both, which only changes a word towards one a check can match.
#   - `git` as a command word is lower-cased, since the default APFS volume is case-insensitive and
#     `GIT add -A` runs git. Only that word: `-C` is not `-c`, and paths keep their case.
# A perl that fails ends the hook here, and the fail-closed trap denies.
cmd=$(printf '%s' "$cmd" | perl -pe 's/\\//g; s/(?<![\w.-])git(?!\w)/git/gi')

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

# An environment assignment that moves where git reads its config from, ahead of a git command word
# in the same segment (#1176): GIT_DIR, GIT_COMMON_DIR and GIT_CONFIG, GIT_CONFIG_GLOBAL, _SYSTEM,
# _COUNT, _KEY_n, _VALUE_n and _PARAMETERS, and HOME and XDG_CONFIG_HOME, which locate the global
# file. `GIT_DIR=sub git ap -A` or `env GIT_DIR=/abs/.git git ap -A` runs an alias the config read
# below never sees, so `-A` stages the tree. Denied outright, as any such prefix is, rather than
# followed to the config it names: no check can tell a staging alias from a harmless one from here.
# Setting the variable on a command that is not git, or on its own, is not matched.
#
#   GIT_DIR=.git git ap -A          → deny
#   env GIT_CONFIG_GLOBAL=f git x   → deny
#   GIT_PAGER=cat git status        → no deny
if matches '(^|[^[:alnum:]_])(GIT_(DIR|COMMON_DIR|CONFIG[[:alnum:]_]*)|XDG_CONFIG_HOME|HOME)=[^|;&]*(^|[^[:alnum:]_.-])git([[:space:]]|$)'; then
  deny "An environment variable that moves git's config (GIT_DIR, GIT_CONFIG*, HOME, XDG_CONFIG_HOME) before git hides its aliases from this hook. Run git without it, with -C and explicit paths."
fi

# verbs is the staging verb alternation every check below interpolates (#1138), so a change to the
# set is made once. The expanded pattern still hands grep the literal `stage`, which the
# GREP_FAIL_ON=stage fail-closed case relies on.
verbs='(add|stage|commit|rm|update-index|apply)'

# git_staging_re is `git` up to and including the staging verb, for the checks that look at what the
# verb is given (#1210). add, stage, commit and rm match as any word after git, as they always did.
# update-index and apply match only in the subcommand position, after git and its global options, so
# `git stash apply -- .env` and `git log --grep apply` are no staging at all; and apply only when it
# also carries a flag that writes the index (--cached, --index, --3way, -3, or an abbreviation git
# accepts), since a plain `git apply x.env.patch` changes the working tree alone. Wrapped in a group
# by every user, as it is an alternation. The literal `stage` stays in it, which the
# GREP_FAIL_ON=stage fail-closed case relies on.
#
# git_opts_re is the global options between `git` and its subcommand: -C, -c and the other options
# that take a separate argument, which split_global_options below also lists, and any other -word.
git_opts_re='([[:space:]]+(-C|-c|--config-env|--git-dir|--work-tree|--namespace|--attr-source)[[:space:]]+[^[:space:]|;&]+|[[:space:]]+-[^[:space:]|;&]*)*'
git_staging_re='git\b[^|;&]*\b(add|stage|commit|rm)\b|git'"$git_opts_re"'[[:space:]]+(update-index\b|apply\b[^|;&]*[[:space:]](--(ca(c(h(e(d)?)?)?)?|ind(e(x)?)?|3(w(a(y)?)?)?)|-[^-[:space:]]*3[^[:space:]]*)([[:space:]=]|[|;&]|$))'

# git_word_re is `git` as a whole command word followed by whitespace (#1150): not the tail of a name
# like `.git` or `my-git`. The -C pass and the alias expansion below both build on it.
git_word_re='(^|[^[:alnum:]_.-])git[[:space:]]'

# split_global_options splits the text after `git` into the global options git reads before the
# subcommand (g_prefix) and everything after them (g_rest), and sets g_dir to the directory the
# `-C` options name, chained as git chains them: an absolute path replaces, a relative one is
# appended (#1137). g_dir is "" when no -C names one. g_git_dir is the last --git-dir, in either
# form, relative to g_dir as git resolves it (#1147), or "". Both halves come back with their words joined
# by single spaces, g_prefix with a trailing one when it is not empty: every check downstream
# matches words, never the whitespace between them.
# The options that take a separate argument are listed; any other `-…` word stands alone, so in
# `git -p ap -A` the `ap` is not read as -p's argument. One layer of surrounding quotes and a
# leading `~`, `~+` or `~-` are undone on a -C argument and a separate --git-dir argument as the shell
# would, but not on an attached `--git-dir=~/x`, where no shell expands a tilde (#1179); anything
# stranger (a quoted path with a space) is not modelled and simply names no existing directory.
# Only a word followed by whitespace is peeled: the last word of a text with no trailing whitespace
# stays in g_rest, as an option whose argument has not been typed yet.
# Case-sensitive whatever the caller has set: `case` obeys nocasematch, and `-c` is not `-C`.
#
# The text is split into words once and walked by index (#1149): peeling by re-slicing the rest of
# the text after every option was quadratic, and `git` followed by 30000 ` -x` ran out the deadline.
#
#   split_global_options '-C a -C b ap -A '  → g_prefix='-C a -C b ', g_rest='ap -A', g_dir=a/b
#   split_global_options 'ap -A notes '      → g_prefix='', g_rest='ap -A notes', g_dir=''
split_global_options() {
  local was_nocase= was_noglob= word arg i=0 n peelable
  local -a words
  local IFS=$' \t\n'
  shopt -q nocasematch && was_nocase=1
  shopt -u nocasematch
  [[ $- == *f* ]] && was_noglob=1
  set -f
  # shellcheck disable=SC2206 # split on whitespace on purpose; globbing is off for the assignment
  words=($1)
  [[ -n $was_noglob ]] || set +f
  n=${#words[@]}
  peelable=$n
  [[ $1 =~ [[:space:]]$ ]] || peelable=$((n - 1))
  g_prefix= g_dir= g_git_dir=
  while ((i < peelable)) && [[ ${words[i]} == -* ]]; do
    word=${words[i]}
    g_prefix+=$word' '
    i=$((i + 1))
    case $word in
      # --git-dir's attached form (#1147); its separate form is in the list below.
      --git-dir=*) arg=${word#--git-dir=} ;;
      # The options git's handle_options() reads with a separate argument. One missing here ends
      # the peel at its argument, so any -C after it is never read and its aliases are missed.
      -C|-c|--config-env|--git-dir|--work-tree|--namespace|--attr-source)
        # An option at the very end has no argument word yet: nothing more to peel.
        ((i < peelable)) || break
        arg=${words[i]}
        g_prefix+=$arg' '
        i=$((i + 1))
        ;;
      *) continue ;;
    esac
    [[ $word == -C || $word == --git-dir* ]] || continue
    if [[ ${#arg} -ge 2 && ( $arg == \"*\" || $arg == \'*\' ) ]]; then
      arg=${arg:1:${#arg}-2}
    fi
    # `~`, `~+` (the shell's PWD) and `~-` (its OLDPWD), alone or before a `/`, as bash expands
    # them (#1148). The hook's own PWD and OLDPWD stand in for the shell's, as its cwd already does
    # for a relative -C; an unset OLDPWD leaves `~-` as written, naming no directory.
    # Not on an attached --git-dir=<path>: that is not an assignment word, so neither bash nor zsh
    # expands a tilde there and git reads the relative path `~/x` as written (#1179).
    if [[ $word == --git-dir=* ]]; then
      :
    elif [[ $arg == '~' || $arg == '~/'* ]]; then
      arg=${HOME-}${arg:1}
    elif [[ $arg == '~+' || $arg == '~+/'* ]]; then
      arg=$PWD${arg:2}
    elif [[ ( $arg == '~-' || $arg == '~-/'* ) && -n ${OLDPWD-} ]]; then
      arg=$OLDPWD${arg:2}
    fi
    # `git -C ''` is a no-op in git too.
    [[ -n $arg ]] || continue
    # git reads its config from the git dir (#1147). The last --git-dir wins, and git resolves a
    # relative one after every -C, so the caller reads it from g_dir.
    if [[ $word == --git-dir* ]]; then
      g_git_dir=$arg
      continue
    fi
    if [[ $arg == /* || -z $g_dir ]]; then
      g_dir=$arg
    else
      g_dir=$g_dir/$arg
    fi
  done
  # Guarded, as an empty array is "unbound" under set -u before bash 4.4 (see read_config).
  g_rest=
  ((i >= n)) || g_rest="${words[*]:i}"
  if [[ -n $was_nocase ]]; then
    shopt -s nocasematch
  fi
}

# Expand git aliases (#1130). `git ap -A` after `git config alias.ap add` names no staging verb, so
# the gate below would let it through before any check ran. For every alias whose value names a
# staging verb, each `git … <alias> <args>` in the command gets a line `git <value> <args>` appended,
# and every check below then sees the expansion. Appending can only add a deny, never lose one.
#
# `git config --list`, not `--get-regexp`: the latter exits 1 both for "no alias" and for many real
# failures, so a broken git would read as no aliases. Here any non-zero status ends the hook, and the
# fail-closed trap denies. Read through a process substitution, not a here-string (#1108).
#
#   alias.ap=add,   `git -C server ap .`  → appends `git -C server add  .`  → Broad deny
#   alias.aa=add -A, `git aa`             → appends `git add -A`            → Broad deny
#   alias.ap=add,   `git -C . ap x`       → appends `git -C . add  x`       → no deny
#
# git looks an alias up case-insensitively (`git AA` runs alias.aa), hence nocasematch. An alias
# may also be `[alias "<name>"] command = <value>`, listed as alias.<name>.command, whose name can
# hold any character: it is matched quoted, so literally, never as regex. The alias ends at any
# character a name does not continue with, so `git aa>/dev/null` is a use too.
#
# The aliases git applies are the ones of the directory it runs in, and for `git -C <dir>` that is
# <dir>, with its own local config and any includeIf that matches there (#1137). So the config read
# is the cwd's plus that of every existing -C target in the command, each read once. The union
# applies to every use, which can only over-match an alias towards a deny. A -C target that is not
# a directory is skipped: git cannot change into it either, so that call stages nothing.
#
# read_config prints the config git applies in directory $1 ("" for the cwd), one entry per line
# with \001 between key and value (#1134). Read with -z, since --list prints a newline inside a value
# raw and a value such as `!git add \` + newline + `-A` would otherwise be seen by its first line
# alone: tr turns each record's NUL into the line end and every newline within it into \001, which
# the loop below turns back. pipefail carries a failing git's status out of the pipeline.
#
#   read_config ''      → alias.nl\001!git add \\\001-A   (for `nl = "!git add \\\n-A"`)
#
# $2, when set, is a --git-dir to read the config from instead (#1147), relative to $1 as git takes it.
read_config() {
  local -a opts=()
  [[ -z $1 ]] || opts+=(-C "$1")
  [[ -z ${2-} ]] || opts+=(--git-dir="$2")
  # The +-form, as an empty array is "unbound" under set -u before bash 4.4.
  git ${opts[@]+"${opts[@]}"} config --list -z | tr '\012\000' '\001\012'
}
config=$(read_config '') || exit
seen_targets=$'\n'
# repo_roots lists the repository roots a pathspec could name as the whole tree, one per line: the
# project dir, the cwd's repository and (added in the loop below) that of every -C target (#1188).
repo_roots=${CLAUDE_PROJECT_DIR-}$'\n'
cwd_top=$(git rev-parse --show-toplevel 2>/dev/null) || cwd_top=
[[ -z $cwd_top ]] || repo_roots+=$cwd_top$'\n'
rest=$cmd
# No `-C` or `--git-dir` anywhere means no target to read, so every other command skips the pass.
[[ $cmd == *-C* || $cmd == *--git-dir* ]] || rest=
# Only a `git` whose next word starts with `-` can carry global options, so only that one is
# matched (#1149): `git -C . git git …` otherwise re-captured the rest of the command once per
# `git` word, which was quadratic. A `git` followed by anything else names no -C here either.
while [[ $rest =~ ${git_word_re}[[:space:]]*(-[^|;&]*) ]]; do
  # The trailing space lets an option that ends the command still be peeled with its argument.
  split_global_options "${BASH_REMATCH[2]} "
  # Past the first `git` only, not past the whole match: `${rest#*"<match>"}` is quadratic in the
  # match's length, and a 100 KB command ran out the hook's deadline. Cutting at a `git` that was not
  # the one matched (`.git/x`) only makes the next round match the same use again, which re-reads
  # nothing: a directory is read once.
  rest=${rest#*git}
  # A relative g_dir, like the bare `git config --list` above, resolves against the hook's own cwd,
  # taken to be the one the command runs in (`cd` is refused by block-cd.sh, so the two agree).
  # A --git-dir (#1147) names where that use reads its config instead, relative to g_dir: a
  # directory, or a gitfile (`gitdir: <path>`) git follows, so anything that exists is read. One
  # that does not exist is skipped, as a missing -C target is: git finds no repository there either.
  # A file that is no gitfile fails `git config`, and the fail-closed trap denies a call git refuses.
  [[ -n $g_dir || -n $g_git_dir ]] || continue
  git_dir_path=$g_git_dir
  [[ $g_git_dir == /* ]] || git_dir_path=${g_dir:-.}/$g_git_dir
  [[ -d ${g_dir:-.} && ( -z $g_git_dir || -e $git_dir_path ) ]] || continue
  seen_key=$g_dir$'\t'$g_git_dir
  [[ $seen_targets != *$'\n'"$seen_key"$'\n'* ]] || continue
  seen_targets+=$seen_key$'\n'
  target_config=$(read_config "$g_dir" "$g_git_dir") || exit
  config+=$'\n'$target_config
  # The root of that target's repository, for the absolute-root pathspec check below (#1188). A
  # directory outside any repository has none, which is no failure.
  target_top=$(git -C "${g_dir:-.}" rev-parse --show-toplevel 2>/dev/null) || target_top=
  [[ -z $target_top ]] || repo_roots+=$target_top$'\n'
done
# The alias as a whole word after `git` and any global options, then its arguments (group 3) up to
# the next command separator. In variables because a bash regex with spaces cannot be inline.
pre_re="${git_word_re}([^|;&]*[[:space:]])?"
post_re="([^[:alnum:]_.|;&-][^|;&]*)?([|;&]|$)"
# On for the whole loop, so every [[ ]] in it ignores case: harmless for the entry and verb tests
# (git config --list prints keys in lower case, and over-matching a verb only adds a deny), but
# anything added inside the loop inherits it. The grep checks below never see it.
shopt -s nocasematch
# parse_alias_entry reads one config record (#1134) into alias_name and alias_value; status 1 when it
# is no alias. Back from read_config's records to key=value: the first \001 ends the key; in the
# value a backslash before a newline continues the line, so both go, as the shell joins them; any
# other newline becomes a space, which can only over-match an expansion towards a deny. A plain
# alias name is a config key, so letters, digits and `-` only: that keeps `alias.sa.command=add` from
# reading as an alias named `sa.command` in the first branch.
parse_alias_entry() {
  local entry=$1
  entry=${entry/$'\001'/=}
  entry=${entry//\\$'\001'/}
  entry=${entry//$'\001'/ }
  [[ $entry =~ ^alias\.([[:alnum:]-]+)=(.*)$ || $entry =~ ^alias\.([^=]+)\.command=(.*)$ ]] || return 1
  alias_name=${BASH_REMATCH[1]}
  alias_value=${BASH_REMATCH[2]}
}

# is_builtin_verb succeeds when $1 names one of the verbs the guard knows ($verbs). git ignores an
# alias that shadows a built-in command, so `alias.commit = commit -v` never runs: counting it would
# put the verb into the staging set, re-match its own expansion and hit the pass cap on every
# `git commit` (#1140). nocasematch is on here, so `COMMIT` is skipped too. A recursive alias that
# does not shadow a verb still reaches the pass cap and is denied.
#
#   is_builtin_verb commit   → true
#   is_builtin_verb ap       → false
is_builtin_verb() {
  [[ $1 =~ ^${verbs}$ ]]
}

# Alias chains (#1189): `aq = ap` with `ap = add` runs add, though aq's value names no verb. The set
# of aliases that stage is grown to a fixed point, an alias joining when its value names a verb or
# an alias already in the set, and the expansion below is repeated on what it appended until nothing
# new is appended. Each loop is capped at alias_pass_cap passes: a chain or a self-referring alias
# that does not settle by then is denied, as git itself would refuse a recursive alias, so the cap
# can only add a deny. staging_set holds every staging alias name, one per line; staging_aliases
# the plain ones as a regex alternation (#1133), which a `.command` name, holding any character,
# cannot join.
alias_pass_cap=10
staging_set=$'\n'
staging_aliases=
alias_pass=0
alias_grew=1
while ((alias_grew)); do
  alias_grew=0
  alias_pass=$((alias_pass + 1))
  if ((alias_pass > alias_pass_cap)); then
    deny "A git alias chain too long to resolve (or one that refers to itself) hides what it stages from this hook. Run the git verb itself with explicit paths."
  fi
  while IFS= read -r entry; do
    parse_alias_entry "$entry" || continue
    is_builtin_verb "$alias_name" && continue
    [[ $staging_set != *$'\n'"$alias_name"$'\n'* ]] || continue
    if [[ $alias_value =~ (^|[^[:alnum:]_-])${verbs}([^[:alnum:]_-]|$) ]] ||
      [[ -n $staging_aliases && $alias_value =~ (^|[^[:alnum:]_-])($staging_aliases)([^[:alnum:]_-]|$) ]]; then
      staging_set+=$alias_name$'\n'
      if [[ $alias_name =~ ^[[:alnum:]-]+$ ]]; then
        staging_aliases+=${staging_aliases:+|}$alias_name
      fi
      alias_grew=1
    fi
  done < <(printf '%s\n' "$config")
done
# Each pass expands the uses in the text the previous one appended; the first scans the command.
scan=$cmd
alias_pass=0
while [[ -n $scan ]]; do
  alias_pass=$((alias_pass + 1))
  if ((alias_pass > alias_pass_cap)); then
    deny "A git alias chain too long to resolve (or one that refers to itself) hides what it stages from this hook. Run the git verb itself with explicit paths."
  fi
  appended=
  while IFS= read -r entry; do
    parse_alias_entry "$entry" || continue
    is_builtin_verb "$alias_name" && continue
    [[ $staging_set == *$'\n'"$alias_name"$'\n'* ]] || continue
    rest=$scan
    while [[ $rest =~ $pre_re"$alias_name"$post_re ]]; do
      # Group 2 is longest-match, so in `git ap -A notes ap` the alias it matched is the last `ap` and
      # the first one's `-A` sits in group 2; carrying it keeps that use's arguments in the expansion.
      # The spaces are load-bearing: the checks below need whitespace before a flag or path (`add -A`).
      # Group 2 starts with this use's global options, which go before the verb as git reads them, so
      # the `.` of `git -C . ap x` is not taken for a pathspec (#1137). The groups are saved first
      # because split_global_options overwrites BASH_REMATCH.
      use=${BASH_REMATCH[0]} before_alias=${BASH_REMATCH[2]} alias_args=${BASH_REMATCH[3]}
      split_global_options "$before_alias"
      appended+=$'\n'"git ${g_prefix}${alias_value} ${g_rest} ${alias_args}"
      rest=${rest#*"$use"}
    done
  done < <(printf '%s\n' "$config")
  cmd+=$appended
  scan=$appended
done
shopt -u nocasematch

# Config this call sets that the alias expansion above cannot read. These run before the verb gate
# below, since a call that uses such an alias names no staging verb at all (`ap -A`).
#
# An alias defined through --config-env (#1146): its value lives only in an environment variable,
# so neither the expansion nor the alias-definition check further down can tell what it runs.
# Refused whatever the variable holds, in both option forms and with the section in any case.
#
#   git --config-env=alias.ap=V ap -A    → deny
#   git --config-env=core.editor=E x     → no deny here
if matches 'git\b[^|;&]*--config-env[=[:space:]][[:space:]]*[Aa][Ll][Ii][Aa][Ss]\.'; then
  deny "Defining a git alias through --config-env hides what it runs from this hook. Run the git verb itself with explicit paths."
fi

# A config file included through -c or --config-env (#1143): `git -c include.path=<file> zz -A`
# runs an alias defined only in <file>, which the expansion never reads. Refused rather than read:
# reading would mean replaying every use's -c options, and the include is never needed to stage.
# Covers include.path and includeIf.<condition>.path, in any case. A `git config include.path f`
# write counts too: the config was read before this call ran, so a `git zz -A` later in the same
# call is not expanded either.
#
#   git -c include.path=f zz -A                → deny
#   git -c includeIf.onbranch:main.path=f x    → deny
#   git config include.path f && git zz -A     → deny
if matches 'git\b[^|;&]*[[:space:]=][Ii][Nn][Cc][Ll][Uu][Dd][Ee]([Ii][Ff]\.[^[:space:]=]*)?\.[Pp][Aa][Tt][Hh]([=[:space:]]|$)'; then
  deny "Loading a git config include through -c or --config-env hides its aliases from this hook. Run the git verb itself with explicit paths."
fi

# help.autocorrect (#1135): with it set, git runs the closest command for a misspelt verb. Verified
# against git 2.56.1: `git -c help.autocorrect=immediate comit --dry-run` runs `commit`. So a
# `git stge -A` names no staging verb and passes every check below, yet stages the tree. Refused
# wherever the setting is named after git, as a -c, --config-env or `git config` argument, in any
# case (config keys are case-insensitive), reads included, which can only over-match towards a deny.
# Not covered: a value already in a config file, which no text of this call shows.
#
#   git -c help.autocorrect=immediate stge -A   → deny
#   git config help.autocorrect 1               → deny
#   git -c help.format=web status               → no deny
if match_status "$cmd" grep_all -i -E -e 'git[^|;&]*help\.autocorrect'; then
  deny "Setting help.autocorrect lets git run a misspelt staging verb, which hides it from this hook. Spell the git verb out with explicit paths."
fi

# An alias defined as another alias that stages (#1133): with `ap = add` in config, neither
# `git config alias.x ap` nor `git -c alias.x=ap x -A` names a staging verb, and the expansion above
# expands one level only. Refused at the definition, as the alias-definition check further down
# refuses one whose value names a verb; any later mention of the alias in the same segment counts,
# which can only over-match towards a deny.
#
# Matched ignoring case, as git looks the alias named in the value up (`alias.x=AP` runs `ap`).
#
#   (ap = add)  git -c alias.x=ap x -A       → deny
#   (ap = add)  git -c alias.x=AP x -A       → deny
#   (ap = add)  git config alias.st status   → no deny here
if [[ -n $staging_aliases ]] &&
  match_status "$cmd" grep_all -i -E -e '\b(alias|[Aa][Ll][Ii][Aa][Ss])\.[^[:space:]=|;&]+(=|[[:space:]])[^|;&]*\b('"$staging_aliases"')\b'; then
  deny "Defining a git alias as another alias that stages hides staging from this hook. Run the git verb itself with explicit paths."
fi

# Does this command stage, commit, or remove anything? If not, nothing to guard.
matches '('"$git_staging_re"')' || exit 0

# Defining an alias for a staging verb (#1130): a later `git <alias> -A` in this same call, as with
# `git -c alias.ap=add ap -A`, runs before the alias is in any config the expansion above reads, and
# one written with `git config` would let the next call name no verb at all.
# The section name is case-insensitive (`ALIAS.ap`), and `alias.<name>.command` defines one too.
# The `alias|` branch is redundant with the bracketed one on purpose: it puts the literal `alias` in
# grep's arguments, which is how the GREP_FAIL_ON=alias fail-closed case reaches this site.
if matches '\b(alias|[Aa][Ll][Ii][Aa][Ss])\.[^[:space:]=|;&]+(=|[[:space:]])[^|;&]*\b'"$verbs"'\b'; then
  deny "Defining a git alias for add, stage, commit or rm hides staging from this hook. Run the git verb itself with explicit paths."
fi

# Plumbing that stages paths read from stdin (#1128), the same indirection as xargs and
# --pathspec-from-file: `git update-index --stdin` or `--index-info` (with the unambiguous
# abbreviations --std and --index-i), and `git apply --cached` (down to --ca), whose patch names the
# files. Policy: the refuse-indirect-staging rule (#1126) reaches into plumbing, so these are denied
# outright, whatever the stdin holds. Other update-index and apply uses (--refresh, --chmod,
# --check, --stat, a plain apply) pass. Not covered: `git apply --index` and `--3way`, which also
# write the index, and an abbreviation shorter than the ones named.
#
#   git update-index --add --stdin <<'EOF' …   → deny
#   git apply --cached p.patch                 → deny
#   git update-index --refresh                 → no deny
if matches 'git\b[^|;&]*\bupdate-index\b[^|;&]*[[:space:]]--(std(i(n)?)?|index-i(n(f(o)?)?)?)([[:space:]=]|[|;&]|$)|git\b[^|;&]*\bapply\b[^|;&]*[[:space:]]--ca(c(h(e(d)?)?)?)?([[:space:]=]|[|;&]|$)'; then
  deny "Plumbing that stages paths from stdin (git update-index --stdin or --index-info, git apply --cached) hides them from this hook. Stage explicit paths with git add instead."
fi

# Per-machine Claude Code state — tracked siblings are fine, these are not.
if matches '('"$git_staging_re"')[^|;&]*(settings\.local\.json|scheduled_tasks\.lock)'; then
  deny "settings.local.json and scheduled_tasks.lock are per-machine state and stay out of git. Stage the shared config (.claude/agents, .claude/commands, .claude/hooks, .claude/settings.json) instead."
fi

# Credential-shaped paths, mirroring the Read deny list in settings.json.
if matches '('"$git_staging_re"')[^|;&]*(\.env([^[:alnum:]]|$)|\.env\.|\.key([^[:alnum:]]|$)|\.pem([^[:alnum:]]|$)|\.pfx([^[:alnum:]]|$)|id_rsa|\.smbcredentials|addon/[^[:space:]]*options\.json)'; then
  deny "That path looks like a credential or secret (.env, key/cert, SMB credentials, add-on options). Do not commit it."
fi

# Broad add that would sweep in whatever is dirty, under `add` or its synonym `stage` (#1130):
#   -A, and any bundle of short flags holding it (-fA, -uA): no `git add` short flag takes an
#       argument, so an A in a bundle is always -A
#   --all and its abbreviations --al, --a; --no-ignore-removal (the same as --all) down to
#       --no-ignore-r, its shortest unambiguous prefix
#   the whole-tree pathspecs `.`, `:/` and either followed by only `.` and `/` (`./`, `./.`,
#       `.//`, `:/.`, `:/./`), `:(top)` and `*`, each as a whole word, so `:/server/main.go`,
#       `./server/main.go` and `:(top)server/main.go` pass (#1136)
#   any exclude pathspec, `:!x`, `:^x` or `:(exclude)x`: one with no positive pathspec beside it
#       means everything else, and telling the two apart is not worth the pattern, so all of them
#       are refused (#1136)
# A word ends at anything a path does not continue with, not only whitespace: `git add -A;ls`,
# `git add .&&…` and `git add -A>/dev/null` stage the tree as surely as `git add -A`.
if matches 'git\b[^|;&]*\b(add|stage)\b[^|;&]*[[:space:]]((-[[:alnum:]]*A[[:alnum:]]*|--al?l?|--no-ignore-r[[:alpha:]-]*|\.[./]*|:/[./]*|:\(top\)|\*)([^[:alnum:]_./~-]|$)|:([!^]|\([^)]*exclude))'; then
  deny "Broad 'git add' sweeps in unrelated and local-only files. Stage explicit paths instead."
fi

# The absolute repository root as a pathspec is the whole tree, as `.` is (#1188): the root alone,
# or followed by only `.` and `/`. The roots are the project dir, the cwd's repository and each -C
# target's, escaped for the regex. A path under the root (`<root>/server/x.go`) and a sibling that
# merely begins with the root's name (`<root>-old`) are not matched.
#
#   git add /abs/repo         → deny
#   git add /abs/repo/        → deny
#   git add /abs/repo/x.go    → no deny
while IFS= read -r root; do
  [[ -n $root && $root == /* ]] || continue
  root=${root%/}
  [[ -n $root ]] || continue
  root_re=$(printf '%s' "$root" | perl -pe 's/([^\w\/-])/\\$1/g')
  if matches 'git\b[^|;&]*\b(add|stage)\b[^|;&]*[[:space:]]'"$root_re"'(/[./]*)?([^[:alnum:]_./~-]|$)'; then
    deny "Broad 'git add' of the absolute repository root sweeps in unrelated and local-only files. Stage explicit paths instead."
  fi
done < <(printf '%s' "$repo_roots")

# A forced add of the .claude directory (#1187): `git add -f .claude` lists and stages
# .claude/settings.local.json, a path the check above never sees. Denied when a force flag (-f, a
# bundle holding f such as -nf, --force or an abbreviation down to --f) sits beside exactly `.claude`,
# `.claude/` or `:/.claude`, in either order. Deliberately narrow: `-f` with another directory, or
# with a path under .claude (`.claude/hooks/x.sh`), passes, and so does an unforced `git add .claude`
# (settings.local.json is in .gitignore, which only -f overrides).
#
#   git add -f .claude                → deny
#   git add .claude -f                → deny
#   git add -f .claude/hooks/x.sh     → no deny
force_re='(-[[:alnum:]]*f[[:alnum:]]*|--fo?r?c?e?)'
claude_re='(\.claude|:/\.claude)/?'
if matches 'git\b[^|;&]*\b(add|stage)\b[^|;&]*[[:space:]]'"$force_re"'[[:space:]]([^|;&]*[[:space:]])?'"$claude_re"'([^[:alnum:]_./~-]|$)' ||
  matches 'git\b[^|;&]*\b(add|stage)\b[^|;&]*[[:space:]]'"$claude_re"'[[:space:]]([^|;&]*[[:space:]])?'"$force_re"'([[:space:]]|$)'; then
  deny "A forced git add of the .claude directory stages settings.local.json. Stage the shared config files by explicit path instead."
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
if matches '\bxargs\b[^|;&]*('"$git_staging_re"')|('"$git_staging_re"')[^|;&]*--pathspec-fr'; then
  deny "Broad or indirect git staging: xargs and --pathspec-from-file stage paths this hook cannot see. Stage explicit paths instead."
fi

# Paths built by a command substitution (#1129): `git add -f $(cat list.txt)` or its backtick form
# stages whatever the inner command prints, which no pattern over the text can see either. The `$(`
# sits on the git line even when the substitution runs over several lines, so line-by-line grep
# still catches `git add -f $(` + newline + `echo .env)`. Quoted heredoc bodies were dropped first,
# so a commit message that mentions the shape passes. A brace expansion builds paths no pattern sees
# the same way: `settings.loc{al,al}.json` is `settings.local.json` twice.
#
#   git add -f $(cat list.txt)    → deny
#   git add -f `cat list.txt`     → deny
#   git add -f .e{nv,nv}          → deny
if matches '('"$git_staging_re"')[^|;&]*(\$\(|`|\{[^{}[:space:]]*(,|\.\.)[^{}[:space:]]*\})'; then
  deny "Staging paths built by a command substitution (\$(…) or backticks) or a brace expansion ({a,b}) hides them from this hook. Stage explicit paths instead."
fi

exit 0
