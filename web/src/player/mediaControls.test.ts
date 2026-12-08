/**
 * Tests for `mediaControls`, the commands the player's controls and shortcuts
 * give its `<video>`, and what each announces (#1553).
 *
 * Each test runs on a detached jsdom `<video>` given writable own properties
 * for `paused`, `currentTime`, `duration`, `volume` and `muted` (jsdom plays
 * nothing and keeps `duration` NaN), and mocks for `play` and `pause`, so a
 * test sets where playback is and reads back what the command wrote. Nothing
 * renders, so nothing needs `act`.
 *
 * Scenarios and the attributes each one checks:
 * 1. Play or pause follows the element and is announced: `play`'s and
 *    `pause`'s call counts and `announce`'s calls, paused and playing.
 * 2. A refused play is swallowed, and the next one is tried again: no
 *    unhandled rejection, `announce`'s calls and `play`'s call count.
 * 3. A browser whose `play` returns nothing still plays: no throw, `play`'s
 *    call count.
 * 4. A seek lands where asked within the length: `currentTime`.
 * 5. A seek is clamped to 0 and to the length, edges included: `currentTime`
 *    for a negative target, 0, the length and past it.
 * 6. With an unknown or endless length every seek lands on 0 (current
 *    behaviour): `currentTime` for NaN and Infinity.
 * 7. A skip moves from the position, clamped the same way: `currentTime`
 *    after forward and back skips, past the end and before the start.
 * 8. A volume is set and announced as a rounded percentage: `volume` and
 *    `announce`'s calls.
 * 9. A volume is clamped to 0–1: `volume` and the announcement above 1 and
 *    below 0.
 * 10. An audible volume unmutes, a silent one leaves mute alone: `muted` after
 *     setting 0.3 and 0 while muted, and 0 while unmuted.
 * 11. A volume step moves from the current volume, clamped: `volume` and the
 *     announcement up, down and past 1.
 * 12. A volume step while muted starts from 0: `volume`, `muted` and the
 *     announcement for a step up and a step down.
 * 13. Mute toggles and is announced: `muted` and `announce`'s calls, each way.
 * 14. Every command does nothing without an element: no throw, and no
 *     `announce` call.
 * 15. A command acts on the element the ref holds when it is called, not
 *     when the commands were made: `announce`'s calls and `muted`.
 *
 * Out of scope: which control or key calls which command and the overlay
 * redrawn from the element's events (`Player.test.tsx`, `usePlayerKeys.test.ts`),
 * the announcer's markup (`Player.test.tsx`), and `seconds` itself
 * (`mediaSeconds.test.ts`).
 */
import type { RefObject } from "react";

import { describe, expect, it, type Mock, vi } from "vitest";

import { flush } from "../testing/async";

import { type MediaControls, mediaControls } from "./mediaControls";

/** The element properties a test sets and a command writes. */
interface MediaValues {
  /** `HTMLMediaElement.paused`. */
  paused: boolean;
  /** `HTMLMediaElement.currentTime`, in seconds. */
  currentTime: number;
  /** `HTMLMediaElement.duration`, in seconds. */
  duration: number;
  /** `HTMLMediaElement.volume`, 0 to 1. */
  volume: number;
  /** `HTMLMediaElement.muted`. */
  muted: boolean;
}

/** A paused, unmuted 100 s video at its start and at volume 0.5. */
const MEDIA: MediaValues = {
  paused: true,
  currentTime: 0,
  duration: 100,
  volume: 0.5,
  muted: false,
};

/**
 * Makes the commands for a detached `<video>` holding {@link MEDIA} with
 * `values` over it, as writable own properties, and mocked `play` (resolving)
 * and `pause`.
 *
 * @param values - The properties that differ from {@link MEDIA}.
 * @returns The commands, the element, and the `announce`, `play` and `pause`
 *   mocks.
 */
function controlsFor(values: Partial<MediaValues> = {}) {
  const video = document.createElement("video");
  for (const [name, value] of Object.entries({ ...MEDIA, ...values })) {
    Object.defineProperty(video, name, {
      value,
      writable: true,
      configurable: true,
    });
  }
  const play = vi.fn<() => Promise<void>>(() => Promise.resolve());
  const pause = vi.fn<() => void>();
  video.play = play;
  video.pause = pause;
  const announce = vi.fn<(text: string) => void>();
  const ref: RefObject<HTMLVideoElement | null> = { current: video };
  return {
    controls: mediaControls(ref, announce),
    video,
    announce,
    play,
    pause,
  };
}

/**
 * The texts `announce` was called with, in order.
 *
 * @param announce - The mock.
 * @returns One text per call.
 */
