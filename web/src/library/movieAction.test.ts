/**
 * Tests for `movieAction`, the one route and wording of a movie's primary
 * button, shared by the billboard and the detail (#1398, #1420).
 *
 * Scenarios and the attributes each one checks:
 * 1. A movie in progress resumes: the returned `href`
 *    (`#/play/movie/m-42?start=resume`), `startOverHref`
 *    (`#/play/movie/m-42?start=begin`), `verb` (`Resume`) and `from`
 *    (`from 31:20`).
 * 2. A fractional position is worded in whole seconds: the returned `verb`
 *    (`Resume`) and `from` (`from 0:12`), beside the same routes as 1.
 * 3. A position of an hour or more is worded with hours: the returned
 *    `verb` (`Resume`) and `from` (`from 1:02:05`), beside the same routes
 *    as 1.
 * 4. A movie with nothing to resume plays from the start: the returned
 *    `href` (`#/play/movie/m-42`, no start), `startOverHref` (null), `verb`
 *    (`Play`) and `from` (null), without progress, finished, at position 0,
 *    at a position that is not finite (`NaN`, `Infinity`) and at a negative
 *    one.
 * 5. The route names the movie it is given: the returned `href` and
 *    `startOverHref` for another id (`m-7`).
 *
 * Out of scope: how the buttons are drawn (`home/Billboard.test.tsx`,
 * `detail/TitleDetail.test.tsx`), the resume rule itself
 * (`resumePosition.test.ts`), the routes' format (`playRoutes.test.ts`) and
 * the clock's every form (`ui/format.test.ts`). The function is pure.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { type MovieAction, movieAction } from "./movieAction";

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
  it("resumes a movie in progress from 31:20, with Start over beside it", () => {
    // Asserts: href, startOverHref, verb and from.
    expect(movieAction({ id: "m-42", progress: progress(1880) })).toEqual({
      href: "#/play/movie/m-42?start=resume",
      startOverHref: "#/play/movie/m-42?start=begin",
      verb: "Resume",
      from: "from 31:20",
    } satisfies MovieAction);
  });

  it("words a fractional position in whole seconds", () => {
    // Asserts: href, startOverHref, verb and from (0:12).
    expect(movieAction({ id: "m-42", progress: progress(12.5) })).toEqual({
      href: "#/play/movie/m-42?start=resume",
      startOverHref: "#/play/movie/m-42?start=begin",
      verb: "Resume",
      from: "from 0:12",
    } satisfies MovieAction);
  });

  it("words a position of an hour or more with hours", () => {
    // Asserts: href, startOverHref, verb and from (1:02:05).
    expect(movieAction({ id: "m-42", progress: progress(3725) })).toEqual({
      href: "#/play/movie/m-42?start=resume",
      startOverHref: "#/play/movie/m-42?start=begin",
      verb: "Resume",
      from: "from 1:02:05",
    } satisfies MovieAction);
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
    // Asserts: href (no start), startOverHref (null), verb (Play) and from (null).
    expect(movieAction({ id: "m-42", progress: value })).toEqual({
      href: "#/play/movie/m-42",
      startOverHref: null,
      verb: "Play",
      from: null,
    } satisfies MovieAction);
  });

  it("builds its routes for the movie it is given", () => {
    // Asserts: href and startOverHref name m-7.
    const action = movieAction({ id: "m-7", progress: progress(600) });

    expect(action.href).toBe("#/play/movie/m-7?start=resume");
    expect(action.startOverHref).toBe("#/play/movie/m-7?start=begin");
  });
});
