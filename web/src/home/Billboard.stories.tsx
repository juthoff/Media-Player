/**
 * Storybook stories for {@link Billboard}: a featured movie, a movie in
 * progress, a featured series, a series with an episode in progress, a title
 * with no frame, and a long right-to-left title. Frames are
 * inline SVG `data:` URLs and the details come from `fixtures.ts`.
 * `Billboard.stories.test.tsx` renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Home / Billboard / Movie
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { Billboard } from "./Billboard";
import { CONTINUE_WATCHING, MOVIES, SERIES, storyClient } from "./fixtures";

/** The client every story's billboard fetches its detail and frame from. */
const client = storyClient({
  movies: MOVIES,
  series: SERIES,
  continueWatching: CONTINUE_WATCHING,
});

/** The first fixture movie, framed. */
const MOVIE = MOVIES[0] ?? {
  id: "m-1",
  libraryId: "lib",
  title: "Movie",
  addedAt: "2026-08-01T09:00:00Z",
};

/** Shared meta: full width, as on the home page. */
const meta = {
  title: "Home/Billboard",
  component: Billboard,
  args: {
    title: { type: "movie", summary: MOVIE },
    continueWatching: [],
    client,
  },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof Billboard>;

export default meta;

/** A story of {@link Billboard}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** A framed movie with year, runtime, genres and a description. */
export const Movie: Story = {};

/**
 * A movie in progress (#1398): once its detail answers, the primary button
 * reads `Resume from 31:20` and resumes from where it stopped, as the
 * detail's own does.
 */
export const ResumedMovie: Story = {
  args: {
    client: {
      ...client,
      // The fixture detail, stopped at 31:20.
      getMovie: async (id, options) => ({
        ...(await client.getMovie(id, options)),
        progress: {
          itemType: "movie",
          itemId: id,
          positionSeconds: 1880,
          durationSeconds: 6000,
          completed: false,
          updatedAt: "2026-11-30T21:10:00Z",
        },
      }),
    },
  },
};

/** The first fixture series, framed. */
const SERIES_SUMMARY = SERIES[0] ?? {
  id: "s-1",
  libraryId: "lib",
  title: "Series",
  seasonCount: 1,
  episodeCount: 1,
  addedAt: "2026-08-01T09:00:00Z",
};

/** A framed series: seasons in place of a runtime; Play starts its first episode. */
export const Series: Story = {
  args: { title: { type: "series", summary: SERIES_SUMMARY } },
};

/**
 * A series with its episode in progress (#1328): the primary button reads
 * `Resume S1:E1` and resumes from where it stopped.
 */
export const ResumedSeries: Story = {
  args: {
    title: { type: "series", summary: SERIES_SUMMARY },
    continueWatching: [
      {
        itemType: "episode",
        // The one episode the fixture detail gives every series.
        itemId: `${SERIES_SUMMARY.id}-e-1`,
        title: "Pilot",
        seriesTitle: SERIES_SUMMARY.title,
        seasonNumber: 1,
        episodeNumber: 1,
        positionSeconds: 1900,
        durationSeconds: 6000,
        updatedAt: "2026-11-30T21:10:00Z",
      },
    ],
  },
};

/** A title the scan cached no frame for: the accent gradient instead. */
export const WithoutImage: Story = {
  args: {
    title: {
      type: "movie",
      // The first fixture movie, less its frame.
      summary: {
        id: MOVIE.id,
        libraryId: MOVIE.libraryId,
        title: MOVIE.title,
        year: MOVIE.year,
        durationSeconds: MOVIE.durationSeconds,
        genres: MOVIE.genres,
        addedAt: MOVIE.addedAt,
      },
    },
  },
};

/** A long Hebrew title, isolated so it keeps its own direction and wraps. */
export const LongRtlTitle: Story = {
  args: {
    title: {
      type: "movie",
      summary: {
        ...MOVIE,
        title:
          "הסיפור הארוך מאוד של הבלש מאוקספורד והתעלומה שאיש לא הצליח לפתור",
        genres: ["מתח", "דרמה"],
      },
    },
  },
};
