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
  const id = decodeId(encodedId);
  return id === null ? null : { type, id };
}

/**
 * Decodes one path segment of a hash, refusing what could retarget a request:
 * `%2e%2e` decodes to `..`, and a dot segment would point the API request the
 * id reaches at another route.
 *
 * @param segment - The still-encoded segment.
 * @returns The decoded id, or null for invalid percent-encoding or a dot segment.
 */
function decodeId(segment: string): string | null {
  let id: string;
  try {
    id = decodeURIComponent(segment);
  } catch {
    return null;
  }
  return id === "." || id === ".." ? null : id;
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

/** A page the top bar links to, and what a title's detail is drawn over. */
export type PageRoute =
  | { page: "home" }
  | { page: "movies" }
  | { page: "series" }
  | {
      page: "search";
      /** The text the viewer searched for, decoded; untrusted. */
      query: string;
    };

/**
 * Every screen the client shows, as {@link parseRoute} reads it from the URL
 * hash (ADR 0036). Ids are percent-decoded and never `.` or `..`.
 */
export type Route =
  | PageRoute
  | {
      page: "title";
      /** Whether `id` names a movie or a series. */
      type: "movie" | "series";
      /** The title's id, decoded. */
      id: string;
    }
  | {
      page: "play";
      /** The title to play. */
      item: PlaybackItem;
      /**
       * Where to start: `resume` from the saved position, `begin` from the
       * start. Absent when the link did not say, as on a card's Play.
       */
      start?: PlayStart;
    }
  | { page: "admin-pairing" };

/** Where a play route asks playback to start. */
export type PlayStart = "resume" | "begin";

/** A play route's optional query: `?start=resume` or `?start=begin`. */
const PLAY_QUERY = /^(#\/play\/[^?]*)(?:\?(.*))?$/;

/** `#/title/{movie|series}/{id}`, with `id` one non-empty, still-encoded segment. */
const TITLE_ROUTE = /^#\/title\/(movie|series)\/([^/]+)$/;

/** `#/search`, optionally followed by a query string. */
const SEARCH_ROUTE = /^#\/search(?:\?(.*))?$/;

/** The route every hash that names nothing else falls back to. */
const HOME: Route = { page: "home" };

/**
 * Reads the screen a URL hash names. Hash routing keeps the app one static
 * document, so the server needs no fallback for unknown paths (ADR 0031).
 *
 * @param hash - `window.location.hash`, including the leading `#`.
 * @returns The route; any hash it does not recognise, malformed ids included,
 *   is the home page.
 *
 * @example
 * ```ts
 * parseRoute("#/search?q=noir");      // { page: "search", query: "noir" }
 * parseRoute("#/title/series/a%2Fb"); // { page: "title", type: "series", id: "a/b" }
 * parseRoute("#/play/movie/42?start=resume");
 * // { page: "play", item: { type: "movie", id: "42" }, start: "resume" }
 * parseRoute("#/library");            // { page: "home" }
 * ```
 */
export function parseRoute(hash: string): Route {
  if (hash === "" || hash === "#" || hash === "#/") {
    return HOME;
  }
  if (hash === "#/movies") {
    return { page: "movies" };
  }
  if (hash === "#/series") {
    return { page: "series" };
  }
  if (isAdminPairingRoute(hash)) {
    return { page: "admin-pairing" };
  }
  const search = SEARCH_ROUTE.exec(hash);
  if (search !== null) {
    // URLSearchParams never throws: a malformed escape is kept as written.
    const query = new URLSearchParams(search[1] ?? "").get("q") ?? "";
    return { page: "search", query };
  }
  const title = TITLE_ROUTE.exec(hash);
  const titleType = title?.[1];
  const titleSegment = title?.[2];
  if (
    (titleType === "movie" || titleType === "series") &&
    titleSegment !== undefined
  ) {
    const id = decodeId(titleSegment);
    return id === null ? HOME : { page: "title", type: titleType, id };
  }
  // Group 1 is the play path without its query; any other hash goes to
  // parsePlayRoute whole, which refuses it.
  const play = PLAY_QUERY.exec(hash);
  const item = parsePlayRoute(play?.[1] ?? hash);
  if (item === null) {
    return HOME;
  }
  // Any other value, or none, leaves `start` out: the player's own default.
  const start = new URLSearchParams(play?.[2] ?? "").get("start");
  return start === "resume" || start === "begin"
    ? { page: "play", item, start }
    : { page: "play", item };
}

/**
 * Builds the hash that {@link parseRoute} reads back as `route`, so links are
 * never assembled by hand.
 *
 * @param route - The screen to link to.
 * @returns The hash, with ids and the query percent-encoded.
 *
 * @example
 * ```ts
 * routeHash({ page: "title", type: "movie", id: "a/b" }); // "#/title/movie/a%2Fb"
 * routeHash({ page: "search", query: "" });                // "#/search"
 * ```
 */
export function routeHash(route: Route): string {
  switch (route.page) {
    case "home":
      return "#/";
    case "movies":
      return "#/movies";
    case "series":
      return "#/series";
    case "search":
      return route.query === ""
        ? "#/search"
        : `#/search?q=${encodeURIComponent(route.query)}`;
    case "title":
      return `#/title/${route.type}/${encodeURIComponent(route.id)}`;
    case "play": {
      const path = `#/play/${route.item.type}/${encodeURIComponent(route.item.id)}`;
      return route.start === undefined ? path : `${path}?start=${route.start}`;
    }
    case "admin-pairing":
      return ADMIN_PAIRING_ROUTE;
  }
}
