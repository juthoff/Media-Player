#!/usr/bin/env bash
#
# LINT FIXTURE, NOT A HOOK. Read as text by test/lint-deadlines.pl through
# settings-deadline-3.1-under-4.1.json, never run: a 3.1 s deadline under a 4.1 s timeout leaves
# exactly 1 s, which must pass. In floating point 4.1 - 1 is 3.0999…, so a plain float comparison
# would report it; this pins the lint's whole-microsecond comparison (#1117).
# Run by mistake, it exits 1 before the source line, which would not resolve from fixtures/ anyway.
#
echo 'lint fixture, not a hook' >&2
exit 1
. "$(dirname "$0")/lib/fail-closed.sh" 3.1
