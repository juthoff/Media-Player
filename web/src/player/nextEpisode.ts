import type { components } from "@media-player/api-client";

import { frameUrl, type ImageUrl } from "../library/cards";
import { routeHash } from "../route";
import { episodeLabel } from "../ui/format";

/** An episode as it appears inside a season. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** What the player offers to play next (#1310). */
export interface NextUp {
  /** The episode's id. */
  id: string;
  /** The episode's title; untrusted text. */
  title: string;
  /** Its place in the series, e.g. `S2:E4`. */
  episodeLabel: string;
  /** The route that plays it. */
  href: string;
  /** Its frame, when a scan generated one. */
  imageUrl?: string;
}

/**
 * What the player shows for the next episode: its title, label, play route
 * and frame.
 *
 * @param episode - The next episode.
 * @param imageUrl - Builds a frame's URL from its id: `boundImageUrl(client)`.
 * @returns The offer; `imageUrl` is left out when the episode has no frame,
 *   or one whose id the client refuses.
 *
 * @example
 * ```ts
 * toNextUp(episode, boundImageUrl(client)).href; // "#/play/episode/e-31"
 * ```
 */
export function toNextUp(episode: EpisodeSummary, imageUrl: ImageUrl): NextUp {
  const next: NextUp = {
    id: episode.id,
    title: episode.title,
    episodeLabel: episodeLabel(episode.seasonNumber, episode.episodeNumber),
    href: routeHash({
      page: "play",
      item: { type: "episode", id: episode.id },
    }),
  };
  // Through frameUrl: an id the client refuses loses its frame, never throws.
  const frame = frameUrl(episode.imageId, imageUrl);
  if (frame !== undefined) {
    next.imageUrl = frame;
  }
  return next;
}
