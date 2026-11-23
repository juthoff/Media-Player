#!/usr/bin/env bash
#
# Stand-in for `gh pr checks` in the guard-pr-merge deadline case: never answers within a hook's
# time budget, like a `gh` stuck on the network. Proves a hook that hangs past its deadline is
# killed and denies rather than running into the settings.json timeout, which fails open.
#
exec sleep 60
