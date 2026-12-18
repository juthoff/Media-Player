/**
 * Tests for `buildRows`, which turns the library's three listings into the
 * home page's rows (#1305, ADR 0036): Continue watching, Recently added
 * (#1313), one row per common genre, then all movies and all series.
 *
 * Scenarios and the attributes each one checks:
 * 1. An empty library has no rows: the returned array.
 * 2. The rows come in a fixed order: the `kind`, `id` and `heading` of every
 *    row — continue, `recent`, the genre rows, `movies`, `series`.
 * 3. Continue watching holds a listing of movies as given: the row's `kind`,
 *    `id`, `heading` and `items` (same order, same objects); no continue row
 *    when the listing is empty.
 * 4. The Movies and Series rows hold every title in the given order, tagged:
 *    each row's `titles` (`type` and `summary` identity); each row is
 *    omitted when its listing is empty.
 * 5. A genre needs `MIN_GENRE_TITLES` titles, movies and series counted
 *    together: the rows' ids for a genre on two titles (none) and on two
 *    movies plus one series (one); the constant's value (3).
 * 6. A title is counted once per genre however it spells it: the row ids for
 *    two titles, one of which lists the genre twice in different case.
 * 7. Spellings that differ in case and surrounding space share one row,
 *    headed by the first spelling met, trimmed, movies before series: the
 *    row's `id` (`genre:` and the trimmed, lower-cased genre) and `heading`,
 *    for ASCII and for an accented genre.
 * 8. Empty and blank genres make no row: the rows' ids.
 * 9. Genre rows are ordered by size, largest first, ties by heading in
 *    collation order ignoring case: the genre rows' headings.
 * 10. At most `MAX_GENRE_ROWS` genre rows, the largest: the genre rows'
 *     headings for ten genres of different sizes; the constant's value (8).
 * 11. A genre row lists each title once, sorted by title in collation order
 *     with numbers compared as numbers, movies and series mixed: the row's
 *     `titles` (`type` and `summary.id`).
 * 12. The input is not mutated: building from deeply frozen listings does
 *     not throw, and the listings serialise the same afterwards.
 * 13. `tagTitles` tags every summary with the type given, in order, around
 *     the very summary objects, in a new array (#1339): each result's `type`
 *     and `summary` identity; an empty listing.
 * 14. `TITLE_COLLATOR`, the one collator every page sorts with, orders
 *     numbers as numbers and ignores case and accents (#1339): a sorted list
 *     of numbered titles; the comparison of `AMELIE` with `Amélie`.
 * 15. Recently added lists the titles newest `addedAt` first, movies and
 *     series mixed, tagged around the very summaries (#1313): the `recent`
 *     row's `titles` (`type` and `summary.id`, and `summary` identity).
 * 16. Recently added holds at most `RECENT_TITLES`, the newest: the row's
 *     length and its first and last ids for 25 titles; the constant's value
 *     (20).
 * 17. Titles added at the same instant are ordered by title in collation
 *     order, numbers as numbers, and one whose `addedAt` cannot be read goes
 *     last: the `recent` row's `titles` (`type` and `summary.id`).
 * 18. Recently added comes straight after Continue watching and is omitted
 *     when the library holds no titles: the first two row ids; the row ids
 *     for a library with only titles in progress.
 * 19. `byTitle`, the one comparator titles are sorted with, compares two
 *     titles by name in `TITLE_COLLATOR` order whatever their type: the sign
 *     of the return either way round for `Episode 2` and `Episode 10`, zero
 *     for a movie and a series whose names differ only in case, and the
 *     order of a list sorted with it.
 * 20. `groupByGenre` gathers the genres by key in the order first met, each
 *     headed by its first spelling, trimmed, with blank genres and titles
 *     without genres left out and a title once per genre: the keys in order,
 *     each genre's `heading` and its titles' ids; an empty map for no titles.
 * 21. Continue watching shows a series once (#54, ADR 0041): of the items
 *     naming one `seriesId`, only the first met — the most recent — stays,
 *     and everything else keeps its relative order: the continue row's
 *     `items` (order and identity) for two episodes of one series, for a
 *     movie between two episodes of one series, and for two series
 *     interleaved.
 * 22. Episodes that name no series are never merged: the continue row's
 *     `items` for two episodes whose `seriesId` is missing, and for two whose
 *     `seriesId` is null.
 * 23. A listing that collapses to one item still has its row: the continue
 *     row's presence and its `items` (one, the first item) for three episodes
 *     of one series.
 * 24. The reduction happens in the row only: building from a deeply frozen
 *     listing of two episodes of one series does not throw, and
 *     `data.continueWatching` still holds both, the same objects.
 * 25. `seriesIdOf`, the series an item stands for (#54): the return for an
 *     episode of `s1` (`s1`); for a movie, with and without a `seriesId`
 *     (undefined); and for an episode whose `seriesId` is missing or null
 *     (undefined).
 *
 * Out of scope: rendering the rows (`home/HomePage.test.tsx`) and the cards'
 * props (`cards.test.ts`). The function is pure, so it has no side effects to
 * check beyond scenario 12.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import { deepFreeze } from "../testing/fixtures";
import {
  buildRows,
  byTitle,
  groupByGenre,
  type HomeRow,
  type LibraryData,
  type LibraryTitle,
  MAX_GENRE_ROWS,
  MIN_GENRE_TITLES,
  RECENT_TITLES,
  seriesIdOf,
  tagTitles,
  TITLE_COLLATOR,
} from "./buildRows";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** When every fixture title was added, unless a scenario says otherwise. */
const ADDED_AT = "2026-08-01T09:00:00Z";

