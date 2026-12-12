# 0037. Order progress writes by the client's sample time

## Status

Accepted, 2026-12-06, for
[#1388](https://github.com/juthoff/Media-Player-archive/issues/1388), a follow-up of
[#1332](https://github.com/juthoff/Media-Player-archive/issues/1332).

## Context

The player records progress with `upsertProgress` every ten seconds and once
more when playback stops. Until now the last write to arrive won. #1332 made
the client abort a hung request and let a keepalive request overtake an
ordinary one, but an abort only stops the client waiting: a request the server
has already received can still be applied after a newer one, and put the
position back.

Only the server can rule that out, and it needs something in each write to
order by. Progress is household-wide (see `Progress` in the contract): every
paired device writes the same position for a title, so the order has to hold
across devices, not only within one.

Two designs were weighed:

- **A per-session sequence number.** Exact within one playback session, but
  it says nothing about two devices, or two sessions on one device, writing
  the same title; the server would need a session identity the contract does
  not have, and a rule for which session wins anyway.
- **The client's own clock.** Each write carries the moment its position was
  sampled. It orders writes across devices with no new identity, at the cost
  of trusting device clocks.

## Decision

`ProgressUpdate` gains an optional `writtenAt`, the moment the client sampled
the position, by its own clock. The server stores it with the position, in
`progress.written_at` (migration 0019), and ignores a write whose `writtenAt` is
older than the stored one, answering `200` with the stored progress. An equal
time applies, so repeating a write is still idempotent.

- **Clamped to the server's present.** A `writtenAt` ahead of the server's
  clock is stored as the server's now, so a device whose clock runs fast
  cannot lock every other device out until its own time comes round. A slow
  clock is not corrected: its writes are ignored until the stored time is
  older than its own, which is the lesser failure, and NTP keeps it rare.
- **Optional, and NULL orders nothing.** A write without `writtenAt`, or onto
  a row stored without one, applies as it arrives. Rows from before the
  migration and older clients keep the previous behaviour. A write without
  one keeps the stored `writtenAt` rather than clearing it, so a late, older
  stamped write still cannot land over it.
- **Nothing before 1970.** A `writtenAt` before the Unix epoch is refused with
  `400`: no device clock reads that, and a time before year 1 in UTC would not
  fit the fixed-width layout below.
- **Stored to the millisecond, in a fixed-width UTC layout**, unlike every
  other timestamp in the index. Samples a few hundred milliseconds apart must
  not tie, and the fixed width lets the upsert compare two values as text.
- **The comparison is SQL's.** The upsert's `DO UPDATE … WHERE` decides, and
  the row is read back in the same write transaction, so the check and the
  answer cannot race another write.
- **The client stamps the sample, not the request.** A sample kept behind a
  pending request, or sent with keepalive when the tab hides, keeps the time
  it was taken.

## Consequences

- A late request can no longer move a position backwards, on one device or
  across several.
- A device whose clock is well behind the others will see its writes ignored
  while a newer position is stored. Its own next sample, once later than the
  stored one, applies again.
- `updatedAt` stays the server's time of the last applied write, and still
  orders continue-watching.
