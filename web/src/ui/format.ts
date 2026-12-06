/**
 * Small text helpers the library pages and the player share: runtimes,
 * episode labels, counts, watched percentages, and what a title's
 * placeholder frame shows.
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
 * Formats a playback position as a clock, the way a player shows it.
 *
 * @param seconds - The position; whole seconds count, the fraction is dropped.
 * @returns `m:ss` under an hour, `h:mm:ss` from an hour on; `0:00` for a
 *   negative or non-finite position.
 *
 * @example
 * ```ts
 * formatClock(1880); // "31:20"
 * formatClock(3723); // "1:02:03"
 * ```
 */
export function formatClock(seconds: number): string {
  const total =
    Number.isFinite(seconds) && seconds > 0 ? Math.floor(seconds) : 0;
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = String(total % 60).padStart(2, "0");
  return hours === 0
    ? `${minutes}:${secs}`
    : `${hours}:${String(minutes).padStart(2, "0")}:${secs}`;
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
 * A count with the word it counts, singular for exactly one. The words may be
 * a phrase whose verb agrees with the count.
 *
 * @param count - How many.
 * @param singular - The word, or phrase, for one.
 * @param plural - The word, or phrase, for any other count.
 * @returns E.g. `1 season`, `3 seasons`.
 *
 * @example
 * ```ts
 * countLabel(1, "season", "seasons");             // "1 season"
 * countLabel(3, "title matches", "titles match"); // "3 titles match"
 * ```
 */
export function countLabel(
  count: number,
  singular: string,
  plural: string,
): string {
  return `${count} ${count === 1 ? singular : plural}`;
}

/**
 * A watched fraction as the whole percentage a progress bar shows, clamped to
 * 0–100.
 *
 * @param fraction - How much has been watched, nominally 0 to 1.
 * @returns 0 to 100, or null when there is no fraction to show (`undefined`
 *   or `NaN`).
 *
 * @example
 * ```ts
 * watchedPercent(0.333); // 33
 * watchedPercent(1.7);   // 100
 * ```
 */
export function watchedPercent(fraction: number | undefined): number | null {
  if (fraction === undefined || Number.isNaN(fraction)) {
    return null;
  }
  return Math.round(Math.min(1, Math.max(0, fraction)) * 100);
}

/** Splits text into user-perceived characters, so a letter keeps its accents. */
const GRAPHEMES = new Intl.Segmenter(undefined, { granularity: "grapheme" });

/** A grapheme that can lead an initial: one that starts with a letter or a digit. */
const DRAWN_START = /^[\p{L}\p{N}]/u;

/** Format characters (bidi controls, joiners): they draw nothing. */
const FORMAT_CHARACTERS = /\p{Cf}/gu;

/**
 * A word's initial: its first grapheme that starts with a letter or a digit,
 * upper-cased and without format characters, so a bidi control, a joiner or
 * a lone combining mark before it never becomes an invisible initial.
 *
 * @param word - One word of a title.
 * @returns The initial, or null when the word has no letter or digit.
 */
function wordInitial(word: string): string | null {
  for (const { segment } of GRAPHEMES.segment(word)) {
    if (DRAWN_START.test(segment)) {
      return segment.replace(FORMAT_CHARACTERS, "").toLocaleUpperCase();
    }
  }
  return null;
}

/**
 * The letters a title's placeholder frame shows: the first letter or digit of
 * each of its first two words that have one, upper-cased (#1334). Initials
 * are whole graphemes, so an accent stays on its letter and a letter outside
 * the Basic Multilingual Plane is never split; format characters and lone
 * combining marks are skipped, so the placeholder never shows an invisible or
 * broken initial.
 *
 * @param title - The title; untrusted, and rendered as text.
 * @returns Up to two initials; empty when the title has no letter or digit.
 *
 * @example
 * ```ts
 * initials("The Third Man");        // "TT"
 * initials("(500) Days of Summer"); // "5D"
 * ```
 */
export function initials(title: string): string {
  return title
    .split(WORD_GAP)
    .map(wordInitial)
    .filter((initial): initial is string => initial !== null)
    .slice(0, 2)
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
