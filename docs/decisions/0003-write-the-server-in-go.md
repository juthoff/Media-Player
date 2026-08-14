# 0003. Write the server in Go, not TypeScript

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full. Constrained by
[0002](0002-run-as-a-home-assistant-add-on.md).

## Context

The web client is TypeScript, so writing the server in TypeScript too would put
the whole project in one language. Against that: the server has to arrive on the
Raspberry Pi as an add-on image for `linux/arm64`, and the deployment story is
the part of this project most likely to consume time that was meant for
features.

Two properties matter more than language uniformity here. The artifact should be
a single file with no runtime to install alongside it, and building it for arm64
from a developer machine should be one command rather than an emulated build.

Go gives both, with one caveat: cgo. The moment a dependency needs cgo, static
cross-compilation stops being free and a C toolchain enters the build. The
obvious offender is SQLite, whose canonical Go driver (`mattn/go-sqlite3`) is a
cgo binding. `modernc.org/sqlite` is a pure-Go translation of SQLite and avoids
it entirely.

## Decision

The server is written in Go and built with `CGO_ENABLED=0`. SQLite access goes
through `modernc.org/sqlite`. No dependency may reintroduce cgo.

## Alternatives considered and rejected

- **TypeScript on Node.** One language across the repo, but the add-on image
  then carries a Node runtime and a `node_modules` tree, and any native
  dependency has to be rebuilt per architecture. The deployment complexity this
  decision exists to avoid is exactly what it would add back.
- **Go with `mattn/go-sqlite3`.** The better-known driver, and faster, but cgo
  means an arm64 build needs a cross-compiling C toolchain. Neither the
  performance nor the maturity matters at this scale — the index is small and
  the query load is a handful of reads per page view.
- **Rust.** Cross-compiles well and would satisfy the same constraints. Rejected
  on familiarity: nothing in this project needs what Rust offers over Go, and
  the learning curve would be paid on every future change.

## Consequences

- `CGO_ENABLED=0` is set for every `go` invocation in the `Makefile`, so a cgo
  dependency fails at build time on a developer machine rather than at
  cross-compile time in CI.
- `make build-linux-arm64` cross-compiles the deployment target directly, with
  no Docker and no emulation.
- The server and the web client share no source code. What they share is the
  API contract — see [0007](0007-openapi-as-the-shared-contract.md).
- `modernc.org/sqlite` is slower than the cgo driver and has a smaller user
  base. Accepted: the index holds thousands of rows, not millions.
