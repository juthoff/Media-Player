/**
 * Whether an optional text field of a server answer holds text. The contract
 * marks many strings optional, and some nullable too — a track's `language`
 * and `title`, an episode's `description`, a title's `imageId` — and an empty
 * string carries no more than an absent one. The player's menus, the
 * billboard's pick and the detail's episode list all ask through it.
 *
 * @param value - The field's value.
 * @returns True for a non-empty string; whitespace counts as text.
 *
 * @example
 * ```ts
 * isNonEmpty(track.language) ? track.language : "und";
 * ```
 */
export function isNonEmpty(value: string | null | undefined): value is string {
  return typeof value === "string" && value !== "";
}
