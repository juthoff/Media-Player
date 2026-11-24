#!/usr/bin/env bash
#
# LINT FIXTURE, NOT A HOOK. Read as text by test/lint-deadlines.pl through
# settings-source-trailing-comment.json, never run: its fail-closed source line carries a trailing
# comment, which the lint cannot read a deadline from, so it must report the line as the deadline.
# Run by mistake, it exits 1 before the source line, which would not resolve from fixtures/ anyway.
#
echo 'lint fixture, not a hook' >&2
exit 1
. "$(dirname "$0")/lib/fail-closed.sh" 2 # a trailing comment hides the deadline from the lint