/**
 * Builds a movie summary.
 *
 * @param id - The movie's id.
 * @param title - The movie's title.
 * @param genres - Its genres; omitted when undefined.
 * @param addedAt - When it was first indexed.
 * @returns The summary.
 */
function movie(
  id: string,
  title: string,
  genres?: string[],
  addedAt = ADDED_AT,
): MovieSummary {
  return genres === undefined
    ? { id, libraryId: "lib-1", title, addedAt }
    : { id, libraryId: "lib-1", title, genres, addedAt };
}

/**
 * Builds a series summary.
 *
 * @param id - The series' id.
 * @param title - The series' title.
 * @param genres - Its genres; omitted when undefined.
 * @param addedAt - When its newest episode was first indexed.
 * @returns The summary.
 */
function series(
  id: string,
  title: string,
  genres?: string[],
  addedAt = ADDED_AT,
): SeriesSummary {
  const base = {
    id,
    libraryId: "lib-2",
    title,
    seasonCount: 1,
    episodeCount: 6,
    addedAt,
  };
  return genres === undefined ? base : { ...base, genres };
}

/**
 * Builds a movie in progress.
 *
 * @param id - The movie's id.
 * @returns The continue-watching item.
 */
function inProgress(id: string): ContinueWatchingItem {
  return {
    itemType: "movie",
    itemId: id,
    title: `Movie ${id}`,
    positionSeconds: 600,
    durationSeconds: 6000,
    updatedAt: "2026-08-14T20:15:00Z",
  };
}

/**
 * Builds an episode in progress, a fifth watched.
 *
 * @param id - The episode's id.
 * @param seriesId - Its series' id; omitted when undefined.
 * @returns The continue-watching item.
 */
function episodeInProgress(
  id: string,
  seriesId?: string,
): ContinueWatchingItem {
  const item: ContinueWatchingItem = {
    itemType: "episode",
    itemId: id,
    title: `Episode ${id}`,
    seriesTitle: `Series ${seriesId ?? "unnamed"}`,
    seasonNumber: 1,
    episodeNumber: 1,
    positionSeconds: 600,
    durationSeconds: 3000,
    updatedAt: "2026-08-14T20:15:00Z",
  };
  return seriesId === undefined ? item : { ...item, seriesId };
}

/**
 * The `items` of the Continue watching row, failing the test when there is
 * none.
 *
 * @param rows - What {@link buildRows} returned.
 * @returns The row's items.
 */
function continueItems(
  rows: readonly HomeRow[],
): readonly ContinueWatchingItem[] {
  const row = rows.find((candidate) => candidate.kind === "continue");
  if (row?.kind !== "continue") {
    throw new Error(`expected a continue row, got ${JSON.stringify(rows)}`);
  }
  return row.items;
}

