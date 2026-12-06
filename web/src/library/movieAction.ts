import type { components } from "@media-player/api-client";

import { formatClock } from "../ui/format";
import { type PlayRoutes, playRoutes } from "./playRoutes";
import { resumePosition } from "./resumePosition";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** What a movie's primary button does and says. */
export interface MovieAction extends PlayRoutes {
  /** The first word of its text: `Resume` when it resumes, else `Play`. */
  verb: "Play" | "Resume";
  /**
   * The rest of its text when it resumes, `from 31:20`; null for a plain
   * Play. Apart from `verb` because the detail draws it in its own style.
   */
  from: string | null;
}

/**
 * The one route and wording of a movie's primary button
 * (#1398, #1420), shared by the home billboard and the title detail so the
 * two never disagree, as `pickAction` is for a series: resuming from the
 * movie's position, with a Start over route beside it, when it is in progress
 * by the player's own rule (`resumePosition`), else playing it from the
 * start. The button reads `verb`, followed by a space and `from` when there
 * is one: `Resume from 31:20`, or `Play`.
 *
 * @param movie - The movie's id and its progress, from `getMovie`.
 * @returns The button's routes and its words.
 *
 * @example
 * ```ts
 * const { href, verb, from } = movieAction(movie);
 * const label = from === null ? verb : `${verb} ${from}`;
 * ```
 */
export function movieAction(
  movie: Pick<Movie, "id" | "progress">,
): MovieAction {
  const resumeAt = resumePosition(movie.progress);
  const resuming = resumeAt > 0;
  return {
    ...playRoutes({ type: "movie", id: movie.id }, resuming),
    verb: resuming ? "Resume" : "Play",
    from: resuming ? `from ${formatClock(resumeAt)}` : null,
  };
}