function announced(announce: Mock<(text: string) => void>): string[] {
  return announce.mock.calls.map(([text]) => text);
}

describe("mediaControls play and pause", () => {
  it("plays a paused video and announces Playing", () => {
    // Asserts: play's and pause's call counts; announce's calls.
    const { controls, announce, play, pause } = controlsFor({ paused: true });

    controls.togglePlay();

    expect(play).toHaveBeenCalledTimes(1);
    expect(pause).not.toHaveBeenCalled();
    expect(announced(announce)).toEqual(["Playing"]);
  });

  it("pauses a playing video and announces Paused", () => {
    // Asserts: pause's and play's call counts; announce's calls.
    const { controls, announce, play, pause } = controlsFor({ paused: false });

    controls.togglePlay();

    expect(pause).toHaveBeenCalledTimes(1);
    expect(play).not.toHaveBeenCalled();
    expect(announced(announce)).toEqual(["Paused"]);
  });

  it("swallows a refused play and tries again on the next toggle", async () => {
    // Asserts: no unhandled rejection; announce's calls; play's call count.
    const { controls, announce, play } = controlsFor({ paused: true });
    play.mockImplementationOnce(() =>
      Promise.reject(new DOMException("autoplay refused", "NotAllowedError")),
    );

    controls.togglePlay();
    await flush();
    controls.togglePlay();

    expect(play).toHaveBeenCalledTimes(2);
    expect(announced(announce)).toEqual(["Playing", "Playing"]);
  });

  it("plays in a browser whose play returns nothing", () => {
    // Asserts: no throw; play's call count.
    const { controls, play } = controlsFor({ paused: true });
    play.mockImplementation(() => undefined as unknown as Promise<void>);

    expect(() => controls.togglePlay()).not.toThrow();
    expect(play).toHaveBeenCalledTimes(1);
  });
});

describe("mediaControls seeking", () => {
  it("seeks to a position within the length", () => {
    // Asserts: currentTime.
    const { controls, video } = controlsFor({ duration: 100 });

    controls.seekTo(42.5);

    expect(video.currentTime).toBe(42.5);
  });

  it.each([
    { to: -5, lands: 0 },
    { to: 0, lands: 0 },
    { to: 100, lands: 100 },
    { to: 130, lands: 100 },
  ])(
    "seeks to $lands for a target of $to in a 100 s video",
    ({ to, lands }) => {
      // Asserts: currentTime.
      const { controls, video } = controlsFor({
        currentTime: 50,
        duration: 100,
      });

      controls.seekTo(to);

      expect(video.currentTime).toBe(lands);
    },
  );

  it.each([
    { label: "an unknown", duration: Number.NaN },
    { label: "an endless", duration: Number.POSITIVE_INFINITY },
  ])(
    "seeks to 0 whatever the target with $label length (current behaviour)",
    ({ duration }) => {
      // Asserts: currentTime.
      const { controls, video } = controlsFor({ currentTime: 50, duration });

      controls.seekTo(30);

      expect(video.currentTime).toBe(0);
    },
  );

  it.each([
    { by: 10, lands: 60 },
    { by: -10, lands: 40 },
    { by: 70, lands: 100 },
    { by: -70, lands: 0 },
  ])("skips by $by from 50 s to $lands in a 100 s video", ({ by, lands }) => {
    // Asserts: currentTime.
    const { controls, video } = controlsFor({ currentTime: 50, duration: 100 });

    controls.skip(by);

    expect(video.currentTime).toBe(lands);
  });

  it("skips from where the previous skip landed", () => {
    // Asserts: currentTime after two skips.
    const { controls, video } = controlsFor({ currentTime: 50, duration: 100 });

    controls.skip(10);
    controls.skip(10);

    expect(video.currentTime).toBe(70);
  });
});

