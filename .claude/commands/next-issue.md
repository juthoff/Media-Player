---
description: Pick the highest-priority unassigned issue, assign it to me, solve + test + document it, prepare a commit, and close it
---

Work the single highest-priority **unassigned, open** GitHub issue end to end. Do this autonomously; only stop to ask if a step is genuinely ambiguous or destructive.

> **GitHub CLI:** invoke it as `.claude/bin/gh`, never bare `gh`. The shim pins the account to the
> one that owns `origin`; on a single-account machine it behaves identically. Bare `gh` uses the
> globally active account, which may have no access to this private repo — GitHub then answers 404
> rather than 403 while `gh` still exits 0, so an issue query comes back **silently empty**. If a
> query returns no issues, stop and report it rather than concluding there is no work to do.
> `gh auth …` is the one exception and stays unpinned.

## 0. Enter plan mode first
- **Before anything else, call the `EnterPlanMode` tool** to switch into plan mode. Do this immediately, as your very first action — before any `gh`, `git`, or file command.
- Everything up to and including the design is **read-only** and happens inside plan mode: issue selection (step 1), the `Explore` investigation and the `Plan` design (step 3). Do not assign, branch, edit files, or run any writing command while in plan mode.
- When the design is settled, write the implementation plan and present it for approval by calling `ExitPlanMode`. The plan must name the chosen issue (and why it won on priority), the proposed branch name, and the files/approach.
- **Only after the plan is approved** (plan mode exits) do you take the writing steps below — assign the issue, create the branch, implement, test, document, commit. The branch-name confirmation in step 3 is folded into this plan approval; don't ask for it again separately.

## 1. Pick the issue
- The repo encodes priority via labels: `priority:high` > `priority:medium` > `priority:low` > `priority:very-low`.
- Find open issues with no assignee, highest priority first; within the same priority pick the **oldest** (lowest issue number). Issues with no priority label rank **below** `priority:high` but **above** `priority:medium` only if explicitly requested — otherwise treat unlabeled as lowest. Prefer labeled issues.
- Command to list candidates:
  ```bash
  .claude/bin/gh issue list --state open --search "no:assignee sort:created-asc" --json number,title,labels --limit 100
  ```
- If `$ARGUMENTS` contains an issue number, work that issue instead of auto-picking.
- If there are no unassigned open issues, report that and stop.
- Announce which issue you chose and why (its priority) before proceeding.

## 2. Assign it to me
- Do this **after the plan is approved** — it's a write, so it cannot run while plan mode is active.
```bash
.claude/bin/gh issue edit <number> --add-assignee @me
```

