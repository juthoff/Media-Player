/**
 * Tests for `watchedOf`, how much of an episode the detail's list shows as
 * watched (#1395).
 *
 * Scenarios and the attributes each one checks:
 * 1. Nothing to show: the return is null without progress, and for a zero
 *    duration (no fraction, rather than a division by zero).
 * 2. A finished episode is all watched wherever it stopped: the return is 100
 *    for the episode's own `Progress` with `completed`, at 95% and at 10%.
 * 3. An unfinished position is its rounded share of the duration: the return
 *    for the episode's own unfinished `Progress` and for a continue-watching
 *    entry (which carries no `completed`).
 *
 * Out of scope: how the bar is drawn (`TitleDetail.test.tsx`) and the
 * rounding itself (`ui/format.test.ts`). The function is pure.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { watchedOf } from "./watchedOf";

/** An episode's own position, as `getSeries` carries it. */
type Progress = components["schemas"]["Progress"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/**
 * Builds an episode's own progress record.
 *
 * @param positionSeconds - Where the viewer stopped.
 * @param durationSeconds - The episode's runtime.
 * @param completed - Whether the episode was finished.
 * @returns The progress.
 */
function own(
  positionSeconds: number,
  durationSeconds: number,
  completed = false,
): Progress {
  return {
    itemType: "episode",
    itemId: "e-1",
    positionSeconds,
    durationSeconds,
    completed,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

/**
 * Builds a continue-watching entry for an episode.
 *
 * @param positionSeconds - Where the viewer stopped.
 * @param durationSeconds - The episode's runtime.
 * @returns The entry.
 */
function listed(
  positionSeconds: number,
  durationSeconds: number,
): ContinueWatchingItem {
  return {
    itemType: "episode",
    itemId: "e-1",
    title: "Pilot",
    positionSeconds,
    durationSeconds,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

describe("watchedOf", () => {
  it.each([
    { label: "no progress", progress: undefined },
    { label: "a zero duration", progress: own(30, 0) },
    { label: "a listed entry of zero duration", progress: listed(30, 0) },
  ])("shows nothing for $label", ({ progress }) => {
    // Asserts: the return is null.
    expect(watchedOf(progress)).toBeNull();
  });

  it.each([2850, 300])(
    "shows a finished episode stopped at %s of 3000 seconds as all watched",
    (position) => {
      // Asserts: the return is 100.
      expect(watchedOf(own(position, 3000, true))).toBe(100);
    },
  );

  it.each([
    { label: "its own unfinished progress", progress: own(750, 3000) },
    { label: "a continue-watching entry", progress: listed(1000, 3000) },
  ])("shows the watched share of $label", ({ progress }) => {
    // Asserts: the returned rounded percentage.
    expect(watchedOf(progress)).toBe(
      Math.round((progress.positionSeconds / progress.durationSeconds) * 100),
    );
  });
});
