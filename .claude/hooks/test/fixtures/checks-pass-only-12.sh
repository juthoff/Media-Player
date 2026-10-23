#!/usr/bin/env bash
#
# Stand-in for `gh pr checks` in the guard-pr-merge cases: green only for PR 12, red for any other
# PR or for no PR at all (= the current branch's PR). Proves the hook checks the PR being merged.
#
[ "${1:-}" = "12" ]
