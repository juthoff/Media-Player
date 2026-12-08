/**
 * Tests for `useProgressSampler`, the hook that decides when the player
 * samples its position for the progress recorder (#1309).
 *
 * jsdom plays nothing, so the `<video>` is a detached element given own
 * `currentTime` and `duration` properties, held in a ref object the test
 * builds itself. Timers are Vitest's fake ones; an advance is wrapped in
 * `act` like every rerender. The metadata is marked loaded by
 * `renderSampler` unless a scenario says otherwise.
 *
 * Scenarios and the attributes each one checks:
 * 1. The interval is ten seconds: `PROGRESS_INTERVAL_MS`.
 * 2. While playing, one `interval` sample per interval, read from the
 *    element at that moment: `onSample`'s samples at 9999 ms, 10 000 ms and
 *    20 000 ms, the position moved in between.
 * 3. No interval while not playing: `onSample`'s call count and
 *    `vi.getTimerCount()` after 30 s.
 * 4. `playing` turning false stops the interval, and turning true again
 *    starts a full one: `vi.getTimerCount()` once stopped, `onSample`'s
 *    samples 30 s later, and at 9999 ms and 10 000 ms after the restart.
 * 5. Nothing is reported before `markLoaded`: `onSample`'s call count after
 *    an interval, a hidden tab, a `pagehide`, a direct `emitSample` and an
 *    unmount.
 * 6. `emitSample` reports the reason it is given and the element it is
 *    given: `onSample`'s samples for `pause`, `seeked` and `ended` on an
 *    element other than the ref's.
 * 7. `emitSample` reports nothing for a null element: `onSample`'s call
 *    count.
 * 8. A length the element does not know is reported as 0: the sample's
 *    `durationSeconds` for a `duration` of NaN, Infinity and -1.
 * 9. Without `onSample` nothing throws and no timer is left: no throw across
 *    an interval, a hidden tab, a `pagehide`, a direct `emitSample` and an
 *    unmount; `vi.getTimerCount()` after it.
 * 10. A new `onSample` receives the next sample without restarting the
 *     interval: each mock's samples at 10 000 ms, the new one given 6 s in.
 * 11. `onSample` taken away reports nothing, and given back reports again:
 *     the mock's call count after an interval without it and its samples
 *     after the next.
 * 12. A rerender with the same arguments restarts nothing and takes no
 *     `unmount` sample: `onSample`'s samples at 10 000 ms after a rerender
 *     6 s in.
 * 13. A tab going hidden is sampled as `hidden`, one coming back is not:
 *     `onSample`'s samples after a `visibilitychange` to `visible` and one to
 *     `hidden`.
 * 14. A `pagehide` is sampled as `hidden`: `onSample`'s samples.
 * 15. Unmounting takes one `unmount` sample from the element the mount
 *     found, though the ref is detached by then, and leaves no timer and no
 *     listener: `onSample`'s samples after the unmount and after 30 s, a
 *     hidden tab and a `pagehide` more; `vi.getTimerCount()`.
 * 16. The interval reads the ref at each tick, the hidden and unmount
 *     samples the element found at mount: `onSample`'s samples after the ref
 *     is pointed at another element, for an interval, a `pagehide` and the
 *     unmount.
 * 17. A ref that is empty at mount and at a tick samples nothing:
 *     `onSample`'s call count after an interval, a `pagehide` and an unmount.
 * 18. `emitSample` keeps its identity across renders: the function after a
 *     rerender with another `playing` and another `onSample`.
 *
 * Out of scope: the assembled behaviour (`Player.test.tsx`) — which media
 * event takes which sample, the hand-over to the next episode, and the
 * metadata load that calls `markLoaded`; and what becomes of a sample
 * (`useProgressRecorder.test.ts`).
 */
import type { MutableRefObject } from "react";

import { act, cleanup, fireEvent, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  type PlaybackSample,
  PROGRESS_INTERVAL_MS,
} from "./useProgressRecorder";
import { useProgressSampler } from "./useProgressSampler";

/** The `onSample` mock's type. */
type OnSample = ReturnType<typeof vi.fn<(sample: PlaybackSample) => void>>;

/** The hook's changing arguments, as props so a rerender can change them. */
interface Props {
  /** Whether the video is playing. */
  playing: boolean;
  /** The sample callback, or undefined for none. */
  onSample: ((sample: PlaybackSample) => void) | undefined;
}

