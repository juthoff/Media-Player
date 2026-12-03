/**
 * Tests for `IsolatedText.stories`, the Storybook stories of the isolated
 * text span, rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders one non-empty isolate: per story, the number of
 *    `<bdi dir="auto">` elements and the `<bdi>`'s `textContent` length.
 * 3. `RtlNameBesideCode` shows text outside its isolate: the container's
 *    `textContent` length against the `<bdi>`'s.
 * 4. `StackedMarks` stacks U+0350 combining marks: the `<bdi>`'s
 *    `textContent` contains U+0350.
 * 5. `TrailingMarkBeforeDigits` puts U+06DD before a digit: the `<bdi>`'s
 *    `textContent` matches U+06DD followed by a digit.
 * 6. `EscapedRtlPath` shows the escaped token, not the override: the
 *    `<bdi>`'s `textContent` contains the literal backslash-`u{202E}` and no
 *    U+202E.
 * 7. `MarkupAsText` shows markup as text: the number of `<b>` elements and
 *    the `<bdi>`'s `textContent` containing `<`.
 * 8. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: the exact fixture strings (`IsolatedText.test.tsx` pins the
 * rendering of each case), and the Storybook UI and its addons, which run in
 * the Storybook dev server rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./IsolatedText.stories";

/** Every story of `IsolatedText.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "EscapedRtlPath",
  "MarkupAsText",
  "PlainName",
  "RtlNameBesideCode",
  "StackedMarks",
  "TrailingMarkBeforeDigits",
];

/** U+0350 COMBINING RIGHT ARROWHEAD ABOVE, the mark `StackedMarks` stacks. */
const COMBINING_MARK = String.fromCodePoint(0x0350);

/** U+06DD ARABIC END OF AYAH followed by an ASCII digit, as `TrailingMarkBeforeDigits` ends. */
const END_OF_AYAH_BEFORE_DIGIT = new RegExp(
  String.fromCodePoint(0x06dd) + "[0-9]",
);

/** U+202E RIGHT-TO-LEFT OVERRIDE, which no story may render. */
const RIGHT_TO_LEFT_OVERRIDE = String.fromCodePoint(0x202e);

/**
 * The six characters backslash, `u`, `{202E}`: the escaped spelling of an
 * RLO, assembled so the source never holds an escape a tool could decode.
 */
const ESCAPED_RLO_TOKEN = "\\" + "u{202E}";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the single `<bdi dir="auto">` inside `container`, failing the test
 * when there is not exactly one.
 *
 * @param container - The element a render returned.
 * @returns The one isolate.
 */
function onlyIsolate(container: HTMLElement): HTMLElement {
  const isolates = container.querySelectorAll('bdi[dir="auto"]');
  expect(isolates.length).toBe(1);
  return isolates[0] as HTMLElement;
}

describe("IsolatedText stories", () => {
  it("declares exactly EscapedRtlPath, MarkupAsText, PlainName, RtlNameBesideCode, StackedMarks and TrailingMarkBeforeDigits", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders every story as exactly one non-empty isolate", () => {
    // Asserts: per story, count of bdi[dir=auto] and its textContent length.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      expect(onlyIsolate(container).textContent?.length, name).toBeGreaterThan(
        0,
      );

      cleanup();
    }
  });

  it("renders RtlNameBesideCode with text outside the isolate", () => {
    // Asserts: container textContent length exceeds the bdi's.
    const { container } = render(<composed.RtlNameBesideCode />);

    const inside = onlyIsolate(container).textContent ?? "";
    expect(container.textContent?.length ?? 0).toBeGreaterThan(inside.length);
  });

  it("renders StackedMarks with combining marks inside the isolate", () => {
    // Asserts: bdi textContent contains U+0350.
    const { container } = render(<composed.StackedMarks />);

    expect(onlyIsolate(container).textContent).toContain(COMBINING_MARK);
  });

  it("renders TrailingMarkBeforeDigits with an end-of-ayah mark before a digit", () => {
    // Asserts: bdi textContent matches U+06DD followed by a digit.
    const { container } = render(<composed.TrailingMarkBeforeDigits />);

    expect(onlyIsolate(container).textContent).toMatch(
      END_OF_AYAH_BEFORE_DIGIT,
    );
  });

  it("renders EscapedRtlPath with the escaped token and no override character", () => {
    // Asserts: bdi textContent contains the literal token and no U+202E.
    const { container } = render(<composed.EscapedRtlPath />);

    const text = onlyIsolate(container).textContent;
    expect(text).toContain(ESCAPED_RLO_TOKEN);
    expect(text).not.toContain(RIGHT_TO_LEFT_OVERRIDE);
  });

  it("renders MarkupAsText with the markup shown as text", () => {
    // Asserts: count of <b> elements, bdi textContent contains "<".
    const { container } = render(<composed.MarkupAsText />);

    expect(container.querySelectorAll("b").length).toBe(0);
    expect(onlyIsolate(container).textContent).toContain("<");
  });

  it("persists nothing to web storage when any story renders", () => {
    // Asserts: per story, localStorage.length and sessionStorage.length.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
