import { readItem, writeItem } from "../storage";

/**
 * The `localStorage` key the viewer's audio language is remembered under. Its
 * value is the BCP 47 language tag of the last track chosen.
 *
 * Renaming it forgets every browser's remembered choice.
 *
 * @example
 * ```ts
 * localStorage.getItem(AUDIO_PREFERENCE_KEY); // "de" or null
 * ```
 */
export const AUDIO_PREFERENCE_KEY = "media-player.audio-language";

/**
 * Reads the remembered audio language.
 *
 * Storage that refuses access reads as no preference rather than throwing, so
 * the player falls back to the file's own default track.
 *
 * @returns A language tag, or null when nothing (or an empty string) is stored
 *   or storage is unavailable.
 *
 * @example
 * ```ts
 * initialAudio(tracks, readAudioPreference());
 * ```
 */
export function readAudioPreference(): string | null {
  return readItem(AUDIO_PREFERENCE_KEY);
}

/**
 * Remembers the viewer's audio language for the next title. A storage that
 * refuses the write is ignored: the choice then lasts only for this title.
 *
 * @param language - The chosen track's language tag.
 *
 * @example
 * ```ts
 * writeAudioPreference("de");
 * ```
 */
export function writeAudioPreference(language: string): void {
  // A refused write is not reported: nothing else can hold it, so it is simply not remembered.
  writeItem(AUDIO_PREFERENCE_KEY, language);
}
