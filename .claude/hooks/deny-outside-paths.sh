#!/usr/bin/env bash
#
# PreToolUse(Bash) hook — no paths outside the repository or the scratchpad in a
# Bash command.
#
# permissions.blockReadsOutsideWorkingDirectories refuses a read outside the
# working directories outright — `ls ~/go/pkg/mod/golang.org/x/text@v0.40.0`
# was blocked with no way to approve it. Denying it here first says why and
# names what works instead: a path inside the repository or the session
# scratchpad, `go -C server doc <pkg>` or `go -C server list -m -json <mod>` for
# module source, or the user adding the directory with /add-dir.
#
# A path token is a word starting with `/`, `~` or `..` that follows the start
# of a line, a blank, or one of = < > | ; & (. A URL's `//` follows a `:` and is
# not a token. A token is denied when it
#   1. starts with `~` (a home path — written absolute if it is in the repo),
#   2. is `..`, starts with `../`, or contains `/../` or ends in `/..`, or
#   3. is absolute and not the project directory or under it, under
#      /private/tmp/claude- or /tmp/claude- (the scratchpad), or under /dev/.
# The project directory is $CLAUDE_PROJECT_DIR, or the git top level when the
# hook is run by hand without it. Before matching, every heredoc's delimiter
# quoting and its body are removed, the same way deny-quotes.sh does it, so a
# path in a commit message passes.
#
# Emits a PreToolUse "deny" decision naming the first offending token on a
# match; silent otherwise. It only ever denies, never allows.
#
set -euo pipefail

cmd=$(jq -r '.tool_input.command // empty')
[ -z "$cmd" ] && exit 0

root=${CLAUDE_PROJECT_DIR:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}

# Drop every heredoc body and its delimiter quoting, keeping the rest of the
# operator's line, across line breaks.
text=$(printf '%s\n' "$cmd" | perl -0pe '
  s/(?<!<)<<(-?)\s*(["\x27]?)(\w+)\2([^\n]*\n).*?^\t*\3$/<<$1$3$4/gms;
')

# Print the first path token that leaves the allowed roots, if any.
bad=$(printf '%s\n' "$text" | ROOT="$root" perl -0ne '
  my $root = $ENV{ROOT};
  my @allowed = ("/private/tmp/claude-", "/tmp/claude-", "/dev/");
  while (/(?:^|[\s=<>|;&(])((?:~|\.\.|\/)[^\s;|&()<>]*)/g) {
    my $p = $1;
    if ($p =~ /^~/ || $p =~ m{(?:^|/)\.\.(?:/|$)}) { print $p; exit; }
    next unless $p =~ m{^/};
    next if $p eq $root || index($p, "$root/") == 0;
    next if grep { index($p, $_) == 0 } @allowed;
    print $p;
    exit;
  }
')

if [ -n "$bad" ]; then
  jq -nc --arg r "Do not touch $bad from Bash: reads outside the working directory are blocked. Use paths inside the repo or the scratchpad, go -C server doc <pkg> or go -C server list -m -json <mod> for module source, or ask the user to /add-dir the directory." \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$r}}'
  exit 0
fi

exit 0
