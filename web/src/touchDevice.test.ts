/**
 * Tests for `touchDevice.ts`, which tells a phone or tablet from a desktop so
 * the player can enter full screen as playback starts there (#30), and a
 * link can ask for it in the tap that opens the player (#57): a device whose
 * primary pointer is coarse, a finger, is a touch device, and so is a tablet
 * that reports itself as a desktop.
 *
 * jsdom has no `matchMedia`, so each test that needs one gives `window` a
 * stand-in; a test that needs a platform or touch points gives `navigator`
 * its own `platform` and `maxTouchPoints`. Every stand-in is removed after
 * every test.
 *
 * Scenarios and the attributes each one checks:
 * 1. A coarse primary pointer is a touch device: the returned flag (true) and
 *    the query `matchMedia` was asked (`(pointer: coarse)`).
 * 2. A fine primary pointer is not: the returned flag (false) when the query
 *    does not match.
 * 3. A browser without `matchMedia` is not: the returned flag (false), with no
 *    throw.
 *
 * A tablet in desktop mode reports a fine pointer, or none at all (#57):
 * 4. An iPad that reports itself as a Mac, in desktop mode or with a trackpad
 *    as its primary pointer, is a touch device: the returned flag (true) for
 *    platform `MacIntel` with 5 touch points, and with 2 (the least that
 *    counts), each with a fine pointer and with no `matchMedia`.
 * 5. An Android tablet in desktop mode is one too: the returned flag (true)
 *    for platforms `Linux aarch64`, `Linux armv8l` and `Linux armv7l` with 5
 *    touch points, and `Linux aarch64` with 1 (the least that counts), each
 *    with a fine pointer and with no `matchMedia`.
 * 6. A Mac is not: the returned flag (false) for `MacIntel` with no touch
 *    points and with 1, with a fine pointer and with no `matchMedia`.
 * 7. A touch-screen laptop is not, its primary pointer being fine: the
 *    returned flag (false) for `Win32` and for `Linux x86_64`, each with 10
 *    touch points.
 * 8. An ARM Linux machine without touch is not: the returned flag (false)
 *    for `Linux aarch64` with no touch points.
 * 9. The user agent decides nothing: the returned flag (false) for an iPad's
 *    user agent string with no platform, no touch points and a fine pointer.
 *
 * An iPhone or iPad that reports its own platform name (an iPad asking for
 * mobile sites, a browser other than Safari on one):
 * 10. That name is enough by itself: the returned flag (true) for platforms
 *     `iPad`, `iPhone` and `iPod`, each with no touch points, with a fine
 *     pointer and with no `matchMedia`.
 * 11. Only a platform that starts with one is such a name: the returned flag
 *     (false) for `MacIntel`, `Win32`, `Linux x86_64iPad` and `xiPhone`,
 *     each with no touch points and a fine pointer.
 *
 * Out of scope: how the player and the links use the answer
 * (`player/Player.test.tsx`, `openInFullscreen.test.ts`), and which real
 * devices report what, which is checked by eye.
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import { isTouchDevice } from "./touchDevice";

/**
 * Gives `window` a `matchMedia` whose every query answers `matches`.
 *
 * @param matches - What the query reports.
 * @returns The mock, for the query it was asked.
 */
function stubMatchMedia(matches: boolean) {
  const matchMedia = vi.fn((query: string) => ({ matches, media: query }));
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    writable: true,
    value: matchMedia,
  });
  return matchMedia;
}

/**
 * Gives `navigator` its own `platform` and `maxTouchPoints`, over jsdom's.
 *
 * @param platform - What `navigator.platform` reports.
 * @param maxTouchPoints - What `navigator.maxTouchPoints` reports.
 */
function stubNavigator(platform: string, maxTouchPoints: number): void {
  Object.defineProperty(navigator, "platform", {
    configurable: true,
    value: platform,
  });
  Object.defineProperty(navigator, "maxTouchPoints", {
    configurable: true,
    value: maxTouchPoints,
  });
}

/** An iPad's Safari user agent string, as one in tablet mode sends it. */
const IPAD_USER_AGENT =
  "Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1";

/** The two ways a desktop-mode tablet's pointer can look: fine, or not asked. */
const NO_COARSE_POINTER = [
  { pointer: "a fine pointer", hasMatchMedia: true },
  { pointer: "no matchMedia", hasMatchMedia: false },
];

/**
 * Gives `window` a fine-pointer `matchMedia`, or leaves it absent.
 *
 * @param hasMatchMedia - Whether the browser has `matchMedia` at all.
 */
