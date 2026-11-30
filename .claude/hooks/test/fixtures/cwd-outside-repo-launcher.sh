#!/usr/bin/env bash
#
# Launcher for the `-C` alias cases (#1137): runs the hook named by its arguments with its working
# directory at `/`, outside any repository. Paired with fixtures/gitconfig-aliases-in-repos, whose
# aliases exist only inside a repo with a remote, it proves the hook reads aliases from the repo a
# `git -C <dir>` targets rather than from the directory it happens to run in. The hook is exec'd:
# nothing here needs to outlive it, and its status is the launcher's.
#
#   cwd-outside-repo-launcher.sh PROJECT_DIR/.claude/hooks/guard-local-only-staging.sh   < hook-input.json
#
cd / || exit 1
exec "$@"
