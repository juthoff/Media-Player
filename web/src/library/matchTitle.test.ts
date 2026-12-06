/**
 * Tests for `matchTitle.ts`, the search page's matching (#1307, ADR 0036):
 * `foldForSearch` reduces a string to the form titles and queries are
 * compared in, and `searchTitles` picks and orders the library's matches;
 * scenarios 4-8 search a single title to check what matches.
 *
 * Scenarios and the attributes each one checks:
 * 1. Folding removes accents, lower-cases, collapses whitespace and trims:
 *    the returned string for a padded, accented, double-spaced title; for a
 *    decomposed accent; for an upper-case accented word; for tabs, newlines
 *    and a no-break space; for punctuation and digits (kept).
 * 2. Folding strips the vowel points of right-to-left scripts: the returned
 *    string for Hebrew with niqqud and Arabic with harakat.
 * 3. Folding a blank string gives the empty string: the returned string for
 *    `""`, spaces only, and a lone combining mark.
 * 4. A blank query matches nothing: whether a lone title is found for `""`, spaces
 *    only, and a lone combining mark.
 * 5. Matching ignores case and accents both ways: the result for a plain
 *    query against an accented title, an accented upper-case query against a
 *    plain title, and a decomposed query against a precomposed title.
 * 6. A query matches anywhere inside the title, whitespace folded on both
 *    sides: the result for a word in the middle, a padded multi-space query,
 *    and a title with a run of spaces; a query the title does not contain
 *    does not match.
 * 7. Regular-expression metacharacters in a query are literal: the result for
 *    `(`, `.*`, `[` and `a+b` against titles that contain them and titles
 *    that would match them as a pattern, and that no call throws.
 * 8. Right-to-left titles match right-to-left queries, pointed or not: the
 *    result for Hebrew and Arabic in both directions, and a non-match.
 * 9. `searchTitles` returns nothing for a blank query: the returned array.
 * 10. `searchTitles` returns only the matches, movies and series mixed, the
 *     very title objects given: the returned titles' `type` and `summary.id`,
 *     and each element's identity with its input.
 * 11. Titles that start with the query come first, then the rest, each group
 *     ordered by title in collation order: the returned ids for a query that
 *     is a prefix of some titles and inside others, including one whose
 *     prefix only shows once its accent is folded.
 * 12. Numbers in titles are ordered as numbers: the returned ids for
 *     `Episode 10` and `Episode 2`.
 * 13. The input is not mutated: searching deeply frozen titles does not
 *     throw, and they serialise the same afterwards.
 *
 * Out of scope: drawing the results (`browse/SearchPage.test.tsx`). The
 * functions are pure, so they have no side effects to check beyond
 * scenario 13.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import type { LibraryTitle } from "./buildRows";
import { foldForSearch, searchTitles } from "./matchTitle";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** U+00E9 LATIN SMALL LETTER E WITH ACUTE, precomposed. */
const E_ACUTE = String.fromCodePoint(0xe9);

/** U+00C9 LATIN CAPITAL LETTER E WITH ACUTE, precomposed. */
const CAPITAL_E_ACUTE = String.fromCodePoint(0xc9);

/** U+0301 COMBINING ACUTE ACCENT. */
const COMBINING_ACUTE = String.fromCodePoint(0x301);

/** U+00A0 NO-BREAK SPACE. */
const NO_BREAK_SPACE = String.fromCodePoint(0xa0);

/** Amélie, its é precomposed. */
const AMELIE = `Am${E_ACUTE}lie`;

/** Amélie, its é an e followed by a combining acute. */
const AMELIE_DECOMPOSED = `Ame${COMBINING_ACUTE}lie`;

/** Shalom in Hebrew with its vowel points: shin, qamats, shin dot, lamed, vav, holam, final mem. */
const SHALOM_POINTED = String.fromCodePoint(
  0x5e9,
  0x5b8,
  0x5c1,
  0x5dc,
  0x5d5,
  0x5b9,
  0x5dd,
);

/** Shalom in Hebrew without vowel points. */
const SHALOM = String.fromCodePoint(0x5e9, 0x5dc, 0x5d5, 0x5dd);

