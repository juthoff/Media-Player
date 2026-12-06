/**
 * Whether an issued code's `expiresAt` has been reached on this browser's
 * clock (#1395): the one test the page's issue step and its visibility
 * recheck share. Negated on purpose, so an unparseable `expiresAt` (NaN)
 * counts as past and a code of unknown lifetime is never shown. A skewed
 * clock shows a code a little too long or too short; the server is the judge
 * either way.
 *
 * @param expiresAt - The server's RFC 3339 expiry.
 * @param now - The current time in epoch milliseconds.
 * @returns True once the expiry is reached, or when it cannot be read.
 *
 * @example
 * ```ts
 * isPast(issued.expiresAt, Date.now());
 * ```
 */
export function isPast(expiresAt: string, now: number): boolean {
  return !(Date.parse(expiresAt) - now > 0);
}
