# 0009. Refuse to start rather than boot a doubtful index

## Status

Accepted incrementally between 2026-08-19 and 2026-08-20, and written up on the last of those days
for [#136](https://github.com/juthoff/Media-Player-archive/issues/136). Four fixes took it:
[`a9b54c7`](https://github.com/juthoff/Media-Player/commit/a9b54c7) refused a symbolic link at the
index ([#117](https://github.com/juthoff/Media-Player-archive/issues/117)),
[`3ef3ff8`](https://github.com/juthoff/Media-Player/commit/3ef3ff8) widened that to anything not an
ordinary file ([#124](https://github.com/juthoff/Media-Player-archive/issues/124)),
[`61788ee`](https://github.com/juthoff/Media-Player/commit/61788ee) added the rollback journal to
the names it walks ([#130](https://github.com/juthoff/Media-Player-archive/issues/130)), and
[`3265605`](https://github.com/juthoff/Media-Player/commit/3265605) added a second, different
trigger — the mode of the directory holding them
([#134](https://github.com/juthoff/Media-Player-archive/issues/134)).

Recorded because it stopped being one fix. A single gate is an implementation detail that belongs in
a doc comment; two independent mechanisms reversing the same stated policy is a rule, and a rule
needs somewhere that survives a rewrite of either comment. The second landed after #136 was filed,
which is why this record is scoped wider than the issue that asked for it.

Corrected 2026-08-24 for
[#170](https://github.com/juthoff/Media-Player-archive/issues/170): the decision stands, but two statements
of fact about the behaviour that motivated it do not — see **Corrections** at the end.

Extended 2026-10-28 by [0015](0015-seal-the-index-pools-once-open-has-filled-them.md) for
[#125](https://github.com/juthoff/Media-Player-archive/issues/125). This record stands; what 0015 settles is
that the window between the check and the driver's open, which **Consequences** accepts, is `Open`
itself rather than the life of the process.

## Context

This server is a Home Assistant add-on, and the supervisor restarts a container that exits. That
fact drives a rule stated across four packages, and three times in `internal/config` alone — in its
package comment and on both `Streaming.SigningKey` and `Admin.Token`:

> The add-on supervisor restarts a container that exits, so refusing to start over a missing
> variable would turn one unset value into a restart loop.

It is followed further than is comfortable. `config.Validate` deliberately does not check the
signing key's minimum length, because a check there would be a boot failure; the refusal is left to
the point of signing, so a key below the floor costs a household playback and not its server.
`cmd/mediaserver`'s `newProber` and `warnAboutConfiguration` decline to fail the boot for the same
reason, and the index file's own permission tightening warns and carries on when it cannot repair a
mode.

Against that, refusing to start is a departure that has to earn itself.

Before the type gate existed, a FIFO at `index.db-wal` this uid could open for writing was opened by
the driver, carried past, and unlinked on the way: `Open` returned a live handle over the populated
index behind it, and the plant was gone. Booting meant destroying the only evidence anything had
been planted. At the index itself it is worse — a symbolic link there is followed, and the
household's index is written into a file somebody else chose, on every boot from then on.

What makes that matter is that everything above `internal/storage` trusts what the index says,
including which filesystem root a library lives at and which device-token hashes are valid. Content
that arrived from somewhere else is not a degraded version of the truth. It is somebody else's
instructions, executed with this server's uid — a planted index is not merely a stale one.

The directory is the second trigger because the path gate reads file *type*, which a regular file at
`index.db-journal` passes — and SQLite plays a valid-looking rollback journal into the index on the
next start, then unlinks it. The gate cannot close that: an empty regular journal is what an unclean
shutdown on a shmem-less mount leaves behind, and it has to keep opening. Removing the ability to
put the file there is what closes it.

## Decision

**The line is not severity. It is whether continuing would mean acting on something this process
cannot vouch for.** Concretely, the server refuses to start when:

- Anything at `index.db` or the three names SQLite keeps beside it is not an ordinary file — a
  symbolic link, a named pipe, a directory, a socket, a device node — answering with a sentinel that
  says which of the two it was.
- The data directory is writable by group or other, decided on a mode read back from the filesystem
  and never on whether the `chmod` returned an error. That includes a directory whose mode this
  process cannot read through a descriptor at all: "unreadable" is itself a mode an attacker can
  pick, and `0333` blocks the read while leaving every one of these names plantable.

Everything else warns and continues, confined to its own half: a mode on the index *itself* that
this process cannot repair, a library root it cannot read, a missing admin token, a signing key
below the floor. Availability is what refusing spends, and that is exactly what the rule above
protects — so this is a trade rather than a cost nobody noticed.

## Alternatives considered and rejected

- **Warn and continue, as everything else here does.** What that did was boot by silently
  destroying a filesystem object this process had not created. A warning about a plant already
  deleted is not a control.
- **Self-heal: delete what was planted and carry on.** Not proposed at the time; recorded because
  it is the option a future reader reaches for first. It is the pre-fix behaviour restated as
  policy — a server deleting objects it did not create, at paths an operator may have used
  deliberately, is exercising an authority nobody gave it.
- **A setting to proceed anyway.** An escape hatch would be a setting whose only function is to
  reopen the hole, and the household that would reach for it after two failed boots is exactly the
  one that should not. `--data-dir` (`MEDIAPLAYER_DATA_DIR`) already provides the legitimate way
  out without a switch that disables a control.
- **Refusing on the wider directory mask.** What stops a start is group-or-other *write*, not the
  wider set the tightening pass clears. Refusing on the wider one would stop an ordinary root-owned
  `/data` at `0755` over bits that let a neighbour list filenames — and the `chmod` that would clear
  them answers `EPERM`, because the server does not own the directory. A loop with no exit, for
  something that was never plantable.
- **Refusing at the type gate for content, too.** Not implementable there: the gate reads an
  `lstat`, and a hot rollback journal and a harmless leftover differ only in their bytes. Refusing
  the name outright would turn one power cut into a server that never starts again.

## Consequences

- **A restart loop is possible, and that is the accepted cost.** Where the planted object cannot be
  removed or the directory's mode cannot be changed, the container exits and the supervisor restarts
  it, indefinitely. The way out needs no code and no flag — remove what was planted, `chmod
  g-w,o-w` the directory as its owner, or point `--data-dir` somewhere the server owns — and each
  refusal's message names the remedy that applies to it. The blast radius is bounded: an add-on
  `/data` is a supervisor-created volume and arrives root-owned at `0755`, which is not plantable
  whoever owns it, and a directory this process created cannot trip it either, because `MkdirAll`
  asks for `0750` and a umask only ever subtracts.
- **The message is printed rather than logged.** `cmd/mediaserver` writes it to stderr directly, so
  no configured log level or format can suppress the one thing that says what to do.
- **The directory is judged first**, so a host with both an unnarrowable directory and something
  planted in it is told about the directory. Clearing the plant while the directory stays open buys
  exactly one boot.
- **Content is still not checked, and the gate is not a guarantee.** File type is all the path gate
  reads, so a regular file planted at any of the four names passes it — the directory control is
  what makes that acceptable. The check and the driver's open are also two resolutions of one name,
  so what is left is a window rather than a certainty, narrower where the directory control holds
  and open where it cannot: against an attacker running as the server's own uid, or an NFSv4-style
  ACL granting write with no mode bit set.
- **Nothing enforces this mechanically.** No test says "a new failure mode must choose a side", and
  the next permission problem added to `internal/storage` will be a warning or a refusal according
  to whoever writes it. This is a convention, and review is the only gate on it — the same caveat
  [0008](0008-npm-workspaces.md) records of itself.

## Corrections

Corrected 2026-08-24 for
[#170](https://github.com/juthoff/Media-Player-archive/issues/170). The decision above stands, and is better
supported than this record states: refusing is still the right call, and the failure it avoids is
worse than the one described here. Two statements of fact about the pre-fix behaviour do not stand.
They were written from a measurement taken through a test that closed the handle it was given, which
is what actually removed the plant; [#153](https://github.com/juthoff/Media-Player-archive/issues/153)
re-measured it with that `Close` suppressed.

- **"A FIFO at `index.db-wal` this uid could open for writing was opened by the driver, carried
  past, and unlinked on the way: `Open` returned a live handle over the populated index behind it,
  and the plant was gone."** The plant was not gone. Against a database that already holds pages the
  FIFO is opened as the write-ahead log and *stands there* for the life of the handle: reads answer
  from the index behind it, every write fails `SQLITE_IOERR_WRITE` because a log frame goes out
  through `pwrite` and a pipe is not seekable, and the name is unlinked only when the last
  connection closes. The driver clears the name during the open in one case only — a database of
  zero length, since the page count is the file size rounded up. `indexPaths`' doc comment in
  [`storage.go`](../../server/internal/storage/storage.go) records the measurement and the
  conditions it was taken under.
- **"Booting meant destroying the only evidence anything had been planted" — and, in Alternatives,
  rejecting *Warn and continue* because "a warning about a plant already deleted is not a
  control".** The premise is false for the populated-index case, and the conclusion survives on
  stronger ground than the one given. An ungated boot does not delete the plant and then run; it
  comes up *on* the plant — a server that looks healthy, answers every read, cannot write a single
  page to its index, and destroys the evidence only on the way out. A scan would die on its first
  transaction. Because the process never exits, the add-on supervisor never restarts it, so the
  failure is silent and persistent rather than loud. That is a worse outcome to warn about than the
  one this record rejected the alternative over, not a lesser one.

Left standing deliberately: everything in **Decision**, **Consequences** and the remaining rejected
alternatives. What changed is the account of the behaviour that motivated the rule, not the rule.

Corrected 2026-11-24 for [#706](https://github.com/juthoff/Media-Player-archive/issues/706). The decision
stands; the gate now reads one more thing than **Consequences** says it does.

- **"File type is all the path gate reads."** No longer true. The gate also refuses an ordinary file
  at any of the four names whose owner is neither the server's uid nor root, with
  `ErrIndexForeignOwner`. That owner can widen the file and rewrite its pages whatever mode the
  server sets — the same reason [#138](https://github.com/juthoff/Media-Player-archive/issues/138) refuses a
  data directory with such an owner. It falls on this side of the line for the reason **Decision**
  gives: carrying on would mean acting on an index this process cannot vouch for. The cost is the
  one already accepted here, a restart loop, now also for an index restored under the wrong uid; its
  message names the `chown` that ends it. Content is still not checked.
