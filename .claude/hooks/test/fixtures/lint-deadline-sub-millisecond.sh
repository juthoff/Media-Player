#!/usr/bin/env bash
#
# LINT FIXTURE, NOT A HOOK. Read as text by test/lint-deadlines.pl through
# settings-deadline-sub-millisecond.json, never run: its fail-closed deadline, 0.0000001 s, is below
# the 0.001 s floor lib/deadline.pl enforces (Time::HiRes truncates it to 0, cancelling the alarm),
# so the lint must report it even though it is far below the timeout.
# Run by mistake, it exits 1 before the source line, which would not resolve from fixtures/ anyway.
#
echo 'lint fixture, not a hook' >&2
exit 1
. "$(dirname "$0")/lib/fail-closed.sh" 0.0000001
