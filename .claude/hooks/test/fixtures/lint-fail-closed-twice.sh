#!/usr/bin/env bash
#
# LINT FIXTURE, NOT A HOOK. Read as text by test/lint-deadlines.pl through
# settings-fail-closed-twice.json, never run: it names fail-closed.sh on two code lines, so which
# deadline it runs under depends on which line bash reaches; the lint must report it (#931 a).
# This comment naming fail-closed.sh does not count.
# Run by mistake, it exits 1 before the source lines, which would not resolve from fixtures/ anyway.
#
echo 'lint fixture, not a hook' >&2
exit 1
. "$(dirname "$0")/lib/fail-closed.sh" 2
. "$(dirname "$0")/lib/fail-closed.sh" 20
