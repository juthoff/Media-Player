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
#      /private/tmp/claude- or /tmp/claude- (the scratchpad), under /dev/, or
#      the install directory of an installed, enabled plugin or under it.
# The project directory is $CLAUDE_PROJECT_DIR, or the git top level when the
# hook is run by hand without it.
#
# The plugin directories come from Claude Code's own records under the config
# directory ($CLAUDE_CONFIG_DIR, else $HOME/.claude): plugins/installed_plugins.json
# says where each plugin is installed, and enabledPlugins in the user, project and
# local settings files (merged in that order) says which are on. The selection is
# .claude/jq/enabled-plugin-paths.jq. Only the exact installed version's directory
# opens: another version beside it, or a sibling sharing its name as a prefix,
# stays denied. A missing or unreadable record means no plugin directory opens.
# Before matching, every heredoc's delimiter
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
config=${CLAUDE_CONFIG_DIR:-${HOME:-}/.claude}

# The file itself when it exists, /dev/null otherwise — jq slurps /dev/null as [].
existing_or_null() { if [ -f "$1" ]; then printf '%s' "$1"; else printf /dev/null; fi; }

# Newline-separated install directories of the installed, enabled plugins. Any jq
# failure (a malformed record) leaves the list empty, so the hook fails closed.
plugin_roots=$(jq -n -r \
  --slurpfile installed "$(existing_or_null "$config/plugins/installed_plugins.json")" \
  --slurpfile user "$(existing_or_null "$config/settings.json")" \
  --slurpfile project "$(existing_or_null "$root/.claude/settings.json")" \
  --slurpfile local "$(existing_or_null "$root/.claude/settings.local.json")" \
  --arg proj "$root" \
  -f "$(dirname "$0")/../jq/enabled-plugin-paths.jq" 2>/dev/null || true)

# Drop every heredoc body and its delimiter quoting, keeping the rest of the
# operator's line, across line breaks.
text=$(printf '%s\n' "$cmd" | perl -0pe '
  s/(?<!<)<<(-?)\s*(["\x27]?)(\w+)\2([^\n]*\n).*?^\t*\3$/<<$1$3$4/gms;
')

# Print the first path token that leaves the allowed roots, if any.
bad=$(printf '%s\n' "$text" | ROOT="$root" PLUGIN_ROOTS="$plugin_roots" perl -0ne '
  my $root = $ENV{ROOT};
  my @allowed = ("/private/tmp/claude-", "/tmp/claude-", "/dev/");
  # Plugin directories match as whole directories, like the project root. A record
  # naming "/" (empty once the trailing slash goes) or holding a "." or ".."
  # component is ignored rather than trusted.
  my @plugins = grep { length && !m{(?:^|/)\.\.?(?:/|$)} }
                map { s{/+$}{}r } split /\n/, ($ENV{PLUGIN_ROOTS} // "");
  while (/(?:^|[\s=<>|;&(])((?:~|\.\.|\/)[^\s;|&()<>]*)/g) {
    my $p = $1;
    if ($p =~ /^~/ || $p =~ m{(?:^|/)\.\.(?:/|$)}) { print $p; exit; }
    next unless $p =~ m{^/};
    next if $p eq $root || index($p, "$root/") == 0;
    next if grep { index($p, $_) == 0 } @allowed;
    next if grep { $p eq $_ || index($p, "$_/") == 0 } @plugins;
    print $p;
    exit;
  }
')

if [ -n "$bad" ]; then
  jq -nc --arg r "Do not touch $bad from Bash: reads outside the working directory are blocked. Use paths inside the repo, the scratchpad or an installed, enabled plugin, go -C server doc <pkg> or go -C server list -m -json <mod> for module source, or ask the user to /add-dir the directory." \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:"deny",permissionDecisionReason:$r}}'
  exit 0
fi

exit 0
