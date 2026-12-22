# Working in this repository

A self-hosted media server: a Go service that indexes and range-serves a video library, and a React
PWA that plays it back. [`README.md`](README.md) is canonical for what it is and why it is shaped
that way; [`docs/architecture.md`](docs/architecture.md) is the map of what lives where.

Read the `README.md` of whichever directory you are working in before you change anything in it.
Each one covers that directory's purpose, mechanics and design.

## Documentation

**Every directory carries a `README.md`** covering its purpose, its mechanics and its design.
Creating a directory means writing its README in the same commit — not as a follow-up. The full
convention, its required sections and the exceptions to it are in
[`docs/README.md`](docs/README.md).

Code documentation is separate and stricter: every declaration is documented, exported and
unexported alike. That standard lives in [`.claude/agents/doc-author.md`](.claude/agents/doc-author.md).

## Generated code

`contracts/openapi.yaml` is the only place the API is defined. Two trees are generated from it,
committed, and **never hand-edited**:

- `server/internal/api/gen/`
- `packages/api-client/src/generated/`

Change an endpoint by editing the contract, running `make generate`, and committing the contract
and both regenerated trees together.

## Build

`make` with no arguments lists every target. Two toolchains, one entrypoint — no recipe ever changes
directory, so Go runs as `go -C server` and npm from the root with `--workspaces`.

`CGO_ENABLED=0` is forced for every Go invocation but one: the add-on ships a static `linux/arm64`
binary, so SQLite goes through `modernc.org/sqlite` and a cgo dependency must fail here rather than
at cross-compile time. `make test-race` is the sole exception, opting cgo back in on a host-only
basis so `go test -race` can run at all.

`make generate` needs `npm ci` to have run first — the TypeScript generator is a workspace
devDependency, not something the script installs.

## Shell rules

Every Bash command is checked by the hooks in `.claude/hooks/` before it runs. They exist because
`permissions.blockReadsOutsideWorkingDirectories` prompts on any command it cannot analyze, and
because quoted text is where inline programs hide. The rules, each enforced by a named hook:

- **No `cd`, `pushd`, `popd` or `env -C`/`--chdir`** (`block-cd.sh`). Use `go -C server`, `git -C`, `npm -w` and
  absolute paths.
- **No shell variables, assignments or loops** (`no-shell-variables.sh`): no `$NAME`, `${…}`,
  `NAME=value` in command position, `for`/`while`/`until`, `export`/`read`/`let`/`mapfile`.
  Literal paths and values, one call per item.
- **No inline code** (`block-inline-code.sh`): no `node -e`, `python -c`, `perl -e`, `bash -c`,
  `eval`, `source`, no interpreter reading its program from stdin, no `curl … | sh`. Code goes into
  a file under the project tmp dir with the Write tool and runs by its literal path.
- **No shapes that prompt** (`block-prompt-shapes.sh`): redirects and `tee` only to `/dev/null`
  or under the project tmp dir, no `find -exec`/`-delete`, no `nvm`, and the three below.
- **Heredoc delimiters are always quoted** (`block-prompt-shapes.sh`): `<<'EOF'`, never `<<EOF`
  or `<<-EOF`. The checker reports an unquoted body as undergoing expansion and prompts.
- **No `$?`** (`block-prompt-shapes.sh`): never `; echo exit=$?`. The checker reads it as a
  variable it cannot check; a non-zero exit status is already in the tool result.
- **No `git grep`** (`block-prompt-shapes.sh`): the checker cannot parse it. Search the tree with
  the Grep tool or `rg`; another ref is `git show origin/main:<path>` redirected into the session
  scratchpad, then the Grep tool on that file.
- **No anchored `rg`/`grep` patterns** (`block-prompt-shapes.sh`): a word starting with `^` or
  ending with `$` prompts (zsh reads `^` as a glob operator, the analyzer reads `$` as a
  variable). The Grep tool takes anchors.
- **A hook is exercised through its cases, never by hand** (`block-prompt-shapes.sh`): to see what
  a hook says about a command, add a line to `.claude/hooks/test/cases.jsonl` and run
  `make test-hooks`. Running a script under `.claude/hooks/` directly or as `bash <hook>` is
  refused; only `test/run-cases.sh` is a program to call.
- **No `/dev/fd/N` and no numbered input redirect** such as `3< file` (`block-prompt-shapes.sh`):
  the file goes on stdin with `< path` and is read as `pipe:0` or `-`.
