/**
 * Tests for `pickAction`, the one wording and route of a series' primary
 * button, shared by the billboard and the detail (#1392).
 *
 * Scenarios and the attributes each one checks:
 * 1. A pick with no progress plays from the start: the returned `label`
 *    (`Play S2:E4`), `href` (the play route without a start), `resume`
 *    (false) and `startOverHref` (null).
 * 2. A pick in progress resumes: the returned `label` (`Resume S2:E4`),
 *    `href` (the play route with `start: "resume"`), `resume` (true) and
 *    `startOverHref` (the play route with `start: "begin"`), for the
 *    episode's own progress and for a continue-watching entry.
 * 3. A special is labelled by its season 0: the returned `label` for S0:E1.
 *
 * Out of scope: how the buttons are drawn (`home/Billboard.test.tsx`,
 * `detail/TitleDetail.test.tsx`) and how the pick is chosen
 * (`primaryEpisode.test.ts`). The function is pure.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { routeHash } from "../route";
import { pickAction } from "./pickAction";
import type { EpisodePick } from "./primaryEpisode";

/** One episode as a season lists it. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];
/** An episode's own position. */
type Progress = components["schemas"]["Progress"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/**
 * Builds a pick of episode `e-1` of series `s-1`.
 *
 * @param seasonNumber - The episode's season.
 * @param episodeNumber - Its number in that season.
 * @param progress - Where it was left off, or null.
 * @returns The pick.
 */
function pick(
  seasonNumber: number,
  episodeNumber: number,
  progress: EpisodePick["progress"],
): EpisodePick {
  const episode: EpisodeSummary = {
    id: "e-1",
    seriesId: "s-1",
    seasonId: `season-${seasonNumber}`,
    seasonNumber,
    episodeNumber,
    title: "Pilot",
  };
  return {
    episode,
    season: {
      id: `season-${seasonNumber}`,
      seriesId: "s-1",
      number: seasonNumber,
      numberingMode: "season-relative",
      episodeCount: 1,
      episodes: [episode],
    },
    progress,
  };
}

/** The episode's own unfinished progress. */
const OWN: Progress = {
  itemType: "episode",
  itemId: "e-1",
  positionSeconds: 600,
  durationSeconds: 3000,
  completed: false,
  updatedAt: "2026-08-14T20:15:00Z",
};

/** The episode's continue-watching entry. */
const LISTED: ContinueWatchingItem = {
  itemType: "episode",
  itemId: "e-1",
  title: "Pilot",
  positionSeconds: 600,
  durationSeconds: 3000,
  updatedAt: "2026-08-14T20:15:00Z",
};

/** The item every pick here plays. */
const ITEM = { type: "episode", id: "e-1" } as const;

describe("pickAction", () => {
  it("plays a pick without progress from the start", () => {
    // Asserts: label, href, resume and startOverHref.
    expect(pickAction(pick(2, 4, null))).toEqual({
      label: "Play S2:E4",
      href: routeHash({ page: "play", item: ITEM }),
      resume: false,
      startOverHref: null,
    });
  });

  it.each([
    { label: "its own progress", progress: OWN },
    { label: "a continue-watching entry", progress: LISTED },
  ])("resumes a pick in progress by $label", ({ progress }) => {
    // Asserts: label, href, resume and startOverHref.
    expect(pickAction(pick(2, 4, progress))).toEqual({
      label: "Resume S2:E4",
      href: routeHash({ page: "play", item: ITEM, start: "resume" }),
      resume: true,
      startOverHref: routeHash({ page: "play", item: ITEM, start: "begin" }),
    });
  });

  it("labels a special by its season 0", () => {
    // Asserts: the returned label.
    expect(pickAction(pick(0, 1, null)).label).toBe("Play S0:E1");
  });
});