/**
 * Checks that `actual` holds exactly the very objects of `expected`, in order.
 *
 * @param actual - The items a row holds.
 * @param expected - The items it should hold.
 */
function expectSameItems(
  actual: readonly ContinueWatchingItem[],
  expected: readonly ContinueWatchingItem[],
): void {
  expect(actual).toEqual(expected);
  actual.forEach((item, index) => expect(item).toBe(expected[index]));
}

/**
 * Builds the input to {@link buildRows}, with empty listings by default.
 *
 * @param data - The listings to set.
 * @returns The library data.
 */
function library(data: Partial<LibraryData>): LibraryData {
  return { movies: [], series: [], continueWatching: [], ...data };
}

/**
 * The genre rows among `rows`, in order.
 *
 * @param rows - What {@link buildRows} returned.
 * @returns Only the rows whose id starts with `genre:`.
 */
function genreRows(rows: readonly HomeRow[]): HomeRow[] {
  return rows.filter((row) => row.id.startsWith("genre:"));
}

/**
 * The `titles` of a titles row, failing the test for a continue row.
 *
 * @param row - The row.
 * @returns Each title's type tag and id.
 */
function titleIds(row: HomeRow | undefined): { type: string; id: string }[] {
  if (row === undefined || row.kind !== "titles") {
    throw new Error(`expected a titles row, got ${JSON.stringify(row)}`);
  }
  return row.titles.map((title) => ({
    type: title.type,
    id: title.summary.id,
  }));
}

