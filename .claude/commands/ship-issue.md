---
description: Resume my own in-progress issue first (else pick the highest-ranked unassigned one, earliest milestone first), assign it to me, solve + test + document it, commit, open a pull request, and merge it
---

Work the single highest-ranked **actionable, open** GitHub issue end to end — **resuming your own already-assigned in-progress work first, then picking up unassigned work** — through to a **merged pull request**. Do this autonomously; only stop to ask if a step is genuinely ambiguous or destructive.

> **GitHub CLI:** invoke it as `.claude/bin/gh`, never bare `gh`. The shim pins the account to the
> one that owns `origin`; on a single-account machine it behaves identically. Bare `gh` uses the
> globally active account, which may have no access to this private repo — GitHub then answers 404
> rather than 403 while `gh` still exits 0, so an issue query comes back **silently empty**. If a
> query returns no issues, stop and report it rather than concluding there is no work to do.
> `gh auth …` is the one exception and stays unpinned.

## 0. Plan first — and get the plan approved

**Call the `EnterPlanMode` tool as your very first action** — before any `.claude/bin/gh`, `git`, or file command. Everything up to and including the design is read-only and happens inside plan mode. While plan mode is active, do not assign, label, comment, branch, edit a file, or run any other writing command. This command ends at a **merged pull request**, so this gate is the one place the direction of the whole run is still cheap to change.

Inside plan mode, in this order:
1. **Pick the issue** (step 1) — listing and viewing issues is read-only.
2. **Read it fully:** `.claude/bin/gh issue view <number> --comments`.
3. **Investigate with the `Explore` agent** — locate the files and code paths the issue touches; fan out the search and keep the conclusion, not the file dumps.
4. **Design with the `Plan` agent** — a step-by-step approach, the critical files, and the trade-offs.
5. **Write the plan into the plan file** using exactly the sections below.

Then call `ExitPlanMode` to present it.

**The plan must be actively confirmed.** Never proceed on silence, on an ambiguous reply, or on your own judgement that the change is obviously fine. If `ExitPlanMode` returns anything other than an approval, treat it as a rejection: revise the plan file and call `ExitPlanMode` again. Only after an explicit approval do the writing steps below run — assign the issue, create the branch, implement, test, document, commit. The approval covers the branch name too, so **do not ask about the branch a second time**. It does **not** cover the push, the PR or the merge: those keep their own "(ask first)" prompts in steps 10–12.

