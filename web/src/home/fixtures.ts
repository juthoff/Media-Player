/**
 * A made-up library for the home page's stories: movies and series with
 * shared genres, frames drawn as inline SVG `data:` URLs, titles in
 * progress, and a client that answers all of it without a network.
 *
 * Stories only: nothing in the app imports this file.
 */
import type { components } from "@media-player/api-client";

import type { ApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { fixtureFrame } from "../ui/fixtureFrame";
import { placeholderVariant } from "../ui/format";

/** A movie as `listMovies` lists it. */
type MovieSummary = components["schemas"]["MovieSummary"];
/** A series as `listSeries` lists it. */
type SeriesSummary = components["schemas"]["SeriesSummary"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];
/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];
/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** [title, year, minutes, genres, framed] for each fixture movie. */
const MOVIE_ROWS: readonly [string, number, number, string[], boolean][] = [
  ["The Third Man", 1949, 104, ["Film noir", "Thriller", "Mystery"], true],
  ["Night and the City", 1950, 101, ["Film noir", "Drama"], true],
  ["Brief Encounter", 1945, 86, ["Drama", "Romance"], true],
  ["Odd Man Out", 1947, 116, ["Film noir", "Thriller"], false],
  ["Kind Hearts and Coronets", 1949, 106, ["Comedy", "Crime"], true],
  ["The Lavender Hill Mob", 1951, 81, ["Comedy", "Crime"], true],
  ["The Ladykillers", 1955, 91, ["Comedy", "Crime"], true],
  ["Great Expectations", 1946, 118, ["Drama", "Adventure"], false],
  ["Black Narcissus", 1947, 101, ["Drama", "Thriller"], true],
  ["Whisky Galore!", 1949, 82, ["Comedy"], true],
];

/**
 * The fixture movies, framed where the row says so. Each was added on its
 * own day of November 2026, stepping eleven days modulo 28 so no two share
 * one and the Recently added row's order differs from the listing's.
 */
export const MOVIES: MovieSummary[] = MOVIE_ROWS.map(
  ([title, year, minutes, genres, framed], index) => ({
    id: `m-${index + 1}`,
    libraryId: "lib-movies",
    title,
    year,
    durationSeconds: minutes * 60,
    genres,
    addedAt: `2026-11-${String(1 + ((index * 11) % 28)).padStart(2, "0")}T20:00:00Z`,
    ...(framed ? { imageId: `img-m-${index + 1}` } : {}),
  }),
);

/** The fixture series. */
export const SERIES: SeriesSummary[] = [
  {
    id: "s-1",
    libraryId: "lib-series",
    title: "Inspector Morse",
    year: 1987,
    seasonCount: 8,
    episodeCount: 33,
    genres: ["Crime", "Drama", "Mystery"],
    imageId: "img-s-1",
    addedAt: "2026-11-29T21:00:00Z",
  },
  {
    id: "s-2",
    libraryId: "lib-series",
    title: "Lovejoy",
    year: 1986,
    seasonCount: 6,
    episodeCount: 71,
    genres: ["Comedy", "Drama"],
    imageId: "img-s-2",
    addedAt: "2026-09-10T18:00:00Z",
  },
  {
    id: "s-3",
    libraryId: "lib-series",
    title: "Bergerac",
    year: 1981,
    seasonCount: 9,
    episodeCount: 87,
    genres: ["Crime", "Thriller"],
    addedAt: "2026-10-05T18:00:00Z",
  },
];

/**
 * The fixture titles in progress, most recent first, as the server lists
 * them: an episode of Inspector Morse, a movie, then an older episode of the
 * same series, also half watched. Both episodes name their series and their
 * season's cover (#54), so the home page shows the series once, at its newer
 * episode.
 */
