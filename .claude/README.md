# Claude Code configuration

Shared, tracked configuration for Claude Code: the subagents, the slash commands, the permission
set and the hooks. It is committed deliberately, so that every clone gets the same review agents and
the same guards rather than whatever each machine happens to have configured.

Two things under here are per-machine and must never be committed — see **Local-only** below.

## What's in here

| Path | |
|---|---|
| `settings.json` | Permissions and hook registration. Tracked. |
| `agents/` | Eight subagent definitions. Markdown with YAML frontmatter (`name`, `description`, `tools`, `model`). |
| `commands/` | Five slash commands — the issue workflows. |
| `hooks/` | Ten shell hooks, wired up in `settings.json`. |
| `bin/gh` | A `gh` wrapper that pins the GitHub account to the owner of `origin`. |
| `settings.local.json` | **Local-only.** Per-machine tool approvals. Gitignored. |
| `scheduled_tasks.lock` | **Local-only.** Runtime state. Gitignored. |

## How the hooks work

| Event | Hook | |
|---|---|---|
| `PreToolUse(Bash)`, only when the command matches `git *` | `guard-local-only-staging.sh` | **Only ever denies.** Blocks staging the two local-only files, blocks credential-shaped paths, and blocks broad adds (`git add .`, `-A`, `--all`) that would sweep in whatever happens to be dirty. |
| `PreToolUse(Bash)` | `deny-cd.sh` | **Only ever denies.** Blocks `cd` and `pushd` in command position. Once a command changes directory, `blockReadsOutsideWorkingDirectories` can't check the relative paths after it and refuses the call, so commands use absolute paths, `go -C server`, `git -C`, or the Read/Grep/Glob tools. Quoting isn't parsed, so a `; cd` inside a quoted string is also denied. |
| `PreToolUse(Bash)` | `deny-variables-and-loops.sh` | **Only ever denies.** Blocks shell variables and loops: any `$NAME` or `${…}` expansion (environment variables included), any assignment or `export`/`local`/`declare`/`read` in command position, and `for`/`while`/`until`/`select`. `blockReadsOutsideWorkingDirectories` can't resolve run-time values without running the command, so it refuses the call; commands use literal paths and values, one call per item, or the Read/Grep/Glob tools instead. Single-quoted strings and quoted-delimiter heredoc bodies (`<<'EOF'`) are never expanded by the shell, so they are skipped — `awk '{print $NF}'` passes — and `$(…)`, `$((…))`, `$?` and `$1` pass. Double quotes aren't parsed, so a `; for` inside a double-quoted string is also denied. Since `deny-quotes.sh` refuses quotes outright, the single-quote exemption now only matters inside heredoc bodies. |
| `PreToolUse(Bash)` | `deny-quotes.sh` | **Only ever denies.** Blocks any `'` or `"` in a Bash command. A quoted string is where an inline `bash -c`/`python -c`/`perl -e` program or an awk/sed script hides, and neither the permission rules nor the other hooks parse quoting. Heredocs are the escape hatch: each heredoc's delimiter quoting and body are skipped (`<<'EOF'`, `<<"EOF"`, `<<EOF`, `<<-EOF`), so a commit message goes through `git commit -F - <<'EOF'`. Here-strings (`<<<`) get no exemption. |
| `PreToolUse(Bash)` | `deny-escaped-whitespace.sh` | **Only ever denies.** Blocks a backslash before a space or tab (`func\ beatsClaim`) and a backslash-newline glued to a word. With quotes refused, escaping is the obvious way to put a space in a pattern, and it is exactly what `blockReadsOutsideWorkingDirectories` can't analyze, so it prompted. A space is matched with `.`, terms go in separate `-e` flags, and patterns that need real spaces go through `grep -f - <file> <<EOF`. An ordinary ` \` line continuation and heredoc bodies pass. |
| `PreToolUse(Bash)` | `deny-globs.sh` | **Only ever denies.** Blocks `*`, `?` and `[` anywhere outside a heredoc body. The shell may expand them into file names before the command runs, so the read block can't know what is read: `-name x*`, `--include=*.go` and `[[:space:]]` all prompted. `$?`, `$*` and `$#` pass. Files are named literally, `grep -r` searches a directory without `--include`, `gh api` takes `-X GET -f key=value` instead of a `?query`, and `--json` output is read without `--jq`. |
| `PreToolUse(Bash)` | `deny-sed-awk.sh` | **Only ever denies.** Blocks `sed`, `awk` and `gawk` in command position, after a pipe and behind `xargs`/`env`/`exec` included. Their scripts can open and write any file, so the read block can't vet them. Line ranges go through the Read tool with an offset and replacements through the Edit tool. |
| `PreToolUse(Bash)` | `deny-outside-paths.sh` | **Only ever denies.** Blocks a path token starting with `~`, any `..` component, and an absolute path outside the project directory, the `/private/tmp/claude-`/`/tmp/claude-` scratchpad and `/dev/`. The read block refuses those with no way to approve them; the deny names the token and points at `go -C server doc`/`list -m -json` for module source, or `/add-dir`. URLs (`https://…`) and `HEAD~1` are not path tokens. |
| `PreToolUse(Bash)` | `deny-brace-quote.sh` | **Only ever denies.** Blocks a `{` immediately followed by `"` or `'` anywhere except the body of a quoted-delimiter heredoc. Claude Code's analyzer reads `{"` as possible brace-expansion obfuscation and the read block then prompts; JSON piped into a hook through an unquoted `<<EOF` prompted every time, because `deny-quotes.sh` exempts heredoc bodies. JSON goes in `<<'EOF'`, whose body the shell never expands, or in a scratchpad file redirected with `<`. |
| `PreToolUse(Edit\|Write)` | `allow-tracked-source-edits.sh` | **Only ever allows.** Auto-approves an edit when the target is a recognised source or config type *and* is already tracked by git. New files and unrecognised types fall through to the normal permission flow. |
| `Stop` | `review-nudge.sh` | Inspects the working tree when a task finishes and, if reviewable source changed, blocks the stop to tell the main agent which subagents to dispatch, in the fixed order below. Each agent is asked for **at most once per session**: the hook reads the session transcript to see which have already run. |

