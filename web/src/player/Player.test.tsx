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
 */
import { cleanup, render } from "@testing-library/react";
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

describe("Player", () => {
  it("gives exactly one video the stream URL with controls, inline playback and metadata preload", () => {
    // Asserts: video count, src, controls, playsinline, preload attributes.
    const { container } = render(<Player title="Film" streamUrl={STREAM_URL} />);

    const video = onlyVideo(container);
    expect(video.getAttribute("src")).toBe(STREAM_URL);
    expect(video.hasAttribute("controls")).toBe(true);
    expect(video.hasAttribute("playsinline")).toBe(true);
    expect(video.getAttribute("preload")).toBe("metadata");
  });

  it("renders an untrusted title as literal text rather than markup", () => {
    // Asserts: container textContent contains the raw markup; no <b> element.
    const title = "<b>x</b>";
    const { container } = render(<Player title={title} streamUrl={STREAM_URL} />);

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
});