export const CONTINUE_WATCHING: ContinueWatchingItem[] = [
  {
    itemType: "episode",
    itemId: "e-801",
    title: "The Wench Is Dead",
    seriesTitle: "Inspector Morse",
    seriesId: "s-1",
    seasonNumber: 8,
    episodeNumber: 1,
    imageId: "img-e-801",
    seasonImageId: "img-s-1-season-8",
    positionSeconds: 1900,
    durationSeconds: 6000,
    updatedAt: "2026-11-30T21:10:00Z",
  },
  {
    itemType: "movie",
    itemId: "m-2",
    title: "Night and the City",
    imageId: "img-m-2",
    positionSeconds: 4200,
    durationSeconds: 6060,
    updatedAt: "2026-11-28T20:00:00Z",
  },
  {
    itemType: "episode",
    itemId: "e-603",
    title: "Absolute Conviction",
    seriesTitle: "Inspector Morse",
    seriesId: "s-1",
    seasonNumber: 6,
    episodeNumber: 3,
    imageId: "img-e-603",
    seasonImageId: "img-s-1-season-6",
    positionSeconds: 2400,
    durationSeconds: 6000,
    updatedAt: "2026-11-20T21:00:00Z",
  },
];

/**
 * A stand-in frame for an image id, its colours picked from the id so each
 * title keeps its look.
 *
 * @param id - The frame's id.
 * @returns An inline SVG `data:` URL.
 */
export function storyImageUrl(id: string): string {
  const hue = placeholderVariant(id) * 60 + ((id.length * 17) % 60);
  return fixtureFrame(hue, (hue + 150) % 360);
}

/** What the fixture details say about every title. */
const DESCRIPTION =
  "Pulp novelist Holly Martins arrives in a divided post-war city to take up a job with an old friend, only to learn that the friend has died in a street accident — and that the story told about it does not quite add up.";

/**
 * Builds the detail `getMovie` answers for a fixture movie.
 *
 * @param id - The movie's id.
 * @returns The movie.
 */
function movieDetail(id: string): Movie {
  const summary = MOVIES.find((movie) => movie.id === id) ?? MOVIES[0];
  return {
    ...(summary as MovieSummary),
    description: DESCRIPTION,
    mediaInfo: {
      container: "mp4",
      videoCodec: "h264",
      audioCodec: "aac",
      durationSeconds: summary?.durationSeconds ?? 6000,
      width: 1920,
      height: 1080,
      playable: true,
      audioTracks: [],
      subtitleTracks: [],
    },
    updatedAt: "2026-08-01T09:00:00Z",
  };
}

/**
 * Builds the detail `getSeries` answers for a fixture series: one season of
 * one episode.
 *
 * @param id - The series' id.
 * @returns The series.
 */
function seriesDetail(id: string): Series {
  const summary = SERIES.find((series) => series.id === id) ?? SERIES[0];
  return {
    ...(summary as SeriesSummary),
    description:
      "A cerebral Oxford detective with a love of opera, real ale and crosswords solves murders among the dreaming spires.",
    seasons: [
      {
        id: `${id}-season-1`,
        seriesId: id,
        number: 1,
        numberingMode: "season-relative",
        episodeCount: 1,
        episodes: [
          {
            id: `${id}-e-1`,
            seriesId: id,
            seasonId: `${id}-season-1`,
            seasonNumber: 1,
            episodeNumber: 1,
            title: "Pilot",
          },
        ],
      },
    ],
    updatedAt: "2026-08-01T09:00:00Z",
  };
}

/**
 * A client answering the fixture library: the listings given, every detail,
 * and `data:` frames.
 *
 * @param listings - What each listing answers.
 * @returns The client.
 */
export function storyClient(listings: {
  movies: MovieSummary[];
  series: SeriesSummary[];
  continueWatching: ContinueWatchingItem[];
}): ApiClient {
  return fakeClient({
    listMovies: () =>
      Promise.resolve({
        items: listings.movies,
        total: listings.movies.length,
      }),
    listSeries: () =>
      Promise.resolve({
        items: listings.series,
        total: listings.series.length,
      }),
    listContinueWatching: () =>
      Promise.resolve({
        items: listings.continueWatching,
        total: listings.continueWatching.length,
      }),
    getMovie: (id) => Promise.resolve(movieDetail(id)),
    getSeries: (id) => Promise.resolve(seriesDetail(id)),
    imageUrl: storyImageUrl,
  });
}
