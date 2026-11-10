/**
 * Storybook stories for {@link SubtitleMenu}, one per state the menu shows: a
 * title without subtitles, several tracks, tracks that cannot be shown, and a
 * remembered choice already applied.
 *
 * The menu is stateless, so every story is fixture tracks plus a `selected`;
 * choosing in the workshop logs the action but does not move the selection,
 * and nothing is stored. `SubtitleMenu.stories.test.tsx` renders each one
 * under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> SubtitleMenu / SeveralTracks
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import { fn } from "storybook/test";

import type { SubtitleTrack } from "./subtitleChoice";
import { SubtitleMenu } from "./SubtitleMenu";

/** The film's own default English track, shared by the full list and `UnavailableTracks`. */
const FIXTURE_ENGLISH: SubtitleTrack = {
  source: "embedded",
  id: "sb_fixture_en",
  language: "en",
  default: true,
  forced: false,
  hearingImpaired: false,
};

/**
 * Selectable tracks of a typical film: an English default, its SDH variant,
 * French forced signs and an Italian sidecar. Exported for the player-page
 * story, and kept out of the story list by `excludeStories`.
 */
export const FIXTURE_SUBTITLE_TRACKS: SubtitleTrack[] = [
  FIXTURE_ENGLISH,
  {
    source: "embedded",
    id: "sb_fixture_en_sdh",
    language: "en",
    title: "English (SDH)",
    default: false,
    forced: false,
    hearingImpaired: true,
  },
  {
    source: "embedded",
    id: "sb_fixture_fr_forced",
    language: "fr",
    title: "Signs",
    default: false,
    forced: true,
    hearingImpaired: false,
  },
  {
    source: "sidecar",
    id: "sb_fixture_it",
    language: "it",
    default: false,
    forced: false,
    hearingImpaired: false,
  },
];

/** Shared meta: every story renders {@link SubtitleMenu} with its own tracks. */
const meta = {
  title: "SubtitleMenu",
  component: SubtitleMenu,
  excludeStories: ["FIXTURE_SUBTITLE_TRACKS"],
  args: { tracks: FIXTURE_SUBTITLE_TRACKS, selected: null, onSelect: fn() },
} satisfies Meta<typeof SubtitleMenu>;

export default meta;

/** A story of {@link SubtitleMenu}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** A title without subtitles: the menu is not shown at all. */
export const NoTracks: Story = {
  args: { tracks: [] },
};

/** Several selectable tracks, subtitles off. */
export const SeveralTracks: Story = {};

/**
 * Tracks the viewer cannot pick: a bitmap format the server does not convert
 * and a sidecar not converted yet, listed disabled with the reason.
 */
export const UnavailableTracks: Story = {
  args: {
    tracks: [
      FIXTURE_ENGLISH,
      {
        source: "embedded",
        language: "de",
        codec: "hdmv_pgs_subtitle",
        default: false,
        forced: false,
        hearingImpaired: false,
        unsupportedReason: "unsupported subtitle codec: hdmv_pgs_subtitle",
      },
      {
        source: "sidecar",
        language: "es",
        default: false,
        forced: false,
        hearingImpaired: false,
      },
    ],
  },
};

/** A remembered French preference applied to the next title: its forced track is chosen. */
export const RememberedPreference: Story = {
  args: { selected: 2 },
};
