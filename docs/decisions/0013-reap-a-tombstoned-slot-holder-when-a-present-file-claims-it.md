# 0013. Reap a tombstoned slot holder when a present file claims its slot

## Status

Accepted 2026-10-28, for [#375](https://github.com/juthoff/Media-Player-archive/issues/375).
Extends [0011](0011-tombstone-and-reap-vanished-media-files.md), which stands: a
vanished file is still tombstoned rather than deleted, and still reaped once the
thirty-day window has passed. This record settles the one case in which that
window is cut short.

## Context

0011 replaced the removal pass's `DELETE` with a tombstone so that a file on a
mount that is merely offline keeps its identifier and the progress recorded
against it. The cascade from `media_file` onto the episode that played from it
fires only on a real `DELETE`, so a tombstoned file's episode row stays where it
was — and with it the season's `episode_number_unique (season_id,
episode_number)` slot.

0011's Consequences named the cost and left it open as #375. A file renamed or
moved within its season while keeping its episode number is, to a scan, one
path gone and one path new. The old path's row is tombstoned; the new path
parses to the same number and claims the same slot; the slot is held by the
old episode row; and `writeEpisodes` reports the new file
`ReasonEpisodeSlotHeld`. That lasted until `MediaFileRepo.ReapTombstoned` took
the old row thirty days later. A household that tidied a file name saw the
episode vanish from the library for a month. Before 0011 the same rename
resolved within the scan that saw both halves of it.

The retention window exists to protect a file that might come back. In this
case there is something better than a promise that it might: a file the walk
found present, wanting the slot now.

## Decision

**When a file this scan found present stalls on a slot whose holder is a
tombstoned file that a complete walk confirmed gone, the scanner reaps that
holder immediately and retries the write.**

Concretely:

- `removeVanished` returns a third result, `reapable`: the identifiers of every
  row it tombstoned this scan, plus every row an earlier scan tombstoned whose
  path is still absent. It never names a present row, a row under a skipped
  subtree, or a row the series plan holds for a lookalike collision. It is nil
  on error, and `scanRoot` leaves it nil for a root whose removal pass it skips
  — a truncated walk, or an exhausted pruned-byte budget — so nothing the walk
  did not confirm gone is ever eligible.
- `scanRoot` threads `reapable` through `reconcileSeries` into each
  `writeEpisodes` call. The removal pass already ran before the titles are
  written; this fix depends on that order, since without the pass there is no
  `reapable` to consult.
- `writeEpisodes` reaps at the stall: the first pass in which every queued row
  is blocked, after an ascending pass. It looks up the pre-write holder of each
  blocked slot, keeps those whose file `reapable` names, deletes them through
  `MediaFileRepo.ReapTombstonedIDs`, and retries. The cascade takes the
  tombstoned episode rows and frees their slots. A file that is still blocked
  afterwards is reported exactly as before.
- `ReapTombstonedIDs` deletes only named rows still tombstoned under the named
  library, whatever their age. A row resurrected between the decision and the
  delete is left alone.
- The reap runs at most once per `writeEpisodes` call. Every later stall
  returns as it always did, so the loop's termination argument is unchanged.

`ReapTombstoned` and its thirty-day window are unchanged for every tombstoned
row nothing claims.

## Alternatives considered and rejected

- **A partial unique index that ignores tombstoned rows.** The slot constraint
  is on `episode`, but whether a row is tombstoned is recorded on `media_file`.
  A SQLite partial index's `WHERE` clause may reference only columns of the
  table being indexed — no subquery, no other table — and `episode` has no
  `deleted_at` of its own. The index cannot express "unique among live rows".
- **Denormalise a `deleted_at` onto `episode`.** That would make the partial
  index possible, but every tombstone, resurrection and `ClearTombstones` would
  then have to write two tables in step, and a drift between them would let two
  live episodes share a slot or hide a live one. It also changes the schema and
  every read path's filter for one write-path collision. Rejected as far more
  surface than the problem.
- **Reap every reapable row before the first write pass.** Simpler, but it
  would reap rows nothing is claiming and throw away the resurrection window
  for every file a complete walk misses, which is exactly the case 0011 exists
  to protect: a subfolder briefly unreadable on the share during an otherwise
  complete walk. Waiting for the stall limits the early reap to a holder that a
  present file actually needs out of the way.
- **Reap on the database's own guard alone.** `ReapTombstonedIDs` refuses a row
  that is not tombstoned, and an implementation could reap every tombstoned
  holder of a blocked slot on that basis without `reapable`. But a tombstone
  only says an *earlier* scan missed the file. On a truncated walk, or for a
  row under a subtree this walk skipped, nothing says the file is still
  missing, and reaping there would destroy a row this scan has no evidence
  against. `reapable` carries this walk's own confirmation.

## Consequences

- **A file renamed while keeping its number loses its resurrection window, and
  its progress, at once.** The old row is reaped in the scan that sees the
  rename, and progress recorded against the old episode identifier is orphaned
  exactly as `ReapTombstoned` orphans it — see `ProgressRepo`'s doc on why
  `item_id` carries no foreign key. For this case that is the behaviour before
  0011, restored. Renaming the file back afterwards does not recover anything:
  the old row is gone, so the file is indexed with a new identifier.
- **A reaped row's cached frame can outlive it by one scan.** `protectSurvivors`
  runs before the titles are written, so a frame it already spared from this
  scan's sweep, for a row an earlier scan tombstoned, stays spared when that row
  is reaped later in the same scan. The next scan's sweep finds nothing naming
  it and releases it.
- **The thirty-day grace is gone for one more case, and someone can cause it.**
  A person able to write to the NAS share who drops a file with the same episode
  number while the original is temporarily absent, during a walk that completes,
  triggers the early reap of the original's row. That is no new capability —
  someone who can write to the share can already delete the media — but 0011's
  grace period no longer covers that case. The same holds without anyone
  intending it: a subfolder lost to a transient SMB failure during a walk that
  is still counted complete, alongside a present same-numbered file, reaps the
  lost file's row.
- **A tombstoned holder that this scan did not confirm still holds its slot.**
  Under a skipped subtree, or on a root whose removal pass was skipped, the
  blocked file is still reported `ReasonEpisodeSlotHeld` until a complete walk
  confirms the holder gone or `ReapTombstoned` takes it.
- **Nothing in the contract, the schema or the scan report's shape changes.**
  The early reap is logged at info level, as `ReapTombstoned` is.
