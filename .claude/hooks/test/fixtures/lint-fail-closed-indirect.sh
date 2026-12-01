#!/usr/bin/env bash
#
# LINT FIXTURE, NOT A HOOK. Read as text by test/lint-deadlines.pl through
# settings-fail-closed-indirect.json, never run: it never names fail-closed.sh itself but sources
# lib/indirect-fail-closed.sh (resolved against this script's directory, so fixtures/lib/), which
# does. Its deadline is then out of the lint's sight, so the lint must report it (#931 b).
# Run by mistake, it exits 1 before the source line.
#
echo 'lint fixture, not a hook' >&2
exit 1
. "$(dirname "$0")/lib/indirect-fail-closed.sh"
