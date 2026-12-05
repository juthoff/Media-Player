/**
 * Small text helpers the library pages and the player share: runtimes,
 * episode labels, and what a title's placeholder frame shows.
 */

/** How many placeholder looks `TitleCard.css` defines, numbered from 0. */
export const PLACEHOLDER_VARIANTS = 6;

/** Whitespace between words, a tab included. */
const WORD_GAP = /\s+/;

/**
 * Formats a runtime as a viewer reads it, rounded to the nearest minute.
 *
 * @param seconds - The runtime from the contract; null or undefined when the
 *   file has not been probed.
 * @returns E.g. `45 min`, `1 h`, `1 h 31 min`; at least `1 min` for any
 *   positive runtime; null when there is no runtime to show.
 *
 * @example
 * ```ts
 * formatRuntime(5460.5); // "1 h 31 min"
 * formatRuntime(null);   // null
 * ```
 */
export function formatRuntime(
  seconds: number | null | undefined,
): string | null {
  if (seconds == null || !Number.isFinite(seconds) || seconds <= 0) {
    return null;
  }
  // Rounded as a whole before the split, so 3599 s is "1 h", never "60 min".
  const minutes = Math.max(1, Math.round(seconds / 60));
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  if (hours === 0) {
    return `${rest} min`;
  }
  return rest === 0 ? `${hours} h` : `${hours} h ${rest} min`;
}

/**
 * The compact label an episode is known by.
 *
 * @param season - The season number.
 * @param episode - The season-relative episode number.
 * @returns E.g. `S2:E4`.
 *
 * @example
 * ```ts
 * episodeLabel(2, 4); // "S2:E4"
 * ```
 */
export function episodeLabel(season: number, episode: number): string {
  return `S${season}:E${episode}`;
}

/**
 * The letters a title's placeholder frame shows: the first character of each
 * of its first two words, uppercased. Characters are whole code points, so a
 * letter outside the Basic Multilingual Plane is never split.
 *
 * @param title - The title; untrusted, and rendered as text.
 * @returns Up to two characters; empty for a blank title.
 *
 * @example
 * ```ts
 * initials("The Third Man"); // "TT"
 * ```
 */
export function initials(title: string): string {
  return title
    .trim()
    .split(WORD_GAP)
    .slice(0, 2)
    .map((word) => (Array.from(word)[0] ?? "").toLocaleUpperCase())
    .join("");
}

/**
 * Picks one of the placeholder looks for a title, the same one every time,
 * so a frameless title keeps its look across renders and pages.
 *
 * @param seed - The title's id.
 * @returns An integer in `[0, PLACEHOLDER_VARIANTS)`.
 *
 * @example
 * ```ts
 * placeholderVariant("movie-42"); // e.g. 3, and 3 on every call
 * ```
 */
export function placeholderVariant(seed: string): number {
  // FNV-1a over UTF-16 code units: tiny, stable, and spread well enough for six buckets.
  let hash = 0x811c9dc5;
  for (let i = 0; i < seed.length; i += 1) {
    hash ^= seed.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash % PLACEHOLDER_VARIANTS;
}
