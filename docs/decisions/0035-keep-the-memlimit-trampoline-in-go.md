# 0035. Keep the memlimit trampoline in Go

## Status

Accepted, 2026-11-25, for
[#758](https://github.com/juthoff/Media-Player-archive/issues/758), a follow-up of
[#755](https://github.com/juthoff/Media-Player-archive/issues/755).

## Context

`internal/memlimit` bounds each `ffprobe` and `ffmpeg` child with an
`RLIMIT_AS` ceiling. Go's `os/exec` has no hook between fork and exec, so the
server starts a trampoline instead: `mediaserver` itself, re-executed with a
sentinel argv. The trampoline lowers its own limit, then execs the real child
(the package comment in `server/internal/memlimit/memlimit.go` explains why).

The trampoline inherits the server's own address-space limit, and it has to
boot the whole Go runtime under that limit before it can lower it. The runtime
reserves about 736 MiB of address space at start-up on linux/arm64. That
reservation is the boot floor. Every child start pays it a second time, so a
server that is serving and scanning needs 744 to 776 MiB, and the figure moves
between runs. Within about 64 MiB of the floor, a few boots in a hundred fail
in no fixed way (#755). The add-on README's "Sizing an address-space limit"
therefore recommends that an operator who limits the server sets no less than
1 GiB.

#758 asked whether a non-Go trampoline should apply the ceiling instead, so a
child's start no longer boots Go and the server limit could sit closer to its
own boot floor.

## Decision

The trampoline stays as it is: `mediaserver` re-executed, applying the ceiling
from Go.

- **There is almost nothing to gain.** The add-on sets no limit on the server,
  and the Supervisor offers none. The second boot only matters to an operator
  who adds a `LimitAS=` or `ulimit -v` by hand and wants it below 1 GiB. Such a
  limit bounds reservations, not use: the server holds about 20 MiB resident
  during a scan, and each child is bounded by its own ceiling either way. So a
  lower server limit saves no physical memory on the Pi.
- **Every replacement must be non-Go, and each one costs something real.** The
  736 MiB is the Go runtime's own reservation, not this program's, so a smaller
  Go helper would pay the same floor. The non-Go options are listed below, and
  each one has a concrete flaw.

## Alternatives considered and rejected

- **util-linux `prlimit --as=N -- <binary> …`.** `util-linux` is an essential
  package in Debian bookworm, which both images are based on, so this adds no
  dependency. It breaks `memlimit.Failed`'s contract, though. When `prlimit`
  cannot apply the limit, it exits `1`. That is also the status `ffprobe` exits
  with when it refuses a file, so a machine fault would be read as a verdict on
  that file. When the exec fails, `prlimit` exits `126` or `127`, not `71`. It
  also sets the limit as given, with no clamping, so the server would have to
  repeat `clampRequestedLimit` on its side, and the parent's `Getrlimit` would
  stand in for the child's.
- **A `sh` shim, `ulimit -v K; exec "$@"`.** It has the same exit-code problem.
  A non-interactive shell exits `126` or `127` on a failed `exec` before any
  `|| exit 71` can run. It also puts a shell and its quoting between the server
  and an argv that names attacker-supplied file paths.
- **A small static C helper.** It could keep `70`/`71` and clamp exactly as
  Dispatch does. But it is a second binary in an otherwise single-binary,
  no-cgo, single-toolchain repository ([0003](0003-write-the-server-in-go.md),
  [0034](0034-pin-the-go-toolchain.md)). It would need a C build stage in both
  `deploy/addon/Dockerfile` and `deploy/image/Dockerfile`, its own tests, and
  its own proof that the `mediachild` credential path
  ([0033](0033-run-media-children-as-an-unprivileged-uid.md)) and the
  `/proc/self/exe` upgrade safety still hold. That is a lot of machinery for a
  configuration the add-on does not ship.

## Consequences

- Every child start still boots one Go runtime under the server's limit, so the
  serve floor stays above the boot floor and keeps moving between runs. The
  1 GiB sizing advice in [`deploy/addon/README.md`](../../deploy/addon/README.md)
  stands, and is the documented answer for an operator who limits the server.
- `memlimit.Failed`'s `70`/`71` contract, `clampRequestedLimit` and the
  darwin path (unbounded, since darwin cannot set `RLIMIT_AS`) are unchanged.
- Revisit this decision if the add-on itself starts setting or exposing a
  server address-space limit below about 1 GiB, or if Go gains a way to set an
  rlimit between fork and exec through `SysProcAttr`. The second case would
  remove the need for a trampoline altogether.

## Corrections

- 2026-12-08 ([#1434](https://github.com/juthoff/Media-Player-archive/issues/1434)):
  both images moved from Debian bookworm to trixie. `util-linux` is still an
  essential package there (2.41.5), so the `prlimit` alternative above still
  adds no dependency, and the reasons it was rejected are unchanged.
