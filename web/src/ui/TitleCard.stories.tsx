/**
 * Storybook stories for {@link TitleCard}: a card with a frame, without one,
 * with a frame that fails to load, with progress, an episode, a long
 * right-to-left title, the expanded state, and portrait covers: a series', a
 * movie's poster and a movie's frame cropped to fill. Frames are inline SVG `data:`
 * URLs, never a request to a server. `TitleCard.stories.test.tsx` renders
 * each story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> UI / TitleCard / Expanded
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { fixtureFrame } from "./fixtureFrame";
import { TitleCard } from "./TitleCard";

/** Shared meta: a movie card in a 320px-wide cell, with room to expand. */
const meta = {
  title: "UI/TitleCard",
  component: TitleCard,
  args: {
    title: "The Third Man",
    href: "#/title/movie/m-1",
    playHref: "#/play/movie/m-1",
    infoHref: "#/title/movie/m-1",
    placeholderSeed: "m-1",
    year: 1949,
    durationSeconds: 6240,
    genres: ["Film noir", "Thriller", "Mystery", "Classic"],
  },
  decorators: [
    (Story) => (
      <div style={{ width: "20rem", padding: "2rem" }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof TitleCard>;

export default meta;

/** A story of {@link TitleCard}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** A movie with its cached frame. */
export const WithImage: Story = {
  args: { imageUrl: fixtureFrame(250, 30) },
};

/** A movie no scan has made a frame for yet: the generated placeholder. */
export const WithoutImage: Story = {
  args: { title: "Night and the City", placeholderSeed: "m-7" },
};

/** A frame that fails to load: the card falls back to the placeholder. */
export const BrokenImage: Story = {
  args: { imageUrl: "data:image/png;base64,AAAA", placeholderSeed: "m-3" },
};

/** A title half watched, as in Continue watching, which plays on click. */
export const WithProgress: Story = {
  args: {
    imageUrl: fixtureFrame(200, 340),
    href: "#/play/movie/m-1",
    progress: 0.45,
  },
};

/** An episode, labelled with its season and number. */
export const Episode: Story = {
  args: {
    title: "The Wench Is Dead",
    episodeLabel: "S8:E1",
    imageUrl: fixtureFrame(160, 210),
    placeholderSeed: "e-81",
    playHref: "#/play/episode/e-81",
    href: "#/play/episode/e-81",
    infoHref: undefined,
    progress: 0.2,
    year: undefined,
    durationSeconds: 6060,
    genres: ["Crime"],
  },
};

/** A long Hebrew title: isolated, wrapped to two lines and cut there. */
export const LongRtlTitle: Story = {
  args: {
    title:
      "הסיפור הארוך מאוד של הבלש מאוקספורד והתעלומה שאיש לא הצליח לפתור עד היום",
    placeholderSeed: "m-12",
    genres: ["דרמה", "מתח"],
  },
};

/** Expanded, as on hover or focus: Play, More info, year, runtime and three genres. */
export const Expanded: Story = {
  args: { imageUrl: fixtureFrame(280, 20), expanded: true },
};

/** A series' card in any list (ADR 0047): the 2:3 frame of its poster, whole. */
export const Portrait: Story = {
  args: {
    title: "Inspector Morse",
    imageUrl: fixtureFrame(20, 200),
    placeholderSeed: "s-1",
    shape: "portrait",
  },
};

/** A movie's card in any list (ADR 0047): the 2:3 frame of its poster, whole. */
export const MoviePoster: Story = {
  args: {
    imageUrl: fixtureFrame(30, 260),
    shape: "portrait",
  },
};

/**
 * A movie without a poster (ADR 0047): its 16:9 frame cropped to fill the
 * portrait card, so the list keeps one shape.
 */
export const MovieFrameInPortrait: Story = {
  args: {
    title: "Night and the City",
    imageUrl: fixtureFrame(250, 30),
    placeholderSeed: "m-7",
    shape: "portrait",
  },
};

/** A series' poster in a landscape card, cropped to fill it from the top. */
export const PosterInLandscape: Story = {
  args: {
    title: "Inspector Morse",
    imageUrl: fixtureFrame(20, 200),
    placeholderSeed: "s-1",
    imageAnchor: "top",
  },
};
