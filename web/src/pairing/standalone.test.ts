/**
 * Tests for `standalone.ts`, which decides whether the pairing screen
 * suggests adding Media Player to the Home Screen: only in Safari, and only
 * when the page is not already running as a Home Screen web app (#1298).
 *
 * Scenarios and the attributes each one checks:
 * 1. `isStandalone` is true for either signal and false for neither: the
 *    returned flag for `navigatorStandalone` true with no display-mode match,
 *    for a `display-mode: standalone` match with `navigatorStandalone`
 *    undefined, for both, and for `navigatorStandalone` false or undefined
 *    with no match.
 * 2. `isSafari` recognises Safari on iPhone, iPad (both user agents iPadOS
 *    sends) and Mac: the returned flag (true) for each real user agent.
 * 3. `isSafari` refuses every other browser, those that also say `Safari/`
 *    and `Version/` included: the returned flag (false) for Chrome, Edge and
 *    Firefox on iOS, Chrome on Mac and Android, Edge on Windows, Firefox on
 *    Linux, the Android stock browser, an iOS web view, and the empty string.
 * 4. `shouldSuggestHomeScreen` is true only for Safari in the browser: the
 *    returned flag for Safari not standalone (true), Safari standalone by
 *    either signal (false), and Chrome on iOS and Chrome on Mac not standalone
 *    (false).
 * 5. `readBrowserEnvironment` reads the three signals from the globals: with a
 *    stubbed `navigator.userAgent`, `navigator.standalone` and
 *    `window.matchMedia`, the returned `userAgent`, `navigatorStandalone` and
 *    `displayModeStandalone`, and the query `matchMedia` was asked
 *    (`(display-mode: standalone)`).
 * 6. `readBrowserEnvironment` copes with a browser that has neither
 *    `navigator.standalone` nor `matchMedia` (jsdom has neither):
 *    `navigatorStandalone` undefined and `displayModeStandalone` false.
 * 7. `decideHomeScreenHint` is the one fallback `App` and `PairingPage` share
 *    (#1393): the returned flag equals an explicit override, true or false,
 *    even in Safari in the browser; without one it reads the browser (true for
 *    Safari in the browser, false for Chrome on a Mac).
 *
 * Out of scope: how the hint is drawn (`PairingView.test.tsx`) and who
 * decides to show it (`PairingPage.test.tsx`); whether Safari really clears
 * storage after seven days, which no test can observe.
 */
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  type BrowserEnvironment,
  decideHomeScreenHint,
  isSafari,
  isStandalone,
  readBrowserEnvironment,
  shouldSuggestHomeScreen,
} from "./standalone";

/** Safari on an iPhone. */
const IPHONE_SAFARI =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1";

/** Chrome on an iPhone: Safari's engine, and `Safari/` in its user agent, but not Safari. */
const IPHONE_CHROME =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/126.0.6478.54 Mobile/15E148 Safari/604.1";

/** Chrome on a Mac. */
const MAC_CHROME =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36";

/** Real Safari user agents, one per platform it runs on. */
const SAFARI = [
  { label: "Safari on an iPhone", userAgent: IPHONE_SAFARI },
  {
    label: "Safari on an iPad, mobile user agent",
    userAgent:
      "Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
  },
  {
    label: "Safari on an iPad or a Mac, desktop user agent",
    userAgent:
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15",
  },
];

/** Real user agents of browsers that are not Safari. */
const NOT_SAFARI = [
  { label: "Chrome on an iPhone (CriOS)", userAgent: IPHONE_CHROME },
  {
    label: "Edge on an iPhone (EdgiOS, which also says Version/)",
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 EdgiOS/126.0.2592.56 Mobile/15E148 Safari/605.1.15",
  },
  {
    label: "Firefox on an iPhone (FxiOS)",
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) FxiOS/127.0 Mobile/15E148 Safari/605.1.15",
  },
  { label: "Chrome on a Mac", userAgent: MAC_CHROME },
  {
    label: "Chrome on Android",
    userAgent:
      "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.6478.71 Mobile Safari/537.36",
  },
  {
    label: "the Android stock browser (Version/ and Safari/)",
    userAgent:
      "Mozilla/5.0 (Linux; U; Android 4.4.2; en-us; Nexus 5 Build/KOT49H) AppleWebKit/534.30 (KHTML, like Gecko) Version/4.0 Mobile Safari/534.30",
  },
  {
    label: "Edge on Windows",
    userAgent:
      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36 Edg/126.0.0.0",
  },
  {
    label: "Firefox on Linux",
    userAgent:
      "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:127.0) Gecko/20100101 Firefox/127.0",
  },
  {
    label: "an iOS web view (no Safari/)",
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148",
  },
  { label: "an empty user agent", userAgent: "" },
];

/**
 * Builds an environment: Safari on an iPhone, in the browser, changed by
 * `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The environment.
 */
