/**
 * Storybook stories for {@link HomePage}: a full library, one with nothing in
 * progress, an empty one, one still loading, and one that failed to load. Each wraps the page in a `LibraryProvider`
 * whose client answers the fixture library of `fixtures.ts`, frames as
 * inline SVG `data:` URLs. `HomePage.stories.test.tsx` renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Home / HomePage / FullLibrary
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { ApiError } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { LibraryProvider } from "../library/LibraryProvider";
import { CONTINUE_WATCHING, MOVIES, SERIES, storyClient } from "./fixtures";
import { HomePage } from "./HomePage";

/** Shared meta: full width, as the app draws home. */
const meta = {
  title: "Home/HomePage",
  component: HomePage,
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof HomePage>;

export default meta;

/** A story of {@link HomePage}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/**
 * A listing that never answers, to hold a story in its loading state.
 *
 * @returns A promise that never settles.
 */
function never(): Promise<never> {
  return new Promise<never>(() => undefined);
}

/**
 * Ten movies and three series with shared genres, two titles in progress: a
 * movie, and a series the listing names at two episodes, shown once (#54).
 */
export const FullLibrary: Story = {
  render: () => (
    <LibraryProvider
      client={storyClient({
        movies: MOVIES,
        series: SERIES,
        continueWatching: CONTINUE_WATCHING,
      })}
    >
      <HomePage />
    </LibraryProvider>
  ),
};

/** The same library with nothing in progress: no Continue watching row. */
export const NoContinueWatching: Story = {
  render: () => (
    <LibraryProvider
      client={storyClient({
        movies: MOVIES,
        series: SERIES,
        continueWatching: [],
      })}
    >
      <HomePage />
    </LibraryProvider>
  ),
};

/** The listings on their way: skeletons where the billboard and rows will be. */
export const Loading: Story = {
  render: () => (
    <LibraryProvider
      client={fakeClient({
        listMovies: never,
        listSeries: never,
        listContinueWatching: never,
      })}
    >
      <HomePage />
    </LibraryProvider>
  ),
};

/** A listing failed (the server answered 500): the error notice with Try again. */
export const Error: Story = {
  render: () => (
    <LibraryProvider
      client={fakeClient({
        listMovies: () => Promise.reject(new ApiError(500, "internal")),
        listSeries: never,
        listContinueWatching: never,
      })}
    >
      <HomePage />
    </LibraryProvider>
  ),
};

/** A server that has scanned nothing yet. */
export const EmptyLibrary: Story = {
  render: () => (
    <LibraryProvider
      client={storyClient({ movies: [], series: [], continueWatching: [] })}
    >
      <HomePage />
    </LibraryProvider>
  ),
};