/** The length {@link videoAt} gives an element unless told otherwise, in seconds. */
const DURATION = 5400;

/**
 * Sets where a detached element is, through own properties: jsdom keeps
 * `duration` NaN and plays nothing.
 *
 * @param video - The element.
 * @param currentTime - Its position, in seconds.
 * @param duration - Its length, in seconds.
 */
function place(
  video: HTMLVideoElement,
  currentTime: number,
  duration: number = DURATION,
): void {
  Object.defineProperty(video, "currentTime", {
    value: currentTime,
    writable: true,
    configurable: true,
  });
  Object.defineProperty(video, "duration", {
    value: duration,
    writable: true,
    configurable: true,
  });
}

/**
 * A detached `<video>` at a position.
 *
 * @param currentTime - Its position, in seconds.
 * @param duration - Its length, in seconds.
 * @returns The element.
 */
function videoAt(
  currentTime: number,
  duration: number = DURATION,
): HTMLVideoElement {
  const video = document.createElement("video");
  place(video, currentTime, duration);
  return video;
}

/**
 * Builds the sample the hook should report at `positionSeconds` of
 * {@link DURATION}.
 *
 * @param reason - Why it sampled.
 * @param positionSeconds - The element's position then.
 * @returns The sample.
 */
function sampleAt(
  reason: PlaybackSample["reason"],
  positionSeconds: number,
): PlaybackSample {
  return { reason, positionSeconds, durationSeconds: DURATION };
}

/**
 * Every sample `onSample` received, in order.
 *
 * @param onSample - The mock.
 * @returns The samples.
 */
function samples(onSample: OnSample): PlaybackSample[] {
  return onSample.mock.calls.map(([sample]) => sample);
}

/**
 * Renders `useProgressSampler` on a ref the test owns.
 *
 * @param props - The first `playing` and `onSample`.
 * @param element - What the ref holds at mount; a video at 0 by default.
 * @param loaded - Whether to call `markLoaded` right away; true by default.
 * @returns The `renderHook` result and the ref.
 */
