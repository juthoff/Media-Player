import type { components } from "@media-player/api-client";

/**
 * `#/play/{movie|episode}/{id}` and an optional query, with `id` one
 * non-empty, still-encoded segment. Group 3 is the query, without its `?`.
 */
const PLAY_ROUTE = /^#\/play\/(movie|episode)\/([^/?]+)(?:\?(.*))?$/;

/** The item types {@link PLAY_ROUTE} admits. */
const PLAY_TYPES = ["movie", "episode"] as const;

/** `#/title/{movie|series}/{id}`, with `id` one non-empty, still-encoded segment. */
const TITLE_ROUTE = /^#\/title\/(movie|series)\/([^/]+)$/;

/** The title types {@link TITLE_ROUTE} admits. */
const TITLE_TYPES = ["movie", "series"] as const;

/**
 * Reads the type and the id out of a match of {@link PLAY_ROUTE} or
 * {@link TITLE_ROUTE}, whose group 1 is the type and group 2 the
 * still-encoded id: {@link parseRoute}'s reader for both routes.
 *
 * @param match - What the route's pattern matched, or null when it did not.
 * @param types - The types the route admits. The pattern already guarantees
 *   one of them on a match; finding it here narrows the string to `T`.
 * @returns The type and the percent-decoded id, or null when there is no
 *   match, the id is not valid percent-encoding, or it decodes to the dot
 *   segment `.` or `..`.
 */
function typedId<T extends string>(
  match: RegExpExecArray | null,
  types: readonly T[],
): { type: T; id: string } | null {
  const type = types.find((candidate) => candidate === match?.[1]);
  const segment = match?.[2];
  if (type === undefined || segment === undefined) {
    return null;
  }
  const id = decodeId(segment);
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

/**
 * The hash of the admin screen that issues pairing codes (#1007), matched
 * exactly, with no parameters: nothing the screen handles (the admin token,
 * the issued code) may ever travel in the URL.
 */
const ADMIN_PAIRING_ROUTE = "#/admin/pairing";

/**
 * The hash of the operator's rescan screen (#11), matched exactly with no
 * parameters, like {@link ADMIN_PAIRING_ROUTE}: the admin token it takes may
 * never travel in the URL.
 */
const ADMIN_SCAN_ROUTE = "#/admin/scan";

/**
 * The hash of the screen where a Home Assistant user approves a waiting
 * device (#5), matched exactly: the user types the code, since a fragment on
 * the panel URL never reaches the add-on's page, so no code rides in the URL.
 */
const APPROVE_ROUTE = "#/approve";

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

/** The title to play: the contract's item type and its id. */
export interface PlaybackItem {
  /** Whether `id` names a movie or an episode. */
  type: components["schemas"]["ItemType"];
  /** The item's id, as the API returns it. */
  id: string;
}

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
  | { page: "admin-pairing" }
  | { page: "admin-scan" }
  | { page: "approve" };

/** Where a play route asks playback to start. */
export type PlayStart = "resume" | "begin";

/** `#/search`, optionally followed by a query string. */
const SEARCH_ROUTE = /^#\/search(?:\?(.*))?$/;

/** The route every hash that names nothing else falls back to. */
const HOME: Route = { page: "home" };

/**
 * Reads the screen a URL hash names. Hash routing keeps the app one static
 * document with no router dependency, so the server needs no fallback for
 * unknown paths (ADR 0031).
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
  if (hash === ADMIN_PAIRING_ROUTE) {
    return { page: "admin-pairing" };
  }
  if (hash === ADMIN_SCAN_ROUTE) {
    return { page: "admin-scan" };
  }
  if (hash === APPROVE_ROUTE) {
    return { page: "approve" };
  }
  const search = SEARCH_ROUTE.exec(hash);
  if (search !== null) {
    // URLSearchParams never throws: a malformed escape is kept as written.
    const query = new URLSearchParams(search[1] ?? "").get("q") ?? "";
    return { page: "search", query };
  }
  const title = TITLE_ROUTE.exec(hash);
  if (title !== null) {
    const titled = typedId(title, TITLE_TYPES);
    return titled === null ? HOME : { page: "title", ...titled };
  }
  const play = PLAY_ROUTE.exec(hash);
  const item = typedId(play, PLAY_TYPES);
  if (item === null) {
    return HOME;
  }
  // Any other value, or none, leaves `start` out: the player's own default.
  const start = new URLSearchParams(play?.[3] ?? "").get("start");
  return start === "resume" || start === "begin"
    ? { page: "play", item, start }
    : { page: "play", item };
}

/**
 * Shows the screen `href` names in place of the current one: the current
 * history entry is replaced, never a new one pushed, so Back skips the screen
 * being left (#32). Used wherever going on must not leave a way back: leaving
 * the player, the next episode, closing a detail opened directly, and typing
 * on the search page.
 *
 * @param href - The hash to show, as {@link routeHash} builds it.
 *
 * @example
 * ```ts
 * replaceRoute(routeHash({ page: "home" }));
 * ```
 */
export function replaceRoute(href: string): void {
  window.location.replace(href);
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
    case "admin-scan":
      return ADMIN_SCAN_ROUTE;
    case "approve":
      return APPROVE_ROUTE;
  }
}
