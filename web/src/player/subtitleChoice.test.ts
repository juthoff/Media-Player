/**
 * Tests for `subtitleChoice`, the pure rules that decide which subtitle track
 * plays first and how each track is named in the menu.
 *
 * Scenarios and the attributes each one checks:
 * 1. A track is selectable only with a non-empty `id`: the return of
 *    `isSelectable` for an id, a missing id, a null id and an empty id.
 * 2. A preference of `"off"` turns subtitles off: the return of
 *    `initialSubtitle` even when a default track exists.
 * 3. A remembered language prefers a full track: the position returned when
 *    forced and SDH tracks in that language come before a plain one.
 * 4. A remembered language falls back to any selectable track in it: the
 *    position returned when only forced and SDH tracks are selectable.
 * 5. A remembered language nobody speaks here means off: the return when no
 *    track has that language, even with a default track present.
 * 6. Without a preference the file's default track plays: the position of the
 *    first selectable `default` track, skipping an unconverted default.
 * 7. Without a preference and without a default, subtitles are off: the
 *    return of `initialSubtitle`.
 * 8. Non-selectable tracks are never chosen: the return for a language whose
 *    only tracks have no id or an empty id, and for an empty list.
 * 9. A label names the language in English: the return of `subtitleLabel`
 *    for `en` and `fr`.
 * 10. A label adds the title, then `(forced)`, then `(SDH)`: the return for a
 *     track with a title, a forced one, an SDH one and one with all three.
 * 11. A label survives a missing or unreadable language: the return for no
 *     language, a null language, and a tag `Intl.DisplayNames` refuses.
 * 12. Only a non-empty string counts as text: the return of `isNonEmpty` for
 *     a string, an empty string, null and undefined.
 * 13. A remembered regional tag finds the plain language and the reverse:
 *     the position returned for `pt-BR` over a `pt` track and for `pt` over a
 *     `pt-BR` track.
 * 14. A remembered tag matches whatever its case: the position returned for
 *     `PT-br` over a `pt-BR` track.
 * 15. An exact match beats one on the primary subtag even when listed later:
 *     the position returned for `pt-BR` over `[pt, pt-BR]`.
 * 16. Within a rank a plain track beats forced and SDH ones: the position
 *     returned for `pt` when only `pt-BR` tracks exist, forced and SDH first.
 * 17. The ranking order is exact plain, exact any, primary plain, primary
 *     any: the position returned as each better candidate is added.
 *
 * Out of scope: rendering (`SubtitleMenu.test.tsx`), storage
 * (`subtitlePreference.test.ts`); both functions are pure, so there are no
 * side effects to check.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import {
  initialSubtitle,
  isNonEmpty,
  isSelectable,
  subtitleLabel,
} from "./subtitleChoice";

/** One subtitle track as `mediaInfo.subtitleTracks` lists it. */
type SubtitleTrack = components["schemas"]["SubtitleTrack"];

/**
 * Builds a track that is embedded, not default, not forced and not SDH,
 * with `overrides` applied on top.
 *
 * @param overrides - The fields that make this track the one a test needs.
 * @returns The track.
 */
function track(overrides: Partial<SubtitleTrack>): SubtitleTrack {
  return {
    source: "embedded",
    default: false,
    forced: false,
    hearingImpaired: false,
    ...overrides,
  };
}

describe("isSelectable", () => {
  it.each([
    { label: "an id", value: track({ id: "sb_1" }), expected: true },
    { label: "no id", value: track({}), expected: false },
    { label: "a null id", value: track({ id: null }), expected: false },
    { label: "an empty id", value: track({ id: "" }), expected: false },
  ])("is $expected for a track with $label", ({ value, expected }) => {
    // Asserts: isSelectable's return.
    expect(isSelectable(value)).toBe(expected);
  });
});

