#!/usr/bin/env bash
#
# Runs every case in cases.jsonl through the hook it names and compares the decision.
#   expect: deny | ask | allow  → the hook must emit that permissionDecision
#   expect: block               → the hook must emit {"decision":"block"} (Stop hooks)
#   expect: pass                → the hook must emit nothing
# An optional "reason" string must also appear in the hook's permissionDecisionReason (or Stop
# reason), so a case can tell two denies apart, e.g. a deadline refused as malformed from one
# accepted and then run out.
# An optional "env" object on a case is exported to the hook (e.g. to stub a command). The
# fail-closed cases stub through PATH: fixtures/jq fails the hook's first jq (reading its input),
# fixtures/jq-cn-fails/jq only the `jq -cn` that prints its decision, fixtures/perl-fails/perl
# every perl but lib/deadline.pl (#924), fixtures/perl-0ne-fails/perl only the `perl -0ne` match
# steps whose 0/1 status a hook reads as match/no match, exiting 2 so it must be denied (#1098),
# fixtures/grep-fails/grep every grep, exiting 2 for the same reason (#925),
# fixtures/ps-fails/ps the wrapper's parent check (#929), and fixtures/id-fails/id and
# fixtures/git-fails/git the `id -u` and `git rev-parse` that lib/allow-list.sh derives the project
# tmp dir from, so a hook must deny rather than check against /private/tmp/claude- or a `.` root
# (#1104).
# The two block-cd pass cases under the #924 stubs are their controls: a stub that broke the
# deadline.pl hand-off or the real-jq exec would still pass every deny case, so the perl-fails one
# sends "" to stop before any perl. The tmp-dir-guard `mkdir -p` deny case under the #1098 stub is
# its control: it reaches its decision without a `-0ne` step, and its reason ("not in a listed
# subdirectory") tells that deny from the fail-closed one, so it fails if the stub broke the
# real-perl exec that lib/deadline.pl and lib/strip-shell-text.pl go through.
# An optional "pad" object, {"word":"<w>","count":N}, appends <w> repeated N times to
# .tool_input.command (after the token replacement below) and is dropped before the line reaches
# the hook, so a case can feed a command long enough to make a hook slow without spelling it out.
# A FAIL prints the unpadded tool_input.
# An optional "launch" string is a command placed between the env assignments and the hook path,
# so the hook runs as its child (e.g. fixtures/parent-pid-launcher.sh, which exports its own pid as
# HOOK_DEADLINE_WRAPPER_PID, #929). It is token-replaced like the rest of the line, contains no
# spaces, and is dropped before the line reaches the hook. fixtures/fsize-limit-launcher.sh makes
# every here-string a padded case pushes past the pipe buffer fail as on a full disk (#1108; its
# header has the mechanics); its pass case is the control that the hook otherwise still runs.
# fixtures/cwd-outside-repo-launcher.sh runs the hook from `/`, outside any repo, so with
# fixtures/gitconfig-aliases-in-repos an alias exists only in the repo a `git -C` names (#1137).
# A "hook" may name a test fixture instead: test/fixtures/allow-list-probe, run with "launch":"bash",
# answers is_listed_project from lib/allow-list.sh against fixtures/allow-last-refused.allow, because
# the lib fixes its list to .claude/tmp-subdirs.allow and no hook can be pointed elsewhere (#925).
#
# Cases stay portable across clones and users through five tokens, replaced in the whole line
# before it reaches the hook (lib/allow-list.sh derives the same values for the hooks themselves):
#   PROJECT_DIR     the repository root
#   TMP_ROOT        /private/tmp/claude-<uid>            TMP_ROOT_ALIAS   /tmp/claude-<uid>
#   TMP_PREFIX      the project tmp dir under TMP_ROOT   TMP_ALIAS        the same under /tmp
# A sixth, STUB_PATH_TAIL, is fixed rather than derived: the system PATH a stub case's fixture dir
# is prepended to ("PATH":"<fixture dir>:STUB_PATH_TAIL"), so the hook still finds bash, jq and
# the real tools behind the stub (#1099).
# The name CLAUDE_PROJECT_DIR is left intact, so a case's "env" can override it.
# The absolute entries in .claude/tmp-subdirs.allow that the allow-scratch-ts cases rely on are
# written for uid 501; on another machine, edit them to that machine's uid.
#
# After the cases, two lints run as counted cases: no hook source may recommend an unquoted
# heredoc, and lint-deadlines.pl must accept .claude/settings.json (every fail-closed PreToolUse
# hook's deadline at least 1 s below its timeout), ignore
# fixtures/lint-ignored-without-fail-closed.json (a hook that does not source fail-closed.sh),
# accept a 3.1 s deadline under a 4.1 s timeout (exactly 1 s, in decimals a double misreads), and
# reject each settings-*.json fixture under fixtures/ with exit 1 and the offender line paired with
# it below: a deadline at its timeout (default 4 s and explicit 25 s), a deadline less than 1 s
# below its timeout (default 4 s under 4.01), a deadline at a timeout so large (1e17 s) that the
# microsecond headroom sum rounds away the 1 s, no timeout, a non-numeric timeout, a deadline under
# the 0.001 s floor, a source line not in the canonical form, fail-closed.sh named on two code lines,
# and fail-closed.sh reached through another library (fixtures/lib/indirect-fail-closed.sh). The
# fixtures/lint-*.sh scripts and fixtures/lib/ are text for the lint only; each exits 1 (or returns
# 1) before its source line if run.
#
# Usage: .claude/hooks/test/run-cases.sh   (or `make test-hooks`)
# Repo tooling, not a scratch script, so the no-loop rule for Claude's scratch scripts does not apply.
#
set -uo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
project_dir="$(cd "$here/../../.." && pwd)"
# shellcheck source=../lib/allow-list.sh
CLAUDE_PROJECT_DIR="$project_dir" . "$here/../lib/allow-list.sh"
export CLAUDE_PROJECT_DIR="$project_dir"
# Each returns 1 and prints nothing when `id -u` or git fails (#1104); without `set -e` here, an
# unchecked failure would turn every TMP_* token into an empty string and the cases into nonsense.
tmp_root_v="$(tmp_root)" || { printf 'run-cases: cannot derive the tmp root (id -u failed)\n' >&2; exit 1; }
tmp_root_alias_v="$(tmp_root_alias)" || { printf 'run-cases: cannot derive the tmp root alias (id -u failed)\n' >&2; exit 1; }
tmp_prefix_v="$(tmp_prefix)" || { printf 'run-cases: cannot derive the tmp prefix (id -u or git failed)\n' >&2; exit 1; }
tmp_alias_v="$(tmp_prefix_alias)" || { printf 'run-cases: cannot derive the tmp prefix alias (id -u or git failed)\n' >&2; exit 1; }
fail=0
total=0

