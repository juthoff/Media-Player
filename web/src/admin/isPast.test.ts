/**
 * Tests for `isPast`, the one test of whether an issued code has expired on
 * this browser's clock (#1395).
 *
 * Scenarios and the attributes each one checks:
 * 1. A moment still ahead is not past: the return (false) one millisecond and
 *    one hour before it.
 * 2. A moment reached or gone is past: the return (true) at it exactly and
 *    after it.
 * 3. An unparseable `expiresAt` counts as past, so a code of unknown lifetime
 *    is not shown: the return (true) for `not a date` and the empty string.
 *
 * Out of scope: the page's timer and visibility recheck that call it
 * (`AdminPairingPage.test.tsx`). The function is pure.
 */
import { describe, expect, it } from "vitest";

import { isPast } from "./isPast";

/** The code's expiry used throughout. */
const EXPIRES_AT = "2026-08-14T20:15:00Z";
/** {@link EXPIRES_AT} in epoch milliseconds. */
const EXPIRES_MS = Date.parse(EXPIRES_AT);

describe("isPast", () => {
  it.each([1, 3_600_000])("is false %s ms before the expiry", (before) => {
    // Asserts: the return is false.
    expect(isPast(EXPIRES_AT, EXPIRES_MS - before)).toBe(false);
  });

  it.each([0, 1])("is true %s ms after the expiry", (after) => {
    // Asserts: the return is true.
    expect(isPast(EXPIRES_AT, EXPIRES_MS + after)).toBe(true);
  });

  it.each(["not a date", ""])("is true for the unparseable %j", (expiresAt) => {
    // Asserts: the return is true.
    expect(isPast(expiresAt, EXPIRES_MS)).toBe(true);
  });
});
