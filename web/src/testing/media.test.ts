/**
 * Tests for `stubMediaLoad`, the stand-in for the `load()` jsdom does not
 * implement on media elements (#121).
 *
 * Scenarios and the attributes each one checks:
 * 1. Each call is recorded with its element and that element's `src`
 *    attribute at the moment of the call: `calls` after `load()` on a video
 *    with a stream URL, then on an audio element without one (both, in
 *    order), what `load()` returns (undefined), and the spy's call count
 *    (two) and `mock.contexts` (the two elements).
 * 2. A call resets the element's position to 0, as a browser's load does:
 *    `currentTime` before (12.5) and after (0).
 * 3. A position the test made read-only is left alone, without a throw:
 *    `currentTime` after `load()` on an element whose own `currentTime` is a
 *    getter with no setter (still 754), and the call recorded.
 * 4. The stand-in installed in a `beforeEach` is in place in the test:
 *    `HTMLMediaElement.prototype.load` (a mock, not jsdom's own).
 * 5. The stand-in is gone once its test has finished, and putting it back
 *    twice, by a suite's `vi.restoreAllMocks()` and then by the helper, is
 *    harmless: `HTMLMediaElement.prototype.load` in the test after
 *    scenario 4's (jsdom's own), once stubbed (a mock), after
 *    `vi.restoreAllMocks()` (jsdom's own), and in the test after that one
 *    (jsdom's own, not a mock).
 *
 * Out of scope: what `SharedVideoProvider` does with `load()`
 * (`../player/sharedVideo.test.tsx`), and jsdom's notice itself, which goes
 * to Vitest's own console rather than the `console` a test can spy on; a
 * run of `npm -w web run test` that prints none is the check.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";

import { stubMediaLoad } from "./media";

/** jsdom's own `load`, read before any stand-in. */
const JSDOM_LOAD = HTMLMediaElement.prototype.load;

/**
 * Whether the lifetime block's first test ran and stubbed `load()`; no
 * `afterEach` restores anything here, since the helper does that itself.
 */
let stubbedAndRestored = false;

describe("stubMediaLoad", () => {
  it("records each call's element and its src attribute at the call, in order", () => {
    // Asserts: calls; load()'s return value; the spy's call count and mock.contexts.
    const loads = stubMediaLoad();
    const video = document.createElement("video");
    video.setAttribute("src", "/stream/fixture.token");
    const audio = document.createElement("audio");

    const returned = video.load();
    video.removeAttribute("src");
    audio.load();

    expect(returned).toBeUndefined();
    expect(loads.calls).toEqual([
      { element: video, src: "/stream/fixture.token" },
      { element: audio, src: null },
    ]);
    expect(loads.load).toHaveBeenCalledTimes(2);
    expect(loads.load.mock.contexts).toEqual([video, audio]);
  });

  it("resets the element's position to 0, as a browser's load does", () => {
    // Asserts: currentTime before and after load().
    stubMediaLoad();
    const video = document.createElement("video");
    video.currentTime = 12.5;
    expect(video.currentTime, "the position before").toBe(12.5);

    video.load();

    expect(video.currentTime, "the position after").toBe(0);
  });

  it("leaves a read-only position alone instead of throwing", () => {
    // Asserts: currentTime after load() on a getter-only position; the call recorded.
    const loads = stubMediaLoad();
    const video = document.createElement("video");
    Object.defineProperty(video, "currentTime", {
      configurable: true,
      get: () => 754,
    });

    video.load();

    expect(video.currentTime).toBe(754);
    expect(loads.calls).toEqual([{ element: video, src: null }]);
  });
});

describe("stubMediaLoad from a beforeEach", () => {
  beforeEach(() => {
    stubMediaLoad();
  });

  it("is in place in the test", () => {
    // Asserts: HTMLMediaElement.prototype.load is a mock, not jsdom's own.
    expect(vi.isMockFunction(HTMLMediaElement.prototype.load)).toBe(true);
    expect(HTMLMediaElement.prototype.load).not.toBe(JSDOM_LOAD);
  });
});

describe("the stand-in's lifetime", () => {
  it("stubs load(), and a suite's restoreAllMocks puts it back before the helper does", () => {
    // Asserts: load is jsdom's own on entry; a mock once stubbed; jsdom's own after vi.restoreAllMocks().
    // The previous block's beforeEach stubbed it, and only the helper put it back.
    expect(HTMLMediaElement.prototype.load, "on entry").toBe(JSDOM_LOAD);
    stubMediaLoad();
    expect(vi.isMockFunction(HTMLMediaElement.prototype.load)).toBe(true);

    vi.restoreAllMocks();

    expect(HTMLMediaElement.prototype.load).toBe(JSDOM_LOAD);
    stubbedAndRestored = true;
  });

  it("is gone once its test has finished", () => {
    // Asserts: HTMLMediaElement.prototype.load is jsdom's own and not a mock.
    // The previous test stubbed and restored it; without it this one would prove nothing.
    expect(stubbedAndRestored).toBe(true);

    expect(HTMLMediaElement.prototype.load).toBe(JSDOM_LOAD);
    expect(vi.isMockFunction(HTMLMediaElement.prototype.load)).toBe(false);
  });
});
