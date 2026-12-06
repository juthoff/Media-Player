/**
 * Tests for `orderedSeasons`, the one ordering of a series' seasons and
 * episodes that `primaryEpisode` and the player's `nextEpisode` share (#1340).
 *
 * Scenarios and the attributes each one checks:
 * 1. Seasons are ordered by number, specials (0) first, whatever order the
 *    answer lists them in: the returned seasons' ids.
 * 2. Each season's episodes are ordered by episode number: the returned
 *    episodes' ids, season by season.
 * 3. A season keeps every field but its episodes' order: the returned
 *    season deep-equals the input season with its episodes sorted.
 * 4. The input is left alone: the series deep-equals a copy taken before the
 *    call.
 * 5. No seasons: the return is an empty array.
 *
 * Out of scope: which episode a series plays first (`primaryEpisode.test.ts`)
 * and which comes next (`player/nextEpisode.test.ts`).
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { orderedSeasons } from "./seasonOrder";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];

/** An episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/**
 * Builds an episode of series `s-1` with id `e-{season}{episode}`.
 *
 * @param seasonNumber - Its season's number.
 * @param episodeNumber - Its number within the season.
 * @returns The episode.
 */
function episode(seasonNumber: number, episodeNumber: number): EpisodeSummary {
  return {
    id: `e-${seasonNumber}${episodeNumber}`,
    seriesId: "s-1",
    seasonId: `season-${seasonNumber}`,
    seasonNumber,
    episodeNumber,
    title: `Episode ${seasonNumber}.${episodeNumber}`,
  };
}

/**
 * Builds a season of series `s-1` with id `season-{number}`.
 *
 * @param number - The season's number; 0 is the specials.
 * @param episodes - Its episodes, in the order the answer lists them.
 * @returns The season.
 */
function season(number: number, episodes: EpisodeSummary[]): Season {
  return {
    id: `season-${number}`,
    seriesId: "s-1",
    number,
    title: `Season title ${number}`,
    numberingMode: "season-relative",
    episodeCount: episodes.length,
    episodes,
  };
}

/**
 * Builds series `s-1` from its seasons.
 *
 * @param seasons - The seasons, in the order the answer lists them.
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

/** Seasons 2, 0 and 1, each with its episodes out of order. */
const SHUFFLED = series([
  season(2, [episode(2, 3), episode(2, 1), episode(2, 2)]),
  season(0, [episode(0, 2), episode(0, 1)]),
  season(1, [episode(1, 2), episode(1, 1)]),
]);

describe("orderedSeasons", () => {
  it("orders the seasons by number, specials first", () => {
    // Asserts: the returned seasons' ids.
    expect(orderedSeasons(SHUFFLED).map((each) => each.id)).toEqual([
      "season-0",
      "season-1",
      "season-2",
    ]);
  });

  it("orders each season's episodes by number", () => {
    // Asserts: the returned episodes' ids, season by season.
    expect(
      orderedSeasons(SHUFFLED).map((each) =>
        each.episodes.map((item) => item.id),
      ),
    ).toEqual([
      ["e-01", "e-02"],
      ["e-11", "e-12"],
      ["e-21", "e-22", "e-23"],
    ]);
  });

  it("keeps every other field of a season", () => {
    // Asserts: the returned season deep-equals the input with its episodes sorted.
    const [first] = orderedSeasons(
      series([season(1, [episode(1, 2), episode(1, 1)])]),
    );

    expect(first).toEqual(season(1, [episode(1, 1), episode(1, 2)]));
  });

  it("leaves the series unchanged", () => {
    // Asserts: the series deep-equals a copy taken before the call.
    const before: unknown = JSON.parse(JSON.stringify(SHUFFLED));

    orderedSeasons(SHUFFLED);

    expect(SHUFFLED).toEqual(before);
  });

  it("returns no seasons for a series without any", () => {
    // Asserts: the return is empty.
    expect(orderedSeasons(series([]))).toEqual([]);
  });
});
