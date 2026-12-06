/**
 * Tests for `homeScreenHintDismissal.ts`, which remembers that the viewer
 * dismissed the Add to Home Screen banner (#1298).
 *
 * Scenarios and the attributes each one checks:
 * 1. The key is pinned: `HOME_SCREEN_HINT_DISMISSED_KEY` equals
 *    `media-player.home-screen-hint-dismissed`.
 * 2. Nothing stored reads as not dismissed: the returned flag (false).
 * 3. A write is read back: `writeHomeScreenHintDismissed`'s result (true),
 *    the stored value (`1`), `localStorage.length` (1, nothing else stored),
 *    and the flag read afterwards (true).
 * 4. Any other stored value reads as not dismissed: the flag for an empty
 *    string and for `0`.
 * 5. Storage that refuses reads as not dismissed and refuses the write
 *    without throwing: with `Storage.prototype.getItem` throwing, the read
 *    flag (false); with `Storage.prototype.setItem` throwing a
 *    `QuotaExceededError`, the write's result (false) and the stored value
 *    (none).
 *
 * Out of scope: when the banner shows (`App.test.tsx`) and how it looks
 * (`HomeScreenBanner.test.tsx`).
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  HOME_SCREEN_HINT_DISMISSED_KEY,
  readHomeScreenHintDismissed,
  writeHomeScreenHintDismissed,
} from "./homeScreenHintDismissal";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("homeScreenHintDismissal", () => {
  it("keeps the dismissal under media-player.home-screen-hint-dismissed", () => {
    // Asserts: the key's value.
    expect(HOME_SCREEN_HINT_DISMISSED_KEY).toBe(
      "media-player.home-screen-hint-dismissed",
    );
  });

  it("reads as not dismissed when nothing is stored", () => {
    // Asserts: the returned flag.
    expect(readHomeScreenHintDismissed()).toBe(false);
  });

  it("stores the dismissal, and only it, and reads it back", () => {
    // Asserts: the write's result; the stored value; localStorage.length; the flag read afterwards.
    expect(writeHomeScreenHintDismissed()).toBe(true);

    expect(localStorage.getItem(HOME_SCREEN_HINT_DISMISSED_KEY)).toBe("1");
    expect(localStorage.length).toBe(1);
    expect(readHomeScreenHintDismissed()).toBe(true);
  });

  it.each(["", "0"])("reads the stored value %j as not dismissed", (value) => {
    // Asserts: the returned flag.
    localStorage.setItem(HOME_SCREEN_HINT_DISMISSED_KEY, value);

    expect(readHomeScreenHintDismissed()).toBe(false);
  });

  it("reads refusing storage as not dismissed", () => {
    // Asserts: the returned flag with getItem throwing.
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });

    expect(readHomeScreenHintDismissed()).toBe(false);
  });

  it("says so, without throwing, when storage refuses the write", () => {
    // Asserts: the write's result; the stored value afterwards.
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("quota", "QuotaExceededError");
    });

    expect(writeHomeScreenHintDismissed()).toBe(false);
    vi.restoreAllMocks();
    expect(localStorage.getItem(HOME_SCREEN_HINT_DISMISSED_KEY)).toBeNull();
  });
});
