/**
 * Storybook story for {@link HomeScreenBanner}: the Add to Home Screen hint
 * below a solid top bar, as the paired app shows it in Safari outside a Home
 * Screen web app (#1298). Dismiss logs an action; the story stores nothing.
 * `HomeScreenBanner.stories.test.tsx` renders it under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Shell / HomeScreenBanner / Below Top Bar
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import type { ReactElement } from "react";
import { fn } from "storybook/test";

import { HomeScreenBanner } from "./HomeScreenBanner";
import { TopBar } from "./TopBar";

/**
 * Draws the top bar above the story, as `App` does, so the banner is seen in
 * its place.
 *
 * @param Story - The story being decorated.
 * @returns The bar and the story.
 */
function UnderTopBar(Story: () => ReactElement): ReactElement {
  return (
    <>
      <TopBar current="home" query="" solid onQueryChange={() => undefined} />
      <Story />
    </>
  );
}

/** Shared meta: a recorded `onDismiss`, under the top bar. */
const meta = {
  title: "Shell/HomeScreenBanner",
  component: HomeScreenBanner,
  decorators: [UnderTopBar],
  args: { onDismiss: fn() },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof HomeScreenBanner>;

export default meta;

/** A story of {@link HomeScreenBanner}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The banner just below the solid top bar, with its Dismiss button. */
export const BelowTopBar: Story = {};
