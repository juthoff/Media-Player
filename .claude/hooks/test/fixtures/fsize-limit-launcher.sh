#!/usr/bin/env bash
#
# Launcher for the here-string cases (#1108): runs the hook named by its arguments as a child under
# a file-size limit of zero, so every here-string that needs a temp file fails to be created, as it
# would on a full disk. bash 5.1+ writes a here-string to a temp file only when it exceeds the pipe
# buffer, so a case pads its command past that size. The write fails with EFBIG; bash then skips the
# command with status 1, which a `grep -q … <<< "$cmd"` match step reads as "no match". Pipes and
# command substitutions write no file and still work, so the hook's input jq and a piped grep run
# as normal. SIGXFSZ is ignored because its default action would kill the shell at that write
# instead of letting the write fail. The hook is a child, not an exec, so the trailing exit hands
# back its status. Its stderr goes to /dev/null: bash reports each failed here-string there
# ("cannot create temp file for here-document"), and run-cases.sh reads the decision from stdout and
# stderr together, so that line before a fail-closed deny would read as no decision at all. Claude
# Code reads the decision from stdout alone, which is what this leaves.
#
#   fsize-limit-launcher.sh PROJECT_DIR/.claude/hooks/guard-local-only-staging.sh   < hook-input.json
#
# An empty action ignores SIGXFSZ here and in every child, so an oversized write returns EFBIG.
trap '' XFSZ
# Zero blocks: no process below this one may grow any file past zero bytes.
ulimit -f 0
"$@" 2>/dev/null
exit "$?"
