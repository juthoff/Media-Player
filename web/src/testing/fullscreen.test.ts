/**
 * Tests for the full-screen test helpers: `stubDevice`, which makes the
 * browser report a touch device or a desktop, and `stubElementFullscreen`,
 * which stands in the document's element full screen (#57).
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
 * 5. Every stand-in is gone once its test has finished: in the test after
 *    one that installed them all, `window.matchMedia`, the element's
 *    `requestFullscreen` and `document.exitFullscreen` (undefined),
 *    `navigator.platform` (jsdom's own), and no own `platform`,
 *    `maxTouchPoints` or `fullscreenElement` left on `navigator` and
 *    `document`.
 *
 * Out of scope: the tests that use these helpers, and how the app reads the
 * device (`../touchDevice.test.ts`).
 */
import { describe, expect, it } from "vitest";

import { stubDevice, stubElementFullscreen } from "./fullscreen";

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
});

describe("the stand-ins' lifetime", () => {
  it("installs every stand-in", () => {
    // Asserts: matchMedia and requestFullscreen are present while the test runs.
    stubDevice("touch");
    stubElementFullscreen();

    expect(typeof window.matchMedia).toBe("function");
    expect(typeof document.documentElement.requestFullscreen).toBe("function");
    installedAll = true;
  });

  it("removes every stand-in once its test has finished", () => {
    // Asserts: matchMedia, requestFullscreen, exitFullscreen, navigator.platform, and no own platform, maxTouchPoints or fullscreenElement.
    // The previous test installed them all; without it this one would prove nothing.
    expect(installedAll).toBe(true);

    expect(typeof window.matchMedia).toBe("undefined");
    expect(typeof document.documentElement.requestFullscreen).toBe("undefined");
    expect(typeof document.exitFullscreen).toBe("undefined");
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
  });
});