describe("initialSubtitle", () => {
  it("turns subtitles off for the off preference even when a default track exists", () => {
    // Asserts: initialSubtitle's return is null.
    const tracks = [track({ id: "sb_en", language: "en", default: true })];

    expect(initialSubtitle(tracks, "off")).toBeNull();
  });

  it("picks the first full track in the remembered language over forced and SDH ones", () => {
    // Asserts: the returned position is the plain French track's.
    const tracks = [
      track({ id: "sb_en", language: "en", default: true }),
      track({ id: "sb_fr_forced", language: "fr", forced: true }),
      track({ id: "sb_fr_sdh", language: "fr", hearingImpaired: true }),
      track({ id: "sb_fr", language: "fr" }),
      track({ id: "sb_fr_2", language: "fr" }),
    ];

    expect(initialSubtitle(tracks, "fr")).toBe(3);
  });

  it("falls back to the first selectable track in the remembered language when none is full", () => {
    // Asserts: the returned position is the forced French track's, the unconverted plain one skipped.
    const tracks = [
      track({ language: "fr" }),
      track({ id: "sb_fr_forced", language: "fr", forced: true }),
      track({ id: "sb_fr_sdh", language: "fr", hearingImpaired: true }),
    ];

    expect(initialSubtitle(tracks, "fr")).toBe(1);
  });

  it("turns subtitles off when no track has the remembered language, even with a default", () => {
    // Asserts: initialSubtitle's return is null.
    const tracks = [track({ id: "sb_en", language: "en", default: true })];

    expect(initialSubtitle(tracks, "de")).toBeNull();
  });

  it("plays the first selectable default track when there is no preference", () => {
    // Asserts: the returned position skips an unconverted default track.
    const tracks = [
      track({ id: "sb_de", language: "de" }),
      track({ language: "en", default: true }),
      track({ id: "sb_fr", language: "fr", default: true }),
      track({ id: "sb_it", language: "it", default: true }),
    ];

    expect(initialSubtitle(tracks, null)).toBe(2);
  });

  it("turns subtitles off when there is no preference and no default track", () => {
    // Asserts: initialSubtitle's return is null.
    const tracks = [
      track({ id: "sb_en", language: "en" }),
      track({ id: "sb_fr", language: "fr" }),
    ];

    expect(initialSubtitle(tracks, null)).toBeNull();
  });

  it("never chooses a track that has no usable id", () => {
    // Asserts: null for a language whose tracks lack an id or have an empty one.
    const tracks = [
      track({ language: "fr", default: true, unsupportedReason: "bitmap" }),
      track({ id: "", language: "fr", default: true }),
    ];

    expect(initialSubtitle(tracks, "fr")).toBeNull();
    expect(initialSubtitle(tracks, null)).toBeNull();
  });

  it.each([{ preference: null }, { preference: "en" }, { preference: "off" }])(
    "turns subtitles off for an empty track list with preference $preference",
    ({ preference }) => {
      // Asserts: initialSubtitle's return is null.
      expect(initialSubtitle([], preference)).toBeNull();
    },
  );

  it("picks a plain pt track for a remembered pt-BR", () => {
    // Asserts: the returned position is the pt track's.
    const tracks = [
      track({ id: "sb_en", language: "en", default: true }),
      track({ id: "sb_pt", language: "pt" }),
    ];

    expect(initialSubtitle(tracks, "pt-BR")).toBe(1);
  });

  it("picks a pt-BR track for a remembered pt", () => {
    // Asserts: the returned position is the pt-BR track's.
    const tracks = [
      track({ id: "sb_en", language: "en", default: true }),
      track({ id: "sb_pt_br", language: "pt-BR" }),
    ];

    expect(initialSubtitle(tracks, "pt")).toBe(1);
  });

  it("matches a remembered tag whatever its case", () => {
    // Asserts: the returned position is the pt-BR track's.
    const tracks = [
      track({ id: "sb_en", language: "en", default: true }),
      track({ id: "sb_pt_br", language: "pt-BR" }),
    ];

    expect(initialSubtitle(tracks, "PT-br")).toBe(1);
  });

  it("prefers the exact tag over a primary-subtag match listed before it", () => {
    // Asserts: the returned position is the later, exact pt-BR track's.
    const tracks = [
      track({ id: "sb_pt", language: "pt" }),
      track({ id: "sb_pt_br", language: "pt-BR" }),
    ];

    expect(initialSubtitle(tracks, "pt-BR")).toBe(1);
  });

  it("prefers a plain track among primary-subtag matches over forced and SDH ones", () => {
    // Asserts: the returned position is the plain pt-BR track's.
    const tracks = [
      track({ id: "sb_pt_br_forced", language: "pt-BR", forced: true }),
      track({ id: "sb_pt_br_sdh", language: "pt-BR", hearingImpaired: true }),
      track({ id: "sb_pt_br", language: "pt-BR" }),
    ];

    expect(initialSubtitle(tracks, "pt")).toBe(2);
  });

  it("ranks exact plain over exact any over primary plain over primary any", () => {
    // Asserts: the returned position as each better candidate joins the list.
    const primaryAny = track({ id: "sb_pa", language: "pt-BR", forced: true });
    const primaryPlain = track({ id: "sb_pp", language: "pt-PT" });
    const exactAny = track({ id: "sb_ea", language: "pt", forced: true });
    const exactPlain = track({ id: "sb_ep", language: "pt" });

    expect(initialSubtitle([primaryAny], "pt")).toBe(0);
    expect(initialSubtitle([primaryAny, primaryPlain], "pt")).toBe(1);
    expect(initialSubtitle([primaryAny, primaryPlain, exactAny], "pt")).toBe(2);
    expect(
      initialSubtitle([primaryAny, primaryPlain, exactAny, exactPlain], "pt"),
    ).toBe(3);
  });
});

