/**
 * Tests for `repeatsLastRenewal`, the same-position guard of the player's
 * renewal (#56, #60): whether a media failure at `currentTime` repeats the
 * last renewal, so that a fresh URL cannot help and playback must end in
 * `failed`, unless an expired URL excuses it once the gap since that renewal
 * has passed.
 *
 * Scenarios and the attributes each one checks:
 * 1. With no previous renewal nothing is repeated: the return (false) for a
 *    `null` previous position, expired or not, with no gap and a long one.
 * 2. A failure at the previous renewal's position on a URL not expired repeats
 *    it: the return (true) at the same position and just under
 *    `SAME_POSITION_SECONDS` before and after it.
 * 3. A failure `SAME_POSITION_SECONDS` or farther from it is a new spot: the
 *    return (false) at exactly that distance and at 30 s, before and after.
 * 4. An expired URL excuses the same position once `EXPIRED_RENEWAL_GAP_MS`
 *    has passed since the last renewal: the return (false) at exactly the gap
 *    and an hour after it.
 * 5. An expired URL does not excuse it sooner: the return (true) one
 *    millisecond short of the gap and with no gap at all.
 * 6. A long gap alone excuses nothing: the return (true) for a URL not expired
 *    at exactly the gap and an hour after it.
 *
 * Out of scope: how `onMediaError` reads the clock, the expiry and the last
 * renewal and acts on the answer, covered through the hook in
 * `./usePlayback.test.ts`. The function is pure.
 */
import { describe, expect, it } from "vitest";

import {
  EXPIRED_RENEWAL_GAP_MS,
  SAME_POSITION_SECONDS,
  repeatsLastRenewal,
} from "./repeatsLastRenewal";

/** The position, in seconds, the last renewal resumed at. */
const PREVIOUS = 600;
/** A distance, in seconds, just short of {@link SAME_POSITION_SECONDS}. */
const JUST_UNDER = SAME_POSITION_SECONDS - 0.001;
/** One hour in milliseconds: a gap far past {@link EXPIRED_RENEWAL_GAP_MS}. */
const HOUR_MS = 3_600_000;

describe("repeatsLastRenewal", () => {
  it.each([
    [false, 0],
    [false, HOUR_MS],
    [true, 0],
    [true, HOUR_MS],
  ])(
    "is false with no previous renewal (expired %s, %s ms since)",
    (expired, msSince) => {
      // Asserts: the return is false.
      expect(repeatsLastRenewal(PREVIOUS, null, expired, msSince)).toBe(false);
    },
  );

  it.each([0, JUST_UNDER, -JUST_UNDER])(
    "is true %s s from the previous renewal on a URL not expired",
    (offset) => {
      // Asserts: the return is true.
      expect(repeatsLastRenewal(PREVIOUS + offset, PREVIOUS, false, 0)).toBe(
        true,
      );
    },
  );

  it.each([SAME_POSITION_SECONDS, -SAME_POSITION_SECONDS, 30, -30])(
    "is false %s s from the previous renewal",
    (offset) => {
      // Asserts: the return is false.
      expect(repeatsLastRenewal(PREVIOUS + offset, PREVIOUS, false, 0)).toBe(
        false,
      );
    },
  );

  it.each([EXPIRED_RENEWAL_GAP_MS, EXPIRED_RENEWAL_GAP_MS + HOUR_MS])(
    "is false at the same position on an expired URL %s ms since the last renewal",
    (msSince) => {
      // Asserts: the return is false.
      expect(repeatsLastRenewal(PREVIOUS, PREVIOUS, true, msSince)).toBe(false);
    },
  );

  it.each([EXPIRED_RENEWAL_GAP_MS - 1, 0])(
    "is true at the same position on an expired URL only %s ms since the last renewal",
    (msSince) => {
      // Asserts: the return is true.
      expect(repeatsLastRenewal(PREVIOUS, PREVIOUS, true, msSince)).toBe(true);
    },
  );

  it.each([EXPIRED_RENEWAL_GAP_MS, EXPIRED_RENEWAL_GAP_MS + HOUR_MS])(
    "is true at the same position on a URL not expired %s ms since the last renewal",
    (msSince) => {
      // Asserts: the return is true.
      expect(repeatsLastRenewal(PREVIOUS, PREVIOUS, false, msSince)).toBe(true);
    },
  );
});
