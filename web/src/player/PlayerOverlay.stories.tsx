/**
 * Storybook stories for {@link PlayerOverlay}: playing with the controls
 * shown, the same faded out, buffering, paused, with the Audio & subtitles
 * panel open, and an episode's three-part title line. Drawn over a stand-in
 * frame, since the overlay is stateless and plays nothing.
 * `PlayerOverlay.stories.test.tsx` renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Player / PlayerOverlay / PanelOpen
 * ```
 */
import "./Player.css";

import type { Meta, StoryObj } from "@storybook/react-vite";
import type { ReactElement } from "react";
import { fn } from "storybook/test";

import { fixtureFrame } from "../ui/fixtureFrame";
import { AudioMenu } from "./AudioMenu";
import { FIXTURE_AUDIO_TRACKS } from "./AudioMenu.stories";
import { PlayerOverlay } from "./PlayerOverlay";
import { SubtitleMenu } from "./SubtitleMenu";
import { FIXTURE_SUBTITLE_TRACKS } from "./SubtitleMenu.stories";

/**
 * The overlay on a stand-in frame filling the canvas, as the stage draws it.
 *
 * @param Story - The story being decorated.
 * @returns The story over the frame.
 */
function Stage(Story: () => ReactElement): ReactElement {
  return (
    <div className="player">
      <img className="player__video" src={fixtureFrame(215, 30)} alt="" />
      <Story />
    </div>
  );
}

/** Shared meta: a movie twelve minutes into an hour and a half, a third buffered. */
const meta = {
  title: "Player/PlayerOverlay",
  component: PlayerOverlay,
  decorators: [Stage],
  parameters: { layout: "fullscreen" },
  args: {
    heading: {
      name: "Night of the Living Dead",
      seriesTitle: null,
      episodeLabel: null,
      backHref: "#/title/movie/fixture-movie",
    },
    playing: true,
    currentTime: 742,
    duration: 5760,
    bufferedEnd: 1900,
    volume: 0.8,
    muted: false,
    buffering: false,
    fullscreen: false,
    canFullscreen: true,
    visible: true,
    panelOpen: false,
    hasPanel: true,
    onTogglePlay: fn(),
    onSkip: fn(),
    onSeek: fn(),
    onVolume: fn(),
    onToggleMute: fn(),
    onToggleFullscreen: fn(),
    onTogglePanel: fn(),
  },
} satisfies Meta<typeof PlayerOverlay>;

export default meta;

/** A story of {@link PlayerOverlay}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** Playing, the controls shown after a pointer move. */
export const Visible: Story = {};

/** Playing, three seconds without input: the controls have faded. */
export const Hidden: Story = { args: { visible: false } };

/**
 * Waiting for data or a renewed URL (#61), the controls faded: the spinner
 * alone. Switch `visible` on in the controls to see it around Pause.
 */
export const Buffering: Story = { args: { buffering: true, visible: false } };

/** Paused: the controls stay. */
export const Paused: Story = { args: { playing: false } };

/** The Audio & subtitles panel open, holding both menus. */
export const PanelOpen: Story = {
  args: {
    playing: false,
    panelOpen: true,
    panel: (
      <>
        <SubtitleMenu
          tracks={FIXTURE_SUBTITLE_TRACKS}
          selected={0}
          onSelect={fn()}
        />
        <AudioMenu
          tracks={FIXTURE_AUDIO_TRACKS}
          selected={0}
          onSelect={fn()}
          supported
        />
      </>
    ),
  },
};

/** An episode: series, episode number and the episode's own title. */
export const Episode: Story = {
  args: {
    heading: {
      name: "The Wench Is Dead",
      seriesTitle: "Inspector Morse",
      episodeLabel: "S8:E1",
      backHref: "#/title/series/fixture-series",
    },
  },
};
