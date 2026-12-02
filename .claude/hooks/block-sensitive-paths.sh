#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — keep Claude away from the secret files listed in .rgignore.
#
# Emits a PreToolUse "deny" decision when a Bash command would read, print, copy, move or edit
# one of the files matched by the globs in .rgignore (which mirrors the secrets blocks of
# .gitignore), or when it disables the ignore files that keep grep/rg away from them. The Read
# tool, Grep, Glob, Edit and Write are covered by the Read(...) deny rules in settings.json;
# Bash is not gated by those rules, which is what this hook is for.
#
# Three checks, in order:
#   1. An rg/grep/ugrep subcommand carrying --no-ignore*, --ignore-files=, --unrestricted or -u
#      (alone or bundled, `-nuu`) is refused, also behind a wrapper such as `command`, `xargs` or
#      `env` together with the options that take an argument (`timeout -s KILL 5 rg`, `env -u HOME
#      rg`, `xargs -I % rg`, `sudo -u u rg`), an opener such as `(`, `!` or `if`, a backslash or
#      another letter case (`\rg`, `RG`): those flags make the search read the ignored files.
#      lib/lead-words.sh walks the words in front of the command and lists what it models. A
#      backslash-newline continuation is joined first, so a flag on the next line is seen (#1196),
#      and `$(` and a backtick start a segment of their own, so `echo $(rg --no-ignore k .)` is seen
#      (#1198). The bodies of quoted heredocs are dropped first, so backticked text in a commit
#      message is not a command; one after the closing delimiter is still checked (#1140).
#      `RIPGREP_CONFIG_PATH=` in front of rg/grep/ugrep, bare or after `env`, is refused too:
#      the config file it names can hold --no-ignore. NOT caught, and accepted: `ls | xargs rg k`
#      with a file named --no-ignore among the arguments; what xargs passes is only known at run
#      time, and banning `xargs rg` outright would stop a legitimate pipeline for a case that needs
#      a planted file name.
#      An rg `-g`, `--glob` or `--iglob` (attached `-goptions.json`, `--glob=options.json`, or a
#      bundle ending in g) whose value, by basename, matches a glob or directory of .rgignore is
#      refused as well (#1194): rg documents that --glob overrides every other ignore rule, so it
#      would search a listed file although it was never named as a path. A negated value (`!x`)
#      only excludes files and passes. See glob_value_refused for how a value is matched.
#      A recursive grep, egrep, fgrep, rgrep, ugrep or ug (-r, -R, a bundle holding one,
#      --recursive, `-d recurse`; for ugrep also -1 to -99) over a directory that holds a path
#      .rgignore lists is refused unless an --exclude, --exclude-dir or --exclude-from flag is
#      present (#1195): unlike rg, they never read .rgignore. The directories are the existing
#      directories among the arguments, or the project root when no argument names an existing
#      path. Any exclude flag counts; what it names is not checked. A tree is searched with find,
#      so a deep one costs time against the hook's deadline, and the hit depends on what is on disk.
#      `--ignore-files` does not count as an exclude: ugrep reads .gitignore with it, not .rgignore.
#   2. Any token that is literally one of the globs (`.env`, `*.pem`, `id_rsa*`, ...) is refused —
#      this is how `find . -name '*.pem' -exec cat {} +` and `cat .env` are caught.
#   3. Any token whose basename matches a glob AND which exists on disk is refused — this is how
#      `cat server/config.yaml`, `cat deploy/addon/options.json`, `git show HEAD:.env` and
#      `cat ~/.ssh/id_rsa` are caught, while `grep -rn "process.env" web/src` stays allowed
#      (`process.env` matches `*.env` but is not a file). A path component equal to a directory
#      glob (`secrets/`) counts too.
#
# .rgignore is the fourth credential list beside .gitignore, the Read deny list in settings.json
# and guard-local-only-staging.sh; a path only one of them knows about can leak past the others.
#
# This is a lexical guard, not a sandbox: a path assembled at runtime is not caught. It only ever
# denies, never allows, so the permission rules still apply to whatever passes.
#
set -euo pipefail
# No pathname expansion: the tokens below contain `*.pem`-style patterns that must stay literal.
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"
# shellcheck source=lib/match-status.sh
. "$(dirname "$0")/lib/match-status.sh"
# shellcheck source=lib/lead-words.sh
. "$(dirname "$0")/lib/lead-words.sh"

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

root="${CLAUDE_PROJECT_DIR:-.}"
list="$root/.rgignore"
[ -f "$list" ] || exit 0

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

