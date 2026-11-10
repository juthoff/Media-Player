/**
 * Storybook stories for {@link AudioMenu}, one per state the menu shows: a
 * title with one track, several tracks, tracks the browser cannot play, a
 * remembered language already applied, and a browser that cannot switch
 * audio tracks at all.
 *
 * The menu is stateless, so every story is fixture tracks plus a `selected`
 * and `supported`; choosing in the workshop logs the action but does not move
 * the selection, and nothing is stored. `AudioMenu.stories.test.tsx` renders
 * each one under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> AudioMenu / SeveralTracks
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import { fn } from "storybook/test";

import type { AudioTrack } from "./audioChoice";
import { AudioMenu } from "./AudioMenu";

/** The film's own default English track, shared by every story. */
const FIXTURE_ENGLISH: AudioTrack = {
  index: 1,
  codec: "aac",
  language: "en",
  default: true,
  forced: false,
  channels: 6,
  playable: true,
};

/**
 * Playable tracks of a typical film: an English 5.1 default, a German dub and
 * an English stereo commentary. Exported for the player-page story, and kept
 * out of the story list by `excludeStories`.
 */
export const FIXTURE_AUDIO_TRACKS: AudioTrack[] = [
  FIXTURE_ENGLISH,
  {
    index: 2,
    codec: "aac",
    language: "de",
    default: false,
    forced: false,
    channels: 2,
    playable: true,
  },
  {
    index: 3,
    codec: "aac",
    language: "en",
    title: "Director's commentary",
    default: false,
    forced: false,
    channels: 2,
    playable: true,
  },
];

/** Shared meta: every story renders {@link AudioMenu} with its own tracks. */
const meta = {
  title: "AudioMenu",
  component: AudioMenu,
  excludeStories: ["FIXTURE_AUDIO_TRACKS"],
  args: {
    tracks: FIXTURE_AUDIO_TRACKS,
    selected: 0,
    onSelect: fn(),
    supported: true,
  },
} satisfies Meta<typeof AudioMenu>;

export default meta;

/** A story of {@link AudioMenu}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** A title with a single audio track: nothing to choose, so no menu. */
export const SingleTrack: Story = {
  args: { tracks: [FIXTURE_ENGLISH] },
};

/** Several playable tracks, the file's default chosen. */
export const SeveralTracks: Story = {};

/**
 * Tracks the browser cannot direct-play, listed disabled: one with the
 * server's reason, one without, which reads only as unavailable.
 */
export const UnplayableTracks: Story = {
  args: {
    tracks: [
      FIXTURE_ENGLISH,
      {
        index: 2,
        codec: "ac3",
        language: "fr",
        default: false,
        forced: false,
        channels: 6,
        playable: false,
        playabilityReason: "unsupported audio codec: ac3",
      },
      {
        index: 3,
        codec: "dts",
        language: "es",
        default: false,
        forced: false,
        playable: false,
      },
    ],
  },
};

/** A remembered German preference applied to the next title: the dub is chosen. */
export const RememberedPreference: Story = {
  args: { selected: 1 },
};

/** A browser without `audioTracks` (anything but Safari): the menu is hidden. */
export const Unsupported: Story = {
  args: { supported: false },
};
