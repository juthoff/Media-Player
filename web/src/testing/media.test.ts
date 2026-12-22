/**
 * Tests for `stubMediaLoad` and `stubMediaPause`, the stand-ins for the
 * `load()` (#121) and `pause()` (#120) jsdom does not implement on media
 * elements.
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
 * `stubMediaPause`:
 * 6. Each call is counted with its element: what `pause()` returns
 *    (undefined), the spy's call count (two) and `mock.contexts` (a video,
 *    then an audio element).
 * 7. A call changes nothing on the element and fires no event: on a video
 *    whose own `paused` reads false at 12.5 s, `paused` (still false),
 *    `currentTime` (still 12.5) and the calls to a `pause` listener (none).
 * 8. A test's own spy taken after the stand-in wins, and restoring it puts
 *    jsdom's own back: the elements the test's implementation saw (the
 *    video), the stand-in's `mock.contexts` (the same, as `vi.spyOn` hands
 *    back the one spy), and `HTMLMediaElement.prototype.pause` after
 *    `vi.restoreAllMocks()` (jsdom's own).
 * 9. The stand-in installed in a `beforeEach` is in place in the test:
 *    `HTMLMediaElement.prototype.pause` (a mock, not jsdom's own).
 * 10. The stand-in is gone once its test has finished: in the test after
 *     scenario 9's, `HTMLMediaElement.prototype.pause` (jsdom's own, not a
 *     mock).
 *
 * Out of scope: what `SharedVideoProvider` does with `load()` and a player
 * with `pause()` (`../player/sharedVideo.test.tsx`), and jsdom's notice itself, which goes
 * to Vitest's own console rather than the `console` a test can spy on; a
 * run of `npm -w web run test` that prints none is the check.
 */
import { beforeEach, describe, expect, it, vi } from "vitest";

import { stubMediaLoad, stubMediaPause } from "./media";

/** jsdom's own `load`, read before any stand-in. */
const JSDOM_LOAD = HTMLMediaElement.prototype.load;

/** jsdom's own `pause`, read before any stand-in. */
const JSDOM_PAUSE = HTMLMediaElement.prototype.pause;

/**
 * Whether the pause lifetime block's first test ran with the stand-in in
 * place; only the helper puts it back.
 */
let pauseStubbed = false;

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

describe("stubMediaPause", () => {
  it("counts each call with the element it was called on, in order", () => {
    // Asserts: pause()'s return value; the spy's call count and mock.contexts.
    const pause = stubMediaPause();
    const video = document.createElement("video");
    const audio = document.createElement("audio");

    const returned = video.pause();
    audio.pause();

    expect(returned).toBeUndefined();
    expect(pause).toHaveBeenCalledTimes(2);
    expect(pause.mock.contexts).toEqual([video, audio]);
  });

  it("changes nothing on the element and fires no pause event", () => {
    // Asserts: paused and currentTime after pause(); the calls to a pause listener.
    stubMediaPause();
    const video = document.createElement("video");
    Object.defineProperty(video, "paused", {
      configurable: true,
      value: false,
      writable: true,
    });
    video.currentTime = 12.5;
    const onPause = vi.fn();
    video.addEventListener("pause", onPause);

    video.pause();

    expect(video.paused, "paused").toBe(false);
    expect(video.currentTime, "the position").toBe(12.5);
    expect(onPause).not.toHaveBeenCalled();
  });

  it("gives way to a test's own spy taken after it, which restores to jsdom's own", () => {
    // Asserts: the elements the test's implementation saw; the stand-in's mock.contexts; pause after vi.restoreAllMocks().
    const pause = stubMediaPause();
    const seen: HTMLMediaElement[] = [];
    vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(function (
      this: HTMLMediaElement,
    ) {
      seen.push(this);
    });
    const video = document.createElement("video");

    video.pause();

    expect(seen, "the elements the test's own pause saw").toEqual([video]);
    expect(pause.mock.contexts, "the one spy's contexts").toEqual([video]);

    vi.restoreAllMocks();

    expect(HTMLMediaElement.prototype.pause).toBe(JSDOM_PAUSE);
  });
});

describe("stubMediaPause from a beforeEach", () => {
  beforeEach(() => {
    stubMediaPause();
  });

  it("is in place in the test", () => {
    // Asserts: HTMLMediaElement.prototype.pause is a mock, not jsdom's own.
    expect(vi.isMockFunction(HTMLMediaElement.prototype.pause)).toBe(true);
    expect(HTMLMediaElement.prototype.pause).not.toBe(JSDOM_PAUSE);
    pauseStubbed = true;
  });
});

describe("the pause stand-in's lifetime", () => {
  it("is gone once its test has finished", () => {
    // Asserts: HTMLMediaElement.prototype.pause is jsdom's own and not a mock.
    // The previous block's test ran stubbed; without it this one would prove nothing.
    expect(pauseStubbed).toBe(true);

    expect(HTMLMediaElement.prototype.pause).toBe(JSDOM_PAUSE);
    expect(vi.isMockFunction(HTMLMediaElement.prototype.pause)).toBe(false);
  });
});
