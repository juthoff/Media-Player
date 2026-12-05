/**
 * Tests for `HomePage.stories`, the Storybook stories of the home page,
 * rendered outside Storybook through `composeStories` (#1305). Each story
 * wraps the page in a `LibraryProvider` over a fake client, so the library
 * loads asynchronously and every check waits for it.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. `FullLibrary` shows every kind of row: the regions named `Continue
 *    watching`, `Movies` and `Series`, and the number of genre rows
 *    (`section.title-row` regions with any other heading), at least one.
 * 3. `NoContinueWatching` has no Continue watching row but has the rest: the
 *    number of regions named `Continue watching` (zero) and the region named
 *    `Movies`.
 * 4. `EmptyLibrary` says so: the text `Your library is empty.`.
 * 5. Every image a story shows is fixture data: per story, once loaded, each
 *    `<img>`'s `src` starts with `data:`.
 * 6. Rendering any story persists nothing: per story, once loaded,
 *    `localStorage.length` and `sessionStorage.length`.
 *
 * Out of scope: the page's behaviour (`HomePage.test.tsx`), and the Storybook
 * UI and its addons, which run in the Storybook dev server rather than under
 * Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./HomePage.stories";

/** Every story of `HomePage.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["EmptyLibrary", "FullLibrary", "NoContinueWatching"];

/** The row headings that are not genres. */
const FIXED_ROWS = new Set(["Continue watching", "Movies", "Series"]);

/** Each story and the text that shows once its library has loaded. */
const LOADED_TEXT: Record<string, string> = {
  FullLibrary: "Movies",
  NoContinueWatching: "Movies",
  EmptyLibrary: "Your library is empty.",
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("HomePage stories", () => {
  it("declares exactly EmptyLibrary, FullLibrary and NoContinueWatching", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("shows continue watching, a genre, movies and series in FullLibrary", async () => {
    // Asserts: the regions named Continue watching, Movies and Series; the count of genre rows.
    const { container } = render(<composed.FullLibrary />);

    await screen.findByRole("region", { name: "Movies" });
    expect(
      screen.getByRole("region", { name: "Continue watching" }),
    ).not.toBeNull();
    expect(screen.getByRole("region", { name: "Series" })).not.toBeNull();
    const genreRows = Array.from(
      container.querySelectorAll("section.title-row"),
    ).filter(
      (row) => !FIXED_ROWS.has(row.querySelector("h2")?.textContent ?? ""),
    );
    expect(genreRows.length).toBeGreaterThan(0);
  });

  it("shows movies but no continue watching in NoContinueWatching", async () => {
    // Asserts: the region named Movies; the count of regions named Continue watching.
    render(<composed.NoContinueWatching />);

    expect(
      await screen.findByRole("region", { name: "Movies" }),
    ).not.toBeNull();
    expect(
      screen.queryAllByRole("region", { name: "Continue watching" }).length,
    ).toBe(0);
  });

  it("says the library is empty in EmptyLibrary", async () => {
    // Asserts: the text Your library is empty.
    render(<composed.EmptyLibrary />);

    expect(
      (await screen.findByText("Your library is empty.")).textContent,
    ).toBe("Your library is empty.");
  });

  it("loads every story image from a data: URL and persists nothing", async () => {
    // Asserts: per story, once loaded, each img src starts with data:; localStorage.length and sessionStorage.length.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);
      await screen.findAllByText(LOADED_TEXT[name] ?? name);

      for (const image of Array.from(container.querySelectorAll("img"))) {
        expect(image.getAttribute("src") ?? "", name).toMatch(/^data:/);
      }
      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
