/**
 * Storybook stories for {@link Notice}: an info notice, an error, and an
 * error with its one action. `Notice.stories.test.tsx` renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> UI / Notice / ErrorWithAction
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { Notice } from "./Notice";

/** Shared meta: full width, as a page draws it. */
const meta = {
  title: "UI/Notice",
  component: Notice,
  args: {
    tone: "info",
    title: "Your library is empty.",
    children: <p>Add videos to a library folder and run a scan.</p>,
  },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof Notice>;

export default meta;

/** A story of {@link Notice}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** A state to explain: the empty library. */
export const Info: Story = {};

/** A failure with nothing to try: the browser is no longer paired. */
export const Error: Story = {
  args: {
    tone: "error",
    title: "This browser is not paired with the server yet.",
    children: undefined,
  },
};

/** A failure that may pass: Try again. */
export const ErrorWithAction: Story = {
  args: {
    tone: "error",
    title: "The library could not be loaded.",
    children: <p>Check that the server is running, then try again.</p>,
    action: { label: "Try again", onClick: () => undefined },
  },
};
