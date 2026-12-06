/**
 * Tests for `guessDeviceName`, which turns the browser's user-agent string into
 * the name the pairing screen prefills: "<Browser> on <Platform>".
 *
 * Scenarios and the attributes each one checks:
 * 1. Real user-agent strings name their browser and platform: the returned
 *    string for iPhone Safari, iPhone Chrome (`CriOS/`), iPad Safari, Mac
 *    Safari, Mac Chrome, Windows Edge (which also carries `Chrome/` and
 *    `Safari/`), Android Chrome (which also carries `Linux`) and Linux Firefox.
 * 2. An unknown browser on a known platform is "Browser on <Platform>": the
 *    returned string.
 * 3. A known browser on an unknown platform is the browser alone: the returned
 *    string.
 * 4. Neither known, the empty string included, is "Web browser": the returned
 *    string.
 * 5. The name fits the contract's 64-character `deviceName`: the returned
 *    string's `length` for every user agent above and for a 10 000-character
 *    one.
 * 6. `MAX_DEVICE_NAME_LENGTH`, the one limit both pairing forms cap their
 *    field at (#1393), is the contract's 64: its value.
 *
 * Out of scope: iPadOS 13+ in its default desktop mode, which sends a
 * Macintosh user agent and is therefore named as a Mac (nothing in the string
 * tells them apart), and browsers the spec does not name (Opera, Samsung
 * Internet, Firefox on iOS); side effects: none, a pure function of its
 * argument.
 */
import { describe, expect, it } from "vitest";

import { guessDeviceName, MAX_DEVICE_NAME_LENGTH } from "./deviceName";

/** One row of the user-agent table: a label, the string, and the expected name. */
interface Case {
  /** What the row stands for, used in the test title. */
  label: string;
  /** The `navigator.userAgent` value. */
  userAgent: string;
  /** The name `guessDeviceName` should return for it. */
  expected: string;
}

/** Real user-agent strings of the browsers and platforms the spec names. */
const KNOWN: Case[] = [
  {
    label: "Safari on an iPhone",
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
    expected: "Safari on iPhone",
  },
  {
    label: "Chrome on an iPhone (CriOS)",
    userAgent:
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/126.0.6478.54 Mobile/15E148 Safari/604.1",
    expected: "Chrome on iPhone",
  },
  {
    label: "Safari on an iPad",
    userAgent:
      "Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
    expected: "Safari on iPad",
  },
  {
    label: "Safari on a Mac",
    userAgent:
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15",
    expected: "Safari on Mac",
  },
  {
    label: "Chrome on a Mac",
    userAgent:
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36",
    expected: "Chrome on Mac",
  },
  {
    label: "Edge on Windows",
    userAgent:
      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36 Edg/126.0.0.0",
    expected: "Edge on Windows",
  },
  {
    label: "Chrome on Android",
    userAgent:
      "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.6478.71 Mobile Safari/537.36",
    expected: "Chrome on Android",
  },
  {
    label: "Firefox on Linux",
    userAgent:
      "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:127.0) Gecko/20100101 Firefox/127.0",
    expected: "Firefox on Linux",
  },
];

/** User agents with an unknown browser, platform, or both. */
const PARTLY_UNKNOWN: Case[] = [
  {
    label: "an unknown browser on Windows",
    userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
    expected: "Browser on Windows",
  },
  {
    label: "Firefox on an unknown platform",
    userAgent:
      "Mozilla/5.0 (X11; FreeBSD amd64; rv:127.0) Gecko/20100101 Firefox/127.0",
    expected: "Firefox",
  },
  {
    label: "an empty user agent",
    userAgent: "",
    expected: "Web browser",
  },
  {
    label: "a user agent naming neither",
    userAgent: "curl/8.7.1",
    expected: "Web browser",
  },
];

describe("MAX_DEVICE_NAME_LENGTH", () => {
  it("is the contract's 64-character limit", () => {
    // Asserts: the exported value.
    expect(MAX_DEVICE_NAME_LENGTH).toBe(64);
  });
});

describe("guessDeviceName", () => {
  it.each(KNOWN)("names $label as $expected", ({ userAgent, expected }) => {
    // Asserts: the returned name.
    expect(guessDeviceName(userAgent)).toBe(expected);
  });

  it.each(PARTLY_UNKNOWN)(
    "names $label as $expected",
    ({ userAgent, expected }) => {
      // Asserts: the returned name.
      expect(guessDeviceName(userAgent)).toBe(expected);
    },
  );

  it("never returns more than the contract's 64 characters, however long the user agent", () => {
    // Asserts: the returned name's length for every table row and for a 10 000-character user agent.
    const huge = `Mozilla/5.0 (Macintosh; ${"x".repeat(10_000)}) Firefox/${"9".repeat(10_000)}`;

    for (const { userAgent } of [
      ...KNOWN,
      ...PARTLY_UNKNOWN,
      { userAgent: huge },
    ]) {
      expect(guessDeviceName(userAgent).length).toBeLessThanOrEqual(
        MAX_DEVICE_NAME_LENGTH,
      );
    }
  });
});
