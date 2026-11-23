---
name: ship-issue
description: Resume my own in-progress issue first (else pick the highest-ranked unassigned one, earliest milestone first), assign it to me, solve it via /tdd (red → green → refactor), document it, commit, open a pull request, and merge it
---

Work the single highest-ranked **actionable, open** GitHub issue end to end — **resuming your own already-assigned in-progress work first, then picking up unassigned work** — through to a **merged pull request**. Do this autonomously; only stop to ask if a step is genuinely ambiguous or destructive.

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

## 1. Pick the issue

- **Rank on milestone, not on priority alone.** The `priority:*` labels are defined relative to their own milestone — `priority:medium` reads "Needed for **its** milestone", `priority:low` reads "can wait for **its milestone** to come round" — so a label from a milestone that has not come round is not comparable to the same label from the milestone in flight. Milestone order is the roadmap order in [`README.md`](../../../README.md#roadmap), read off the `M<n>` prefix of the milestone title (`M1 - Foundation` → 1). It is a build-up chain, **not a gate**: open issues in a lower milestone do not block a higher one, and a lower milestone routinely keeps follow-up polish long after its backbone has shipped.
- **The ranking — take the first key that discriminates:**
  1. **`priority:high` first, from any milestone.** The label means "Blocks the current milestone or other issues; do this next", so it outranks the roadmap order by its own definition.
  2. **Lower milestone number first** (`M1` before `M2`). An issue with **no** milestone sorts **last**, behind every milestoned issue.
  3. **Higher priority within a milestone**: `priority:medium` > `priority:low` > `priority:very-low` > no priority label.
  4. **Oldest first** (lowest issue number) within a milestone and priority tier.
- **A `blocked` label means the issue is parked pending a human decision — skip it in every phase below** (you apply this label yourself when an issue can't proceed; see [Parking a blocked issue](#parking-a-blocked-issue)).
- If `$ARGUMENTS` contains an issue number, work that issue instead of auto-picking (regardless of assignee or `blocked`).
- Rank **client-side**: `.claude/bin/gh issue list` sorts by date and can express none of these keys, so the first row it returns is never the answer. The programs in `.claude/jq/` are the selection and the ranking, mechanised; the first row `rank-issues.jq` prints is the issue to work.
- **Selection order — resume your own work before taking new work:**
  1. **Assigned to you, actionable — resume in-progress work first.** Top-ranked open issue assigned to `@me` that is **not** `blocked`:
     ```bash
     .claude/bin/gh issue list --state open --assignee @me --json number,title,labels,milestone,assignees --limit 100 | jq -f .claude/jq/actionable.jq | jq -r -f .claude/jq/rank-issues.jq
     ```
     If one exists, work it — it is **already assigned to you, so skip step 2**.
  2. **Otherwise, unassigned, actionable — pick up new work.** Top-ranked open issue with no assignee that is **not** `blocked`:
     ```bash
     .claude/bin/gh issue list --state open --json number,title,labels,milestone,assignees --limit 100 | jq -f .claude/jq/unassigned.jq | jq -r -f .claude/jq/rank-issues.jq
     ```
     Assign it (step 2) and work it.
- If neither phase yields an actionable issue, report that — including how many open issues are parked as `blocked` — and stop.
- Announce which issue you chose, why (**its milestone and its priority**), and **whether you are resuming assigned work or picking up new work**, before proceeding.

### Parking a blocked issue

If — while picking or while solving — you determine an issue **cannot proceed without a human decision** (a genuine product / UX / design / domain call, or missing information), do **not** guess it onto `main`. Instead park it so it isn't re-picked every run:

- Add the `blocked` label (create it once if it doesn't exist: `.claude/bin/gh label create blocked --color BFD4F2`; a description with spaces cannot be quoted here, so set it through `.claude/bin/gh api -X PATCH repos/juthoff/Media-Player/labels/blocked --input <json file>` or leave it) and a comment stating exactly what decision or input is needed to unblock it:
  ```bash
  .claude/bin/gh issue edit <number> --add-label blocked
  .claude/bin/gh issue comment <number> --body-file - <<'EOF'
  Parked: <the exact decision or input needed to unblock this>.
  EOF
  ```
- Assign it to yourself so it is clearly owned/parked (`.claude/bin/gh issue edit <number> --add-assignee @me`), then move on.
- The selection order above skips `blocked` issues, so it stays parked until a human removes the label — at which point phase 1 will **resume** it automatically (it is still assigned to you).

## 2. Assign it to me (only when picking up new, unassigned work)

Skip this step if you selected an issue in phase 1 that is already assigned to you.

```bash
.claude/bin/gh issue edit <number> --add-assignee @me
```

## 3. Understand & plan

- Read the issue body fully: `.claude/bin/gh issue view <number> --comments`.
- **Create a working branch off `main` automatically — no confirmation needed.** Always branch from the latest `main`, never from the currently checked-out branch:
  - Derive a branch name of the form `<type>/issue-<number>-<short-slug>`, where `<type>` is one of `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `chore` (match the issue's nature), and `<short-slug>` is 2–5 kebab-case words describing the change (not the implementation). Example: `fix/issue-42-range-header-parsing`. This matches the branches this repo already uses; cross-check `git branch -a` if unsure.
  - Branch off the up-to-date `main` so the work is generated against current code:
    ```bash
    git fetch origin main
    git checkout -b <type>/issue-<number>-<slug> origin/main
    ```
  - Announce the branch name you chose, but do not pause for approval. (If the working tree has uncommitted tracked changes that would be disturbed by the checkout, stop and report instead of discarding them.)
- **Investigate with the `Explore` agent** to locate the files and code paths the issue touches — fan out the search and keep the conclusion, not the file dumps.
- **Design the approach with the `Plan` agent** before writing code: have it produce a step-by-step implementation plan and flag the critical files and trade-offs — anything touching a recorded decision in `README.md` / `docs/decisions/`, and anything that would widen the issue beyond its stated scope. The plan must open with the **test-first scenarios**: the failing tests to write before any production code, each with its test file and the behaviour it pins down (for a bug, the first one reproduces it; for an exempt change, the named exemption).

## 4. Test-driven implementation — hand off to `/tdd`

- **No production code before a failing test.** Do not run the red → green → refactor cycle inline: invoke the **`tdd` skill** (Skill tool), which owns it. Pass as its args the **test-first scenarios** from the plan (each with its test file and the behaviour it pins down), the target source files, the issue number, and the word **`go`**. This skill runs the cycle as a pre-approved pipeline, so `go` stops `tdd` from pausing to confirm the scenarios.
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
- **Treat unresolved high-severity `security-review` findings as a hard blocker.** Fix them before continuing; if one cannot be resolved within this flow, stop and report it rather than proceeding to commit/merge.
- If you change code here, re-run the affected tests/build before continuing.
- **Every agent in this flow runs at most once per issue.** Do not re-run one on the same change.

## 7. Prepare a commit

- **Use the `commit-planner` agent** to inspect the final working tree and propose the commit split and message(s). Run it **last**, after every file-writing step above has settled — it only plans, it does not `git add` or `git commit`. Hand it the issue number; its Follow-ups section (sub-issue of #<number> / standalone) feeds step 11.
- Stage only the files relevant to this issue, by literal path. Never stage build output or a compiled binary (`web/dist/`, a built `mediaserver`) — one was committed by accident once already. A spec change and its `make generate` output go in the same commit.
- Write a conventional-commit message scoped to the change, e.g. `fix(streaming): ...` / `docs(contract): ...`, with a prose body, and reference the issue with `Closes #<number>` — or `Part of #<number>` when an open or proposed sub-issue still covers remaining scope.
- **GitHub's closing keywords ignore negation.** `close`, `closes`, `closed`, `fix`, `fixes`, `fixed`, `resolve`, `resolves` and `resolved` followed by `#<n>` close that issue on merge whatever precedes them — "this does not close: #222" closed #222 once. In a commit message, PR body or merge description, mention an issue that must stay open with no closing verb next to its number: `Follow-ups filed: #<n>, #<m>` or `Related: #<n>`.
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

- Ask the user for permission before pushing. Only push if they agree. **Never proceed on silence.**
- If they decline, skip this step and every step below, and note it in the final report.
- When approved, push the working branch and set upstream:
  ```bash
  git push -u origin <branch>
  ```

## 9. Open a pull request (ask first)

- Only relevant if the branch was pushed. Ask the user for permission before creating the PR; skip the rest if they decline.
- When approved, open a PR targeting `main`. The title and body come from the commit (`--fill` for a single commit, `--fill-first` for several), so no quoted string is needed; refine the body afterwards through a quoted heredoc if the commit body is not the summary a reviewer wants:

  ```bash
  .claude/bin/gh pr create --base main --head <branch> --fill
  .claude/bin/gh pr edit <pr-number> --body-file - <<'EOF'
  <summary of the change>

  Closes #<number>
  EOF
  ```

- Keep AI narration out of the PR body — describe the change, not how it was produced.
- Report the PR URL.

## 10. Merge the pull request (ask first)

- Only relevant if the PR was opened. **Ask the user for permission before merging, every time, also inside `/loop`** — merging to `main` is the irreversible step and there is no standing approval for it. Skip if they decline and note it in the final report. The `guard-pr-merge.sh` hook enforces this: it denies `gh pr merge` while checks are red or pending, denies `--auto`/`--admin`, and otherwise always asks — so a merge can never become silent.
- Before merging, confirm the PR is mergeable: CI/checks are green and there are no conflicts.
  ```bash
  .claude/bin/gh pr checks <pr-number>
  .claude/bin/gh pr view <pr-number> --json mergeable,mergeStateStatus
  ```
  If checks are failing or the PR is not mergeable, do **not** force it — report the blocker and stop.
- When approved and mergeable, merge it with a **well-formed merge description that explains _why_ the change is being merged**, then delete the remote branch. The description goes through a quoted heredoc (no `--subject`: a quoted title is refused, so the default merge subject stands):

  ```bash
  .claude/bin/gh pr merge <pr-number> --merge --delete-branch --body-file - <<'EOF'
  <well-formed rationale for the merge>

  Closes #<number>
  EOF
  ```

- The **merge description must justify the merge**, not just restate the diff. Cover, in prose:
  - **Why** this change is being merged — the problem it resolves and the value it delivers (reference the issue: `Closes #<number>`).
  - **What** changed, at a level a reviewer scanning history would want: the key behavior/areas touched.
  - **Confidence**: that tests pass and the change was reviewed, so it is safe to land on `main`.
- Keep the merge description **human-authored in tone**: describe the change as it lands on `main`, not the process that produced it. No narration of the session.
- **Merges through `gh api` are denied by the hook** (REST `pulls/N/merge`, `merge-async`, GraphQL `mergePullRequest`), because they go around `gh pr merge`. A PR stacked on another branch therefore cannot be merged from here: rebase it onto `main` first (so it is a plain PR), or hand the merge to the user and say so.
- After merging, confirm `main` advanced and the issue auto-closed via the `Closes #<number>` reference. If for any reason it did not close, close it manually:
  ```bash
  .claude/bin/gh issue comment <number> --body-file - <<'EOF'
  Merged to main in <merge-sha>. <one-line summary>.
  EOF
  .claude/bin/gh issue close <number>
  ```
- Then check that the merge closed **only** that issue. For every other issue number the commit messages, PR body or merge description mention, run `.claude/bin/gh issue view <m> --json state,stateReason`; one that was open before and is now `CLOSED` was closed by accident (see the negation note in step 7). Reopen it with `.claude/bin/gh issue reopen <m>`, then `.claude/bin/gh issue comment <m> --body-file - <<'EOF'` naming the merge and the phrase that closed it, and report it.
- Report the merge commit SHA.

## 11. File follow-ups as new issues

- **Fix it now if it's small — don't file it.** A stale line in `README.md` or `docs/architecture.md`, a comment that no longer matches the code, a trivial rename, a missing doc comment on something this change touches, or any other low-risk, low-effort tidy-up belongs in _this_ change, not in a new issue. Fix it directly, fold it into the commit, and note it in the final summary. Reserve the `followup-tracker` agent below for follow-ups that are genuinely separate: a different subsystem or file this issue didn't touch, a meaningfully larger effort, or something you deliberately decided is out of scope for this issue.
- **Use the `followup-tracker` agent** — alone — to record each genuinely-new follow-up as a GitHub issue (it owns the `gh` issue creation). The `.claude/bin/gh issue create` / `edit` / `comment` / `close` commands are pre-authorized in `.claude/settings.json`, so the tracker runs without a permission prompt. **Pass the worked issue number** explicitly (the branch may already be `main` by now), so follow-ups that are remaining or derived scope of it are filed as its **sub-issues**; unrelated ones stay standalone. Reuse the commit-planner's Follow-ups tagging when it produced one. Still apply the dedupe rules below before handing it anything.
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

### Same rule for commit / PR / merge messages

- When the commit message, PR body, or merge description references follow-ups or known-remaining work, only mention follow-ups that are **new** (not already tracked by an open issue). For anything already covered by an existing open issue, reference that issue number (e.g. `See #<n>`) instead of describing it as a fresh follow-up — do not re-list already-identified work as if it were newly discovered.

## Final report

Summarize: issue worked (and whether it was resumed or newly assigned), what changed, the red evidence (which tests failed before the fix, and why) and the green test results (or the TDD exemption that applied) — both taken from the `tdd` report, commit SHA + branch, the PR URL, the merge commit SHA, that the issue auto-closed on merge, and any follow-up issues created (with their numbers and parents).
