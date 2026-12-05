/**
 * Storybook stories for {@link TopBar}: transparent at the top of a page,
 * solid once it has scrolled, and open on the search page with a query.
 * `TopBar.stories.test.tsx` renders each story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Shell / TopBar / Transparent
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import { fn } from "storybook/test";

import { TopBar } from "./TopBar";

/** Shared meta: on the home page, empty query, a recorded `onQueryChange`. */
const meta = {
  title: "Shell/TopBar",
  component: TopBar,
  args: { current: "home", query: "", solid: false, onQueryChange: fn() },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof TopBar>;

export default meta;

/** A story of {@link TopBar}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** At the top of home: transparent over the hero, its scrim keeping the text readable. */
export const Transparent: Story = {};

/** Once the page has scrolled: solid, on the Movies page. */
export const Scrolled: Story = {
  args: { current: "movies", solid: true },
};

/** On the search page: the field is open and shows the query. */
export const SearchOpen: Story = {
  args: { current: "search", query: "noir", solid: true },
};
