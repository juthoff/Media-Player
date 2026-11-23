---
name: finish-issue
description: Finish my highest-ranked assigned open issue — blocking work first, else the earliest milestone — solve it via /tdd (red → green → refactor), document it, prepare a commit, and close it
---

Work the single highest-ranked **open** GitHub issue **already assigned to me** end to end — blocking work first, otherwise the earliest milestone's highest priority, oldest breaking ties. Do this autonomously; only stop to ask if a step is genuinely ambiguous or destructive.

> **GitHub CLI:** invoke it as `.claude/bin/gh`, never bare `gh`. The shim pins the account to the
> one that owns `origin`; on a single-account machine it behaves identically. Bare `gh` uses the
> globally active account, which may have no access to this private repo — GitHub then answers 404
> rather than 403 while `gh` still exits 0, so an issue query comes back **silently empty**. If a
> query returns no issues, stop and report it rather than concluding there is no work to do.
> `gh auth …` is the one exception and stays unpinned.

> **Shell rules:** every command below is written to pass this repository's hooks — no quotes,
> globs, `--jq`, `sed`/`awk`, variables, loops or `cd`. `jq` programs live in `.claude/jq/` and are
> run with `jq -f`; bodies, comments and commit messages go through a quoted-delimiter heredoc
> (`--body-file - <<'EOF'`, `git commit -F - <<'EOF'`). Temporary files go only into a subdirectory
> of the session temp prefix named in the plan and listed in `.claude/tmp-subdirs.allow`
> (`tmp-dir-guard.sh`). See the **Shell rules** section of `CLAUDE.md`.

## 0. Plan first — and get the plan explicitly approved

- **Before anything else, call the `EnterPlanMode` tool** to switch into plan mode. Do this immediately, as your very first action — before any `.claude/bin/gh`, `git`, or file command.
- Everything up to and including the design is **read-only** and happens inside plan mode: issue selection (step 1), the ownership check (step 2), reading the issue, the `Explore` investigation and the `Plan` design. While plan mode is active, do not label, comment, branch, edit a file, or run any other writing command.
- Inside plan mode, in this order: (1) pick the issue (step 1); (2) confirm it is still open and assigned to me (step 2); (3) read it fully with `.claude/bin/gh issue view <number> --comments`; (4) investigate with the `Explore` agent to locate the files and code paths it touches — fan out the search and keep the conclusion, not the file dumps; (5) design the approach with the `Plan` agent; (6) write the plan into the plan file using **exactly the sections below**.
- When the design is settled, present the plan for approval by calling `ExitPlanMode`.

### Plan structure — write these sections, matching what plan mode produces

```markdown
## Context

Why this issue is being worked — the problem it solves and the intended outcome.

## Chosen issue

#<n> <title> — its milestone and priority label, why it won the ranking among your
assigned issues, and confirmation it is still assigned to me.

## Branch

<type>/issue-<n>-<short-slug>, and why that type.

## Approach

Numbered implementation steps.

## Critical files

Each file to create or modify and what changes in it. Name existing functions,
helpers, and patterns to reuse rather than proposing new ones.

## Risks & decisions

Trade-offs, anything touching a recorded decision in `README.md` / `docs/decisions/`,
and anything that would widen the issue beyond its stated scope.

## Test-first scenarios

The failing tests to write before any production code (red), each with its test
file and the behaviour it pins down. For a bug, the first one reproduces it. For
an exempt change (docs/config-only, pure refactor), name the exemption instead.

## Verification

The exact commands that prove the change works end to end — `make test` and
`make build`, plus `make test-race` when the change touches concurrency.
```

### The plan must be actively confirmed

- **Never proceed on silence, on an ambiguous reply, or on your own judgement that the change is obviously fine.** The plan is not approved until the user explicitly approves it.
- If `ExitPlanMode` returns anything other than an approval, treat it as a rejection: revise the plan and call `ExitPlanMode` again. Repeat until the user explicitly approves.
- **Only after an explicit approval** (plan mode exits) do you take the writing steps below — create the branch, run the `tdd` cycle (step 4), document, commit. The approval covers the branch name too, so **do not ask about the branch a second time** in step 3.
- If `EnterPlanMode` is not available in this session, do not skip the gate: post the same plan as a message and wait for an explicit go-ahead before writing anything.

## 1. Pick the issue