**If the issue turns out to be blocked**, parking it is itself a write (see [Parking a blocked issue](#parking-a-blocked-issue)) and cannot happen inside plan mode. Make the parking the plan's outcome instead: state that the issue needs a human decision, name the exact question that would unblock it, and apply the label and self-assignment only after approval.

If `EnterPlanMode` is not available in this session, do not skip the gate: post the same plan as a message and wait for an explicit go-ahead before writing anything.

### Plan file structure

Use these sections, in this order:

```markdown
## Context
Why this issue is being worked — the problem it solves and the intended outcome.

## Chosen issue
#<n> <title> — its milestone and priority label, why it won the selection, and whether this is resuming already-assigned work or picking up new work.

## Branch
`<type>/issue-<n>-<short-slug>`, and why that type.

## Approach
Numbered implementation steps.

## Critical files
Each file to create or modify and what changes in it. Name the existing functions, helpers and patterns to reuse rather than proposing new ones.

## Risks & decisions
Trade-offs, anything touching a recorded decision in `README.md`, and anything that would widen the issue beyond its stated scope.

## Verification
The exact commands that prove the change works end to end — `go test ./server/...` / `npm -w web run test` (or `make test` for everything), plus `make build`.
```

## 1. Pick the issue
- **Rank on milestone, not on priority alone.** The `priority:*` labels are defined relative to their own milestone — `priority:medium` reads "Needed for **its** milestone", `priority:low` reads "can wait for **its milestone** to come round" — so a label from a milestone that has not come round is not comparable to the same label from the milestone in flight. Milestone order is the roadmap order in [`README.md`](../../README.md#roadmap), read off the `M<n>` prefix of the milestone title (`M1 - Foundation` → 1). It is a build-up chain, **not a gate**: open issues in a lower milestone do not block a higher one, and a lower milestone routinely keeps follow-up polish long after its backbone has shipped.
- **The ranking — take the first key that discriminates:**
  1. **`priority:high` first, from any milestone.** The label means "Blocks the current milestone or other issues; do this next", so it outranks the roadmap order by its own definition.
  2. **Lower milestone number first** (`M1` before `M2`). An issue with **no** milestone sorts **last**, behind every milestoned issue.
  3. **Higher priority within a milestone**: `priority:medium` > `priority:low` > `priority:very-low` > no priority label.
  4. **Oldest first** (lowest issue number) within a milestone and priority tier.
- Every candidate query must fetch the field — `--json number,title,labels,milestone`. Rank **client-side**: `.claude/bin/gh issue list` sorts by date and can express neither key, so the first row it returns is never the answer. Rank mechanically with the helper below rather than by eye.
- **A `blocked` label means the issue is parked pending a human decision — skip it in every phase below** (you apply this label yourself when an issue can't proceed; see [Parking a blocked issue](#parking-a-blocked-issue)).
- If `$ARGUMENTS` contains an issue number, work that issue instead of auto-picking (regardless of assignee or `blocked`).
- **Selection order — resume your own work before taking new work:**
  1. **Assigned to you, actionable — resume in-progress work first.** Top-ranked open issue assigned to `@me` that is **not** `blocked`:
     ```bash
     .claude/bin/gh issue list --state open --assignee @me --search "-label:blocked sort:created-asc" --json number,title,labels,milestone --limit 100
     ```
     If one exists, work it — it is **already assigned to you, so skip step 2**.
  2. **Otherwise, unassigned, actionable — pick up new work.** Top-ranked open issue with no assignee that is **not** `blocked`:
     ```bash
     .claude/bin/gh issue list --state open --search "no:assignee -label:blocked sort:created-asc" --json number,title,labels,milestone --limit 100
     ```
     Assign it (step 2) and work it.
- **Ranking helper — pipe a phase's JSON through it and take the first row.** It is the ranking above, mechanised, so the order is never eyeballed:
  ```bash
  jq -r '
    def names: [.labels[] | if type == "string" then . else .name end];
    def prio: names as $l
      | if   $l|index("priority:high")     then 0
        elif $l|index("priority:medium")   then 1
        elif $l|index("priority:low")      then 2
        elif $l|index("priority:very-low") then 3
        else 4 end;
    def ms: if .milestone == null then 999
            else (.milestone.title | capture("^M(?<n>[0-9]+)").n | tonumber)? // .milestone.number
            end;
    map({number, title, p: prio, m: ms})
    | sort_by(if .p == 0 then [0, .m, .number] else [1, .m, .p, .number] end)
    | .[] | "M\(.m)  p\(.p)  #\(.number)  \(.title)"'
  ```
- If neither phase yields an actionable issue, report that — including how many open issues are parked as `blocked` — and stop.
- Announce which issue you chose, why (**its milestone and its priority**), and **whether you are resuming assigned work or picking up new work**, before proceeding.

### Parking a blocked issue
If — while picking or while solving — you determine an issue **cannot proceed without a human decision** (a genuine product / UX / design / domain call, or missing information), do **not** guess it onto `main`. Instead park it so it isn't re-picked every run. Both actions below are writes: if you reach this conclusion **during the step-0 investigation, plan mode is still active** — put the parking in the plan and apply it only once the plan is approved.
- Add the `blocked` label (create it once if it doesn't exist: `.claude/bin/gh label create blocked --description "Parked pending a human decision" --color BFD4F2`) and a comment stating exactly what decision or input is needed to unblock it.
- Assign it to yourself so it is clearly owned/parked (`.claude/bin/gh issue edit <number> --add-assignee @me`), then move on.
- The selection order above skips `blocked` issues, so it stays parked until a human removes the label — at which point phase 1 will **resume** it automatically (it is still assigned to you).

## 2. Assign it to me (only when picking up new, unassigned work)
Skip this step if you selected an issue in phase 1 that is already assigned to you. Assigning is a **write**, so it cannot run while plan mode is active — do it only after the plan is approved, as the first step of the implementation.
```bash
.claude/bin/gh issue edit <number> --add-assignee @me
```

## 3. Solve it
- You have already read the issue, investigated it with `Explore` and designed the approach with `Plan` in step 0 — work from the approved plan rather than repeating that investigation.
- **Create the working branch off `main`.** The name was approved as part of the plan, so create it without asking again — and never before the plan is approved. Always branch from the latest `main`, never from the currently checked-out branch:
  - The name has the form `<type>/issue-<number>-<short-slug>`, where `<type>` is one of `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `chore` (match the issue's nature), and `<short-slug>` is 2–5 kebab-case words describing the change (not the implementation). Example: `fix/issue-42-range-header-parsing`. This matches the branch this repo is already using; cross-check `git branch -a` if unsure.
  - Branch off the up-to-date `main` so the work is generated against current code:
    ```bash
    git fetch origin main
    git checkout -b <type>/issue-<number>-<slug> origin/main
    ```
  - If the approval amended the branch name, use the amended one. (If the working tree has uncommitted tracked changes that would be disturbed by the checkout, stop and report instead of discarding them.)
- Implement the change following this repo's conventions. `README.md` is the canonical description of the architecture, the configuration model, the episode-numbering spec and the recorded decisions — its rationale table summarises the ones taken during planning, and `docs/decisions/` holds every record in full. Read it, and read `CLAUDE.md` at the repository root, which is the project-instruction file the harness loads every session and which points at the rest.
  - **Go server** — `gofmt`-clean and `go vet ./server/...` clean. **No cgo**: the add-on binary must cross-compile with `GOOS=linux GOARCH=arm64`, which is why SQLite goes through `modernc.org/sqlite`.
  - **Contract-first** — any API change starts in `contracts/openapi.yaml`, then `make generate`. Never hand-edit `server/internal/api/gen/**` or `packages/api-client/**`, and commit regenerated output together with the spec change that produced it.
  - **Web** — npm workspaces; use `npm`, never `pnpm` or `yarn`. The PWA reaches the server only through the generated client in `packages/api-client/`.
  - **Don't undo a recorded decision** — no transcoding and direct play only; LAN-only plain HTTP and therefore no Service Worker; the NAS mount is read-only, so caches (thumbnails) live on the Pi's SSD.
- **Do not leave any hint in the code that it was AI-generated.** No comments, tags, banners, or attribution like `// AI-generated`, `// Generated by Claude`, `@generated`, or similar. Comments must read like a human author's — explain the *why*, match the surrounding code's comment density and style, and add nothing that references the assistant or the generation process.

## Agent order
Once the plan is approved and the change is implemented, agents run in this fixed order and no other:

1. `test-author` — alone (step 4)
2. `doc-author` — alone (step 5)
3. `maintenance-reviewer` — alone (step 6)
4. the read-only reviewers step 7 picks — together, in one message (step 7)
5. `followup-tracker` — alone (step 8)
6. `commit-planner` — alone, then `git commit` (step 9)

An agent that can write — `test-author`, `doc-author`, `maintenance-reviewer`, `followup-tracker` — is always the only Agent call in its message, and the next agent starts only after it has returned and its changes are in. Every writer runs before the reviewers, so the read-only reviewers form one batch that shares a message and sees the finished change. Never leave an agent running in the background while another one starts. The commit comes last: nothing writes to the tree after it.

## 4. Test the solution
- Run the tests for what you touched: `go test ./server/...` (add `-race` when the change is concurrent), `npm -w web run test`, or `make test` for everything. Build what you changed: `make build`, or `go build ./server/...`.
- **Use the `test-author` agent** to plan and add/extend the tests covering the change — it covers Go, TypeScript and Swift and routes by file type. Inside this autonomous flow, instruct it to implement the tests directly (skip its plan-approval pause). Run it alone and wait for it to return before step 5.
- Do not proceed to commit until tests pass. If they cannot pass, report why and stop.

## 5. Document it
- **After `test-author` has returned, use the `doc-author` agent** — alone — to document the code the change touches; instruct it to implement directly (skip its plan-approval pause). **This repo expects all code to be documented** — every declaration, exported and unexported — so a change that adds a function adds its doc comment in the same breath.
- If the change touched `contracts/openapi.yaml`, make sure every new operation, schema, property and response carries a description: that prose is the API reference all three generated clients inherit.
- Update any `README.md`, `docs/architecture.md`, or ADR under `docs/decisions/` the change affects.
- Documentation-type issues (label `documentation`) are themselves the deliverable — make sure the doc output is correct.

## 6. Comment the internals
- After `doc-author` has returned, run **`maintenance-reviewer`** **once**, alone, over the changed files, instructed to implement directly (skip its plan-approval pause). It surfaces maintenance gaps in internals (unclear code, magic numbers, hidden couplings, buried invariants) in whichever language changed, writes the inline comments itself, and hands back renames/extractions as suggestions for you to apply. Do not call it a second time.

## 7. Review the change
- **Every agent in this flow runs at most once per issue.** The `Stop` hook recognises agents already dispatched in this session and will not ask for them again, so do not re-run one on the same change.
- Only after `maintenance-reviewer` has returned, run the **read-only** reviewers together over the changed files — issue them in a single message. They are the only agents in this flow that may share a message, because none of them writes. Pick by what actually changed:
  - **`go-best-practices`** — if any `.go` file changed. Audits error wrapping, resource lifetime, context plumbing, concurrency, HTTP/streaming correctness, path handling, SQL, and the no-cgo/arm64 constraint.
  - **`typescript-best-practices`** — if any `.ts`/`.tsx` file changed. Audits typing rigor, null/undefined handling, async correctness, hook rules, module boundaries and media-playback handling.
  - **`security-review`** — always. Audits for attacker-exploitable vulnerabilities: path traversal out of a library root, HMAC stream-token forgery or leakage, device-token auth bypass, command injection into `ffprobe`/`ffmpeg`, SQL injection, range-header and resource-exhaustion abuse, XSS in the PWA, and secrets in deployment config. Returns an exploitability-ranked findings report.
- After they return, apply the confirmed findings.
- **Treat unresolved high-severity `security-review` findings as a hard blocker.** Fix them before continuing; if one cannot be resolved within this flow, stop and report it rather than proceeding to commit/merge.
- If you change code here, re-run the affected tests/build before continuing.

## 8. File follow-ups as new issues
- **Fix it now if it's small — don't file it.** A stale line in `README.md` or `docs/architecture.md`, a comment that no longer matches the code, a trivial rename, a missing doc comment on something this change touches, or any other low-risk, low-effort tidy-up belongs in *this* change, not in a new issue. Fix it directly, fold it into this commit, and note it in the final summary. Reserve the `followup-tracker` agent below for follow-ups that are genuinely separate: a different subsystem or file this issue didn't touch, a meaningfully larger effort, or something you deliberately decided is out of scope for this issue.
- **Use the `followup-tracker` agent** — alone, after the reviewers' findings are applied — to record each genuinely-new follow-up as a GitHub issue (it owns the `gh` issue creation). Still apply the dedupe rules below before handing it anything. The `.claude/bin/gh issue create` / `edit` / `comment` / `close` commands are pre-authorized in `.claude/settings.json`, so the tracker runs without a permission prompt — no extra input is needed for it to file follow-ups.
- Any *remaining* follow-up, deferred work, or new problem you discover — the kind that didn't qualify for the fix-it-now rule above — still needs to be tracked, not silently dropped. **But first deduplicate against the issues that already exist** so you never file the same thing twice.
- **Compare before creating.** Pull the current open issues and check each candidate follow-up against them:
  ```bash
  .claude/bin/gh issue list --state open --json number,title,labels,body --limit 200
  ```
  A candidate is a **duplicate** if an existing open issue already covers the same underlying problem — match on intent, not exact wording (same file/area + same defect or task counts as already-identified, even if titled differently). When unsure, treat it as a duplicate and reference the existing issue rather than opening a new one.
- Only open issues for follow-ups that are **genuinely new** (no existing open issue covers them):
  ```bash
  .claude/bin/gh issue create --title "<concise title>" --body "<context, why deferred, link back to #<number>>" --label "<area:*>" --label "<priority:*>" --milestone "<exact title>"
  ```
- Pick an appropriate `area:*` label and a conservative `priority:*` label. Mention the parent issue number in the body. The `--milestone` is not optional and its title has to be exact — fetch the current set with `.claude/bin/gh api repos/:owner/:repo/milestones --jq '.[] | "\(.title)\t\(.description // "")"'` and match the follow-up against the descriptions rather than guessing from memory. The titles carry a spaced hyphen (`M3 - Serving`), so a remembered `M3` simply fails.
- In your final summary, list the new follow-up issues you created **and** the candidates you skipped as already-identified (with the existing issue number each matched).

### Same rule for commit / PR / merge messages
- When the commit message, PR body, or merge description references follow-ups or known-remaining work, only mention follow-ups that are **new** (not already tracked by an open issue). For anything already covered by an existing open issue, reference that issue number (e.g. `See #<n>`) instead of describing it as a fresh follow-up — do not re-list already-identified work as if it were newly discovered.

## 9. Prepare a commit
- **Use the `commit-planner` agent** to inspect the final working tree and propose the commit split and message(s). Run it alone, after every step above has settled — it only plans, it does not `git add` or `git commit`. The commit is the last write to the tree in this flow.
- Stage only the files relevant to this issue. Never stage build output or a compiled binary (`web/dist/`, a built `mediaserver`) — one was committed by accident once already.
- Write a conventional-commit message scoped to the change, e.g. `fix(streaming): ...` / `docs(contract): ...`, and reference the issue in the body with `Closes #<number>`.
- **Match the message convention in `git log`, including the trailer.** There is no conventions section in `README.md`, so the existing history is the specification — don't invent a policy in either direction. Keep AI narration out of the subject and body regardless.
- Run `git commit`.

## 10. Push the branch (ask first)
- Ask the user for permission before pushing. Only push if they agree.
- If they decline, skip this step and every step below, and note it in the final report.
- When approved, push the working branch and set upstream:
  ```bash
  git push -u origin <branch>
  ```

## 11. Open a pull request (ask first)
- Only relevant if the branch was pushed. Ask the user for permission before creating the PR; skip the rest if they decline.
- When approved, open a PR targeting `main`:
  ```bash
  .claude/bin/gh pr create --base main --head <branch> --title "<conventional-commit-style title>" --body "<summary of the change>

  Closes #<number>"
  ```
- Keep AI narration out of the PR body — describe the change, not how it was produced.
- Report the PR URL.

## 12. Merge the pull request (ask first)
- Only relevant if the PR was opened. **Ask the user for permission before merging** — merging to `main` is the irreversible step. Skip if they decline and note it in the final report.
- Before merging, confirm the PR is mergeable: CI/checks are green and there are no conflicts.
  ```bash
  .claude/bin/gh pr checks <number>
  .claude/bin/gh pr view <number> --json mergeable,mergeStateStatus
  ```
  If checks are failing or the PR is not mergeable, do **not** force it — report the blocker and stop.
- When approved and mergeable, merge it with a **well-formed merge description that explains *why* the change is being merged**, then delete the remote branch:
  ```bash
  .claude/bin/gh pr merge <number> --merge --delete-branch \
    --subject "<conventional-commit-style merge title>" \
    --body "<well-formed rationale for the merge>"
  ```
- The **merge description must justify the merge**, not just restate the diff. Cover, in prose:
  - **Why** this change is being merged — the problem it resolves and the value it delivers (reference the issue: `Closes #<number>`).
  - **What** changed, at a level a reviewer scanning history would want: the key behavior/areas touched.
  - **Confidence**: that tests pass and the change was reviewed, so it is safe to land on `main`.
- Keep the merge description **human-authored in tone**: describe the change as it lands on `main`, not the process that produced it. No "generated by" notes, no narration of the session.
- After merging, confirm `main` advanced and the issue auto-closed via the `Closes #<number>` reference. If for any reason it did not close, close it manually:
  ```bash
  .claude/bin/gh issue close <number> --comment "Merged to main in <merge-sha>. <one-line summary>."
  ```
- Report the merge commit SHA.

## Final report
Summarize: issue worked, what changed, test results, commit SHA + branch, the PR URL, the merge commit SHA, that the issue auto-closed on merge, and any follow-up issues created (with their numbers).