describe("buildRows", () => {
  it("returns no rows for an empty library", () => {
    // Asserts: the returned array.
    expect(buildRows(library({}))).toEqual([]);
  });

  it("orders the rows continue, recently added, genres, movies, series", () => {
    // Asserts: kind, id and heading of every row.
    const rows = buildRows(
      library({
        movies: [
          movie("m1", "Brief Encounter", ["Drama"]),
          movie("m2", "The Third Man", ["Drama"]),
        ],
        series: [series("s1", "Inspector Morse", ["Drama"])],
        continueWatching: [inProgress("m1")],
      }),
    );

    expect(
      rows.map(({ kind, id, heading }) => ({ kind, id, heading })),
    ).toEqual([
      { kind: "continue", id: "continue", heading: "Continue watching" },
      { kind: "titles", id: "recent", heading: "Recently added" },
      { kind: "titles", id: "genre:drama", heading: "Drama" },
      { kind: "titles", id: "movies", heading: "Movies" },
      { kind: "titles", id: "series", heading: "Series" },
    ]);
  });

  it("puts the continue-watching items in a row as given, and omits the row when there are none", () => {
    // Asserts: the continue row's kind, id, heading and items (order and identity); no continue row without items.
    const items = [inProgress("m2"), inProgress("m1"), inProgress("m3")];
    const movies = [movie("m1", "A")];

    const rows = buildRows(library({ movies, continueWatching: items }));
    const first = rows[0];

    expect(first?.kind).toBe("continue");
    expect(first?.id).toBe("continue");
    expect(first?.heading).toBe("Continue watching");
    expect(first?.kind === "continue" ? first.items : []).toEqual(items);
    if (first?.kind === "continue") {
      first.items.forEach((item, index) => expect(item).toBe(items[index]));
    }
    expect(
      buildRows(library({ movies })).some((row) => row.kind === "continue"),
    ).toBe(false);
  });

  it("lists every movie and every series in the given order, tagged with its type, and omits an empty one", () => {
    // Asserts: the movies and series rows' titles (type and summary identity); each row's absence when its listing is empty.
    const movies = [movie("m2", "Zulu"), movie("m1", "Alien")];
    const shows = [series("s2", "Taggart"), series("s1", "Bergerac")];

    const rows = buildRows(library({ movies, series: shows }));
    const moviesRow = rows.find((row) => row.id === "movies");
    const seriesRow = rows.find((row) => row.id === "series");

    expect(moviesRow?.kind === "titles" ? moviesRow.titles : []).toEqual([
      { type: "movie", summary: movies[0] },
      { type: "movie", summary: movies[1] },
    ]);
    expect(seriesRow?.kind === "titles" ? seriesRow.titles : []).toEqual([
      { type: "series", summary: shows[0] },
      { type: "series", summary: shows[1] },
    ]);
    expect(buildRows(library({ movies })).map((row) => row.id)).not.toContain(
      "series",
    );
    expect(
      buildRows(library({ series: shows })).map((row) => row.id),
    ).not.toContain("movies");
  });

  it("makes a genre row only from three titles, counting movies and series together", () => {
    // Asserts: MIN_GENRE_TITLES; genre row ids for a genre on two titles and on two movies plus a series.
    expect(MIN_GENRE_TITLES).toBe(3);

    const two = buildRows(
      library({
        movies: [movie("m1", "A", ["Western"]), movie("m2", "B", ["Western"])],
      }),
    );
    expect(genreRows(two)).toEqual([]);

    const three = buildRows(
      library({
        movies: [movie("m1", "A", ["Western"]), movie("m2", "B", ["Western"])],
        series: [series("s1", "C", ["Western"])],
      }),
    );
    expect(genreRows(three).map((row) => row.id)).toEqual(["genre:western"]);
  });

  it("counts a title once for a genre it lists twice in different case", () => {
    // Asserts: the genre row ids for two titles, one listing the genre twice.
    const rows = buildRows(
      library({
        movies: [
          movie("m1", "A", ["Western", "western"]),
          movie("m2", "B", ["Western"]),
        ],
      }),
    );

    expect(genreRows(rows)).toEqual([]);
  });

  it("merges spellings that differ in case and surrounding space, headed by the first one met, movies first", () => {
    // Asserts: the genre rows' id and heading, for ASCII and for an accented genre.
    const rows = buildRows(
      library({
        series: [series("s1", "D", ["DRAMA", "CAFÉ"])],
        movies: [
          movie("m1", "A", [" drama ", "Café"]),
          movie("m2", "B", ["Drama", " café"]),
          movie("m3", "C", ["drama"]),
        ],
      }),
    );

    expect(genreRows(rows).map(({ id, heading }) => ({ id, heading }))).toEqual(
      [
        { id: "genre:drama", heading: "drama" },
        { id: "genre:café", heading: "Café" },
      ],
    );
  });

  it("ignores empty and blank genres", () => {
    // Asserts: the genre rows' ids.
    const rows = buildRows(
      library({
        movies: [
          movie("m1", "A", ["", "  "]),
          movie("m2", "B", ["", "\t"]),
          movie("m3", "C", [" ", ""]),
        ],
      }),
    );

    expect(genreRows(rows)).toEqual([]);
  });

  it("orders genre rows by size, largest first, and ties by heading ignoring case", () => {
    // Asserts: the genre rows' headings.
    const rows = buildRows(
      library({
        movies: [
          movie("m1", "A", ["Comedy", "action", "Drama"]),
          movie("m2", "B", ["Comedy", "action", "Drama"]),
          movie("m3", "C", ["Comedy", "action", "Drama"]),
          movie("m4", "D", ["Drama"]),
        ],
      }),
    );

    expect(genreRows(rows).map((row) => row.heading)).toEqual([
      "Drama",
      "action",
      "Comedy",
    ]);
  });

  it("keeps only the largest MAX_GENRE_ROWS genre rows", () => {
    // Asserts: MAX_GENRE_ROWS; the genre rows' headings for ten genres of sizes 3 to 12.
    expect(MAX_GENRE_ROWS).toBe(8);
    const genres = [
      "Action",
      "Biography",
      "Comedy",
      "Documentary",
      "Exploitation",
      "Fantasy",
      "Gangster",
      "Horror",
      "Indie",
      "Jidaigeki",
    ];
    // Movie n (0-based) carries every genre whose index k satisfies n < 3 + k,
    // so genre k is on 3 + k movies: Action on 3, Jidaigeki on 12.
    const movies = Array.from({ length: 12 }, (_, n) =>
      movie(
        `m${n}`,
        `Movie ${n}`,
        genres.filter((_, k) => n < 3 + k),
      ),
    );

    const rows = buildRows(library({ movies }));

    expect(genreRows(rows).map((row) => row.heading)).toEqual([
      "Jidaigeki",
      "Indie",
      "Horror",
      "Gangster",
      "Fantasy",
      "Exploitation",
      "Documentary",
      "Comedy",
    ]);
  });

  it("lists each title of a genre once, sorted by title with numbers as numbers, movies and series mixed", () => {
    // Asserts: the genre row's titles (type and id), in order.
    const rows = buildRows(
      library({
        movies: [
          movie("m1", "Zulu", ["Sci-fi"]),
          movie("m2", "Alien 10", ["Sci-fi", "sci-fi"]),
          movie("m3", "alien 2", ["Sci-fi"]),
        ],
        series: [series("s1", "Babylon 5", ["SCI-FI", "Sci-fi "])],
      }),
    );

    expect(titleIds(rows.find((row) => row.id === "genre:sci-fi"))).toEqual([
      { type: "movie", id: "m3" },
      { type: "movie", id: "m2" },
      { type: "series", id: "s1" },
      { type: "movie", id: "m1" },
    ]);
  });

  it("leaves its input untouched", () => {
    // Asserts: no throw on deeply frozen listings; the listings' JSON before and after.
    const data = deepFreeze(
      library({
        movies: [
          movie("m2", "Zulu", ["Drama"]),
          movie("m1", "Alien", ["Drama"]),
        ],
        series: [series("s1", "Bergerac", ["Drama"])],
        continueWatching: [inProgress("m2"), inProgress("m1")],
      }),
    );
    const before = JSON.stringify(data);

    expect(() => buildRows(data)).not.toThrow();
    expect(JSON.stringify(data)).toBe(before);
  });

  it("lists recently added titles newest first, movies and series mixed, tagged", () => {
    // Asserts: the recent row's titles (type and id) in order; each summary's identity with its input.
    const movies = [
      movie("m1", "Alien", [], "2026-03-01T10:00:00Z"),
      movie("m2", "Brazil", [], "2026-05-20T08:00:00Z"),
    ];
    const shows = [
      series("s1", "Bergerac", [], "2026-04-11T12:00:00Z"),
      series("s2", "Taggart", [], "2026-06-01T00:00:00Z"),
    ];

    const row = buildRows(library({ movies, series: shows })).find(
      (candidate) => candidate.id === "recent",
    );

    expect(titleIds(row)).toEqual([
      { type: "series", id: "s2" },
      { type: "movie", id: "m2" },
      { type: "series", id: "s1" },
      { type: "movie", id: "m1" },
    ]);
    const summaries = row?.kind === "titles" ? row.titles : [];
    expect(summaries[0]?.summary).toBe(shows[1]);
    expect(summaries[1]?.summary).toBe(movies[1]);
  });

  it("keeps only the newest RECENT_TITLES titles", () => {
    // Asserts: RECENT_TITLES; the recent row's length and its first and last ids for 25 titles.
    expect(RECENT_TITLES).toBe(20);
    // Movie n was added on day n + 1 of January, so m24 is the newest and
    // m5 the oldest that still makes the cut.
    const movies = Array.from({ length: 25 }, (_, n) =>
      movie(
        `m${n}`,
        `Movie ${n}`,
        [],
        `2026-01-${String(n + 1).padStart(2, "0")}T12:00:00Z`,
      ),
    );

    const ids = titleIds(
      buildRows(library({ movies })).find((row) => row.id === "recent"),
    ).map((title) => title.id);

    expect(ids).toHaveLength(RECENT_TITLES);
    expect(ids[0]).toBe("m24");
    expect(ids.at(-1)).toBe("m5");
  });

  it("breaks a tie in addedAt by title in collation order, and puts an unreadable addedAt last", () => {
    // Asserts: the recent row's titles (type and id) in order.
    const same = "2026-07-04T18:00:00Z";
    const rows = buildRows(
      library({
        movies: [
          movie("m1", "zulu", [], same),
          movie("m2", "Alien 10", [], same),
          movie("m3", "Unknown", [], "not a date"),
        ],
        series: [
          series("s1", "alien 2", [], same),
          series("s2", "Older", [], "2026-07-04T17:59:59Z"),
        ],
      }),
    );

    expect(titleIds(rows.find((row) => row.id === "recent"))).toEqual([
      { type: "series", id: "s1" },
      { type: "movie", id: "m2" },
      { type: "movie", id: "m1" },
      { type: "series", id: "s2" },
      { type: "movie", id: "m3" },
    ]);
  });

  it("places the recently added row after continue watching and omits it for a library with no titles", () => {
    // Asserts: the ids of the first two rows; no recent row when only titles in progress are listed.
    const rows = buildRows(
      library({
        movies: [movie("m1", "Alien")],
        continueWatching: [inProgress("m1")],
      }),
    );

    expect(rows.slice(0, 2).map((row) => row.id)).toEqual([
      "continue",
      "recent",
    ]);
    expect(
      buildRows(library({ continueWatching: [inProgress("m1")] })).map(
        (row) => row.id,
      ),
    ).toEqual(["continue"]);
  });

  it("keeps only the most recent episode of a series in continue watching", () => {
    // Asserts: the continue row's items (order and identity) for two episodes of one series.
    const newer = episodeInProgress("e-12", "s1");
    const older = episodeInProgress("e-11", "s1");

    const items = continueItems(
      buildRows(library({ continueWatching: [newer, older] })),
    );

    expectSameItems(items, [newer]);
  });

  it("keeps a movie listed between two episodes of one series in its place", () => {
    // Asserts: the continue row's items (order and identity) for an episode, a movie and an older episode of the same series.
    const newer = episodeInProgress("e-12", "s1");
    const film = inProgress("m1");
    const older = episodeInProgress("e-11", "s1");

    const items = continueItems(
      buildRows(library({ continueWatching: [newer, film, older] })),
    );

    expectSameItems(items, [newer, film]);
  });

  it("keeps the most recent episode of each of two series, in the listing's order", () => {
    // Asserts: the continue row's items (order and identity) for two series interleaved.
    const morse = episodeInProgress("e-12", "s1");
    const lewis = episodeInProgress("l-31", "s2");
    const olderMorse = episodeInProgress("e-11", "s1");
    const olderLewis = episodeInProgress("l-21", "s2");

    const items = continueItems(
      buildRows(
        library({ continueWatching: [morse, lewis, olderMorse, olderLewis] }),
      ),
    );

    expectSameItems(items, [morse, lewis]);
  });

  it.each([
    { label: "missing", seriesId: undefined },
    { label: "null", seriesId: null },
  ])("keeps every episode whose series id is $label", ({ seriesId }) => {
    // Asserts: the continue row's items (order and identity) for two episodes naming no series.
    /**
     * Builds an episode in progress naming no series: `seriesId` missing, or
     * null, which the contract never sends but a client must not merge on.
     *
     * @param id - The episode's id.
     * @returns The continue-watching item.
     */
    const unnamed = (id: string): ContinueWatchingItem =>
      seriesId === undefined
        ? episodeInProgress(id)
        : ({
            ...episodeInProgress(id),
            seriesId,
          } as unknown as ContinueWatchingItem);
    const first = unnamed("e-12");
    const second = unnamed("e-11");

    const items = continueItems(
      buildRows(library({ continueWatching: [first, second] })),
    );

    expectSameItems(items, [first, second]);
  });

  it("keeps the continue watching row when every item collapses into one", () => {
    // Asserts: the continue row's presence and its items (one, the first) for three episodes of one series.
    const listing = [
      episodeInProgress("e-13", "s1"),
      episodeInProgress("e-12", "s1"),
      episodeInProgress("e-11", "s1"),
    ];

    const rows = buildRows(library({ continueWatching: listing }));

    expect(rows.map((row) => row.id)).toEqual(["continue"]);
    expectSameItems(continueItems(rows), listing.slice(0, 1));
  });

  it("reduces the row only, leaving the continue-watching listing whole", () => {
    // Asserts: no throw on a deeply frozen listing; data.continueWatching's length and identity afterwards.
    const newer = episodeInProgress("e-12", "s1");
    const older = episodeInProgress("e-11", "s1");
    const data = deepFreeze(library({ continueWatching: [newer, older] }));

    expect(() => buildRows(data)).not.toThrow();
    expectSameItems(data.continueWatching, [newer, older]);
  });
});

