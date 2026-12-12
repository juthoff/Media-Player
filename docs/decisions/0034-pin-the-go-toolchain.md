# 0034. Pin the Go toolchain to an exact patch release in `go.mod`

## Status

Accepted, 2026-11-23, for
[#22](https://github.com/juthoff/Media-Player-archive/issues/22).

## Context

When the monorepo was scaffolded (#1), `server/go.mod` declared `go 1.26` and
nothing else. That line sets the language version and the minimum Go release
that may build the module. It does not name a release, so every 1.26.x patch
satisfied it.

Every CI job (`test`, `addon-image`, `image`, and the `audit` workflow) sets Go
up with `actions/setup-go` and `go-version-file: server/go.mod`. With no
`toolchain` directive, setup-go reads the `go` line and installs the newest
1.26.x patch available on the day the job runs. The binary that ships to the
Raspberry Pi is cross-compiled in those jobs, so two builds of the same commit
a week apart could be compiled by different releases. A regression that a new
patch introduced would then show up without any commit to point at.

The pin was left out on purpose in #1. An exact patch makes the go command
download that toolchain on any machine that has an older one installed. That
was judged a convenience cost to settle before the first release, not at
scaffolding time.

Two properties of the `toolchain` directive shape the decision:

- **setup-go prefers it.** When `go.mod` carries a `toolchain` line,
  `go-version-file` installs exactly that release instead of resolving the `go`
  line to the newest patch. CI then builds with one known compiler.
- **For the go command it is a floor, not a ceiling.** Under the default
  `GOTOOLCHAIN=auto`, a local Go older than the named release downloads it and
  re-executes itself. A local Go that is newer, say a 1.27.x on a developer's
  Mac, keeps running as itself. The directive cannot force a newer local
  toolchain down to the pinned one.

## Decision

`server/go.mod` carries exactly one `toolchain goX.Y.Z` directive, naming a
released patch on the same `X.Y` line as its `go` directive. This record
deliberately does not name the current patch. The directive itself is the
pin, and a routine patch bump must not need a record change.

Moving the pin is a deliberate commit that changes that one line. A security
release of the 1.26 line is the usual reason. Raising the `go` directive to a
new minor moves the toolchain line with it.

`server/go_toolchain_test.go` enforces the shape. It requires exactly one
toolchain directive in full `goX.Y.Z` form, with no release candidate or beta
and no bare minor. Its `X.Y` must equal the `go` directive's, and this record
must exist. `make test` turns red if the line is dropped or drifts onto
another minor.

## Alternatives considered and rejected

- **Stay unpinned and record why.** It keeps the zero-download convenience
  and picks up security patches in CI automatically. CI and release builds are
  then never reproducible, and a compiler change can land with no commit
  behind it. The project wants the release artifact tied to a commit more than
  it wants the automatic upgrade.
- **Pin the version in the workflow files instead** (`go-version: 1.26.x` per
  job). It would scatter the version across four job definitions, and the
  local build would no longer read it from anywhere. The CI workflow already
  states that `go.mod` is the one place the Go version is pinned.
- **Also set `GOTOOLCHAIN=local` or `GOTOOLCHAIN=go1.26.x+path`.** That would
  make the pin exact on developer machines too, but it would make every
  contributor on a newer Go install the old one by hand, the convenience cost
  #1 wanted to avoid. Byte-identical local builds are not something this
  project needs: what ships is what CI builds.

## Consequences

- CI and the image builds compile with one named Go release until a commit
  changes it.
- A machine with an older 1.26.x downloads the pinned toolchain once, on its
  first Go command in `server/` (under `GOTOOLCHAIN=auto`, the default).
- A machine with a newer Go keeps using it. A local build is therefore not
  guaranteed to be byte-identical to CI's. The Makefile's `GO` override
  (`make GO=go1.26.11 build`) remains the way to reproduce CI exactly.
- Go security releases no longer reach CI on their own. Someone has to bump
  the line, and a stale pin is the price of reproducibility.
- The tool modules `server/golangci-lint.mod` and `server/govulncheck.mod`
  carry their own `go` lines and no `toolchain` line. The Makefile runs them
  with `go tool -modfile=…`, so locally they are not covered by this pin. In CI
  they still run under the release setup-go installed from this one.
