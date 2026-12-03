import type { PlaybackItem } from "./player/usePlayback";

/** `#/play/{movie|episode}/{id}`, with `id` one non-empty, still-encoded segment. */
const PLAY_ROUTE = /^#\/play\/(movie|episode)\/([^/]+)$/;

/**
 * Reads the item to play out of a URL hash of the form `#/play/{type}/{id}`.
 *
 * A hash route keeps the app a single static document with no router
 * dependency; the library pages will decide on routing proper.
 *
 * @param hash - `window.location.hash`, including the leading `#`.
 * @returns The item, with its id percent-decoded, or null when the hash is
 *   not a play route, its id is not valid percent-encoding, or the id decodes
 *   to the dot segment `.` or `..`.
 *
 * @example
 * ```ts
 * parsePlayRoute("#/play/episode/a%2Fb"); // { type: "episode", id: "a/b" }
 * parsePlayRoute("#/library");            // null
 * ```
 */
export function parsePlayRoute(hash: string): PlaybackItem | null {
  const match = PLAY_ROUTE.exec(hash);
  const type = match?.[1];
  const encodedId = match?.[2];
  // The regex already guarantees both on a match; this re-check narrows `type` to ItemType for TypeScript.
  if ((type !== "movie" && type !== "episode") || encodedId === undefined) {
    return null;
  }
  let id: string;
  try {
    id = decodeURIComponent(encodedId);
  } catch {
    return null;
  }
  // `%2e%2e` decodes to `..`: a dot segment would retarget the API request.
  return id === "." || id === ".." ? null : { type, id };
}

/** The admin screen's hash, matched exactly. */
const ADMIN_PAIRING_ROUTE = "#/admin/pairing";

/**
 * Whether a URL hash opens the admin screen that issues pairing codes (#1007).
 *
 * Matched exactly, with no parameters: nothing the screen handles (the admin
 * token, the issued code) may ever travel in the URL.
 *
 * @param hash - `window.location.hash`, including the leading `#`.
 * @returns True only for `#/admin/pairing`.
 *
 * @example
 * ```ts
 * isAdminPairingRoute("#/admin/pairing");  // true
 * isAdminPairingRoute("#/admin/pairing/"); // false
 * ```
 */
export function isAdminPairingRoute(hash: string): boolean {
  return hash === ADMIN_PAIRING_ROUTE;
}