`review-nudge.sh` is the consequential one. It filters out generated trees, `node_modules`, build
output, `.d.ts`/`.min.js`/`.map`, `.claude/*` and test files, works out which languages were touched,
and then asks for the agents in [the fixed order](#agent-order): `test-author`, `doc-author`,
`maintenance-reviewer`, the read-only reviewers (`go-best-practices` only if `.go` changed,
`typescript-best-practices` only if `.ts`/`.tsx` changed, `security-review` always),
`followup-tracker`. The
steps are renumbered after the ones already dispatched are dropped.

It asks for each of those **once per session, not once per stop**. The hook fires on every turn end
while the tree is dirty, and its `stop_hook_active` guard only covers the one continuation the block
itself triggers — the next turn, whether a user reply or a task notification from a background
subagent finishing, arrives against a tree that is still uncommitted. Keyed on the tree alone, the
hook re-armed on every completion and the same batch was dispatched over and over; the batch's own
edits were what kept the tree dirty. So the hook now scans the session transcript (the
`transcript_path` in its input) for `Agent` tool calls and drops every `subagent_type` that has
already been dispatched — by an earlier nudge or by a slash command's own review step. When nothing
is left to ask for it stays silent; a missing transcript degrades to nudging everything, never to
silence.

### Agent order

The hook and every command call the agents in one fixed order:

| # | Agent | Writes? | Runs |
|---|---|---|---|
| 1 | `Explore` | no | plan mode, may fan out |
| 2 | `Plan` | no | plan mode |
| 3 | `test-author` | yes | alone |
| 4 | `doc-author` | yes | alone |
| 5 | `maintenance-reviewer` | yes | alone |
| 6 | `go-best-practices` · `typescript-best-practices` · `security-review` | no | together, in one message; findings applied after |
| 7 | `followup-tracker` | yes (GitHub issues) | alone |
| 8 | `commit-planner`, then `git commit` | no | alone, commands only — the commit is last |

**An agent that can write never runs at the same time as another agent.** The writers start in plan
mode, but once a plan is approved they implement it, and two writers implementing at once edit the
same files from stale reads. So a writer is always the only Agent call in its message, and the next
agent starts only after it has returned. Only the read-only reviewers share a message.

The order itself: every writer runs first, so the read-only reviewers form one batch at the end and
review the finished change — tests, docs and inline comments included. `followup-tracker` follows
them because it records what every earlier agent deferred, the reviewers' unaddressed findings
among them, and the commit comes after that, so it can cite the new follow-up issues and nothing
writes to the tree once it is made. `doc-author` and
`maintenance-reviewer` are still lane-split **by position** (doc comments attached to declarations
belong to the first, comments inside function bodies to the second), so the later one never
rewrites the earlier one's work.

## `bin/gh`

Always call `.claude/bin/gh`, never bare `gh` — every command file says so. The exception is
`gh auth …`, which has to stay unpinned.

`gh` resolves its account from `~/.config/gh/hosts.yml`, not from the repository. On a private repo
an unauthorised account gets a **404 while `gh` still exits 0**, so a caller reads "no issues" for a
repository full of them — a silent wrong answer, which is the worst kind. The wrapper parses the
owner out of `git remote get-url origin` (https, ssh and scp forms), looks the token up with
`gh auth token --user <owner>`, and execs `gh` with `GH_TOKEN` set for that one invocation. On a
single-account machine it falls through to the active account.

## The agents

Read-only reviewers: `go-best-practices`, `typescript-best-practices`, `security-review`. Plan-mode
authors that write only after approval: `test-author`, `doc-author`, `maintenance-reviewer`. Two
that own an artifact: `commit-planner` (proposes commits, never runs `git add` or `git commit`) and
`followup-tracker` (owns open follow-ups as GitHub issues).

Each carries the project's real constraints rather than generic advice — no cgo and a `linux/arm64`
cross-compile for the Go reviewer; the Pi's single NIC carrying every byte twice for anything
performance-shaped; named attacker profiles on a home LAN for the security reviewer.

`agents/doc-author.md` is where this repository's **code** documentation standard lives: every
declaration documented, exported and unexported alike. It is the longest file here and the one to
read before writing doc comments.

## The commands

`next-issue`, `next-server-issue`, `next-frontend-issue`, `finish-issue`, `ship-issue`. All share
one skeleton: enter plan mode as the very first action, pick and investigate the issue, write a plan,
get it approved, then solve → test → document → comment internals → review → file follow-ups →
commit → push → PR → close (or merge, in `ship-issue`).

Every agent in a command run is invoked **at most once per issue**, in [the fixed
order](#agent-order), which each command repeats in its own "Agent order" section.
`maintenance-reviewer` runs once, alone, in implement mode, before the review step — it is the one
reviewer that writes, so it goes ahead of the batch rather than in it, and it is never called a
second time to apply what it proposed.

Scope routing is explicit in the two narrow ones: if an issue needs a contract change it is **not**
server-only and **not** frontend-only, because the other client's types regenerate with it. That is
a `/next-issue` run.

## Design

**Each hook does exactly one thing in one direction.** `allow-tracked-source-edits.sh` only allows;
`guard-local-only-staging.sh` only denies. A hook that could do both would make "why did that
prompt?" unanswerable without reading the script.

**Generated trees are excluded from auto-allow on purpose.** `server/internal/api/gen/**` and
`packages/api-client/src/generated/**` still prompt, so an accidental hand-edit to a file that
`make generate` will overwrite has to be confirmed rather than waved through. Note that the
api-client exclusion covers only `src/generated/` — that package's `package.json`, `tsconfig.json`,
`src/index.ts` and `README.md` are hand-maintained.

**Three credential lists must be kept in step.** `.gitignore`, the `Read` deny list in
`settings.json`, and the path list in `guard-local-only-staging.sh` cover the same paths by
different mechanisms. A path only one of them knows about is a path that can leak past the other
two.

**The generated-tree rule has four enforcement points and no enforcement.** The hook here,
`.gitattributes`, `.gitignore`'s "deliberately NOT ignored" block, and
[`../docs/architecture.md`](../docs/architecture.md) all state it; nothing actually prevents the
edit. Changing where a generated tree lives means updating all four.

## Not covered here

The repository's own conventions — directory READMEs, the documentation division of labour, the
house style — are in [`../docs/README.md`](../docs/README.md), and the short version every session
loads is [`../CLAUDE.md`](../CLAUDE.md).
