import type { LibraryTitle } from "./buildRows";

/**
 * Picks the title the home page's billboard features (#1305). A title with a
 * frame is preferred, since the billboard is drawn on it; only a library with
 * no frames at all features one without.
 *
 * Deterministic for a given seed, so a seed drawn once per provider mount
 * keeps the same title featured across renders and visits to home.
 *
 * @param titles - The candidates, in library order.
 * @param seed - A number in [0, 1), such as one `Math.random()` per mount.
 * @returns The featured title, or null for an empty library.
 *
 * @example
 * ```ts
 * pickBillboard(libraryTitles(data), seed);
 * ```
 */
export function pickBillboard(
  titles: readonly LibraryTitle[],
  seed: number,
): LibraryTitle | null {
  const framed = titles.filter(
    (title) =>
      title.summary.imageId !== undefined &&
      title.summary.imageId !== null &&
      title.summary.imageId !== "",
  );
  const candidates = framed.length > 0 ? framed : titles;
  if (candidates.length === 0) {
    return null;
  }
  // Clamped, so a seed of exactly 1 (or more) still names the last candidate.
  const index = Math.min(
    candidates.length - 1,
    Math.max(0, Math.floor(seed * candidates.length)),
  );
  return candidates[index] ?? null;
}
