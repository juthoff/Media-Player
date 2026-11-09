/**
 * Tests for `Player`, the component that hands a signed stream URL to a
 * `<video>` element and shows the title beside it.
 *
 * Scenarios and the attributes each one checks:
 * 1. The video gets the stream URL and the playback attributes: the number of
 *    `<video>` elements, its `src` attribute, and the `controls`,
 *    `playsinline` and `preload` attributes.
 * 2. The title is rendered as literal text: the container's `textContent`
 *    holds the markup verbatim and no `<b>` element exists.
 * 3. The stream URL is written nowhere else: `localStorage.length`,
 *    `sessionStorage.length`, and the arguments of every call to
 *    `console.log`, `info`, `warn`, `error` and `debug`.
 * 4. A media error reports where playback stopped: the number of calls to
 *    `onError` and its argument, the video's `currentTime`.
 * 5. Loaded metadata on a renewed URL seeks and resumes: the video's
 *    `currentTime`, the number of calls to `play` and the `currentTime` it saw,
 *    and the number of calls to `onLoaded`, made after `play`.
 * 6. Loaded metadata on a fresh URL neither seeks nor plays: `currentTime`, the
 *    number of calls to `play`, and the number of calls to `onLoaded`.
 * 7. A refused `play()` is swallowed quietly: the number of calls to `play`,
 *    `onLoaded`, and every `console` method (Vitest fails the run on an
 *    unhandled rejection, so a leaked rejection fails this test too).
 * 8. A media error reports the element's error code and that it was playing:
 *    the number of calls to `onError` and its arguments, for an element whose
 *    `error.code` is 2 and which is not paused.
 */
import { act, cleanup, fireEvent, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Player } from "./Player";

/**
 * A relative `/stream/{token}` URL standing in for what `createStreamUrl`
 * returns. Distinctive enough that a substring match on it in storage or
 * console output can only be a leak.
 */
const STREAM_URL = "/stream/abc.def";

/** The console methods a stray log of the stream URL could go through. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the only `<video>` in `container`, failing the test if there is
 * not exactly one.
 *
 * @param container - The element `render` mounted the component into.
 * @returns The single video element.
 */
function onlyVideo(container: HTMLElement): HTMLVideoElement {
  const videos = container.querySelectorAll("video");
  expect(videos.length).toBe(1);
  const video = videos[0];
  if (video === undefined) {
    throw new Error("expected a <video> element");
  }
  return video;
}

/**
 * Whether one console argument carries the stream URL anywhere inside it.
 *
 * `String(arg)` alone turns an object into `[object Object]` and would miss a
 * URL nested in a logged object, so objects are serialised first. A value
 * JSON cannot serialise (a cycle, a BigInt) falls back to `String`.
 */
function mentionsStreamUrl(arg: unknown): boolean {
  if (typeof arg === "object" && arg !== null) {
    try {
      return JSON.stringify(arg).includes(STREAM_URL);
    } catch {
      return String(arg).includes(STREAM_URL);
    }
  }
  return String(arg).includes(STREAM_URL);
}

/**
 * Gives `video` a plain, writable `currentTime` starting at `seconds`. jsdom
 * does not play media, so its own `currentTime` cannot be relied on to hold a
 * position; an own property lets the test set where playback "is" and read
 * back where the component seeked to.
 *
 * @param video - The element under test.
 * @param seconds - The position to start from.
 */
function stubCurrentTime(video: HTMLVideoElement, seconds: number): void {
  Object.defineProperty(video, "currentTime", {
    value: seconds,
    writable: true,
    configurable: true,
  });
}

