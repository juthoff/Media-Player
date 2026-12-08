/**
 * Tests for `languageMatch`, the pure rules that say how well a track's
 * language tag meets the viewer's remembered one, name a tag in English, and
 * build the beginning both menus' track labels share.
 *
 * Scenarios and the attributes each one checks:
 * 1. The same tag is an exact match whatever its case: the return of
 *    `languageRank` (2) for `en`/`en`, `EN`/`en` and `pt-BR`/`pt-br`.
 * 2. Tags sharing only their primary subtag are a partial match in either
 *    direction: the return (1) for `pt`/`pt-BR`, `pt-BR`/`pt`, `pt-PT`/`pt-BR`,
 *    `zh-Hant`/`ZH`.
 * 3. Different languages, and a primary subtag that is merely a string prefix
 *    of another, do not match: the return (0) for `de`/`en` and `eng`/`en`.
 * 4. A track without a language never matches: the return (0) for null,
 *    undefined and the empty string.
 * 5. A language is named in English: the return of `languageName` for `en`
 *    and `fr`.
 * 6. A tag `Intl.DisplayNames` refuses is shown raw: the return of
 *    `languageName` for `not a tag!`.
 * 7. An empty remembered language matches nothing: the return of
 *    `languageRank` (0) for track `en` against preference "".
 * 8. Only a non-empty string counts as text: the return of `isNonEmpty` for
 *    `en`, a single space, "", null and undefined.
 * 9. A label begins with the language named in English, or says it is
 *    unknown: the return of `trackLabelBase` for `en` and `fr`, for a
 *    missing, a null and an empty language, and for a tag
 *    `Intl.DisplayNames` refuses.
 * 10. The title follows after a dash, then `(forced)`: the return for a
 *     title, for a missing, a null and an empty title, for forced alone, and
 *     for a title and forced together, with and without a language.
 * 11. The label ends at the forced marker for either kind of track: the
 *     return for an audio track with `channels` and for a subtitle track with
 *     `hearingImpaired`, neither of which adds anything.
 *
 * Out of scope: how a choice uses the rank and what each menu appends to the
 * label (`subtitleChoice.test.ts`, `audioChoice.test.ts`); the functions are
 * pure, so there are no side effects to check.
 */
import type { components } from "@media-player/api-client";
import { describe, expect, it } from "vitest";

import {
  isNonEmpty,
  languageName,
  languageRank,
  trackLabelBase,
} from "./languageMatch";

/** One audio track as `mediaInfo.audioTracks` lists it. */
type AudioTrack = components["schemas"]["AudioTrack"];

/** One subtitle track as `mediaInfo.subtitleTracks` lists it. */
type SubtitleTrack = components["schemas"]["SubtitleTrack"];

describe("languageRank", () => {
  it.each([
    { track: "en", preference: "en" },
    { track: "EN", preference: "en" },
    { track: "pt-BR", preference: "pt-br" },
  ])(
    "ranks track $track against preference $preference as exact (2)",
    ({ track, preference }) => {
      // Asserts: languageRank's return.
      expect(languageRank(track, preference)).toBe(2);
    },
  );

  it.each([
    { track: "pt", preference: "pt-BR" },
    { track: "pt-BR", preference: "pt" },
    { track: "pt-PT", preference: "pt-BR" },
    { track: "zh-Hant", preference: "ZH" },
  ])(
    "ranks track $track against preference $preference as same primary language (1)",
    ({ track, preference }) => {
      // Asserts: languageRank's return.
      expect(languageRank(track, preference)).toBe(1);
    },
  );

  it.each([
    { track: "de", preference: "en" },
    { track: "eng", preference: "en" },
    { track: "en", preference: "eng" },
  ])(
    "ranks track $track against preference $preference as no match (0)",
    ({ track, preference }) => {
      // Asserts: languageRank's return.
      expect(languageRank(track, preference)).toBe(0);
    },
  );

  it.each([
    { label: "null", track: null },
    { label: "undefined", track: undefined },
    { label: "an empty string", track: "" },
  ])("ranks a track whose language is $label as no match", ({ track }) => {
    // Asserts: languageRank's return.
    expect(languageRank(track, "en")).toBe(0);
  });

  it("ranks any track against an empty preference as no match", () => {
    // Asserts: languageRank's return.
    expect(languageRank("en", "")).toBe(0);
  });
});

