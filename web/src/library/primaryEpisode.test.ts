/**
 * Tests for `primaryEpisode`, which picks the episode a series' detail offers
 * to play (#1306, #1329): the one the viewer is watching, else the one after
 * the last they finished, else the first regular episode, else the first
 * special.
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
 * 11. An episode's own unfinished progress makes it the pick when
 *     continue-watching does not list it (#1329): the returned `episode.id`,
 *     `season.id`, and `progress` being that very `Progress` object.
 * 12. The most recently played episode in progress wins across both
 *     sources: for a continue-watching item older than another episode's own
 *     progress, and the other way round, the returned `episode.id` and
 *     `progress` are the newer one's.
 * 13. An episode's own unfinished position of 0 still marks where the series
 *     was left (#77), as the continue-watching listing ranks it, but is not
 *     resumed from: the returned `episode.id` is that episode and `progress`
 *     is null.
 * 14. With nothing in progress, the episode after the most recently finished
 *     one is the pick, in `episodeChain`'s `nextEpisode` order (#1329): for two
 *     finished episodes, the returned `episode.id`, `season.id` and
 *     `progress` (null) — season 2's first when season 1's last is the newer,
 *     and season 1's second when season 1's first is the newer even though
 *     season 2's first is finished too.
 * 15. With the last regular episode, or the last special, the most recently
 *     finished, there is no episode after it, so the first regular episode
 *     is the pick: the returned `episode.id`, `season.id` and `progress`
 *     (null).
 * 16. Between an episode in progress and a finished one, the one written
 *     last decides (#54, ADR 0041): with the finished one newer, the
 *     returned `episode.id`, `season.id` and `progress` (null) are those of
 *     the episode after it, not the one in progress; with the one in progress
 *     newer, its `episode.id` and `progress`.
 * 17. An episode's own unfinished position the player would not resume from —
 *     Infinity or negative, as `resumePosition` rules (#1394) — still marks
 *     where the series was left, like scenario 13's 0 (#77), and is never
 *     resumed from: with nothing else watched, the returned `episode.id` is
 *     that episode and `progress` is null; and an Infinity position newer than
 *     a genuine one outranks it, so the returned `episode.id` is the newer
 *     one's and `progress` is null.
 * 18. Episodes after the most recently finished one that were finished too
 *     (watched out of order) are walked past, in `nextEpisode` order, to the
 *     first unfinished one (#1386): with season 1's first the newest
 *     finished, the returned `episode.id`, `season.id` and `progress` (null)
 *     are season 2's first when season 1's second was finished earlier, and
 *     season 2's second when season 2's first was too; when every later
 *     episode was finished, the pick stays the one directly after (season 1's
 *     second), played from the start.
 * 19. A continue-watching entry at a position the player would not resume
 *     from — 0, Infinity or negative, as `resumePosition` rules (#1422) — is
 *     not in progress: with nothing else watched, the returned `episode.id`
 *     is the first regular episode (though the entry names a later one) and
 *     `progress` is null.
 * 20. Such a refused entry does not hide the episode's own usable progress:
 *     the returned `episode.id`, and `progress` being the episode's own
 *     `Progress` rather than the entry.
 * 21. Such a refused entry does not outrank another episode in progress,
 *     even when the entry is newer: the returned `episode.id` and `progress`
 *     are the genuine one's.
 * 22. With only a refused entry and a finished episode, the pick falls
 *     through to the episode after the finished one: the returned
 *     `episode.id`, `season.id` and `progress` (null).
 * 23. End to end with `pickAction`, a series whose only entry sits at 0 is
 *     offered from the start: the returned `label` (`Play S1:E1`), `href`
 *     (the play route without a start) and `startOverHref` (null).
 * 24. When an episode has both an accepted continue-watching entry and its own
 *     progress, the newer `updatedAt` wins (#1432). Own progress newer and
 *     finished makes the episode finished, not watching: the returned
 *     `episode.id`, `season.id` and `progress` (null) are the next episode's
 *     by `nextEpisode`; and with another episode in progress (older than the
 *     entry, so older than the finish too), the pick still moves on to the
 *     episode after the finished one (#54): the returned `episode.id`,
 *     `season.id` and `progress` (null).
 * 25. Own progress newer and at 0 stands for the episode instead of the
 *     entry (#1432), so it is where the series was left (#77) but is not
 *     resumed: with nothing else watched, the returned `episode.id` is the one
 *     the entry names and `progress` is null — for a later episode and for
 *     the first regular one.
 * 26. Own progress newer, unfinished and past 0: the returned `episode.id`,
 *     and `progress` being the episode's own `Progress`, not the entry.
 * 27. The entry newer than the episode's own progress, unfinished or
 *     finished: the returned `episode.id`, and `progress` being the entry.
 * 28. Equal `updatedAt`, own unfinished or finished: the entry is kept, so
 *     the returned `episode.id` and `progress` being the entry.
 * 29. An unreadable own `updatedAt` against a readable entry: the returned
 *     `episode.id`, and `progress` being the entry.
 * 30. A finished episode written after the newest continue-watching entry of
 *     another moves the pick on, as the listing does (#54): the returned
 *     `episode.id`, `season.id` and `progress` (null) are the episode after
 *     the finished one.
 * 31. The episode moved on to keeps its own resumable record: `progress`
 *     being its own unfinished `Progress`, or being its continue-watching
 *     entry, while a newer episode elsewhere in the series is in progress;
 *     the returned `episode.id` and `season.id`.
 * 32. Moving on walks past episodes already finished to the first unfinished
 *     one, carrying its own record: the returned `episode.id`, `season.id`,
 *     and `progress` being that episode's own `Progress`.
 * 33. An episode moved on to whose only entry is the listing's at position 0
 *     plays from the start: the returned `episode.id` and `progress` (null).
 * 34. A finished episode that is the last of its chain (the last regular
 *     episode, or the last special) has nothing to move on to, so the episode
 *     in progress is resumed: the returned `episode.id` and `progress`.
 * 35. A finish written at the same instant as the newest episode in progress
 *     does not move the pick on: the returned `episode.id` and `progress`.
 * 36. The listing's moved-on entry (position 0, carrying the finished
 *     episode's `updatedAt`) and the series' own latest progress, that
 *     finished episode, agree: the returned `episode.id`, `season.id` and
 *     `progress` (null) are the entry's episode.
 * 37. The detail button agrees with the Continue watching card (#77): with
 *     S1:E1 finished, S1:E2 half watched before it, and S2:E2 opened and left
 *     at 0 after it, listed as the server sends it (S2:E2's entry at 0 first,
 *     then S1:E2's), the returned `episode.id` (S2:E2), `season.id` and
 *     `progress` (null); end to end with `pickAction`, the `label`
 *     (`Play S2:E2`), `href` (the play route without a start) and
 *     `startOverHref` (null).
 * 38. A newest own unfinished position of 0 still yields to a finish written
 *     after it when an episode follows (rule 2, #54): the returned
 *     `episode.id` and `season.id` are the episode after the finished one and
 *     `progress` is null.
 * 39. The episode rule 2 moves on to, whose own record is unfinished at 0, is
 *     played from the start: the returned `episode.id`, `season.id` and
 *     `progress` (null).
 *
 * Out of scope: rendering the pick (`detail/TitleDetail.test.tsx`). The
 * function is pure, so it has no side effects beyond scenario 9.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { routeHash } from "../route";
import { pickAction } from "./pickAction";
import { primaryEpisode } from "./primaryEpisode";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];

/** An episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** A viewer's position in an episode, as `getSeries` carries it on each one. */
type Progress = components["schemas"]["Progress"];

