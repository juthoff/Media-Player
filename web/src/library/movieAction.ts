import type { components } from "@media-player/api-client";

import { type PlayRoutes, playRoutes } from "./playRoutes";
import { resumePosition } from "./resumePosition";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** What a movie's primary button does. */
export interface MovieAction extends PlayRoutes {
  /** Where it resumes, in seconds; 0 when it plays from the start. */
  resumeAt: number;
}

/**
 * The one route and resume position of a movie's primary button (#1398),
 * shared by the home billboard and the title detail so the two never
 * disagree, as `pickAction` is for a series: resuming from the movie's
 * position, with a Start over route beside it, when it is in progress by the
 * player's own rule (`resumePosition`), else playing it from the start.
 *
 * @param movie - The movie's id and its progress, from `getMovie`.
 * @returns The button's routes and where it resumes.
 *
 * @example
 * ```ts
 * const { href, resumeAt } = movieAction(movie);
 * const label = resumeAt > 0 ? `Resume from ${formatClock(resumeAt)}` : "Play";
 * ```
 */
export function movieAction(
  movie: Pick<Movie, "id" | "progress">,
): MovieAction {
  const resumeAt = resumePosition(movie.progress);
  return {
    ...playRoutes({ type: "movie", id: movie.id }, resumeAt > 0),
    resumeAt,
  };
}
