/**
 * Tests for the library fixtures: the summary builders `movieSummary` and
 * `seriesSummary`, and the stand-in clients `listingClient` and
 * `pendingClient`.
 *
 * Scenarios and the attributes each one checks:
 * 1. `movieSummary` builds a movie in library `lib-1`, added on 1 August
 *    2026: the whole returned object for an id, a title, genres and a frame,
 *    and the order of its keys.
 * 2. `movieSummary` leaves out what it was not given: whether `genres` and
 *    `imageId` are own properties with neither, with genres alone, and with
 *    an empty genre list (kept, as `[]`).
 * 3. `seriesSummary` builds a series in library `lib-2`, one season of six
 *    episodes, added on 1 August 2026: the whole returned object and the
 *    order of its keys.
 * 4. `seriesSummary` leaves out what it was not given: whether `genres` and
 *    `imageId` are own properties with neither, with genres alone, and with
 *    an empty genre list (kept, as `[]`).
 * 5. `listingClient` answers each listing with its items and their count:
 *    what `listMovies`, `listSeries` and `listContinueWatching` resolve, and
 *    the identity of each `items` array with the one given.
 * 6. `listingClient` answers a listing it was not given as empty: what the
 *    three listings resolve for `{}`.
 * 7. The `listMovies` it returns is the client's own, and re-programming it
 *    changes what the client answers: the identity of `client.listMovies`,
 *    the rejection after `mockReset` and `mockRejectedValue`, and the mock's
 *    call count.
 * 8. `listingClient`'s frames are `data:` URLs carrying the encoded id: the
 *    string `imageUrl` returns for a plain id and for one holding a slash
 *    and a space.
 * 9. `listingClient` fails `getMovie` unless it is supplied, and every other
 *    operation as `fakeClient` does: the rejection's class and `message` for
 *    `getMovie` and `getSeries` without it, and the value `getMovie` resolves
 *    and the argument it was called with when supplied.
 * 10. `pendingClient`'s listings never answer: for each of the three, what a
 *     race against a zero-delay timer resolves (the timer's marker).
 * 11. `pendingClient` fails every other operation as `fakeClient` does: the
 *     rejection's class and `message` for `getMovie`, and the error
 *     `imageUrl` throws.
 *
 * Out of scope: `fakeClient` itself (`api/fakeClient.test.ts`), and the page
 * tests that use these fixtures, each in its own directory.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it, vi } from "vitest";

import type { ApiClient } from "../api/client";
import {
  listingClient,
  movieSummary,
  pendingClient,
  seriesSummary,
} from "./library";

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** The three listing operations both clients answer. */
const LISTINGS = ["listMovies", "listSeries", "listContinueWatching"] as const;

/** What {@link raced} resolves when the promise it was given has not settled. */
const STILL_PENDING = "still pending";

/**
 * Races a promise against a zero-delay timer, which fires only after every
 * promise callback already queued has run.
 *
 * @param promise - The promise that may never settle.
 * @returns What the promise settled to, or {@link STILL_PENDING}.
 */
function raced(promise: Promise<unknown>): Promise<unknown> {
  return Promise.race([
    promise,
    new Promise((resolve) => {
      setTimeout(() => {
        resolve(STILL_PENDING);
      }, 0);
    }),
  ]);
}

describe("movieSummary", () => {
  it("builds a movie in lib-1, added on 1 August 2026", () => {
    // Asserts: the whole returned object; the order of its keys.
    const summary = movieSummary(
      "m1",
      "The Third Man",
      ["Drama", "Film noir"],
      "img-m1",
    );

    expect(summary).toEqual({
      id: "m1",
      libraryId: "lib-1",
      title: "The Third Man",
      genres: ["Drama", "Film noir"],
      addedAt: "2026-08-01T09:00:00Z",
      imageId: "img-m1",
    });
    expect(Object.keys(summary)).toEqual([
      "id",
      "libraryId",
      "title",
      "genres",
      "addedAt",
      "imageId",
    ]);
  });

  it("leaves out the genres and the frame it was not given, and keeps an empty genre list", () => {
    // Asserts: whether genres and imageId are own properties; the empty genres kept.
    const bare = movieSummary("m1", "Zulu");
    const withGenres = movieSummary("m2", "Alien", ["Sci-fi"]);
    const noGenres = movieSummary("m3", "Alien 10", []);

    expect(bare).toEqual({
      id: "m1",
      libraryId: "lib-1",
      title: "Zulu",
      addedAt: "2026-08-01T09:00:00Z",
    });
    expect(Object.hasOwn(bare, "genres")).toBe(false);
    expect(Object.hasOwn(bare, "imageId")).toBe(false);
    expect(withGenres.genres).toEqual(["Sci-fi"]);
    expect(Object.hasOwn(withGenres, "imageId")).toBe(false);
    expect(noGenres.genres).toEqual([]);
  });
});

