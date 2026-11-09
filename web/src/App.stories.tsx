/**
 * Storybook stories for {@link App}, the application shell.
 *
 * Shown in the workshop (`npm -w web run storybook`) and rendered under Vitest
 * by `App.stories.test.tsx` through `composeStories`, so a story that stops
 * rendering fails `make test` rather than only looking wrong by eye.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> App / Default
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { App } from "./App";

/** The shell takes no props, so the meta names the component and nothing else. */
const meta = {
  title: "App",
  component: App,
} satisfies Meta<typeof App>;

export default meta;

/** A story of {@link App}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/**
 * The shell with no args, exactly as `main.tsx` mounts it. The shell takes no
 * props, so this is the only state it has.
 */
export const Default: Story = {};
