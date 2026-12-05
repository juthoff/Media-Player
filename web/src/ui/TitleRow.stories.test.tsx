/**
 * Tests for `TitleRow.stories`, the Storybook stories of the title row,
 * rendered outside Storybook through `composeStories` (#1304).
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders one row named by its heading: per story, the number
 *    of `region`s, and the region found by the `textContent` of its level-2
 *    heading as its name being that same region.
 * 3. Each story shows its number of cards: per story, the number of
 *    `article.title-card` elements (`ShortRow` 3, `LongRow` 14,
 *    `ScrolledToMiddle` 14).
 * 4. Every image a story shows is fixture data: per story, each `<img>`'s
 *    `src` starts with `data:`.
 * 5. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: the row's behaviour (`TitleRow.test.tsx`), the scroll
 * position `ScrolledToMiddle` reaches (jsdom has no layout), and the
 * Storybook UI and its addons, which run in the Storybook dev server rather
 * than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./TitleRow.stories";

/** Every story of `TitleRow.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["LongRow", "ScrolledToMiddle", "ShortRow"];

/** How many cards each story is specified to show. */
const EXPECTED_CARDS: Record<string, number> = {
  ShortRow: 3,
  LongRow: 14,
  ScrolledToMiddle: 14,
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("TitleRow stories", () => {
  it("declares exactly LongRow, ScrolledToMiddle and ShortRow", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders one region named by its heading in every story", () => {
    // Asserts: per story, the region count; the region named by its h2's text is that region.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      const regions = screen.queryAllByRole("region");
      expect(regions.length, name).toBe(1);
      const region = regions[0] as HTMLElement;
      const heading = within(region).getByRole("heading", { level: 2 });
      expect(
        screen.getByRole("region", { name: String(heading.textContent) }),
        name,
      ).toBe(region);

      cleanup();
    }
  });

  it("renders 3 cards in ShortRow and 14 in LongRow and ScrolledToMiddle", () => {
    // Asserts: per story, the count of article.title-card.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      expect(
        container.querySelectorAll("article.title-card").length,
        name,
      ).toBe(EXPECTED_CARDS[name]);

      cleanup();
    }
  });

  it("loads every story image from a data: URL", () => {
    // Asserts: per story, each img src starts with data:.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      for (const image of Array.from(container.querySelectorAll("img"))) {
        expect(image.getAttribute("src") ?? "", name).toMatch(/^data:/);
      }

      cleanup();
    }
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
