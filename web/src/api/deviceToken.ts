/**
 * The `localStorage` key this browser's device token is kept under (ADR 0026).
 *
 * Renaming it orphans every stored token, so every paired browser would have
 * to pair again.
 *
 * @example
 * ```ts
 * localStorage.getItem(DEVICE_TOKEN_KEY); // what readDeviceToken() reads
 * ```
 */
export const DEVICE_TOKEN_KEY = "media-player.device-token";

/**
 * Reads this browser's device token.
 *
 * Storage that refuses access (a privacy mode, a denied origin) reads as no
 * token rather than throwing, so the app shows its unpaired state instead of
 * crashing.
 *
 * @returns The token, or null when none is stored, it is empty, or storage is
 *   unavailable.
 *
 * @example
 * ```ts
 * const token = readDeviceToken();
 * if (token === null) showPairing();
 * ```
 */
export function readDeviceToken(): string | null {
  try {
    const token = localStorage.getItem(DEVICE_TOKEN_KEY);
    return token === null || token === "" ? null : token;
  } catch {
    return null;
  }
}

/**
 * Stores the device token `claimPairing` issued. Never log the value.
 *
 * A storage that refuses the write (a privacy mode, a full quota, a denied
 * origin) does not throw: the result says so, and nothing else can hold the
 * token, so the caller must not treat the browser as paired (#1288).
 *
 * @param token - The token from the claim response.
 * @returns True when the token is stored, false when storage refused it.
 *
 * @example
 * ```ts
 * if (!writeDeviceToken(claim.token)) showCannotStore();
 * ```
 */
export function writeDeviceToken(token: string): boolean {
  try {
    localStorage.setItem(DEVICE_TOKEN_KEY, token);
    return true;
  } catch {
    return false;
  }
}

/**
 * Forgets the device token, as after the server answered 401 for it.
 * A storage that refuses the removal is ignored.
 *
 * @example
 * ```ts
 * createApiClient({ fetch, getToken: readDeviceToken, onUnauthorized: clearDeviceToken });
 * ```
 */
export function clearDeviceToken(): void {
  try {
    localStorage.removeItem(DEVICE_TOKEN_KEY);
  } catch {
    // Access refused: the stale token stays, and the next request is refused again.
  }
}
