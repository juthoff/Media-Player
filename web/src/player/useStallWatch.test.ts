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
 * The hook is also the one place that decides whether the video waits for
 * data (#63), and hands that back as the flag `Player` draws its buffering
 * spinner and announcement from (#61):
 * 12. The flag is false at mount and rises at once on a `waiting` while
 *     playing: the hook's result before and after the event.
 * 13. A `waiting` while paused raises nothing: the hook's result after it.
 * 14. A `stalled` while playing arms the timer but raises no flag, since it
 *     also fires on a network idle while the buffer still plays: the hook's
 *     result after it, and `onStall`'s calls at `STALL_RENEW_MS`.
 * 15. `playing`, `pause`, `ended`, `emptied`, `loadstart`, `error` and a
 *     `timeupdate` that moved the position each end the wait: the hook's
 *     result after the `waiting` (true) and after the event (false).
 * 16. `error` disarms the timer too: `onStall`'s call count long after.
 * 17. A `timeupdate` at the same position ends nothing: the hook's result
 *     after it (true).
 * 18. The timer running out leaves the flag up, as the element still waits:
 *     the hook's result once `onStall` has been called.
 * 19. A second `waiting` during a wait keeps the flag up: the hook's result
 *     after it, and `onStall`'s calls at `STALL_RENEW_MS` after the first.
 * 20. A `waiting` after a `stalled` raises the flag without restarting the
 *     timer the `stalled` armed: the hook's result after it, and `onStall`'s
 *     calls at `STALL_RENEW_MS` after the `stalled`.
 * 21. A `waiting` after a wait ended raises the flag again: the hook's result
 *     after the `waiting`, the `playing` and the second `waiting`.
 *
 * Sequences across a wait, where the flag and the timer must agree:
 * 22. A seek during a wait ends it and the `waiting` at the new position
 *     begins a new one: the hook's result after the moved `timeupdate`
 *     (false) and the second `waiting` (true), `vi.getTimerCount()` after the
 *     `timeupdate` (0), and `onStall`'s calls a millisecond before and at
 *     `STALL_RENEW_MS` after the second `waiting` (the new position).
 * 23. A `waiting` at a new position after a `stalled`, with no `timeupdate`
 *     between, raises the flag on the `stalled`'s timer and starts the wait
 *     from the new position: the hook's result after the `waiting` and after
 *     a `timeupdate` there (true both), and `onStall`'s calls a millisecond
 *     before and at `STALL_RENEW_MS` after the `stalled` (the new position).
 * 24. Under `StrictMode`, which runs the effect, its cleanup and the effect
 *     again, the flag still follows the events and a lasting wait is
 *     reported once: the hook's result after `waiting`, `playing` and a
 *     second `waiting`, `vi.getTimerCount()` then (1), and `onStall`'s calls
 *     at `STALL_RENEW_MS` and long after.
 * 25. A `waiting` after the timer ran out, the flag still up, arms a new
 *     timer, so a stall is reported once per armed timer rather than once per
 *     wait: `onStall`'s calls a millisecond before and at `STALL_RENEW_MS`
 *     after that `waiting`, and the hook's result then (true).
 * 26. A `timeupdate` that moved the position disarms the timer a `stalled`
 *     armed, as on a network idle while the buffer still plays: `onStall`'s
 *     call count long after, and the hook's result after the `timeupdate`
 *     (false).
 *
 * Out of scope: what a stall leads to (`usePlayback.test.ts` and, end to
 * end, `PlayerPage.test.tsx`), how `Player` draws the flag
 * (`Player.test.tsx`), and a ref that holds no element, which the spec for
 * #56 does not cover. No state update after unmount is covered by scenario
 * 10: with the listeners gone nothing can set the flag, and React no longer
 * warns of an update on an unmounted component, so a console check could
 * not fail.
 */
import { Fragment, type RefObject, StrictMode } from "react";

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
 * @param strict - Whether to render under `StrictMode`, whose mount runs
 *   each effect, its cleanup, and the effect again.
 * @returns The `renderHook` result.
 */
function renderWatch(
  element: HTMLVideoElement,
  onStall: OnStall,
  strict = false,
) {
  const video: RefObject<HTMLVideoElement | null> = { current: element };
  return renderHook(
    ({ onStall: current }: Props) => useStallWatch(video, current),
    { initialProps: { onStall }, wrapper: strict ? StrictMode : Fragment },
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

describe("useStallWatch's waiting flag", () => {
  /**
   * The events that end a wait, each with the position the element stands at
   * when it fires: only the `timeupdate` moves it.
   */
  const WAIT_ENDINGS = [
    { label: "playing", type: "playing", moveTo: undefined },
    { label: "pause", type: "pause", moveTo: undefined },
    { label: "ended", type: "ended", moveTo: undefined },
    { label: "emptied", type: "emptied", moveTo: undefined },
    { label: "loadstart", type: "loadstart", moveTo: undefined },
    { label: "error", type: "error", moveTo: undefined },
    {
      label: "a timeupdate that moved the position",
      type: "timeupdate",
      moveTo: POSITION + 0.25,
    },
  ];

  it("is false at mount and true at once on a waiting while playing", () => {
    // Asserts: the hook's result before the waiting (false) and right after it (true).
    const video = videoPlaying();
    const { result } = renderWatch(video, vi.fn());
    expect(result.current).toBe(false);

    fire(video, "waiting");

    expect(result.current).toBe(true);
  });

  it("stays false on a waiting while paused", () => {
    // Asserts: the hook's result after the waiting (false).
    const video = videoPlaying(true);
    const { result } = renderWatch(video, vi.fn());

    fire(video, "waiting");

    expect(result.current).toBe(false);
  });

  it("stays false on a stalled while playing, which still arms the timer", () => {
    // Asserts: the hook's result after the stalled (false); onStall's calls at STALL_RENEW_MS.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);

    fire(video, "stalled");
    expect(result.current).toBe(false);
    advance(STALL_RENEW_MS);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
  });

  it.each(WAIT_ENDINGS)("falls on $label", ({ type, moveTo }) => {
    // Asserts: the hook's result after the waiting (true) and after the ending event (false).
    const video = videoPlaying();
    const { result } = renderWatch(video, vi.fn());
    fire(video, "waiting");
    expect(result.current).toBe(true);

    if (moveTo !== undefined) {
      stubVideo(video, { currentTime: moveTo });
    }
    fire(video, type);

    expect(result.current).toBe(false);
  });

  it("disarms the timer on error within the grace period", () => {
    // Asserts: onStall's call count long after the error (none).
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    renderWatch(video, onStall);

    fire(video, "waiting");
    advance(4000);
    fire(video, "error");
    advance(LONG_AFTER);

    expect(onStall).not.toHaveBeenCalled();
  });

  it("stays true through a timeupdate at the same position", () => {
    // Asserts: the hook's result after the timeupdate (true).
    const video = videoPlaying();
    const { result } = renderWatch(video, vi.fn());
    fire(video, "waiting");

    fire(video, "timeupdate");

    expect(result.current).toBe(true);
  });

  it("stays true once the timer has run out, as the element still waits", () => {
    // Asserts: onStall's calls at STALL_RENEW_MS; the hook's result then (true).
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);
    fire(video, "waiting");

    advance(STALL_RENEW_MS);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
    expect(result.current).toBe(true);
  });

  it("stays true on a second waiting during a wait, without restarting the timer", () => {
    // Asserts: the hook's result after the second waiting (true); onStall's calls STALL_RENEW_MS after the first.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);
    fire(video, "waiting");
    advance(5000);

    fire(video, "waiting");
    expect(result.current).toBe(true);
    advance(STALL_RENEW_MS - 5000);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
  });

  it("rises on a waiting after a stalled without restarting the stalled's timer", () => {
    // Asserts: the hook's result after the waiting (true); onStall's calls STALL_RENEW_MS after the stalled.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);
    fire(video, "stalled");
    advance(5000);

    fire(video, "waiting");
    expect(result.current).toBe(true);
    advance(STALL_RENEW_MS - 5000);

    expect(onStall.mock.calls).toEqual([[POSITION]]);
  });

  it("rises again on a waiting after a wait ended", () => {
    // Asserts: the hook's result after the waiting (true), the playing (false) and the second waiting (true).
    const video = videoPlaying();
    const { result } = renderWatch(video, vi.fn());
    fire(video, "waiting");
    expect(result.current).toBe(true);
    fire(video, "playing");
    expect(result.current).toBe(false);

    fire(video, "waiting");

    expect(result.current).toBe(true);
  });
});

describe("useStallWatch across a wait", () => {
  /** Where a seek during a wait takes the element, in seconds. */
  const SEEK_TARGET = 600;

  it("ends a wait on a seek's timeupdate and begins a full new one on the waiting at the new position", () => {
    // Asserts: the hook's result after the moved timeupdate (false) and the second waiting (true); vi.getTimerCount() after the timeupdate (0); onStall's calls a millisecond before and at STALL_RENEW_MS after the second waiting.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);
    fire(video, "waiting");
    advance(4000);

    stubVideo(video, { currentTime: SEEK_TARGET });
    fire(video, "timeupdate");
    expect(result.current).toBe(false);
    expect(vi.getTimerCount()).toBe(0);
    fire(video, "waiting");
    expect(result.current).toBe(true);
    advance(STALL_RENEW_MS - 1);
    expect(onStall).not.toHaveBeenCalled();
    advance(1);

    expect(onStall.mock.calls).toEqual([[SEEK_TARGET]]);
  });

  it("raises the flag on a waiting at a new position after a stalled, keeping the stalled's timer and starting the wait there", () => {
    // Asserts: the hook's result after the waiting and after a timeupdate at its position (true both); onStall's calls a millisecond before and at STALL_RENEW_MS after the stalled.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);
    fire(video, "stalled");
    advance(3000);

    stubVideo(video, { currentTime: SEEK_TARGET });
    fire(video, "waiting");
    expect(result.current).toBe(true);
    fire(video, "timeupdate");
    expect(result.current).toBe(true);
    advance(STALL_RENEW_MS - 3000 - 1);
    expect(onStall).not.toHaveBeenCalled();
    advance(1);

    expect(onStall.mock.calls).toEqual([[SEEK_TARGET]]);
  });

  it("follows the events and reports a lasting wait once under StrictMode", () => {
    // Asserts: the hook's result after waiting (true), playing (false) and a second waiting (true); vi.getTimerCount() then (1); onStall's calls at STALL_RENEW_MS and long after.
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall, true);

    fire(video, "waiting");
    expect(result.current).toBe(true);
    fire(video, "playing");
    expect(result.current).toBe(false);
    fire(video, "waiting");
    expect(result.current).toBe(true);
    expect(vi.getTimerCount()).toBe(1);
    advance(STALL_RENEW_MS);
    expect(onStall.mock.calls).toEqual([[POSITION]]);
    advance(LONG_AFTER);

    expect(onStall).toHaveBeenCalledTimes(1);
  });

  it("reports a second stall for a waiting after the timer ran out, once per armed timer", () => {
    // Asserts: onStall's calls a millisecond before and at STALL_RENEW_MS after the later waiting; the hook's result then (true).
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);
    fire(video, "waiting");
    advance(STALL_RENEW_MS);
    expect(onStall).toHaveBeenCalledTimes(1);
    advance(3000);

    fire(video, "waiting");
    advance(STALL_RENEW_MS - 1);
    expect(onStall).toHaveBeenCalledTimes(1);
    advance(1);

    expect(onStall.mock.calls).toEqual([[POSITION], [POSITION]]);
    expect(result.current).toBe(true);
  });

  it("disarms a stalled's timer on a timeupdate that moved the position, as on a network idle", () => {
    // Asserts: the hook's result after the timeupdate (false); onStall's call count long after (none).
    const onStall: OnStall = vi.fn();
    const video = videoPlaying();
    const { result } = renderWatch(video, onStall);
    fire(video, "stalled");
    advance(4000);

    stubVideo(video, { currentTime: POSITION + 0.25 });
    fire(video, "timeupdate");
    expect(result.current).toBe(false);
    advance(LONG_AFTER);

    expect(onStall).not.toHaveBeenCalled();
  });
});
