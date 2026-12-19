/**
 * Tests for the full-screen test helpers: `stubDevice`, which makes the
 * browser report a touch device or a desktop, `stubElementFullscreen`,
 * which stands in the document's element full screen (#57), and
 * `stubVideoFullscreen`, which stands in Safari's video full screen (#85).
 *
 * Scenarios and the attributes each one checks:
 * 1. A touch device has a coarse primary pointer and an Android tablet's
 *    platform and touch points: `matchMedia("(pointer: coarse)").matches`
 *    (true) and the query it echoes, `navigator.platform` (`Linux aarch64`)
 *    and `navigator.maxTouchPoints` (5).
 * 2. A desktop has a fine primary pointer and a Mac's platform and no touch
 *    points: `matches` (false), `navigator.platform` (`MacIntel`) and
 *    `navigator.maxTouchPoints` (0).
 * 3. Element full screen is offered and starts out of it: the element's
 *    `requestFullscreen` (the returned mock), the promise it returns
 *    (resolving), the element it was called on, `document.fullscreenElement`
 *    (null) and `document.exitFullscreen` (the returned mock).
 * 4. Setting the full-screen element fires one `fullscreenchange`: the
 *    number of events on the document and `document.fullscreenElement` seen
 *    from inside the listener, for the document element and then for none.
 * 5. Setting the full-screen element quietly fires no `fullscreenchange`:
 *    the number of events on the document (zero) and
 *    `document.fullscreenElement` (the new value), for the document element
 *    and then for none.
 * 6. Element full screen without `requestFullscreen` is the iPhone's
 *    document: the element's `requestFullscreen` (undefined, though another
 *    stand-in offered one), `document.fullscreenElement` (null),
 *    `document.exitFullscreen` (the returned mock) and the returned
 *    `request` (still a mock, though never installed).
 * 7. Video full screen is offered on every video: a video's
 *    `webkitEnterFullscreen` (undefined before, the returned mock after),
 *    what calling it returns (undefined) and the video it was called on.
 * 8. Every stand-in is gone once its test has finished: in the test after
 *    one that installed them all, `window.matchMedia`, the element's
 *    `requestFullscreen`, `document.exitFullscreen` and a video's
 *    `webkitEnterFullscreen` (undefined), `navigator.platform` (jsdom's own),
 *    and no own `platform`, `maxTouchPoints`, `fullscreenElement` or
 *    `webkitEnterFullscreen` left on `navigator`, `document` and
 *    `HTMLVideoElement.prototype`.
 *
 * Out of scope: the tests that use these helpers, and how the app reads the
 * device (`../touchDevice.test.ts`).
 */
import { describe, expect, it, vi } from "vitest";

import type { WebkitVideo } from "../player/useFullscreen";
import {
  stubDevice,
  stubElementFullscreen,
  stubVideoFullscreen,
} from "./fullscreen";

/** `navigator.platform` as jsdom reports it, read before any stand-in. */
const JSDOM_PLATFORM = navigator.platform;

/**
 * Whether the lifetime block's first test ran and installed every stand-in;
 * no `afterEach` restores anything here, since the helpers do that themselves.
 */
let installedAll = false;

describe("stubDevice", () => {
  it("reports a touch device as an Android tablet with a coarse pointer", () => {
    // Asserts: matchMedia's matches and media; navigator.platform; navigator.maxTouchPoints.
    stubDevice("touch");

    expect(window.matchMedia("(pointer: coarse)")).toEqual({
      matches: true,
      media: "(pointer: coarse)",
    });
    expect(navigator.platform).toBe("Linux aarch64");
    expect(navigator.maxTouchPoints).toBe(5);
  });

  it("reports a desktop as a Mac with a fine pointer and no touch points", () => {
    // Asserts: matchMedia's matches; navigator.platform; navigator.maxTouchPoints.
    stubDevice("desktop");

    expect(window.matchMedia("(pointer: coarse)").matches).toBe(false);
    expect(navigator.platform).toBe("MacIntel");
    expect(navigator.maxTouchPoints).toBe(0);
  });
});

