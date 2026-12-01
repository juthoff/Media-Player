#!/usr/bin/env bash
#
# LINT FIXTURE, NOT A LIBRARY. Read as text by test/lint-deadlines.pl, which follows
# fixtures/lint-fail-closed-indirect.sh's source line here: this file names fail-closed.sh on a
# code line, so that hook gets its deadline indirectly and must be reported (#931 b). It lives in
# fixtures/lib/ because the lint resolves `lib/<name>.sh` against the hook's own directory, as bash
# does at runtime. Sourced by mistake, it returns 1 before that line.
#
echo 'lint fixture, not a library' >&2
return 1
. "$(dirname "$0")/lib/fail-closed.sh" 2