/** Salam in Arabic with its harakat: seen, fatha, lam, fatha, alef, meem. */
const SALAM_VOWELLED = String.fromCodePoint(
  0x633,
  0x64e,
  0x644,
  0x64e,
  0x627,
  0x645,
);

/** Salam in Arabic without harakat. */
const SALAM = String.fromCodePoint(0x633, 0x644, 0x627, 0x645);

/** Kitab (book) in Arabic, a word that shares nothing with salam. */
const KITAB = String.fromCodePoint(0x643, 0x62a, 0x627, 0x628);

/**
 * Builds a movie title.
 *
 * @param id - The movie's id.
 * @param title - Its title.
 * @returns The tagged title.
 */
function movie(id: string, title: string): LibraryTitle {
  const summary: MovieSummary = {
    id,
    libraryId: "lib-1",
    title,
    addedAt: "2026-08-01T09:00:00Z",
  };
  return { type: "movie", summary };
}

/**
 * Builds a series title.
 *
 * @param id - The series' id.
 * @param title - Its title.
 * @returns The tagged title.
 */
function series(id: string, title: string): LibraryTitle {
  const summary: SeriesSummary = {
    id,
    libraryId: "lib-2",
    title,
    seasonCount: 1,
    episodeCount: 6,
    addedAt: "2026-08-01T09:00:00Z",
  };
  return { type: "series", summary };
}

/**
 * Whether `searchTitles` finds a lone title for a query: scenarios 4-8
 * check matching one title at a time through the function the page calls.
 *
 * @param title - The title.
 * @param query - What the viewer typed.
 * @returns True when the title is found.
 */
