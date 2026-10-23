#!/usr/bin/env bash
#
# Runs every case in cases.jsonl through the hook it names and compares the decision.
#   expect: deny | ask | allow  → the hook must emit that permissionDecision
#   expect: block               → the hook must emit {"decision":"block"} (Stop hooks)
#   expect: pass                → the hook must emit nothing
# An optional "env" object on a case is exported to the hook (e.g. to stub a command).
#
# Cases stay portable across clones and users through five tokens, replaced in the whole line
# before it reaches the hook (lib/allow-list.sh derives the same values for the hooks themselves):
#   PROJECT_DIR     the repository root
#   TMP_ROOT        /private/tmp/claude-<uid>            TMP_ROOT_ALIAS   /tmp/claude-<uid>
#   TMP_PREFIX      the project tmp dir under TMP_ROOT   TMP_ALIAS        the same under /tmp
# The absolute entries in .claude/tmp-subdirs.allow that the allow-scratch-ts cases rely on are
# written for uid 501; on another machine, edit them to that machine's uid.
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
tmp_root_v="$(tmp_root)"
tmp_root_alias_v="$(tmp_root_alias)"
tmp_prefix_v="$(tmp_prefix)"
tmp_alias_v="$(tmp_prefix_alias)"
fail=0
total=0

while IFS= read -r line; do
  [ -z "$line" ] && continue
  total=$((total + 1))
  line="${line//TMP_ROOT_ALIAS/$tmp_root_alias_v}"
  line="${line//TMP_PREFIX/$tmp_prefix_v}"
  line="${line//TMP_ALIAS/$tmp_alias_v}"
  line="${line//TMP_ROOT/$tmp_root_v}"
  line="${line//PROJECT_DIR/$project_dir}"
  hook=$(printf '%s' "$line" | jq -r '.hook')
  expect=$(printf '%s' "$line" | jq -r '.expect')
  # One KEY=VALUE word per entry; values in cases contain no spaces, so word splitting is intended.
  case_env=$(printf '%s' "$line" | jq -r '(.env // {}) | to_entries[] | "\(.key)=\(.value)"')
  # shellcheck disable=SC2086
  out=$(printf '%s' "$line" | env CLAUDE_PROJECT_DIR="$project_dir" $case_env "$here/../$hook.sh" 2>&1)
  got=$(printf '%s' "$out" | jq -r '.hookSpecificOutput.permissionDecision // .decision // empty' 2>/dev/null)
  [ -z "$got" ] && got=pass
  if [ "$got" != "$expect" ]; then
    fail=$((fail + 1))
    printf 'FAIL [%s] expected %s, got %s\n  case: %s\n  out:  %s\n' "$hook" "$expect" "$got" \
      "$(printf '%s' "$line" | jq -c '.tool_input')" "$out"
  fi
done < "$here/cases.jsonl"

printf '%d/%d passed\n' "$((total - fail))" "$total"
[ "$fail" -eq 0 ]
