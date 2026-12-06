/**
 * Tests for `primaryEpisode`, which picks the episode a series' detail offers
 * to play (#1306): the one the viewer is watching, else the first regular
 * episode, else the first special.
 *
 * Scenarios and the attributes each one checks:
 * 1. An episode of this series in progress is the pick: the returned
 *    `episode.id`, `season.id`, and `progress` being that very
 *    continue-watching item.
 * 2. The most recent match wins: over a list holding a movie, another
 *    series' episode, then two of this series' episodes, the returned
 *    `episode.id` and `progress` are the first of this series' two.
 * 3. A movie item never matches, even with an episode's id: the returned
 *    `episode.id` is the first regular episode and `progress` is null.
 * 4. A special in progress is the pick too: the returned `episode.id`,
 *    `season.id` (season 0) and `progress`.
 * 5. With nothing in progress, the first episode of the first regular
 *    season is the pick, a specials season listed first skipped: the
 *    returned `episode.id`, `season.id` and `progress` (null).
 * 6. A regular season with no episodes is skipped: the returned `episode.id`
 *    and `season.id` come from the next regular season.
 * 7. Only specials: the returned `episode.id` and `season.id` are the first
 *    special's.
 * 8. No episodes anywhere: the return is null for no seasons, and for
 *    seasons that hold none even with an item in progress.
 * 9. The inputs are left alone: the series and the list deep-equal copies
 *    taken before the call.
 * 10. The answer's order is not trusted (#1340): for seasons listed 2, 0, 1
 *     with their episodes out of order, the returned `episode.id` and
 *     `season.id` are the lowest-numbered episode of season 1.
 *
 * Out of scope: rendering the pick (`detail/TitleDetail.test.tsx`). The
 * function is pure, so it has no side effects beyond scenario 9.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { primaryEpisode } from "./primaryEpisode";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];

/** An episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/**
 * Builds an episode of series `s-1`.
 *
 * @param id - The episode's id.
 * @param seasonNumber - Its season's number; the season's id is `season-{n}`.
 * @param episodeNumber - Its number within the season.
 * @returns The episode.
 */
function episode(
  id: string,
  seasonNumber: number,
  episodeNumber: number,
): EpisodeSummary {
  return {
    id,
    seriesId: "s-1",
    seasonId: `season-${seasonNumber}`,
    seasonNumber,
    episodeNumber,
    title: `Episode ${id}`,
  };
}

/**
 * Builds a season of series `s-1` with id `season-{number}`.
 *
 * @param number - The season's number; 0 is the specials.
 * @param episodes - Its episodes.
 * @returns The season.
 */
function season(number: number, episodes: EpisodeSummary[]): Season {
  return {
    id: `season-${number}`,
    seriesId: "s-1",
    number,
    numberingMode: "season-relative",
    episodeCount: episodes.length,
    episodes,
  };
}

/**
 * Builds series `s-1` from its seasons.
 *
 * @param seasons - The seasons, in the order the server lists them.
 * @returns The series.
 */
function series(seasons: Season[]): Series {
  return {
    id: "s-1",
    libraryId: "lib-2",
    title: "Inspector Morse",
    seasonCount: seasons.length,
    episodeCount: seasons.reduce((sum, each) => sum + each.episodes.length, 0),
    seasons,
    addedAt: "2026-08-01T09:00:00Z",
    updatedAt: "2026-08-01T09:00:00Z",
  };
}

/**
 * Builds a continue-watching item.
 *
 * @param itemType - Movie or episode.
 * @param itemId - The title's id.
 * @returns The item, a quarter watched.
 */
