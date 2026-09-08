#!/usr/bin/env bash
# Stop hook.
#
# Runs when the main agent finishes a task (rather than on every file edit).
# It inspects the working tree for modified source files, works out which
# languages were touched, and — if any are reviewable — blocks the stop to inject
# a system-reminder telling the main agent to dispatch the matching review agents
# in parallel:
#   - go-best-practices          (idiomatic Go; only when .go files changed)
#   - typescript-best-practices  (idiomatic TS/React; only when .ts/.tsx changed)
#   - security-review            (exploitable-vulnerability review; always)
#   - test-author                (PLAN-mode test scenario list; always)
#   - doc-author                 (PLAN-mode documentation plan for EVERY
#                                 declaration, exported and unexported)
#   - maintenance-reviewer       (PLAN-mode inline-comment + rename/extract plan
#                                 for INTERNALS; lane-split with doc-author —
#                                 see those agent files)
# and THEN, only after those return, one more subagent sequentially:
#   - followup-tracker           (records outstanding follow-ups as GitHub issues)
# followup-tracker runs last on purpose, so it can capture both the follow-ups
# from the task being performed and any surfaced by the reviewers. The hook
# itself never reviews, writes tests, writes docs, comments internals, or tracks
# follow-ups — it only nudges.
#
# Each agent is asked for AT MOST ONCE PER SESSION. The hook reads the session
# transcript (the `transcript_path` in its input) and drops every agent that the
# main agent has already dispatched in this session, whether that dispatch came
# from an earlier nudge or from a slash command's own review step. When nothing
# is left to ask for, it stays silent.
#
# Why once per session (DO NOT weaken without re-validating): the hook fires on
# EVERY turn end while the tree is dirty, and the `stop_hook_active` flag only
# covers the one continuation the block itself triggers. The next turn — a user
# reply approving a plan, or a task notification from a background subagent
# finishing — is a fresh turn against a tree that is still uncommitted, so a
# working-tree check alone re-armed the hook on every completion and the same
# batch was dispatched over and over (one multi-issue session showed 420 nudges
# and 41 dispatches of a single reviewer). The batch's own edits — doc-author,
# maintenance-reviewer and test-author implementing their plans — are exactly
# what keeps the tree dirty, so the agents re-triggered themselves. Keying on
# the transcript instead of the tree is what makes "once" mean once.
#
# Why parallel is safe (DO NOT change without re-validating):
# The review agents can run concurrently because two invariants hold, and ONLY
# because both hold:
#   1. All of them are report/PLAN mode — they produce written reports or plans,
#      never edits. Concurrent execution cannot create file-write conflicts
#      because nothing is being written. (go-best-practices,
#      typescript-best-practices and security-review are read-only reviewers;
#      test-author, doc-author and maintenance-reviewer default to PLAN mode.)
#   2. doc-author and maintenance-reviewer are lane-split at the agent level.
#      The split is by POSITION, not visibility: doc-author owns the doc comment
#      attached to a declaration (including unexported ones); maintenance-reviewer
#      owns comments inside function bodies. They don't coordinate at runtime
#      because they were designed not to overlap.
# If you ever (a) add an IMPLEMENT-by-default agent to this parallel batch,
# (b) add an agent whose surface overlaps an existing one, or (c) move
# followup-tracker into the parallel group, you must re-sequence — the parallel
# design depends on those invariants. followup-tracker is sequential because it
# has a real information dependency on the others' outputs.
#
# Reviewing at task completion (instead of per-edit) means the agents see the
# final state of each file once, rather than thrashing on intermediate edits.
#
# Exit 0 + no stdout when nothing relevant changed, when every applicable agent
# has already run this session, or when we are already resuming from a previous
# block (stop_hook_active).

set -eu

input="$(cat)"

# Loop guard: if this stop is itself a continuation triggered by our previous
# block, don't block again.
stop_active="$(printf '%s' "$input" | jq -r '.stop_hook_active // false')"
[ "$stop_active" = "true" ] && exit 0

