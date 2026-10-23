#!/usr/bin/env bash
# Stop hook.
#
# Runs when the main agent finishes a task (rather than on every file edit). It
# inspects the working tree for source files THIS SESSION changed and, if any are
# reviewable, blocks the stop to inject a system-reminder driving this sequence:
#
#   TDD check (computed here, before the reminder is built):
#     The repo works test-first (red -> green -> refactor), so tests should
#     already have been written *before* the source change. Any package with
#     changed source but no changed/added test file is a "TDD gap"; its files
#     are listed in the reminder. Packages: server/, web/, packages/<name>/.
#
#   Batch A (parallel, read-only agents only):
#     - go-best-practices           (idiomatic Go; only when .go files changed)
#     - typescript-best-practices   (idiomatic TS/React; only when .ts/.tsx changed)
#     - security-review             (exploitable-vulnerability review; always)
#   Writers (strictly one after the other, after Batch A returns):
#     1. test-author                (ONLY on a TDD gap, and only if the change is
#                                    not exempt: IMPLEMENT mode, retrofit phase,
#                                    pre-approved, backfills coverage for the gap)
#     2. doc-author                 (pre-approved: plans, then documents every
#                                    declaration, exported and unexported, in the
#                                    same dispatch)
#     3. maintenance-reviewer       (pre-approved: plans, then applies every
#                                    comment candidate — weak, borderline, and
#                                    strong — in the same dispatch)
#   Triage (main agent, after the last writer returns):
#     - fix EVERY finding from Batch A, any severity, directly via Edit. Nothing
#       is deferred.
#
# This pipeline runs with blanket pre-approval: it never surfaces a finding as
# "blocking" and waits, and it never files a GitHub issue for something it just
# found. Every agent above is dispatched with an explicit instruction to skip its
# normal approval gate and implement everything in one pass. followup-tracker is
# NOT part of this sequence: a review finding in code from the task just
# completed gets fixed now, not filed for later. followup-tracker still exists
# for its original purpose (recording deliberate, user-directed scope decisions
# made elsewhere in a task, e.g. "leave X for later") — just not as a step this
# hook invokes.
#
# Why only read-only agents run in parallel (DO NOT change without re-validating):
#   go-best-practices, typescript-best-practices and security-review have no
#   Edit/Write tool, so they cannot conflict with anything. Every agent that
#   writes runs alone: coding stays one linear line of work, and parallel fan-out
#   is reserved for read-only review. Two agents on the SAME file risk a
#   lost-update race (one agent's Edit is computed against content the other
#   already changed, silently reverting it). Order: test-author first (pins
#   behaviour), then doc-author (declaration docs), then maintenance-reviewer
#   (inline comments on the post-doc file, so its line numbers are current).
#
# Why the triage step comes last: the main agent's own Edit calls would race with
# the writers above on the same files.
#
# Scope: only files this session edited (see record-session-edit.sh) are
# reviewed, so another session's or the user's uncommitted work in the shared
# working tree is left alone. No session id (an older harness) keeps the
# whole-tree behaviour; no log means nothing was edited here, so there is nothing
# to review.
#
# Once per session (kept from this repo's earlier hook; DO NOT weaken without
# re-validating): the hook fires on EVERY turn end while the tree is dirty, and
# `stop_hook_active` only covers the one continuation the block itself triggers.
# The pipeline's own edits keep both the tree and the session-edits log dirty, so
# keyed on those alone the hook re-armed on every completion and the same batch
# was dispatched over and over. It therefore also reads the session transcript
# (`transcript_path`) and goes silent once the pipeline's writers have been
# dispatched in this session. A missing transcript degrades to nudging, never to
# silence.
#
# Exit 0 + no stdout when nothing relevant changed, when the pipeline already ran
# this session, or when we are already resuming from a previous block.

set -eu

input="$(cat)"

# Loop guard: if this stop is itself a continuation triggered by our previous
# block, don't block again.
stop_active="$(printf '%s' "$input" | jq -r '.stop_hook_active // false')"
[ "$stop_active" = "true" ] && exit 0

hooks_dir="$(cd "$(dirname "$0")" && pwd)"
cd "${CLAUDE_PROJECT_DIR:-.}" 2>/dev/null || exit 0

# Bail quietly if we're not in a git work tree.
git rev-parse --is-inside-work-tree >/dev/null 2>&1 || exit 0

# shellcheck source=lib/allow-list.sh
. "$hooks_dir/lib/allow-list.sh"

# Map a repo-relative path to its package root. Tests and source are matched
# per package: a test change in web/ says nothing about server/.
package_of() {
  case "$1" in
    server/*) echo "server" ;;
    web/*) echo "web" ;;
    packages/*/*) echo "packages/$(printf '%s' "$1" | cut -d/ -f2)" ;;
    *) echo "(repo root)" ;;
  esac
}

