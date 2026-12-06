/**
 * The `localStorage` key that records that the viewer dismissed the Add to
 * Home Screen banner (#1298). Its only value is `1`; nothing else is ever
 * stored under it.
 *
 * @example
 * ```ts
 * localStorage.getItem(HOME_SCREEN_HINT_DISMISSED_KEY); // "1" once dismissed
 * ```
 */
export const HOME_SCREEN_HINT_DISMISSED_KEY =
  "media-player.home-screen-hint-dismissed";

/** The value {@link writeHomeScreenHintDismissed} stores, the only one read as dismissed. */
const DISMISSED = "1";

/**
 * Whether the viewer has dismissed the banner in this browser. Storage that
 * refuses access reads as not dismissed, so the banner shows again rather
 * than the app crashing, as `readDeviceToken` does for the token.
 *
 * @returns True only when the dismissal is stored.
 *
 * @example
 * ```ts
 * const show = suggest && !readHomeScreenHintDismissed();
 * ```
 */
export function readHomeScreenHintDismissed(): boolean {
  try {
    return localStorage.getItem(HOME_SCREEN_HINT_DISMISSED_KEY) === DISMISSED;
  } catch {
    return false;
  }
}

/**
 * Records the dismissal. Storage that refuses the write (a private window, a
 * full quota) does not throw: the banner is hidden for this page anyway and
 * shows again on the next load.
 *
 * @returns True when stored, false when storage refused it.
 *
 * @example
 * ```ts
 * writeHomeScreenHintDismissed();
 * setDismissed(true);
 * ```
 */
export function writeHomeScreenHintDismissed(): boolean {
  try {
    localStorage.setItem(HOME_SCREEN_HINT_DISMISSED_KEY, DISMISSED);
    return true;
  } catch {
    return false;
  }
}
