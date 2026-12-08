import type { components } from "@media-player/api-client";

import { orderedSeasons } from "./seasonOrder";

/** A series with its seasons, as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** An episode as it appears inside a season. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** The season number of specials, which never chain into the regular seasons. */
const SPECIALS = 0;

/**
 * The episode after `episodeId` in `series` (#1310): the next by episode
 * number in its season, gaps included, else the first episode of the next
 * season that has any; null after the last episode, and for an id the
 * series does not hold.
 *
 * Seasons and episodes are ordered by number (`./seasonOrder`, the
 * order `primaryEpisode` uses too) rather than trusted in the answer's
 * order, and the input is never changed. Specials (season 0)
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
  const seasons = orderedSeasons(series);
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
