/**
 * A timestamp of the contract as a number to compare: milliseconds since the
 * epoch, or `-Infinity` for one that cannot be read, so an unreadable
 * timestamp sorts as the oldest rather than as a `NaN` that breaks the
 * comparison. Recently added reads a title's `addedAt` through it, and
 * `primaryEpisode` a position's `updatedAt`. Pure.
 *
 * @param timestamp - A date-time as the server sent it, such as `addedAt`.
 * @returns Epoch milliseconds, or `-Infinity`.
 *
 * @example
 * ```ts
 * parseInstant("1970-01-01T00:00:01Z"); // 1000
 * parseInstant("not a date"); // -Infinity
 * ```
 */
export function parseInstant(timestamp: string): number {
  const time = Date.parse(timestamp);
  return Number.isNaN(time) ? -Infinity : time;
}