describe("isNonEmpty", () => {
  it.each([
    { label: "a language tag", value: "en", expected: true },
    { label: "a single space", value: " ", expected: true },
    { label: "an empty string", value: "", expected: false },
    { label: "null", value: null, expected: false },
    { label: "undefined", value: undefined, expected: false },
  ])("is $expected for $label", ({ value, expected }) => {
    // Asserts: isNonEmpty's return.
    expect(isNonEmpty(value)).toBe(expected);
  });
});

describe("languageName", () => {
  it.each([
    { tag: "en", expected: "English" },
    { tag: "fr", expected: "French" },
  ])("names $tag as $expected", ({ tag, expected }) => {
    // Asserts: languageName's return.
    expect(languageName(tag)).toBe(expected);
  });

  it("returns a tag Intl.DisplayNames refuses as it is", () => {
    // Asserts: languageName's return is the raw tag.
    expect(languageName("not a tag!")).toBe("not a tag!");
  });
});

describe("trackLabelBase", () => {
  it.each<{ label: string; language?: string | null; expected: string }>([
    { label: "en", language: "en", expected: "English" },
    { label: "fr", language: "fr", expected: "French" },
    { label: "a missing language", expected: "Unknown language" },
    { label: "a null language", language: null, expected: "Unknown language" },
    { label: "an empty language", language: "", expected: "Unknown language" },
    {
      label: "a tag Intl.DisplayNames refuses",
      language: "not a tag!",
      expected: "not a tag!",
    },
  ])("begins with $expected for $label", ({ language, expected }) => {
    // Asserts: trackLabelBase's return.
    const track =
      language === undefined ? { forced: false } : { language, forced: false };

    expect(trackLabelBase(track)).toBe(expected);
  });

  it.each([
    {
      label: "a title",
      track: { language: "en", title: "Commentary", forced: false },
      expected: "English — Commentary",
    },
    {
      label: "a missing title",
      track: { language: "en", forced: false },
      expected: "English",
    },
    {
      label: "a null title",
      track: { language: "en", title: null, forced: false },
      expected: "English",
    },
    {
      label: "an empty title",
      track: { language: "en", title: "", forced: false },
      expected: "English",
    },
    {
      label: "the forced flag alone",
      track: { language: "en", forced: true },
      expected: "English (forced)",
    },
    {
      label: "a title and the forced flag",
      track: { language: "fr", title: "Signs", forced: true },
      expected: "French — Signs (forced)",
    },
    {
      label: "a title and the forced flag without a language",
      track: { title: "Signs", forced: true },
      expected: "Unknown language — Signs (forced)",
    },
  ])("builds $expected for $label", ({ track, expected }) => {
    // Asserts: trackLabelBase's return.
    expect(trackLabelBase(track)).toBe(expected);
  });

  it("ends at the forced marker for an audio track with channels", () => {
    // Asserts: trackLabelBase's return carries no channel hint.
    const track: AudioTrack = {
      index: 1,
      language: "fr",
      title: "Commentary",
      default: true,
      forced: true,
      channels: 6,
      playable: true,
    };

    expect(trackLabelBase(track)).toBe("French — Commentary (forced)");
  });

  it("ends at the forced marker for a hearing-impaired subtitle track", () => {
    // Asserts: trackLabelBase's return carries no SDH marker.
    const track: SubtitleTrack = {
      source: "embedded",
      language: "fr",
      title: "Signs",
      default: false,
      forced: true,
      hearingImpaired: true,
    };

    expect(trackLabelBase(track)).toBe("French — Signs (forced)");
  });
});
