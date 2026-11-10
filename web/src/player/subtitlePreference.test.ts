/**
 * Tests for `subtitlePreference`, which remembers in `localStorage` whether
 * this browser wants subtitles off or in which language.
 *
 * Scenarios and the attributes each one checks:
 * 1. The key is fixed: the value of `SUBTITLE_PREFERENCE_KEY`.
 * 2. A written language reads back: the return of `readSubtitlePreference`
 *    and the raw `localStorage` value under the key.
 * 3. `"off"` is stored and read like any other value: the return of
 *    `readSubtitlePreference`.
 * 4. Nothing stored reads as no preference: the return of
 *    `readSubtitlePreference`.
 * 5. An empty stored string reads as no preference: the return of
 *    `readSubtitlePreference`.
 * 6. Storage that throws is survived: `readSubtitlePreference` returns null
 *    when `getItem` throws, and `writeSubtitlePreference` does not throw when
 *    `setItem` does.
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  readSubtitlePreference,
  SUBTITLE_PREFERENCE_KEY,
  writeSubtitlePreference,
} from "./subtitlePreference";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("subtitlePreference", () => {
  it("keeps the preference under the media-player.subtitle-language key", () => {
    // Asserts: the value of SUBTITLE_PREFERENCE_KEY.
    expect(SUBTITLE_PREFERENCE_KEY).toBe("media-player.subtitle-language");
  });

  it("reads back a written language tag from localStorage", () => {
    // Asserts: readSubtitlePreference result and the raw localStorage value.
    writeSubtitlePreference("pt-BR");

    expect(readSubtitlePreference()).toBe("pt-BR");
    expect(localStorage.getItem(SUBTITLE_PREFERENCE_KEY)).toBe("pt-BR");
  });

  it("reads back off as off", () => {
    // Asserts: readSubtitlePreference result.
    writeSubtitlePreference("off");

    expect(readSubtitlePreference()).toBe("off");
  });

  it("reads null when no preference was ever stored", () => {
    // Asserts: readSubtitlePreference result.
    expect(readSubtitlePreference()).toBeNull();
  });

  it("reads an empty stored string as no preference", () => {
    // Asserts: readSubtitlePreference result.
    localStorage.setItem(SUBTITLE_PREFERENCE_KEY, "");

    expect(readSubtitlePreference()).toBeNull();
  });

  it("reads null when localStorage refuses to be read", () => {
    // Asserts: readSubtitlePreference result while getItem throws.
    localStorage.setItem(SUBTITLE_PREFERENCE_KEY, "en");
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });

    expect(readSubtitlePreference()).toBeNull();
  });

  it("does not throw when localStorage refuses a write", () => {
    // Asserts: writeSubtitlePreference returns normally while setItem throws.
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("quota", "QuotaExceededError");
    });

    expect(() => writeSubtitlePreference("en")).not.toThrow();
  });
});