while IFS= read -r line; do
  [ -z "$line" ] && continue
  total=$((total + 1))
  # CLAUDE_PROJECT_DIR contains the PROJECT_DIR token; park it so a case's "env" can still
  # override the variable by name.
  line="${line//CLAUDE_PROJECT_DIR/CLAUDE_@PROJECT@_DIR}"
  line="${line//TMP_ROOT_ALIAS/$tmp_root_alias_v}"
  line="${line//TMP_PREFIX/$tmp_prefix_v}"
  line="${line//TMP_ALIAS/$tmp_alias_v}"
  line="${line//TMP_ROOT/$tmp_root_v}"
  line="${line//PROJECT_DIR/$project_dir}"
  line="${line//STUB_PATH_TAIL//opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin}"
  line="${line//CLAUDE_@PROJECT@_DIR/CLAUDE_PROJECT_DIR}"
  hook=$(printf '%s' "$line" | jq -r '.hook')
  expect=$(printf '%s' "$line" | jq -r '.expect')
  # One KEY=VALUE word per entry; values in cases contain no spaces, so word splitting is intended.
  case_env=$(printf '%s' "$line" | jq -r '(.env // {}) | to_entries[] | "\(.key)=\(.value)"')
  # FAIL prints $line, not $input: a padded command runs to megabytes (header: "pad").
  input=$(printf '%s' "$line" | jq -c 'if .pad then .tool_input.command += (.pad.word * .pad.count) | del(.pad) else . end | del(.launch)')
  # Empty when absent, so the unquoted expansion below adds no word (header: "launch").
  launch=$(printf '%s' "$line" | jq -r '.launch // empty')
  # shellcheck disable=SC2086
  out=$(printf '%s' "$input" | env CLAUDE_PROJECT_DIR="$project_dir" $case_env $launch "$here/../$hook.sh" 2>&1)
  got=$(printf '%s' "$out" | jq -r '.hookSpecificOutput.permissionDecision // .decision // empty' 2>/dev/null)
  [ -z "$got" ] && got=pass
  reason=$(printf '%s' "$line" | jq -r '.reason // empty')
  got_reason=$(printf '%s' "$out" | jq -r '.hookSpecificOutput.permissionDecisionReason // .reason // empty' 2>/dev/null)
  if [ "$got" != "$expect" ]; then
    fail=$((fail + 1))
    printf 'FAIL [%s] expected %s, got %s\n  case: %s\n  out:  %s\n' "$hook" "$expect" "$got" \
      "$(printf '%s' "$line" | jq -c '.tool_input')" "$out"
  elif [ -n "$reason" ] && [[ "$got_reason" != *"$reason"* ]]; then
    fail=$((fail + 1))
    printf 'FAIL [%s] expected %s with a reason containing %s\n  case: %s\n  out:  %s\n' "$hook" "$expect" \
      "$reason" "$(printf '%s' "$line" | jq -c '.tool_input')" "$out"
  fi
done < "$here/cases.jsonl"

