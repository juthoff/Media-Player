/**
 * Tests for `movieAction`, the one route and resume position of a movie's
 * primary button, shared by the billboard and the detail (#1398).
 *
 * Scenarios and the attributes each one checks:
 * 1. A movie in progress resumes: the returned `href`
 *    (`#/play/movie/m-42?start=resume`), `startOverHref`
 *    (`#/play/movie/m-42?start=begin`) and `resumeAt` (1880).
 * 2. A fractional position is kept as it is: the returned `resumeAt` (12.5).
 * 3. A movie with nothing to resume plays from the start: the returned
 *    `href` (`#/play/movie/m-42`, no start), `startOverHref` (null) and
 *    `resumeAt` (0), without progress, finished, at position 0, at a
 *    position that is not finite (`NaN`, `Infinity`) and at a negative one.
 * 4. The route names the movie it is given: the returned `href` and
 *    `startOverHref` for another id (`m-7`).
 *
 * Out of scope: how the buttons are drawn (`home/Billboard.test.tsx`,
 * `detail/TitleDetail.test.tsx`), the resume rule itself
 * (`resumePosition.test.ts`) and the routes' format (`playRoutes.test.ts`).
 * The function is pure.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { movieAction } from "./movieAction";

/** A viewer's position in a title, as a movie carries it. */
type Progress = components["schemas"]["Progress"];

/**
 * Builds the progress of movie `m-42`.
 *
 * @param positionSeconds - Where the viewer stopped.
 * @param completed - Whether they finished it.
 * @returns The progress.
 */
function progress(positionSeconds: number, completed = false): Progress {
  return {
    itemType: "movie",
    itemId: "m-42",
    positionSeconds,
    durationSeconds: 6240,
    completed,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

describe("movieAction", () => {
  it("resumes a movie in progress, with Start over beside it", () => {
    // Asserts: href, startOverHref and resumeAt.
    expect(movieAction({ id: "m-42", progress: progress(1880) })).toEqual({
      href: "#/play/movie/m-42?start=resume",
      startOverHref: "#/play/movie/m-42?start=begin",
      resumeAt: 1880,
    });
  });

  it("keeps a fractional position as it is", () => {
    // Asserts: resumeAt.
    expect(movieAction({ id: "m-42", progress: progress(12.5) }).resumeAt).toBe(
      12.5,
    );
  });

  it.each<{ label: string; value: Progress | undefined }>([
    { label: "no progress", value: undefined },
    { label: "a finished movie", value: progress(6000, true) },
    { label: "a position of 0", value: progress(0) },
    { label: "a position of NaN", value: progress(Number.NaN) },
    {
      label: "a position of Infinity",
      value: progress(Number.POSITIVE_INFINITY),
    },
    { label: "a negative position", value: progress(-5) },
  ])("plays $label from the start", ({ value }) => {
    // Asserts: href (no start), startOverHref (null) and resumeAt (0).
    expect(movieAction({ id: "m-42", progress: value })).toEqual({
      href: "#/play/movie/m-42",
      startOverHref: null,
      resumeAt: 0,
    });
  });

  it("builds its routes for the movie it is given", () => {
    // Asserts: href and startOverHref name m-7.
    const action = movieAction({ id: "m-7", progress: progress(600) });

    expect(action.href).toBe("#/play/movie/m-7?start=resume");
    expect(action.startOverHref).toBe("#/play/movie/m-7?start=begin");
  });
});
