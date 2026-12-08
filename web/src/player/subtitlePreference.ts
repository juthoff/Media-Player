import { readItem, writeItem } from "../storage";

/**
 * The `localStorage` key the viewer's subtitle choice is remembered under.
 * Its value is `"off"` or the BCP 47 language tag of the last track chosen.
 *
 * Renaming it forgets every browser's remembered choice.
 *
 * @example
 * ```ts
 * localStorage.getItem(SUBTITLE_PREFERENCE_KEY); // "fr", "off" or null
 * ```
 */
export const SUBTITLE_PREFERENCE_KEY = "media-player.subtitle-language";

/**
 * Reads the remembered subtitle choice.
 *
 * Storage that refuses access reads as no preference rather than throwing, so
 * the player falls back to the file's own default track.
 *
 * @returns `"off"`, a language tag, or null when nothing (or an empty string)
 *   is stored or storage is unavailable.
 *
 * @example
 * ```ts
 * initialSubtitle(tracks, readSubtitlePreference());
 * ```
 */
export function readSubtitlePreference(): string | null {
  return readItem(SUBTITLE_PREFERENCE_KEY);
}

/**
 * Remembers the viewer's subtitle choice for the next title. A storage that
 * refuses the write is ignored: the choice then lasts only for this title.
 *
 * @param value - `"off"`, or the chosen track's language tag.
 *
 * @example
 * ```ts
 * writeSubtitlePreference("fr");
 * ```
 */
export function writeSubtitlePreference(value: string): void {
  // A refused write is not reported: nothing else can hold it, so it is simply not remembered.
  writeItem(SUBTITLE_PREFERENCE_KEY, value);
}
