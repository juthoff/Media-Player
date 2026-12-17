/**
 * Tests for `PlayerPage.stories`, the Storybook stories of `PlayerView`, one
 * per playback state, rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Stories use fixture URLs only: per story whose `args.state` carries a
 *    `streamUrl`, whether it starts with `/stream/`; and `Playing`'s
 *    `streamUrl` against `FIXTURE_STREAM_URL`.
 * 3. Each story renders its state: `Loading` — the `status` text and no
 *    video; `Playing` — one video whose `src` is `FIXTURE_STREAM_URL`;
 *    `Renewing` — one video whose `src` is its own `streamUrl`, a `status`
 *    containing `Reconnecting…` and one `.player-overlay__buffering` spinner
 *    (#61), and `Playing` none; `FetchError`, `NotPlayable`, `Unpaired` —
 *    the `alert` text of the `failed`, `not-playable` and `unpaired` kinds and
 *    no video.
 * 4. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 * 5. `PlayingWithSubtitles` shows the subtitle menu beside the player: one
 *    video on `FIXTURE_STREAM_URL` and the combobox named `Subtitles`.
 * 6. `PlayingWithAudio` shows the audio menu once the video's metadata loads
 *    in a browser that lists one audio track per fixture track: one video on
 *    `FIXTURE_STREAM_URL`, and the combobox named `Audio`.
 *
 * The track menus live in the player's `Audio & subtitles` panel (#1308), so
 * scenarios 5 and 6 open it first, and `Renewing`'s status is one of two (the
 * player's announcer is the other).
 *
 * Out of scope: the Storybook UI and its addons, which run in the Storybook
 * dev server rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { FIXTURE_STREAM_URL } from "./Player.stories";
import * as stories from "./PlayerPage.stories";
import type { PlaybackState } from "./usePlayback";

/** Every story of `PlayerPage.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "FetchError",
  "Loading",
  "NotPlayable",
  "Playing",
  "PlayingWithAudio",
  "PlayingWithSubtitles",
  "Renewing",
  "Unpaired",
];

/** The path prefix of a real signed stream URL, which no story may use. */
const SIGNED_STREAM_PREFIX = "/stream/";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
  vi.restoreAllMocks();
});

/**
 * Returns the stream URL a playback state carries, or null for a state that
 * has none.
 *
 * @param state - A story's `args.state`.
 * @returns The state's `streamUrl`, or null.
 */
function streamUrlOf(state: PlaybackState | undefined): string | null {
  return state !== undefined && "streamUrl" in state ? state.streamUrl : null;
}

describe("PlayerPage stories", () => {
  it("declares exactly one story per playback state", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("uses fixture URLs only, never a signed /stream/ URL", () => {
    // Asserts: per story, streamUrl does not start with /stream/; Playing's equals FIXTURE_STREAM_URL.
    for (const [name, Story] of Object.entries(composed)) {
      const url = streamUrlOf(Story.args.state);
      if (url !== null) {
        expect(url.startsWith(SIGNED_STREAM_PREFIX), name).toBe(false);
      }
    }
    expect(streamUrlOf(composed.Playing.args.state)).toBe(FIXTURE_STREAM_URL);
  });

  it("renders Loading as a Loading… status with no video", () => {
    // Asserts: status role text; video count.
    const { container } = render(<composed.Loading />);

    expect(screen.getByRole("status").textContent).toBe("Loading…");
    expect(container.querySelectorAll("video").length).toBe(0);
  });

  it("renders Playing as one video on the fixture URL", () => {
    // Asserts: video count and src.
    const { container } = render(<composed.Playing />);

    const videos = container.querySelectorAll("video");
    expect(videos.length).toBe(1);
    expect(videos[0]?.getAttribute("src")).toBe(FIXTURE_STREAM_URL);
  });

  it("renders Renewing as its video plus a Reconnecting… status", () => {
    // Asserts: video count and src against args.state.streamUrl; status role text.
    const { container } = render(<composed.Renewing />);

    const videos = container.querySelectorAll("video");
    expect(videos.length).toBe(1);
    expect(videos[0]?.getAttribute("src")).toBe(
      streamUrlOf(composed.Renewing.args.state),
    );
    expect(
      screen.getAllByRole("status").map((status) => status.textContent),
    ).toContain("Reconnecting…");
  });

  it("renders Renewing with the buffering spinner, and Playing without", () => {
    // Asserts: the number of .player-overlay__buffering elements in Renewing (1) and in Playing (0).
    const renewing = render(<composed.Renewing />);
    expect(
      renewing.container.querySelectorAll(".player-overlay__buffering").length,
    ).toBe(1);
    cleanup();

    const { container } = render(<composed.Playing />);

    expect(
      container.querySelectorAll(".player-overlay__buffering").length,
    ).toBe(0);
  });

  it.each([
    {
      story: "FetchError",
      message: "Couldn't load this title. Try again later.",
    },
    {
      story: "NotPlayable",
      message: "This title can't be played in this browser.",
    },
    {
      story: "Unpaired",
      message: "This browser is not paired with the server yet.",
    },
  ] as const)(
    "renders $story as its fixed alert with no video",
    ({ story, message }) => {
      // Asserts: alert role text; video count.
      const Story = composed[story];
      const { container } = render(<Story />);

      expect(screen.getByRole("alert").textContent).toBe(message);
      expect(container.querySelectorAll("video").length).toBe(0);
    },
  );

  it("renders PlayingWithSubtitles as the video plus the Subtitles menu", () => {
    // Asserts: video count and src; the combobox named Subtitles.
    const { container } = render(<composed.PlayingWithSubtitles />);

    const videos = container.querySelectorAll("video");
    expect(videos.length).toBe(1);
    expect(videos[0]?.getAttribute("src")).toBe(FIXTURE_STREAM_URL);
    fireEvent.click(screen.getByRole("button", { name: "Audio & subtitles" }));
    expect(screen.getByRole("combobox", { name: "Subtitles" })).toBeDefined();
  });

  it("renders PlayingWithAudio as the video plus the Audio menu once metadata loads", () => {
    // Asserts: video count and src; the combobox named Audio.
    const Story = composed.PlayingWithAudio;
    const { container } = render(<Story />);
    const videos = container.querySelectorAll("video");
    expect(videos.length).toBe(1);
    const video = videos[0];
    if (video === undefined) {
      throw new Error("expected a <video> element");
    }
    expect(video.getAttribute("src")).toBe(FIXTURE_STREAM_URL);
    // Safari's AudioTrackList, one entry per fixture track; jsdom has none.
    const count = Story.args.audio?.tracks.length ?? 0;
    Object.defineProperty(video, "audioTracks", {
      value: Array.from({ length: count }, (_, position) => ({
        enabled: position === 0,
      })),
      configurable: true,
    });

    // The first load plays (#53), and jsdom does not implement play().
    vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();

    fireEvent.loadedMetadata(video);
    fireEvent.click(screen.getByRole("button", { name: "Audio & subtitles" }));

    expect(screen.getByRole("combobox", { name: "Audio" })).toBeDefined();
  });

  it("persists nothing to web storage when any story renders", () => {
    // Asserts: per story, localStorage.length and sessionStorage.length.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
