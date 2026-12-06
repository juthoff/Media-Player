import { type Route, routeHash } from "../route";

/** What a play route plays: a movie or an episode, by id. */
type PlayItem = Extract<Route, { page: "play" }>["item"];

/** The routes of a title's primary button and its Start over. */
export interface PlayRoutes {
  /** The play route: resuming when asked to, else the plain route. */
  href: string;
  /** The route that plays from the start; null unless resuming. */
  startOverHref: string | null;
}

/**
 * The play routes of a movie or an episode (#1397), built once for a series'
 * pick (`pickAction`) and a movie (`movieAction`) alike: the plain play route
 * for a title not in progress, else the route that resumes it with the one
 * that starts it over beside it.
 *
 * @param item - The movie or episode to play.
 * @param resuming - Whether the title is in progress, so its button resumes.
 * @returns The primary route and, when resuming, the Start over route.
 *
 * @example
 * ```ts
 * playRoutes({ type: "movie", id: "42" }, true);
 * // { href: "#/play/movie/42?start=resume",
 * //   startOverHref: "#/play/movie/42?start=begin" }
 * ```
 */
export function playRoutes(item: PlayItem, resuming: boolean): PlayRoutes {
  return resuming
    ? {
        href: routeHash({ page: "play", item, start: "resume" }),
        startOverHref: routeHash({ page: "play", item, start: "begin" }),
      }
    : { href: routeHash({ page: "play", item }), startOverHref: null };
}
