/**
 * Tests for `TopBar.stories`, the Storybook stories of the top bar, rendered
 * outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders the primary navigation: per story, the number of
 *    `navigation` landmarks named `Primary`.
 * 3. `Transparent` is see-through and `Scrolled` is solid: the header's
 *    `topbar--solid` class in each.
 * 4. `SearchOpen` shows the search field with its query: the `value` of the
 *    searchbox named `Search titles`.
 * 5. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: the bar's behaviour (`TopBar.test.tsx`), and the Storybook UI
 * and its addons, which run in the Storybook dev server rather than under
 * Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./TopBar.stories";

/** Every story of `TopBar.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["Scrolled", "SearchOpen", "Transparent"];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the one `<header>` a story renders, failing the test otherwise.
 *
 * @param container - The element a render returned.
 * @returns The header.
 */
function onlyHeader(container: HTMLElement): HTMLElement {
  const headers = container.querySelectorAll("header");
  expect(headers.length).toBe(1);
  return headers[0] as HTMLElement;
}

describe("TopBar stories", () => {
  it("declares exactly Scrolled, SearchOpen and Transparent", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders one navigation landmark named Primary in every story", () => {
    // Asserts: per story, the count of navigation landmarks named Primary.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      expect(
        screen.queryAllByRole("navigation", { name: "Primary" }).length,
        name,
      ).toBe(1);

      cleanup();
    }
  });

  it("renders Transparent without topbar--solid", () => {
    // Asserts: the header's topbar--solid class.
    const { container } = render(<composed.Transparent />);

    expect(onlyHeader(container).classList.contains("topbar--solid")).toBe(
      false,
    );
  });

  it("renders Scrolled with topbar--solid", () => {
    // Asserts: the header's topbar--solid class.
    const { container } = render(<composed.Scrolled />);

    expect(onlyHeader(container).classList.contains("topbar--solid")).toBe(
      true,
    );
  });

  it("renders SearchOpen with the search field showing noir", () => {
    // Asserts: the searchbox's value.
    render(<composed.SearchOpen />);

    expect(
      screen.getByRole<HTMLInputElement>("searchbox", { name: "Search titles" })
        .value,
    ).toBe("noir");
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