# ── 1. load the globs ──────────────────────────────────────────────────────────────────────────
globs=()
dirs=()
while IFS= read -r line || [ -n "$line" ]; do
  line="${line%%#*}"
  # trim surrounding whitespace
  line="${line#"${line%%[![:space:]]*}"}"
  line="${line%"${line##*[![:space:]]}"}"
  [ -z "$line" ] && continue
  case "$line" in
    '!'*) continue ;;                 # negations (templates) carry no secret
    .claude/|.claude) continue ;;     # Claude Code config, not a secret
    */) dirs+=("${line%/}") ;;
    *) globs+=("$line") ;;
  esac
done < "$list"

# glob_value_refused succeeds when the rg --glob value $1 would make rg search a path listed in
# .rgignore (#1194). rg documents that --glob overrides every other ignore rule, so a glob that
# names such a path reads it although .rgignore lists it. The value is taken by its basename; for a
# listed glob with a slash only the last component counts, so `options.json` meets
# `**/addon/options.json`. It is matched both ways, so `-g *.json` also meets `options.json`. A
# component equal to a listed directory counts. A value starting with `!` excludes files, so it
# passes. Uses the globs and dirs of step 1.
glob_value_refused() {
  local v="$1" b gl d
  case "$v" in
    '' | '!'*) return 1 ;;
  esac
  b="${v##*/}"
  if [ -n "$b" ]; then
    for gl in "${globs[@]}"; do
      gl="${gl##*/}"
      # shellcheck disable=SC2254  # unquoted on purpose: both are glob patterns
      case "$b" in
        $gl) return 0 ;;
      esac
      # shellcheck disable=SC2254
      case "$gl" in
        $b) return 0 ;;
      esac
    done
  fi
  for d in "${dirs[@]}"; do
    case "/$v/" in
      */"$d"/*) return 0 ;;
    esac
  done
  return 1
}

# grep_tree_refused succeeds when the grep/egrep/fgrep/rgrep/ugrep/ug segment $1 (command word
# first, the second argument true for rgrep, which always recurses) searches recursively over a
# directory holding a path that .rgignore lists, with no --exclude, --exclude-dir or --exclude-from
# among its flags (#1195). Unlike rg, grep and ugrep never read .rgignore, so such a search reads
# the listed files. Sets grep_tree_hit to the first path found. The directories are the non-flag
# words that are existing directories, relative to the project root or the working directory; a
# recursive search that names no existing path at all searches the project root. Recursion is -r,
# -R or a bundle holding one, --recursive and its abbreviations, --dereference-recursive,
# `-d recurse`, and for ugrep and ug also the depth flags -1 to -99. An exclude flag is taken to cover the match whatever it
# names: it is the caller's statement that the listed paths are left out. Listed globs are matched
# with find: a glob without a slash by name, an anchored one by path under the project root (`**/`
# becomes `*`), a directory by name.
grep_tree_refused() {
  local words w n=0 recursive=0 excluded=0 any_path=0 expect_d=0 ugfam=0 starts= s g d pat hits
  local -a fexpr=()
  recursive="${2:-0}"
  case "$lead_first" in
    ugrep | ug | ugrep+ | ug+) ugfam=1 ;;
  esac
  words=$(printf '%s' "$1" | tr -d '"'"'"'`')
  # shellcheck disable=SC2086  # word splitting is the point; globbing is off (set -f)
  for w in $words; do
    n=$((n + 1))
    [ "$n" -eq 1 ] && continue
    if [ "$expect_d" -eq 1 ]; then
      expect_d=0
      [ "$w" = recurse ] && recursive=1
      continue
    fi
    case "$w" in
      -d) expect_d=1 ;;
      -drecurse | --directories=recurse | --rec* | --dereference-r*) recursive=1 ;;
      --exclude | --exclude=* | --exclude-dir | --exclude-dir=* | --exclude-from | --exclude-from=*) excluded=1 ;;
      -[rR]* | -[!-]*[rR]*) recursive=1 ;;
      -[0-9] | -[0-9][0-9]) [ "$ugfam" -eq 1 ] && recursive=1 ;;
      -*) ;;
      *)
        w="${w%")"}"
        if [ -e "$w" ] || [ -e "$root/$w" ]; then
          any_path=1
        fi
        case "$w" in
          . | ./) s="${root%/}" ;;
          /*) s=""; [ -d "$w" ] && s="${w%/}" ;;
          *)
            s=""
            w="${w#./}"
            if [ -d "$root/$w" ]; then
              s="${root%/}/${w%/}"
            elif [ -d "$w" ]; then
              s="${w%/}"
            fi
            ;;
        esac
        [ -n "$s" ] && starts="$starts $s"
        ;;
    esac
  done
  [ "$recursive" -eq 1 ] && [ "$excluded" -eq 0 ] || return 1
  if [ -z "$starts" ] && [ "$any_path" -eq 0 ]; then
    starts="${root%/}"
  fi
  [ -n "$starts" ] || return 1
  fexpr=(-false)
  for g in "${globs[@]}"; do
    case "$g" in
      /*) pat="${root%/}/${g#/}" ;;
      "**/"*) pat="*/${g#\*\*/}" ;;
      */*) pat="${root%/}/$g" ;;
      *)
        fexpr+=(-o -name "$g")
        continue
        ;;
    esac
    pat="${pat//\*\*\//*}"
    fexpr+=(-o -path "$pat")
  done
  for d in "${dirs[@]}"; do
    fexpr+=(-o \( -type d -name "${d##*/}" \))
  done
  # shellcheck disable=SC2086  # $starts is a list of words; globbing is off (set -f)
  for s in $starts; do
    # find exits 1 when it met a directory it could not read; anything higher is a crash and ends
    # the hook, so the fail-closed trap denies.
    hits=$(find "$s" -name .git -prune -o \( "${fexpr[@]}" \) -print 2>/dev/null) || [ "$?" -eq 1 ]
    if [ -n "$hits" ]; then
      grep_tree_hit="${hits%%$'\n'*}"
      return 0
    fi
  done
  return 1
}

