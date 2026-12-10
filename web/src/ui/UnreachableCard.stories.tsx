/**
 * Storybook story for {@link UnreachableCard}, on the page `App` shows it on.
 * `UnreachableCard.stories.test.tsx` renders it.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> UI / UnreachableCard / Default
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { AuthPage } from "./AuthPage";
import { UnreachableCard } from "./UnreachableCard";

/** Shared meta: the card on a bare auth page, full width. */
const meta = {
  title: "UI/UnreachableCard",
  component: UnreachableCard,
  args: { onRetry: () => undefined },
  decorators: [
    (Story) => (
      <AuthPage bare>
        <Story />
      </AuthPage>
    ),
  ],
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof UnreachableCard>;

export default meta;

/** A story of {@link UnreachableCard}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The card's one state. */
export const Default: Story = {};
