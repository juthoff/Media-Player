import type { components } from "@media-player/api-client";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];
/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];

/**
 * A series' seasons in the one order the client uses (#1340): by season
 * number, specials (0) first, each season's episodes by episode number. The
 * answer's own order is not trusted, so which episode a series starts with
 * (`primaryEpisode`) and which one follows another (`episodeChain`'s
 * `nextEpisode`) always agree.
 *
 * Pure: the series is left alone; each season is a copy with its episodes
 * sorted and every other field kept.
 *
 * @param series - The series, as `getSeries` answers it.
 * @returns Its seasons, ordered, with their episodes ordered.
 *
 * @example
 * ```ts
 * orderedSeasons(series).map((season) => season.number); // [0, 1, 2]
 * ```
 */
export function orderedSeasons(series: Series): Season[] {
  return [...series.seasons]
    .sort((a, b) => a.number - b.number)
    .map((season) => ({
      ...season,
      episodes: [...season.episodes].sort(
        (a, b) => a.episodeNumber - b.episodeNumber,
      ),
    }));
}
