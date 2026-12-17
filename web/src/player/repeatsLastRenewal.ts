/**
 * How close, in seconds, a renewal's position may come to the previous
 * renewal's before the two count as the same failure point.
 */
export const SAME_POSITION_SECONDS = 1;

/**
 * How long, in milliseconds by this device's clock, must pass since the last
 * renewal before an expired URL may renew again at that renewal's position
 * (#56). Elapsed local time does not depend on how far the device's clock is
 * off the server's, so a skewed clock, which makes every URL look expired,
 * still renews a file that fails at one spot at most once a minute.
 */
export const EXPIRED_RENEWAL_GAP_MS = 60_000;

/**
 * Whether a failure at `currentTime` repeats the last renewal, so a fresh
 * stream URL cannot help and playback must end in `failed` instead of
 * renewing again: `usePlayback`'s same-position guard (#56, #60).
 *
 * A failure within {@link SAME_POSITION_SECONDS} of the position the last
 * renewal resumed at is the same failure. The guard yields to an expired URL,
 * which explains its own failure wherever playback stood, but at most once
 * per {@link EXPIRED_RENEWAL_GAP_MS}, so a skewed clock cannot loop a broken
 * spot. Pure.
 *
 * @param currentTime - Where the failure happened, in seconds.
 * @param previous - The position the last renewal resumed at, in seconds;
 *   null when this title has not renewed yet.
 * @param expired - Whether the URL is past its expiry by this device's clock.
 * @param msSinceLastRenewal - Milliseconds, by this device's clock, since the
 *   last renewal started; not read while `previous` is null, so the caller
 *   need not hold a meaningful value before the first renewal.
 * @returns True when the failure must not renew.
 *
 * @example
 * ```ts
 * repeatsLastRenewal(600.2, 600, false, 5_000); // true: the same spot again
 * repeatsLastRenewal(600.2, 600, true, 60_000); // false: expired, a minute on
 * ```
 */
export function repeatsLastRenewal(
  currentTime: number,
  previous: number | null,
  expired: boolean,
  msSinceLastRenewal: number,
): boolean {
  const excusedByExpiry =
    expired && msSinceLastRenewal >= EXPIRED_RENEWAL_GAP_MS;
  return (
    !excusedByExpiry &&
    previous !== null &&
    Math.abs(currentTime - previous) < SAME_POSITION_SECONDS
  );
}
