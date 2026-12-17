/**
 * Storybook stories for {@link NextEpisodeCard}: counting down before the
 * end with a frame, the same without one, after the end, hidden under the
 * open Audio & subtitles panel, and a title holding markup. Drawn on the
 * player's black stage. `NextEpisodeCard.stories.test.tsx`
 * renders each story.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> Player / NextEpisodeCard / Counting
 * ```
 */
import "./Player.css";

import type { Meta, StoryObj } from "@storybook/react-vite";
import type { ReactElement } from "react";
import { fn } from "storybook/test";

import { fixtureFrame } from "../ui/fixtureFrame";
import { NextEpisodeCard } from "./NextEpisodeCard";
import type { NextUp } from "./nextEpisode";
import { PlayerOverlay } from "./PlayerOverlay";
import { SubtitleMenu } from "./SubtitleMenu";
import { FIXTURE_SUBTITLE_TRACKS } from "./SubtitleMenu.stories";

/** The next episode every story offers unless it says otherwise. */
const FIXTURE_NEXT: NextUp = {
  id: "fixture-episode-12",
  title: "The Silent World of Nicholas Quinn",
  episodeLabel: "S1:E3",
  href: "#/play/episode/fixture-episode-12",
  imageUrl: fixtureFrame(260, 25),
};

/**
 * The card on the player's stage, as it shows near an episode's end.
 *
 * @param Story - The story being decorated.
 * @returns The story on the stage.
 */
function Stage(Story: () => ReactElement): ReactElement {
  return (
    <div className="player">
      <Story />
    </div>
  );
}

/** Shared meta: the card before the end, counting from ten. */
const meta = {
  title: "Player/NextEpisodeCard",
  component: NextEpisodeCard,
  decorators: [Stage],
  parameters: { layout: "fullscreen" },
  args: {
    next: FIXTURE_NEXT,
    running: false,
    ended: false,
    onPlay: fn(),
    onDismiss: fn(),
  },
} satisfies Meta<typeof NextEpisodeCard>;

export default meta;

/** One story of {@link NextEpisodeCard}. */
type Story = StoryObj<typeof meta>;

/** Twenty seconds before the end: the frame, the countdown running, Watch credits. */
export const Counting: Story = { args: { running: true } };

/** An episode no scan has taken a frame of yet. */
export const WithoutFrame: Story = {
  args: {
    next: {
      id: FIXTURE_NEXT.id,
      title: FIXTURE_NEXT.title,
      episodeLabel: FIXTURE_NEXT.episodeLabel,
      href: FIXTURE_NEXT.href,
    },
  },
};

/** After the end: the dismiss button reads Cancel. */
export const Ended: Story = { args: { ended: true } };

/**
 * Near the end with the Audio & subtitles panel open (#1336): the player hides
 * the card while the panel holds its corner, counting on underneath. Turn the
 * `hidden` control off to see the overlap it avoids.
 */
export const HiddenUnderPanel: Story = {
  args: { running: true, hidden: true },
  render: (args) => (
    <>
      <PlayerOverlay
        heading={{
          name: "Service of All the Dead",
          seriesTitle: "Inspector Morse",
          episodeLabel: "S1:E2",
          backHref: "#/title/series/fixture-series",
        }}
        playing
        currentTime={3110}
        duration={3125}
        bufferedEnd={3125}
        volume={0.8}
        buffering={false}
        muted={false}
        fullscreen={false}
        canFullscreen
        visible
        panelOpen
        hasPanel
        onTogglePlay={fn()}
        onSkip={fn()}
        onSeek={fn()}
        onVolume={fn()}
        onToggleMute={fn()}
        onToggleFullscreen={fn()}
        onTogglePanel={fn()}
        panel={
          <SubtitleMenu
            tracks={FIXTURE_SUBTITLE_TRACKS}
            selected={0}
            onSelect={fn()}
          />
        }
        nextHref={FIXTURE_NEXT.href}
      />
      <NextEpisodeCard {...args} />
    </>
  ),
};

/** A title holding markup, shown as text. */
export const UntrustedTitle: Story = {
  args: {
    next: {
      ...FIXTURE_NEXT,
      title: '<b>Last Bus</b> <script>alert("x")</script> to Woodstock',
    },
  },
};
