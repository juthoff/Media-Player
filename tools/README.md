# Build tooling

The scripts `make` shells out to. Logic lives here rather than in Make recipes so it can use
`set -euo pipefail`, report a real exit status, and be tested — `server/generate_script_test.go`
runs `generate.sh` against a temporary tree with stubbed prerequisites.

## What's in here

| Path | Invoked by | |
|---|---|---|
| `generate.sh` | `make generate` | Rewrites both generated client trees from `contracts/openapi.yaml`. |
| `oapi-codegen.yaml` | `generate.sh` | Configuration for the Go generator. Hand-maintained, which is why it is here and not inside the tree it produces. |
| `check-binaries.sh` | `make test`, `make check-binaries` | Fails if a compiled artifact, or a base64 payload inside a text file, has been committed. |
| `check-generated.sh` | `make check-generated` (CI's `test` job) | Runs `generate.sh`, then fails if `git status` shows any change, addition or deletion under either generated tree. |
| `playback-check.sh` | `make test-playback` (CI's `playback` job) | Starts the development container on a generated clip and has headless Chrome play it (#902). Needs Docker and Chrome, so it is not part of `make test`. |

## How `playback-check.sh` works

It scripts [`deploy/README.md`](../deploy/README.md#playing-a-title-from-a-browser)'s walkthrough.
It builds the development image through compose. Then the image's own `ffmpeg` writes a
ten-second H.264/AAC clip, `Playback Check (2026).mp4`, into `bin/playback-library`, so the host
needs no ffmpeg. The script starts the container with a freshly generated admin token, where
`scan.onStartup` indexes the clip, and runs `npm -w web run test:playback`
([`web/e2e/README.md`](../web/e2e/README.md)), which pairs and watches the `<video>` play. An `EXIT`
trap prints the server's log when the run failed and always runs `down -v`.

Every `docker compose` call names the project `mediaplayer-playback`, so the teardown never removes
the `mediaplayer` volume of a developer's own compose run. The two runs share `127.0.0.1:8080`,
though, so the developer's must be stopped first. The token reaches compose and the test only
through the environment and is never printed. `server/playback_check_test.go` pins all of this, as
well as the target and the workspace script.

## How `check-generated.sh` works

It is the byte-for-byte half of the drift check; `server/generated_output_test.go` is the offline
half. It empties both trees first, because each generator overwrites only the file it names and
never prunes: without that, a stale or hand-added file committed inside a tree would survive.
Then it regenerates both trees in place, and asks `git status --porcelain --untracked-files=all`
about those two paths only. It uses `git status` rather than `git diff --exit-code` because a diff
of the working tree misses a file the generator newly writes, which starts out untracked. Exit `0`
means the trees match what is committed. Exit `1` means they differ, and the changed paths and the
diff go to stderr. A failing generator ends the check with the generator's own status, so a
missing `contracts/openapi.yaml` also ends it at `1`, with `generate.sh`'s message; a failing
`git` ends it non-zero too. Because it rewrites tracked files, it is not part of `make test`.
`server/check_generated_script_test.go` runs it in a throwaway repository beside a stub
`generate.sh`, and once beside the real one to pin the missing contract.

## How `generate.sh` works

It resolves the repository root from `${BASH_SOURCE[0]}` rather than `$PWD` and changes there
first, so it behaves identically however it was invoked.

Its exit contract, in full:

| Exit | Meaning |
|---|---|
| `0` | Both generators ran and rewrote their trees. |
| `1` | There is no `contracts/openapi.yaml` to generate from. The contract is committed, so its absence is a broken checkout. |
| `1` | A prerequisite is missing, or a generator failed. |

**All three prerequisites are checked before either generator runs.** `go`, `npm`, and
`node_modules/.bin/openapi-typescript` are probed up front and reported together. Discovering the
second one is missing after the first has already written would leave the Go types regenerated
against a contract the TypeScript types no longer match; a half-updated pair is worse than an
untouched one. The npm probe looks at the repository root because npm workspaces hoist
`packages/api-client`'s devDependency there.

Then two steps:

```sh
go tool -C server oapi-codegen -config tools/oapi-codegen.yaml -o server/internal/api/gen/gen.go contracts/openapi.yaml
npm run generate --workspace=@media-player/api-client --silent
```

Three details in the first line are load-bearing:

- **`go tool`** builds oapi-codegen from the version pinned by the `tool` directive in
  `server/go.mod`. Nothing is installed globally and no generator binary is vendored — which
  `check-binaries.sh` would reject anyway.
- **`-C server` must be in first position.** `cmd/go` only honours it there; written after the tool
  name it is passed through to oapi-codegen instead, which does not understand it.
- **`-o` is absolute**, because `-C` makes `server/` the working directory. This is also why
  `oapi-codegen.yaml` deliberately carries no `output:` key: a config value takes precedence over
  `-o`, and a repo-relative path there would resolve one level too deep.

The TypeScript half is delegated to the workspace's own `generate` script so the flags live next to
the dependency that implements them, and a developer can reproduce that half from
`packages/api-client` alone.

There is no Swift step, and there will not be one — see [`../ios/README.md`](../ios/README.md).

## How `oapi-codegen.yaml` works

`package: gen`, which must match the last path segment of `-o`. The settings that are not defaults:

| Setting | Why |
|---|---|
| `generate.models: true` | Types for every component schema, plus per-operation `Params` structs. |
| `generate.std-http-server: true` | A `ServerInterface` and a `net/http` mux using Go 1.22 method patterns. |
| `output-options.type-mapping`: `string`/`binary` → `[]byte` | The default is `openapi_types.File`, a multipart helper a non-strict server never constructs. |
| `output-options.struct-tags`: the `json` tag gets `,omitempty` on every optional property | Since v2.9.0 the default drops it from a property that is optional and `nullable: true`, which would send `"key": null` where the key used to be left out. The handler tests in `server/internal/api` pin the omission, and the web client reads several of those keys as absent-or-string (#1438). |
| `compatibility:` left empty | The contract wraps `$ref`s in a single-element `allOf` to attach descriptions. `old-merge-schemas` and `old-allof-sibling-merging` would turn those back into anonymous structs — `progress` would stop being a `*Progress`. |

**Not `strict-server`**, and that is the significant one. A strict server's typed response envelope
owns the `ResponseWriter`, and `streamMedia` needs the raw one to call `http.ServeContent` and to
emit 206, 416 and 304 itself. Non-strict also generates no response types, so the binary bodies cost
nothing.

## How `check-binaries.sh` works

Pipes `git ls-files -z` through `file --mime-type` and fails on
`application/x-{mach-binary,executable,pie-executable,sharedlib,object,dosexec,java-applet}`, the
archives and compressed streams `x-{archive,tar,xz,bzip2,7z-compressed,rar,lzma,compress,lz4,lzip}`,
`gzip`, `zip` and `zstd`, plus `wasm`. The type list is a host matrix rather than a guess: macOS
Mach-O, the Linux ELF forms and object files, Windows PE, compiled Java classes — and the archive and
compression types, because bundling the binary is the obvious way around a check that only looks for
binaries. A plain tarball holds NUL bytes, so the base64 pass never reads it; this list names it
for what it is. A newer `file(1)` (5.47, measured on Alpine) reports a PE as `vnd.microsoft.portable-executable`
and a RAR as `vnd.rar` where 5.41 (macOS) says `x-dosexec` and `x-rar`, so both spellings are
matched; the lzma, compress, lz4, lzip and Java class names are the same on both. Three wrappers in
that family carry their own name and are listed too: `x-lz4+json` (a Firefox mozlz4 frame),
`java-archive` (a zip written by `jar(1)`, which `file(1)` does not call `zip`) and `x-java-pack200`.
Zip containers that `file(1)` names after their document format are flagged on purpose (#852):
`epub+zip`, `vnd.oasis.opendocument.*`, StarOffice's `vnd.sun.xml.*`, the Office documents'
`vnd.openxmlformats-officedocument.*` and Visio's `vnd.ms-visio.drawing.main+xml`, all measured on
5.41, plus libmagic's APK name `vnd.android.package-archive` (5.41 calls the measured APK plain
`zip`). A zip can hide a native binary behind a `mimetype` first entry or an Office document's
layout. This also fails a real `.epub`, `.odt`, `.docx` or `.apk`. None
is tracked today, and one that has to be would need an exclusion in the script.

It hard-fails if `file(1)` is absent, and if `git`, `xargs` or `file(1)` exits non-zero partway
through the listing. A guard that cannot run must say so rather than succeed. Only `grep` finding no
match counts as a pass. A top-level path named `-` is handed to `file(1)` and `grep` as `./-`,
because both read stdin for a bare `-` operand even after `--`.

A binary pasted into a text file as base64 reports as `text/*`, so a second pass greps the tracked
text files (`grep -I`) for the two shapes such a payload takes: one long base64 run on a single line
(unwrapped), and several lines in one file that are nothing but wide base64 (wrapped, as GNU
`base64` and PEM print it), in the standard alphabet or in base64url (`-` and `_` for `+` and `/`),
each matched on its own (#868). Both thresholds were measured against the tree rather than guessed.
The numbers, the measurement behind them and what the check does not cover live in one place, the
comment block above the thresholds in `check-binaries.sh`, so a re-measurement edits only that.
A tracked symlink's own link text, which neither pass reads, goes through the same two shapes from
its index blob (`git cat-file` on the mode-120000 entry), dangling or not. The content passes never
follow a symlink, so one pointing at an absolute path or out of the repo with `../` cannot make
them read a host file the repo does not track (#850); a target that is tracked is scanned under its
own path. Every tracked path name goes through the same two shapes as well
(#841), matched over the whole path because `/` is itself in the base64 alphabet. A wide
run counts towards the wrapped shape wherever it sits in a path, so an extension or a hyphenated
directory cannot hide it. A base64url run stops at `/`, so it measures one component, and counts
towards the wrapped shape only when it mixes upper case, lower case and digits: the long kebab-case
ADR names in `docs/decisions` (four are 60 characters or more) would otherwise fail the tree on
their own. A payload chopped into runs too short for either shape is caught by what real names lack
(#869): paths holding an upper-case letter and a digit, as random base64 almost always does and no
tracked path does today, fail together once their base64 and base64url characters, `-` and `_`
included (#977), add up to 240 across the tree. The classes are judged over the whole path, not each
run (#880), so a `-`, `_` or `.` placed to keep every run from mixing all three does not hide a
payload. One spread so that no single
path holds both an upper-case letter and a digit still passes, and so does one written in an
alphabet that lacks either (lower-case hex, letters only); the script's comment block lists it with
the rest of what the check does not see.
`grep -I` skips any file holding a NUL byte, so the text passes cannot read it, and `file(1)` names
many such files with a type the MIME list leaves out: a text file with one NUL
(`application/octet-stream`), a UTF-16 copy (`text/plain`), a script with a zip or an executable
appended (`text/x-shellscript`), a zip whose `mimetype` entry names an unknown subtype. A last pass
therefore fails every tracked file holding a NUL byte, whatever `file(1)` calls it (#791). It
matches the NUL itself with `grep -a` rather than trusting `grep -I`, which looks for one only in its
first read buffer, so a payload appended after any amount of text is still caught (#967). There is
no allowlist: no such file is tracked today, and an image or font that has to be
would need an exclusion in the script. A binary the MIME pass flags is named by this pass as well.
Every pass reports all its offenders before the script exits 1. A `grep` that cannot read a tracked
file, or cannot run, fails the guard the same way a missing `file(1)` does.

**Contents come from the index, never the working tree.** The script first writes every stage-0
index entry into a private temporary directory with `git checkout-index -a`, removed on exit, and
runs `file(1)` and both `grep` passes there. A binary staged with `git add` and then deleted or
overwritten with text on disk still fails, and an unstaged edit is never what gets judged (#845).
A snapshot rather than one `git cat-file` per path, because `file(1)` and `grep` need real files
and the batch stays one process each. Unmerged entries are not in the snapshot; git refuses
a commit until they are resolved, which stages them. The symlink pass skips them for the same
reason, and the path-name pass judges an unmerged path once rather than once per conflict stage, so
a merge in progress cannot count one name three times towards the wrapped shape (#870).
Skip-worktree entries (a sparse checkout,
`git update-index --skip-worktree`) are written all the same, and in-tree `.gitattributes` are
switched off for the checkout (`GIT_ATTR_SOURCE` set to the empty tree, git 2.40 or later), so an
attribute such as `working-tree-encoding=UTF-16` cannot rewrite a blob into something `grep -I`
skips.

`server/check_binaries_script_test.go` runs the script in throwaway git repositories, one per
scenario, with the base64 fixtures generated at run time so the test file never trips the guard
itself.

It inspects the index, not history, so it catches the commit being made and not one already merged;
the script's comment block lists the other encodings and file kinds it does not see. The script runs
under `LC_ALL=C` so the character ranges are plain ASCII and an invalid UTF-8 byte never makes
`grep` skip a file, whatever locale the caller runs in.

## Design

**Generator versions are pinned where each toolchain can verify them**, never here — the `tool`
directive in `server/go.mod` for oapi-codegen, an exact `devDependencies` entry in
`packages/api-client/package.json` for openapi-typescript, and one in the root `package.json` for
TypeScript, which is pinned once for every workspace and hoisted. That keeps a generator
upgrade and a configuration change in separate, separately reviewable diffs, and it means each
toolchain enforces its own pin rather than trusting a shell script to.

**`make generate` requires `npm ci` first.** The script says so by name rather than failing
obscurely, because the TypeScript generator is a workspace devDependency and not something a build
script should be installing behind the developer's back.

## Not covered here

What the generators produce, and the rules the contract has to satisfy, are in
[`../contracts/README.md`](../contracts/README.md). The Make targets that call these scripts are
documented in the Makefile itself — `make` with no arguments lists them.