cd "${CLAUDE_PROJECT_DIR:-.}" 2>/dev/null || exit 0

# Bail quietly if we're not in a git work tree.
git rev-parse --is-inside-work-tree >/dev/null 2>&1 || exit 0

# Collect changed files: tracked modifications vs HEAD + untracked files.
changed="$(
  {
    git diff --name-only HEAD 2>/dev/null
    git ls-files --others --exclude-standard 2>/dev/null
  } | sort -u
)"

[ -n "$changed" ] || exit 0

# Filter down to reviewable source files, and note which languages appear.
src_files=""
has_go=0
has_ts=0
has_other=0

while IFS= read -r f; do
  [ -n "$f" ] || continue

  # Generated trees — rewritten by `make generate`; a defect there belongs to
  # contracts/openapi.yaml, not to the generated file.
  case "$f" in
    server/internal/api/gen/*|*/server/internal/api/gen/*) continue ;;
    packages/api-client/*|*/packages/api-client/*) continue ;;
  esac

  # Vendored / build output / editor noise.
  case "$f" in
    */node_modules/*|node_modules/*) continue ;;
    */dist/*|dist/*|*/build/*|build/*|vendor/*|*/vendor/*) continue ;;
    *.d.ts|*.min.js|*.map) continue ;;
    .DS_Store|*/.DS_Store|.claude/*) continue ;;
  esac

  # Tests are the test author's output, not review input.
  case "$f" in
    *_test.go) continue ;;
    *.test.ts|*.test.tsx|*.spec.ts|*.spec.tsx|*/__tests__/*) continue ;;
  esac

  case "$f" in
    *.go)
      has_go=1 ;;
    *.ts|*.tsx)
      has_ts=1 ;;
    *.swift|*.sql|*.yaml|*.yml)
      has_other=1 ;;
    *)
      case "$(basename -- "$f")" in
        Makefile|makefile|Dockerfile|Dockerfile.*) has_other=1 ;;
        *) continue ;;
      esac
      ;;
  esac

  src_files="${src_files}${f}"$'\n'
done <<EOF
$changed
EOF

# Trim trailing newline; bail if nothing reviewable changed.
src_files="$(printf '%s' "$src_files" | sed '/^$/d')"
[ -n "$src_files" ] || exit 0

# Agents already dispatched in this session. Every subagent launch is recorded
# in the transcript as an assistant `tool_use` named `Agent` whose input carries
# `subagent_type`; collecting those names is what makes the nudge once-only. A
# missing or unreadable transcript yields the empty set, i.e. every agent is
# still owed — the hook degrades to nudging, never to silence.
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
ran() {
  printf '%s\n' "$already" | grep -qx -- "$1"
}

# Render the file list as a markdown bullet list for the reminder.
file_list="$(printf '%s\n' "$src_files" | sed 's/^/  - `/; s/$/`/')"

# Build the parallel agent list from the languages actually present, minus the
# agents this session has already dispatched.
n=0
agents=""
add_agent() {
  ran "$1" && return 0
  n=$((n + 1))
  agents="${agents}  ${n}. ${2}"$'\n'
}

if [ "$has_go" -eq 1 ]; then
  add_agent go-best-practices "\`go-best-practices\` — produces a prioritized findings report on the changed Go: error wrapping, resource lifetime, context plumbing, concurrency, HTTP/streaming correctness, filesystem path handling, SQL, and the no-cgo/arm64 cross-compile constraint. Never edits code. Relay any Blocking findings to the user."
fi

if [ "$has_ts" -eq 1 ]; then
  add_agent typescript-best-practices "\`typescript-best-practices\` — produces a prioritized findings report on the changed TypeScript/React: typing rigor, null/undefined handling, async correctness, hook rules, module boundaries, and media-playback handling. Never edits code. Relay any Blocking findings to the user."
fi

add_agent security-review "\`security-review\` — produces an exploitability-ranked security findings report (path traversal out of a library root, HMAC stream-token forgery or leakage, device-token auth bypass, command injection into \`ffprobe\`/\`ffmpeg\`, SQL injection, range-header and resource-exhaustion abuse, XSS in the PWA, secrets in deployment config). Never edits code. Relay any Critical/High findings to the user as blocking."

add_agent test-author "\`test-author\` — runs in PLAN mode by default; produces a scenario list with the attributes each checks, a coverage matrix, and the test-file name it would use. Covers Go, TypeScript and Swift, routing by file type. Does not write tests unless the user replies with explicit approval."

add_agent doc-author "\`doc-author\` — runs in PLAN mode by default; produces a per-declaration documentation plan. **This repo expects all code to be documented** — every \`func\`, \`type\`, \`const\`, \`var\`, struct field, component and hook, exported AND unexported — so the plan reports a documented/total count per file. Owns the doc comment attached to a declaration, in any language. Does not write docs unless the user replies with explicit approval."

add_agent maintenance-reviewer "\`maintenance-reviewer\` — runs in PLAN mode by default; produces a thorough, severity-tagged candidate list of inline comments AND rename/extract suggestions for INTERNALS (function bodies, branches, locals, magic numbers). Strictly lane-split with the doc author: it never touches a doc comment attached to a declaration. Does not modify executable code; renames/extractions are surfaced as suggestions only. Does not write comments unless the user replies with explicit approval."

# The sequential tail is owed only if followup-tracker has not run either.
need_followup=1
ran followup-tracker && need_followup=0

# Everything applicable has already run this session: nothing to nudge.
if [ "$n" -eq 0 ] && [ "$need_followup" -eq 0 ]; then
  exit 0
fi

once_note="Each of these agents is asked for at most once per session: the ones already dispatched in this session have been left out of the list above, so do not re-run them."

if [ "$n" -gt 0 ]; then
  reason="The task is wrapping up. The following source file(s) were changed during this task:
${file_list}

Before stopping, dispatch ALL ${n} of the following subagents in parallel (single message, ${n} Agent tool calls) against the changed file(s) above:
${agents}
Dispatch them concurrently; their results are independent and they will not overlap. This parallelism is safe because (a) all of them are report/PLAN mode — the best-practices reviewers and security-review are read-only, and the other three default to PLAN mode, so none edit code and concurrent execution cannot create file-write conflicts — and (b) doc-author and maintenance-reviewer are lane-split at the agent level by position: the former owns the doc comment attached to a declaration, the latter owns comments inside function bodies. Summarize all ${n} back to the user after they return — keep the summary tight (one short section per agent). ${once_note}"

  if [ "$need_followup" -eq 1 ]; then
    reason="${reason}

Then, and ONLY after all ${n} have returned and been summarized, dispatch one more subagent SEQUENTIALLY (not in parallel with the others, because it depends on their output):
  $((n + 1)). \`followup-tracker\` — records outstanding follow-ups as GitHub issues. In its prompt, pass it BOTH (a) any deferred work or follow-ups from the task you just completed, AND (b) any follow-ups surfaced by the agents above (should-fix findings you are not addressing now, unremediated security findings, deferred tests, undocumented declarations, deferred maintenance comments, deferred renames/extractions). It must run last precisely so it can capture the follow-ups from the other agents in addition to those from the task. If there is genuinely nothing to defer, still invoke it and let it record nothing."
  fi
else
  reason="The task is wrapping up. The following source file(s) were changed during this task:
${file_list}

Every review agent has already been dispatched in this session, so do not re-run any of them. One subagent is still owed — dispatch it now:
  1. \`followup-tracker\` — records outstanding follow-ups as GitHub issues. In its prompt, pass it BOTH (a) any deferred work or follow-ups from the task you just completed, AND (b) any follow-ups surfaced by the review agents that ran earlier in this session (should-fix findings you are not addressing now, unremediated security findings, deferred tests, undocumented declarations, deferred maintenance comments, deferred renames/extractions). If there is genuinely nothing to defer, still invoke it and let it record nothing. ${once_note}"
fi

jq -n --arg r "$reason" '{decision: "block", reason: $r}'