describe("seriesSummary", () => {
  it("builds a series in lib-2, one season of six episodes, added on 1 August 2026", () => {
    // Asserts: the whole returned object; the order of its keys.
    const summary = seriesSummary(
      "s1",
      "Inspector Morse",
      ["Crime", "Drama"],
      "img-s1",
    );

    expect(summary).toEqual({
      id: "s1",
      libraryId: "lib-2",
      title: "Inspector Morse",
      genres: ["Crime", "Drama"],
      seasonCount: 1,
      episodeCount: 6,
      addedAt: "2026-08-01T09:00:00Z",
      imageId: "img-s1",
    });
    expect(Object.keys(summary)).toEqual([
      "id",
      "libraryId",
      "title",
      "genres",
      "seasonCount",
      "episodeCount",
      "addedAt",
      "imageId",
    ]);
  });

  it("leaves out the genres and the frame it was not given, and keeps an empty genre list", () => {
    // Asserts: whether genres and imageId are own properties; the empty genres kept.
    const bare = seriesSummary("s1", "Bergerac");
    const withGenres = seriesSummary("s2", "Taggart", ["Crime"]);
    const noGenres = seriesSummary("s3", "Line of Duty", []);

    expect(bare).toEqual({
      id: "s1",
      libraryId: "lib-2",
      title: "Bergerac",
      seasonCount: 1,
      episodeCount: 6,
      addedAt: "2026-08-01T09:00:00Z",
    });
    expect(Object.hasOwn(bare, "genres")).toBe(false);
    expect(Object.hasOwn(bare, "imageId")).toBe(false);
    expect(withGenres.genres).toEqual(["Crime"]);
    expect(Object.hasOwn(withGenres, "imageId")).toBe(false);
    expect(noGenres.genres).toEqual([]);
  });
});

describe("listingClient", () => {
  it("answers each listing with its items and their count", async () => {
    // Asserts: what each listing resolves; the identity of each items array.
    const movies = [movieSummary("m1", "Zulu"), movieSummary("m2", "Alien")];
    const series = [seriesSummary("s1", "Bergerac")];
    const continueWatching: ContinueWatchingItem[] = [
      {
        itemType: "movie",
        itemId: "m1",
        title: "Zulu",
        positionSeconds: 600,
        durationSeconds: 6000,
        updatedAt: "2026-08-14T20:15:00Z",
      },
    ];
    const { client } = listingClient({ movies, series, continueWatching });

    const listedMovies = await client.listMovies();
    const listedSeries = await client.listSeries();
    const listedProgress = await client.listContinueWatching();

    expect(listedMovies).toEqual({ items: movies, total: 2 });
    expect(listedMovies.items).toBe(movies);
    expect(listedSeries).toEqual({ items: series, total: 1 });
    expect(listedSeries.items).toBe(series);
    expect(listedProgress).toEqual({ items: continueWatching, total: 1 });
    expect(listedProgress.items).toBe(continueWatching);
  });

  it.each(LISTINGS)(
    "answers %s as empty when it was not given",
    async (name) => {
      // Asserts: what the listing resolves.
      const { client } = listingClient({});

      await expect(client[name]()).resolves.toEqual({ items: [], total: 0 });
    },
  );

  it("returns the client's own listMovies, which a test re-programs", async () => {
    // Asserts: the identity of client.listMovies; the rejection once re-programmed; the mock's call count.
    const { client, listMovies } = listingClient({
      movies: [movieSummary("m1", "Zulu")],
    });
    const failure = new Error("the movies listing failed");

    expect(client.listMovies).toBe(listMovies);
    listMovies.mockReset();
    listMovies.mockRejectedValue(failure);

    await expect(client.listMovies()).rejects.toBe(failure);
    expect(listMovies).toHaveBeenCalledTimes(1);
  });

  it.each([
    { id: "img-m1", url: "data:image/svg+xml,img-m1" },
    { id: "a/b c", url: "data:image/svg+xml,a%2Fb%20c" },
  ])("answers the frame $id as $url", ({ id, url }) => {
    // Asserts: the returned string.
    const { client } = listingClient({});

    expect(client.imageUrl(id)).toBe(url);
  });

  it.each(["getMovie", "getSeries"] as const)(
    "rejects a call to %s it was not given, naming it",
    async (name) => {
      // Asserts: the rejection's class and message.
      const { client } = listingClient({});

      await expect(client[name]("x")).rejects.toThrow(
        new Error(`unexpected call to ${name}`),
      );
    },
  );

  it("answers getMovie with the operation it was given", async () => {
    // Asserts: the value getMovie resolves; the argument it was called with.
    const detail: Movie = {
      ...movieSummary("m1", "Zulu"),
      mediaInfo: {
        container: "mp4",
        videoCodec: "h264",
        audioCodec: "aac",
        durationSeconds: 6240,
        width: 1920,
        height: 1080,
        playable: true,
        audioTracks: [],
        subtitleTracks: [],
      },
      updatedAt: "2026-08-01T09:00:00Z",
    };
    const getMovie = vi.fn<ApiClient["getMovie"]>().mockResolvedValue(detail);
    const { client } = listingClient({ getMovie });

    await expect(client.getMovie("m1")).resolves.toBe(detail);
    expect(getMovie).toHaveBeenCalledWith("m1");
  });
});

describe("pendingClient", () => {
  it.each(LISTINGS)("never answers %s", async (name) => {
    // Asserts: what a race against a zero-delay timer resolves.
    const client = pendingClient();

    await expect(raced(client[name]())).resolves.toBe(STILL_PENDING);
  });

  it("fails every other operation as fakeClient does", async () => {
    // Asserts: getMovie's rejection class and message; the error imageUrl throws.
    const client = pendingClient();

    await expect(client.getMovie("m1")).rejects.toThrow(
      new Error("unexpected call to getMovie"),
    );
    expect(() => client.imageUrl("img-1")).toThrow(
      new Error("unexpected call to imageUrl(img-1)"),
    );
  });
});
