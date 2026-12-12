# 0011. Tombstone a vanished file and reap it after 30 days, rather than deleting it immediately

## Status

Accepted 2026-09-07, for [#98](https://github.com/juthoff/Media-Player-archive/issues/98).
Extended 2026-10-28 by [0013](0013-reap-a-tombstoned-slot-holder-when-a-present-file-claims-it.md)
for [#375](https://github.com/juthoff/Media-Player-archive/issues/375): a tombstoned file a complete walk
confirmed gone is reaped at once when a present file claims its episode slot, closing the
thirty-day collision this record's Consequences describe.
Extended 2026-10-28 by [0014](0014-reap-the-oldest-tombstones-when-a-root-is-over-its-index-ceiling.md)
for [#376](https://github.com/juthoff/Media-Player-archive/issues/376): a root over its index ceiling first
reaps just enough of its oldest tombstones to fit, sparing any this scan's walk found present, so
tombstones alone no longer hold a root refused for the length of the window.

## Context

Until this decision, a file the walk stopped finding was deleted from `media_file` the moment a
scan noticed: `removeVanished` issued `DELETE FROM media_file WHERE id IN (...)`, and `0001`'s
`ON DELETE CASCADE` removed the movie or episode that played from it in the same statement.

That is destructive in a way nothing downstream can tell apart from a deliberate removal. This
project's own [`0006`](0006-lan-only-plain-http.md) accepts a NAS a household controls the
uptime of, and `removeVanished`'s own doc already argues at length that an *incomplete* walk —
truncated, or over budget — must not be read as evidence of deletion, for exactly this reason. A
*complete* walk that simply does not find a file because the mount holding it is offline for a
firmware update, a house move, or a two-week holiday is the identical problem one level up: the
walk finished, and it is still wrong to conclude the file is gone.

`library.NewID` mints every identifier from `crypto/rand`, unrelated to the file's path
(`server/internal/library/id.go`), so a fresh `INSERT` after a `DELETE` gets a fresh, unrelated
identifier. `progress.item_id` — deliberately carrying no foreign key, per `0001`'s own comment on
that table — then names a row that no longer exists and never will again: `ListContinueWatching`'s
join silently drops it, and the position a household paused at is unrecoverable, not merely hidden.
`(library_id, relative_path)` was already documented as the natural key that keeps an identifier
stable *across a re-probe*; it did nothing to keep one stable across a delete-then-reinsert, because
nothing was left at that key for the next scan to find.

## Decision

**A file the walk stops finding is tombstoned, not deleted, and is only actually removed once a
retention window has passed with nobody bringing it back.**

Concretely:

- `media_file` gains a nullable `deleted_at` column
  ([`0006_media_file_deleted_at.sql`](../../server/migrations/0006_media_file_deleted_at.sql)).
  Null means live. Set means "not currently found", not "deleted on the mount" — the scanner
  cannot observe the second, only the first.
- `removeVanished` writes `deleted_at` (`MediaFileRepo.TombstoneMany`) instead of issuing a
  `DELETE`. `ON DELETE CASCADE` only fires on a real `DELETE`, so the movie or episode that played
  from the file is untouched by this: its own identifier, and therefore `progress.item_id`, never
  moves.
- `MediaFileRepo.Upsert`'s existing lookup by `(library_id, relative_path)` was already
  unconditional on `deleted_at`. Once the column exists, the same lookup that already reuses an
  identifier across a re-probe reuses one across a tombstone-and-return: the row is found, its
  `deleted_at` is cleared, its other fields are refreshed, and its identifier and `created_at`
  survive unchanged — for a file whose size or modification time changed enough to need a fresh
  probe. A file that comes back byte-for-byte identical needs no probe at all, so nothing ever
  calls `Upsert` for it; `MediaFileRepo.ClearTombstones`, called by the scanner for exactly that
  residue once its own probe-or-no-probe pass has finished, is what resurrects that case without
  forcing a needless re-probe over SMB.
- Every read path a household can reach — `MovieRepo.Get`/`List`, `EpisodeRepo.Get`/
  `ListBySeason`/`ListBySeries`, `SeasonRepo.ListBySeries`, `SeriesRepo.Get`/`List`, their
  season/episode counts, and `ProgressRepo.ListContinueWatching` — now excludes a season or series
  with episode rows and every one of them tombstoned, so nothing about this is visible from
  outside: a vanished file's title disappears exactly as it did before this decision, and reappears
  exactly the same way. Not a bare "has a live episode" filter: a season or series with no episode
  row at all — a folder a household created and has not filled yet — is a real, older case than
  #98 and must keep showing exactly as it always did; the filter is `NOT EXISTS (any episode row)
  OR EXISTS (a live one)`, and getting that distinction wrong reintroduces a regression a test in
  this branch already caught once. `SeasonRepo.DeleteEmptyForLibrary`/
  `SeriesRepo.DeleteEmptyForLibrary` deliberately
  keep their original, un-tombstone-aware definition of empty — see that method's own doc for why a
  season or series must not be pruned merely because everything under it is tombstoned, only once
  it is genuinely gone. The scanner's own snapshot passes
  (`MovieRepo.ListIncludingTombstoned`, `EpisodeRepo.ListByLibraryIncludingTombstoned`,
  `SeriesRepo.ListIncludingTombstoned`,
  `MediaFileRepo.ListByLibrary`/`GetByLocation`) stay unfiltered, because they are what decides
  whether to resurrect a row in the first place.
- `MediaFileRepo.ReapTombstoned` permanently deletes a tombstoned row once `deleted_at` is older
  than `mediaFileReapAfter` (`server/internal/scanner/reconcile.go`), firing the cascade
  `TombstoneMany` deliberately deferred. **Thirty days.** Long enough to absorb the offline
  scenarios above without asking an operator to reason about a setting; short enough that a title
  genuinely gone stops occupying a row, and stops counting toward `maxIndexedFiles`
  (`server/internal/scanner/reconcile.go`), within a bounded and legible time. An unexported
  constant, matching `maxWalkedFiles`/`maxIndexedFiles`'s own precedent, not a `config`-surfaced
  field: it bounds an internal mechanism, not a choice this project asks a household to make.
  Reaping runs once per library per scan, ahead of the read that would otherwise be bounded by
  what it is meant to relieve: `loadRoot`'s own row-count ceiling (`maxIndexedFiles`) counts a
  tombstoned row the same as a live one, since it has to size the read that is about to decode
  every row including tombstoned ones, so a root that accumulated enough tombstones to cross that
  ceiling would refuse the very scan whose reap pass would bring it back under it. Reaping does
  not need this scan's own walk to have gone well to be safe, unlike tombstoning: it acts only on
  a `deleted_at` some earlier, already-vetted scan committed, and whether *this* walk is complete
  says nothing about whether a row tombstoned a month ago is still owed a resurrection window. A
  file this same scan is about to find present, whose tombstone happens to be old enough to reap,
  is reaped and then indexed as new rather than resurrected — the accepted cost of the window
  closing, not a bug in when reaping runs.

Reaping a row is not a new cost. It is the same cascade, and the same orphaned-progress outcome,
that every vanished file already produced before this decision — only deferred by up to thirty
days rather than incurred the instant a scan first notices the file is gone.

## Alternatives considered and rejected

- **Keep deleting immediately, and accept the orphaned progress as a known limitation.** This is
  the behaviour before this decision, and the one #98 was filed against: a NAS reboot or a
  maintenance window that outlasts one scan permanently loses the position a household paused a
  title at, for a file that was never actually deleted. The cost is small per incident and
  systematic — every offline mount pays it, not only a genuine deletion.
- **A partial unique index, allowing a tombstoned row and a fresh row to coexist at one
  `(library_id, relative_path)`.** Rejected because nothing in this codebase would ever create the
  second row: the scanner is the only writer of `media_file`, and both `Upsert` and `UpsertMany`
  route through the single by-location lookup that already finds and reuses a tombstoned row
  unconditionally. Loosening the index would permit exactly the double-indexed-path condition
  `0001`'s own comment on `media_file_location_unique` exists to prevent, in exchange for guarding
  a write this package cannot issue.
- **A boolean `is_deleted` flag instead of a nullable `deleted_at` timestamp.** Rejected because
  the reaping policy is inherently age-based — "untouched for thirty days" — which a bare boolean
  cannot express without a second column carrying the same information a single nullable timestamp
  already does. `probed_at` is the same shape in the same table for the same reason: null
  distinguishes "never" from "yes, and here is when."
- **A configurable retention window.** Rejected on this project's own standing preference for a
  reasoned constant over a setting a household has no principled way to choose a value for — the
  same reasoning `maxWalkedFiles`, `maxIndexedFiles` and `maxPrunedBytes` already rest on.
- **Reap on a schedule independent of scanning (a cron-like background pass).** Rejected: this
  codebase has no periodic mechanism anywhere outside a scan itself, and introducing one for this
  single caller would be new infrastructure with its own failure modes, for a policy that a scan
  already running once per library covers exactly as often as it needs to.
- **Surface a reaped-count field on the contract's `ScanStatus`.** Rejected for now: `ScanStatus`
  is a shared, cross-client artifact under [`0007`](0007-openapi-as-the-shared-contract.md), and
  adding a field there is a contract change with its own review surface that issue #98's "Done
  when" does not ask for. Reaping is logged at info level instead. Worth revisiting if operators
  turn out to want reaping visible in the scan report itself.

## Consequences

- **Every read path a household can reach now joins through `media_file`'s tombstone state**,
  where before the cascade made that unnecessary. `MovieRepo`/`EpisodeRepo` gained a filtered and
  an unfiltered method pair; `SeasonRepo`/`SeriesRepo`'s episode counts and empty-season pruning
  now read "live episode" rather than "episode row exists"; `ProgressRepo.ListContinueWatching`
  gained a fourth join. Getting the filtered-vs-unfiltered choice wrong at a call site is now a
  real way to introduce a bug — the scanner's own snapshot reads must stay unfiltered, or a
  resurrection would silently be treated as a brand-new title and lose its carried-forward
  thumbnail.
- **A tombstoned row can outlive its file by up to thirty days.** During that window it still
  counts toward `maxIndexedFiles`, still occupies a row on the Pi's SD card, and its cached
  thumbnail (owned by `movie`/`episode.image_id`, which tombstoning does not touch) is not yet
  eligible for the sweep that reclaims a thumbnail nothing points at any more. That last point is
  a genuine, if minor, behaviour change this decision does not fully close — tracked as
  [#374](https://github.com/juthoff/Media-Player-archive/issues/374) rather than solved here, since it
  costs disk space rather than correctness. *Since closed:* #374 made `ImageRepo.ReferencedIDs`
  count only titles whose file is live and kept the scanner from re-sparing a tombstoned file's
  frame, so the frame — and the `getImage` id naming it — goes with the first sweep after the
  tombstone; a file that comes back costs one extraction, and its title shows no picture until
  that extraction succeeds (a deployment without ffmpeg never gets it back).
- **`removeVanished`'s own accounting changed.** A file already tombstoned and still absent is no
  longer counted into `removed` on a later scan — doing so would re-stamp its series as changed
  and re-inflate `summary.FilesRemoved` on every scan of a mount that is simply still offline. It
  is treated as a survivor instead, alongside a row under a skipped subtree.
- **Nothing in the contract or the API surface changed.** A vanished file's title still
  disappears from every listing the moment a scan tombstones it, and reappears the moment one
  resurrects it — this decision is entirely about what the index remembers in between, not about
  what a client is shown.
- **A renamed or moved file can collide with its own stale slot for up to thirty days.**
  `episode_number_unique (season_id, episode_number)` used to be freed the instant `removeVanished`
  fired `ON DELETE CASCADE` on the old episode row; tombstoning deliberately leaves that row
  standing, so a file moved to a new path but claiming the same episode number now finds the slot
  still held and is reported as a conflict (the existing `ReasonEpisodeSlotHeld` machinery, not a
  crash) rather than replacing it, until the old row is reaped. Before this decision a rename
  resolved within the scan that saw both halves of it; now it can take up to the retention window.
  Tracked as [#375](https://github.com/juthoff/Media-Player-archive/issues/375) rather than fixed here — the
  contained fix (reaping a tombstoned slot-holder early when something new claims its slot, rather
  than waiting out the window) is its own piece of design, not a corollary of this decision.
- **`maxIndexedFiles`' ceiling counts a tombstoned row the same as a live one, for the same thirty
  days.** `CountByLibrary` has to size `loadRoot`'s unfiltered read, so it cannot itself distinguish
  live from tombstoned — but that means a root whose *tombstones alone* push it over the ceiling is
  refused every scan, including the one that would eventually reap enough of them to relieve it,
  for the length of the retention window. Ordinary churn on a large, active library can reach this,
  not only a hostile write. Tracked as
  [#376](https://github.com/juthoff/Media-Player-archive/issues/376) — the fix needs its own design
  (a live-only count for the ceiling check specifically, or an emergency reap that ignores
  `mediaFileReapAfter` when the ceiling is the reason), not a corollary of this decision.

## Corrections

Corrected 2026-11-11 for
[#562](https://github.com/juthoff/Media-Player-archive/issues/562). The decision above
stands: vanished files are tombstoned and reaped after the retention window. One
statement of fact in it does not.

- **"`CountByLibrary` has to size `loadRoot`'s unfiltered read".** That method is
  gone. `loadRoot` sizes its read through `MediaFileRepo.MeasureByLibrary`
  ([`mediafile_repo.go`](../../server/internal/storage/mediafile_repo.go)),
  which returns the row count and the path bytes together and is just as
  unfiltered on `deleted_at`. The ceiling problem this bullet left open is
  resolved by [ADR 0014](0014-reap-the-oldest-tombstones-when-a-root-is-over-its-index-ceiling.md).
