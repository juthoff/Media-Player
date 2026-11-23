#!/usr/bin/env bash
#
# Stand-in for `gh auth token` in the ensure-gh-account deadline case: hangs past any hook's time
# budget, like a `gh` stuck on a keychain prompt, and would then print a token. Without the deadline
# the hook would therefore pass after the sleep, so a deny proves lib/deadline.pl cut it off rather
# than the hook finding no credential.
#
sleep 60
echo hang-token
