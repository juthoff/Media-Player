---
description: Resume my assigned `area:frontend` issue, else pick the highest-ranked unassigned frontend-only issue (earliest milestone first), solve + test + document it, prepare a commit, and close it
---

Work a single **open, actionable** GitHub issue **scoped to the web client** end to end — **resuming your own already-assigned `area:frontend` work first, then picking up unassigned work**. Do this autonomously; only stop to ask if a step is genuinely ambiguous or destructive.

> **GitHub CLI:** invoke it as `.claude/bin/gh`, never bare `gh`. The shim pins the account to the
> one that owns `origin`; on a single-account machine it behaves identically. Bare `gh` uses the
> globally active account, which may have no access to this private repo — GitHub then answers 404
> rather than 403 while `gh` still exits 0, so an issue query comes back **silently empty**. If a
> query returns no issues, stop and report it rather than concluding there is no work to do.
> `gh auth …` is the one exception and stays unpinned.

## 0. Plan first — and get the plan approved

**Call the `EnterPlanMode` tool as your very first action** — before any `.claude/bin/gh`, `git`, or file command. Everything up to and including the design is read-only and happens inside plan mode. While plan mode is active, do not assign, label, comment, branch, edit a file, or run any other writing command.

Inside plan mode, in this order:
1. **Pick the issue** (step 1) — listing and viewing issues is read-only.
2. **Read it fully:** `.claude/bin/gh issue view <number> --comments`.
3. **Investigate with the `Explore` agent** — locate the files and code paths the issue touches; fan out the search and keep the conclusion, not the file dumps. Frontend work lives mainly in `web/src` (React 18 + Vite PWA, played through a `<video>` element in Safari), with the server's types coming from the generated client in `packages/api-client/`. The optional SwiftUI client in `ios/` is an M7 placeholder.
4. **Design with the `Plan` agent** — a step-by-step approach, the critical files, and the trade-offs.
5. **Write the plan into the plan file** using exactly the sections below.

Then call `ExitPlanMode` to present it.

**The plan must be actively confirmed.** Never proceed on silence, on an ambiguous reply, or on your own judgement that the change is obviously fine. If `ExitPlanMode` returns anything other than an approval, treat it as a rejection: revise the plan file and call `ExitPlanMode` again. Only after an explicit approval do the writing steps below run — assign the issue, create the branch, implement, test, document, commit. The approval covers the branch name too, so **do not ask about the branch a second time**.

If the investigation shows the issue needs an API change and is therefore **not frontend-only**, say so in the plan rather than proceeding — that change starts in `contracts/openapi.yaml`, so it is a `/next-issue` run.

If `EnterPlanMode` is not available in this session, do not skip the gate: post the same plan as a message and wait for an explicit go-ahead before writing anything.

### Plan file structure

Use these sections, in this order:

```markdown
## Context
Why this issue is being worked — the problem it solves and the intended outcome.

## Chosen issue
#<n> <title> — its milestone and priority label, why it won the selection, whether this is resuming already-assigned work or picking up new work, and the `area:*` check that qualified it as frontend-only.

## Branch
`<type>/issue-<n>-<short-slug>`, and why that type.

## Approach
Numbered implementation steps.

## Critical files
Each file to create or modify and what changes in it. Name the existing components, hooks, helpers and patterns to reuse rather than proposing new ones.

## Risks & decisions
Trade-offs, anything touching a recorded decision in `README.md`, and anything that would widen the issue beyond its stated scope.

## Verification
The exact commands that prove the change works end to end — `npm -w web run test` and `npm -w web run build`, plus a `npm -w web run dev` visual check when the change is visual.
```

