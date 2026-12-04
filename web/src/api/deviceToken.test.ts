/**
 * Tests for `deviceToken`, the three functions that keep this browser's device
 * token in `localStorage`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The key is fixed: the value of `DEVICE_TOKEN_KEY`.
 * 2. A written token reads back: the return of `readDeviceToken`, the raw
 *    `localStorage` value under `DEVICE_TOKEN_KEY`, and `sessionStorage.length`.
 * 3. Nothing stored reads as no token: the return of `readDeviceToken`.
 * 4. Clearing removes the token: the return of `readDeviceToken` and the raw
 *    `localStorage` value under the key.
 * 5. An empty stored string reads as no token: the return of `readDeviceToken`.
 * 6. Storage that throws is survived: `readDeviceToken` returns null when
 *    `getItem` throws, and `writeDeviceToken` / `clearDeviceToken` do not throw
 *    when `setItem` / `removeItem` do.
 * 7. A write reports whether it stuck (#1288): the return of
 *    `writeDeviceToken`, `true` for a normal write and `false`, without
 *    throwing, when `setItem` throws a `QuotaExceededError`, and the raw
 *    `localStorage` value under the key (none) after the refused write.
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  clearDeviceToken,
  DEVICE_TOKEN_KEY,
  readDeviceToken,
  writeDeviceToken,
} from "./deviceToken";

/** A token value distinctive enough that finding it anywhere means it was written. */
const TOKEN = "device-token-abc";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

describe("deviceToken", () => {
  it("keeps the token under the media-player.device-token key", () => {
    // Asserts: the value of DEVICE_TOKEN_KEY.
    expect(DEVICE_TOKEN_KEY).toBe("media-player.device-token");
  });

  it("reads back a written token from localStorage only", () => {
    // Asserts: readDeviceToken result, raw localStorage value, sessionStorage.length.
    writeDeviceToken(TOKEN);

    expect(readDeviceToken()).toBe(TOKEN);
    expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(TOKEN);
    expect(sessionStorage.length).toBe(0);
  });

  it("reads null when no token was ever stored", () => {
    // Asserts: readDeviceToken result.
    expect(readDeviceToken()).toBeNull();
  });

  it("forgets the token once cleared", () => {
    // Asserts: readDeviceToken result and raw localStorage value after clear.
    writeDeviceToken(TOKEN);

    clearDeviceToken();

    expect(readDeviceToken()).toBeNull();
    expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
  });

  it("reads an empty stored string as no token", () => {
    // Asserts: readDeviceToken result.
    localStorage.setItem(DEVICE_TOKEN_KEY, "");

    expect(readDeviceToken()).toBeNull();
  });

  it("reads null when localStorage refuses to be read", () => {
    // Asserts: readDeviceToken result while getItem throws.
    localStorage.setItem(DEVICE_TOKEN_KEY, TOKEN);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });

    expect(readDeviceToken()).toBeNull();
  });

  it("does not throw when localStorage refuses a write or a removal", () => {
    // Asserts: writeDeviceToken and clearDeviceToken return normally while setItem/removeItem throw.
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("quota", "QuotaExceededError");
    });
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });

    expect(() => writeDeviceToken(TOKEN)).not.toThrow();
    expect(() => clearDeviceToken()).not.toThrow();
  });

  it("reports true when the token is written", () => {
    // Asserts: writeDeviceToken return value; raw localStorage value.
    expect(writeDeviceToken(TOKEN)).toBe(true);
    expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(TOKEN);
  });

  it("reports false, without throwing, when localStorage refuses the write", () => {
    // Asserts: writeDeviceToken return value while setItem throws QuotaExceededError; that it returns normally; raw localStorage value.
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("quota", "QuotaExceededError");
    });

    let written: unknown;
    expect(() => {
      written = writeDeviceToken(TOKEN);
    }).not.toThrow();

    expect(written).toBe(false);
    expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
  });
});
