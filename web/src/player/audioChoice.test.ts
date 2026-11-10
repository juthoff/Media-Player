/**
 * Tests for `audioChoice`, the pure rules that decide which audio track plays
 * first and how each is named in the menu, and the thin seam onto the
 * browser's `video.audioTracks`.
 *
 * Scenarios and the attributes each one checks:
 * 1. Only a track marked playable can be chosen: the return of `isPlayable`
 *    for `playable` true and false.
 * 2. A label names the language in English, or says it is unknown: the
 *    return of `audioLabel` for `en`, a missing, a null and an empty
 *    language, and a tag `Intl.DisplayNames` refuses.
 * 3. A label adds the title, then `(forced)`, then a channel hint: the return
 *    for a title, an empty title, forced, and all parts together.
 * 4. The channel hint names common layouts and counts the rest: the return
 *    for 1, 2, 6, 8 and 3 channels, and for channels missing or null.
 * 5. A remembered language picks its track: the position `initialAudio`
 *    returns for an exact match over the file's default, case-insensitively.
 * 6. An exact tag beats a primary-subtag match, the file's default breaks a
 *    tie within a rank, and then the first wins: the position for `pt` over
 *    `[pt-BR, pt]`, `[pt-BR, pt-PT]` and `[pt-BR default, pt]`, for `en` over
 *    a commentary before the default, and for `pt-BR` over a lone `pt`.
 * 7. A remembered language with no playable match falls back to the default:
 *    the position when the only match is not playable, and when none matches.
 * 8. Without a preference the first playable default plays, else the first
 *    playable track: the position returned, skipping unplayable tracks.
 * 9. Nothing playable means no choice: the return for an all-unplayable list
 *    and an empty one.
 * 10. The browser's list is read only when it is one: the return of
 *     `browserAudioTracks` for an element whose `audioTracks` is a list (the
 *     same object), undefined, null, and an object without a numeric length.
 * 11. Enabling a track disables every other one: each entry's `enabled` after
 *     `enableAudioTrack` for a middle and a first position; a position past
 *     the end, negative or NaN changes nothing.
 * 12. The playing track is read back from the list: the return of
 *     `enabledAudioTrack` for one, two, no enabled entries and an empty list.
 * 13. A list with a missing entry is walked past it: each present entry's
 *     `enabled` after `enableAudioTrack`, and the return of
 *     `enabledAudioTrack`, for a list whose middle entry is absent.
 *
 * Out of scope: rendering (`AudioMenu.test.tsx`), storage
 * (`audioPreference.test.ts`), and the rank itself (`languageMatch.test.ts`).
 * The rules are pure; the seam's only side effect is `enabled`, checked in 11.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import {
  audioLabel,
  browserAudioTracks,
  enableAudioTrack,
  enabledAudioTrack,
  initialAudio,
  isPlayable,
} from "./audioChoice";

/** One audio track as `mediaInfo.audioTracks` lists it. */
type AudioTrack = components["schemas"]["AudioTrack"];

/**
 * Builds a track at stream 1 that is playable, not default and not forced,
 * with `overrides` applied on top.
 *
 * @param overrides - The fields that make this track the one a test needs.
 * @returns The track.
 */
function track(overrides: Partial<AudioTrack>): AudioTrack {
  return {
    index: 1,
    default: false,
    forced: false,
    playable: true,
    ...overrides,
  };
}

/**
 * Creates a detached `<video>` whose `audioTracks` reads as `value`. The
 * element is never attached, so nothing outlives the test.
 *
 * @param value - What `video.audioTracks` returns.
 * @returns The element.
 */
function videoWithAudioTracks(value: unknown): HTMLVideoElement {
  const video = document.createElement("video");
  Object.defineProperty(video, "audioTracks", {
    value,
    configurable: true,
  });
  return video;
}

describe("isPlayable", () => {
  it.each([
    { playable: true, expected: true },
    { playable: false, expected: false },
  ])(
    "is $expected for a track with playable $playable",
    ({ playable, expected }) => {
      // Asserts: isPlayable's return.
      expect(isPlayable(track({ playable }))).toBe(expected);
    },
  );
});

