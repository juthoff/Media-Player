/**
 * Tests for `parseInstant`, the one reading of a contract timestamp as a
 * number to compare: Recently added orders titles by it, and `primaryEpisode`
 * finds the most recently written position by it.
 *
 * Scenarios and the attributes each one checks:
 * 1. A readable timestamp is its epoch milliseconds: the return for the
 *    epoch itself (0), one second after it (1000), a time with a fraction and
 *    an offset, and a time before the epoch (negative).
 * 2. A timestamp that cannot be read is `-Infinity`, never `NaN`: the return
 *    for `not a date` and the empty string.
 * 3. An unreadable timestamp compares as older than any readable one: the
 *    return is below that of the earliest time `Date` can hold.
 *
 * Out of scope: the orders built on it (`buildRows.test.ts` scenario 17,
 * `primaryEpisode.test.ts`). The function is pure.
 */
import { describe, expect, it } from "vitest";

import { parseInstant } from "./parseInstant";

/** The earliest instant a `Date` can hold, as an ISO timestamp. */
const EARLIEST = new Date(-8_640_000_000_000_000).toISOString();

describe("parseInstant", () => {
  it.each([
    { timestamp: "1970-01-01T00:00:00Z", expected: 0 },
    { timestamp: "1970-01-01T00:00:01Z", expected: 1000 },
    { timestamp: "1970-01-01T01:00:00.250+01:00", expected: 250 },
    { timestamp: "1969-12-31T23:59:59Z", expected: -1000 },
  ])("reads $timestamp as $expected ms", ({ timestamp, expected }) => {
    // Asserts: the return is the epoch milliseconds.
    expect(parseInstant(timestamp)).toBe(expected);
  });

  it.each(["not a date", ""])("is -Infinity for the unreadable %j", (text) => {
    // Asserts: the return is -Infinity.
    expect(parseInstant(text)).toBe(-Infinity);
  });

  it("puts an unreadable timestamp before the earliest readable one", () => {
    // Asserts: the unreadable return is below the earliest time's.
    expect(parseInstant("not a date")).toBeLessThan(parseInstant(EARLIEST));
  });
});
