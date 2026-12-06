/**
 * Storybook stories for {@link PlayerView}, one per playback state the player
 * page renders: loading, playing, renewing an expired URL, and each failure
 * the viewer is told about. Two more, `PlayingWithSubtitles` and
 * `PlayingWithAudio`, show the track menus in place on the page. The menus'
 * own states are in `SubtitleMenu.stories.tsx` and `AudioMenu.stories.tsx`.
 *
 * The stories drive the stateless view with fixture states, so no story makes
 * a request or holds a signed stream URL (`.claude/rules/web.md`).
 * `PlayerPage.stories.test.tsx` renders each one under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> PlayerPage / Renewing
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";

import { fn } from "storybook/test";

import { FIXTURE_AUDIO_TRACKS } from "./AudioMenu.stories";
import { FIXTURE_STREAM_URL } from "./Player.stories";
import { PlayerView } from "./PlayerPage";
import { FIXTURE_SUBTITLE_TRACKS } from "./SubtitleMenu.stories";

/** The title the playing and renewing stories show. */
const FIXTURE_TITLE = "Night of the Living Dead";

/** The overlay's heading and Back route for {@link FIXTURE_TITLE}. */
const FIXTURE_CONTEXT = {
  name: FIXTURE_TITLE,
  seriesTitle: null,
  episodeLabel: null,
  backHref: "#/title/movie/fixture-movie",
};

/** Shared meta: every story renders {@link PlayerView} with its own `state`. */
const meta = {
  title: "PlayerPage",
  component: PlayerView,
  args: { state: { status: "loading" } },
} satisfies Meta<typeof PlayerView>;

export default meta;

/** A story of {@link PlayerView}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** Metadata and the stream URL are still on their way. */
export const Loading: Story = {};

/** Both answers arrived: the player on the fixture URL, from the start. */
export const Playing: Story = {
  args: {
    state: {
      status: "ready",
      title: FIXTURE_TITLE,
      context: FIXTURE_CONTEXT,
      streamUrl: FIXTURE_STREAM_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
    },
  },
};

/**
 * Playing a title with several audio tracks, the default English one chosen.
 * The menu appears only once the video's metadata shows the browser can switch
 * tracks, and the fixture URL loads no metadata in any browser, so the menu
 * never shows here: this story checks the page around it. The menu's own
 * states are in `AudioMenu.stories.tsx`; the menu in place is checked by eye
 * in Safari against a real title.
 */
export const PlayingWithAudio: Story = {
  args: {
    state: {
      status: "ready",
      title: FIXTURE_TITLE,
      context: FIXTURE_CONTEXT,
      streamUrl: FIXTURE_STREAM_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: [],
      audioTracks: FIXTURE_AUDIO_TRACKS,
      runtimeSeconds: 5460.5,
    },
    audio: {
      tracks: FIXTURE_AUDIO_TRACKS,
      selected: 0,
      onSelect: fn(),
    },
  },
};

/**
 * Playing a title with subtitles: the menu below the player, the file's
 * default English track chosen. No `src`, so no `<track>` loads: a story makes
 * no request, and a fixture Blob URL would resolve to nothing.
 */
export const PlayingWithSubtitles: Story = {
  args: {
    state: {
      status: "ready",
      title: FIXTURE_TITLE,
      context: FIXTURE_CONTEXT,
      streamUrl: FIXTURE_STREAM_URL,
      startAt: 0,
      resume: false,
      subtitleTracks: FIXTURE_SUBTITLE_TRACKS,
      audioTracks: [],
      runtimeSeconds: 5460.5,
    },
    subtitles: {
      tracks: FIXTURE_SUBTITLE_TRACKS,
      selected: 0,
      onSelect: fn(),
      src: null,
      failed: false,
    },
  },
};

/** The URL expired mid-film: the player stays up while a fresh one is fetched. */
export const Renewing: Story = {
  args: {
    state: {
      status: "renewing",
      title: FIXTURE_TITLE,
      context: FIXTURE_CONTEXT,
      streamUrl: FIXTURE_STREAM_URL,
      startAt: 1312,
      subtitleTracks: [],
      audioTracks: [],
      runtimeSeconds: 5460.5,
    },
  },
};

/** A request failed for a reason the viewer cannot act on. */
export const FetchError: Story = {
  args: { state: { status: "error", kind: "failed" } },
};

/** The server indexed the title but the browser cannot direct-play it (409). */
export const NotPlayable: Story = {
  args: { state: { status: "error", kind: "not-playable" } },
};

/** This browser holds no device token, or the server refused it (401). */
export const Unpaired: Story = {
  args: { state: { status: "error", kind: "unpaired" } },
};
