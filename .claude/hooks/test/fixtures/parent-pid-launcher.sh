#!/usr/bin/env bash
#
# Launcher for the inherited HOOK_DEADLINE_WRAPPER_PID cases (#929): exports
# HOOK_DEADLINE_WRAPPER_PID as its own pid and runs the hook named by its arguments as a direct child, so the hook's $PPID
# equals the exported value without lib/deadline.pl ever having run. Proves a hook that merely sees
# its parent's pid in HOOK_DEADLINE_WRAPPER_PID still runs under the deadline wrapper. The hook is a
# child, not an exec: the trailing exit keeps bash from replacing itself, which would make the
# hook's parent this launcher's parent instead.
#
#   parent-pid-launcher.sh PROJECT_DIR/.claude/hooks/guard-pr-merge.sh   < hook-input.json
#
export HOOK_DEADLINE_WRAPPER_PID=$$
"$@"
exit "$?"
