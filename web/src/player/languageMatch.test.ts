/**
 * Tests for `languageMatch`, the pure rules that say how well a track's
 * language tag meets the viewer's remembered one, and name a tag in English.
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
 *
 * Out of scope: how a choice uses the rank (`subtitleChoice.test.ts`,
 * `audioChoice.test.ts`); both functions are pure, so there are no side
 * effects to check.
 */
import { describe, expect, it } from "vitest";

import { isNonEmpty, languageName, languageRank } from "./languageMatch";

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