describe("tagTitles", () => {
  it("tags each summary with its type, in the order given, around the same objects", () => {
    // Asserts: each result's type; each summary's identity with its input; a new array; an empty listing.
    const movies = [movie("m2", "Zulu"), movie("m1", "Alien")];
    const shows = [series("s1", "Bergerac")];

    const tagged = tagTitles("movie", movies);

    expect(tagged.map((title) => title.type)).toEqual(["movie", "movie"]);
    tagged.forEach((title, index) => expect(title.summary).toBe(movies[index]));
    expect(tagged).not.toBe(movies);
    expect(tagTitles("series", shows)).toEqual([
      { type: "series", summary: shows[0] },
    ]);
    expect(tagTitles("movie", [])).toEqual([]);
  });
});

describe("TITLE_COLLATOR", () => {
  it("orders numbers as numbers and ignores case and accents", () => {
    // Asserts: the sorted order of numbered titles; equality across case and a precomposed accent.
    expect(
      ["Episode 10", "episode 2", "Episode 1"].sort(TITLE_COLLATOR.compare),
    ).toEqual(["Episode 1", "episode 2", "Episode 10"]);
    expect(
      TITLE_COLLATOR.compare("AMELIE", `Am${String.fromCodePoint(0xe9)}lie`),
    ).toBe(0);
  });
});

