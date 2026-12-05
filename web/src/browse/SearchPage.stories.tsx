/**
 * Storybook stories for {@link SearchPage}: a query that finds titles, one
 * that finds none, and no query yet, over the home page's fixture library.
 * Each story wraps the page in its own `LibraryProvider` over a fake client;
 * frames are inline SVG `data:` URLs. `SearchPage.stories.test.tsx` renders
 * each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Browse / SearchPage / Results
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import {
  CONTINUE_WATCHING,
  MOVIES,
  SERIES,
  storyClient,
} from "../home/fixtures";
import { LibraryProvider } from "../library/LibraryProvider";
import { SearchPage } from "./SearchPage";

/** Shared meta: full width, as the app draws a page. */
const meta = {
  title: "Browse/SearchPage",
  component: SearchPage,
  args: { query: "the" },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof SearchPage>;

export default meta;

/** A story of {@link SearchPage}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The whole fixture library: ten movies, three series. */
const LIBRARY = {
  movies: MOVIES,
  series: SERIES,
  continueWatching: CONTINUE_WATCHING,
};

/** "the": the titles that start with it, then those that contain it. */
export const Results: Story = {
  render: () => (
    <LibraryProvider client={storyClient(LIBRARY)}>
      <SearchPage query="the" />
    </LibraryProvider>
  ),
};

/** A query nothing in the library is called. */
export const NoResults: Story = {
  render: () => (
    <LibraryProvider client={storyClient(LIBRARY)}>
      <SearchPage query="Metropolis" />
    </LibraryProvider>
  ),
};

/** The search box opened, nothing typed yet. */
export const EmptyQuery: Story = {
  render: () => (
    <LibraryProvider client={storyClient(LIBRARY)}>
      <SearchPage query="" />
    </LibraryProvider>
  ),
};
