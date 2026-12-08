/**
 * A library's listings for tests: builders for the summaries `listMovies` and
 * `listSeries` list, and stand-in clients whose three listings answer at once
 * or never.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import type { components } from "@media-player/api-client";
import { type Mock, vi } from "vitest";

import type { ApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];

/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];

/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** When every summary built here was first indexed. */
const ADDED_AT = "2026-08-01T09:00:00Z";

/**
 * Builds a movie summary in library `lib-1`, added on 1 August 2026.
 *
 * @param id - The movie's id.
 * @param title - Its title.
 * @param genres - Its genres; omitted when undefined, kept when empty.
 * @param imageId - Its frame's id; omitted when undefined.
 * @returns The summary.
 *
 * @example
 * ```ts
 * const MOVIES = [
 *   movieSummary("m1", "The Third Man", ["Drama", "Film noir"], "img-m1"),
 *   movieSummary("m2", "Alien 10", []),
 *   movieSummary("m3", "Zulu"),
 * ];
 * ```
 */
export function movieSummary(
  id: string,
  title: string,
  genres?: string[],
  imageId?: string,
): MovieSummary {
  return {
    id,
    libraryId: "lib-1",
    title,
    ...(genres === undefined ? {} : { genres }),
    addedAt: ADDED_AT,
    ...(imageId === undefined ? {} : { imageId }),
  };
}

/**
 * Builds a series summary in library `lib-2`: one season of six episodes,
 * added on 1 August 2026.
 *
 * @param id - The series' id.
 * @param title - Its title.
 * @param genres - Its genres; omitted when undefined, kept when empty.
 * @param imageId - Its frame's id; omitted when undefined.
 * @returns The summary.
 *
 * @example
 * ```ts
 * const SERIES = [
 *   seriesSummary("s1", "Inspector Morse", ["Crime", "Drama"], "img-s1"),
 *   seriesSummary("s2", "Line of Duty", []),
 * ];
 * ```
 */
export function seriesSummary(
  id: string,
  title: string,
  genres?: string[],
  imageId?: string,
): SeriesSummary {
  return {
    id,
    libraryId: "lib-2",
    title,
    ...(genres === undefined ? {} : { genres }),
    seasonCount: 1,
    episodeCount: 6,
    addedAt: ADDED_AT,
    ...(imageId === undefined ? {} : { imageId }),
  };
}

/** What a {@link listingClient} answers. */
export interface Listings {
  /** The items `listMovies` answers; none when omitted. */
  movies?: MovieSummary[];
  /** The items `listSeries` answers; none when omitted. */
  series?: SeriesSummary[];
  /** The items `listContinueWatching` answers; none when omitted. */
  continueWatching?: ContinueWatchingItem[];
  /**
   * `getMovie`, for a page that reads a movie's detail. When omitted the call
   * fails as every operation `fakeClient` was not given does.
   */
  getMovie?: ApiClient["getMovie"];
}

/** A {@link listingClient} and the one mock its tests re-program. */
export interface ListingClient {
  /** The client. */
  client: ApiClient;
  /** The client's `listMovies`, answering the movies until re-programmed. */
  listMovies: Mock<ApiClient["listMovies"]>;
}

/**
 * Builds a client whose three listings answer the given items at once, each
 * with its `total`, and whose frames are `data:` URLs carrying the encoded
 * image id. Every other operation fails as `fakeClient`'s does, `getMovie`
 * too unless `listings` supplies it.
 *
 * @param listings - The items each listing answers, and `getMovie` if the
 *   page under test reads a detail.
 * @returns The client and its `listMovies` mock.
 *
 * @example
 * ```ts
 * const { client, listMovies } = listingClient({ movies: MOVIES });
 * listMovies.mockReset();
 * listMovies.mockRejectedValue(await apiError(500, "internal_error"));
 * ```
 */
export function listingClient(listings: Listings): ListingClient {
  const {
    movies = [],
    series = [],
    continueWatching = [],
    getMovie,
  } = listings;
  const listMovies = vi
    .fn<ApiClient["listMovies"]>()
    .mockResolvedValue({ items: movies, total: movies.length });
  const client = fakeClient({
    listMovies,
    listSeries: vi
      .fn<ApiClient["listSeries"]>()
      .mockResolvedValue({ items: series, total: series.length }),
    listContinueWatching: vi
      .fn<ApiClient["listContinueWatching"]>()
      .mockResolvedValue({
        items: continueWatching,
        total: continueWatching.length,
      }),
    imageUrl: (id) => `data:image/svg+xml,${encodeURIComponent(id)}`,
    ...(getMovie === undefined ? {} : { getMovie }),
  });
  return { client, listMovies };
}

/**
 * Builds a client whose three listings never answer, holding a page in its
 * loading state. Every other operation fails as `fakeClient`'s does.
 *
 * @returns The client.
 *
 * @example
 * ```ts
 * render(
 *   <LibraryProvider client={pendingClient()}>
 *     <HomePage />
 *   </LibraryProvider>,
 * );
 * ```
 */
export function pendingClient(): ApiClient {
  /**
   * A listing that never answers.
   *
   * @returns A promise that never settles.
   */
  const pending = (): Promise<never> => new Promise<never>(() => undefined);
  return fakeClient({
    listMovies: pending,
    listSeries: pending,
    listContinueWatching: pending,
  });
}
