/**
 * Tests for `useStallWatch`, the hook that notices a `<video>` stuck waiting
 * for data while it should be playing, and reports where it stopped so the
 * player can renew an expired stream URL (#56): some browsers only stall on
 * the 403 of an expired URL and never fire `error`.
 *
 * jsdom plays nothing, so the `<video>` is a detached element given own
 * `paused` and `currentTime` properties, held in a ref object the test builds
 * itself, and its media events are fired by hand. Timers are Vitest's fake
 * ones; an advance is wrapped in `act` like every rerender.
 *
 * Scenarios and the attributes each one checks:
 * 1. The grace period is eight seconds: `STALL_RENEW_MS`.
 * 2. `waiting` while playing reports the position after the grace period,
 *    once: `onStall`'s calls at `STALL_RENEW_MS - 1`, at `STALL_RENEW_MS` and
 *    long after.
 * 3. A second `waiting` does not restart a running timer: `onStall`'s calls
 *    at `STALL_RENEW_MS` after the first.
 * 4. `playing`, `pause`, `ended` and a `timeupdate` that moved the position
 *    each disarm the timer: `onStall`'s call count long after.
 * 5. A `timeupdate` at the same position does not disarm: `onStall`'s calls
 *    at `STALL_RENEW_MS` after the `waiting`.
 * 6. A `waiting` after a disarm arms a full new period: `onStall`'s calls
 *    just before and at `STALL_RENEW_MS` after it.
 * 7. `waiting` or `stalled` while paused arms nothing: `onStall`'s call count
 *    and `vi.getTimerCount()`.
 * 8. `stalled` while playing behaves like `waiting`: `onStall`'s calls.
 * 9. `emptied` and `loadstart` (a new `src`) each disarm: `onStall`'s call
 *    count long after.
 * 10. Unmounting clears the timer and the listeners: `onStall`'s call count
 *     and `vi.getTimerCount()` after an armed unmount and a later `waiting`.
 * 11. The latest `onStall` is called after a rerender: each mock's calls.
 *
 * Out of scope: what a stall leads to (`usePlayback.test.ts` and, end to
 * end, `PlayerPage.test.tsx`), and a ref that holds no element, which the
 * spec for #56 does not cover.
 */
import type { RefObject } from "react";