# ── 2. ignore-file bypass flags on a search subcommand ─────────────────────────────────────────
# First join the lines a backslash-newline continues, as the shell does, so `rg k \` over `--no-ignore .`
# is one segment (#1196). Only an odd run of backslashes continues; an even run is a literal
# backslash and a real line break, which stays a separator. Then split on the shell operators Claude
# Code itself recognises as subcommand separators.
#
# The bodies of quoted heredocs are dropped before the split (lib/drop-quoted-heredoc-bodies.pl): a
# body is data, so a commit message quoting `rg --no-ignore` in backticks, which the split would turn
# into a segment of its own, is not a search. A real command after the closing delimiter stays and is
# checked. On any shape the scanner does not model it keeps the text whole, which can only add a deny.
# Step 3 still reads the whole command, body included.
cmd_seg=$(printf '%s' "$cmd" | "$(dirname "$0")/lib/drop-quoted-heredoc-bodies.pl")
segments=$(printf '%s\n' "$cmd_seg" | perl -0pe's/(?<!\\)((?:\\\\)*)\\\n/$1 /g; s/\$\(|`/\n/g; s/\|\||&&|\|&|;|\||&/\n/g')
while IFS= read -r seg; do
  seg="${seg#"${seg%%[![:space:]]*}"}"
  [ -z "$seg" ] && continue
  # Skip leading VAR=value assignments, the wrappers that run their arguments as a command (#1120)
  # and the openers and keywords before a command (`(rg`, `! rg`, `if rg`); lib/lead-words.sh has
  # the list and its limits. `first` is the command word left, backslashes and directory dropped.
  seg_full="$seg"
  strip_lead_words "$seg"
  seg="$lead_rest"
  first="$lead_first"
  # What the walk dropped is a suffix-complement of the segment: the words in front of the command.
  lead_prefix="${seg_full%"$seg"}"
  # `\rg` and `r\g` run rg, and so does `RG` on the case-insensitive file system macOS defaults to.
  # nocasematch rather than a lowercasing fork per segment; step 3's globs need it off again.
  shopt -s nocasematch
  case "$first" in
    rg|grep|ugrep|ug|ugrep+|ug+)
      # RIPGREP_CONFIG_PATH in front of the command, bare or after env, makes rg load flags from a
      # file, --no-ignore among them, that no command line shows (#1198).
      if [[ "$lead_prefix" == *RIPGREP_CONFIG_PATH=* ]]; then
        deny "Refusing '$first' with RIPGREP_CONFIG_PATH set: the config file it names can carry --no-ignore, which would make the search read the secret files listed in .rgignore."
      fi
      # -u alone or in a short-flag bundle (`-nuu`), unless a flag before it takes the rest of the
      # word as its value (`-truby`, `-gutil.go`); --unrestricted is -u spelled out (#1120). A `)`
      # ends a flag as whitespace does: `(rg x . --no-ignore)`.
      if match_status "$seg" grep_all -E -- '(^|[[:space:]])(--no-ignore[a-z-]*|--ignore-files=[^[:space:]]*|--unrestricted|-[^-tTgefmABCEjMdD[:space:]]*u[^[:space:]]*)([[:space:])]|$)'; then
        deny "Refusing '$first' with an ignore-file bypass flag: the search would read the secret files listed in .rgignore."
      fi
      # rg's -g/--glob/--iglob override every ignore rule, so one naming a listed path searches it
      # (#1194). The value is the next word, or attached (`-goptions.json`, `--glob=options.json`);
      # a short bundle ending in g (`-ng`) takes the next word too.
      case "$first" in
        rg)
          gexpect=0
          # shellcheck disable=SC2086  # word splitting is the point; globbing is off (set -f)
          for gw in $(printf '%s' "$seg" | tr -d '"'"'"'`'); do
            if [ "$gexpect" -eq 1 ]; then
              gexpect=0
              glob_value_refused "$gw" && deny "Refusing rg with the glob '$gw': --glob overrides the ignore rules, so it would search a path listed in .rgignore. Narrow the search with -t instead."
              continue
            fi
            case "$gw" in
              -g | -[A-Za-z]*g | --glob | --iglob) gexpect=1 ;;
              --glob=* | --iglob=*)
                glob_value_refused "${gw#*=}" && deny "Refusing rg with '$gw': --glob overrides the ignore rules, so it would search a path listed in .rgignore. Narrow the search with -t instead."
                ;;
              -g?*)
                glob_value_refused "${gw#-g}" && deny "Refusing rg with '$gw': --glob overrides the ignore rules, so it would search a path listed in .rgignore. Narrow the search with -t instead."
                ;;
            esac
          done
          ;;
      esac
      ;;
  esac
  # grep and ugrep never read .rgignore: a recursive search over a directory holding a listed path
  # reads it, unless an --exclude flag leaves it out (#1195).
  case "$first" in
    grep | egrep | fgrep | ugrep | ug | ugrep+ | ug+)
      if grep_tree_refused "$seg" 0; then
        deny "Refusing a recursive '$first' over a tree holding '$grep_tree_hit', which .rgignore lists: grep and ugrep do not read .rgignore. Use rg, or pass --exclude-dir or --exclude for the listed paths."
      fi
      ;;
    rgrep)
      if grep_tree_refused "$seg" 1; then
        deny "Refusing a recursive 'rgrep' over a tree holding '$grep_tree_hit', which .rgignore lists: grep does not read .rgignore. Use rg, or pass --exclude-dir or --exclude for the listed paths."
      fi
      ;;
  esac
  shopt -u nocasematch
