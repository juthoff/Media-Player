/**
 * Tests for `pickBillboard`, which chooses the title the home page's
 * billboard features (#1305, ADR 0036) from a seed in `[0, 1)`.
 *
 * Scenarios and the attributes each one checks:
 * 1. No titles, no billboard: the returned value (null).
 * 2. Only titles with a frame are candidates when any has one: the picked
 *    title for seeds 0, 0.5 and 0.999 over a list mixing framed and
 *    frameless titles, and that a frameless title is never picked.
 * 3. A title whose `imageId` is empty counts as frameless: the picked title.
 * 4. With no frame anywhere, every title is a candidate: the picked title
 *    for seeds 0, 0.5 and 0.999.
 * 5. The seed indexes the candidates in input order: the picked title for
 *    every seed `i / n` over `n` framed titles.
 * 6. The pick is a function of the seed: two calls with the same seed return
 *    the same object.
 * 7. A seed outside `[0, 1)` is clamped to the candidates: the picked title
 *    for seeds 1 and 2 (the last) and -0.5 (the first).
 *
 * Out of scope: where the seed comes from (`LibraryProvider.test.tsx`). The
 * function is pure, so it has no side effects to check.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import type { LibraryTitle } from "./buildRows";
import { pickBillboard } from "./pickBillboard";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/**
 * Builds a movie title, with a frame when `imageId` is given.
 *
 * @param id - The movie's id.
 * @param imageId - Its frame's id; omitted when undefined.
 * @returns The title.
 */
function movieTitle(id: string, imageId?: string): LibraryTitle {
  const base = {
    id,
    libraryId: "lib-1",
    title: `Movie ${id}`,
    addedAt: "2026-08-01T09:00:00Z",
  };
  const summary: MovieSummary =
    imageId === undefined ? base : { ...base, imageId };
  return { type: "movie", summary };
}

/**
 * Builds a series title, with a frame when `imageId` is given.
 *
 * @param id - The series' id.
 * @param imageId - Its frame's id; omitted when undefined.
 * @returns The title.
 */
function seriesTitle(id: string, imageId?: string): LibraryTitle {
  const base = {
    id,
    libraryId: "lib-1",
    title: `Series ${id}`,
    seasonCount: 1,
    episodeCount: 1,
    addedAt: "2026-08-01T09:00:00Z",
  };
  return {
    type: "series",
    summary: imageId === undefined ? base : { ...base, imageId },
  };
}

describe("pickBillboard", () => {
  it("picks nothing from no titles", () => {
    // Asserts: the returned value.
    expect(pickBillboard([], 0.5)).toBeNull();
  });

  it("picks only among the titles with a frame when any has one", () => {
    // Asserts: the picked title for seeds 0, 0.5 and 0.999.
    const titles = [
      movieTitle("m1"),
      movieTitle("m2", "img-2"),
      seriesTitle("s1"),
      seriesTitle("s2", "img-4"),
      movieTitle("m3", "img-5"),
    ];

    expect(pickBillboard(titles, 0)).toBe(titles[1]);
    expect(pickBillboard(titles, 0.5)).toBe(titles[3]);
    expect(pickBillboard(titles, 0.999)).toBe(titles[4]);
  });

  it("treats an empty imageId as no frame", () => {
    // Asserts: the picked title for seed 0.
    const titles = [movieTitle("m1", ""), movieTitle("m2", "img-2")];

    expect(pickBillboard(titles, 0)).toBe(titles[1]);
  });

  it("picks among every title when none has a frame", () => {
    // Asserts: the picked title for seeds 0, 0.5 and 0.999.
    const titles = [movieTitle("m1"), seriesTitle("s1"), movieTitle("m2")];

    expect(pickBillboard(titles, 0)).toBe(titles[0]);
    expect(pickBillboard(titles, 0.5)).toBe(titles[1]);
    expect(pickBillboard(titles, 0.999)).toBe(titles[2]);
  });

  it("picks candidate floor(seed * count) in input order", () => {
    // Asserts: the picked title for seed i / 4 over four framed titles.
    const titles = ["a", "b", "c", "d"].map((id) =>
      movieTitle(id, `img-${id}`),
    );

    titles.forEach((title, index) => {
      expect(
        pickBillboard(titles, index / titles.length),
        `seed ${index}/4`,
      ).toBe(title);
    });
  });

  it("picks the same title for the same seed", () => {
    // Asserts: two calls with seed 0.42 return the same object.
    const titles = [
      movieTitle("m1", "img-1"),
      movieTitle("m2", "img-2"),
      seriesTitle("s1", "img-3"),
    ];

    expect(pickBillboard(titles, 0.42)).toBe(pickBillboard(titles, 0.42));
  });

  it.each([
    { seed: 1, index: 2 },
    { seed: 2, index: 2 },
    { seed: -0.5, index: 0 },
  ])("clamps the seed $seed to candidate $index", ({ seed, index }) => {
    // Asserts: the picked title.
    const titles = ["a", "b", "c"].map((id) => movieTitle(id, `img-${id}`));

    expect(pickBillboard(titles, seed)).toBe(titles[index]);
  });
});
