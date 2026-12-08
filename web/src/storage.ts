/**
 * Reads the value stored under a `localStorage` key.
 *
 * Storage that refuses access (a privacy mode, a denied origin) reads as
 * nothing stored rather than throwing, and so does an empty string, which the
 * app never stores as a meaningful value.
 *
 * @param key - The `localStorage` key.
 * @returns The stored value, or null when nothing or an empty string is
 *   stored, or storage is unavailable.
 *
 * @example
 * ```ts
 * readItem("media-player.audio-language"); // "de" or null
 * ```
 */
export function readItem(key: string): string | null {
  try {
    const value = localStorage.getItem(key);
    return value === null || value === "" ? null : value;
  } catch {
    return null;
  }
}

/**
 * Stores a value under a `localStorage` key.
 *
 * A storage that refuses the write (a privacy mode, a full quota, a denied
 * origin) does not throw: the result says so, and the caller decides whether
 * that matters.
 *
 * @param key - The `localStorage` key.
 * @param value - The value to store.
 * @returns True when the value is stored, false when storage refused it.
 *
 * @example
 * ```ts
 * if (!writeItem("media-player.device-token", token)) showCannotStore();
 * ```
 */
export function writeItem(key: string, value: string): boolean {
  try {
    localStorage.setItem(key, value);
    return true;
  } catch {
    return false;
  }
}

/**
 * Removes whatever is stored under a `localStorage` key.
 *
 * A storage that refuses the removal does not throw; the value then stays.
 *
 * @param key - The `localStorage` key.
 * @returns True when the removal went through, false when storage refused it.
 *
 * @example
 * ```ts
 * removeItem("media-player.device-token");
 * ```
 */
export function removeItem(key: string): boolean {
  try {
    localStorage.removeItem(key);
    return true;
  } catch {
    return false;
  }
}