## 1. Pick the issue
- **Scope: frontend-only issues.** An issue is a candidate only if it carries the `area:frontend` label **and carries neither `area:server` nor `area:contract`** — cross-cutting issues belong to a full `/next-issue` run, not this one. Other labels (`area:infra`, `documentation`, `priority:*`) do **not** disqualify it.
- **A `blocked` label means the issue is parked pending a human decision — skip it in both phases below.**
- **Rank on milestone, not on priority alone.** The `priority:*` labels are defined relative to their own milestone — `priority:medium` reads "Needed for **its** milestone", `priority:low` reads "can wait for **its milestone** to come round" — so a label from a milestone that has not come round is not comparable to the same label from the milestone in flight. Milestone order is the roadmap order in [`README.md`](../../README.md#roadmap), read off the `M<n>` prefix of the milestone title (`M1 - Foundation` → 1). It is a build-up chain, **not a gate**: open issues in a lower milestone do not block a higher one, and a lower milestone routinely keeps follow-up polish long after its backbone has shipped.
- **The ranking — take the first key that discriminates:**
  1. **`priority:high` first, from any milestone.** The label means "Blocks the current milestone or other issues; do this next", so it outranks the roadmap order by its own definition.
  2. **Lower milestone number first** (`M1` before `M2`). An issue with **no** milestone sorts **last**, behind every milestoned issue.
  3. **Higher priority within a milestone**: `priority:medium` > `priority:low` > `priority:very-low` > no priority label.
  4. **Oldest first** (lowest issue number) within a milestone and priority tier.
- Every candidate query must fetch the field — `--json number,title,labels,milestone`. Rank **client-side**: `.claude/bin/gh issue list` sorts by date and can express neither key, so the first row it returns is never the answer. Apply the scope filter below first, then rank what survives with the helper — mechanically, not by eye.
- **Selection order — resume your own work before taking new work:**
  1. **Assigned to you, actionable — resume in-progress work first:**
     ```bash
     .claude/bin/gh issue list --state open --label "area:frontend" --assignee @me \
       --search "-label:blocked sort:created-asc" --json number,title,labels,milestone --limit 100
     ```
     If one exists (after the non-overlap filter below), work it — it is **already assigned to you, so skip step 2**.
  2. **Otherwise, unassigned, actionable — pick up new work:**
     ```bash
     .claude/bin/gh issue list --state open --label "area:frontend" \
       --search "no:assignee -label:blocked sort:created-asc" --json number,title,labels,milestone --limit 100
     ```
     Assign it (step 2) and work it.
- **Enforce the non-overlap rule on the returned JSON**, not via the search string:
  ```bash
  ... --json number,title,labels,milestone | jq '[.[] | select(
      ([.labels[].name] | index("area:server")   | not) and
      ([.labels[].name] | index("area:contract") | not))
    | {number, title, milestone, labels: [.labels[].name]}]'
  ```
- **Ranking helper — pipe the filtered JSON through it and take the first row.** It is the ranking above, mechanised:
  ```bash
  ... | jq -r '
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
- If `$ARGUMENTS` contains an issue number, work that issue instead of auto-picking. If it is **not** labelled `area:frontend`, or **also** carries `area:server` / `area:contract`, say so and confirm with the user before proceeding.
- If neither phase yields a candidate, report that — including how many `area:frontend` issues you excluded as overlapping or `blocked` — and stop.
- Announce which issue you chose, why (**its milestone and its priority**), and **whether you are resuming assigned work or picking up new work**, before proceeding.

## 2. Assign it to me (only when picking up new, unassigned work)
Skip this step if you selected an issue in phase 1 that is already assigned to you. Assigning is a **write**, so it cannot run while plan mode is active — do it only after the plan is approved, as the first step of the implementation.
```bash
.claude/bin/gh issue edit <number> --add-assignee @me
```

## 3. Solve it
- You have already read the issue, investigated it with `Explore` and designed the approach with `Plan` in step 0 — work from the approved plan rather than repeating that investigation.
- **Create the working branch off `main`.** The name was approved as part of the plan, so create it without asking again — and never before the plan is approved. Always branch from the latest `main`, never from the currently checked-out branch:
  - The name has the form `<type>/issue-<number>-<short-slug>`, where `<type>` is one of `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `chore` (match the issue's nature), and `<short-slug>` is 2–5 kebab-case words describing the change (not the implementation). Example: `feat/issue-42-continue-watching-row`. This matches the branch this repo is already using; cross-check `git branch -a` if unsure.
  - Branch off the up-to-date `main` so the work is generated against current code:
    ```bash
    git fetch origin main
    git checkout -b <type>/issue-<number>-<slug> origin/main
    ```
  - If the approval amended the branch name, or asked you to continue on the current branch instead, respect that and note it in the final report.
- Implement the change following this repo's conventions. `README.md` is the canonical description of the architecture and the recorded decisions — its rationale table summarises the ones taken during planning, and `docs/decisions/` holds every record in full. Read it, and read `CLAUDE.md` at the repository root, which is the project-instruction file the harness loads every session and which points at the rest.
  - **npm workspaces** — use `npm`, never `pnpm` or `yarn`. `web/` imports the API client by its workspace package name, not by a relative path across workspaces.
  - **All server access goes through the generated client** in `packages/api-client/`. A hand-written `fetch('/api/v1/...')` bypasses the contract and the types. If the API needs to change, that starts in `contracts/openapi.yaml` followed by `make generate` — and then the issue is no longer frontend-only, so say so.
  - **Never hand-edit generated files** under `packages/api-client/` — `make generate` reverts them silently.
  - **Don't undo a recorded decision** — no Service Worker (the deployment is LAN-only plain HTTP, and Service Workers need HTTPS); no transcoding or codec fallback in the client, direct play only; iOS pausing web media on screen lock is accepted, so no background-playback workarounds.
  - **Stream URLs are short-lived signed credentials** — they belong in the `<video>` `src` and nowhere else. Never log or persist one.
- If the change is visual, verify it in a dev serve (`npm -w web run dev`) rather than relying on tests alone.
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
- Run the web tests (`npm -w web run test`) and build the workspace you touched (`npm -w web run build`).
- **Use the `test-author` agent** to plan and add/extend the tests covering the change. Inside this autonomous flow, instruct it to implement the tests directly (skip its plan-approval pause). Run it alone and wait for it to return before step 5.
- Do not proceed to commit until tests pass. If they cannot pass, report why and stop.

## 5. Document it
- **After `test-author` has returned, use the `doc-author` agent** — alone — to document the code the change touches (components, hooks, utilities, types); instruct it to implement directly (skip its plan-approval pause). **This repo expects all code to be documented** — every declaration, exported and unexported.
- Update any `README.md`, `docs/architecture.md`, or ADR under `docs/decisions/` the change affects.
- Documentation-type issues (label `documentation`) are themselves the deliverable — make sure the doc output is correct.

## 6. Comment the internals
- After `doc-author` has returned, run **`maintenance-reviewer`** **once**, alone, over the changed files, instructed to implement directly (skip its plan-approval pause). It surfaces maintenance gaps in internals (unclear code, magic numbers, hidden couplings, buried invariants), writes the inline comments itself, and hands back renames/extractions as suggestions for you to apply. Do not call it a second time.

## 7. Review the change
- **Every agent in this flow runs at most once per issue.** The `Stop` hook recognises agents already dispatched in this session and will not ask for them again, so do not re-run one on the same change.
- Only after `maintenance-reviewer` has returned, run the **read-only** reviewers together over the changed `.ts`/`.tsx` files — in a single message. They are the only agents in this flow that may share a message, because none of them writes. Decide whether `security-review` applies before you dispatch the batch, never as a later addition:
  - **`typescript-best-practices`** — audit typing rigor, null/undefined handling, async correctness, hook rules, module boundaries and media-playback handling.
  - **`security-review`** — only if the change touches how media titles or filenames are rendered, or where a token or stream URL is stored; those are the PWA's XSS and credential-handling surfaces.
- After they return, apply the confirmed findings.
- If you change code here, re-run the affected tests/build before continuing.

## 8. File follow-ups as new issues
- **Fix it now if it's small — don't file it.** A stale line in `README.md` or `docs/architecture.md`, a comment that no longer matches the code, a trivial rename, a missing doc comment on something this change touches, or any other low-risk, low-effort tidy-up belongs in *this* change, not in a new issue. Fix it directly, fold it into this commit, and note it in the final summary. Reserve the `followup-tracker` agent below for follow-ups that are genuinely separate: a different subsystem or file this issue didn't touch, a meaningfully larger effort, or something you deliberately decided is out of scope for this issue.
- **Use the `followup-tracker` agent** — alone, after the reviewers' findings are applied — to record each genuinely-new follow-up as a GitHub issue (it owns the `gh` issue creation). Still apply the dedupe rules below before handing it anything.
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
- Pick an appropriate `area:*` label (`area:frontend` for web part work) and a conservative `priority:*` label. Mention the parent issue number in the body. The `--milestone` is not optional and its title has to be exact — fetch the current set with `.claude/bin/gh api repos/:owner/:repo/milestones --jq '.[] | "\(.title)\t\(.description // "")"'` and match the follow-up against the descriptions rather than guessing from memory. The titles carry a spaced hyphen (`M3 - Serving`), so a remembered `M3` simply fails.
- In your final summary, list the new follow-up issues you created **and** the candidates you skipped as already-identified (with the existing issue number each matched).

### Same rule for commit/PR messages
- When the commit message or PR body references follow-ups or known-remaining work, only mention follow-ups that are **new** (not already tracked by an open issue). For anything already covered by an existing open issue, reference that issue number (e.g. `See #<n>`) instead of describing it as a fresh follow-up — do not re-list already-identified work as if it were newly discovered.

## 9. Prepare a commit
- **Use the `commit-planner` agent** to inspect the final working tree and propose the commit split and message(s). Run it alone, after every step above has settled — it only plans, it does not `git add` or `git commit`. The commit is the last write to the tree in this flow.
- Stage only the files relevant to this issue. Never stage build output (`web/dist/`, `node_modules/`).
- Write a conventional-commit message scoped to the change, e.g. `fix(web): ...` / `feat(web): ...`, with a prose body referencing the issue as `Closes #<number>`.
- **Match the message convention in `git log`, including the trailer.** There is no conventions section in `README.md`, so the existing history is the specification — don't invent a policy in either direction. Keep AI narration out of the subject and body regardless.
- Run `git commit`.

## 10. Push the branch (ask first)
- Ask the user for permission before pushing. Only push if they agree.
- If they decline, skip this step and the PR step, and note it in the final report.
- When approved, push the working branch and set upstream:
  ```bash
  git push -u origin <branch>
  ```

## 11. Open a pull request (ask first)
- Only relevant if the branch was pushed. Ask the user for permission before creating the PR; skip if they decline.
- When approved, open a PR targeting `main`. Backticks in a `--body` string get shell-expanded — pass the body via a quoted heredoc instead:
  ```bash
  .claude/bin/gh pr create --base main --head <branch> --title "<conventional-commit-style title>" --body-file - <<'EOF'
  <summary of the change>

  Closes #<number>
  EOF
  ```
- Keep AI narration out of the PR body — describe the change, not how it was produced.
- Report the PR URL in the final summary.

## 12. Close the issue
- After the commit is made and tests pass, close it:
  ```bash
  .claude/bin/gh issue close <number> --comment "Resolved in commit <sha> on branch <branch>. <one-line summary>."
  ```
  (The `Closes #<number>` in the commit will also auto-close it once merged; closing now reflects that the work is done.)

## Final report
Summarize: issue worked (and whether it was resumed or newly assigned), what changed, test results, commit SHA + branch, whether the branch was pushed and a PR opened (with its URL), and any follow-up issues created (with their numbers).
