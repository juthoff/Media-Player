/**
 * Storybook stories for the loading skeletons: the billboard, a row in
 * either shape, a grid and a title's detail. `Skeleton.stories.test.tsx` renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> UI / Skeleton / Row
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import {
  BillboardSkeleton,
  DetailSkeleton,
  GridSkeleton,
  RowSkeleton,
} from "./Skeleton";

/** Shared meta: full width, as the pages draw them. */
const meta = {
  title: "UI/Skeleton",
  component: RowSkeleton,
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof RowSkeleton>;

export default meta;

/** A story of the skeletons, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The billboard while home loads. */
export const Billboard: Story = { render: () => <BillboardSkeleton /> };

/** One row of six cards. */
export const Row: Story = {};

/** One row of portrait cards, as home draws its library rows while loading (#117). */
export const PortraitRow: Story = { args: { shape: "portrait" } };

/** A browse page's grid. */
export const Grid: Story = { render: () => <GridSkeleton /> };

/** A title's detail, in a column as wide as the dialog. */
export const Detail: Story = {
  render: () => (
    <div style={{ maxWidth: "52rem", margin: "0 auto" }}>
      <DetailSkeleton />
    </div>
  ),
};
