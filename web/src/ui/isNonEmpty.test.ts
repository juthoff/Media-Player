/**
 * Tests for `isNonEmpty`, the one test of whether an optional text field of a
 * server answer holds text, shared by the player's menus, the billboard's
 * pick and the detail's episode list.
 *
 * Scenarios and the attributes each one checks:
 * 1. A string with anything in it is text, whitespace included: the return
 *    (true) for `en`, a sentence and a single space.
 * 2. An empty or absent value is not: the return (false) for "", null and
 *    undefined.
 *
 * Out of scope: what each caller does with the answer (`languageMatch.test.ts`,
 * `pickBillboard.test.ts`, `../detail/TitleDetail.test.tsx`). The function is pure.
 */
import { describe, expect, it } from "vitest";

import { isNonEmpty } from "./isNonEmpty";

describe("isNonEmpty", () => {
  it.each([
    { label: "a language tag", value: "en" },
    { label: "a sentence", value: "A heist goes wrong." },
    { label: "a single space", value: " " },
  ])("is true for $label", ({ value }) => {
    // Asserts: the return is true.
    expect(isNonEmpty(value)).toBe(true);
  });

  it.each([
    { label: "an empty string", value: "" },
    { label: "null", value: null },
    { label: "undefined", value: undefined },
  ])("is false for $label", ({ value }) => {
    // Asserts: the return is false.
    expect(isNonEmpty(value)).toBe(false);
  });
});
