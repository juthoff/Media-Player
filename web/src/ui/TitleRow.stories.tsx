/**
 * Storybook stories for {@link TitleRow}: a short row that fits, a long row
 * that scrolls, and a long row already scrolled to its middle, so both
 * paging arrows show. Frames are inline SVG `data:` URLs.
 * `TitleRow.stories.test.tsx` renders each story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> UI / TitleRow / LongRow
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { fixtureFrame } from "./fixtureFrame";
import { TitleRow, type TitleRowItem } from "./TitleRow";

/** Made-up titles for the fixture rows. */
const TITLES = [
  "The Third Man",
  "Night and the City",
  "Brief Encounter",
  "Odd Man Out",
  "The Small Back Room",
  "Kind Hearts and Coronets",
  "Whisky Galore!",
  "The Lavender Hill Mob",
  "Pool of London",
  "The Ladykillers",
  "Hobson's Choice",
  "Great Expectations",
  "Oliver Twist",
  "Black Narcissus",
];

/**
 * Builds `count` fixture cards, every third one without a frame and every
 * fourth one partly watched.
 *
 * @param count - How many cards.
 * @returns The row's items.
 */
function items(count: number): TitleRowItem[] {
  return TITLES.slice(0, count).map((title, index) => {
    const id = `m-${index + 1}`;
    return {
      key: `movie/${id}`,
      title,
      href: `#/title/movie/${id}`,
      playHref: `#/play/movie/${id}`,
      infoHref: `#/title/movie/${id}`,
      placeholderSeed: id,
      imageUrl:
        index % 3 === 2
          ? undefined
          : fixtureFrame((index * 47) % 360, (index * 47 + 140) % 360),
      year: 1945 + index,
      durationSeconds: 5400 + index * 300,
      genres: ["Film noir", "Drama"],
      progress: index % 4 === 1 ? 0.3 + index / 40 : undefined,
    };
  });
}

/** Shared meta: full width, as on the home page. */
const meta = {
  title: "UI/TitleRow",
  component: TitleRow,
  args: { heading: "British classics", items: items(3) },
  parameters: { layout: "fullscreen" },
} satisfies Meta<typeof TitleRow>;

export default meta;

/** A story of {@link TitleRow}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** Three cards: everything fits on a wide screen, so no arrow shows. */
export const ShortRow: Story = {};

/** Fourteen cards: the row scrolls, and the forward arrow shows on hover. */
export const LongRow: Story = {
  args: { items: items(14) },
};

/** Fourteen cards scrolled to the middle: both arrows show on hover. */
export const ScrolledToMiddle: Story = {
  args: { heading: "Scrolled", items: items(14) },
  play: ({ canvasElement }) => {
    const track = canvasElement.querySelector(".title-row__track");
    if (track instanceof HTMLElement) {
      track.scrollLeft = (track.scrollWidth - track.clientWidth) / 2;
    }
  },
};
