# 0018. Match closed-body field names without regard to case

## Status

Accepted 2026-09-07, for [#99](https://github.com/juthoff/Media-Player-archive/issues/99), and recorded
then only in `server/internal/api/body.go` and in the contract's description of
`ScanRequest.allowEmptyRoot`; its rationale was corrected on 2026-10-28 for
[#377](https://github.com/juthoff/Media-Player-archive/issues/377) and the behaviour pinned by tests for
[#378](https://github.com/juthoff/Media-Player-archive/issues/378). Written up here on 2026-10-30 for
[#379](https://github.com/juthoff/Media-Player-archive/issues/379), so that both of those places point at
one argument instead of each carrying a copy of it.

## Context

Every request body the contract declares is closed: `additionalProperties: false` on
`ScanRequest`, `PairingRequest`, `PairingClaim`, `PairingApproval` and `ProgressUpdate`. The
generated server does not enforce that — it binds parameters, not bodies — so the server enforces
it itself, in one place that every body passes through, and refuses a field the body does not
declare.

What counts as "does not declare" turned out to be looser than the contract's wording. A name is
refused only once it matches no declared field at all, and a name matches a field when the two
are equal under Unicode simple case folding. So `allowemptyroot` and `ALLOWEMPTYROOT` bind to
`allowEmptyRoot` exactly as the correctly-cased name does, and the fold is wider than ASCII:
`ſ` (U+017F) matches `s`. When one body sends two spellings of the same field, the later wins.

The question was whether to tighten that to an exact match or to accept it and say so. The bodies
and who can send them:

- `ScanRequest` on `startScan`, `PairingApproval` on `approvePairing`, and `PairingRequest` on
  `issuePairing` — behind the admin token.
- `ProgressUpdate` on `upsertProgress` — behind a device token.
- `PairingRequest` on `startPairing` and `PairingClaim` on `claimPairing` — no credential, but
  each declares exactly one field (`deviceName`, `deviceCode`).

## Decision

**A closed request body's field names are matched without regard to case, under Unicode simple
case folding. A name is refused only when it folds onto no declared field. The contract states
this as observable behaviour on `ScanRequest`, and every other closed request body points there.**

- The contract describes what a client sees — which names bind and which are refused — and never
  how the server's decoder arrives at it, because three generated clients inherit that text.
- The implementation's reasoning, in terms of the decoder that produces it, lives on `readBody` in
  `server/internal/api/body.go`, with the tests that pin it.
- Clients send names exactly as the contract shows them; the looser match is a tolerance, not a
  second spelling of the API.

## Alternatives considered and rejected

- **Compare names exactly.** A mis-cased name would then be refused as unknown, which is what a
  reader of "closed to unknown fields" probably expects. Rejected because it buys nothing: every
  body that declares more than one field is sent by a caller whose admin or device token has
  already been accepted, and a caller trusted to start a scan or approve a device gains nothing by
  reaching the same field under a different case. The two bodies anyone can send declare one field
  each, so a folded name can only bind the one field the correctly-cased name would. Doing it
  means a second pass over every body's keys, or a decoder of our own, on the path every request
  with a body takes.
- **Accept it without saying so.** The behaviour was in force before anyone wrote it down.
  Rejected because a client author reading "closed to unknown fields" would be surprised by the
  first mis-cased name that was not refused, and a maintainer would take it for an oversight and
  "fix" it without the argument above.
- **State the rule on every closed body.** Rejected for the reason this record exists: five copies
  of one argument drift apart, and [#377](https://github.com/juthoff/Media-Player-archive/issues/377) found
  the two that existed already had. The rule is stated once, on `ScanRequest`, and the others
  point at it.

## Consequences

- `ScanRequest.allowEmptyRoot` is where the tolerance matters most. It is the one field that
  authorises a scan to tombstone every title under a root, and a tombstoned title is reaped for good
  once its retention window passes or sooner when a later scan needs its row
  ([0011](0011-tombstone-and-reap-vanished-media-files.md),
  [0013](0013-reap-a-tombstoned-slot-holder-when-a-present-file-claims-it.md),
  [0014](0014-reap-the-oldest-tombstones-when-a-root-is-over-its-index-ceiling.md)). A mis-cased
  `allowemptyroot: true` is honoured, not refused. That is accepted on the same ground as the rest:
  only an admin can send it.
- The behaviour is pinned, so a decoder change that reverses it fails a test rather than passing
  silently. `TestScanHandlers` and `TestRequestBodyGuards` pin the binding — a mis-cased name
  reaching the scanner as the declared field, the later of two spellings winning, and every
  operation that reads a body succeeding with its names upper-cased. `TestPairingHandlers` pins
  its limit: a mis-cased name for the code the other side of the claim/approval boundary holds
  still matches nothing and is refused. `TestContract` pins that no two field names one closed
  body declares fold together, without which a folded name could land on the wrong field.
- Two things would reopen this record: an unauthenticated body that declares more than one field,
  or a body that declares two names that fold together. The second is caught by `TestContract`; the
  first is a judgement for whoever adds the body.
