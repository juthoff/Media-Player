/**
 * Whether an optional track field holds text. The contract marks a subtitle's
 * `id`, `language`, `title` and `unsupportedReason`, and an audio track's
 * `language`, `title` and `playabilityReason`, nullable and optional, and an
 * empty string carries no more than an absent one. Shared by both menus.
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

/** Names language tags in English for the menus; built once, since construction is not free. */
const LANGUAGE_NAMES = new Intl.DisplayNames(["en"], { type: "language" });

/**
 * How well a track's language answers a remembered one:
 * - `2` — the same tag, ignoring case;
 * - `1` — the same primary subtag only, in either direction (`pt-BR` and `pt`,
 *   `pt-BR` and `pt-PT`), so a viewer who chose a regional variant still gets
 *   the language over nothing;
 * - `0` — another language, or a track without one.
 */
export type LanguageRank = 0 | 1 | 2;

/**
 * The primary subtag of a BCP 47 tag, lower-cased.
 *
 * @param tag - E.g. `pt-BR`.
 * @returns E.g. `pt`.
 */
function primarySubtag(tag: string): string {
  // split never returns []; `?? ""` is for noUncheckedIndexedAccess only.
  return tag.split("-", 1)[0]?.toLowerCase() ?? "";
}

/**
 * Ranks a track's language against the viewer's remembered one. Case is
 * ignored only defensively: the server canonicalises every tag (#623).
 *
 * @param trackTag - The track's `language`, which the contract makes optional.
 * @param preference - The remembered language tag; an empty one matches nothing.
 * @returns The {@link LanguageRank}.
 *
 * @example
 * ```ts
 * languageRank("pt-BR", "pt-BR"); // 2
 * languageRank("pt", "pt-BR"); // 1
 * languageRank("de", "en"); // 0
 * ```
 */
export function languageRank(
  trackTag: string | null | undefined,
  preference: string,
): LanguageRank {
  if (!isNonEmpty(trackTag) || preference === "") {
    return 0;
  }
  if (trackTag.toLowerCase() === preference.toLowerCase()) {
    return 2;
  }
  return primarySubtag(trackTag) === primarySubtag(preference) ? 1 : 0;
}

/**
 * Names a language tag in English, falling back to the tag itself when
 * `Intl.DisplayNames` refuses it.
 *
 * @param tag - A BCP 47 tag from the file, so untrusted.
 * @returns E.g. `French` for `fr`.
 *
 * @example
 * ```ts
 * languageName("fr"); // "French"
 * languageName("not a tag!"); // "not a tag!"
 * ```
 */
export function languageName(tag: string): string {
  try {
    return LANGUAGE_NAMES.of(tag) ?? tag;
  } catch {
    // A malformed tag throws a RangeError; showing it raw beats hiding the track.
    return tag;
  }
}
