/**
 * Tests for `resumePosition`, the one rule for where a title in progress
 * resumes, shared by the player and the detail's Resume button (#1340).
 *
 * Scenarios and the attributes each one checks:
 * 1. A started, unfinished title resumes at its position: the return for a
 *    whole and a fractional position.
 * 2. Nothing to resume: the return is 0 without progress, for a completed
 *    title, and for a position of 0.
 * 3. A position that is not a finite number starts over (`1e999` parses as
 *    Infinity, which `currentTime` throws on): the return is 0 for `NaN`,
 *    `Infinity` and `-Infinity`.
 * 4. A negative position starts over: the return is 0 for -5.
 * 5. A continue-watching entry, which carries no `completed` (being listed
 *    means unfinished), is judged by the same rule (#1422): the return is
 *    its position for a whole and a fractional one, and 0 for 0, `NaN`,
 *    `Infinity` and -5.
 *
 * Out of scope: how the player seeks to it (`player/usePlayback.test.ts`) and
 * how the detail draws it (`detail/TitleDetail.test.tsx`). The function is
 * pure.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { resumePosition } from "./resumePosition";

/** A title's progress as `getMovie` and `getEpisode` answer it. */
type Progress = components["schemas"]["Progress"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/**
 * Builds a continue-watching entry.
 *
 * @param positionSeconds - Where the viewer stopped.
 * @returns The entry.
 */
function listed(positionSeconds: number): ContinueWatchingItem {
  return {
    itemType: "movie",
    itemId: "m-1",
    title: "The Wench Is Dead",
    positionSeconds,
    durationSeconds: 6000,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

/**
 * Builds a progress record.
 *
 * @param positionSeconds - Where the viewer stopped.
 * @param completed - Whether the title was finished.
 * @returns The progress.
 */
function progress(positionSeconds: number, completed = false): Progress {
  return {
    itemType: "movie",
    itemId: "m-1",
    positionSeconds,
    durationSeconds: 6000,
    completed,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

describe("resumePosition", () => {
  it.each([{ position: 1880 }, { position: 12.5 }])(
    "resumes a started title at $position",
    ({ position }) => {
      // Asserts: the return.
      expect(resumePosition(progress(position))).toBe(position);
    },
  );

  it.each([
    { label: "no progress", value: undefined },
    { label: "a completed title", value: progress(1880, true) },
    { label: "a position of 0", value: progress(0) },
  ])("starts $label from 0", ({ value }) => {
    // Asserts: the return is 0.
    expect(resumePosition(value)).toBe(0);
  });

  it.each([
    { label: "NaN", position: Number.NaN },
    { label: "Infinity", position: Number.POSITIVE_INFINITY },
    { label: "-Infinity", position: Number.NEGATIVE_INFINITY },
  ])("starts a position of $label from 0", ({ position }) => {
    // Asserts: the return is 0.
    expect(resumePosition(progress(position))).toBe(0);
  });

  it("starts a negative position from 0", () => {
    // Asserts: the return is 0.
    expect(resumePosition(progress(-5))).toBe(0);
  });

  it.each([
    { position: 1880, want: 1880 },
    { position: 12.5, want: 12.5 },
    { position: 0, want: 0 },
    { position: Number.NaN, want: 0 },
    { position: Number.POSITIVE_INFINITY, want: 0 },
    { position: -5, want: 0 },
  ])(
    "judges a continue-watching entry at $position by the same rule",
    ({ position, want }) => {
      // Asserts: the return.
      expect(resumePosition(listed(position))).toBe(want);
    },
  );
});
