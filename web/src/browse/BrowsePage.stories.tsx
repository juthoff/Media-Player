/**
 * Storybook stories for {@link BrowsePage}: the Movies and Series grids over
 * the home page's fixture library, Movies opened on one genre, the listings
 * still loading, and a library with no movies. Each story wraps the page in
 * its own `LibraryProvider` over a fake client; frames are inline SVG `data:`
 * URLs. `BrowsePage.stories.test.tsx` renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Browse / BrowsePage / Movies
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { fakeClient } from "../api/fakeClient";
import {
  CONTINUE_WATCHING,
  MOVIES,
  SERIES,
  storyClient,
} from "../home/fixtures";
import { LibraryProvider } from "../library/LibraryProvider";
import { BrowsePage } from "./BrowsePage";

/** Shared meta: full width, as the app draws a page. */
const meta = {
  title: "Browse/BrowsePage",
  component: BrowsePage,
  args: { kind: "movies" },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof BrowsePage>;

export default meta;

/** A story of {@link BrowsePage}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The whole fixture library: ten movies, three series. */
const LIBRARY = {
  movies: MOVIES,
  series: SERIES,
  continueWatching: CONTINUE_WATCHING,
};

/**
 * A listing that never answers, to hold a story in its loading state.
 *
 * @returns A promise that never settles.
 */
function never(): Promise<never> {
  return new Promise<never>(() => undefined);
}

/** Every movie, in reading order, with the genre picker. */
export const Movies: Story = {
  render: () => (
    <LibraryProvider client={storyClient(LIBRARY)}>
      <BrowsePage kind="movies" />
    </LibraryProvider>
  ),
};

/** Every series. */
export const Series: Story = {
  render: () => (
    <LibraryProvider client={storyClient(LIBRARY)}>
      <BrowsePage kind="series" />
    </LibraryProvider>
  ),
};

/** Movies narrowed to film noir. */
export const FilteredByGenre: Story = {
  render: () => (
    <LibraryProvider client={storyClient(LIBRARY)}>
      <BrowsePage kind="movies" initialGenre="film noir" />
    </LibraryProvider>
  ),
};

/** The listings on their way: the grid skeleton. */
export const Loading: Story = {
  render: () => (
    <LibraryProvider
      client={fakeClient({
        listMovies: never,
        listSeries: never,
        listContinueWatching: never,
      })}
    >
      <BrowsePage kind="movies" />
    </LibraryProvider>
  ),
};

/** A library with series but no movies yet. */
export const Empty: Story = {
  render: () => (
    <LibraryProvider client={storyClient({ ...LIBRARY, movies: [] })}>
      <BrowsePage kind="movies" />
    </LibraryProvider>
  ),
};
