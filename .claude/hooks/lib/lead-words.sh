# shellcheck shell=bash
#
# Sourced by the hooks that must find the command a shell segment really runs behind the words
# that only introduce it (#1197, #1199, #1190): `command rg …`, `xargs -0 rg …`, `nice -n 10 grep …`,
# `env -u HOME rg …`, `timeout -s KILL 5 rg …`, `FOO=1 rg …`, `(rg …`, `! rg …`, `if rg …`.
#
# Like lib/match-status.sh it is a plain function library: it does not source lib/fail-closed.sh
# (a hook gets that directly, never through another lib/*.sh) and is not registered in
# settings.json. It is lexical, like its callers, and only ever lets a hook look further along a
# segment, so a hook that denies by what it finds can only deny more.
#
# strip_lead_words takes one segment (already split on the shell operators, leading whitespace
# removed) and sets two global variables rather than printing, so no subshell is forked per segment:
#
#   lead_rest   the segment from its command word on
#   lead_first  that command word as the hook should compare it: directory part dropped and
#               backslashes removed (`\rg`, `/usr/bin/rg`, `r\g` all give `rg`). The letter case is
#               left alone; the caller folds it, in whatever way suits its own `case`.
#
#   strip_lead_words 'command rg --no-ignore k .'     # lead_rest=rg --no-ignore k .   lead_first=rg
#   strip_lead_words 'timeout -s KILL 5 rg x .'       # lead_rest=rg x .              lead_first=rg
#   strip_lead_words '(rg x .)'                       # lead_rest=rg x .)             lead_first=rg
#   strip_lead_words 'rg env -C 3 foo'                # untouched: rg is not a wrapper
#   strip_lead_words 'xargs env -C x git status' env  # stops at env: lead_rest=env -C x git status
#
# HOW it walks: one word at a time, from the left, never past the first word that is not
# introductory. An opener (`(`, `{`, `!`), a compound keyword (`if`, `then`, `do`, …) and a VAR=value
# assignment go. A word naming a wrapper (WRAPPERS below, with or without a directory, in any letter
# case, backslashes ignored) goes and then so do its options: a word starting with `-` is one, and
# when the wrapper's table says that option takes an argument (`timeout -s KILL`, `env -u HOME`,
# `exec -a name`, `xargs -I %`, `sudo -u user`, `stdbuf -o L`, `nice -n 10`) the argument word goes
# with it, unless it is attached (`-sKILL`, `--signal=KILL`). In a bundle of short options the
# first one that takes an argument takes the rest of the word, or the next word when none is left.
# `--` ends the options. Then the wrapper's positional operand: timeout's duration, or any numeric
# word. Another wrapper or assignment after that is peeled the same way (`sudo env X=1 rg`).
#
# WRAPPERS: builtin, caffeinate, command, doas, env, exec, nice, nohup, stdbuf, sudo, time, timeout,
# xargs and the coreutils `g` spellings (gtimeout, gxargs, genv, gnice, gnohup, gstdbuf).
#
# NOT modelled, so the word that follows a wrapper's option stays as the "command" and the hook
# misses, never over-denies: an option unknown to the table is read as taking no argument; GNU's
# abbreviated long options (`--sig KILL`); `env -S` strings are skipped as one word, so a command
# inside one is not seen; and wrappers not listed (`ionice`, `setsid`, `chronic`, `watch`, …).
#
# The caller's `nocasematch` setting is neither assumed nor changed: the option tables are matched
# with it off, the wrapper names with it on, and it is put back as it was.

# lead_openers_re matches a run of subshell, group and negation openers. Held in a variable because
# its `(` and `{` cannot stand bare inside `[[ =~ ]]`.
lead_openers_re='^[({!]+[[:space:]]*'

# lead_simple_re matches an assignment or a compound keyword and the whitespace after it.
lead_simple_re='^([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*|if|elif|then|else|do|while|until)[[:space:]]+'

# lead_drop_word removes the first word of lead_rest and the whitespace after it.
lead_drop_word() {
  local word="${lead_rest%%[[:space:]]*}"
  lead_rest="${lead_rest#"$word"}"
  lead_rest="${lead_rest#"${lead_rest%%[![:space:]]*}"}"
}

# lead_has_more succeeds when lead_rest holds more than one word, so that dropping the first still
# leaves something to run: a wrapper at the very end of a segment is not peeled.
lead_has_more() {
  [ "${lead_rest%%[[:space:]]*}" != "$lead_rest" ]
}

# lead_wrapper_kind sets lead_kind to the canonical name of the wrapper the word $1 names, or to
# nothing. It looks at the base name with backslashes removed, in any letter case.
lead_wrapper_kind() {
  local base="${1##*/}"
  base="${base//\\/}"
  lead_kind=
  shopt -s nocasematch
  case "$base" in
    builtin) lead_kind=builtin ;;
    caffeinate) lead_kind=caffeinate ;;
    command) lead_kind=command ;;
    doas) lead_kind=doas ;;
    env | genv) lead_kind=env ;;
    exec) lead_kind=exec ;;
    nice | gnice) lead_kind=nice ;;
    nohup | gnohup) lead_kind=nohup ;;
    stdbuf | gstdbuf) lead_kind=stdbuf ;;
    sudo) lead_kind=sudo ;;
    time) lead_kind=time ;;
    timeout | gtimeout) lead_kind=timeout ;;
    xargs | gxargs) lead_kind=xargs ;;
  esac
  shopt -u nocasematch
}