describe("Player", () => {
  it("gives exactly one video the stream URL with controls, inline playback and metadata preload", () => {
    // Asserts: video count, src, controls, playsinline, preload attributes.
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );

    const video = onlyVideo(container);
    expect(video.getAttribute("src")).toBe(STREAM_URL);
    expect(video.hasAttribute("controls")).toBe(true);
    expect(video.hasAttribute("playsinline")).toBe(true);
    expect(video.getAttribute("preload")).toBe("metadata");
  });

  it("renders an untrusted title as literal text rather than markup", () => {
    // Asserts: container textContent contains the raw markup; no <b> element.
    const title = "<b>x</b>";
    const { container } = render(
      <Player title={title} streamUrl={STREAM_URL} />,
    );

    expect(container.textContent).toContain(title);
    expect(container.querySelector("b")).toBeNull();
  });

  it("does not persist or log the stream URL while rendering", () => {
    // Asserts: storage lengths are zero; no console call mentions the URL.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );

    render(<Player title="Film" streamUrl={STREAM_URL} />);

    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    const leakingCalls = spies
      .flatMap((spy) => spy.mock.calls)
      .filter((args) => args.some((arg) => mentionsStreamUrl(arg)));
    expect(leakingCalls).toEqual([]);
  });

  it("reports a media error with the position playback stopped at", () => {
    // Asserts: onError call count and its argument (video.currentTime).
    const onError = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onError={onError} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 33.5);

    fireEvent.error(video);

    expect(onError).toHaveBeenCalledTimes(1);
    // jsdom exposes no MediaError and starts paused, hence no code and not playing.
    expect(onError).toHaveBeenCalledWith(33.5, {
      code: undefined,
      playing: false,
    });
  });

  it("seeks to startAt and resumes playback once metadata loads, then reports it loaded", () => {
    // Asserts: video.currentTime; play call count and the currentTime it saw; onLoaded count and order.
    const seenAtPlay: number[] = [];
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(function (this: HTMLMediaElement) {
        seenAtPlay.push(this.currentTime);
        return Promise.resolve();
      });
    const onLoaded = vi.fn();
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        startAt={40}
        resume
        onLoaded={onLoaded}
      />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(40);
    expect(play).toHaveBeenCalledTimes(1);
    expect(seenAtPlay).toEqual([40]);
    expect(onLoaded).toHaveBeenCalledTimes(1);
    const playOrder =
      play.mock.invocationCallOrder[0] ?? Number.POSITIVE_INFINITY;
    const loadedOrder =
      onLoaded.mock.invocationCallOrder[0] ?? Number.NEGATIVE_INFINITY;
    expect(playOrder).toBeLessThan(loadedOrder);
  });

  it("neither seeks nor plays on a fresh URL but still reports it loaded", () => {
    // Asserts: video.currentTime unchanged; play call count zero; onLoaded call count.
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() => Promise.resolve());
    const onLoaded = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onLoaded={onLoaded} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(0);
    expect(play).not.toHaveBeenCalled();
    expect(onLoaded).toHaveBeenCalledTimes(1);
  });

  it("swallows a refused play() without an unhandled rejection or a console message", async () => {
    // Asserts: play call count; onLoaded call count; no console calls of any method.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() =>
        Promise.reject(new DOMException("autoplay refused", "NotAllowedError")),
      );
    const onLoaded = vi.fn();
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        startAt={10}
        resume
        onLoaded={onLoaded}
      />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    await act(async () => {
      fireEvent.loadedMetadata(video);
      // Let the rejected promise's handlers run before asserting.
      await new Promise((resolve) => setTimeout(resolve, 0));
    });

    expect(play).toHaveBeenCalledTimes(1);
    expect(onLoaded).toHaveBeenCalledTimes(1);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("reports the element's error code and that it was playing", () => {
    // Asserts: onError call count and its arguments (currentTime, code, playing).
    const onError = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onError={onError} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 21);
    // jsdom has no MediaError and never plays, so both are stubbed as own properties.
    Object.defineProperty(video, "error", {
      value: { code: 2 },
      configurable: true,
    });
    Object.defineProperty(video, "paused", {
      value: false,
      configurable: true,
    });

    fireEvent.error(video);

    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith(21, { code: 2, playing: true });
  });
});
