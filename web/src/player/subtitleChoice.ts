import type { components } from "@media-player/api-client";

/** One subtitle track as `mediaInfo.subtitleTracks` lists it. */
export type SubtitleTrack = components["schemas"]["SubtitleTrack"];

/** The preference value that means the viewer turned subtitles off. */
export const SUBTITLES_OFF = "off";

/** Names language tags in English for the menu; built once, since construction is not free. */
const LANGUAGE_NAMES = new Intl.DisplayNames(["en"], { type: "language" });

/**
 * Whether an optional track field holds text. The contract marks `id`,
 * `language`, `title` and `unsupportedReason` nullable and optional, and an
 * empty string carries no more than an absent one.
 *
 * @param value - The field's value.
 * @returns True for a non-empty string.
 *
 * @example
 * ```ts
 * isNonEmpty(track.language) ? track.language : "und";
 * ```
 */
export function isNonEmpty(value: string | null | undefined): value is string {
  return typeof value === "string" && value !== "";
}

/**
 * Whether a track can be shown: only one converted to WebVTT carries an `id`
 * to fetch it with from `getSubtitle`.
 *
 * @param track - The track.
 * @returns True when `track.id` is a non-empty string.
 *
 * @example
 * ```ts
 * isSelectable({ source: "sidecar", id: "sb_1", default: false, forced: false, hearingImpaired: false }); // true
 * ```
 */
export function isSelectable(
  track: SubtitleTrack,
): track is SubtitleTrack & { id: string } {
  return isNonEmpty(track.id);
}

/**
 * Picks the track a title starts with.
 *
 * - `"off"` → none.
 * - A remembered language → the first selectable track in it that is neither
 *   forced nor SDH, else the first selectable one in it, else none. A
 *   language the title lacks means off, not the file's default: the viewer
 *   asked for that language, not for whatever the file prefers.
 * - No preference → the first selectable track the file marks `default`.
 *
 * @param tracks - The title's `mediaInfo.subtitleTracks`.
 * @param preference - What {@link readSubtitlePreference} returned.
 * @returns The chosen track's position in `tracks`, or null for off.
 *
 * @example
 * ```ts
 * const base = { source: "embedded", forced: false, hearingImpaired: false } as const;
 * const tracks = [
 *   { ...base, id: "sb_en", language: "en", default: true },
 *   { ...base, id: "sb_fr_signs", language: "fr", default: false, forced: true },
 *   { ...base, id: "sb_fr", language: "fr", default: false },
 * ];
 * initialSubtitle(tracks, "fr"); // 2, the plain French track over the forced one
 * initialSubtitle(tracks, null); // 0, the file's default
 * initialSubtitle(tracks, "off"); // null
 * ```
 */
export function initialSubtitle(
  tracks: readonly SubtitleTrack[],
  preference: string | null,
): number | null {
  if (preference === SUBTITLES_OFF) {
    return null;
  }
  /**
   * Finds the first selectable track that `match` accepts.
   *
   * @param match - The rule a track must meet besides being selectable.
   * @returns Its position in `tracks`, or null when none does.
   */
  const positionOf = (
    match: (track: SubtitleTrack) => boolean,
  ): number | null => {
    const position = tracks.findIndex(
      (track) => isSelectable(track) && match(track),
    );
    return position === -1 ? null : position;
  };
  if (preference === null) {
    return positionOf((track) => track.default);
  }
  return (
    positionOf(
      // INVARIANT: plain equality holds because the server canonicalises every tag
      // (naming.LanguageCode, #623); script and region are kept, so pt-BR never matches pt.
      (track) =>
        track.language === preference &&
        !track.forced &&
        !track.hearingImpaired,
    ) ?? positionOf((track) => track.language === preference)
  );
}

/**
 * Names a language tag in English, falling back to the tag itself when
 * `Intl.DisplayNames` refuses it.
 *
 * @param tag - A BCP 47 tag from the file, so untrusted.
 * @returns E.g. `French` for `fr`.
 */
function languageName(tag: string): string {
  try {
    return LANGUAGE_NAMES.of(tag) ?? tag;
  } catch {
    // A malformed tag throws a RangeError; showing it raw beats hiding the track.
    return tag;
  }
}

/**
 * The menu text for a track: its language, then its title, then the forced
 * and SDH markers. Plain text — the title is untrusted and is rendered as text.
 *
 * @param track - The track.
 * @returns E.g. `French — Signs (forced) (SDH)` or `Unknown language`.
 *
 * @example
 * ```ts
 * subtitleLabel({ source: "embedded", language: "en", title: "Commentary", default: false, forced: false, hearingImpaired: false });
 * // "English — Commentary"
 * ```
 */
export function subtitleLabel(track: SubtitleTrack): string {
  let label = isNonEmpty(track.language)
    ? languageName(track.language)
    : "Unknown language";
  if (isNonEmpty(track.title)) {
    label += ` — ${track.title}`;
  }
  if (track.forced) {
    label += " (forced)";
  }
  if (track.hearingImpaired) {
    label += " (SDH)";
  }
  return label;
}