# lead_short_takes_arg succeeds when the single-letter option $2 of the wrapper $1 takes an argument.
# Case matters (`xargs -I` takes one, `-i` and `-l` carry theirs attached), so nocasematch is off.
lead_short_takes_arg() {
  case "$1:$2" in
    timeout:[sk]) return 0 ;;
    env:[uCSPLUa]) return 0 ;;
    exec:a) return 0 ;;
    xargs:[InLPsdEaJRS]) return 0 ;;
    sudo:[ugpCDrtTURc]) return 0 ;;
    doas:[uC]) return 0 ;;
    nice:n) return 0 ;;
    time:[fo]) return 0 ;;
    stdbuf:[ioe]) return 0 ;;
    caffeinate:[tw]) return 0 ;;
  esac
  return 1
}

# lead_long_takes_arg succeeds when the long option $2 (without `=value`) of the wrapper $1 takes
# its argument as the next word.
lead_long_takes_arg() {
  case "$1:$2" in
    timeout:--signal | timeout:--kill-after) return 0 ;;
    env:--unset | env:--chdir | env:--split-string | env:--argv0) return 0 ;;
    xargs:--max-args | xargs:--max-lines | xargs:--max-procs | xargs:--max-chars) return 0 ;;
    xargs:--delimiter | xargs:--eof | xargs:--arg-file | xargs:--process-slot-var) return 0 ;;
    sudo:--user | sudo:--group | sudo:--host | sudo:--prompt | sudo:--close-from) return 0 ;;
    sudo:--chdir | sudo:--role | sudo:--type | sudo:--command-timeout) return 0 ;;
    sudo:--other-user | sudo:--chroot) return 0 ;;
    nice:--adjustment | time:--format | time:--output) return 0 ;;
    stdbuf:--input | stdbuf:--output | stdbuf:--error) return 0 ;;
  esac
  return 1
}

# lead_drop_options removes the options of the wrapper $1 from lead_rest, the argument words of the
# ones that take one included, and then its positional operand: the duration of timeout, or any
# numeric words.
lead_drop_options() {
  local kind="$1" word flags i c more
  while lead_has_more; do
    word="${lead_rest%%[[:space:]]*}"
    case "$word" in
      --)
        lead_drop_word
        break
        ;;
      --*=*) lead_drop_word ;;
      --*)
        lead_drop_word
        if lead_long_takes_arg "$kind" "$word" && lead_has_more; then
          lead_drop_word
        fi
        ;;
      -?*)
        lead_drop_word
        flags="${word#-}"
        i=0
        more=0
        while [ "$i" -lt "${#flags}" ]; do
          c="${flags:$i:1}"
          if lead_short_takes_arg "$kind" "$c"; then
            # An argument glued on (`-sKILL`) is in this word already; else it is the next one.
            if [ "$((i + 1))" -eq "${#flags}" ]; then
              more=1
            fi
            break
          fi
          i=$((i + 1))
        done
        if [ "$more" -eq 1 ] && lead_has_more; then
          lead_drop_word
        fi
        ;;
      *) break ;;
    esac
  done
  if [ "$kind" = timeout ] && lead_has_more; then
    lead_drop_word
  fi
  while lead_has_more && [[ "${lead_rest%%[[:space:]]*}" =~ ^[0-9] ]]; do
    lead_drop_word
  done
}

# strip_lead_words implements the contract at the top of this file. The optional second argument
# names, space separated, the wrappers to stop at instead of peel: the walk ends with lead_rest
# starting at that wrapper's own word, so a hook that has to read the wrapper's options itself sees
# the segment from there (`strip_lead_words 'exec env -C x git status' env` leaves lead_rest=env -C
# x git status and lead_first=env). Names are the canonical ones lead_wrapper_kind gives.
strip_lead_words() {
  local fold=0 word
  if shopt -q nocasematch; then
    fold=1
    shopt -u nocasematch
  fi
  lead_rest="$1"
  while :; do
    if [[ "$lead_rest" =~ $lead_openers_re ]]; then
      lead_rest="${lead_rest#"${BASH_REMATCH[0]}"}"
      continue
    fi
    if [[ "$lead_rest" =~ $lead_simple_re ]]; then
      lead_rest="${lead_rest#"${BASH_REMATCH[0]}"}"
      continue
    fi
    word="${lead_rest%%[[:space:]]*}"
    lead_has_more || break
    lead_wrapper_kind "$word"
    [ -n "$lead_kind" ] || break
    case " ${2-} " in
      *" $lead_kind "*) break ;;
    esac
    lead_drop_word
    lead_drop_options "$lead_kind"
  done
  lead_first="${lead_rest%%[[:space:]]*}"
  lead_first="${lead_first##*/}"
  lead_first="${lead_first//\\/}"
  if [ "$fold" -eq 1 ]; then
    shopt -s nocasematch
  fi
  return 0
}