# One more case: no hook may recommend what a hook refuses. An unquoted heredoc (`<<EOF`) in a
# deny message sent two sessions into a prompt, so a `<<EOF`/`<<-EOF` inside a quoted string on a
# non-comment line of a hook source fails the suite. Comments may describe the shape, and a hook's
# own `done <<EOF` loop input is code, not advice; this runner is excluded because its own pattern
# would match itself.
total=$((total + 1))
bad=$(grep -rnE '^[^#]*["'"'"'][^"'"'"']*<<-?EOF' "$here/.." --include='*.sh' --include='*.pl' | grep -v '/test/run-cases.sh:')
if [ -n "$bad" ]; then
  fail=$((fail + 1))
  printf 'FAIL [lint] a hook recommends an unquoted heredoc:\n%s\n' "$bad"
fi

# Eleven more: a fail-closed hook's deadline must sit at least 1 s below its settings.json timeout,
# or Claude Code kills it first and the call goes through unchecked (#927, #930). lint-deadlines.pl
# must accept the real settings.json, ignore a hook that does not source fail-closed.sh, and reject
# each settings-*.json fixture, one per way of getting it wrong.
total=$((total + 1))
if ! lint_out=$("$here/lint-deadlines.pl" "$project_dir/.claude/settings.json" 2>&1); then
  fail=$((fail + 1))
  printf 'FAIL [lint-deadlines] settings.json has a hook whose deadline is not at least 1 s below its timeout:\n%s\n' "$lint_out"
fi

# Runs lint-deadlines.pl on one fixture and requires exit 0 and no output.
#
#   expect_lint_clean settings-deadline-3.1-under-4.1.json
expect_lint_clean() {
  local fixture="$1" lint_out lint_status
  total=$((total + 1))
  lint_out=$("$here/lint-deadlines.pl" "$here/fixtures/$fixture" 2>&1)
  lint_status=$?
  if [ "$lint_status" -ne 0 ] || [ -n "$lint_out" ]; then
    fail=$((fail + 1))
    printf 'FAIL [lint-deadlines] fixtures/%s: expected exit 0 and no output, got exit %s:\n%s\n' \
      "$fixture" "$lint_status" "$lint_out"
  fi
}
# A hook without fail-closed.sh is not the lint's business, even with no timeout at all.
# The fixture borrows fixtures/checks-hang.sh as that hook, so it must never name fail-closed.sh.
expect_lint_clean lint-ignored-without-fail-closed.json
# Exactly 1 s of headroom in decimals a double cannot hold: 4.1 - 1 is 3.0999… as a float, so this
# passes only because the lint compares whole microseconds (#1117).
expect_lint_clean settings-deadline-3.1-under-4.1.json

# Runs lint-deadlines.pl on one fixture and requires exit 1 and the expected offender line. Exactly
# 1, not just non-zero: a missing or uncompilable lint also exits non-zero (127, 255). The message,
# not just any output: a fixture that fails for another reason must not pass as this one.
#
#   expect_lint_offender settings-no-timeout.json 'block-cd.sh: no timeout in settings'
expect_lint_offender() {
  local fixture="$1" want="$2" lint_out lint_status
  total=$((total + 1))
  lint_out=$("$here/lint-deadlines.pl" "$here/fixtures/$fixture" 2>&1)
  lint_status=$?
  if [ "$lint_status" -ne 1 ] || [[ "$lint_out" != *"$want"* ]]; then
    fail=$((fail + 1))
    printf 'FAIL [lint-deadlines] fixtures/%s: expected exit 1 with %s, got exit %s:\n%s\n' \
      "$fixture" "$want" "$lint_status" "$lint_out"
  fi
}
expect_lint_offender settings-default-deadline-timeout-4.json \
  'block-cd.sh: deadline 4 s leaves less than 1 s before its 4 s timeout'
expect_lint_offender settings-explicit-deadline-at-timeout.json \
  'guard-pr-merge.sh: deadline 25 s leaves less than 1 s before its 25 s timeout'
expect_lint_offender settings-default-deadline-under-4.01.json \
  'block-cd.sh: deadline 4 s leaves less than 1 s before its 4.01 s timeout'
expect_lint_offender settings-deadline-past-microsecond-precision.json \
  'lint-deadline-past-microsecond-precision.sh: deadline 100000000000000000 s leaves less than 1 s before its 100000000000000000 s timeout'
expect_lint_offender settings-no-timeout.json \
  'block-cd.sh: no timeout in settings'
expect_lint_offender settings-timeout-not-number.json \
  "block-cd.sh: timeout '5s' in settings is not a number"
expect_lint_offender settings-deadline-sub-millisecond.json \
  "lint-deadline-sub-millisecond.sh: deadline '0.0000001' on its fail-closed.sh source line is not a number of at least 0.001 s"
expect_lint_offender settings-source-trailing-comment.json \
  "lint-source-trailing-comment.sh: deadline '. \"\$(dirname \"\$0\")/lib/fail-closed.sh\" 2 # a trailing comment"
expect_lint_offender settings-fail-closed-twice.json \
  'lint-fail-closed-twice.sh: names fail-closed.sh on 2 code lines; source it once'
expect_lint_offender settings-fail-closed-indirect.json \
  'lint-fail-closed-indirect.sh: gets fail-closed.sh through lib/indirect-fail-closed.sh; source it directly from the hook'

printf '%d/%d passed\n' "$((total - fail))" "$total"
[ "$fail" -eq 0 ]