function inProgress(
  itemType: ContinueWatchingItem["itemType"],
  itemId: string,
): ContinueWatchingItem {
  return {
    itemType,
    itemId,
    title: `Title ${itemId}`,
    positionSeconds: 750,
    durationSeconds: 3000,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

/** A specials season listed first, then two regular seasons of two episodes each. */
const FULL = series([
  season(0, [episode("e-01", 0, 1)]),
  season(1, [episode("e-11", 1, 1), episode("e-12", 1, 2)]),
  season(2, [episode("e-21", 2, 1), episode("e-22", 2, 2)]),
]);

describe("primaryEpisode", () => {
  it("picks this series' episode in progress, with its season and the item", () => {
    // Asserts: episode.id, season.id, and progress being the item itself.
    const item = inProgress("episode", "e-22");

    const pick = primaryEpisode(FULL, [item]);

    expect(pick?.episode.id).toBe("e-22");
    expect(pick?.season.id).toBe("season-2");
    expect(pick?.progress).toBe(item);
  });

  it("picks the first of this series' episodes in the list, skipping movies and other series", () => {
    // Asserts: episode.id, season.id and progress.
    const recent = inProgress("episode", "e-12");
    const list = [
      inProgress("movie", "m-1"),
      inProgress("episode", "other-series-e-1"),
      recent,
      inProgress("episode", "e-22"),
    ];

    const pick = primaryEpisode(FULL, list);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBe(recent);
  });

  it("ignores a movie item that carries one of this series' episode ids", () => {
    // Asserts: episode.id and progress.
    const pick = primaryEpisode(FULL, [inProgress("movie", "e-22")]);

    expect(pick?.episode.id).toBe("e-11");
    expect(pick?.progress).toBeNull();
  });

  it("picks a special in progress", () => {
    // Asserts: episode.id, season.id and progress.
    const item = inProgress("episode", "e-01");

    const pick = primaryEpisode(FULL, [item]);

    expect(pick?.episode.id).toBe("e-01");
    expect(pick?.season.id).toBe("season-0");
    expect(pick?.progress).toBe(item);
  });

  it("picks the first regular episode when nothing is in progress, skipping the specials", () => {
    // Asserts: episode.id, season.id and progress.
    const pick = primaryEpisode(FULL, []);

    expect(pick?.episode.id).toBe("e-11");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });

  it("skips a regular season with no episodes", () => {
    // Asserts: episode.id, season.id and progress.
    const gappy = series([
      season(0, [episode("e-01", 0, 1)]),
      season(1, []),
      season(2, [episode("e-21", 2, 1)]),
    ]);

    const pick = primaryEpisode(gappy, []);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.season.id).toBe("season-2");
    expect(pick?.progress).toBeNull();
  });

  it("picks the first special when there are only specials", () => {
    // Asserts: episode.id, season.id and progress.
    const specials = series([
      season(0, [episode("e-01", 0, 1), episode("e-02", 0, 2)]),
    ]);

    const pick = primaryEpisode(specials, []);

    expect(pick?.episode.id).toBe("e-01");
    expect(pick?.season.id).toBe("season-0");
    expect(pick?.progress).toBeNull();
  });

  it.each([
    { label: "no seasons", seasons: [] },
    { label: "only empty seasons", seasons: [season(0, []), season(1, [])] },
  ])("picks nothing for a series with $label", ({ seasons }) => {
    // Asserts: the return is null.
    expect(
      primaryEpisode(series(seasons), [inProgress("episode", "e-11")]),
    ).toBeNull();
  });

  it("leaves the series and the list unchanged", () => {
    // Asserts: the series and the list deep-equal copies taken before the call.
    const list = [inProgress("movie", "m-1"), inProgress("episode", "e-22")];
    const seriesBefore: unknown = JSON.parse(JSON.stringify(FULL));
    const listBefore: unknown = JSON.parse(JSON.stringify(list));

    primaryEpisode(FULL, list);

    expect(FULL).toEqual(seriesBefore);
    expect(list).toEqual(listBefore);
  });

  it("orders seasons and episodes by number, not by the answer's order", () => {
    // Asserts: episode.id, season.id and progress.
    const shuffled = series([
      season(2, [episode("e-21", 2, 1)]),
      season(0, [episode("e-01", 0, 1)]),
      season(1, [episode("e-12", 1, 2), episode("e-11", 1, 1)]),
    ]);

    const pick = primaryEpisode(shuffled, []);

    expect(pick?.episode.id).toBe("e-11");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });
});
