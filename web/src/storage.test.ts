/**
 * Tests for `storage`, the three functions through which the app reads,
 * writes and removes `localStorage` values without ever throwing.
 *
 * Scenarios and the attributes each one checks:
 * 1. A written value reads back: the return of `writeItem` and `readItem`, the
 *    raw `localStorage` value under the key, and `sessionStorage.length`.
 * 2. Nothing stored reads as null: the return of `readItem`.
 * 3. An empty stored string reads as null: the return of `readItem`.
 * 4. Keys are separate: the return of `readItem` for a key other than the one
 *    written.
 * 5. A read that storage refuses is survived: `readItem` returns null while
 *    `getItem` throws, although a value is stored.
 * 6. A write that storage refuses is reported: `writeItem` returns false
 *    without throwing while `setItem` throws, and nothing is stored.
 * 7. A removal removes: the return of `removeItem`, of `readItem` afterwards,
 *    and the raw `localStorage` value; another key's value is kept.
 * 8. Removing a key that holds nothing succeeds: the return of `removeItem`.
 * 9. A removal that storage refuses is reported: `removeItem` returns false
 *    without throwing while `removeItem` on the storage throws, and the value
 *    stays.
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import { readItem, removeItem, writeItem } from "./storage";

/** The key the scenarios store under. */
const KEY = "media-player.storage-test";

/** A second key, for the scenarios that check keys do not leak into each other. */
const OTHER_KEY = "media-player.storage-test-other";

/** A value distinctive enough that finding it anywhere means it was written. */
const VALUE = "stored-value-abc";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

describe("storage", () => {
  it("reads back a written value from localStorage only", () => {
    // Asserts: writeItem result, readItem result, raw localStorage value, sessionStorage.length.
    expect(writeItem(KEY, VALUE)).toBe(true);

    expect(readItem(KEY)).toBe(VALUE);
    expect(localStorage.getItem(KEY)).toBe(VALUE);
    expect(sessionStorage.length).toBe(0);
  });

  it("reads null when nothing is stored under the key", () => {
    // Asserts: readItem result.
    expect(readItem(KEY)).toBeNull();
  });

  it("reads an empty stored string as null", () => {
    // Asserts: readItem result.
    localStorage.setItem(KEY, "");

    expect(readItem(KEY)).toBeNull();
  });

  it("keeps one key's value out of another's", () => {
    // Asserts: readItem result for a key that was not written.
    writeItem(KEY, VALUE);

    expect(readItem(OTHER_KEY)).toBeNull();
  });

  it("reads null when localStorage refuses to be read", () => {
    // Asserts: readItem result while getItem throws.
    localStorage.setItem(KEY, VALUE);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });

    expect(readItem(KEY)).toBeNull();
  });

  it("reports false, without throwing, when localStorage refuses the write", () => {
    // Asserts: writeItem result while setItem throws; that it returns normally; raw localStorage value.
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("quota", "QuotaExceededError");
    });

    let written: unknown;
    expect(() => {
      written = writeItem(KEY, VALUE);
    }).not.toThrow();

    expect(written).toBe(false);
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it("removes the value under the key and no other", () => {
    // Asserts: removeItem result, readItem result and raw value afterwards, the other key's value.
    writeItem(KEY, VALUE);
    writeItem(OTHER_KEY, VALUE);

    expect(removeItem(KEY)).toBe(true);

    expect(readItem(KEY)).toBeNull();
    expect(localStorage.getItem(KEY)).toBeNull();
    expect(readItem(OTHER_KEY)).toBe(VALUE);
  });

  it("reports true when the key held nothing to remove", () => {
    // Asserts: removeItem result.
    expect(removeItem(KEY)).toBe(true);
  });

  it("reports false, without throwing, when localStorage refuses the removal", () => {
    // Asserts: removeItem result while the storage's removeItem throws; that it returns normally; raw localStorage value.
    localStorage.setItem(KEY, VALUE);
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
      throw new DOMException("denied", "SecurityError");
    });

    let removed: unknown;
    expect(() => {
      removed = removeItem(KEY);
    }).not.toThrow();

    expect(removed).toBe(false);
    expect(localStorage.getItem(KEY)).toBe(VALUE);
  });
});
