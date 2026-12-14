/**
 * Tests for `touchDevice.ts`, which tells a phone or tablet from a desktop so
 * the player can enter full screen as playback starts there (#30): a device
 * whose primary pointer is coarse, a finger, is a touch device.
 *
 * jsdom has no `matchMedia`, so each test that needs one gives `window` a
 * stand-in, removed after every test.
 *
 * Scenarios and the attributes each one checks:
 * 1. A coarse primary pointer is a touch device: the returned flag (true) and
 *    the query `matchMedia` was asked (`(pointer: coarse)`).
 * 2. A fine primary pointer is not: the returned flag (false) when the query
 *    does not match.
 * 3. A browser without `matchMedia` is not: the returned flag (false), with no
 *    throw.
 *
 * Out of scope: how the player uses the answer (`Player.test.tsx`), and which
 * real devices report a coarse pointer, which is checked by eye.
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import { isTouchDevice } from "./touchDevice";

/**
 * Gives `window` a `matchMedia` whose every query answers `matches`.
 *
 * @param matches - What the query reports.
 * @returns The mock, for the query it was asked.
 */
function stubMatchMedia(matches: boolean) {
  const matchMedia = vi.fn((query: string) => ({ matches, media: query }));
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    writable: true,
    value: matchMedia,
  });
  return matchMedia;
}

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(window, "matchMedia");
});

describe("isTouchDevice", () => {
  it("is true where the primary pointer is coarse", () => {
    // Asserts: the returned flag; the query matchMedia was asked.
    const matchMedia = stubMatchMedia(true);

    expect(isTouchDevice()).toBe(true);
    expect(matchMedia).toHaveBeenCalledWith("(pointer: coarse)");
  });

  it("is false where the primary pointer is fine", () => {
    // Asserts: the returned flag when the coarse-pointer query does not match.
    stubMatchMedia(false);

    expect(isTouchDevice()).toBe(false);
  });

  it("is false in a browser without matchMedia", () => {
    // Asserts: the returned flag, and no throw, with window.matchMedia absent (as in jsdom).
    expect(typeof window.matchMedia).toBe("undefined");

    expect(isTouchDevice()).toBe(false);
  });
});
