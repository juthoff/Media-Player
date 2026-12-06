/**
 * Storybook stories for {@link TitleDetail}: a movie not yet started and one
 * in progress, a series with several seasons and an episode in progress, a
 * series with finished episodes, a season with a title, an absolute-numbered season, the loading state and a
 * title not in the library. Each story wraps the detail in its own
 * `LibraryProvider` over a fake client; frames are inline SVG `data:` URLs.
 * `TitleDetail.stories.test.tsx` renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Detail / TitleDetail / SeriesSeveralSeasons
 * ```
 */
import type { components } from "@media-player/api-client";
import type { Meta, StoryObj } from "@storybook/react-vite";
import type { ReactElement } from "react";

import { type ApiClient, ApiError } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { storyImageUrl } from "../home/fixtures";
import { LibraryProvider } from "../library/LibraryProvider";
import { TitleDetail } from "./TitleDetail";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];
/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];
/** One season of a series, with its episodes. */
type Season = components["schemas"]["Season"];
/** A title in progress as `listContinueWatching` lists it. */
type ContinueWatchingItem = components["schemas"]["ContinueWatchingItem"];

/** A movie not yet started. */
const MOVIE: Movie = {
  id: "m-1",
  libraryId: "lib-movies",
  title: "The Third Man",
  year: 1949,
  durationSeconds: 6240,
  imageId: "img-m-1",
  genres: ["Film noir", "Thriller", "Mystery"],
  description:
    "Pulp novelist Holly Martins arrives in post-war Vienna to take up a job with his old friend Harry Lime, only to learn that Harry has died in a street accident.\nThe witnesses do not agree on what they saw, and a third man was at the scene whom nobody will name.",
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
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** Episode descriptions, cycled through the fixture seasons. */
const EPISODE_DESCRIPTIONS = [
  "A composer is found dead in his study, and Morse finds the crossword clue that does not fit.",
  "A college feast ends with a poisoning, and every fellow at high table had a motive.",
  "An antiques dealer vanishes the night before an auction of a forged manuscript.",
];

/**
 * Builds a fixture season of `count` episodes.
 *
 * @param number - The season number; 0 is specials.
 * @param count - How many episodes.
 * @param options - A title, and the absolute number of the first episode.
 * @returns The season.
 */
function season(
  number: number,
  count: number,
  options: { title?: string; absoluteFrom?: number } = {},
): Season {
  const id = `season-${number}`;
  return {
    id,
    seriesId: "s-1",
    number,
    ...(options.title === undefined ? {} : { title: options.title }),
    numberingMode:
      options.absoluteFrom === undefined ? "season-relative" : "absolute",
    episodeCount: count,
    episodes: Array.from({ length: count }, (_, index) => ({
      id: `e-${number}-${index + 1}`,
      seriesId: "s-1",
      seasonId: id,
      seasonNumber: number,
      episodeNumber: index + 1,
      ...(options.absoluteFrom === undefined
        ? {}
        : { absoluteNumber: options.absoluteFrom + index }),
      title: `Episode ${index + 1} of season ${number}`,
      description:
        EPISODE_DESCRIPTIONS[index % EPISODE_DESCRIPTIONS.length] ?? "",
      durationSeconds: 6000 - index * 120,
      ...(index % 4 === 3 ? {} : { imageId: `img-e-${number}-${index + 1}` }),
    })),
  };
}

/**
 * Builds a fixture series over the given seasons.
 *
 * @param seasons - The seasons, in order.
 * @returns The series.
 */
function series(seasons: Season[]): Series {
  return {
    id: "s-1",
    libraryId: "lib-series",
    title: "Inspector Morse",
    year: 1987,
    seasonCount: seasons.length,
    episodeCount: seasons.reduce((sum, each) => sum + each.episodeCount, 0),
    imageId: "img-s-1",
    genres: ["Crime", "Drama", "Mystery"],
    description:
      "A cerebral Oxford detective with a love of opera, real ale and crosswords solves murders among the dreaming spires, with the patient Sergeant Lewis at his side.",
    seasons,
    addedAt: "2026-08-01T09:00:00Z",
    updatedAt: "2026-08-01T09:00:00Z",
  };
}

/**
 * A client answering the detail's requests: the title given, the listings
 * (continue watching as given, the rest empty) and `data:` frames.
 *
 * @param overrides - The detail operation to answer with.
 * @param continueWatching - The titles in progress.
 * @returns The client.
 */
function client(
  overrides: Partial<ApiClient>,
  continueWatching: ContinueWatchingItem[] = [],
): ApiClient {
  return fakeClient({
    listMovies: () => Promise.resolve({ items: [], total: 0 }),
    listSeries: () => Promise.resolve({ items: [], total: 0 }),
    listContinueWatching: () =>
      Promise.resolve({
        items: continueWatching,
        total: continueWatching.length,
      }),
    imageUrl: storyImageUrl,
    ...overrides,
  });
}

/**
 * Renders the detail over a faint stand-in page, in its own provider.
 *
 * @param props - The client, and which title to open.
 * @returns The story's tree.
 */
function Detail({
  apiClient,
  type,
}: {
  apiClient: ApiClient;
  type: "movie" | "series";
}): ReactElement {
  return (
    <LibraryProvider client={apiClient}>
      <TitleDetail
        type={type}
        id={type === "movie" ? "m-1" : "s-1"}
        onClose={() => undefined}
      />
    </LibraryProvider>
  );
}

/** Shared meta: the dialog over the whole canvas. */
const meta = {
  title: "Detail/TitleDetail",
  component: TitleDetail,
  args: { type: "movie", id: "m-1", onClose: () => undefined },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof TitleDetail>;

export default meta;

/** A story of {@link TitleDetail}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** A movie nobody has started: Play. */
export const MovieUnstarted: Story = {
  render: () => (
    <Detail
      type="movie"
      apiClient={client({ getMovie: () => Promise.resolve(MOVIE) })}
    />
  ),
};

/** A movie stopped half an hour in: Resume from 31:20, and Start over. */
export const MovieStarted: Story = {
  render: () => (
    <Detail
      type="movie"
      apiClient={client({
        getMovie: () =>
          Promise.resolve({
            ...MOVIE,
            progress: {
              itemType: "movie",
              itemId: "m-1",
              positionSeconds: 1880,
              durationSeconds: 6240,
              completed: false,
              updatedAt: "2026-11-30T21:10:00Z",
            },
          }),
      })}
    />
  ),
};

/** Specials and three seasons, an episode of season 2 in progress. */
export const SeriesSeveralSeasons: Story = {
  render: () => (
    <Detail
      type="series"
      apiClient={client(
        {
          getSeries: () =>
            Promise.resolve(
              series([season(0, 2), season(1, 5), season(2, 6), season(3, 4)]),
            ),
        },
        [
          {
            itemType: "episode",
            itemId: "e-2-3",
            title: "Episode 3 of season 2",
            seriesTitle: "Inspector Morse",
            seasonNumber: 2,
            episodeNumber: 3,
            positionSeconds: 2400,
            durationSeconds: 5760,
            updatedAt: "2026-11-30T21:10:00Z",
          },
        ],
      )}
    />
  ),
};

/**
 * A series watched into season 1: episodes 1 to 3 finished, so their bars are
 * full, and the primary button plays the next one, `Play S1:E4` (#1387).
 */
export const SeriesFinishedEpisodes: Story = {
  render: () => (
    <Detail
      type="series"
      apiClient={client({
        getSeries: () => {
          const [first, second] = [season(1, 5), season(2, 4)];
          return Promise.resolve(
            series([
              {
                ...first,
                episodes: first.episodes.map((episode) =>
                  episode.episodeNumber > 3
                    ? episode
                    : {
                        ...episode,
                        progress: {
                          itemType: "episode",
                          itemId: episode.id,
                          // Stopped in the credits: finished all the same.
                          positionSeconds: (episode.durationSeconds ?? 0) - 90,
                          durationSeconds: episode.durationSeconds ?? 0,
                          completed: true,
                          updatedAt: `2026-11-2${episode.episodeNumber}T21:10:00Z`,
                        },
                      },
                ),
              },
              second,
            ]),
          );
        },
      })}
    />
  ),
};

/** A season with a title of its own, isolated in the picker. */
export const SeasonWithTitle: Story = {
  render: () => (
    <Detail
      type="series"
      apiClient={client({
        getSeries: () =>
          Promise.resolve(
            series([
              season(1, 3, { title: "The Early Cases" }),
              season(2, 3, { title: "המקרים המאוחרים" }),
            ]),
          ),
      })}
    />
  ),
};

/** A season numbered across the whole series, as anime often is. */
export const AbsoluteNumbered: Story = {
  render: () => (
    <Detail
      type="series"
      apiClient={client({
        getSeries: () =>
          Promise.resolve(series([season(1, 4, { absoluteFrom: 25 })])),
      })}
    />
  ),
};

/** The title on its way: the detail's skeleton. */
export const Loading: Story = {
  render: () => (
    <Detail
      type="movie"
      apiClient={client({
        getMovie: () => new Promise<never>(() => undefined),
      })}
    />
  ),
};

/** A link to a title the library no longer has. */
export const NotFound: Story = {
  render: () => (
    <Detail
      type="movie"
      apiClient={client({
        getMovie: () => Promise.reject(new ApiError(404, "not_found")),
      })}
    />
  ),
};