describe("audioLabel", () => {
  it.each([
    { label: "en", value: track({ language: "en" }), expected: "English" },
    { label: "no language", value: track({}), expected: "Unknown language" },
    {
      label: "a null language",
      value: track({ language: null }),
      expected: "Unknown language",
    },
    {
      label: "an empty language",
      value: track({ language: "" }),
      expected: "Unknown language",
    },
    {
      label: "a tag Intl.DisplayNames refuses",
      value: track({ language: "not a tag!" }),
      expected: "not a tag!",
    },
  ])("names a track with $label", ({ value, expected }) => {
    // Asserts: audioLabel's return.
    expect(audioLabel(value)).toBe(expected);
  });

  it.each([
    {
      label: "a title",
      value: track({ language: "en", title: "Commentary" }),
      expected: "English — Commentary",
    },
    {
      label: "an empty title (nothing)",
      value: track({ language: "en", title: "" }),
      expected: "English",
    },
    {
      label: "the forced flag",
      value: track({ language: "en", forced: true }),
      expected: "English (forced)",
    },
    {
      label: "title, forced and channels in that order",
      value: track({
        language: "fr",
        title: "Director",
        forced: true,
        channels: 6,
      }),
      expected: "French — Director (forced) (5.1)",
    },
  ])("appends $label to the language name", ({ value, expected }) => {
    // Asserts: audioLabel's return.
    expect(audioLabel(value)).toBe(expected);
  });

  it.each([
    { channels: 1, expected: "English (mono)" },
    { channels: 2, expected: "English (stereo)" },
    { channels: 6, expected: "English (5.1)" },
    { channels: 8, expected: "English (7.1)" },
    { channels: 3, expected: "English (3 ch)" },
    { channels: undefined, expected: "English" },
    { channels: null, expected: "English" },
  ])("hints $channels channels as $expected", ({ channels, expected }) => {
    // Asserts: audioLabel's return.
    expect(audioLabel(track({ language: "en", channels }))).toBe(expected);
  });
});

describe("initialAudio", () => {
  it("picks the remembered language's track over the file's default", () => {
    // Asserts: the returned position is the German track's.
    const tracks = [
      track({ language: "en", default: true }),
      track({ language: "de" }),
    ];

    expect(initialAudio(tracks, "de")).toBe(1);
  });

  it("matches the remembered language whatever its case", () => {
    // Asserts: the returned position is the German track's.
    const tracks = [
      track({ language: "en", default: true }),
      track({ language: "de" }),
    ];

    expect(initialAudio(tracks, "DE")).toBe(1);
  });

  it("prefers an exact tag over a primary-subtag match listed before it", () => {
    // Asserts: the returned position is the exact pt track's.
    const tracks = [
      track({ language: "en", default: true }),
      track({ language: "pt-BR" }),
      track({ language: "pt" }),
    ];

    expect(initialAudio(tracks, "pt")).toBe(2);
  });

  it("takes the first of two equally ranked tracks", () => {
    // Asserts: the returned position is the first pt-* track's.
    const tracks = [
      track({ language: "en", default: true }),
      track({ language: "pt-BR" }),
      track({ language: "pt-PT" }),
    ];

    expect(initialAudio(tracks, "pt")).toBe(1);
  });

  it("prefers the file's default among equally ranked tracks", () => {
    // Asserts: the returned position is the default English track's, not the
    // commentary listed before it.
    const tracks = [
      track({ language: "en", title: "Commentary" }),
      track({ language: "en", default: true }),
      track({ language: "de" }),
    ];

    expect(initialAudio(tracks, "en")).toBe(1);
  });

  it("ranks an exact tag above a default primary-subtag match", () => {
    // Asserts: the returned position is the exact pt track's.
    const tracks = [
      track({ language: "pt-BR", default: true }),
      track({ language: "pt" }),
    ];

    expect(initialAudio(tracks, "pt")).toBe(1);
  });

  it("finds a plain pt track for a remembered pt-BR", () => {
    // Asserts: the returned position is the pt track's.
    const tracks = [
      track({ language: "en", default: true }),
      track({ language: "pt" }),
    ];

    expect(initialAudio(tracks, "pt-BR")).toBe(1);
  });

  it("never picks an unplayable track in the remembered language, falling back to the default", () => {
    // Asserts: the returned position is the default English track's.
    const tracks = [
      track({ language: "en", default: true }),
      track({
        language: "de",
        playable: false,
        playabilityReason: "unsupported audio codec: dts",
      }),
    ];

    expect(initialAudio(tracks, "de")).toBe(0);
  });

  it("falls back to the default track when no track has the remembered language", () => {
    // Asserts: the returned position is the default track's.
    const tracks = [
      track({ language: "en" }),
      track({ language: "de", default: true }),
    ];

    expect(initialAudio(tracks, "fr")).toBe(1);
  });

  it("plays the first playable default track when there is no preference", () => {
    // Asserts: the returned position skips an unplayable default.
    const tracks = [
      track({ language: "en", default: true, playable: false }),
      track({ language: "fr" }),
      track({ language: "de", default: true }),
      track({ language: "it", default: true }),
    ];

    expect(initialAudio(tracks, null)).toBe(2);
  });

  it("plays the first playable track when no playable track is default", () => {
    // Asserts: the returned position skips an unplayable first track.
    const tracks = [
      track({ language: "en", default: true, playable: false }),
      track({ language: "de" }),
      track({ language: "fr" }),
    ];

    expect(initialAudio(tracks, null)).toBe(1);
    expect(initialAudio(tracks, "es")).toBe(1);
  });

  it.each([
    {
      label: "only unplayable tracks",
      tracks: [
        track({ language: "en", default: true, playable: false }),
        track({ language: "de", playable: false }),
      ],
    },
    { label: "no tracks", tracks: [] },
  ])("chooses nothing for $label", ({ tracks }) => {
    // Asserts: initialAudio's return is null with and without a preference.
    expect(initialAudio(tracks, null)).toBeNull();
    expect(initialAudio(tracks, "de")).toBeNull();
  });
});

