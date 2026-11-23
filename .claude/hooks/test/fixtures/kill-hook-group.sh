#!/usr/bin/env bash
#
# Stand-in for `gh auth token` in the ensure-gh-account signal case: SIGKILLs its own process group,
# which lib/deadline.pl made the wrapped hook's group, so the hook dies by a signal no EXIT trap sees.
# Proves the wrapper denies a hook killed by a signal instead of forwarding its empty output, which
# Claude Code would read as a silent pass.
#
kill -KILL 0
