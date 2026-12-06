/**
 * Tests for `browse.ts`, the browse pages' data (#1307, ADR 0036):
 * `titlesOfKind` picks one listing's titles in reading order, `genreOptions`
 * lists the genres a Genre filter offers, and `filterByGenre` narrows the
 * titles to one of them.
 *
 * Scenarios and the attributes each one checks:
 * 1. `titlesOfKind` tags one listing's titles with their type and sorts them
 *    by title in collation order, case aside and numbers as numbers: the
 *    returned `type` and `summary` identity per title, for movies and for
 *    series, and that the other listing's titles are absent.
 * 2. `titlesOfKind` of an empty listing is empty: the returned array.
 * 3. `genreOptions` offers every genre once, keyed by its trimmed lower-case
 *    spelling and labelled by the first spelling met, trimmed, sorted by
 *    label in collation order: the returned `{ key, label }` list.
 * 4. `genreOptions` skips blank genres and titles without any: the returned
 *    list for empty, blank and missing genres.
 * 5. `filterByGenre` with no key returns every title, in order, as a new
 *    array: the returned `type/id` list and its identity with the input
 *    (different).
 * 6. `filterByGenre` keeps only the titles that carry the genre, however it
 *    is spelled, in the order given: the returned `type/id` list; a genre
 *    that merely contains the key does not count; a title with no genres is
 *    left out; an unknown key gives an empty list.
 * 7. None of them mutates its input: calling each on deeply frozen data does
 *    not throw, and the data serialises the same afterwards.
 *
 * Out of scope: drawing the grid and the filter (`browse/BrowsePage.test.tsx`).
 * The functions are pure, so they have no side effects to check beyond
 * scenario 7.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { filterByGenre, genreOptions, titlesOfKind } from "./browse";
import type { LibraryData, LibraryTitle } from "./buildRows";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/**
 * Builds a movie summary.
 *
 * @param id - The movie's id.
 * @param title - Its title.
 * @param genres - Its genres; omitted when undefined.
 * @returns The summary.
 */
function movieSummary(
  id: string,
  title: string,
  genres?: string[],
): MovieSummary {
  const base = {
    id,
    libraryId: "lib-1",
    title,
    addedAt: "2026-08-01T09:00:00Z",
  };
  return genres === undefined ? base : { ...base, genres };
}

/**
 * Builds a series summary.
 *
 * @param id - The series' id.
 * @param title - Its title.
 * @param genres - Its genres; omitted when undefined.
 * @returns The summary.
 */
function seriesSummary(
  id: string,
  title: string,
  genres?: string[],
): SeriesSummary {
  const base = {
    id,
    libraryId: "lib-2",
    title,
    seasonCount: 1,
    episodeCount: 6,
    addedAt: "2026-08-01T09:00:00Z",
  };
  return genres === undefined ? base : { ...base, genres };
}

/**
 * Builds a movie title.
 *
 * @param id - The movie's id.
 * @param title - Its title.
 * @param genres - Its genres; omitted when undefined.
 * @returns The tagged title.
 */
function movie(id: string, title: string, genres?: string[]): LibraryTitle {
  return { type: "movie", summary: movieSummary(id, title, genres) };
}

/**
 * Builds a series title.
 *
 * @param id - The series' id.
 * @param title - Its title.
 * @param genres - Its genres; omitted when undefined.
 * @returns The tagged title.
 */
function series(id: string, title: string, genres?: string[]): LibraryTitle {
  return { type: "series", summary: seriesSummary(id, title, genres) };
}

/**
 * Each title's type and id, in order.
 *
 * @param titles - The titles.
 * @returns `type/id` per title.
 */
function ids(titles: readonly LibraryTitle[]): string[] {
  return titles.map((title) => `${title.type}/${title.summary.id}`);
}

/**
 * Freezes a value and everything reachable from it.
 *
 * @param value - The value to freeze.
 * @returns The same value, frozen throughout.
 */
function deepFreeze<T>(value: T): T {
  if (typeof value === "object" && value !== null) {
    for (const child of Object.values(value)) {
      deepFreeze(child);
    }
    Object.freeze(value);
  }
  return value;
}