## 3. Solve it
- Read the issue body fully: `.claude/bin/gh issue view <number> --comments`.
- **Create a working branch off `main` — ask permission first.** Always branch from the latest `main`, never from the currently checked-out branch:
  - Propose a branch name of the form `<type>/issue-<number>-<short-slug>`, where `<type>` is one of `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `chore` (match the issue's nature), and `<short-slug>` is 2–5 kebab-case words describing the change (not the implementation). Example: `fix/issue-42-range-header-parsing`. This matches the branch this repo is already using; cross-check `git branch -a` if unsure.
  - The proposed branch name goes in the plan (step 0), so approving the plan is the go-ahead — don't ask about the name a second time. Do not create the branch before the plan is approved.
  - Once approved, branch off the up-to-date `main` so the work is generated against current code:
    ```bash
    git fetch origin main
    git checkout -b <type>/issue-<number>-<slug> origin/main
    ```
  - If they decline or want to continue on the current branch instead, respect that and note it in the final report.
- **Investigate with the `Explore` agent** to locate the files and code paths the issue touches — fan out the search and keep the conclusion, not the file dumps.
- **Design the approach with the `Plan` agent** before writing code: have it produce a step-by-step implementation plan and flag the critical files and trade-offs.
- Implement the change following this repo's conventions. `README.md` is the canonical description of the architecture, the configuration model, the episode-numbering spec and the seven recorded decisions — read it; there is no `CLAUDE.md`.
  - **Go server** — `gofmt`-clean and `go vet ./server/...` clean. **No cgo**: the add-on binary must cross-compile with `GOOS=linux GOARCH=arm64`, which is why SQLite goes through `modernc.org/sqlite`.
  - **Contract-first** — any API change starts in `contracts/openapi.yaml`, then `make generate`. Never hand-edit `server/internal/api/gen/**` or `packages/api-client/**`, and commit regenerated output together with the spec change that produced it.
  - **Web** — npm workspaces; use `npm`, never `pnpm` or `yarn`. The PWA reaches the server only through the generated client in `packages/api-client/`.
  - **Don't undo a recorded decision** — no transcoding and direct play only; LAN-only plain HTTP and therefore no Service Worker; the NAS mount is read-only, so caches (thumbnails) live on the Pi's SSD.
- **Do not leave any hint in the code that it was AI-generated.** No comments, tags, banners, or attribution like `// AI-generated`, `// Generated by Claude`, `@generated`, or similar. Comments must read like a human author's — explain the *why*, match the surrounding code's comment density and style, and add nothing that references the assistant or the generation process.

## 4. Test the solution
- Run the tests for what you touched: `go test ./server/...` (add `-race` when the change is concurrent), `npm -w web run test`, or `make test` for everything. Build what you changed: `make build`, or `go build ./server/...`.
- **Use the `test-author` agent** to plan and add/extend the tests covering the change — it covers Go, TypeScript and Swift and routes by file type. Inside this autonomous flow, instruct it to implement the tests directly (skip its plan-approval pause).
- Do not proceed to commit until tests pass. If they cannot pass, report why and stop.

## 5. Document it
- **Use the `doc-author` agent** to document the code the change touches; instruct it to implement directly (skip its plan-approval pause). **This repo expects all code to be documented** — every declaration, exported and unexported — so a change that adds a function adds its doc comment in the same breath.
- If the change touched `contracts/openapi.yaml`, make sure every new operation, schema, property and response carries a description: that prose is the API reference all three generated clients inherit.
- Update any `README.md`, `docs/architecture.md`, or ADR under `docs/decisions/` the change affects.
- Documentation-type issues (label `documentation`) are themselves the deliverable — make sure the doc output is correct.

## 6. Review the change
- Run the **read-only** reviewers **in parallel** over the changed files — issue them in a single message so they run concurrently. Pick by what actually changed:
  - **`go-best-practices`** — if any `.go` file changed. Audits error wrapping, resource lifetime, context plumbing, concurrency, HTTP/streaming correctness, path handling, SQL, and the no-cgo/arm64 constraint.
  - **`typescript-best-practices`** — if any `.ts`/`.tsx` file changed. Audits typing rigor, null/undefined handling, async correctness, hook rules, module boundaries and media-playback handling.
  - **`maintenance-reviewer`** — always. Surfaces maintenance gaps in internals (unclear code, magic numbers, hidden couplings, buried invariants), in whichever language changed.
- After they return, apply the confirmed findings. For any maintenance edits the reviewer proposes, instruct it to implement directly (skip its plan-approval pause).
- If you change code here, re-run the affected tests/build before continuing.

## 7. Prepare a commit
- **Use the `commit-planner` agent** to inspect the final working tree and propose the commit split and message(s). Run it **last**, after every file-writing step above has settled — it only plans, it does not `git add` or `git commit`.
- Stage only the files relevant to this issue. Never stage build output or a compiled binary (`web/dist/`, a built `mediaserver`) — one was committed by accident once already.
- Write a conventional-commit message scoped to the change, e.g. `fix(streaming): ...` / `docs(contract): ...`, and reference the issue in the body with `Closes #<number>`.
- **Match the message convention in `git log`, including the trailer.** There is no conventions section in `README.md`, so the existing history is the specification — don't invent a policy in either direction. Keep AI narration out of the subject and body regardless.
- Run `git commit`.

## 8. Push the branch (ask first)
- Ask the user for permission before pushing. Only push if they agree.
- If they decline, skip this step and the PR step, and note it in the final report.
- When approved, push the working branch and set upstream:
  ```bash
  git push -u origin <branch>
  ```

## 9. Open a pull request (ask first)
- Only relevant if the branch was pushed. Ask the user for permission before creating the PR; skip if they decline.
- When approved, open a PR targeting `main`:
  ```bash
  .claude/bin/gh pr create --base main --head <branch> --title "<conventional-commit-style title>" --body "<summary of the change>

  Closes #<number>"
  ```
- Keep AI narration out of the PR body — describe the change, not how it was produced.
- Report the PR URL in the final summary.

## 10. Close the issue
- After the commit is made and tests pass, close it:
  ```bash
  .claude/bin/gh issue close <number> --comment "Resolved in commit <sha> on branch <branch>. <one-line summary>."
  ```
  (The `Closes #<number>` in the commit will also auto-close it once merged; closing now reflects that the work is done.)

## 11. File follow-ups as new issues
- **Use the `followup-tracker` agent** to record each genuinely-new follow-up as a GitHub issue (it owns the `gh` issue creation). Still apply the dedupe rules below before handing it anything.
- Any follow-up, deferred work, or new problem you discover while working → open a GitHub issue for each, do not silently drop them. **But first deduplicate against the issues that already exist** so you never file the same thing twice.
- **Compare before creating.** Pull the current open issues and check each candidate follow-up against them:
  ```bash
  .claude/bin/gh issue list --state open --json number,title,labels,body --limit 200
  ```
  A candidate is a **duplicate** if an existing open issue already covers the same underlying problem — match on intent, not exact wording (same file/area + same defect or task counts as already-identified, even if titled differently). When unsure, treat it as a duplicate and reference the existing issue rather than opening a new one.
- Only open issues for follow-ups that are **genuinely new** (no existing open issue covers them):
  ```bash
  .claude/bin/gh issue create --title "<concise title>" --body "<context, why deferred, link back to #<number>>" --label "<area:*>" --label "<priority:*>"
  ```
- Pick an appropriate `area:*` label and a conservative `priority:*` label. Mention the parent issue number in the body.
- In your final summary, list the new follow-up issues you created **and** the candidates you skipped as already-identified (with the existing issue number each matched).

### Same rule for commit/PR messages
- When the commit message or PR body references follow-ups or known-remaining work, only mention follow-ups that are **new** (not already tracked by an open issue). For anything already covered by an existing open issue, reference that issue number (e.g. `See #<n>`) instead of describing it as a fresh follow-up — do not re-list already-identified work as if it were newly discovered.

## Final report
Summarize: issue worked, what changed, test results, commit SHA + branch, whether the branch was pushed and a PR opened (with its URL), and any follow-up issues created (with their numbers).
