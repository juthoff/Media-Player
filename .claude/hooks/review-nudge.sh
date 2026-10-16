#!/usr/bin/env bash
# Stop hook.
#
# Runs when the main agent finishes a task (rather than on every file edit).
# It inspects the working tree for modified source files, works out which
# languages were touched, and — if any are reviewable — blocks the stop to inject
# a system-reminder telling the main agent which agents to dispatch, in ONE
# FIXED ORDER:
#   1. test-author                (PLAN-mode test scenario list; writes after
#                                  approval)                          — alone
#   2. doc-author                 (PLAN-mode documentation plan for EVERY
#                                  declaration, exported and unexported;
#                                  writes after approval)             — alone
#   3. maintenance-reviewer       (PLAN-mode inline-comment + rename/extract plan
#                                  for INTERNALS; writes after approval) — alone
#   4. the read-only reviewers, in one parallel batch:
#        - go-best-practices         (idiomatic Go; only when .go files changed)
#        - typescript-best-practices (idiomatic TS/React; only when .ts/.tsx
#                                     changed)
#        - security-review           (exploitable-vulnerability review; always)
#   5. followup-tracker           (records outstanding follow-ups as GitHub
#                                  issues)                            — alone
# The hook itself never reviews, writes tests, writes docs, comments internals,
# or tracks follow-ups — it only nudges.
#
# Why writers run alone (DO NOT batch them without re-validating): test-author,
# doc-author, maintenance-reviewer and followup-tracker can all write. They start
# in PLAN mode, but once a plan is approved they implement it, and two of them
# implementing at once edit the same files from stale reads. So a writing agent
# is always the only Agent call in its message, and the next agent starts only
# after it has returned and its plan has been implemented or declined. Only the
# read-only reviewers in step 4 share a message, because nothing they do writes.
#
# Why this order: every writer runs first, so the read-only reviewers form one
# batch at the end and review the finished change — tests, docs and inline
# comments included. followup-tracker is last because it records what every
# earlier agent deferred, the reviewers' unaddressed findings among them.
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
# and 41 dispatches of a single reviewer). The agents' own edits — doc-author,
# maintenance-reviewer and test-author implementing their plans — are exactly
# what keeps the tree dirty, so the agents re-triggered themselves. Keying on
# the transcript instead of the tree is what makes "once" mean once.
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

# Build the ordered step list, minus the agents this session has already
# dispatched. `step` numbers the steps that are still owed, so the reminder
# never shows a gap where a finished agent used to be.
step=0
steps=""
add_step() {
  step=$((step + 1))
  steps="${steps}  ${step}. ${1}"$'\n'
}

alone="Dispatch it ALONE — the only Agent call in its message — and do not start the next step until it has returned and its plan has been implemented or declined."

if ! ran test-author; then
  add_step "\`test-author\` — runs in PLAN mode by default; produces a scenario list with the attributes each checks, a coverage matrix, and the test-file name it would use. Covers Go, TypeScript and Swift, routing by file type. Does not write tests unless the user replies with explicit approval. ${alone}"
fi

if ! ran doc-author; then
  add_step "\`doc-author\` — runs in PLAN mode by default; produces a per-declaration documentation plan. **This repo expects all code to be documented** — every \`func\`, \`type\`, \`const\`, \`var\`, struct field, component and hook, exported AND unexported — so the plan reports a documented/total count per file. Owns the doc comment attached to a declaration, in any language. Does not write docs unless the user replies with explicit approval. ${alone}"
fi

if ! ran maintenance-reviewer; then
  add_step "\`maintenance-reviewer\` — runs in PLAN mode by default; produces a thorough, severity-tagged candidate list of inline comments AND rename/extract suggestions for INTERNALS (function bodies, branches, locals, magic numbers). Strictly lane-split with the doc author: it never touches a doc comment attached to a declaration. Does not modify executable code; renames/extractions are surfaced as suggestions only. Does not write comments unless the user replies with explicit approval. ${alone}"
fi

# The read-only reviewers are the one batch that shares a message: none of them
# can write, so running them together cannot collide.
reviewers=""
nr=0
add_reviewer() {
  ran "$1" && return 0
  nr=$((nr + 1))
  reviewers="${reviewers}"$'\n'"       - ${2}"
}

if [ "$has_go" -eq 1 ]; then
  add_reviewer go-best-practices "\`go-best-practices\` — prioritized findings on the changed Go: error wrapping, resource lifetime, context plumbing, concurrency, HTTP/streaming correctness, filesystem path handling, SQL, and the no-cgo/arm64 cross-compile constraint. Relay any Blocking findings to the user."
fi

if [ "$has_ts" -eq 1 ]; then
  add_reviewer typescript-best-practices "\`typescript-best-practices\` — prioritized findings on the changed TypeScript/React: typing rigor, null/undefined handling, async correctness, hook rules, module boundaries, and media-playback handling. Relay any Blocking findings to the user."
fi

add_reviewer security-review "\`security-review\` — exploitability-ranked findings (path traversal out of a library root, HMAC stream-token forgery or leakage, device-token auth bypass, command injection into \`ffprobe\`/\`ffmpeg\`, SQL injection, range-header and resource-exhaustion abuse, XSS in the PWA, secrets in deployment config). Relay any Critical/High findings to the user as blocking."

if [ "$nr" -gt 0 ]; then
  add_step "The read-only reviewers — dispatch every one listed here together, in a single message (${nr} Agent tool call(s)). They never edit code, so this is the one step that runs in parallel. Apply the confirmed findings before the next step.${reviewers}"
fi

if ! ran followup-tracker; then
  add_step "\`followup-tracker\` — records outstanding follow-ups as GitHub issues. In its prompt, pass it BOTH (a) any deferred work or follow-ups from the task you just completed, AND (b) any follow-ups surfaced by the agents that ran in this session (should-fix findings you are not addressing now, unremediated security findings, deferred tests, undocumented declarations, deferred maintenance comments, deferred renames/extractions). It runs last because it records what every earlier agent deferred. If there is genuinely nothing to defer, still invoke it and let it record nothing. ${alone}"
fi

# Everything applicable has already run this session: nothing to nudge.
[ "$step" -gt 0 ] || exit 0

reason="The task is wrapping up. The following source file(s) were changed during this task:
${file_list}

Before stopping, dispatch the following against the changed file(s) above, strictly IN THIS ORDER, one step at a time:
${steps}
A step that can write (test-author, doc-author, maintenance-reviewer, followup-tracker) never runs at the same time as any other agent; only the read-only reviewers share a message. Summarize each step back to the user as it returns — keep it tight (one short section per agent). Each agent is asked for at most once per session: the ones already dispatched in this session have been left out of the list above, so do not re-run them."

jq -n --arg r "$reason" '{decision: "block", reason: $r}'