import { act, cleanup, fireEvent, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { STALL_RENEW_MS, useStallWatch } from "./useStallWatch";

/** The `onStall` mock's type. */
type OnStall = ReturnType<typeof vi.fn<(currentTime: number) => void>>;

/** The hook's changing argument, as a prop so a rerender can change it. */
interface Props {
  /** The callback a stall is reported to. */
  onStall: (currentTime: number) => void;
}

/** Where the element stands while stalled, in seconds. */
const POSITION = 1234.5;

/** Long enough after any timer the hook could have armed to have fired it. */
const LONG_AFTER = STALL_RENEW_MS * 4;

/**
 * Sets a detached element's playback state through own properties: jsdom
 * keeps `paused` true and plays nothing.
 *
 * @param video - The element.
 * @param values - The properties to set.
 */
function stubVideo(
  video: HTMLVideoElement,
  values: { currentTime?: number; paused?: boolean },
): void {
  for (const [name, value] of Object.entries(values)) {
    Object.defineProperty(video, name, {
      value,
      writable: true,
      configurable: true,
    });
  }
}

/**
 * A detached `<video>` at {@link POSITION}, playing unless told otherwise.
 *
 * @param paused - Whether it is paused.
 * @returns The element.
 */
function videoPlaying(paused = false): HTMLVideoElement {
  const video = document.createElement("video");
  stubVideo(video, { currentTime: POSITION, paused });
  return video;
}

/**
 * Renders `useStallWatch` on a ref the test owns.
 *
 * @param element - What the ref holds.
 * @param onStall - The first callback.
 * @returns The `renderHook` result.
 */
function renderWatch(element: HTMLVideoElement, onStall: OnStall) {
  const video: RefObject<HTMLVideoElement | null> = { current: element };
  return renderHook(
    ({ onStall: current }: Props) => useStallWatch(video, current),
    { initialProps: { onStall } },
  );
}

/**
 * Fires a media event of `type` on `video`, as the browser would.
 *
 * @param video - The element.
 * @param type - The event's type, such as `waiting`.
 */
function fire(video: HTMLVideoElement, type: string): void {
  act(() => {
    fireEvent(video, new Event(type));
  });
}

/**
 * Moves the fake clock on inside `act`.
 *
 * @param ms - How far to move it.
 */
function advance(ms: number): void {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

beforeEach(() => {
  vi.useFakeTimers({
    toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("useStallWatch", () => {
  it("waits eight seconds before calling a stall a stall", () => {
    // Asserts: STALL_RENEW_MS.
    expect(STALL_RENEW_MS).toBe(8000);
  });

  it("reports the position once when playback waits for the whole grace period", () => {
    // Asserts: onStall's calls at STALL_RENEW_MS - 1, at STALL_RENEW_MS and long after.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    renderWatch(video, onStall);

    fire(video, "waiting");
    advance(STALL_RENEW_MS - 1);
    expect(onStall).not.toHaveBeenCalled();
    advance(1);
    expect(onStall.mock.calls).toEqual([[POSITION]]);

    advance(LONG_AFTER);
    expect(onStall).toHaveBeenCalledTimes(1);
  });

  it("does not restart a running timer on a second waiting", () => {
    // Asserts: onStall's calls STALL_RENEW_MS after the first waiting.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    renderWatch(video, onStall);

    fire(video, "waiting");
    advance(5000);
    fire(video, "waiting");
    advance(STALL_RENEW_MS - 5000);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
  });

  it.each([
    { label: "playing", type: "playing", moveTo: undefined },
    { label: "pause", type: "pause", moveTo: undefined },
    { label: "ended", type: "ended", moveTo: undefined },
    {
      label: "a timeupdate that moved the position",
      type: "timeupdate",
      moveTo: POSITION + 0.25,
    },
  ])("disarms on $label within the grace period", ({ type, moveTo }) => {
    // Asserts: onStall's call count long after.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    renderWatch(video, onStall);

    fire(video, "waiting");
    advance(4000);
    if (moveTo !== undefined) {
      stubVideo(video, { currentTime: moveTo });
    }
    fire(video, type);
    advance(LONG_AFTER);

    expect(onStall).not.toHaveBeenCalled();
  });

  it("keeps the timer through a timeupdate at the same position", () => {
    // Asserts: onStall's calls STALL_RENEW_MS after the waiting.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    renderWatch(video, onStall);

    fire(video, "waiting");
    advance(4000);
    fire(video, "timeupdate");
    advance(STALL_RENEW_MS - 4000);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
  });

  it("arms a full new grace period on a waiting after a disarm", () => {
    // Asserts: onStall's calls just before and at STALL_RENEW_MS after the second waiting.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    renderWatch(video, onStall);
    fire(video, "waiting");
    advance(4000);
    fire(video, "playing");

    fire(video, "waiting");
    advance(STALL_RENEW_MS - 1);
    expect(onStall).not.toHaveBeenCalled();
    advance(1);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
  });

  it.each(["waiting", "stalled"])("arms nothing on %s while paused", (type) => {
    // Asserts: onStall's call count and vi.getTimerCount().
    const onStall: OnStall = vi.fn();
    const video = videoPlaying(true);
    renderWatch(video, onStall);

    fire(video, type);
    expect(vi.getTimerCount()).toBe(0);
    advance(LONG_AFTER);

    expect(onStall).not.toHaveBeenCalled();
  });

  it("treats stalled while playing like waiting", () => {
    // Asserts: onStall's calls at STALL_RENEW_MS - 1 and at STALL_RENEW_MS.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    renderWatch(video, onStall);

    fire(video, "stalled");
    advance(STALL_RENEW_MS - 1);
    expect(onStall).not.toHaveBeenCalled();
    advance(1);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
  });

  it.each(["emptied", "loadstart"])(
    "disarms on %s, as a new src starts loading",
    (type) => {
      // Asserts: onStall's call count long after.
      const onStall: OnStall = vi.fn();
      const video = videoPlaying();
      renderWatch(video, onStall);

      fire(video, "waiting");
      advance(4000);
      fire(video, type);
      advance(LONG_AFTER);

      expect(onStall).not.toHaveBeenCalled();
    },
  );

  it("clears its timer and its listeners on unmount", () => {
    // Asserts: onStall's call count and vi.getTimerCount() after an armed
    // unmount, and after a later waiting.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { unmount } = renderWatch(video, onStall);
    fire(video, "waiting");

    unmount();
    expect(vi.getTimerCount()).toBe(0);
    advance(LONG_AFTER);
    fire(video, "waiting");
    advance(LONG_AFTER);

    expect(onStall).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("calls the latest onStall after a rerender", () => {
    // Asserts: each mock's calls once the grace period ends.
    const first: OnStall = vi.fn();
    const second: OnStall = vi.fn();
    const video = videoPlaying();
    const { rerender } = renderWatch(video, first);

    fire(video, "waiting");
    advance(4000);
    rerender({ onStall: second });
    advance(STALL_RENEW_MS - 4000);

    expect(first).not.toHaveBeenCalled();
    expect(second.mock.calls).toEqual([[POSITION]]);
  });
});
