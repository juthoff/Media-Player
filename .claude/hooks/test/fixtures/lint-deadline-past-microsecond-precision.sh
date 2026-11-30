#!/usr/bin/env bash
#
# LINT FIXTURE, NOT A HOOK. Read as text by test/lint-deadlines.pl through
# settings-deadline-past-microsecond-precision.json, never run: its fail-closed deadline,
# 100000000000000000 s, equals that fixture's timeout. In microseconds that is 1e23, where a
# double's spacing exceeds 2e6, so 1e23 - 1e6 rounds back to 1e23 and the headroom sum alone would
# pass the hook; the lint must still report it through the plain deadline-against-timeout comparison.
# Run by mistake, it exits 1 before the source line, which would not resolve from fixtures/ anyway.
#
echo 'lint fixture, not a hook' >&2
exit 1
. "$(dirname "$0")/lib/fail-closed.sh" 100000000000000000
