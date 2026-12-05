import type { components } from "@media-player/api-client";

import { frameUrl } from "../library/cards";
import { routeHash } from "../route";
import { episodeLabel } from "../ui/format";

/** A series with its seasons, as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** An episode as it appears inside a season. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** The season number of specials, which never chain into the regular seasons. */
const SPECIALS = 0;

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
 * The episode after `episodeId` in `series` (#1310): the next by episode
 * number in its season, gaps included, else the first episode of the next
 * season that has any; null after the last episode, and for an id the
 * series does not hold.
 *
 * Seasons and episodes are ordered by number here rather than trusted in
 * the answer's order, and the input is never changed. Specials (season 0)
 * form their own chain: the last special leads nowhere, and a regular
 * season's last episode skips them. A season placed only by its files'
 * embedded tags, with no folder and no title, is an ordinary season.
 *
 * @param series - The series, as `getSeries` answers it.
 * @param episodeId - The episode playing now.
 * @returns The next episode, or null.
 *
 * @example
 * ```ts
 * nextEpisode(series, "e-23")?.id; // "e-31": season 2 ended, season 3 begins
 * ```
 */
export function nextEpisode(
  series: Series,
  episodeId: string,
): EpisodeSummary | null {
  const seasons = [...series.seasons]
    .sort((a, b) => a.number - b.number)
    .map((season) => ({
      number: season.number,
      episodes: [...season.episodes].sort(
        (a, b) => a.episodeNumber - b.episodeNumber,
      ),
    }));
  const seasonIndex = seasons.findIndex((season) =>
    season.episodes.some((episode) => episode.id === episodeId),
  );
  const current = seasons[seasonIndex];
  if (current === undefined) {
    return null;
  }
  const position = current.episodes.findIndex(
    (episode) => episode.id === episodeId,
  );
  const inSeason = current.episodes[position + 1];
  if (inSeason !== undefined) {
    return inSeason;
  }
  if (current.number === SPECIALS) {
    return null;
  }
  for (const season of seasons.slice(seasonIndex + 1)) {
    const first = season.episodes[0];
    if (season.number !== SPECIALS && first !== undefined) {
      return first;
    }
  }
  return null;
}

/**
 * What the player shows for the next episode: its title, label, play route
 * and frame.
 *
 * @param episode - The next episode.
 * @param imageUrl - Builds a frame's URL from its id, as `ApiClient.imageUrl`.
 * @returns The offer; `imageUrl` is left out when the episode has no frame,
 *   or one whose id the client refuses.
 *
 * @example
 * ```ts
 * toNextUp(episode, client.imageUrl).href; // "#/play/episode/e-31"
 * ```
 */
export function toNextUp(
  episode: EpisodeSummary,
  imageUrl: (id: string) => string,
): NextUp {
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
