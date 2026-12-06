#!/usr/bin/env bash
#
# PreToolUse(Edit|Write) hook — no loops and no path variables in Claude's scratch scripts.
#
# Applies only to script files (.sh .bash .zsh .py .js .mjs .cjs .ts .tsx .go .pl .pm .rb) under
# the project tmp dir (lib/allow-list.sh derives it; alias under /tmp accepted) or in Claude Code's
# session scratchpad, /private/tmp/claude-<uid>/s/<digits>/scratchpad, which tmp-dir-guard.sh lets
# Claude write to. Repo sources are not touched by it. The written text (`content` for Write, `new_string` for Edit) is refused when
# it contains
#   - a loop: shell for/while/until/select; Python for/while and comprehensions; JS/TS for (...),
#     for ... of/in, while (...), do {, .forEach(; Go for
#   - a variable that holds a path: an assignment of a path literal ('/..', '~..', './..') or of a
#     path builder (mktemp, os.path.join, Path(, tempfile., path.join, path.resolve, os.tmpdir,
#     filepath.Join, os.TempDir, os.Getenv, ...)
# so each step is written out and each path appears literally where it is used.
#
# Lexical guard only; comments that look like code are refused too. Never allows, only denies.
#
set -euo pipefail
set -f
# shellcheck source=lib/fail-closed.sh
. "$(dirname "$0")/lib/fail-closed.sh"

input=$(cat)
file=$(printf '%s' "$input" | jq -r '.tool_input.file_path // empty')
[ -z "$file" ] && exit 0

# shellcheck source=lib/allow-list.sh
. "$(dirname "$0")/lib/allow-list.sh"

# Assignments, not `$(…)` in the case pattern: a failing substitution there never trips `set -e`,
# so a failing `id -u` would skip the checks below instead of denying (#1104).
prefix=$(tmp_prefix)
prefix_alias=$(tmp_prefix_alias)
case "$file" in
  "$prefix"/*|"$prefix_alias"/*) ;;
  *) is_claude_scratchpad "$file" || exit 0 ;;
esac

case "$file" in
  *.sh|*.bash|*.zsh) lang="sh" ;;
  *.py) lang=py ;;
  *.js|*.mjs|*.cjs|*.ts|*.tsx) lang=js ;;
  *.go) lang=go ;;
  *.pl|*.pm) lang=pl ;;
  *.rb) lang=rb ;;
  *) exit 0 ;;
esac

text=$(printf '%s' "$input" | jq -r '.tool_input.content // .tool_input.new_string // empty')
[ -z "$text" ] && exit 0

deny() {
  jq -cn --arg reason "$1" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$reason}}'
  exit 0
}

# Prints "<line>: <text>" of the first line matching the Perl regex $1, or nothing.
first_match() {
  printf '%s\n' "$text" | PATTERN="$1" perl -ne 'if (/$ENV{PATTERN}/) { chomp; print "$.: $_"; exit }'
}

case "$lang" in
  sh)
    loop='(^|[;&|]\s*)\s*(for|while|until|select)\b|\bdo\s*$'
    pathvar='^\s*(export\s+|local\s+|readonly\s+|declare\s+(-\w+\s+)?)?[A-Za-z_]\w*=["\x27]?(/|~|\./|\.\./|\$\(\s*(mktemp|pwd|dirname|realpath)|`\s*(mktemp|pwd)|\$\{?(HOME|TMPDIR|PWD|CLAUDE_PROJECT_DIR)\b)|\bmktemp\b'
    ;;
  py)
    loop='^\s*(async\s+)?(for|while)\b|\bfor\s+[\w\s,()]+\s+in\b'
    pathvar='^\s*[A-Za-z_][\w.]*\s*(:\s*[\w\[\]. ]+)?=\s*((r|f|rf|fr|b)?["\x27](/|~|\./|\.\./)|.*\b(os\.path\.(join|abspath|expanduser|dirname)|Path\(|pathlib\.|tempfile\.|os\.getcwd|os\.environ))'
    ;;
  js)
    loop='\bfor\s*(await\s*)?\(|\bwhile\s*\(|\bdo\s*\{|\.forEach\s*\('
    pathvar='\b(const|let|var)\s+[\w{}\[\], ]+(\s*:\s*[\w<>\[\]| ]+)?\s*=\s*([`"\x27](/|~|\./|\.\./)|.*\b(path\.(join|resolve|dirname)|os\.tmpdir|mkdtemp|process\.cwd|__dirname|import\.meta\.url))'
    ;;
  go)
    loop='^\s*for\b'
    pathvar='^\s*(var\s+)?[A-Za-z_]\w*\s*(:=|=)\s*(["`](/|~|\./|\.\./)|.*\b(os\.TempDir|filepath\.Join|os\.Getenv|os\.MkdirTemp|os\.CreateTemp|os\.Getwd|os\.UserHomeDir))'
    ;;
  pl)
    loop='\b(for|foreach|while|until)\b|\b(map|grep)\s*\{'
    pathvar='(\bmy\s+|\bour\s+)?[\$@%]\w+\s*=\s*(["\x27](/|~|\./|\.\./)|.*\b(File::Spec|File::Temp|tempdir|catfile|cwd\(|getcwd|\$ENV\{))'
    ;;
  rb)
    loop='\b(for|while|until|loop)\b|\.(each|each_with_index|each_line|times|map|select|reject)\b'
    pathvar='^\s*[@$]?[a-z_]\w*\s*=\s*(["\x27](/|~|\./|\.\./)|.*\b(File\.join|File\.expand_path|Dir\.(pwd|tmpdir|mktmpdir)|Pathname\.new|ENV\[))'
    ;;
esac

hit=$(first_match "$loop")
[ -n "$hit" ] && deny "Refusing a loop in scratch script $file (line $hit). Write each step out instead of looping."

hit=$(first_match "$pathvar")
[ -n "$hit" ] && deny "Refusing a path held in a variable in scratch script $file (line $hit). Write the literal path wherever it is used."

exit 0