describe("subtitleLabel", () => {
  it.each([
    { language: "en", expected: "English" },
    { language: "fr", expected: "French" },
  ])("names $language as $expected", ({ language, expected }) => {
    // Asserts: subtitleLabel's return.
    expect(subtitleLabel(track({ language }))).toBe(expected);
  });

  it.each([
    {
      label: "a title",
      value: track({ language: "en", title: "Commentary" }),
      expected: "English — Commentary",
    },
    {
      label: "the forced flag",
      value: track({ language: "en", forced: true }),
      expected: "English (forced)",
    },
    {
      label: "the hearing-impaired flag",
      value: track({ language: "en", hearingImpaired: true }),
      expected: "English (SDH)",
    },
    {
      label: "a title, forced and hearing-impaired",
      value: track({
        language: "fr",
        title: "Signs",
        forced: true,
        hearingImpaired: true,
      }),
      expected: "French — Signs (forced) (SDH)",
    },
  ])("appends $label to the language name", ({ value, expected }) => {
    // Asserts: subtitleLabel's return.
    expect(subtitleLabel(value)).toBe(expected);
  });

  it.each([
    { label: "no language", value: track({}), expected: "Unknown language" },
    {
      label: "a null language",
      value: track({ language: null, forced: true }),
      expected: "Unknown language (forced)",
    },
    {
      label: "a tag Intl.DisplayNames refuses",
      value: track({ language: "not a tag!" }),
      expected: "not a tag!",
    },
  ])("still names a track with $label", ({ value, expected }) => {
    // Asserts: subtitleLabel's return.
    expect(subtitleLabel(value)).toBe(expected);
  });
});

describe("isNonEmpty", () => {
  it.each([
    { label: "a string", value: "fr", expected: true },
    { label: "an empty string", value: "", expected: false },
    { label: "null", value: null, expected: false },
    { label: "undefined", value: undefined, expected: false },
  ])("is $expected for $label", ({ value, expected }) => {
    // Asserts: isNonEmpty's return.
    expect(isNonEmpty(value)).toBe(expected);
  });
});