function environment(
  overrides: Partial<BrowserEnvironment> = {},
): BrowserEnvironment {
  return {
    userAgent: IPHONE_SAFARI,
    navigatorStandalone: false,
    displayModeStandalone: false,
    ...overrides,
  };
}

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(navigator, "standalone");
  Reflect.deleteProperty(window, "matchMedia");
});

describe("isStandalone", () => {
  it.each([
    {
      label: "navigator.standalone alone",
      navigatorStandalone: true,
      displayModeStandalone: false,
      expected: true,
    },
    {
      label: "display-mode: standalone alone",
      navigatorStandalone: undefined,
      displayModeStandalone: true,
      expected: true,
    },
    {
      label: "both signals",
      navigatorStandalone: true,
      displayModeStandalone: true,
      expected: true,
    },
    {
      label: "navigator.standalone false and no match",
      navigatorStandalone: false,
      displayModeStandalone: false,
      expected: false,
    },
    {
      label: "neither signal present",
      navigatorStandalone: undefined,
      displayModeStandalone: false,
      expected: false,
    },
  ])(
    "is $expected for $label",
    ({ navigatorStandalone, displayModeStandalone, expected }) => {
      // Asserts: the returned flag.
      expect(
        isStandalone(
          environment({ navigatorStandalone, displayModeStandalone }),
        ),
      ).toBe(expected);
    },
  );
});

describe("isSafari", () => {
  it.each(SAFARI)("recognises $label", ({ userAgent }) => {
    // Asserts: the returned flag (true).
    expect(isSafari(userAgent)).toBe(true);
  });

  it.each(NOT_SAFARI)("does not take $label for Safari", ({ userAgent }) => {
    // Asserts: the returned flag (false).
    expect(isSafari(userAgent)).toBe(false);
  });
});

describe("shouldSuggestHomeScreen", () => {
  it.each([
    { label: "Safari in the browser", env: environment(), expected: true },
    {
      label: "Safari standalone by navigator.standalone",
      env: environment({ navigatorStandalone: true }),
      expected: false,
    },
    {
      label: "Safari standalone by display-mode",
      env: environment({
        navigatorStandalone: undefined,
        displayModeStandalone: true,
      }),
      expected: false,
    },
    {
      label: "Chrome on an iPhone in the browser",
      env: environment({ userAgent: IPHONE_CHROME }),
      expected: false,
    },
    {
      label: "Chrome on a Mac in the browser",
      env: environment({
        userAgent: MAC_CHROME,
        navigatorStandalone: undefined,
      }),
      expected: false,
    },
  ])("is $expected for $label", ({ env, expected }) => {
    // Asserts: the returned flag.
    expect(shouldSuggestHomeScreen(env)).toBe(expected);
  });
});

describe("readBrowserEnvironment", () => {
  it("reads the user agent, navigator.standalone and the display-mode query", () => {
    // Asserts: the returned userAgent, navigatorStandalone and displayModeStandalone; the query matchMedia was asked.
    vi.spyOn(navigator, "userAgent", "get").mockReturnValue(IPHONE_SAFARI);
    Object.defineProperty(navigator, "standalone", {
      configurable: true,
      value: true,
    });
    const matchMedia = vi.fn((query: string) => ({ matches: true, query }));
    Object.defineProperty(window, "matchMedia", {
      configurable: true,
      value: matchMedia,
    });

    expect(readBrowserEnvironment()).toEqual({
      userAgent: IPHONE_SAFARI,
      navigatorStandalone: true,
      displayModeStandalone: true,
    });
    expect(matchMedia).toHaveBeenCalledWith("(display-mode: standalone)");
  });

  it("reads neither signal in a browser that has neither", () => {
    // Asserts: navigatorStandalone undefined and displayModeStandalone false without navigator.standalone or matchMedia.
    const read = readBrowserEnvironment();

    expect(read.navigatorStandalone).toBeUndefined();
    expect(read.displayModeStandalone).toBe(false);
  });
});

describe("decideHomeScreenHint", () => {
  it.each([true, false])(
    "keeps an explicit %s whatever the browser",
    (given) => {
      // Asserts: the returned flag equals the override, in Safari in the browser (which alone would suggest).
      vi.spyOn(navigator, "userAgent", "get").mockReturnValue(IPHONE_SAFARI);

      expect(decideHomeScreenHint(given)).toBe(given);
    },
  );

  it.each([
    {
      label: "Safari in the browser",
      userAgent: IPHONE_SAFARI,
      expected: true,
    },
    { label: "Chrome on a Mac", userAgent: MAC_CHROME, expected: false },
  ])(
    "reads the browser without an override: $label",
    ({ userAgent, expected }) => {
      // Asserts: the returned flag, from the stubbed user agent with neither standalone signal.
      vi.spyOn(navigator, "userAgent", "get").mockReturnValue(userAgent);

      expect(decideHomeScreenHint(undefined)).toBe(expected);
    },
  );
});