# Collect changed files: tracked modifications vs HEAD + untracked files.
changed="$(
  {
    git diff --name-only HEAD 2>/dev/null
    git ls-files --others --exclude-standard 2>/dev/null
  } | sort -u
)"

# Keep only files THIS session edited (record-session-edit.sh logs every Edit/Write
# of this session, subagents included).
session="$(printf '%s' "$input" | jq -r '.session_id // empty')"
if [ -n "$session" ]; then
  edits_file="${SESSION_EDITS_DIR:-$(tmp_prefix)/session-edits}/${session}.txt"
  [ -s "$edits_file" ] || exit 0
  changed="$(printf '%s\n' "$changed" | grep -Fxf "$edits_file" || true)"
fi

[ -n "$changed" ] || exit 0

# Filter down to reviewable source files, note which languages appear, and
# remember which packages had a test file changed (for the TDD check below).
src_files=""
has_go=0
has_ts=0
test_pkgs=""

while IFS= read -r f; do
  [ -n "$f" ] || continue

  # Generated trees — rewritten by `make generate`; a defect there belongs to
  # contracts/openapi.yaml, not to the generated file.
  case "$f" in
    server/internal/api/gen/*|*/server/internal/api/gen/*) continue ;;
    packages/api-client/src/generated/*|*/packages/api-client/src/generated/*) continue ;;
  esac

  # Vendored / build output / editor noise / Claude Code's own config.
  case "$f" in
    */node_modules/*|node_modules/*) continue ;;
    */dist/*|dist/*|*/build/*|build/*|vendor/*|*/vendor/*) continue ;;
    *.d.ts|*.min.js|*.map) continue ;;
    .DS_Store|*/.DS_Store|.claude/*) continue ;;
  esac

  # Tests are not reviewed (noise), but they do count as TDD evidence for their
  # package.
  case "$f" in
    *_test.go|*.test.ts|*.test.tsx|*.spec.ts|*.spec.tsx|*/__tests__/*)
      test_pkgs="${test_pkgs}$(package_of "$f")"$'\n'
      continue
      ;;
  esac

  case "$f" in
    *.go) has_go=1 ;;
    *.ts|*.tsx) has_ts=1 ;;
    *.swift|*.sql|*.yaml|*.yml) ;;
    *)
      case "$(basename -- "$f")" in
        Makefile|makefile|Dockerfile|Dockerfile.*) ;;
        *) continue ;;
      esac
      ;;
  esac

  src_files="${src_files}${f}"$'\n'
done <<EOF
$changed
EOF

# Trim trailing newline; bail if nothing reviewable changed.
src_files="$(printf '%s' "$src_files" | grep -v '^$' || true)"
[ -n "$src_files" ] || exit 0

# Already ran this session? The pipeline's writers are recorded in the transcript
# as assistant `tool_use` calls named `Agent` with a `subagent_type`. Once
# doc-author or maintenance-reviewer has been dispatched here, the pipeline has
# run; stay silent. A missing or unreadable transcript yields the empty set.
transcript="$(printf '%s' "$input" | jq -r '.transcript_path // empty')"
already=""
if [ -n "$transcript" ] && [ -r "$transcript" ]; then
  already="$(
    jq -r 'select(.type == "assistant")
           | .message.content[]?
           | select(.type == "tool_use" and .name == "Agent")
           | .input.subagent_type // empty' "$transcript" 2>/dev/null \
      | sort -u
  )" || already=""
fi
if printf '%s\n' "$already" | grep -qx -- "maintenance-reviewer"; then
  exit 0
fi

# Render the file list as a markdown bullet list for the reminder.
file_list="$(printf '%s\n' "$src_files" | perl -pe 's/^/  - `/; s/$/`/')"

# TDD check: source files whose package has no changed/added test file. Files
# that are not code (yaml, sql, Makefile, Dockerfile) are not TDD subjects.
gap_files=""
while IFS= read -r f; do
  case "$f" in
    *.go|*.ts|*.tsx|*.swift) ;;
    *) continue ;;
  esac
  pkg="$(package_of "$f")"
  if ! printf '%s' "$test_pkgs" | grep -qxF -- "$pkg"; then
    gap_files="${gap_files}${f}"$'\n'
  fi
done <<EOF
$src_files
EOF
gap_files="$(printf '%s' "$gap_files" | grep -v '^$' || true)"

if [ -n "$gap_files" ]; then
  gap_list="$(printf '%s\n' "$gap_files" | perl -pe 's/^/  - `/; s/$/`/')"
  tdd_section="### TDD gap — source changed with no test change in the same package
This repo works test-first (red → green → refactor, the \`/tdd\` skill), but these source file(s) changed without any test file changing in their package:
${gap_list}

Say this plainly to the user: the change was **not** test-first. Then handle each file one of two ways:
  (a) If the change is exempt from TDD (no behaviour change: a pure refactor, type-only, comments/docs-only), name the exemption for the file and skip it.
  (b) Otherwise, run the conditional \`test-author\` (first writer below), for the non-exempt files only.

"
  test_author_item="  1. \`test-author\` — **only for the non-exempt TDD-gap files above** (skip it if every gap file is exempt). Tell it explicitly in the prompt: this is a pre-approved pipeline, IMPLEMENT mode, retrofit phase. Produce the plan, then immediately write and run the tests for every scenario in the same dispatch, without waiting for approval. The tests must pass against the current code, cover the behaviour that changed, and reach the repo's 100 % measured statement and branch coverage target for the gap files (named justification for anything unreachable).
"
else
  tdd_section=""
  test_author_item=""
fi

# Batch A: the read-only reviewers that apply to the languages touched.
batch_a=""
na=0
if [ "$has_go" -eq 1 ]; then
  na=$((na + 1))
  batch_a="${batch_a}  ${na}. \`go-best-practices\` — prioritized findings on the changed Go: error wrapping, resource lifetime, context plumbing, concurrency, HTTP/streaming correctness, filesystem path handling, SQL, and the no-cgo/arm64 cross-compile constraint; never edits code.
"
fi
if [ "$has_ts" -eq 1 ]; then
  na=$((na + 1))
  batch_a="${batch_a}  ${na}. \`typescript-best-practices\` — prioritized findings on the changed TypeScript/React: typing rigor, null/undefined handling, async correctness, hook rules, module boundaries, generated-client use, and media-playback handling; never edits code.
"
fi
na=$((na + 1))
batch_a="${batch_a}  ${na}. \`security-review\` — exploitability-ranked findings (path traversal out of a library root, HMAC stream-token forgery or leakage, device-token auth bypass, command injection into \`ffprobe\`/\`ffmpeg\`, SQL injection into SQLite, range-header and resource-exhaustion abuse, XSS in the PWA, secrets in deployment config), weighed against the project's accepted risks; never edits code.
"

reason="The task is wrapping up. The following source file(s) were changed by this session:
${file_list}

This pipeline runs with blanket pre-approval: every finding any of the agents below surfaces gets fixed or applied now, in this pass — never surfaced as a blocking checkpoint, and never filed as a GitHub issue. Work through this sequence before stopping:

${tdd_section}### Batch A — dispatch the ${na} read-only reviewer(s) in parallel (single message, one Agent tool call each):
${batch_a}Only these run in parallel: none of them has an Edit/Write tool. Summarize each back to the user after they return — keep it tight.
Give all of them the same fixed review brief and nothing else, so the review stays independent of how the change came about:
  - the changed files listed above (absolute paths) and the diff base: \`git diff HEAD\` for uncommitted work, \`origin/main...HEAD\` once it is committed;
  - optionally the original requirement (issue body or TDD scenarios), quoted verbatim, never paraphrased;
  - the instruction to start from the diff and to read callers, types and tests anywhere in the repo wherever a finding depends on them.
  Leave out any summary of the implementation, your reasoning, what was tried, and any claim that something is safe or correct.

### Writers — after Batch A has returned, dispatch ONE agent at a time, each only after the previous one has returned:
${test_author_item}  - \`doc-author\` — tell it explicitly in the prompt: this is a pre-approved pipeline; produce the plan and then immediately proceed to IMPLEMENT mode for every declaration (exported and unexported, trivial and substantial) in the same dispatch, without waiting for approval. **This repo expects all code to be documented.**
  - \`maintenance-reviewer\` — tell it explicitly in the prompt: this is a pre-approved pipeline; produce the plan and then immediately proceed to IMPLEMENT mode for every comment candidate (weak, borderline, and strong) in the same dispatch, without waiting for approval. Rename/extract suggestions are still never applied (the agent has no tool for that) — surface those to the user as-is.
Never run two of these at once: coding stays one linear line of work, and concurrent edits to the same file risk a lost-update race. Summarize each back to the user, calling out what it applied.

### Triage — after the last writer has returned:
Fix EVERY finding from the Batch A reports directly, yourself, via \`Edit\` — do this only now, after every writing agent above has already returned, to avoid racing with their edits:
  - From \`go-best-practices\` and \`typescript-best-practices\`: fix every **Blocking**, **Should-fix**, and **Nice-to-have** finding directly.
  - From \`security-review\`: fix every **Critical**, **High**, **Medium**, and **Low/hardening** finding directly; an **Accepted risk** entry is left as it is.
  - If a finding is genuinely ambiguous or needs a judgment call you can't confidently make from the code alone (e.g. a security fix that depends on an intended threat model, or a fix that would change external behavior), ask the user right now, in this same turn, and apply their answer immediately — do not defer it and do not file it as a follow-up.
  - After applying fixes, sanity-check the touched file(s) before stopping (re-read the diff; run \`make test\` if that's cheap, else the scoped go test / vitest run).

Do not invoke \`followup-tracker\` as part of this sequence — nothing found by this review pipeline should end up as a filed GitHub issue; it gets fixed in this pass instead."

jq -n --arg r "$reason" '{decision: "block", reason: $r}'