- **`ffmpeg` is not on the allow list**, only `ffprobe`. A conversion probe is a Go test in
  `server/internal/media/` that shells out, run with `go -C server test`.
- **No quotes** (`deny-quotes.sh`): no `'` or `"` anywhere outside a heredoc body. A commit
  message is `git commit -F - <<'EOF'`, an issue body `--body-file - <<'EOF'`.
- **No globs** (`deny-globs.sh`): no `*`, `?` or `[`. Files are named literally; `grep -r`
  searches a directory; `rg -t go` narrows by type. `--include=.go` is not a stripped glob that
  still works — it matches only a file named `.go`, and `deny-bare-parens.sh` refuses it.
- **No bare parentheses** (`deny-bare-parens.sh`): `grep -e foo(` is a shell syntax error the read
  block prompts on. A paren in a pattern is `.` or `\(`.
- **No backslash-escaped whitespace** (`deny-escaped-whitespace.sh`): a space in a pattern is `.`,
  terms go in separate `-e` flags.
- **No `sed` or `awk`** (`deny-sed-awk.sh`): a line range is the Read tool with an offset, a
  replacement is the Edit tool. jq programs live in files under `.claude/jq/` and run as
  `jq -f <file>`; `--jq` is never used.
- **No paths outside the repository or the project tmp dir** (`tmp-dir-guard.sh`, and the
  user-level `~/.claude/hooks/deny-outside-paths.sh`): no `~`, no `..`, no `/tmp/x`, no `mktemp`.
  Module source is `go -C server doc <pkg>` or `go -C server list -m -json <mod>`. Two kinds of
  outside path pass, written absolute: the install directory of an installed, enabled plugin, so a
  plugin skill's own script runs by its absolute path, and a directory listed in
  `permissions.additionalDirectories` of the user or project settings.
- **No `{` followed by a quote**, heredoc bodies included (`deny-brace-quote.sh`): the analyzer
  does not exempt a `<<'EOF'` body. JSON is written to the session scratchpad with the Write tool
  and redirected in with `<`.
- **Only `.claude/bin/gh`** (`require-gh-shim.sh`): a bare `gh` runs as the active account, which
  may not see this private repo and answers its 404 with exit 0. The shim pins the owner of
  `origin`. `gh auth …` is the one call that stays bare.
- **Credential paths are never read** (`block-sensitive-paths.sh`): the globs in `.rgignore` —
  the same set `.gitignore`, the Read deny list and `guard-local-only-staging.sh` know — are
  refused on the command line, and `rg --no-ignore` is refused with them.
- **Data files under a `scripts/` folder are never opened** (`block-scripts-data-reads.sh`);
  only code and `.md` there are.

**Temporary files** live only in the session scratchpad Claude Code names in the environment,
`/private/tmp/claude-<uid>/s/<id>/scratchpad`, or in a subdirectory of this repo's project tmp dir,
`/private/tmp/claude-<uid>/<project dir with / as ->` (alias under `/tmp/`), listed in
`.claude/tmp-subdirs.allow`. The scratchpad needs no listing: a Write there is allowed and a
redirect or `tee` into it passes `tmp-dir-guard.sh` silently. A write anywhere else in the project
tmp dir is denied, with those two places as the reason, rather than prompting. A new subdirectory is named in the plan first and then
added to that file; the edit is the approval. Scratch scripts written in either place may not contain loops or path
variables (`scratch-script-guard.sh`); a `tsc`/`tsx` run on listed paths is pre-approved
(`allow-scratch-ts.sh`).

`make test-hooks` runs every case in `.claude/hooks/test/cases.jsonl` through its hook, then lints
the hook sources so no deny message recommends an unquoted heredoc; a hook change adds a case
first. A prompt that contradicts a hook's own header or `.claude/README.md` is a hook bug, not a
request for approval: add the failing case, fix the hook, rerun. Where the repo hooks accept a
shape and Claude Code's analyzer still prompts on it, the analyzer wins and the hook is tightened
to deny the shape with its replacement as the reason.

## Skills, agents and hooks

The issue workflows are skills under `.claude/skills/`: `/next-issue`, `/finish-issue`,
`/ship-issue`, `/next-milestone-issue`, `/next-server-issue`, `/next-frontend-issue`,
`/next-refactor-issue`, and `/tdd`,
which every one of them calls to implement. **Work is test-first**: `/tdd` dispatches
`test-author` in RED mode, the tests must fail for the right reason, then the smallest green change,
then refactor, then `make test` and `make build`. Path-scoped conventions load from
`.claude/rules/` when a matching file is in play.

