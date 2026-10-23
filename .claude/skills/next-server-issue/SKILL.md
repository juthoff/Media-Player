---
name: next-server-issue
description: Resume my assigned `area:server` issue, else pick the highest-ranked unassigned server-only issue (earliest milestone first), solve it via /tdd (red → green → refactor), document it, prepare a commit, and close it
disable-model-invocation: true
---

Work a single **open, actionable** GitHub issue **scoped to the Go server** end to end — **resuming your own already-assigned `area:server` work first, then picking up unassigned work**. Do this autonomously; only stop to ask if a step is genuinely ambiguous or destructive.

> **GitHub CLI:** invoke it as `.claude/bin/gh`, never bare `gh`. The shim pins the account to the
> one that owns `origin`; on a single-account machine it behaves identically. Bare `gh` uses the
> globally active account, which may have no access to this private repo — GitHub then answers 404
> rather than 403 while `gh` still exits 0, so an issue query comes back **silently empty**. If a
> query returns no issues, stop and report it rather than concluding there is no work to do.
> `gh auth …` is the one exception and stays unpinned.

> **Shell rules:** every command below is written to pass this repository's hooks — no quotes,
> globs, `--jq`, `sed`/`awk`, variables, loops or `cd`. `jq` programs live in `.claude/jq/` and are
> run with `jq -f`; bodies, comments and commit messages go through a quoted-delimiter heredoc
> (`--body-file - <<'EOF'`, `git commit -F - <<'EOF'`). Go runs as `go -C server`, never from inside
> `server/`. Temporary files go only into a subdirectory of the session temp prefix named in the
> plan and listed in `.claude/tmp-subdirs.allow` (`tmp-dir-guard.sh`). See the **Shell rules**
> section of `CLAUDE.md`.