function renderSampler(
  props: Props,
  element: HTMLVideoElement | null = videoAt(0),
  loaded = true,
) {
  const video: MutableRefObject<HTMLVideoElement | null> = {
    current: element,
  };
  const rendered = renderHook(
    ({ playing, onSample }: Props) =>
      useProgressSampler(video, playing, onSample),
    { initialProps: props },
  );
  if (loaded) {
    rendered.result.current.markLoaded();
  }
  return { ...rendered, video };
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

/**
 * Sets `document.visibilityState` and fires `visibilitychange` on the
 * document, as a browser does when the tab is hidden or shown again.
 *
 * @param state - The new visibility.
 */
function changeVisibility(state: DocumentVisibilityState): void {
  Object.defineProperty(document, "visibilityState", {
    value: state,
    configurable: true,
  });
  fireEvent(document, new Event("visibilitychange"));
}

beforeEach(() => {
  vi.useFakeTimers({
    toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
  });
});

afterEach(() => {
  cleanup();
  // Drops the own property changeVisibility defined, uncovering jsdom's own.
  Reflect.deleteProperty(document, "visibilityState");
  vi.useRealTimers();
});

describe("useProgressSampler", () => {
  it("samples every ten seconds", () => {
    // Asserts: PROGRESS_INTERVAL_MS.
    expect(PROGRESS_INTERVAL_MS).toBe(10_000);
  });

  it("takes one interval sample per interval while playing, read at that moment", () => {
    // Asserts: onSample's samples at 9999 ms, 10 000 ms and 20 000 ms.
    const onSample: OnSample = vi.fn();
    const element = videoAt(125.5);
    renderSampler({ playing: true, onSample }, element);

    advance(PROGRESS_INTERVAL_MS - 1);
    expect(samples(onSample)).toEqual([]);
    advance(1);
    expect(samples(onSample)).toEqual([sampleAt("interval", 125.5)]);

    place(element, 135.5);
    advance(PROGRESS_INTERVAL_MS);
    expect(samples(onSample)).toEqual([
      sampleAt("interval", 125.5),
      sampleAt("interval", 135.5),
    ]);
  });

  it("runs no interval while not playing", () => {
    // Asserts: onSample's call count and vi.getTimerCount() after 30 s.
    const onSample: OnSample = vi.fn();
    renderSampler({ playing: false, onSample }, videoAt(60));

    advance(PROGRESS_INTERVAL_MS * 3);

    expect(onSample).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("stops the interval when playing ends and starts a full one when it resumes", () => {
    // Asserts: vi.getTimerCount() once stopped; onSample's samples 30 s later,
    // and at 9999 ms and 10 000 ms after the restart.
    const onSample: OnSample = vi.fn();
    const { rerender } = renderSampler(
      { playing: true, onSample },
      videoAt(200),
    );
    advance(6000);

    rerender({ playing: false, onSample });
    expect(vi.getTimerCount()).toBe(0);
    advance(PROGRESS_INTERVAL_MS * 3);
    expect(samples(onSample)).toEqual([]);

    rerender({ playing: true, onSample });
    advance(PROGRESS_INTERVAL_MS - 1);
    expect(samples(onSample)).toEqual([]);
    advance(1);
    expect(samples(onSample)).toEqual([sampleAt("interval", 200)]);
  });

  it("reports nothing before the metadata is marked loaded", () => {
    // Asserts: onSample's call count after an interval, a hidden tab, a
    // pagehide, a direct emitSample and an unmount.
    const onSample: OnSample = vi.fn();
    const element = videoAt(300);
    const { result, unmount } = renderSampler(
      { playing: true, onSample },
      element,
      false,
    );

    advance(PROGRESS_INTERVAL_MS);
    changeVisibility("hidden");
    fireEvent(window, new Event("pagehide"));
    result.current.emitSample("pause", element);
    unmount();

    expect(onSample).not.toHaveBeenCalled();
  });

  it("reports the reason and the element emitSample is given", () => {
    // Asserts: onSample's samples for pause, seeked and ended on an element
    // other than the ref's.
    const onSample: OnSample = vi.fn();
    const { result } = renderSampler({ playing: false, onSample }, videoAt(1));
    const other = videoAt(42);

    result.current.emitSample("pause", other);
    place(other, 900);
    result.current.emitSample("seeked", other);
    place(other, DURATION);
    result.current.emitSample("ended", other);

    expect(samples(onSample)).toEqual([
      sampleAt("pause", 42),
      sampleAt("seeked", 900),
      sampleAt("ended", DURATION),
    ]);
  });

  it("reports nothing for a null element", () => {
    // Asserts: onSample's call count.
    const onSample: OnSample = vi.fn();
    const { result } = renderSampler({ playing: false, onSample });

    result.current.emitSample("pause", null);

    expect(onSample).not.toHaveBeenCalled();
  });

  it.each([
    { label: "NaN", duration: Number.NaN },
    { label: "Infinity", duration: Number.POSITIVE_INFINITY },
    { label: "a negative number", duration: -1 },
  ])("reports a length of $label as 0", ({ duration }) => {
    // Asserts: the sample's durationSeconds, beside its reason and position.
    const onSample: OnSample = vi.fn();
    const { result } = renderSampler({ playing: false, onSample });

    result.current.emitSample("pause", videoAt(12, duration));

    expect(samples(onSample)).toEqual([
      { reason: "pause", positionSeconds: 12, durationSeconds: 0 },
    ]);
  });

  it("neither throws nor leaves a timer without onSample", () => {
    // Asserts: no throw across an interval, a hidden tab, a pagehide, a direct
    // emitSample and an unmount; vi.getTimerCount() after it.
    const element = videoAt(77);
    const { result, unmount } = renderSampler(
      { playing: true, onSample: undefined },
      element,
    );

    expect(() => {
      advance(PROGRESS_INTERVAL_MS);
      changeVisibility("hidden");
      fireEvent(window, new Event("pagehide"));
      result.current.emitSample("pause", element);
      unmount();
    }).not.toThrow();

    expect(vi.getTimerCount()).toBe(0);
  });

  it("hands the next sample to a new onSample without restarting the interval", () => {
    // Asserts: each mock's samples at 10 000 ms, the new one given 6 s in.
    const first: OnSample = vi.fn();
    const second: OnSample = vi.fn();
    const { rerender } = renderSampler(
      { playing: true, onSample: first },
      videoAt(10),
    );
    advance(6000);

    rerender({ playing: true, onSample: second });
    advance(3999);
    expect(samples(second)).toEqual([]);
    advance(1);

    expect(samples(second)).toEqual([sampleAt("interval", 10)]);
    expect(first).not.toHaveBeenCalled();
  });

  it("reports nothing while onSample is taken away, and again once it is back", () => {
    // Asserts: the mock's call count after an interval without it; its samples after the next.
    const onSample: OnSample = vi.fn();
    const { rerender } = renderSampler(
      { playing: true, onSample },
      videoAt(15),
    );

    rerender({ playing: true, onSample: undefined });
    advance(PROGRESS_INTERVAL_MS);
    expect(onSample).not.toHaveBeenCalled();

    rerender({ playing: true, onSample });
    advance(PROGRESS_INTERVAL_MS);
    expect(samples(onSample)).toEqual([sampleAt("interval", 15)]);
  });

  it("restarts nothing and takes no unmount sample on a rerender with the same arguments", () => {
    // Asserts: onSample's samples at 10 000 ms after a rerender 6 s in.
    const onSample: OnSample = vi.fn();
    const { rerender } = renderSampler(
      { playing: true, onSample },
      videoAt(20),
    );
    advance(6000);

    rerender({ playing: true, onSample });
    expect(samples(onSample)).toEqual([]);
    advance(4000);

    expect(samples(onSample)).toEqual([sampleAt("interval", 20)]);
  });

  it("samples a tab going hidden, not one coming back", () => {
    // Asserts: onSample's samples after visibilitychange to visible and to hidden.
    const onSample: OnSample = vi.fn();
    renderSampler({ playing: false, onSample }, videoAt(420));

    changeVisibility("visible");
    expect(samples(onSample)).toEqual([]);

    changeVisibility("hidden");
    expect(samples(onSample)).toEqual([sampleAt("hidden", 420)]);
  });

  it("samples a pagehide as hidden", () => {
    // Asserts: onSample's samples.
    const onSample: OnSample = vi.fn();
    renderSampler({ playing: false, onSample }, videoAt(430));

    fireEvent(window, new Event("pagehide"));

    expect(samples(onSample)).toEqual([sampleAt("hidden", 430)]);
  });

  it("takes one unmount sample from the element it mounted with, and leaves no timer or listener", () => {
    // Asserts: onSample's samples after the unmount and after 30 s, a hidden
    // tab and a pagehide more; vi.getTimerCount().
    const onSample: OnSample = vi.fn();
    const { video, unmount } = renderSampler(
      { playing: true, onSample },
      videoAt(512),
    );
    advance(1000);

    // React detaches the ref before an unmounting component's clean-ups run.
    video.current = null;
    unmount();
    expect(samples(onSample)).toEqual([sampleAt("unmount", 512)]);
    expect(vi.getTimerCount()).toBe(0);

    advance(PROGRESS_INTERVAL_MS * 3);
    changeVisibility("hidden");
    fireEvent(window, new Event("pagehide"));
    expect(samples(onSample)).toEqual([sampleAt("unmount", 512)]);
  });

  it("reads the ref at each tick, and the element found at mount when hidden and on unmount", () => {
    // Asserts: onSample's samples after the ref is pointed at another element,
    // for an interval, a pagehide and the unmount.
    const onSample: OnSample = vi.fn();
    const { video, unmount } = renderSampler(
      { playing: true, onSample },
      videoAt(100),
    );

    video.current = videoAt(700);
    advance(PROGRESS_INTERVAL_MS);
    fireEvent(window, new Event("pagehide"));
    unmount();

    expect(samples(onSample)).toEqual([
      sampleAt("interval", 700),
      sampleAt("hidden", 100),
      sampleAt("unmount", 100),
    ]);
  });

  it("samples nothing through a ref that holds no element", () => {
    // Asserts: onSample's call count after an interval, a pagehide and an unmount.
    const onSample: OnSample = vi.fn();
    const { unmount } = renderSampler({ playing: true, onSample }, null);

    advance(PROGRESS_INTERVAL_MS);
    fireEvent(window, new Event("pagehide"));
    unmount();

    expect(onSample).not.toHaveBeenCalled();
  });

  it("keeps emitSample the same function across renders", () => {
    // Asserts: the identity of emitSample after a rerender with another playing and onSample.
    const { result, rerender } = renderSampler({
      playing: false,
      onSample: vi.fn(),
    });
    const { emitSample } = result.current;

    rerender({ playing: true, onSample: vi.fn() });

    expect(result.current.emitSample).toBe(emitSample);
  });
});