function stubFinePointer(hasMatchMedia: boolean): void {
  if (hasMatchMedia) {
    stubMatchMedia(false);
  }
}

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(window, "matchMedia");
  Reflect.deleteProperty(navigator, "platform");
  Reflect.deleteProperty(navigator, "maxTouchPoints");
  Reflect.deleteProperty(navigator, "userAgent");
});

describe("isTouchDevice", () => {
  it("is true where the primary pointer is coarse", () => {
    // Asserts: the returned flag; the query matchMedia was asked.
    const matchMedia = stubMatchMedia(true);

    expect(isTouchDevice()).toBe(true);
    expect(matchMedia).toHaveBeenCalledWith("(pointer: coarse)");
  });

  it("is false where the primary pointer is fine", () => {
    // Asserts: the returned flag when the coarse-pointer query does not match.
    stubMatchMedia(false);

    expect(isTouchDevice()).toBe(false);
  });

  it("is false in a browser without matchMedia", () => {
    // Asserts: the returned flag, and no throw, with window.matchMedia absent (as in jsdom).
    expect(typeof window.matchMedia).toBe("undefined");

    expect(isTouchDevice()).toBe(false);
  });
});

describe("isTouchDevice for a tablet in desktop mode (#57)", () => {
  describe.each(NO_COARSE_POINTER)("with $pointer", ({ hasMatchMedia }) => {
    it.each([{ touchPoints: 5 }, { touchPoints: 2 }])(
      "is true for an iPad reporting MacIntel and maxTouchPoints $touchPoints",
      ({ touchPoints }) => {
        // Asserts: the returned flag.
        stubFinePointer(hasMatchMedia);
        stubNavigator("MacIntel", touchPoints);

        expect(isTouchDevice()).toBe(true);
      },
    );

    it.each([
      { platform: "Linux aarch64", touchPoints: 5 },
      { platform: "Linux armv8l", touchPoints: 5 },
      { platform: "Linux armv7l", touchPoints: 5 },
      { platform: "Linux aarch64", touchPoints: 1 },
    ])(
      "is true for an Android tablet reporting $platform and maxTouchPoints $touchPoints",
      ({ platform, touchPoints }) => {
        // Asserts: the returned flag.
        stubFinePointer(hasMatchMedia);
        stubNavigator(platform, touchPoints);

        expect(isTouchDevice()).toBe(true);
      },
    );

    it.each([{ touchPoints: 0 }, { touchPoints: 1 }])(
      "is false for a Mac reporting maxTouchPoints $touchPoints",
      ({ touchPoints }) => {
        // Asserts: the returned flag.
        stubFinePointer(hasMatchMedia);
        stubNavigator("MacIntel", touchPoints);

        expect(isTouchDevice()).toBe(false);
      },
    );
  });

  it.each([{ platform: "Win32" }, { platform: "Linux x86_64" }])(
    "is false for a $platform laptop with a touch screen and a fine pointer",
    ({ platform }) => {
      // Asserts: the returned flag.
      stubMatchMedia(false);
      stubNavigator(platform, 10);

      expect(isTouchDevice()).toBe(false);
    },
  );

  it("is false for an ARM Linux machine without touch", () => {
    // Asserts: the returned flag.
    stubMatchMedia(false);
    stubNavigator("Linux aarch64", 0);

    expect(isTouchDevice()).toBe(false);
  });

  it("is false for an iPad's user agent with no other sign of touch", () => {
    // Asserts: the returned flag with only navigator.userAgent naming an iPad.
    stubMatchMedia(false);
    stubNavigator("", 0);
    Object.defineProperty(navigator, "userAgent", {
      configurable: true,
      value: IPAD_USER_AGENT,
    });

    expect(isTouchDevice()).toBe(false);
  });
});

describe("isTouchDevice for an iPhone or iPad reporting its own platform (#57)", () => {
  describe.each(NO_COARSE_POINTER)("with $pointer", ({ hasMatchMedia }) => {
    it.each([
      { platform: "iPad" },
      { platform: "iPhone" },
      { platform: "iPod" },
    ])(
      "is true for platform $platform with no touch points",
      ({ platform }) => {
        // Asserts: the returned flag.
        stubFinePointer(hasMatchMedia);
        stubNavigator(platform, 0);

        expect(isTouchDevice()).toBe(true);
      },
    );
  });

  it.each([
    { platform: "MacIntel" },
    { platform: "Win32" },
    { platform: "Linux x86_64iPad" },
    { platform: "xiPhone" },
  ])(
    "is false for platform $platform, which does not start with an iOS name",
    ({ platform }) => {
      // Asserts: the returned flag.
      stubMatchMedia(false);
      stubNavigator(platform, 0);

      expect(isTouchDevice()).toBe(false);
    },
  );
});