describe("titlesOfKind", () => {
  it("lists the movies, tagged, in collation order with numbers as numbers", () => {
    // Asserts: each returned title's type and summary identity, in order.
    const movies = [
      movieSummary("m1", "Zulu"),
      movieSummary("m2", "alien 10"),
      movieSummary("m3", "Alien 2"),
    ];
    const data: LibraryData = {
      movies,
      series: [seriesSummary("s1", "Bergerac")],
      continueWatching: [],
    };

    const titles = titlesOfKind(data, "movies");

    expect(titles).toEqual([
      { type: "movie", summary: movies[2] },
      { type: "movie", summary: movies[1] },
      { type: "movie", summary: movies[0] },
    ]);
    expect(titles[0]?.summary).toBe(movies[2]);
  });

  it("lists the series, tagged, in collation order, and no movies", () => {
    // Asserts: each returned title's type and summary identity, in order.
    const shows = [
      seriesSummary("s1", "Taggart"),
      seriesSummary("s2", "bergerac"),
      seriesSummary("s3", "Inspector Morse"),
    ];
    const data: LibraryData = {
      movies: [movieSummary("m1", "Alien")],
      series: shows,
      continueWatching: [],
    };

    const titles = titlesOfKind(data, "series");

    expect(titles).toEqual([
      { type: "series", summary: shows[1] },
      { type: "series", summary: shows[2] },
      { type: "series", summary: shows[0] },
    ]);
    expect(titles[2]?.summary).toBe(shows[0]);
  });

  it("returns nothing for an empty listing", () => {
    // Asserts: the returned array for each kind.
    const data: LibraryData = { movies: [], series: [], continueWatching: [] };

    expect(titlesOfKind(data, "movies")).toEqual([]);
    expect(titlesOfKind(data, "series")).toEqual([]);
  });
});

describe("genreOptions", () => {
  it("offers each genre once, keyed in lower case and labelled as first spelled, sorted by label", () => {
    // Asserts: the returned { key, label } list.
    const titles = [
      movie("m1", "A", [" Western ", "drama"]),
      movie("m2", "B", ["WESTERN", "Action"]),
      series("s1", "C", ["Drama", "action", "Film noir"]),
    ];

    expect(genreOptions(titles)).toEqual([
      { key: "action", label: "Action" },
      { key: "drama", label: "drama" },
      { key: "film noir", label: "Film noir" },
      { key: "western", label: "Western" },
    ]);
  });

  it("skips blank genres and titles without any", () => {
    // Asserts: the returned list for empty, blank and missing genres.
    expect(
      genreOptions([
        movie("m1", "A", ["", "  ", "\t"]),
        movie("m2", "B"),
        series("s1", "C", []),
      ]),
    ).toEqual([]);
    expect(genreOptions([movie("m1", "A", [" ", "Drama"])])).toEqual([
      { key: "drama", label: "Drama" },
    ]);
    expect(genreOptions([])).toEqual([]);
  });
});

describe("filterByGenre", () => {
  it("returns every title, in order, as a new array when no genre is chosen", () => {
    // Asserts: the returned type/id list; the returned array's identity (not the input).
    const titles = [
      movie("m2", "Zulu", ["War"]),
      movie("m1", "Alien"),
      series("s1", "Bergerac", ["Crime"]),
    ];

    const all = filterByGenre(titles, null);

    expect(ids(all)).toEqual(["movie/m2", "movie/m1", "series/s1"]);
    expect(all).not.toBe(titles);
  });

  it("keeps the titles carrying the genre, however spelled, in the order given", () => {
    // Asserts: the returned type/id lists for a known key, a key only contained in a genre, and an unknown key.
    const titles = [
      movie("m3", "Zulu", [" DRAMA "]),
      movie("m1", "Alien", ["Melodrama"]),
      series("s1", "Bergerac", ["Crime", "drama"]),
      movie("m2", "Brief Encounter"),
      movie("m4", "Ace", ["Drama"]),
    ];

    expect(ids(filterByGenre(titles, "drama"))).toEqual([
      "movie/m3",
      "series/s1",
      "movie/m4",
    ]);
    expect(ids(filterByGenre(titles, "western"))).toEqual([]);
  });
});

describe("browse functions", () => {
  it("leave their input untouched", () => {
    // Asserts: no throw on deeply frozen data; the data's JSON before and after.
    const data = deepFreeze<LibraryData>({
      movies: [
        movieSummary("m2", "Zulu", ["War"]),
        movieSummary("m1", "Alien", ["Sci-fi"]),
      ],
      series: [seriesSummary("s1", "Bergerac", ["Crime"])],
      continueWatching: [],
    });
    const titles = deepFreeze([
      movie("m2", "Zulu", ["War"]),
      movie("m1", "Alien", ["sci-fi"]),
    ]);
    const before = JSON.stringify([data, titles]);

    expect(() => titlesOfKind(data, "movies")).not.toThrow();
    expect(() => titlesOfKind(data, "series")).not.toThrow();
    expect(() => genreOptions(titles)).not.toThrow();
    expect(() => filterByGenre(titles, null)).not.toThrow();
    expect(() => filterByGenre(titles, "war")).not.toThrow();
    expect(JSON.stringify([data, titles])).toBe(before);
  });
});
