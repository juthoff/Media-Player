# Claude Code configuration

Shared, tracked configuration for Claude Code: the subagents, the skills, the path-scoped rules, the
permission set and the hooks. It is committed deliberately, so that every clone gets the same review
agents and the same guards rather than whatever each machine happens to have configured.

The configuration mirrors the one in the maintainer's other repository (`~/git/sibling`): the *process*
rules — test-first work through `/tdd`, a pre-approved review pipeline on Stop, a temp-directory
allow-list, parser-based Bash guards, a merge gate, sub-issue follow-ups — are the same; the
*content* (Go and npm instead of pnpm, `server/` and `web/` instead of `apps/`, milestones, the
`.claude/bin/gh` shim) is this repository's. The deliberate differences are listed under
[Design](#design).

Two things under here are per-machine and must never be committed — see **Local-only** below.

## What's in here

| Path | |
|---|---|
| `settings.json` | Permissions and hook registration. Tracked. Besides the broad `.claude/bin/gh:*` rule it names the read-only issue reads (`issue view`, `issue list`, and `api repos/juthoff/Media-Player/issues/*/sub_issues`) explicitly, because Claude Code does not credit the prefix rule for `gh api` and prompted on a plain sub-issue listing. The `sub_issues` rule has no trailing wildcard, so the `-X POST … --input` attach still goes through the normal flow. |
| `agents/` | Nine subagent definitions. Markdown with YAML frontmatter (`name`, `description`, `tools`, `model`). |
| `skills/` | Seven skills, one `SKILL.md` per directory: the six issue workflows and `/tdd`. |
| `rules/` | Path-scoped conventions (`server.md`, `web.md`, `contract.md`) loaded when a matching file is in play. |
| `jq/` | The jq programs the skills and agents run with `jq -f`, because `--jq '…'` needs quotes and quotes are refused. |
| `hooks/` | Twenty-two shell hooks, wired up in `settings.json`; `hooks/lib/` holds the perl and shell helpers they share; `hooks/test/` is their test suite. |
| `tmp-subdirs.allow` | The approved scratch subdirectories under the project tmp dir. Tracked: it is the record of what was approved and why. |
| `bin/gh` | A `gh` wrapper that pins the GitHub account to the owner of `origin`. |
| `settings.local.json` | **Local-only.** Per-machine tool approvals. Gitignored. |
| `scheduled_tasks.lock` | **Local-only.** Runtime state. Gitignored. |

The repository root also carries `.rgignore`: the credential globs that `block-sensitive-paths.sh`
refuses on a command line and that `rg` skips on its own. `grep` and `ugrep` do not read it, which
is why that hook also refuses their recursive searches over a tree holding a listed path. Its
fixture project roots live under `hooks/test/fixtures/`: `anchored/` (a root-anchored glob) and
`grep-tree/` (a `*.secret` glob and a `private/` directory, with `with-secret/`, `nested/deep/` and
`holder/private/` holding matches, `clean/` holding none and `excludes` a list that `--exclude-from` must not be trusted to apply), used through a case's `env` setting
`CLAUDE_PROJECT_DIR`.

## How the hooks work

Every hook reads the tool call as JSON on stdin (with `jq`), decides, and answers with a
`permissionDecision` — or, for the Stop hook, with `{"decision":"block"}`. Order matters only in that
the first decision wins; the deny-only hooks are independent of one another.

The perl in `hooks/lib/` needs **perl 5.10 or newer**: it uses the defined-or operator `//`
(`HeredocScan.pm`, `drop-quoted-heredoc-bodies.pl`, `deadline.pl`, `inline-code-check.pl` and
`prompt-shape-check.pl`), which perl 5.8 reads as the start of a match. macOS and every current Linux
ship a newer perl, so the floor is stated rather than removed (#1211).

A hook that exits non-zero is a non-blocking error to Claude Code: the call goes on to the normal
permission flow as if the hook had not run. Every hook that can deny or ask therefore runs under
`set -euo pipefail` and sources `hooks/lib/fail-closed.sh` right after it: an `EXIT` trap that turns
any non-zero exit — a missing or crashing `jq` or `perl`, an unset variable — into a deny, printed
with `printf`. It is an `EXIT` trap rather than `ERR` because `ERR` is not inherited by the hooks'
`deny`/`decide` functions and misses a `set -u` abort. Each such hook has a case that puts the
`hooks/test/fixtures/jq` stub first on `PATH` and expects the deny. Two more stubs reach further
into each hook (#924): `fixtures/jq-cn-fails/jq` lets the hook read its input and fails only the
`jq -cn` in its `deny`/`decide`, and `fixtures/perl-fails/perl` fails every perl step but
`lib/deadline.pl`; each fail-closed hook with such a step has a case per stub, fed an input it
would otherwise deny. A perl step whose exit status is a condition (0 match, 1 no match) captures
that status and ends the hook on any other, so a crash does not read as "no match" (#1098);
`lib/match-status.sh`'s `match_status` does that capture and pipes the text in itself (#1102);
`fixtures/perl-0ne-fails/perl` exits 2 on those `perl -0ne` steps alone and runs every other perl
for real, which is how `tmp-dir-guard.sh` and `deny-escaped-whitespace.sh` are tested. The grep
guards do the same with their status (#925, #1101): 1 is no match, 2 or more ends the hook, and a
check input is captured by assignment rather than read from a `< <(…)` process substitution, whose
failure bash never checks. `block-scripts-data-reads.sh` captures it itself; every other grep
guard runs as `match_status <text> grep_all …`, where `grep_all` is a grep that reads all of its
input, as `match_status` requires. No grep match step takes its text from a here-string: bash skips
a command whose here-string temp file it cannot create (disk full, a text above the pipe buffer)
with status 1, which would read as "no match" (#1108). `fixtures/fsize-limit-launcher.sh`
reproduces that by running the hook under `ulimit -f 0`: padded `guard-local-only-staging.sh`
cases under it must still reach that hook's own deny, and a padded `block-scripts-data-reads.sh`
case, whose input jq still reads a here-string, must end in the fail-closed deny rather than a
pass. `fixtures/grep-fails/grep`
exits 2 on every call and so reaches only a hook's first grep; `fixtures/grep-fails-on/grep` exits
2 only on the call whose arguments contain the case's `GREP_FAIL_ON` text and runs every other grep
for real, so each later grep site (the `matches` sites of `guard-local-only-staging.sh`, the mktemp
and write-verb greps of `tmp-dir-guard.sh`) has a case of its own (#1105); `perl-0ne-fails` covers the
`bash -c` payload step of `no-shell-variables.sh`. The
allow-only hooks (`allow-scratch-ts.sh`, `allow-tracked-source-edits.sh`) and the PostToolUse
`format-on-edit.sh` need no trap: when they fail, the normal flow is all that is left.

A trap cannot cover a hook that Claude Code kills at its `settings.json` timeout: that is a
non-blocking error as well, and `SIGKILL` runs no trap. A hanging `gh pr checks` in
`guard-pr-merge.sh`, or a command padded with tens of thousands of tokens for the per-token loops,
would end in a silent pass. So `fail-closed.sh`, once its trap is set, runs the hook again as a child
of `hooks/lib/deadline.pl` (not through `exec`, so a wrapper that cannot run is still denied by the
trap). The wrapped copy runs on only when `HOOK_DEADLINE_WRAPPER_PID` names its parent *and* `ps`
shows that parent running `deadline.pl`, so a launcher that exports its own pid cannot switch the
wrapper off (#929); a copy that fails that check under a real wrapper is denied rather than wrapped again.
This guards against a stray variable, not against whoever controls the whole environment (`PATH`,
`BASH_ENV` and `PERL5OPT` already run code inside every hook). The wrapper kills the hook's whole
process group at a deadline below the timeout and denies; it also denies when the hook exits non-zero or dies by a signal. The default
deadline is 4 s for the usual 5 s timeout. A hook with a longer timeout passes its deadline as the
argument of the source line (`. …/lib/fail-closed.sh 25` in `guard-pr-merge.sh`, `8` in
`ensure-gh-account.sh`): an argument rather than a variable, so nothing in Claude Code's environment
can raise it. `make test-hooks` runs `hooks/test/lint-deadlines.pl`, which fails when a fail-closed
hook in `settings.json` has no timeout or a deadline not at least 1 s below it, so a changed
timeout cannot silently overtake its deadline (#927, #930). It also fails on a hook that names
`fail-closed.sh` on more than one code line, or gets it through another `lib/*.sh`, since its
deadline could then not be read (#931). The cases lower the deadline with
`HOOK_DEADLINE_SECONDS`, which `deadline.pl` honours only when it is not larger than the hook's
own deadline and denies otherwise, build oversized commands with a case's `pad` field, and start a
hook through a command such as `fixtures/parent-pid-launcher.sh` with its `launch` field. The user-level
`~/.claude/hooks/deny-outside-paths.sh` is not part of this repository.

Shell helpers a hook sources besides `fail-closed.sh` (never through one another, and none is
registered in `settings.json`):

| Lib | Used by | |
|---|---|---|
| `lib/match-status.sh` | the grep and perl match steps | `match_status` and `grep_all`: tell "no match" (status 1) from a failed step (more), and end the hook on the latter. |
| `lib/HeredocScan.pm` | `lib/strip-shell-text.pl`, `lib/drop-quoted-heredoc-bodies.pl` | `drop_bodies`: the one fail-safe heredoc scanner (#1140). It tracks quotes and returns undef, so the caller drops nothing, on a comment, a backtick, `$'…'`, any `(`, `${` or `$[`, a `$` before a backslash, a substitution inside `"…"`, a newline in a quote while a body is pending, a delimiter that is not one plain word (a CR after it counts), or a body or quote that never ends. `strip-shell-text.pl` (which `block-cd.sh`, `no-shell-variables.sh`, `tmp-dir-guard.sh`, `block-inline-code.sh`, `block-prompt-shapes.sh`, `deny-bare-parens.sh`, `guard-pr-merge.sh`, `require-gh-shim.sh` and `ensure-gh-account.sh` use) therefore keeps every line it is unsure of: an opener inside double quotes or after `#`, an unterminated body, `<<` in arithmetic or `${…}`, a zsh `$(cat <<'E')` whose body ends at `)`, a CR after the delimiter, and `$` plus backslash-newline plus a quoted string no longer hide the lines the shell runs next. It also drops a bare-delimiter body (`<<EOF`) as before, since `block-prompt-shapes.sh` denies every one; `guard-local-only-staging.sh` instead gives up on a bare delimiter. A command with a `(` outside quotes and a heredoc keeps its body visible, so a body that mentions a denied command can be denied there: the safe direction. Because a kept body may hold an apostrophe that would pair with a quote in a later real command, `strip-shell-text.pl` strips quoted strings line by line whenever the scanner gave up on text holding a heredoc opener, so no pair spans a newline and the later lines stay visible (#1140). Cases for each shape sit in `test/cases.jsonl` against all nine hooks. |
| `lib/lead-words.sh` | `block-sensitive-paths.sh`, `block-scripts-data-reads.sh`, `block-cd.sh` | `strip_lead_words`: a word-walk over the assignments, wrappers (with the options of each that take an argument), openers and keywords in front of a segment's command, naming that command (#1197); a caller can name wrappers to stop at instead of peel, which `block-cd.sh` uses for `env` (#1190). |

### `PreToolUse(Bash)`, in registration order

| Hook | Direction | |
|---|---|---|
| `block-sensitive-paths.sh` | deny | A command that names a credential path — any token matching a glob in `.rgignore`, or an existing file one matches — and `rg`/`grep` run with `--no-ignore`, `-u` or `--ignore-files=`, which would bypass that file, also behind a wrapper and the options it takes arguments for (`timeout -s KILL 5 rg`, `env -u HOME rg`, `xargs -I % rg`, #1197), also when the flag sits on a backslash-newline continuation line (#1196) or inside `$(…)` or backticks, and with `RIPGREP_CONFIG_PATH=` in front of the command, bare or after `env` (#1198). The bodies of quoted heredocs are dropped before that segment check (`lib/drop-quoted-heredoc-bodies.pl`, which keeps the text whole when unsure), so a commit message quoting `rg --no-ignore` in backticks passes while a real command after the closing delimiter is still checked; the credential-path token check still reads the body (#1140). `ls \| xargs rg k` is accepted: a flag read from a file name is only known at run time. An `rg -g`/`--glob`/`--iglob` whose value matches an `.rgignore` glob or directory by basename (`-g options.json`) is refused too, since a glob overrides every ignore rule (#1194); `!`-negated globs pass. A recursive `grep`, `egrep`, `fgrep`, `rgrep`, `ugrep` or `ug` (`-r`, `-R`, `--recursive`, `-d recurse`) over a directory holding a path `.rgignore` lists, or over the project root when it names no path, is refused unless its `--exclude` and `--exclude-dir` globs leave out every such path, because only `rg` reads `.rgignore` (#1195, #1209); `--exclude-from` covers nothing (its file is not read), matching is case-sensitive, a glob holding a slash or a `--exclude-dir` value ending in one covers nothing, and any `--include`, `--include-dir` or `-g`/`--glob` cancels every exclude. The check lists the tree with `find`, so it depends on what is on disk; `Bash(grep:*)` in `settings.json` is unchanged. |
| `block-scripts-data-reads.sh` | deny | Reading a data file under any `scripts/` path component (also for Read and Grep). Code (`.sh .go .ts .tsx .js .mjs .cjs`) and `.md` pass; `rg` over such a directory must be narrowed with `-t go`/`-t ts`, also behind a wrapper, an opener or a keyword (`command rg`, `(rg …)`, `timeout 5 rg`, #1199). |
| `block-cd.sh` | deny | `cd`, `pushd` or `popd` in command position, including after `{` and inside `$(…)`, and `env -C`/`--chdir` among env's own options (#1145), also behind `exec`, `time`, `nohup`, `xargs`, `nice`, `timeout`, `sudo` and their options (#1190). Heredoc bodies and quoted strings are stripped first, so a commit message that says "cd" passes. |
| `no-shell-variables.sh` | deny | `$NAME` and `${…}` outside single quotes, assignments in command position, `export`/`read`/`let`/`mapfile`/`set -a`, loops (also after `then`/`else`), env prefixes whose value is a path, and the same checks again on the payload of `bash -c`. |
| `block-inline-code.sh` | deny | Inline programs no other hook can see into: interpreter eval flags (`node -e`, `python -c`, `perl -e`, `bash -c`, …), an interpreter reading its program from stdin, `eval`, `source`, awk's `system`/`getline`/pipes/`print >`, sed's `e`/`w` commands. Rules in `lib/inline-code-check.pl`. |
| `block-prompt-shapes.sh` | deny | Shapes that make `blockReadsOutsideWorkingDirectories` prompt: a redirect or `tee` anywhere but `/dev/*` or under `/private/tmp/claude-<uid>/`, `sed` other than a print-only `sed -n`, `awk`, `nvm`, `find -exec`/`-delete`, a heredoc with an unquoted delimiter (`<<EOF`; `<<'EOF'` passes), `$?` outside a heredoc body, `git grep` behind any global options, an `rg`/`grep` word anchored with `^` or `$`, a script under `hooks/` run by hand (directly or as `bash <hook>`; `test/run-cases.sh` passes), a `/dev/fd/N` path and a numbered input redirect (`3< file`). Rules in `lib/prompt-shape-check.pl`; `lib/strip-shell-text.pl --mark-unquoted-heredoc` keeps the unquoted delimiters visible to it. |
| `tmp-dir-guard.sh` | allow / ask / deny | Temp paths. Under the project tmp dir: reads are allowed; writes are allowed in a listed subdirectory or the session's own scratchpad and otherwise denied, naming the places to write instead. Claude Code's session scratchpad (`/private/tmp/claude-<uid>/s/<id>/scratchpad`) is readable and writable. Any other `/tmp`, `/private/tmp` or `/var/folders` path is denied, as is `mktemp`. Also runs for Read and Edit/Write; a write to an absolute tsc/tsx entry still asks. |
| `allow-scratch-ts.sh` | allow | A single `tsc`/`tsx` run (`npx`, `npm exec`, `node_modules/.bin`) whose paths are all listed in `tmp-subdirs.allow`. |
| `guard-local-only-staging.sh` (`git *` and `xargs *` only) | deny | Staging `settings.local.json` or `scheduled_tasks.lock`, credential-shaped paths, broad adds under `add` or `stage` (`.`, `:/`, `-A` alone or bundled as in `-fA`, `--all` and its abbreviations, `--no-ignore-removal`, and the absolute repository root, with or without a trailing `/`, as a pathspec), a forced add (`-f`, `--force`) beside `.claude`, `.claude/` or `:/.claude` only, indirect staging under `xargs` or with `--pathspec-from-file`, whose paths it cannot see, plumbing that reads paths from stdin (`git update-index --stdin` or `--index-info`, `git apply --cached`), refused outright as the same indirection (`git apply --index` is not covered), and defining a git alias for a staging verb. Aliases already in git config are expanded before matching, so `git ap -A` with `ap = add` is checked as `git add -A`; a `git config` that fails is denied. An alias whose value is another staging alias (`aq = ap`) is resolved to a fixed point in at most ten passes; a longer chain or a self-referring alias is denied. An alias named like a verb the guard knows (`commit = commit -v`, `add = add -p`) shadows a built-in, which git ignores, so it is skipped and never counts toward that cap (#1140). Backslashes are removed and the word `git` is lower-cased first, so `g\it add -A`, `GIT add -A` and `git -\C dir ap -A` are matched as the shell and a case-insensitive filesystem run them. An environment prefix that moves git's config (`GIT_DIR`, `GIT_COMMON_DIR`, `GIT_CONFIG*`, `HOME`, `XDG_CONFIG_HOME`) ahead of a `git` word, bare or under `env`, is denied outright, because the aliases it brings in cannot be read. Naming `help.autocorrect` after `git` (`-c`, `--config-env`, `git config`) is denied, since git then runs the closest command for a misspelt verb and `git stge -A` names no staging verb; a value already in a config file is not detected. A tilde is expanded on a `-C` or separate `--git-dir` argument but not on an attached `--git-dir=~/x`, as no shell expands it there. The bodies of quoted heredocs are dropped first (`lib/drop-quoted-heredoc-bodies.pl`), so a commit message that mentions `git add -A` passes; on any shape the helper does not model (an unquoted delimiter, a comment, a backtick, `$'…'`, any `(`, `${` or `$[`, a `$` before a backslash, a `$(`, `${`, `$[` or backtick inside `"…"`, a newline inside a quote while a body is pending, a delimiter that is not one plain quoted word, an unterminated body or quote) it drops nothing. |
| `require-gh-shim.sh` | deny | A `gh` in command position that is not `.claude/bin/gh` (bare, by absolute path, or behind `env`/`command`/`exec`), except `gh auth`. A bare `gh` runs as the active account, which may not see this repo. |
| `ensure-gh-account.sh` (`git *` and `gh *`) | deny | A `git push`/`fetch`/`pull`/`ls-remote` or any `gh` call (except `gh auth`) when neither the owner of `origin` nor the active account has a `gh` token — the case where `gh` would answer 404 and exit 0. It checks only that a token exists, not which account a call uses; that is `require-gh-shim.sh`'s job. |
| `guard-pr-merge.sh` | deny / ask | The merge gate that branch protection would be: `gh pr merge --auto`/`--admin` is denied, every `gh api` merge path (REST `merge`, `merge-async`, GraphQL `mergePullRequest`, …) is denied, red or pending checks are denied naming the checks, and a green merge still **asks**, so no allow rule or `/loop` can make a merge silent. |
| `deny-quotes.sh` | deny | Any `'` or `"` outside a heredoc body. |
| `deny-escaped-whitespace.sh` | deny | A backslash before a space or tab, or a backslash-newline glued to a word. |
| `deny-globs.sh` | deny | `*`, `?` or `[` anywhere outside a heredoc body. |
| `deny-bare-parens.sh` | deny | A `(` outside command position, substitution or a keyword (`grep -e foo(`), a `)` with nothing open, and `--include`/`--exclude` given a bare extension (`--include=.go`, a glob with its `*` stripped). Escaped or quoted parens pass. Rules in `lib/paren-check.pl`. |
| `deny-sed-awk.sh` | deny | `sed`, `awk` or `gawk` in command position, behind `xargs`/`env`/`exec` included. |
| `deny-brace-quote.sh` | deny | `{` immediately followed by a quote anywhere, heredoc bodies included: the analyzer does not exempt a `<<'EOF'` body. JSON goes into a scratchpad file and in through `<`. |

### Other events

| Event | Hook | Direction | |
|---|---|---|---|
| `PreToolUse(Edit\|Write)` | `tmp-dir-guard.sh` | allow / ask / deny | As above, for the target path. |
| `PreToolUse(Edit\|Write)` | `scratch-script-guard.sh` | deny | A script written under the project tmp dir (`.sh .py .js .mjs .cjs .ts .tsx .go .pl .pm .rb`) that contains a loop or builds a path in a variable — the two things the Bash guards cannot check once the script runs. |
| `PreToolUse(Edit\|Write)` | `allow-tracked-source-edits.sh` | allow | An edit to a recognised source or config type that git already tracks. New files, unknown types and the generated trees fall through to the normal flow. |
| `PreToolUse(Read)` | `tmp-dir-guard.sh` | allow / deny | Reads under the project tmp dir or in the session scratchpad pass; other temp paths are refused. |
| `PreToolUse(Read\|Grep)` | `block-scripts-data-reads.sh` | deny | As above. |
| `PostToolUse(Edit\|Write)` | `format-on-edit.sh` | — | `gofmt -w` on a `.go` file; `prettier --write` (the root-pinned copy, root `.prettierrc.json`) on `.ts/.tsx/.css/.json` under `web/` or `packages/` once `npm ci` has run; Markdown is left alone, as in `.prettierignore`. Skips the generated trees; never fails the edit. |

There is no `Stop` hook. Review after a change is the job of the skill that made it (the issue
skills and `/tdd` here, or a plugin workflow such as code-crew's `resolve-task`). A Stop hook that
asked for its own reviewers raced those skills' agent sequences, so it was removed.

### `tmp-subdirs.allow`

The temp locations are Claude Code's session scratchpad, `/private/tmp/claude-<uid>/s/<id>/scratchpad`
(any session's: the hook input does not carry the id), and the project tmp dir, derived by
`lib/allow-list.sh` as `/private/tmp/claude-<uid>/<project dir with / replaced by ->` (alias under
`/tmp/`), inside which only the session's own `<session-id>/scratchpad` and the subdirectories
listed in that file are writable. A write elsewhere in the project tmp dir is denied with those
places as the reason, so an unattended agent moves its file instead of stopping on a prompt. A new
subdirectory is named in the plan first and then added, with a one-line reason; the edit is the approval.
Absolute entries elsewhere under the scratch root pre-approve `tsc`/`tsx` runs only.

### Tests

`make test-hooks` runs `hooks/test/run-cases.sh`: every line of `hooks/test/cases.jsonl` is a hook
input plus an `expect` (`deny`, `ask`, `allow`, `block` or `pass`), fed to the named hook with
`CLAUDE_PROJECT_DIR` derived from the script's own location. The tokens `PROJECT_DIR`, `TMP_ROOT`,
`TMP_ROOT_ALIAS`, `TMP_PREFIX` and `TMP_ALIAS` in a case are substituted per machine, so the suite is
clone-portable; `STUB_PATH_TAIL` expands to the fixed system `PATH` a stub case prepends its
fixture directory to. A hook change adds a case first and watches it fail. The runner ends with one lint
case of its own: no quoted string on a non-comment line of a hook source may contain `<<EOF` or
`<<-EOF`, so a deny message can never again recommend the unquoted heredoc the analyzer refuses. A
hook's own heredoc-fed loop (`done <<EOF`) is code, not a message, and passes.

## `bin/gh`

Always call `.claude/bin/gh`, never bare `gh` — every skill and agent says so, and
`require-gh-shim.sh` refuses anything else. The exception is `gh auth …`, which has to stay unpinned.

`gh` resolves its account from `~/.config/gh/hosts.yml`, not from the repository. On a private repo
an unauthorised account gets a **404 while `gh` still exits 0**, so a caller reads "no issues" for a
repository full of them — a silent wrong answer, which is the worst kind. The wrapper parses the
owner out of `git remote get-url origin` (https, ssh and scp forms), looks the token up with
`gh auth token --user <owner>`, and execs `gh` with `GH_TOKEN` set for that one invocation. On a
single-account machine it falls through to the active account. `ensure-gh-account.sh` is the
hook-side check of the same thing.

GitHub API paths are written with the literal slug `juthoff/Media-Player`: `settings.json` denies
`:owner`/`{owner}` placeholders, which resolve against the active account rather than `origin`.

## The agents

Read-only reviewers: `go-best-practices`, `typescript-best-practices`, `security-review`. Authors that
plan first: `test-author` (with a RED mode for `/tdd`), `doc-author`, `maintenance-reviewer`. Two that
own an artifact: `commit-planner` (proposes commits, never runs `git add` or `git commit`) and
`followup-tracker` (owns open follow-ups as GitHub issues, filed as sub-issues of the issue being
worked, each with a milestone). One auditor: `refactor-auditor`, which reads the whole inspected set
against the module, workspace and deployment configuration, writes a categorised report to the
`refactor-audit` scratch subdirectory, and files issues only after the caller approves.

Each carries the project's real constraints rather than generic advice — no cgo and a `linux/arm64`
cross-compile for the Go reviewer; the Pi's single NIC carrying every byte twice for anything
performance-shaped; named attacker profiles on a home LAN for the security reviewer — and each ends
with the same **Temporary files and shell rules** section, which is the shell-rules section of
`CLAUDE.md` restated for an agent.

`agents/doc-author.md` is where this repository's **code** documentation standard lives: every
declaration documented, exported and unexported alike. It is the longest file here and the one to
read before writing doc comments. In PLAN mode it auto-applies the trivial tier (an added doc
comment on an exported constant, type or utility whose example follows from the signature);
`maintenance-reviewer` likewise auto-applies its weak tier. Everything else waits for approval —
except inside the Stop pipeline and the skills, which dispatch the writers pre-approved.

### Agent order

**An agent that can write never runs at the same time as another agent.** Two writers implementing
at once edit the same files from stale reads, so a writer is always the only Agent call in its
message and the next agent starts only after it has returned. Only the read-only reviewers share a
message. Two orders are in force:

| Where | Order |
|---|---|
| Stop pipeline | Batch A read-only reviewers → `test-author` (TDD gap only) → `doc-author` → `maintenance-reviewer` → main-agent triage |
| Issue skills | `Explore`/`Plan` → `/tdd` (`test-author` RED, then green, then refactor) → `doc-author` → Batch A read-only reviewers → `maintenance-reviewer` → `commit-planner` → `git commit` → push, PR, close → `followup-tracker` (with the issue number as parent) |

`doc-author` and `maintenance-reviewer` are lane-split **by position** (doc comments attached to
declarations belong to the first, comments inside function bodies to the second), so the later one
never rewrites the earlier one's work.

## The skills

`next-issue`, `next-milestone-issue`, `next-server-issue`, `next-frontend-issue`,
`next-refactor-issue`, `finish-issue`, `ship-issue`, and `tdd`, which the other seven call to
implement. The issue skills share one skeleton:
pick and investigate the issue, write a plan whose sections include **Test-first scenarios**, get it
approved, then `/tdd` → document → review → plan the commit → commit → push → PR → close (or merge,
in `ship-issue`) → file the follow-ups `commit-planner` listed, as sub-issues. `next-issue`, `next-milestone-issue`, `finish-issue` and `next-refactor-issue` enter plan
mode as their first action; `ship-issue` does not and branches automatically; `next-server-issue` and
`next-frontend-issue` do not and confirm the branch name explicitly. Push, PR and merge always ask,
and never proceed on silence.

`/tdd <behaviour or file>` runs one red → green → refactor cycle and leaves the result uncommitted:
`test-author` in RED mode writes tests that must fail for the right reason, the smallest change makes
them pass, the refactor ends with `make test` and `make build`. Docs-only, config-only and pure
refactors (green before and after) are the exemptions.

Issue selection is this repository's: `priority:high` first, then the lowest `M<n>` milestone, then
priority, then age, computed by `jq/rank-issues.jq`; `blocked` issues are skipped.
`next-milestone-issue` narrows that to the lowest milestone with a pickable issue first
(`jq/lowest-milestone.jq`), so a later milestone's `priority:high` cannot jump ahead. Scope routing is
explicit in the two narrow skills: an issue that needs a contract change is **not** server-only and
**not** frontend-only, because the other client's types regenerate with it. That is a `/next-issue`
run. Follow-ups become sub-issues of the worked issue and keep the required milestone; the commit
message cites them.

The ten programs in `jq/` are the skills' and agents' only jq: `unassigned.jq` and `actionable.jq`
replace the quoted `--search` filters (nobody assigned and not `blocked`; assigned to me and not
`blocked`), `server-only.jq`, `frontend-only.jq` and `lowest-milestone.jq` are the scope filters,
`rank-issues.jq` sorts
what is left, `milestones.jq` prints number, title, open count and description of every milestone,
`open-sub-issues.jq` counts a parent's open sub-issues, `issue-lines.jq` prints one issue per line
and `issue-milestone.jq` reads a milestone back after it was set. Each file's header comment names
its callers and the `gh` command whose output it expects.

Text with spaces never travels as a quoted argument: commit messages go through
`git commit -F - <<'EOF'`, issue and PR bodies through `--body-file - <<'EOF'`, and anything with no
file flag through `.claude/bin/gh api … --input <json file>`.

## The rules

`rules/server.md`, `rules/web.md` and `rules/contract.md` carry a `paths:` list in their frontmatter
and load only when a matching file is in play: the Go constraints for `server/**`, the PWA
constraints for `web/**` and `packages/**`, and the contract-first rule for the contract and both
generated trees. They restate what the directory READMEs already say, in the place the model reads
when it edits there.

## Design

**Each hook does exactly one thing in one direction.** `allow-tracked-source-edits.sh` only allows;
`guard-local-only-staging.sh` only denies. The two that answer more than one way
(`tmp-dir-guard.sh`, `guard-pr-merge.sh`) say in their header which answer each case gets. A hook
that could do both without saying so would make "why did that prompt?" unanswerable without reading
the script.

**Generated trees are excluded from auto-allow on purpose.** `server/internal/api/gen/**` and
`packages/api-client/src/generated/**` still prompt, so an accidental hand-edit to a file that
`make generate` will overwrite has to be confirmed rather than waved through. Note that the
api-client exclusion covers only `src/generated/` — that package's `package.json`, `tsconfig.json`,
`src/index.ts` and `README.md` are hand-maintained.

**Four credential lists must be kept in step.** `.gitignore`, the `Read` deny list in
`settings.json`, the path list in `guard-local-only-staging.sh` and `.rgignore` cover the same paths
by different mechanisms. A path only one of them knows about is a path that can leak past the other
three.

**The generated-tree rule has five enforcement points and no enforcement.** The hook here,
`rules/contract.md`, `.gitattributes`, `.gitignore`'s "deliberately NOT ignored" block, and
[`../docs/architecture.md`](../docs/architecture.md) all state it; nothing actually prevents the
edit. Changing where a generated tree lives means updating all five.

**Where this deliberately differs from `~/git/sibling`:**

- The five literal deny hooks (`deny-quotes`, `deny-globs`, `deny-escaped-whitespace`,
  `deny-sed-awk`, `deny-brace-quote`) are kept on top of the parser-based guards. The sixth,
  `deny-outside-paths`, is a user-level hook in `~/.claude/hooks/` and applies to every project. They are the stricter regime; the ht `awk:*` and `sed -n:*` allow rules are therefore left
  out of `settings.json`, since they would be inert.
- `.claude/` is tracked, so the staging guard refuses only the two local-only files, not the whole
  directory.
- Commit trailers follow the git log, `Co-Authored-By` included; ht's no-attribution rule is not
  adopted.
- The Stop hook nudges **once per session**, not on every stop: the pipeline's own edits keep the tree
  dirty and the log populated, so keyed on those alone it re-armed on every completion.
- The project tmp dir is derived, not hard-coded, because this configuration is shared.
- `guard-pr-merge.sh` denies the `merge-async` endpoint along with every other `gh api` merge. A PR
  that GitHub routes through its stacked-PR merge path therefore has to be merged by the user, or
  not stacked in the first place.
- No Storybook check: the PWA has no Storybook.

## Not covered here

The repository's own conventions — directory READMEs, the documentation division of labour, the
house style — are in [`../docs/README.md`](../docs/README.md), and the short version every session
loads is [`../CLAUDE.md`](../CLAUDE.md), whose **Shell rules** section is the one the agents cite.
