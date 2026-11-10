/**
 * Tests for `audioPreference`, which remembers in `localStorage` the language
 * of the audio track this browser last chose.
 *
 * Scenarios and the attributes each one checks:
 * 1. The key is fixed and separate from the subtitle one: the value of
 *    `AUDIO_PREFERENCE_KEY`.
 * 2. A written language reads back: the return of `readAudioPreference` and
 *    the raw `localStorage` value under the key.
 * 3. Nothing stored reads as no preference: the return of
 *    `readAudioPreference`.
 * 4. An empty stored string reads as no preference: the return of
 *    `readAudioPreference`.
 * 5. Storage that throws is survived: `readAudioPreference` returns null when
 *    `getItem` throws, and `writeAudioPreference` does not throw when
 *    `setItem` does.
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  AUDIO_PREFERENCE_KEY,
  readAudioPreference,
  writeAudioPreference,
} from "./audioPreference";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe("audioPreference", () => {
  it("keeps the preference under the media-player.audio-language key", () => {
    // Asserts: the value of AUDIO_PREFERENCE_KEY.
    expect(AUDIO_PREFERENCE_KEY).toBe("media-player.audio-language");
  });

  it("reads back a written language tag from localStorage", () => {
    // Asserts: readAudioPreference result and the raw localStorage value.
    writeAudioPreference("pt-BR");

    expect(readAudioPreference()).toBe("pt-BR");
    expect(localStorage.getItem(AUDIO_PREFERENCE_KEY)).toBe("pt-BR");
  });

  it("reads null when no preference was ever stored", () => {
    // Asserts: readAudioPreference result.
    expect(readAudioPreference()).toBeNull();
  });

  it("reads an empty stored string as no preference", () => {
    // Asserts: readAudioPreference result.
    localStorage.setItem(AUDIO_PREFERENCE_KEY, "");

    expect(readAudioPreference()).toBeNull();
  });

  it("reads null when localStorage refuses to be read", () => {
    // Asserts: readAudioPreference result while getItem throws.
    localStorage.setItem(AUDIO_PREFERENCE_KEY, "en");
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });

    expect(readAudioPreference()).toBeNull();
  });

  it("does not throw when localStorage refuses a write", () => {
    // Asserts: writeAudioPreference returns normally while setItem throws.
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("quota", "QuotaExceededError");
    });

    expect(() => writeAudioPreference("en")).not.toThrow();
  });
});