describe("byTitle", () => {
  it("compares two titles by name in collation order, whatever their type", () => {
    // Asserts: the return's sign both ways round; zero across case and type; a sorted list's ids.
    const two: LibraryTitle = {
      type: "movie",
      summary: movie("m2", "Episode 2"),
    };
    const ten: LibraryTitle = {
      type: "movie",
      summary: movie("m10", "Episode 10"),
    };
    const lower: LibraryTitle = {
      type: "series",
      summary: series("s2", "episode 2"),
    };

    expect(byTitle(two, ten)).toBeLessThan(0);
    expect(byTitle(ten, two)).toBeGreaterThan(0);
    expect(byTitle(two, lower)).toBe(0);
    expect(
      [ten, lower, two].sort(byTitle).map((title) => title.summary.id),
    ).toEqual(["s2", "m2", "m10"]);
  });
});

describe("groupByGenre", () => {
  it("gathers the genres by key in the order first met, headed by the first spelling", () => {
    // Asserts: the keys in order; each genre's heading and its titles' ids; an empty map for no titles.
    const genres = groupByGenre([
      ...tagTitles("movie", [
        movie("m1", "Heat", [" Film Noir ", "Drama", "drama"]),
        movie("m2", "Alien", ["", "  "]),
        movie("m3", "Zulu"),
      ]),
      ...tagTitles("series", [series("s1", "Bergerac", ["DRAMA"])]),
    ]);

    expect(
      [...genres].map(([key, genre]) => [
        key,
        genre.heading,
        [...genre.titles.values()].map((title) => title.summary.id),
      ]),
    ).toEqual([
      ["film noir", "Film Noir", ["m1"]],
      ["drama", "Drama", ["m1", "s1"]],
    ]);
    expect(groupByGenre([]).size).toBe(0);
  });
});

describe("seriesIdOf", () => {
  it("names the series of an episode", () => {
    // Asserts: the return for an episode of series s1.
    expect(seriesIdOf(episodeInProgress("e-11", "s1"))).toBe("s1");
  });

  it("names no series for a movie, even one carrying a seriesId", () => {
    // Asserts: the return for a movie with and without a seriesId.
    expect(seriesIdOf(inProgress("m1"))).toBeUndefined();
    expect(seriesIdOf({ ...inProgress("m1"), seriesId: "s1" })).toBeUndefined();
  });

  it.each([
    { label: "missing", seriesId: undefined },
    { label: "null", seriesId: null },
  ])(
    "names no series for an episode whose series id is $label",
    ({ seriesId }) => {
      // Asserts: the return for an episode naming no series.
      // Null via a cast: the contract never sends it, but a client reads it as absent.
      const item = {
        ...episodeInProgress("e-11"),
        seriesId,
      } as unknown as ContinueWatchingItem;

      expect(seriesIdOf(item)).toBeUndefined();
    },
  );
});
