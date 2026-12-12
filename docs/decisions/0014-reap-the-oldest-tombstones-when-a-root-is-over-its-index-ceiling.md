# 0014. Reap the oldest tombstones when a root is over its index ceiling

## Status

Accepted 2026-10-28, for [#376](https://github.com/juthoff/Media-Player-archive/issues/376).
Extends [0011](0011-tombstone-and-reap-vanished-media-files.md), which stands: a
vanished file is still tombstoned rather than deleted, and still reaped once the
thirty-day window has passed. This record settles a second case in which that
window is cut short, after the one
[0013](0013-reap-a-tombstoned-slot-holder-when-a-present-file-claims-it.md)
settled.

## Context

`loadRoot` refuses to read a root's index once it holds more than
`maxIndexedFiles` rows or `maxIndexedBytes` bytes of relative path, returning
`errRootIndexTooLarge` before a single row is decoded. The two bounds are what
make the memory accounting in `maxWalkedFiles`' doc (`walk.go`) true rather than
assumed: that accounting prices `rootIndex` as one of the full copies a
saturated root holds at once, on the premise that what the index already has is
the same order of magnitude as what one walk visits.

`CountByLibrary` and `PathBytesByLibrary`, which measure the root against those
bounds, are deliberately unfiltered on `deleted_at`, because what they bound is
`ListByLibrary`'s read, and that read is unfiltered too. So a tombstone counts
against the ceiling exactly as a live row does, for as long as it is kept.

0011's Consequences named what follows and left it open as #376. A root whose
tombstones push it over either bound is refused on every scan, including the
scans that would otherwise resurrect or reap those tombstones, until
`ReapTombstoned`'s thirty-day cutoff catches up with enough of them. The scan
reaps by age before `loadRoot` runs, so the deadlock is not permanent, but it
lasts up to the whole retention window. Ordinary churn can get a large, active
library there: a reorganised folder tombstones every old path at once while the
new paths are indexed alongside them. So can anyone able to write to the share.

## Decision

**When a root is over either ceiling, `loadRoot` first reaps the oldest
tombstones under it, and only as many as it takes to bring the root within both
bounds. It never reaps a tombstone whose path this scan's walk found present. If
no such set fits, it reaps nothing and refuses the root as before.**

Concretely:

- `loadRoot` takes the scan's `walkResult` and measures the root once through
  `MediaFileRepo.MeasureByLibrary` (count and path bytes in one query). Within both bounds, nothing
  changes.
- Over either bound, it builds the set of paths the walk found present, from
  `walked.files` and `walked.retained`, and calls
  `MediaFileRepo.ReapOldestTombstonedToFit` with both bounds and a predicate that
  spares those paths. A retained path counts as present for the same reason
  `applyProbes` and `removeVanished` count it: the walk saw the entry even though
  it could not stat it.
- `ReapOldestTombstonedToFit` streams the root's tombstones in `(deleted_at, id)`
  order, skipping spared ones. It stops at the first prefix whose removal covers
  both the row excess and the byte excess. If every unspared tombstone together
  does not cover them, because the live rows alone exceed a bound or would
  together with the spared ones, it returns nothing to reap. The chosen rows are
  then deleted in chunks, each its own transaction, re-checking
  `deleted_at IS NOT NULL` so a row resurrected since it was chosen is left
  alone. The cascade is the one `ReapTombstoned` fires.
- After a reap that took anything, `loadRoot` logs at warn level that tombstoned
  files lost the rest of their retention window, and measures the root again.
  The recount, not the reap's own arithmetic, is what the refusal and the read
  are then bounded by.
- A root still over either bound after that is refused with
  `errRootIndexTooLarge`, as before. The sentinel's text and the sentence
  `rootFailure` serves for it are unchanged.

`ReapTombstoned` and its thirty-day window are unchanged for every root within
its ceilings, and for every tombstone the early reap does not need.

## Alternatives considered and rejected

- **Count only live rows against the ceiling.** The ceiling exists to bound what
  `ListByLibrary` decodes, and that read includes every tombstone. A live-only
  count would let a root's index reach about twice the ceiling, live rows up to
  the bound plus as many tombstones again, and the memory accounting in
  `maxWalkedFiles`' doc would no longer describe what the process actually
  holds.
- **Filter tombstones out of `ListByLibrary`.** The scan needs them. They are
  what a returning file is resurrected from, what `removeVanished` builds its
  `reapable` set from under 0013, what holds an episode slot `writeEpisodes` has
  to reason about, and what carries a title's image id forward through a
  resurrection. Hiding them would turn every returning file into a new title.
- **Reap every tombstone under the root once it is over.** That fits the bound
  just as well, but it throws away resurrection windows the bound does not need,
  which is exactly what 0011 exists to keep. Reaping the oldest first, and only
  as many as the excess, keeps the cost proportional to the overrun.
- **Reap even when that cannot make the root fit.** If the live rows alone, or
  live rows plus spared tombstones, are over a bound, the root is refused
  whatever is reaped. Reaping anyway would destroy resurrection windows for a
  scan that then does not run, and buy nothing.
- **Reap without sparing the walked paths.** On a mount that has just come back
  after a long absence, the oldest tombstones are exactly the files the walk has
  just found again. Reaping them would cost their identifiers and the progress
  recorded against them, and the same scan would then index them fresh and take
  the space straight back.
- **Make the ceiling, or the early reap, a setting.** The ceiling bounds an
  internal mechanism, the same as `mediaFileReapAfter`, `maxWalkedFiles` and
  `maxIndexedFiles`. A household has no principled way to choose a value for it.

## Consequences

- **An over-ceiling root's oldest unspared tombstones lose the rest of their
  window.** A file that comes back after its row was reaped early is indexed
  with fresh identifiers, and progress recorded against the old ones is
  orphaned. That is the cost 0011's reap already imposes, incurred sooner, and
  0013 set the precedent of incurring it early where something better than the
  window was available.
- **Someone able to write to the NAS share can push older tombstones out
  early.** Filling a root past its ceiling makes the next scan reap the
  household's oldest tombstones before their thirty days are up. Accepted:
  before this decision the same person could deny every scan of that root for
  thirty days. The reap takes only what the bound needs and never a walked path,
  and the warn-level log line names the early reap, so an operator can tell it
  apart from an ordinary age reap.
- **A root whose live rows alone exceed a bound is still refused, and keeps its
  tombstones.** Clearing whatever kept its walks truncated, or pruning its
  excess rows directly, is still the only way past `errRootIndexTooLarge`. What
  changes is that tombstones alone can no longer hold a root there.
- **Nothing in the contract, the schema or the migrations changes.** The ordered
  read of a root's tombstones is served by the existing partial index
  `media_file_tombstoned (library_id, deleted_at)` from
  [`0006_media_file_deleted_at.sql`](../../server/migrations/0006_media_file_deleted_at.sql).
- **Memory stays bounded by what is chosen.** The tombstones are streamed and
  only the chosen identifiers are held, never the root's whole backlog. The set
  of walked paths is built only for a root already over a bound.

## Corrections

Corrected 2026-11-11 for
[#562](https://github.com/juthoff/Media-Player-archive/issues/562). The decision above
stands: a tombstone counts against both ceilings exactly as a live row does, and
`loadRoot` reaps the oldest of them to fit. One statement of fact in it does not.

- **"`CountByLibrary` and `PathBytesByLibrary`, which measure the root against
  those bounds".** Both methods are gone. The root is measured only through
  `MediaFileRepo.MeasureByLibrary`
  ([`mediafile_repo.go`](../../server/internal/storage/mediafile_repo.go)),
  which returns the row count and the path bytes from one query and is just as
  unfiltered on `deleted_at`.
