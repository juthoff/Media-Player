import type { components } from "@media-player/api-client";

import { orderedSeasons } from "./seasonOrder";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];
/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];
/** One episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** The episode a series' primary button plays, where it sits, and how far it got. */
export interface EpisodePick {
  /** The episode. */
  episode: EpisodeSummary;
  /** The season it belongs to. */
  season: Season;
  /** Its continue-watching entry when it is in progress; null otherwise. */
  progress: ContinueWatchingItem | null;
}

/**
 * Picks the episode a series' Play or Resume button starts (#1306):
 *
 * 1. the series' episode most recently played and not finished, from the
 *    continue-watching listing (most recent first);
 * 2. otherwise the first episode of the first numbered season (1 and up)
 *    that has one, so a specials season is not where a newcomer starts;
 * 3. otherwise the first episode of any season.
 *
 * "The episode after the last one finished" is not knowable here: the
 * listings say nothing of finished episodes, so a viewer who finished an
 * episode and has none in progress starts from the first again.
 *
 * "First" is by number (`orderedSeasons`, the order the player's
 * `nextEpisode` follows too), never the answer's own order; the returned
 * season is that ordered copy, with its episodes sorted.
 *
 * Pure: the same series and listing give the same pick.
 *
 * @param series - The series with its seasons and episodes, in any order.
 * @param continueWatching - The titles in progress, most recent first.
 * @returns The pick, or null for a series with no episodes.
 *
 * @example
 * ```ts
 * const pick = primaryEpisode(series, data.continueWatching);
 * pick?.progress === null ? "Play" : "Resume";
 * ```
 */
export function primaryEpisode(
  series: Series,
  continueWatching: readonly ContinueWatchingItem[],
): EpisodePick | null {
  const seasons = orderedSeasons(series);
  const located = new Map<
    string,
    { episode: EpisodeSummary; season: Season }
  >();
  for (const season of seasons) {
    for (const episode of season.episodes) {
      located.set(episode.id, { episode, season });
    }
  }
  for (const item of continueWatching) {
    const found =
      item.itemType === "episode" ? located.get(item.itemId) : undefined;
    if (found !== undefined) {
      return { ...found, progress: item };
    }
  }
  const season =
    seasons.find((each) => each.number >= 1 && each.episodes.length > 0) ??
    seasons.find((each) => each.episodes.length > 0);
  const episode = season?.episodes[0];
  return season === undefined || episode === undefined
    ? null
    : { episode, season, progress: null };
}