describe("browserAudioTracks", () => {
  it("returns the element's own audioTracks list", () => {
    // Asserts: the return is the very list object.
    const list = [{ enabled: true }, { enabled: false }];

    expect(browserAudioTracks(videoWithAudioTracks(list))).toBe(list);
  });

  it.each([
    { label: "undefined", value: undefined },
    { label: "null", value: null },
    { label: "an object without a numeric length", value: { length: "2" } },
  ])("returns undefined when audioTracks is $label", ({ value }) => {
    // Asserts: browserAudioTracks' return is undefined.
    expect(browserAudioTracks(videoWithAudioTracks(value))).toBeUndefined();
  });
});

describe("enableAudioTrack", () => {
  it("enables the given position and disables every other entry", () => {
    // Asserts: each entry's enabled flag after enabling position 1.
    const list = [{ enabled: true }, { enabled: false }, { enabled: true }];

    enableAudioTrack(list, 1);

    expect(list.map((entry) => entry.enabled)).toEqual([false, true, false]);
  });

  it("moves the enabled flag to the first position", () => {
    // Asserts: each entry's enabled flag after enabling position 0.
    const list = [{ enabled: false }, { enabled: true }];

    enableAudioTrack(list, 0);

    expect(list.map((entry) => entry.enabled)).toEqual([true, false]);
  });

  it.each([
    { label: "past the end", position: 2 },
    { label: "negative", position: -1 },
    { label: "not an integer", position: Number.NaN },
  ])("leaves the list alone for a position $label", ({ position }) => {
    // Asserts: each entry's enabled flag is unchanged, so audio never goes silent.
    const list = [{ enabled: false }, { enabled: true }];

    enableAudioTrack(list, position);

    expect(list.map((entry) => entry.enabled)).toEqual([false, true]);
  });
});

describe("enabledAudioTrack", () => {
  it.each([
    {
      label: "the second entry",
      list: [{ enabled: false }, { enabled: true }],
      expected: 1,
    },
    {
      label: "the first of two enabled",
      list: [{ enabled: true }, { enabled: true }],
      expected: 0,
    },
    { label: "no entry", list: [{ enabled: false }], expected: null },
    { label: "an empty list", list: [], expected: null },
  ])("reports $label as $expected", ({ list, expected }) => {
    // Asserts: enabledAudioTrack's return.
    expect(enabledAudioTrack(list)).toBe(expected);
  });
});

describe("a browser list with a missing entry", () => {
  /**
   * A three-entry list whose middle entry is absent, as an index signature
   * returning undefined allows.
   *
   * @returns The list; the entry at 2 starts enabled.
   */
  function sparseList(): {
    length: number;
    0: { enabled: boolean };
    2: { enabled: boolean };
  } {
    return { length: 3, 0: { enabled: false }, 2: { enabled: true } };
  }

  it("enables the chosen entry and skips the missing one", () => {
    // Asserts: the enabled flag of each present entry after enabling position 0.
    const list = sparseList();

    enableAudioTrack(list, 0);

    expect([list[0].enabled, list[2].enabled]).toEqual([true, false]);
  });

  it("reads the enabled entry past the missing one", () => {
    // Asserts: enabledAudioTrack's return.
    expect(enabledAudioTrack(sparseList())).toBe(2);
  });
});