function matches(title: string, query: string): boolean {
  return searchTitles([movie("m", title)], query).length === 1;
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

describe("foldForSearch", () => {
  it("removes accents, lower-cases, collapses whitespace and trims", () => {
    // Asserts: the folded string for each input.
    expect(foldForSearch(`  ${AMELIE}   Poulain `)).toBe("amelie poulain");
    expect(foldForSearch(AMELIE_DECOMPOSED)).toBe("amelie");
    expect(foldForSearch(`${CAPITAL_E_ACUTE}COLE`)).toBe("ecole");
    expect(
      foldForSearch(`Twin\t\nPeaks${NO_BREAK_SPACE}${NO_BREAK_SPACE}Now`),
    ).toBe("twin peaks now");
    expect(foldForSearch("(500) Days of Summer")).toBe("(500) days of summer");
  });

  it("strips the vowel points of Hebrew and Arabic", () => {
    // Asserts: the folded string for pointed Hebrew and vowelled Arabic.
    expect(foldForSearch(SHALOM_POINTED)).toBe(SHALOM);
    expect(foldForSearch(SALAM_VOWELLED)).toBe(SALAM);
  });

  it("folds a blank string to the empty string", () => {
    // Asserts: the folded string for "", spaces only and a lone combining mark.
    expect(foldForSearch("")).toBe("");
    expect(foldForSearch("   ")).toBe("");
    expect(foldForSearch(COMBINING_ACUTE)).toBe("");
  });
});

describe("searchTitles matching one title", () => {
  it("matches nothing for a blank query", () => {
    // Asserts: the result for "", spaces only and a lone combining mark.
    expect(matches("Heat", "")).toBe(false);
    expect(matches("Heat", "   ")).toBe(false);
    expect(matches("Heat", COMBINING_ACUTE)).toBe(false);
  });

  it("ignores case and accents in both the title and the query", () => {
    // Asserts: the result for each title and query pair.
    expect(matches(AMELIE, "amelie")).toBe(true);
    expect(matches("amelie", `AM${CAPITAL_E_ACUTE}LIE`)).toBe(true);
    expect(matches(AMELIE, AMELIE_DECOMPOSED)).toBe(true);
    expect(matches(AMELIE_DECOMPOSED, AMELIE)).toBe(true);
  });

  it("matches the query anywhere in the title, whitespace folded on both sides", () => {
    // Asserts: the result for a middle word, a padded multi-space query, a spaced-out title and a miss.
    expect(matches("The Third Man", "third")).toBe(true);
    expect(matches("The Third Man", "  third   MAN ")).toBe(true);
    expect(matches("The  Third\tMan", "third man")).toBe(true);
    expect(matches("The Third Man", "heat")).toBe(false);
  });

  it("treats regular-expression metacharacters in the query literally", () => {
    // Asserts: the result for (, .*, [ and a+b against titles with and without them; no throw.
    expect(matches("(500) Days of Summer", "(")).toBe(true);
    expect(matches("Heat", "(")).toBe(false);
    expect(matches("Dot.*Star", ".*")).toBe(true);
    expect(matches("Heat", ".*")).toBe(false);
    expect(matches("[REC]", "[")).toBe(true);
    expect(() => matches("Heat", "[")).not.toThrow();
    expect(matches("Heat", "[")).toBe(false);
    expect(matches("Plan a+b", "a+b")).toBe(true);
    expect(matches("aab", "a+b")).toBe(false);
  });

  it("matches right-to-left titles with right-to-left queries, pointed or not", () => {
    // Asserts: the result for Hebrew and Arabic in both directions, and a miss.
    expect(matches(SHALOM_POINTED, SHALOM)).toBe(true);
    expect(matches(SHALOM, SHALOM_POINTED)).toBe(true);
    expect(matches(`${KITAB} ${SALAM_VOWELLED}`, SALAM)).toBe(true);
    expect(matches(SALAM, SALAM_VOWELLED)).toBe(true);
    expect(matches(KITAB, SALAM)).toBe(false);
  });
});

describe("searchTitles", () => {
  it("returns nothing for a blank query", () => {
    // Asserts: the returned array for "" and spaces only.
    const titles = [movie("m1", "Heat"), series("s1", "Heathers")];

    expect(searchTitles(titles, "")).toEqual([]);
    expect(searchTitles(titles, "   ")).toEqual([]);
  });

  it("returns only the matching titles, movies and series mixed, as the same objects", () => {
    // Asserts: the returned type/id list; each element's identity with its input.
    const heat = movie("m1", "Heat");
    const brief = movie("m2", "Brief Encounter");
    const heathers = series("s1", "Heathers");
    const morse = series("s2", "Inspector Morse");

    const found = searchTitles([brief, heathers, morse, heat], "heat");

    expect(ids(found)).toEqual(["movie/m1", "series/s1"]);
    expect(found[0]).toBe(heat);
    expect(found[1]).toBe(heathers);
  });

  it("puts the titles that start with the query first, then the rest, each group in collation order", () => {
    // Asserts: the returned type/id list, in order.
    const titles = [
      movie("m-the-heat", "The Heat"),
      series("s-cheaters", "Cheaters"),
      series("s-heathers", "Heathers"),
      movie("m-heat", "Heat"),
      movie("m-abc-emile", "Abc Emile"),
      movie("m-emile", `${CAPITAL_E_ACUTE}mile`),
    ];

    expect(ids(searchTitles(titles, " HEAT "))).toEqual([
      "movie/m-heat",
      "series/s-heathers",
      "series/s-cheaters",
      "movie/m-the-heat",
    ]);
    expect(ids(searchTitles(titles, "emile"))).toEqual([
      "movie/m-emile",
      "movie/m-abc-emile",
    ]);
  });

  it("orders numbers in titles as numbers", () => {
    // Asserts: the returned type/id list, in order.
    const titles = [
      movie("m10", "Episode 10"),
      movie("m2", "Episode 2"),
      movie("m1", "episode 1"),
    ];

    expect(ids(searchTitles(titles, "episode"))).toEqual([
      "movie/m1",
      "movie/m2",
      "movie/m10",
    ]);
  });

  it("leaves its input untouched", () => {
    // Asserts: no throw on deeply frozen titles; their JSON before and after.
    const titles = deepFreeze([
      movie("m2", "The Heat"),
      series("s1", "Heathers"),
      movie("m1", "Heat"),
    ]);
    const before = JSON.stringify(titles);

    expect(() => searchTitles(titles, "heat")).not.toThrow();
    expect(JSON.stringify(titles)).toBe(before);
  });
});