/**
 * Builds an episode's own progress, as `getSeries` carries it.
 *
 * @param itemId - The episode's id.
 * @param positionSeconds - Where the viewer stopped, of 3000 seconds.
 * @param completed - Whether they finished it.
 * @param updatedAt - When it was written.
 * @returns The progress.
 */
function position(
  itemId: string,
  positionSeconds: number,
  completed: boolean,
  updatedAt: string,
): Progress {
  return {
    itemType: "episode",
    itemId,
    positionSeconds,
    durationSeconds: 3000,
    completed,
    updatedAt,
  };
}

/**
 * Copies a series with `progress` set on the episodes it names.
 *
 * @param base - The series.
 * @param positions - The positions, each set on the episode its `itemId` names.
 * @returns The copy; `base` is left alone.
 */
function withProgress(base: Series, positions: Progress[]): Series {
  return {
    ...base,
    seasons: base.seasons.map((each) => ({
      ...each,
      episodes: each.episodes.map((ep) => {
        const found = positions.find((p) => p.itemId === ep.id);
        return found === undefined ? ep : { ...ep, progress: found };
      }),
    })),
  };
}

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

  it("picks an episode by its own unfinished progress when continue-watching does not list it", () => {
    // Asserts: episode.id, season.id, and progress being the episode's own Progress.
    const own = position("e-21", 900, false, "2026-08-14T20:15:00Z");

    const pick = primaryEpisode(withProgress(FULL, [own]), []);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.season.id).toBe("season-2");
    expect(pick?.progress).toBe(own);
  });

  it.each([
    {
      label: "an episode's own progress newer than a continue-watching item",
      listedAt: "2026-08-14T20:15:00Z",
      ownAt: "2026-08-15T20:15:00Z",
      want: "e-21",
    },
    {
      label: "a continue-watching item newer than an episode's own progress",
      listedAt: "2026-08-15T20:15:00Z",
      ownAt: "2026-08-14T20:15:00Z",
      want: "e-12",
    },
  ])(
    "picks the most recently played of $label",
    ({ listedAt, ownAt, want }) => {
      // Asserts: episode.id, and progress being the newer one's record.
      const listed = { ...inProgress("episode", "e-12"), updatedAt: listedAt };
      const own = position("e-21", 900, false, ownAt);

      const pick = primaryEpisode(withProgress(FULL, [own]), [listed]);

      expect(pick?.episode.id).toBe(want);
      expect(pick?.progress).toBe(want === "e-21" ? own : listed);
    },
  );

  it("picks the episode left at an unfinished position of 0, offered from the start", () => {
    // Asserts: episode.id and progress.
    const pick = primaryEpisode(
      withProgress(FULL, [position("e-22", 0, false, "2026-08-14T20:15:00Z")]),
      [],
    );

    expect(pick?.episode.id).toBe("e-22");
    expect(pick?.progress).toBeNull();
  });

  it.each([
    { label: "Infinity", seconds: Number.POSITIVE_INFINITY },
    { label: "negative", seconds: -5 },
  ])(
    "picks the episode left at an unfinished position of $label, offered from the start",
    ({ seconds }) => {
      // Asserts: episode.id and progress.
      const pick = primaryEpisode(
        withProgress(FULL, [
          position("e-22", seconds, false, "2026-08-14T20:15:00Z"),
        ]),
        [],
      );

      expect(pick?.episode.id).toBe("e-22");
      expect(pick?.progress).toBeNull();
    },
  );

  it("picks a newer position of Infinity over an older genuine one, offered from the start", () => {
    // Asserts: episode.id and progress.
    const genuine = position("e-21", 600, false, "2026-08-14T20:15:00Z");

    const pick = primaryEpisode(
      withProgress(FULL, [
        position(
          "e-12",
          Number.POSITIVE_INFINITY,
          false,
          "2026-08-15T20:15:00Z",
        ),
        genuine,
      ]),
      [],
    );

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.progress).toBeNull();
  });

  it.each([
    {
      label: "into the next season",
      older: "e-11",
      newer: "e-12",
      want: "e-21",
      season: "season-2",
    },
    {
      label: "by recency, not by how far the series got",
      older: "e-21",
      newer: "e-11",
      want: "e-12",
      season: "season-1",
    },
  ])(
    "picks the episode after the most recently finished one, $label",
    ({ older, newer, want, season: wantSeason }) => {
      // Asserts: episode.id, season.id and progress.
      const watched = withProgress(FULL, [
        position(older, 2990, true, "2026-08-14T20:15:00Z"),
        position(newer, 2990, true, "2026-08-15T20:15:00Z"),
      ]);

      const pick = primaryEpisode(watched, []);

      expect(pick?.episode.id).toBe(want);
      expect(pick?.season.id).toBe(wantSeason);
      expect(pick?.progress).toBeNull();
    },
  );

  it.each([
    { label: "the last regular episode", finished: "e-22" },
    { label: "the last special", finished: "e-01" },
  ])(
    "starts from the first regular episode when $label is the last finished",
    ({ finished }) => {
      // Asserts: episode.id, season.id and progress.
      const pick = primaryEpisode(
        withProgress(FULL, [
          position(finished, 2990, true, "2026-08-15T20:15:00Z"),
        ]),
        [],
      );

      expect(pick?.episode.id).toBe("e-11");
      expect(pick?.season.id).toBe("season-1");
      expect(pick?.progress).toBeNull();
    },
  );

  it.each([
    {
      label: "past one finished episode into the next season",
      earlier: ["e-12"],
      want: "e-21",
      season: "season-2",
    },
    {
      label: "past two finished episodes",
      earlier: ["e-12", "e-21"],
      want: "e-22",
      season: "season-2",
    },
    {
      label: "back to the one directly after when every later one is finished",
      earlier: ["e-12", "e-21", "e-22"],
      want: "e-12",
      season: "season-1",
    },
  ])(
    "walks the episodes after the most recently finished one $label",
    ({ earlier, want, season: wantSeason }) => {
      // Asserts: episode.id, season.id and progress.
      const watched = withProgress(FULL, [
        position("e-11", 2990, true, "2026-08-15T20:15:00Z"),
        ...earlier.map((id) =>
          position(id, 2990, true, "2026-08-14T20:15:00Z"),
        ),
      ]);

      const pick = primaryEpisode(watched, []);

      expect(pick?.episode.id).toBe(want);
      expect(pick?.season.id).toBe(wantSeason);
      expect(pick?.progress).toBeNull();
    },
  );

  it("moves on to the episode after a finished one written after the episode in progress", () => {
    // Asserts: episode.id, season.id and progress.
    const own = position("e-22", 900, false, "2026-08-14T20:15:00Z");

    const pick = primaryEpisode(
      withProgress(FULL, [
        own,
        position("e-11", 2990, true, "2026-08-20T20:15:00Z"),
      ]),
      [],
    );

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });

  it("resumes an episode in progress written after the most recently finished one", () => {
    // Asserts: episode.id and progress being the episode's own Progress.
    const own = position("e-22", 900, false, "2026-08-20T20:15:00Z");

    const pick = primaryEpisode(
      withProgress(FULL, [
        own,
        position("e-11", 2990, true, "2026-08-14T20:15:00Z"),
      ]),
      [],
    );

    expect(pick?.episode.id).toBe("e-22");
    expect(pick?.progress).toBe(own);
  });

  it.each([
    { label: "0", seconds: 0 },
    { label: "Infinity", seconds: Number.POSITIVE_INFINITY },
    { label: "negative", seconds: -5 },
  ])(
    "does not count a continue-watching entry at a position of $label as in progress",
    ({ seconds }) => {
      // Asserts: episode.id and progress.
      const entry = {
        ...inProgress("episode", "e-22"),
        positionSeconds: seconds,
      };

      const pick = primaryEpisode(FULL, [entry]);

      expect(pick?.episode.id).toBe("e-11");
      expect(pick?.progress).toBeNull();
    },
  );

  it("judges an episode by its own progress when its continue-watching entry sits at 0", () => {
    // Asserts: episode.id, and progress being the episode's own Progress.
    const entry = { ...inProgress("episode", "e-21"), positionSeconds: 0 };
    const own = position("e-21", 300, false, "2026-08-14T20:15:00Z");

    const pick = primaryEpisode(withProgress(FULL, [own]), [entry]);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.progress).toBe(own);
  });

  it("picks a genuine position over a newer continue-watching entry at 0", () => {
    // Asserts: episode.id and progress being the genuine episode's own Progress.
    const entry = {
      ...inProgress("episode", "e-12"),
      positionSeconds: 0,
      updatedAt: "2026-08-20T20:15:00Z",
    };
    const genuine = position("e-21", 900, false, "2026-08-14T20:15:00Z");

    const pick = primaryEpisode(withProgress(FULL, [genuine]), [entry]);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.progress).toBe(genuine);
  });

  it("picks the episode after the last finished one over a continue-watching entry at 0", () => {
    // Asserts: episode.id, season.id and progress.
    const entry = { ...inProgress("episode", "e-22"), positionSeconds: 0 };
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-14T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, [entry]);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });

  it("offers Play, not Resume, for a series whose only continue-watching entry sits at 0", () => {
    // Asserts: pickAction's label, href and startOverHref over the pick.
    const entry = { ...inProgress("episode", "e-22"), positionSeconds: 0 };

    const pick = primaryEpisode(FULL, [entry]);

    expect(pick === null ? null : pickAction(pick)).toEqual({
      label: "Play S1:E1",
      href: routeHash({ page: "play", item: { type: "episode", id: "e-11" } }),
      startOverHref: null,
    });
  });

  it("picks the episode after one whose own finished progress is newer than its continue-watching entry", () => {
    // Asserts: episode.id, season.id and progress.
    const entry = inProgress("episode", "e-12");
    const watched = withProgress(FULL, [
      position("e-12", 2990, true, "2026-08-15T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, [entry]);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.season.id).toBe("season-2");
    expect(pick?.progress).toBeNull();
  });

  it("moves on past one whose own finished progress is newer than its entry, over an older episode in progress", () => {
    // Asserts: episode.id, season.id and progress.
    const entry = inProgress("episode", "e-12");
    const other = position("e-22", 900, false, "2026-08-13T20:15:00Z");
    const watched = withProgress(FULL, [
      position("e-12", 2990, true, "2026-08-15T20:15:00Z"),
      other,
    ]);

    const pick = primaryEpisode(watched, [entry]);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.season.id).toBe("season-2");
    expect(pick?.progress).toBeNull();
  });

  it.each([
    { label: "a later episode", listed: "e-22" },
    { label: "the first regular episode", listed: "e-11" },
  ])(
    "picks $label by its own newer progress at 0, not its entry, offered from the start",
    ({ listed }) => {
      // Asserts: episode.id and progress.
      const entry = inProgress("episode", listed);
      const watched = withProgress(FULL, [
        position(listed, 0, false, "2026-08-15T20:15:00Z"),
      ]);

      const pick = primaryEpisode(watched, [entry]);

      expect(pick?.episode.id).toBe(listed);
      expect(pick?.progress).toBeNull();
    },
  );

  it("resumes from an episode's own progress when it is newer than its continue-watching entry", () => {
    // Asserts: episode.id, and progress being the episode's own Progress, not the entry.
    const entry = inProgress("episode", "e-21");
    const own = position("e-21", 900, false, "2026-08-15T20:15:00Z");

    const pick = primaryEpisode(withProgress(FULL, [own]), [entry]);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.progress).toBe(own);
  });

  it.each([
    { label: "unfinished", seconds: 900, completed: false },
    { label: "finished", seconds: 2990, completed: true },
  ])(
    "resumes from a continue-watching entry newer than the episode's own $label progress",
    ({ seconds, completed }) => {
      // Asserts: episode.id, and progress being the entry.
      const entry = {
        ...inProgress("episode", "e-21"),
        updatedAt: "2026-08-15T20:15:00Z",
      };
      const own = position("e-21", seconds, completed, "2026-08-14T20:15:00Z");

      const pick = primaryEpisode(withProgress(FULL, [own]), [entry]);

      expect(pick?.episode.id).toBe("e-21");
      expect(pick?.progress).toBe(entry);
    },
  );

  it.each([
    { label: "unfinished", seconds: 900, completed: false },
    { label: "finished", seconds: 2990, completed: true },
  ])(
    "keeps the continue-watching entry when the episode's own $label progress has the same updatedAt",
    ({ seconds, completed }) => {
      // Asserts: episode.id, and progress being the entry.
      const entry = inProgress("episode", "e-21");
      const own = position("e-21", seconds, completed, entry.updatedAt);

      const pick = primaryEpisode(withProgress(FULL, [own]), [entry]);

      expect(pick?.episode.id).toBe("e-21");
      expect(pick?.progress).toBe(entry);
    },
  );

  it.each([
    { label: "unfinished", seconds: 900, completed: false },
    { label: "finished", seconds: 2990, completed: true },
  ])(
    "keeps the continue-watching entry over the episode's own $label progress with an unreadable updatedAt",
    ({ seconds, completed }) => {
      // Asserts: episode.id, and progress being the entry.
      const entry = inProgress("episode", "e-21");
      const own = position("e-21", seconds, completed, "not a date");

      const pick = primaryEpisode(withProgress(FULL, [own]), [entry]);

      expect(pick?.episode.id).toBe("e-21");
      expect(pick?.progress).toBe(entry);
    },
  );

  it("moves on to the episode after one finished since another episode's continue-watching entry", () => {
    // Asserts: episode.id, season.id and progress.
    const entry = inProgress("episode", "e-22");
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-15T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, [entry]);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });

  it("carries the own progress of the episode it moves on to, over a newer episode in progress", () => {
    // Asserts: episode.id, season.id, and progress being the next episode's own Progress.
    const next = position("e-12", 900, false, "2026-08-14T20:15:00Z");
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-20T20:15:00Z"),
      next,
      position("e-22", 600, false, "2026-08-16T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, []);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBe(next);
  });

  it("carries the continue-watching entry of the episode it moves on to, over a newer episode in progress", () => {
    // Asserts: episode.id, season.id, and progress being the next episode's entry.
    const entry = inProgress("episode", "e-12");
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-20T20:15:00Z"),
      position("e-22", 600, false, "2026-08-16T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, [entry]);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBe(entry);
  });

  it("moves on past episodes already finished to one in progress, carrying its own progress", () => {
    // Asserts: episode.id, season.id, and progress being that episode's own Progress.
    const started = position("e-21", 900, false, "2026-08-14T20:15:00Z");
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-20T20:15:00Z"),
      position("e-12", 2990, true, "2026-08-10T20:15:00Z"),
      started,
      position("e-22", 600, false, "2026-08-16T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, []);

    expect(pick?.episode.id).toBe("e-21");
    expect(pick?.season.id).toBe("season-2");
    expect(pick?.progress).toBe(started);
  });

  it("plays the episode it moves on to from the start when its only entry is the listing's at 0", () => {
    // Asserts: episode.id and progress.
    const movedOn = {
      ...inProgress("episode", "e-12"),
      positionSeconds: 0,
      updatedAt: "2026-08-20T20:15:00Z",
    };
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-20T20:15:00Z"),
      position("e-22", 600, false, "2026-08-16T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, [movedOn]);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.progress).toBeNull();
  });

  it.each([
    { label: "the last regular episode", finished: "e-22" },
    { label: "the last special", finished: "e-01" },
  ])(
    "resumes the episode in progress when $label, finished since, has nothing after it",
    ({ finished }) => {
      // Asserts: episode.id and progress being the episode's own Progress.
      const own = position("e-12", 900, false, "2026-08-14T20:15:00Z");
      const watched = withProgress(FULL, [
        own,
        position(finished, 2990, true, "2026-08-20T20:15:00Z"),
      ]);

      const pick = primaryEpisode(watched, []);

      expect(pick?.episode.id).toBe("e-12");
      expect(pick?.progress).toBe(own);
    },
  );

  it("resumes the episode in progress when a finish was written at the same instant", () => {
    // Asserts: episode.id and progress being the episode's own Progress.
    const own = position("e-22", 900, false, "2026-08-15T20:15:00Z");
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-15T20:15:00Z"),
      own,
    ]);

    const pick = primaryEpisode(watched, []);

    expect(pick?.episode.id).toBe("e-22");
    expect(pick?.progress).toBe(own);
  });

  it("agrees with the listing's moved-on entry for the episode after the one just finished", () => {
    // Asserts: episode.id, season.id and progress.
    const movedOn = {
      ...inProgress("episode", "e-12"),
      positionSeconds: 0,
      updatedAt: "2026-08-15T20:15:00Z",
    };
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-15T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, [movedOn]);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });

  describe("agrees with the Continue watching card when the series was left at 0 (#77)", () => {
    /** S1:E2 half watched, before S1:E1 was finished. */
    const HALF_WATCHED_AT = "2026-08-14T20:15:00Z";
    /** S1:E1 finished. */
    const FINISHED_AT = "2026-08-15T20:15:00Z";
    /** S2:E2 opened and left at 0, after S1:E1 was finished. */
    const LEFT_AT_ZERO_AT = "2026-08-16T20:15:00Z";

    /** The series as `getSeries` answers it for the issue's example. */
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, FINISHED_AT),
      position("e-12", 1500, false, HALF_WATCHED_AT),
      position("e-22", 0, false, LEFT_AT_ZERO_AT),
    ]);

    /**
     * The listing as the server sends it, most recent first: S2:E2 at 0, the
     * series' newest row and so its card, then S1:E2 where it was left.
     */
    const listing: ContinueWatchingItem[] = [
      {
        ...inProgress("episode", "e-22"),
        positionSeconds: 0,
        updatedAt: LEFT_AT_ZERO_AT,
      },
      {
        ...inProgress("episode", "e-12"),
        positionSeconds: 1500,
        updatedAt: HALF_WATCHED_AT,
      },
    ];

    it("picks the episode the series was left at, at 0, from the start", () => {
      // Asserts: episode.id, season.id and progress.
      const pick = primaryEpisode(watched, listing);

      expect(pick?.episode.id).toBe("e-22");
      expect(pick?.season.id).toBe("season-2");
      expect(pick?.progress).toBeNull();
    });

    it("offers Play for that episode, with no Start over", () => {
      // Asserts: pickAction's label, href and startOverHref over the pick.
      const pick = primaryEpisode(watched, listing);

      expect(pick === null ? null : pickAction(pick)).toEqual({
        label: "Play S2:E2",
        href: routeHash({
          page: "play",
          item: { type: "episode", id: "e-22" },
        }),
        startOverHref: null,
      });
    });
  });

  it("moves on past a newest unfinished position of 0 when a finish is newer still", () => {
    // Asserts: episode.id, season.id and progress.
    const watched = withProgress(FULL, [
      position("e-22", 0, false, "2026-08-14T20:15:00Z"),
      position("e-11", 2990, true, "2026-08-15T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, []);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });

  it("plays the episode it moves on to from the start when its own record sits at 0", () => {
    // Asserts: episode.id, season.id and progress.
    const watched = withProgress(FULL, [
      position("e-11", 2990, true, "2026-08-15T20:15:00Z"),
      position("e-12", 0, false, "2026-08-14T20:15:00Z"),
    ]);

    const pick = primaryEpisode(watched, []);

    expect(pick?.episode.id).toBe("e-12");
    expect(pick?.season.id).toBe("season-1");
    expect(pick?.progress).toBeNull();
  });
});
