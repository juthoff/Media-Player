import { routeHash } from "../route";
import { episodeLabel } from "../ui/format";
import type { EpisodePick } from "./primaryEpisode";

/** What a series' primary button does for its pick. */
export interface PickAction {
  /** Its text and accessible name: `Play S1:E1` or `Resume S2:E3`. */
  label: string;
  /** The play route it opens, resuming when the pick is in progress. */
  href: string;
  /** Whether the pick is in progress, so the button resumes it. */
  resume: boolean;
  /** The route that plays the pick from the start; null unless it resumes. */
  startOverHref: string | null;
}

/**
 * The one wording and route of a series' primary button for its pick
 * (#1392), shared by the home billboard and the title detail so the two never
 * disagree: `Resume S2:E3` resuming the episode when the pick carries
 * progress, with a Start over route beside it, else `Play S1:E1` from the
 * start.
 *
 * @param pick - The episode from `primaryEpisode`.
 * @returns The button's label and routes.
 *
 * @example
 * ```ts
 * const { href, label } = pickAction(pick);
 * ```
 */
export function pickAction(pick: EpisodePick): PickAction {
  const item = { type: "episode", id: pick.episode.id } as const;
  const episode = episodeLabel(
    pick.episode.seasonNumber,
    pick.episode.episodeNumber,
  );
  return pick.progress === null
    ? {
        label: `Play ${episode}`,
        href: routeHash({ page: "play", item }),
        resume: false,
        startOverHref: null,
      }
    : {
        label: `Resume ${episode}`,
        href: routeHash({ page: "play", item, start: "resume" }),
        resume: true,
        startOverHref: routeHash({ page: "play", item, start: "begin" }),
      };
}
