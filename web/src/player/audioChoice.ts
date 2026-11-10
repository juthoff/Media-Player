import type { components } from "@media-player/api-client";

import { isNonEmpty, languageName, languageRank } from "./languageMatch";

/** One audio track as `mediaInfo.audioTracks` lists it. */
export type AudioTrack = components["schemas"]["AudioTrack"];

/**
 * The part of the browser's `AudioTrackList` the player uses. `lib.dom` does
 * not declare `HTMLMediaElement.audioTracks`, since only Safari ships it
 * unflagged (ADR 0019), so the player declares the little it needs.
 */
export interface BrowserAudioTrackList {
  /** How many audio tracks the browser found in the loaded media. */
  readonly length: number;
  /** The browser's track at a position; setting `enabled` switches it on or off. */
  readonly [index: number]: { enabled: boolean } | undefined;
  /**
   * Subscribes to the list's events; `change` fires when any track is switched,
   * Safari's own audio picker included. Optional: a test double may lack it.
   */
  addEventListener?: (type: "change", listener: () => void) => void;
  /** Removes a listener added with `addEventListener`. */
  removeEventListener?: (type: "change", listener: () => void) => void;
}

/**
 * The position of the track the browser plays, as its list says.
 *
 * @param list - The element's audio track list.
 * @returns The first enabled entry's position, or null when none is enabled.
 *
 * @example
 * ```ts
 * enabledAudioTrack([{ enabled: false }, { enabled: true }]); // 1
 * ```
 */
export function enabledAudioTrack(list: BrowserAudioTrackList): number | null {
  for (let i = 0; i < list.length; i += 1) {
    if (list[i]?.enabled === true) {
      return i;
    }
  }
  return null;
}

/** The names of the common channel counts; any other count reads as `<n> ch`. */
const CHANNEL_NAMES: Readonly<Record<number, string>> = {
  1: "mono",
  2: "stereo",
  // A count, not a layout (the contract's `channels`), so 6 and 8 name the
  // usual 5.1 and 7.1; a rarer 6.0 file reads as 5.1 too.
  6: "5.1",
  8: "7.1",
};

/**
 * Whether a track may be offered: the contract forbids offering one whose
 * `playable` is false.
 *
 * @param track - The track.
 * @returns True when the browser can direct-play it.
 *
 * @example
 * ```ts
 * isPlayable({ index: 1, default: false, forced: false, playable: true }); // true
 * ```
 */
export function isPlayable(track: AudioTrack): boolean {
  return track.playable;
}

/**
 * Picks the track a title starts with. Audio cannot be off, so a remembered
 * language the title lacks falls back to the file's default, unlike subtitles.
 *
 * - Among playable tracks, the best {@link languageRank} above 0 against the
 *   remembered language: exact tag first, then the primary subtag. Within a
 *   rank the file's `default` track wins, so a commentary listed before the
 *   main track in the same language is not picked; then the first in the list.
 * - Else the first playable track the file marks `default`.
 * - Else the first playable track; else null.
 *
 * @param tracks - The title's `mediaInfo.audioTracks`.
 * @param preference - What `readAudioPreference` returned.
 * @returns The chosen track's position in `tracks`, or null when none plays.
 *
 * @example
 * ```ts
 * const base = { forced: false, playable: true } as const;
 * const tracks = [
 *   { ...base, index: 1, language: "en", default: true },
 *   { ...base, index: 2, language: "pt", default: false },
 * ];
 * initialAudio(tracks, "pt-BR"); // 1, Portuguese by its primary subtag
 * initialAudio(tracks, "de"); // 0, the file's default
 * ```
 */
export function initialAudio(
  tracks: readonly AudioTrack[],
  preference: string | null,
): number | null {
  let best: number | null = null;
  let bestScore = 0;
  if (preference !== null) {
    tracks.forEach((track, position) => {
      const rank = isPlayable(track)
        ? languageRank(track.language, preference)
        : 0;
      // Rank dominates; `default` breaks a tie within one. Rank 0 never scores.
      const score = rank === 0 ? 0 : rank * 2 + (track.default ? 1 : 0);
      // Strictly greater, so the first track wins a remaining tie.
      if (score > bestScore) {
        best = position;
        bestScore = score;
      }
    });
  }
  if (best !== null) {
    return best;
  }
  const fallback = tracks.findIndex(
    (track) => isPlayable(track) && track.default,
  );
  if (fallback !== -1) {
    return fallback;
  }
  const first = tracks.findIndex(isPlayable);
  return first === -1 ? null : first;
}

/**
 * The menu text for a track: its language, then its title, then the forced
 * marker and the channel layout. Plain text — the title is untrusted.
 *
 * @param track - The track.
 * @returns E.g. `English — Commentary (stereo)` or `French (5.1)`.
 *
 * @example
 * ```ts
 * audioLabel({ index: 1, language: "fr", channels: 6, default: true, forced: false, playable: true });
 * // "French (5.1)"
 * ```
 */
export function audioLabel(track: AudioTrack): string {
  let label = isNonEmpty(track.language)
    ? languageName(track.language)
    : "Unknown language";
  if (isNonEmpty(track.title)) {
    label += ` — ${track.title}`;
  }
  if (track.forced) {
    label += " (forced)";
  }
  if (typeof track.channels === "number") {
    label += ` (${CHANNEL_NAMES[track.channels] ?? `${track.channels} ch`})`;
  }
  return label;
}

/**
 * The element's audio track list, where the browser has one.
 *
 * @param video - The media element.
 * @returns Its `audioTracks`, or undefined when the browser exposes none.
 *
 * @example
 * ```ts
 * const list = browserAudioTracks(video);
 * if (list !== undefined) enableAudioTrack(list, 1);
 * ```
 */
export function browserAudioTracks(
  video: HTMLMediaElement,
): BrowserAudioTrackList | undefined {
  const { audioTracks } = video as { audioTracks?: unknown };
  if (
    typeof audioTracks === "object" &&
    audioTracks !== null &&
    typeof (audioTracks as { length?: unknown }).length === "number"
  ) {
    return audioTracks as BrowserAudioTrackList;
  }
  return undefined;
}

/**
 * Switches the browser to one audio track, turning every other one off so
 * two languages never play over each other.
 *
 * The position is the server's (`mediaInfo.audioTracks`), so call this only
 * once the browser's list is known to line up with it, as the `Player` checks
 * by length. A position outside the list (or not an integer) is ignored, so
 * the browser keeps playing its current track rather than falling silent.
 *
 * @param list - The element's audio track list.
 * @param position - The track to play, a position in both lists.
 *
 * @example
 * ```ts
 * enableAudioTrack(list, 1);
 * ```
 */
export function enableAudioTrack(
  list: BrowserAudioTrackList,
  position: number,
): void {
  if (!Number.isInteger(position) || position < 0 || position >= list.length) {
    return;
  }
  for (let i = 0; i < list.length; i += 1) {
    const track = list[i];
    if (track !== undefined) {
      track.enabled = i === position;
    }
  }
}
