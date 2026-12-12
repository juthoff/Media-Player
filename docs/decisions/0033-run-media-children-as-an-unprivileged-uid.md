# 0033. Run the ffprobe and ffmpeg children as an unprivileged uid; the server stays root

## Status

Accepted, 2026-11-17, for
[#717](https://github.com/juthoff/Media-Player-archive/issues/717), a follow-up of
[#712](https://github.com/juthoff/Media-Player-archive/issues/712).

## Context

Everything in the add-on container ran as root. The one code here that parses
bytes nobody in this repository wrote is the ffmpeg family: `ffprobe` reads
every library file once per scan, and `ffmpeg` decodes a frame and converts
subtitles. Anyone who can write to the share can hand them a crafted file. A
decoder exploit would run as root in the container, where it could read
`/data/options.json` (the admin token) and `/data/stream-signing.key`, and
write to the index.

`/data` is created by the Supervisor, owned by root. The server's data-directory
checks ([#707](https://github.com/juthoff/Media-Player-archive/issues/707)) accept a
directory owned by root or by the server's own uid, and the signing key is
`0600`, owned by whoever runs the server.

## Decision

Only the children drop privileges. The server keeps running as root and starts
every child (`ffprobe`, `ffmpeg`, and the `internal/memlimit` trampoline in
front of them) through `SysProcAttr.Credential` as a fixed unprivileged account,
with no supplementary groups.

- The image creates `mediachild`, uid and gid `2001`, with no home and no shell.
- `options-to-config.jq` always sets `runtime.childUid` and `runtime.childGid` to
  `2001`. It is not an add-on option.
- `internal/media` takes the identity as `RunAs` on all three constructors and
  applies it to the construction self-checks as well, so an identity the server
  cannot switch to fails the boot rather than the first scan.
- The server warns at boot when it runs as root on linux with no child identity.

## Alternatives considered and rejected

- **Run the whole server as a non-root uid** (`run.sh` chowns `/data` and drops
  privileges before exec). The children would then share the server's uid, which
  owns the signing key and the index, so a decoder exploit would still read the
  key. It also means re-owning a Supervisor-created `/data` on every start.
- **Server and children each under their own non-root uid.** This isolates the
  most, but a non-root server cannot switch its children to another uid without
  keeping `CAP_SETUID` as an ambient capability, which is more machinery than the
  gain over this decision justifies on a single-purpose container.
- **Landlock or seccomp on the children.** Neither is reachable from the Go
  standard library without cgo or a new dependency, and both depend on the
  host's kernel.

## Consequences

- **Library files must be readable by the children's uids** (2001–2004, see
  below). The child gets the file as an
  open descriptor, but `ffmpeg` re-opens `/dev/fd/3`, and Linux checks that open
  against the inode's own mode for the child's uid. The probe checks that mode
  itself before it forks: a file that is not other-readable is reported against
  that file ("the file is not readable by the account the media tools run as"),
  its index entry is kept, and the rest of its root scans on (#780). Before that
  check, ffprobe's failed re-open read as an unusable descriptor, which stops
  the scan of the whole root (#324), so one `0600` file blocked a library.
  CIFS mounts default to `file_mode=0755`, so a Supervisor network-storage mount
  is readable unless its options say otherwise.
- The descriptor self-check stages its throwaway file `0644` when an identity is
  set, so it proves the same other-readable access a real probe needs.
- A non-root server configured with a child identity it is not already cannot
  boot: the self-checks fail with `EPERM`. That is the intended failure.
- `/data`, the #707 owner rule, the signing key and `run.sh` are unchanged.
- The children still read every library file and can still write to their
  standard output. What they lose is everything else root can reach.
- Every child shares uid 2001, so a process one exploited child forks could
  outlive it and ptrace or `pidfd_getfd` the next one. Each child therefore
  leads its own process group, and the server kills that whole group on
  cancellation and after a normal exit (#779). A descendant that calls `setsid` or
  `setpgid` leaves the group. To catch it, the server makes itself a child subreaper
  (`PR_SET_CHILD_SUBREAPER`, which needs no privilege), so that descendant is
  re-parented to the server when the child exits. After every run the server kills
  and reaps each child of its own that is not a live tracked media child (#962). A PID
  namespace and `cgroup.kill` were ruled out because the add-on has no `SYS_ADMIN`
  and no delegated cgroupfs. As a result, every child of the server must start
  through `internal/media`'s `runChild`. If the prctl fails, the server logs at ERROR
  and keeps the group kill alone.
- **One uid per concurrent child** (#1111). `runtime.childUidCount` (the add-on
  fixes it at 4) turns uid 2001 into the range 2001–2004. Every run, whether a
  probe, a thumbnail, a subtitle conversion or a self-check, leases one free uid
  from a single process-wide pool for its whole lifetime. When all four are in
  use, the next run waits, and stops waiting if its context is cancelled. Two
  children that run at once therefore never share a uid, so an exploited one
  cannot ptrace, signal or `pidfd_getfd` the other. All of them keep gid 2001.
  The probe judges a file's mode against every uid of the range, not the one it
  happened to lease (#1158), so a library file must be readable through the
  group or other bits. Owner bits for 2001 alone do not cover a run that leases
  2002–2004, and because leasing is lowest-free-first a verdict that followed
  the lease would pass such a file for a quiet scan, which always gets 2001,
  and refuse it under concurrency: a flaky scan report. The startup
  self-checks prove every uid of the range the same way (#1161): each runs once
  per uid, pinned to it, rather than leasing the lowest free uid and so only
  ever proving 2001. A host that cannot run a child as 2003, a user-namespace
  `uid_map` covering 2001 alone for one, then refuses to start naming 2003
  instead of failing mid-scan. The image creates no
  accounts for 2002–2004, because setuid needs none. The range must be
  dedicated to the children: the server refuses to boot when its own real,
  effective or saved uid is in it (#1170, #1207; kill(2) matches a target by
  its real or saved uid too), since a child leased that uid would run, and be killed
  by the kill below, as the server itself. The check lives in
  `cmd/mediaserver`, not in `config.Validate`, because only the process knows
  its uid.

  **Why four** (#1159). The count must be at least the peak number of
  concurrent children, or a run queues in the pool for a uid it does not need
  to wait for. Today that peak is two. One scan runs at a time and its roots
  run in turn; within a root the probe, thumbnail and subtitle-conversion
  stages run one after another, never together. The probe stage is the widest,
  at `defaultProbeConcurrency` = 2 (thumbnails and conversions run at
  `defaultThumbnailConcurrency` = 1), and the boot self-checks run one at a
  time before the scanner exists. Four is that peak plus two spare uids, so a
  uid quarantined by a failing kill (#1168) does not queue the next
  probe, even with a second one out. The number is not derived from anything
  else, such as the Pi 4's four cores. If a stage's concurrency is raised above
  four, or the stages start to overlap, the add-on's count has to rise with it.
- **Nothing outlives its uid's lease** (#1112). Before a leased uid goes back to
  the pool, a thread of the server itself becomes that uid and calls
  `kill(-1, SIGKILL)` (#1223; before it, a re-exec'd helper process did, and
  #1233 removed that helper's entry point, sentinel and test hooks). The
  thread is locked to its OS thread, switches with raw `setresgid` and
  `setresuid` on that thread alone, never `syscall.Setresuid`, which changes every
  thread, and is never unlocked, so Go ends it with the kill. The kernel signals every process of that uid in one
  call, so a `setsid` chain deeper than the sweep's pass bound, or a walker that
  forks faster than the sweep kills, is gone before the next run can lease the
  uid. A sweep then reaps what the kill re-parented. The uid change makes the
  process non-dumpable (restored afterwards), so a leftover cannot ptrace the
  thread, and there is no helper process to seize. One window is accepted: while
  the thread holds the uid, a leftover can `tgkill` that one thread, and SIGKILL
  to any thread ends the server, so an exploited child can at worst force a
  supervisor restart during one `kill(-1)` call. So can a process outside the
  server's pid namespace that shares the uid number, so the range must not
  collide with a uid used on the host or by another container. The thread
  clears the dumpable bit itself before it switches (the uid change would only
  do it under `fs.suid_dumpable=0`), drops its supplementary groups, and the bit
  is restored only once the thread has left `/proc`; kills run one at a time
  because the bit is process-wide. A thread that would be root,
  or that still holds any
  effective capability (`CapEff` in `/proc/self/status`, unreadable counting as
  held; #1169): a non-root server with ambient `CAP_SETUID`, `CAP_SETGID` or
  `CAP_KILL` would pass them across a non-root to non-root setuid and exec, and
  `kill(-1)` would then hit every process of the pid namespace. Both shipped
  deployments run as root, whose setuid drops every capability. The kill runs only for a
  leased range: with a single shared uid it would kill sibling runs. The range
  must therefore be dedicated to the children: a range covering a login account's
  uid would kill that user's processes after every run. A kill that cannot be
  made, such as from a server that is not root, is not success (#1168).
  Nor is a success taken at its word (#1205, from when a helper process could be
  ptraced or seized into a false zero exit): after the kill the server scans `/proc` for
  any live process holding the uid as its real, effective, saved or
  filesystem uid (a zombie leader whose other threads still run counts as
  live), polling for at most the sweep's 100 ms grace so a process the
  kill just made can leave `/proc`. A survivor, or a `/proc` that cannot be
  read, is a failed run like any other. So is every scan while `/proc` is
  mounted `hidepid=2` (invisible) or `hidepid=4` (ptraceable), which hide other
  uids' processes and would make every uid look clean (#1224): the server reads
  the option from the `/proc` mount in `/proc/self/mountinfo`, logs an ERROR at
  startup, and refuses to report any uid clean, so each one ends up quarantined
  until `/proc` is remounted. (`hidepid=1` only refuses the status reads, which
  already fail the scan.) The scan is bounded too (#1225): it reads `/proc` in
  batches rather than listing it whole, and gives up with an error, which is a
  failed run, once one second has passed since the release began checking, even
  in the middle of a pass, so a uid holding thousands of processes cannot hold a
  release for a whole listing. How many processes a child uid can hold is
  bounded as well (#1237): the `internal/memlimit` trampoline, already running
  as the pool uid, lowers its own `RLIMIT_NPROC` to 1024, soft and hard, before
  it execs `ffprobe` or `ffmpeg`, so the child and everything it forks stop at
  1024 tasks of that uid, threads included. The server cannot set it for the
  child: `prlimit` on a process that has dropped its uid needs
  `CAP_SYS_RESOURCE`, which a default root container lacks. A child started
  without the trampoline (no memory limit, a non-linux host, a trampoline that
  degraded) gets no cap, the same children that go without `no_new_privs`, and
  a child running as the server's own uid gets none either, since the limit
  counts every task of the real uid. With `childUidCount` 0 or 1 every child
  shares one uid and so one budget, and no release kill runs, so a leftover of
  an exploited child can hold most of the 1024. A later `ffmpeg` would then
  fail its first thread or fork with `EAGAIN` and exit as if refusing the file.
  So before lowering the cap, the trampoline counts the tasks other processes
  of its real uid hold in `/proc` (#1249). If fewer than 32 would be left for
  the target, it exits 72 without exec'ing. `memlimit.Failed` recognises that
  code, so a probe stops the scan root and an extraction is logged, both as
  facts about the machine, not about the file. A pool uid is proven empty
  before reuse and always passes. The count has one accepted gap (#1256): it
  cannot see a task `/proc` hides from it. `hidepid` gates on ptrace access,
  not on uid, so under `hidepid=1` or above a leftover of the trampoline's own
  uid that has made itself non-dumpable (`PR_SET_DUMPABLE` 0) is unlisted
  (`hidepid=2`, `4`) or unreadable (`hidepid=1`), and its tasks escape the
  count. Counting it another way is not possible from the trampoline: a
  non-dumpable process's `/proc/<pid>` is owned by root, so not even a stat
  attributes it to the uid, and refusing on every unreadable entry would refuse
  over root's and every other uid's processes too. So the trampoline then
  execs as it did before #1249, and a target that finds no room fails with
  `EAGAIN` and exits as if refusing the file. Nothing is worse than before
  the check, the default Docker `/proc` the add-on runs under carries no
  `hidepid`, and with more than one child uid the release scan already
  refuses to report any uid clean under `hidepid=2` or `4` (#1224). Release
  retries it up to three runs and
  then quarantines the uid with an ERROR log. A quarantined uid is never leased. A later lease that finds no other uid
  free runs the kill on it once more and takes it only if that run succeeds
  (#1206). That run is bounded by the lease's own context, so it ends with the
  caller's deadline, and a lease whose context is already done runs none. A
  quarantined uid is retried at most once per 30 seconds, counted from its last
  failed run, so a leftover that keeps defeating the kill costs one retry per
  uid per interval, not one per file of a scan. When every uid of the range is
  quarantined, or none is yet due, a lease fails at once with
  `ErrUIDRangeQuarantined` instead of waiting out its context, and a scan reads
  that as a fault of the machine and stops the root rather than filing one
  unreadable-file report per file. `cgroup.kill` was
  not chosen because the add-on has no delegated cgroupfs, and a pidfd cannot
  signal processes the server never had a pid for. Each sweep
  waits at most 100 ms for the orphans it killed and leaves one stuck in
  uninterruptible sleep to the next sweep, so a wedged mount cannot stall every
  later run (#1113).
