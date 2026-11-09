/**
 * Storybook stories for {@link Player}, one per state the component renders.
 *
 * Every story plays a fixture URL, never a signed stream URL: a stream URL is a
 * short-lived credential that is never logged or persisted
 * (`.claude/rules/web.md`), and a story file is both committed and shown to
 * anyone with the workshop open. The fixture resolves to nothing, so the
 * `<video>` shows its empty frame and controls; the stories are for checking
 * layout and text, not playback. `Player.stories.test.tsx` renders each one
 * under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Player / Default
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { Player } from "./Player";

/**
 * The URL every story hands the player. Deliberately not a `/stream/{token}`
 * shape, so it can never be mistaken for, or replaced by, a real signed URL.
 * No file is served at this path.
 */
export const FIXTURE_STREAM_URL = "/fixtures/sample.mp4";

/**
 * Shared args for every story. `excludeStories` keeps the fixture constant
 * above from being read as a story: Storybook treats every named export as
 * one unless told otherwise.
 */
const meta = {
  title: "Player",
  component: Player,
  excludeStories: ["FIXTURE_STREAM_URL"],
  args: {
    title: "Night of the Living Dead",
    streamUrl: FIXTURE_STREAM_URL,
  },
} satisfies Meta<typeof Player>;

export default meta;

/** A story of {@link Player}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** A typical title on the fixture URL. */
export const Default: Story = {};

/**
 * A title long enough to wrap, the way a filename-derived episode title with
 * its series and season prefix can be.
 */
export const LongTitle: Story = {
  args: {
    title:
      "The Adventures of Sherlock Holmes - S01E01 - A Scandal in Bohemia (Extended Director's Cut, Remastered)",
  },
};

/**
 * A title carrying markup. Titles are derived from filenames and therefore
 * untrusted; this one must show its angle brackets as text, not bold.
 */
export const UntrustedTitle: Story = {
  args: {
    title: "<b>Not bold</b> & <script>alert(1)</script>",
  },
};