- This skill does **not** assign anything new — it picks up work that is already on your plate. The candidate set is therefore _only_ your open assigned issues; the ranking below decides which of them you finish first.
- **Rank on milestone, not on age alone.** This skill used to pick your oldest assigned issue outright, ignoring priority. It no longer does, and the reason is that `priority:*` labels are defined relative to their own milestone — `priority:medium` reads "Needed for **its** milestone", `priority:low` reads "can wait for **its milestone** to come round". Clearing the longest-outstanding issue is a fine tie-breaker but a poor primary key: it will happily finish a `priority:very-low` M5 issue ahead of the M2 work that the roadmap is actually waiting on. Milestone order is the roadmap order in [`README.md`](../../../README.md#roadmap), read off the `M<n>` prefix of the milestone title (`M1 - Foundation` → 1) — a build-up chain, **not a gate**.
- **The ranking — take the first key that discriminates:**
  1. **`priority:high` first, from any milestone.** The label means "Blocks the current milestone or other issues; do this next", so it outranks the roadmap order by its own definition.
  2. **Lower milestone number first** (`M1` before `M2`). An issue with **no** milestone sorts **last**, behind every milestoned issue.
  3. **Higher priority within a milestone**: `priority:medium` > `priority:low` > `priority:very-low` > no priority label.
  4. **Oldest first** (lowest issue number) — the longest-outstanding issue still wins, but only among equals.
- Rank **client-side**: `.claude/bin/gh issue list` sorts by date and can express none of these keys, so the first row it returns is not the answer — the first row `rank-issues.jq` prints is:
  ```bash
  .claude/bin/gh issue list --state open --assignee @me --json number,title,labels,milestone,assignees --limit 100 | jq -r -f .claude/jq/rank-issues.jq
  ```
- If `$ARGUMENTS` contains an issue number, work that issue instead of auto-picking — but first confirm it is open and assigned to me (`.claude/bin/gh issue view <number> --json assignees,state`). If it is not assigned to me, say so and stop rather than silently taking over someone else's work.
- If there are no open issues assigned to me, report that and stop.
- Announce which issue you chose and why — **its milestone and its priority**, and that it is assigned to you — before proceeding.

## 2. Confirm it is yours

- No assignment step is needed — the issue is already assigned to you. This check is read-only, so it happens **inside plan mode**, before the plan is written:
  ```bash
  .claude/bin/gh issue view <number> --json number,title,assignees,state
  ```
- If somehow it is no longer assigned to you (e.g. reassigned since you listed it), stop and report rather than proceeding.

## 3. Understand & plan

- The issue was already read fully and investigated with the `Explore` and `Plan` agents inside plan mode (step 0) — don't repeat that work here.
- **Create the working branch off `main`.** The branch name was approved as part of the plan, so create it without asking again — but never before the plan is approved. Always branch from the latest `main`, never from the currently checked-out branch. The name has the form `<type>/issue-<number>-<short-slug>`, where `<type>` is one of `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `chore` (match the issue's nature), and `<short-slug>` is 2–5 kebab-case words describing the change (not the implementation). Example: `fix/issue-42-range-header-parsing`. Cross-check `git branch -a` if unsure.
  ```bash
  git fetch origin main
  git checkout -b <type>/issue-<number>-<slug> origin/main
  ```

  - If the approved plan said to continue on the current branch instead, respect that and note it in the final report.

## 4. Test-driven implementation — hand off to `/tdd`

- **No production code before a failing test.** Do not run the red → green → refactor cycle inline: invoke the **`tdd` skill** (Skill tool), which owns it. Pass as its args the approved **Test-first scenarios** from the plan (each with its test file and the behaviour it pins down), the target source files, the issue number, and the word **`go`**. The plan approval already confirmed the scenarios, so `go` stops `tdd` from asking a second time.
- Tell it in those args what `tdd` does not cover on its own:
  - For a bug, the first scenario reproduces the bug as the issue reports it.
  - The conventions of whatever it touches — `CLAUDE.md`, the directory's `README.md`, the path rules in `.claude/rules/` (Go: no cgo, path confinement, never log a signed URL; web: generated client only, no Service Worker; contract: edit the spec, `make generate`, commit both trees with it). `README.md` and `docs/decisions/` hold the recorded decisions — no transcoding, direct play only, LAN-only plain HTTP, read-only NAS with caches on the Pi's SSD — and a change never undoes one.
  - **Do not leave any hint in the code that it was AI-generated.** No comments, tags, banners, or attribution like `// AI-generated`, `// Generated by Claude`, `@generated`, or similar. Comments must read like a human author's — explain the _why_, match the surrounding code's comment density and style, and add nothing that references the assistant or the generation process.
- **Exemptions:** docs-only, CI/config-only, and pure refactors with no behaviour change are handled by `tdd` too (it skips Red, and for a refactor it runs the touched files' tests green before and after). Name the exemption in the plan and in the final report.
- **Gate:** do not continue until `tdd`'s report shows genuine red evidence (every new test failed for the right reason), the green scoped run, and a green full `make test` and `make build`. If it cannot be made green, report why and stop.
- `tdd` leaves its changes uncommitted, which is what the steps below expect. Keep its report for the final summary.

## 5. Document it

- **Use the `doc-author` agent** — alone — to document the code the change touches; instruct it to implement directly (skip its plan-approval pause). **This repo expects all code to be documented** — every declaration, exported and unexported — so a change that adds a function adds its doc comment in the same breath.
- If the change touched `contracts/openapi.yaml`, make sure every new operation, schema, property and response carries a description: that prose is the API reference every generated client inherits.
- Update any `README.md`, `docs/architecture.md`, or ADR under `docs/decisions/` the change affects. A new directory gets its `README.md` in the same change.
- Documentation-type issues (label `documentation`) are themselves the deliverable — make sure the doc output is correct.

## 6. Review the change

- **Batch A — the read-only reviewers run together, in one message**, each as its own Agent call, because none of them writes. Pick by what actually changed:
  - **`go-best-practices`** — if any `.go` file changed. Audits error wrapping, resource lifetime, context plumbing, concurrency, HTTP/streaming correctness, path handling, SQL, and the no-cgo/arm64 constraint.
  - **`typescript-best-practices`** — if any `.ts`/`.tsx` file changed. Audits typing rigor, null/undefined handling, async correctness, hook rules, module boundaries and media-playback handling.
  - **`security-review`** — always. Audits for attacker-exploitable vulnerabilities: path traversal out of a library root, HMAC stream-token forgery or leakage, device-token auth bypass, command injection into `ffprobe`/`ffmpeg`, SQL injection, range-header and resource-exhaustion abuse, XSS in the PWA, and secrets in deployment config. Returns an exploitability-ranked findings report.
- Give each reviewer the same fixed brief and nothing else: the changed files (absolute paths), the diff base (`git diff origin/main`), the issue body quoted verbatim, and the instruction to start from the diff and read callers, types and tests anywhere in the repo where a finding depends on them. Leave out any summary of the implementation, your reasoning, what was tried, and any claim that something is safe or correct — the review must not inherit the author's view.
- **Only after Batch A has returned, run `maintenance-reviewer` on its own.** It **writes** comments into the source files, so it never runs in parallel with another agent: it surfaces maintenance gaps in internals (unclear code, magic numbers, hidden couplings, buried invariants) in whichever language changed, writes the inline comments itself, and hands back renames/extractions as suggestions for you to apply. Instruct it to implement directly (skip its plan-approval pause). Run it once; do not call it a second time.
- Then apply the confirmed findings of the Batch A reports yourself.
- **Treat unresolved high-severity `security-review` findings as a hard blocker.** Fix them before continuing; if one cannot be resolved within this flow, stop and report it rather than proceeding to commit.
- If you change code here, re-run the affected tests/build before continuing.
- **Every agent in this flow runs at most once per issue.** Do not re-run one on the same change.

## 7. Prepare a commit

- **Use the `commit-planner` agent** to inspect the final working tree and propose the commit split and message(s). Run it **last**, after every file-writing step above has settled — it only plans, it does not `git add` or `git commit`. Hand it the issue number; its Follow-ups section (sub-issue of #<number> / standalone) feeds step 11.
- Stage only the files relevant to this issue, by literal path. Never stage build output or a compiled binary (`web/dist/`, a built `mediaserver`) — one was committed by accident once already. A spec change and its `make generate` output go in the same commit.
- Write a conventional-commit message scoped to the change, e.g. `fix(streaming): ...` / `docs(contract): ...`, with a prose body, and reference the issue with `Closes #<number>` — or `Part of #<number>` when an open or proposed sub-issue still covers remaining scope.
- **GitHub's closing keywords ignore negation.** `close`, `closes`, `closed`, `fix`, `fixes`, `fixed`, `resolve`, `resolves` and `resolved` followed by `#<n>` close that issue on merge whatever precedes them — "this does not close: #222" closed #222 once. In a commit message or PR body, mention an issue that must stay open with no closing verb next to its number: `Follow-ups filed: #<n>, #<m>` or `Related: #<n>`.
- **Match the message convention in `git log`, including the trailer.** There is no conventions section in `README.md`, so the existing history is the specification — don't invent a policy in either direction. Keep AI narration out of the subject and body regardless.
- Commit with the message from a quoted heredoc:

  ```bash
  git commit -F - <<'EOF'
  <type>(<scope>): <subject>

  <prose body>

  Closes #<number>
  EOF
  ```

## 8. Push the branch (ask first)

- Ask the user for permission before pushing. Only push if they agree.
- If they decline, skip this step and the PR step, and note it in the final report.
- When approved, push the working branch and set upstream:
  ```bash
  git push -u origin <branch>
  ```

## 9. Open a pull request (ask first)

- Only relevant if the branch was pushed. Ask the user for permission before creating the PR; skip if they decline.
- When approved, open a PR targeting `main`. The title and body come from the commit (`--fill` for a single commit, `--fill-first` for several), so no quoted string is needed; refine the body afterwards through a quoted heredoc if the commit body is not the summary a reviewer wants:

  ```bash
  .claude/bin/gh pr create --base main --head <branch> --fill
  .claude/bin/gh pr edit <pr-number> --body-file - <<'EOF'
  <summary of the change>

  Closes #<number>
  EOF
  ```

- Keep AI narration out of the PR body — describe the change, not how it was produced.
- Report the PR URL in the final summary.

## 10. Close the issue

- After the commit is made and tests pass, comment and close it:
  ```bash
  .claude/bin/gh issue comment <number> --body-file - <<'EOF'
  Resolved in commit <sha> on branch <branch>. <one-line summary>.
  EOF
  .claude/bin/gh issue close <number>
  ```
  (The `Closes #<number>` in the commit will also auto-close it once merged; closing now reflects that the work is done.)

## 11. File follow-ups as new issues

- **Fix it now if it's small — don't file it.** A stale line in `README.md` or `docs/architecture.md`, a comment that no longer matches the code, a trivial rename, a missing doc comment on something this change touches, or any other low-risk, low-effort tidy-up belongs in _this_ change, not in a new issue. Fix it directly, fold it into the commit, and note it in the final summary. Reserve the `followup-tracker` agent below for follow-ups that are genuinely separate: a different subsystem or file this issue didn't touch, a meaningfully larger effort, or something you deliberately decided is out of scope for this issue.
- **Use the `followup-tracker` agent** — alone — to record each genuinely-new follow-up as a GitHub issue (it owns the `gh` issue creation). **Pass the worked issue number** explicitly, so follow-ups that are remaining or derived scope of it are filed as its **sub-issues**; unrelated ones stay standalone. Reuse the commit-planner's Follow-ups tagging when it produced one. Still apply the dedupe rules below before handing it anything.
- Any _remaining_ follow-up, deferred work, or new problem you discover — the kind that didn't qualify for the fix-it-now rule above — still needs to be tracked, not silently dropped. **But first deduplicate against the issues that already exist** so you never file the same thing twice.
- **Compare before creating.** Pull the current open issues and check each candidate follow-up against them:
  ```bash
  .claude/bin/gh issue list --state open --json number,title,labels,body --limit 200
  ```
  A candidate is a **duplicate** if an existing open issue already covers the same underlying problem — match on intent, not exact wording (same file/area + same defect or task counts as already-identified, even if titled differently). When unsure, treat it as a duplicate and reference the existing issue rather than opening a new one.
- Only open issues for follow-ups that are **genuinely new** (no existing open issue covers them). A title with spaces cannot be quoted under the shell rules, so the tracker creates each issue from a JSON payload (`title`, `body` starting with `Follow-up from #<number>.`, `labels`, `milestone` number) written with the Write tool into its temp subdir, and attaches the sub-issue afterwards through the REST `sub_issues` endpoint (its payload carries the new issue's `id`, not its number — read it from the create response):
  ```bash
  .claude/bin/gh api -X POST repos/juthoff/Media-Player/issues --input <payload-file>
  .claude/bin/gh api -X POST repos/juthoff/Media-Player/issues/<number>/sub_issues --input <sub-issue-payload-file>
  ```
  The same rule holds for every `gh` text argument with no file flag of its own: anything with spaces goes through `.claude/bin/gh api -X POST|PATCH … --input <json file>`; `--body-file - <<'EOF'` and `--add-assignee @me` need no quotes and stay as written.
- Pick an appropriate `area:*` label (`area:server`, `area:frontend`, `area:contract`, `area:infra`) and a conservative `priority:*` label. The milestone is not optional and its title has to be exact — fetch the current set and match the follow-up against the descriptions rather than guessing from memory:
  ```bash
  .claude/bin/gh api repos/juthoff/Media-Player/milestones | jq -r -f .claude/jq/milestones.jq
  ```
  The titles carry a spaced hyphen (`M3 - Serving`), so a remembered `M3` simply fails. The repo is written literally: `:owner/:repo` placeholders are denied.
- In your final summary, list the new follow-up issues you created (and which are sub-issues of #<number>) **and** the candidates you skipped as already-identified (with the existing issue number each matched).

### Same rule for commit/PR messages

- When the commit message or PR body references follow-ups or known-remaining work, only mention follow-ups that are **new** (not already tracked by an open issue). For anything already covered by an existing open issue, reference that issue number (e.g. `See #<n>`) instead of describing it as a fresh follow-up — do not re-list already-identified work as if it were newly discovered.

## Final report

Summarize: issue worked, what changed, the red evidence (which tests failed before the fix, and why) and the green test results (or the TDD exemption that applied) — both taken from the `tdd` report, commit SHA + branch, whether the branch was pushed and a PR opened (with its URL), and any follow-up issues created (with their numbers and parents).
