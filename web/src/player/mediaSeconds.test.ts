/**
 * Tests for `seconds`, which turns a media element's `duration` or
 * `currentTime` into a number the player can draw and record.
 *
 * Scenarios and the attributes each one checks:
 * 1. A positive finite number is returned as it is: the result for a whole
 *    and a fractional value.
 * 2. Anything else is 0: the result for NaN, Infinity, -Infinity, 0, -0 and
 *    a negative number.
 *
 * Out of scope: where the player uses it — the overlay's times and the
 * scrubber's clamp (`Player.test.tsx`), the samples' `durationSeconds`
 * (`useProgressSampler.test.ts`).
 */
import { describe, expect, it } from "vitest";

import { seconds } from "./mediaSeconds";

describe("seconds", () => {
  it.each([{ value: 5400 }, { value: 0.25 }])(
    "returns the positive finite $value as it is",
    ({ value }) => {
      // Asserts: the result.
      expect(seconds(value)).toBe(value);
    },
  );

  it.each([
    { label: "NaN", value: Number.NaN },
    { label: "Infinity", value: Number.POSITIVE_INFINITY },
    { label: "-Infinity", value: Number.NEGATIVE_INFINITY },
    { label: "0", value: 0 },
    { label: "-0", value: -0 },
    { label: "a negative number", value: -3 },
  ])("returns 0 for $label", ({ value }) => {
    // Asserts: the result.
    expect(seconds(value)).toBe(0);
  });
});
