/**
 * A finite, non-negative number of seconds, or 0.
 *
 * A media element reports NaN for a `duration` it does not know yet and
 * Infinity for a live stream; the player draws and records both as 0.
 *
 * @param value - A media element's `duration` or `currentTime`.
 * @returns The value, or 0 for NaN, Infinity, 0 or a negative number.
 *
 * @example
 * ```ts
 * seconds(video.duration); // 0 until metadata loads, then the length
 * ```
 */
export function seconds(value: number): number {
  return Number.isFinite(value) && value > 0 ? value : 0;
}