## 1. Pick the issue
- **Scope: server-only issues.** An issue is a candidate only if it carries the `area:server` label **and carries neither `area:frontend` nor `area:contract`** — cross-cutting issues belong to a full `/next-issue` run, not this one. `area:contract` disqualifies because an OpenAPI change regenerates the TypeScript client too, so it is never server-only. Other labels (`area:infra`, `documentation`, `priority:*`) do **not** disqualify it.
- **A `blocked` label means the issue is parked pending a human decision — skip it in both phases below.**
- **Rank on milestone, not on priority alone.** The `priority:*` labels are defined relative to their own milestone — `priority:medium` reads "Needed for **its** milestone", `priority:low` reads "can wait for **its milestone** to come round" — so a label from a milestone that has not come round is not comparable to the same label from the milestone in flight. Milestone order is the roadmap order in [`README.md`](../../../README.md#roadmap), read off the `M<n>` prefix of the milestone title (`M1 - Foundation` → 1). It is a build-up chain, **not a gate**.
- **The ranking — take the first key that discriminates:** `priority:high` from any milestone; then the lower milestone number (no milestone sorts last); then `priority:medium` > `priority:low` > `priority:very-low` > unlabelled; then the lowest issue number.
- Rank **client-side**: `.claude/bin/gh issue list` sorts by date and can express none of these keys, so the first row it returns is never the answer. The scope filter runs first, then the ranking, both from `.claude/jq/`; the first row `rank-issues.jq` prints is the issue to work.
- **Selection order — resume your own work before taking new work:**
  1. **Assigned to you, actionable — resume in-progress work first:**
     ```bash
     .claude/bin/gh issue list --state open --label area:server --assignee @me --json number,title,labels,milestone,assignees --limit 100 | jq -f .claude/jq/actionable.jq | jq -f .claude/jq/server-only.jq | jq -r -f .claude/jq/rank-issues.jq
     ```
     If one exists, work it — it is **already assigned to you, so skip step 2**.
  2. **Otherwise, unassigned, actionable — pick up new work:**
     ```bash
     .claude/bin/gh issue list --state open --label area:server --json number,title,labels,milestone,assignees --limit 100 | jq -f .claude/jq/unassigned.jq | jq -f .claude/jq/server-only.jq | jq -r -f .claude/jq/rank-issues.jq
     ```
     Assign it (step 2) and work it.
- `server-only.jq` enforces the non-overlap rule on the returned JSON (no `area:frontend`, no `area:contract`); `actionable.jq` / `unassigned.jq` drop `blocked` issues (and, for new work, anything already assigned).
- If `$ARGUMENTS` contains an issue number, work that issue instead of auto-picking. If it is **not** labelled `area:server`, or **also** carries `area:frontend` / `area:contract`, say so and confirm with the user before proceeding.
- If neither phase yields a candidate, report that — including how many `area:server` issues you excluded as overlapping or `blocked` — and stop.
- Announce which issue you chose, why (**its milestone and its priority**), and **whether you are resuming assigned work or picking up new work**, before proceeding.

## 2. Assign it to me (only when picking up new, unassigned work)
Skip this step if you selected an issue in phase 1 that is already assigned to you.
```bash
.claude/bin/gh issue edit <number> --add-assignee @me
```

## 3. Understand & plan
- Read the issue body fully: `.claude/bin/gh issue view <number> --comments`.
- **Create a working branch off `main` — ask permission first.** Always branch from the latest `main`, never from the currently checked-out branch:
  - Propose a branch name of the form `<type>/issue-<number>-<short-slug>`, where `<type>` is one of `feat`, `fix`, `refactor`, `perf`, `test`, `docs`, `chore` (match the issue's nature), and `<short-slug>` is 2–5 kebab-case words describing the change (not the implementation). Example: `fix/issue-42-range-header-parsing`.
  - Ask the user to confirm (or amend) the proposed branch name before creating it. Do not create the branch without their go-ahead.
  - Once approved, branch off the up-to-date `main` so the work is generated against current code:
    ```bash
    git fetch origin main
    git checkout -b <type>/issue-<number>-<slug> origin/main
    ```
  - If they decline or want to continue on the current branch instead, respect that and note it in the final report.
- **Investigate with the `Explore` agent** to locate the files and code paths the issue touches — fan out the search and keep the conclusion, not the file dumps. Server work lives in `server/`: the entry point in `cmd/mediaserver`, and the packages under `internal/` — `api` (HTTP handlers, with generated types in `internal/api/gen/`), `auth` (device-token pairing), `config`, `library`, `media` (ffprobe/ffmpeg), `naming` (the episode-number parser), `scanner`, `storage` (SQLite repositories), `streaming` (range serving and signed URLs), `webui` (the embedded web assets) — plus `server/migrations/`. Module source is read with `go -C server doc <pkg>`.
- **Design the approach with the `Plan` agent** before writing code: have it produce a step-by-step implementation plan and flag the critical files (the existing functions, helpers and patterns to reuse) and trade-offs — anything touching a recorded decision in `README.md` / `docs/decisions/`, and anything that would widen the issue beyond its stated scope. The plan must open with the **test-first scenarios**: the failing tests to write before any production code, each with its test file and the behaviour it pins down (for a bug, the first one reproduces it; for an exempt change, the named exemption).
- **If the investigation shows the issue needs a contract change, it is not server-only** — the TypeScript client regenerates too, so it is a `/next-issue` run. Say so and stop rather than proceeding.

## 4. Test-driven implementation — hand off to `/tdd`
- **No production code before a failing test.** Do not run the red → green → refactor cycle inline: invoke the **`tdd` skill** (Skill tool), which owns it. Pass as its args the **test-first scenarios** from the plan (each with its test file and the behaviour it pins down), the target source files, the issue number, and the word **`go`**. This skill runs the cycle as a pre-approved pipeline, so `go` stops `tdd` from pausing to confirm the scenarios.
- Tell it in those args what `tdd` does not cover on its own:
  - For a bug, the first scenario reproduces the bug as the issue reports it.
  - The rules in `.claude/rules/server.md`: `gofmt`-clean and `go -C server vet ./...` clean; **no cgo** — the add-on binary must cross-compile with `GOOS=linux GOARCH=arm64 CGO_ENABLED=0`, which is why SQLite goes through `modernc.org/sqlite`, and a cgo-requiring dependency is a deployment break, not a style choice; **contract-first** — any change to the HTTP surface starts in `contracts/openapi.yaml`, then `make generate`, and `server/internal/api/gen/` is never hand-edited; **paths are confined to their library root** — `filepath.Join` cleans `..` but does not confine, so anything derived from a request, a DB row, or a filename needs a containment check (the highest-value bug class in this codebase); **a signed stream URL is a credential until it expires** — never log one, and never log a full request URI on the stream route; the target is a 1 GB Raspberry Pi, so never read a media file into memory to serve it; the NAS mount is read-only, so caches live on the Pi's SSD; no transcoding, direct play only.
  - The tests default to table-driven Go tests with named subtests, which is what this repo's parser and scanner work needs; **add `-race` if the change touches concurrency** — the scanner, any worker pool, and anything sharing state between the scan and serve paths — a green non-race run proves nothing there.
  - **Do not leave any hint in the code that it was AI-generated.** No comments, tags, banners, or attribution like `// AI-generated`, `// Generated by Claude`, `@generated`, or similar. Comments must read like a human author's — explain the *why*, match the surrounding code's comment density and style, and add nothing that references the assistant or the generation process.
- **Exemptions:** docs-only, CI/config-only, and pure refactors with no behaviour change are handled by `tdd` too (it skips Red, and for a refactor it runs the touched files' tests green before and after). Name the exemption in the plan and in the final report.
- **Gate:** do not continue until `tdd`'s report shows genuine red evidence (every new test failed for the right reason), the green scoped run (`go -C server test ./internal/<pkg>/ -run <TestName> -count=1`), a green full `make test` and `make build`, `make test-race` when concurrency changed, and the deployment-target build:
  ```bash
  GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go -C server build ./...
  ```
  A failure there almost always means a dependency pulled in cgo. If it cannot be made green, report why and stop.
- `tdd` leaves its changes uncommitted, which is what the steps below expect. Keep its report for the final summary.

## 5. Document it
- **Use the `doc-author` agent** — alone — to document the code the change touches; instruct it to implement directly (skip its plan-approval pause). **This repo expects all code to be documented** — in Go that means a doc comment on every `func`, `type`, `const`, `var` and struct field, exported *and* unexported, each starting with the identifier's own name, plus a package comment.
- If the change touched `contracts/openapi.yaml`, make sure every new operation, schema, property and response carries a description — that prose is the API reference every generated client inherits.
- If the change added a migration, its header comment says what it changes and why.
- Update any `README.md`, `docs/architecture.md`, or ADR under `docs/decisions/` the change affects. Go packages carry a package comment instead of a README; any other new directory gets its `README.md` in the same change.
- Documentation-type issues (label `documentation`) are themselves the deliverable — make sure the doc output is correct.

## 6. Review the change
- **Batch A — the two read-only reviewers run together, in one message**, each as its own Agent call, because neither writes:
  - **`go-best-practices`** — audit error wrapping, resource lifetime, context plumbing, concurrency, HTTP/streaming correctness, path handling, SQL, and the no-cgo/arm64 constraint.
  - **`security-review`** — the server owns every security-bearing surface in this project: path confinement, stream-token signing, device-token auth, `ffprobe`/`ffmpeg` argument construction, SQL, and range/resource abuse. Run it on every server change, not only on ones that look security-shaped.
  - Add **`typescript-best-practices`** to the batch only if a `.ts`/`.tsx` file changed as well.
- Give each reviewer the same fixed brief and nothing else: the changed files (absolute paths), the diff base (`git diff origin/main`), the issue body quoted verbatim, and the instruction to start from the diff and read callers, types and tests anywhere in the repo where a finding depends on them. Leave out any summary of the implementation, your reasoning, what was tried, and any claim that something is safe or correct — the review must not inherit the author's view.
- **Only after Batch A has returned, run `maintenance-reviewer` on its own.** It **writes** comments into the source files, so it never runs in parallel with another agent: it surfaces maintenance gaps in internals (unclear code, magic numbers, hidden couplings, buried invariants), writes the inline comments itself, and hands back renames/extractions as suggestions for you to apply. Instruct it to implement directly (skip its plan-approval pause). Run it once; do not call it a second time.
- Then apply the confirmed findings of the Batch A reports yourself.
- **Treat unresolved high-severity `security-review` findings as a hard blocker.** Fix them before committing; if one cannot be resolved within this flow, stop and report it.
- If you change code here, re-run the affected tests/build before continuing.
- **Every agent in this flow runs at most once per issue.** The `Stop` hook (`review-nudge.sh`) recognises agents already dispatched in this session and will not ask for them again, so do not re-run one on the same change.

## 7. Prepare a commit
- **Use the `commit-planner` agent** to inspect the final working tree and propose the commit split and message(s). Run it **last**, after every file-writing step above has settled — it only plans, it does not `git add` or `git commit`. Hand it the issue number; its Follow-ups section (sub-issue of #<number> / standalone) feeds step 11.
- Stage only the files relevant to this issue, by literal path. **Never stage a compiled binary** — a built `mediaserver` was committed by accident once already; if `.gitignore` doesn't cover it, fix that as part of the change.
- Write a conventional-commit message scoped to the change, e.g. `fix(streaming): ...` / `feat(scanner): ...` / `refactor(storage): ...`, with a **prose body** referencing the issue as `Closes #<number>` — or `Part of #<number>` when an open or proposed sub-issue still covers remaining scope.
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
- **Fix it now if it's small — don't file it.** A stale line in `README.md` or `docs/architecture.md`, a comment that no longer matches the code, a trivial rename, a missing doc comment on something this change touches, or any other low-risk, low-effort tidy-up belongs in *this* change, not in a new issue. Fix it directly, fold it into the commit, and note it in the final summary. Reserve the `followup-tracker` agent below for follow-ups that are genuinely separate: a different subsystem or file this issue didn't touch, a meaningfully larger effort, or something you deliberately decided is out of scope for this issue.
- **Use the `followup-tracker` agent** — alone — to record each genuinely-new follow-up as a GitHub issue (it owns the `gh` issue creation). **Pass the worked issue number** explicitly, so follow-ups that are remaining or derived scope of it are filed as its **sub-issues**; unrelated ones stay standalone. Reuse the commit-planner's Follow-ups tagging when it produced one. Still apply the dedupe rules below before handing it anything.
- Any *remaining* follow-up, deferred work, or new problem you discover — the kind that didn't qualify for the fix-it-now rule above — still needs to be tracked, not silently dropped. **But first deduplicate against the issues that already exist** so you never file the same thing twice.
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
Summarize: issue worked (and whether it was resumed or newly assigned), what changed, the red evidence (which tests failed before the fix, and why) and the green test results (or the TDD exemption that applied) — both taken from the `tdd` report, commit SHA + branch, whether the branch was pushed and a PR opened (with its URL), and any follow-up issues created (with their numbers and parents).
