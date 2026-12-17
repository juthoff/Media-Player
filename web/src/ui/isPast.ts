/**
 * Whether a server-given `expiresAt` has been reached on this browser's
 * clock: the one test of it, shared by the admin page's issued code (its
 * issue step and its visibility recheck, #1395) and the player's stream URL
 * (#56). Negated on purpose, so an unparseable `expiresAt` (NaN) counts as
 * past: a code of unknown lifetime is never shown, and a stall on a URL of
 * unknown lifetime still renews. A skewed clock judges a little too early or
 * too late; the server is the judge either way.
 *
 * @param expiresAt - The server's RFC 3339 expiry.
 * @param now - The current time in epoch milliseconds.
 * @returns True once the expiry is reached, or when it cannot be read.
 *
 * @example
 * ```ts
 * isPast(issued.expiresAt, Date.now()); // an issued code
 * isPast(stream.expiresAt, Date.now()); // a signed stream URL
 * ```
 */
export function isPast(expiresAt: string, now: number): boolean {
  return !(Date.parse(expiresAt) - now > 0);
}