Read-only agents (`go-best-practices`, `typescript-best-practices`, `security-review`) may run in
parallel in one message. **An agent that writes always runs alone**, after the previous one has
returned. Follow-ups are GitHub issues, filed by `followup-tracker` as sub-issues of the issue being
worked, each with a milestone. Merges to `main` go through `guard-pr-merge.sh`: red or pending checks
are refused, `--auto` and `--admin` are refused, a green merge still asks every time.

There is no Stop hook: reviewing a change is the job of the skill that made it, so no hook's
reviewers race a skill's agent sequence. The whole configuration is described in
[`.claude/README.md`](.claude/README.md).

## Status

The library is indexed, served, playable and behind a credential, and CI
(`.github/workflows/ci.yml`) runs `make test` and, in a job beside it, `make test-race` on every
push and pull request. On top of the build tooling, the contract, the two generated trees and the docs, `server/` reads its configuration, migrates a
SQLite index and answers the contract's metadata operations; `config/`, `library/`, `storage/`,
`api/`, `scanner/`, `streaming/` and `auth/` are real, `media/` probes a file with `ffprobe` and
rules on whether it can be direct-played and grabs the frame a scan caches as that title's
thumbnail and composes a season's poster file (`poster.jpg` in its folder, `season01-poster.jpg` in
the series') into the 16:9 cover a scan stores on the season (ADR 0043), and a series' own
(`poster`, `folder` or `cover` in its folder) into the series' image (ADR 0044), or its first season's poster where it has none, ahead of which `api/` shows the cover of the season the household is in (ADR 0045), and each poster a second time into the 2:3 portrait a series' `posterImageId` names (ADR 0046), and a film's own poster (`<name>-poster` beside it, or `poster`, `folder` or `cover` in a folder that holds no other film) into the portrait alone, which a movie's `posterImageId` names (ADR 0047), or, for a film with no poster file, the cover art its MP4 or M4V carries, at the stream the probe recorded (#111), and reads the plot and genres out of a Kodi-style `.nfo` sidecar, which a scan stores as
the title's description (ADR 0016) and, failing a `©gen` tag, its genres (ADR 0023), and opens, without
reading, the `.srt`, `.vtt` and `.ass` files beside a video, which a scan records as that file's
subtitle tracks (#606), and `naming/` turns paths into titles, seasons and episode numbers. `streaming/` signs
expiring stream URLs and range-serves the files behind them. `auth/` runs the device-token pairing
lifecycle the contract specifies — two codes, an approval behind the admin token, one issuance,
and revocation — and stores every token and code as a hash; `api/` refuses any request that does
not carry what its route requires, with five operations deliberately exempt. A scan caches one
frame per title on the server's own disk, under a name derived from the file, so a rescan of a
library nothing has touched regenerates none of them and a clean scan of every root sweeps the
frames nothing points at any more. `getImage` serves those cached frames back, unauthenticated per
ADR 0010's settled auth question — the content-addressed id itself is the capability — `webui/`
embeds the bundle `make build` copies from `web/dist`, which `api/` serves unauthenticated from its
fallback route, outside the contract (ADR 0031), and `web/src` (React 18, Vite, Vitest) is the
streaming client ADR 0036 describes: a dark, violet-accented app behind the device pairing screen,
with a top bar over hash routes, a home page of a billboard, a 16:9 Continue watching row and rows of portrait covers showing each title's poster, a movie's or a series', or its frame where it has none (ADR 0047), Movies and
Series grids filtered by genre, search, and a title detail with Resume or Start over and, for a
series, its seasons and episodes. It plays the title a `#/play/{type}/{id}` hash names under its own
controls, fetching the stream URL with the device token it keeps in `localStorage` (ADR 0026) and
renewing the URL once it expires, offers subtitles and, in Safari, audio tracks in a panel that
remembers the viewer's language, records progress so a title resumes where it stopped, and counts
down to the next episode at the end. Every URL it builds resolves against the directory the page
was served from, so it also works behind Home Assistant Ingress (ADR 0032), where the server
authorises it by the Home Assistant identity and it neither pairs nor keeps a device token (#1583). The directory READMEs
describe what each path is *for*, which is not always what it currently contains.