describe("stubElementFullscreen", () => {
  it("offers element full screen, out of it to start", async () => {
    // Asserts: requestFullscreen is the mock, resolves and records its element; fullscreenElement; exitFullscreen is the mock.
    const { request, exit } = stubElementFullscreen();
    const element = document.createElement("div");

    expect(element.requestFullscreen).toBe(request);
    await expect(element.requestFullscreen()).resolves.toBeUndefined();
    expect(request.mock.contexts).toEqual([element]);
    expect(document.fullscreenElement).toBeNull();
    expect(document.exitFullscreen).toBe(exit);
  });

  it("fires one fullscreenchange each time the element is set", () => {
    // Asserts: the fullscreenElement each fullscreenchange saw, in order.
    const { setFullscreenElement } = stubElementFullscreen();
    const seen: (Element | null)[] = [];
    /** Records the full-screen element as the event arrives. */
    const listener = (): void => {
      seen.push(document.fullscreenElement);
    };
    document.addEventListener("fullscreenchange", listener);

    setFullscreenElement(document.documentElement);
    setFullscreenElement(null);
    document.removeEventListener("fullscreenchange", listener);

    expect(seen).toEqual([document.documentElement, null]);
  });

  it("fires no fullscreenchange when the element is set quietly", () => {
    // Asserts: the number of fullscreenchange events (zero); fullscreenElement after each quiet set.
    const { setFullscreenElementQuietly } = stubElementFullscreen();
    let events = 0;
    /** Counts each fullscreenchange that reaches the document. */
    const listener = (): void => {
      events += 1;
    };
    document.addEventListener("fullscreenchange", listener);

    setFullscreenElementQuietly(document.documentElement);
    const afterEntering = document.fullscreenElement;
    setFullscreenElementQuietly(null);
    const afterLeaving = document.fullscreenElement;
    document.removeEventListener("fullscreenchange", listener);

    expect(events).toBe(0);
    expect(afterEntering).toBe(document.documentElement);
    expect(afterLeaving).toBeNull();
  });

  it("leaves elements without requestFullscreen when asked, like an iPhone", () => {
    // Asserts: requestFullscreen undefined despite an earlier stand-in; fullscreenElement null; exitFullscreen is the mock; request is still a mock.
    // Another stand-in offers requestFullscreen first, so its absence is this option's doing.
    stubElementFullscreen();
    const { request, exit } = stubElementFullscreen({ request: false });

    expect(typeof document.documentElement.requestFullscreen).toBe("undefined");
    expect(document.fullscreenElement).toBeNull();
    expect(document.exitFullscreen).toBe(exit);
    expect(vi.isMockFunction(request)).toBe(true);
  });
});

describe("stubVideoFullscreen", () => {
  it("offers Safari's video full screen on every video", () => {
    // Asserts: webkitEnterFullscreen undefined before, the mock after; it returns undefined; mock.contexts holds the video.
    const before = document.createElement("video") as WebkitVideo;
    expect(typeof before.webkitEnterFullscreen).toBe("undefined");

    const enter = stubVideoFullscreen();
    const video = document.createElement("video") as WebkitVideo;

    expect(video.webkitEnterFullscreen).toBe(enter);
    expect(video.webkitEnterFullscreen?.()).toBeUndefined();
    expect(enter.mock.contexts).toEqual([video]);
  });
});

describe("the stand-ins' lifetime", () => {
  it("installs every stand-in", () => {
    // Asserts: matchMedia, requestFullscreen and a video's webkitEnterFullscreen are present while the test runs.
    stubDevice("touch");
    stubElementFullscreen();
    stubVideoFullscreen();

    expect(typeof window.matchMedia).toBe("function");
    expect(typeof document.documentElement.requestFullscreen).toBe("function");
    expect(
      typeof (document.createElement("video") as WebkitVideo)
        .webkitEnterFullscreen,
    ).toBe("function");
    installedAll = true;
  });

  it("removes every stand-in once its test has finished", () => {
    // Asserts: matchMedia, requestFullscreen, exitFullscreen, webkitEnterFullscreen, navigator.platform, and no own platform, maxTouchPoints, fullscreenElement or webkitEnterFullscreen.
    // The previous test installed them all; without it this one would prove nothing.
    expect(installedAll).toBe(true);

    expect(typeof window.matchMedia).toBe("undefined");
    expect(typeof document.documentElement.requestFullscreen).toBe("undefined");
    expect(typeof document.exitFullscreen).toBe("undefined");
    expect(
      typeof (document.createElement("video") as WebkitVideo)
        .webkitEnterFullscreen,
    ).toBe("undefined");
    expect(navigator.platform).toBe(JSDOM_PLATFORM);
    expect(Object.getOwnPropertyDescriptor(navigator, "platform")).toBe(
      undefined,
    );
    expect(Object.getOwnPropertyDescriptor(navigator, "maxTouchPoints")).toBe(
      undefined,
    );
    expect(Object.getOwnPropertyDescriptor(document, "fullscreenElement")).toBe(
      undefined,
    );
    expect(
      Object.getOwnPropertyDescriptor(
        HTMLVideoElement.prototype,
        "webkitEnterFullscreen",
      ),
    ).toBe(undefined);
  });
});