done < <(printf '%s\n' "$segments")

# ── 3. tokens naming a secret file ─────────────────────────────────────────────────────────────
# Strip quotes, then split on whitespace and on the characters that glue a path to something
# else: `:` (git show HEAD:.env), `=` (--file=.env), redirections, parentheses, `$(`.
tokens=$(printf '%s' "$cmd" | tr -d '"'"'"'`' | tr ':=<>();$' '       ')

# shellcheck disable=SC2086  # word splitting is the point; globbing is off (set -f)
for tok in $tokens; do
  case "$tok" in
    "~"*) tok="$HOME${tok#\~}" ;;
  esac
  base="${tok##*/}"
  [ -z "$base" ] && continue

  # 3a. the token IS a glob from the list (a find -name pattern, or a bare `.env`)
  for g in "${globs[@]}"; do
    if [ "$base" = "$g" ] || [ "$tok" = "$g" ]; then
      deny "Refusing: '$tok' names a secret file pattern listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it."
    fi
  done
  for d in "${dirs[@]}"; do
    if [ "$base" = "$d" ] && { [ -d "$tok" ] || [ -d "$root/$tok" ]; }; then
      deny "Refusing: '$tok' is a secret directory listed in .rgignore; Claude must neither read nor touch it."
    fi
  done

  # 3b. the token is a concrete path to a matching file that exists. A glob with a `/` in it
  #     (`/server/config.yaml`, `**/addon/options.json`) is anchored, so it is matched against
  #     the whole token, relative or absolute, rather than against the basename. A glob with a
  #     leading `/` is anchored to the project root, as in .gitignore: `/config.yaml` is the root
  #     file only, never deploy/addon/config.yaml, so it matches the root-relative token, its
  #     `./` spelling or the absolute path under $root, and no `*/` suffix of anything else.
  if [ -e "$tok" ] || [ -e "$root/$tok" ]; then
    for g in "${globs[@]}"; do
      case "$g" in
        /*)
          anchored="${g#/}"
          # shellcheck disable=SC2254  # unquoted on purpose: $anchored is a glob pattern
          case "$tok" in
            $anchored|./$anchored|"$root"/$anchored) deny "Refusing: '$tok' is a secret file listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it." ;;
          esac
          ;;
        */*)
          anchored="${g#/}"
          # shellcheck disable=SC2254  # unquoted on purpose: $anchored is a glob pattern
          case "$tok" in
            $anchored|*/$anchored) deny "Refusing: '$tok' is a secret file listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it." ;;
          esac
          ;;
        *)
          # shellcheck disable=SC2254  # unquoted on purpose: $g is a glob pattern
          case "$base" in
            $g) deny "Refusing: '$tok' is a secret file listed in .rgignore (mirrors .gitignore); Claude must neither read nor touch it." ;;
          esac
          ;;
      esac
    done
    for d in "${dirs[@]}"; do
      case "/$tok/" in
        */"$d"/*) deny "Refusing: '$tok' lies in the secret directory '$d/' listed in .rgignore; Claude must neither read nor touch it." ;;
      esac
    done
  fi
done

exit 0