describe("mediaControls volume", () => {
  it("sets the volume and announces it as a percentage", () => {
    // Asserts: volume; announce's calls.
    const { controls, video, announce } = controlsFor({ volume: 1 });

    controls.setVolume(0.25);

    expect(video.volume).toBe(0.25);
    expect(announced(announce)).toEqual(["Volume 25%"]);
  });

  it("rounds the announced percentage", () => {
    // Asserts: volume; announce's calls.
    const { controls, video, announce } = controlsFor();

    controls.setVolume(0.666);

    expect(video.volume).toBe(0.666);
    expect(announced(announce)).toEqual(["Volume 67%"]);
  });

  it.each([
    { value: 1.5, volume: 1, text: "Volume 100%" },
    { value: -0.5, volume: 0, text: "Volume 0%" },
  ])("clamps a volume of $value to $volume", ({ value, volume, text }) => {
    // Asserts: volume; announce's calls.
    const { controls, video, announce } = controlsFor();

    controls.setVolume(value);

    expect(video.volume).toBe(volume);
    expect(announced(announce)).toEqual([text]);
  });

  it("unmutes for an audible volume", () => {
    // Asserts: muted.
    const { controls, video } = controlsFor({ muted: true });

    controls.setVolume(0.3);

    expect(video.muted).toBe(false);
  });

  it.each([{ muted: true }, { muted: false }])(
    "leaves muted at $muted for a volume of 0",
    ({ muted }) => {
      // Asserts: muted; volume.
      const { controls, video } = controlsFor({ muted });

      controls.setVolume(0);

      expect(video.muted).toBe(muted);
      expect(video.volume).toBe(0);
    },
  );

  it.each([
    { by: 0.1, volume: 0.6, text: "Volume 60%" },
    { by: -0.1, volume: 0.4, text: "Volume 40%" },
  ])("steps the volume by $by from 0.5", ({ by, volume, text }) => {
    // Asserts: volume; announce's calls.
    const { controls, video, announce } = controlsFor({ volume: 0.5 });

    controls.nudgeVolume(by);

    expect(video.volume).toBeCloseTo(volume);
    expect(announced(announce)).toEqual([text]);
  });

  it("stops a step up at full volume", () => {
    // Asserts: volume; announce's calls.
    const { controls, video, announce } = controlsFor({ volume: 0.95 });

    controls.nudgeVolume(0.1);

    expect(video.volume).toBe(1);
    expect(announced(announce)).toEqual(["Volume 100%"]);
  });

  it("steps up from 0 while muted, unmuting one step up", () => {
    // Asserts: volume; muted; announce's calls.
    const { controls, video, announce } = controlsFor({
      volume: 0.8,
      muted: true,
    });

    controls.nudgeVolume(0.1);

    expect(video.volume).toBeCloseTo(0.1);
    expect(video.muted).toBe(false);
    expect(announced(announce)).toEqual(["Volume 10%"]);
  });

  it("steps down from 0 while muted, staying muted at 0", () => {
    // Asserts: volume; muted; announce's calls.
    const { controls, video, announce } = controlsFor({
      volume: 0.8,
      muted: true,
    });

    controls.nudgeVolume(-0.1);

    expect(video.volume).toBe(0);
    expect(video.muted).toBe(true);
    expect(announced(announce)).toEqual(["Volume 0%"]);
  });
});

describe("mediaControls mute", () => {
  it("mutes an unmuted video and announces Muted", () => {
    // Asserts: muted; announce's calls.
    const { controls, video, announce } = controlsFor({ muted: false });

    controls.toggleMute();

    expect(video.muted).toBe(true);
    expect(announced(announce)).toEqual(["Muted"]);
  });

  it("unmutes a muted video and announces Unmuted", () => {
    // Asserts: muted; announce's calls.
    const { controls, video, announce } = controlsFor({ muted: true });

    controls.toggleMute();

    expect(video.muted).toBe(false);
    expect(announced(announce)).toEqual(["Unmuted"]);
  });
});

describe("mediaControls without an element", () => {
  it.each([
    { command: "togglePlay", run: (c: MediaControls) => c.togglePlay() },
    { command: "seekTo", run: (c: MediaControls) => c.seekTo(10) },
    { command: "skip", run: (c: MediaControls) => c.skip(10) },
    { command: "setVolume", run: (c: MediaControls) => c.setVolume(0.5) },
    { command: "nudgeVolume", run: (c: MediaControls) => c.nudgeVolume(0.1) },
    { command: "toggleMute", run: (c: MediaControls) => c.toggleMute() },
  ])("does nothing and announces nothing on $command", ({ run }) => {
    // Asserts: no throw; announce's call count.
    const announce = vi.fn<(text: string) => void>();
    const controls = mediaControls({ current: null }, announce);

    expect(() => run(controls)).not.toThrow();
    expect(announce).not.toHaveBeenCalled();
  });

  it("acts on the element the ref holds when a command is called", () => {
    // Asserts: announce's calls; muted.
    const announce = vi.fn<(text: string) => void>();
    const ref: RefObject<HTMLVideoElement | null> = { current: null };
    const controls = mediaControls(ref, announce);
    controls.toggleMute();
    const video = document.createElement("video");

    ref.current = video;
    controls.toggleMute();

    expect(video.muted).toBe(true);
    expect(announced(announce)).toEqual(["Muted"]);
  });
});
