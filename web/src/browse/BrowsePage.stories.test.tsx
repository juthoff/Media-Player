/**
 * Tests for `BrowsePage.stories`, the Storybook stories of the Movies and
 * Series pages, rendered outside Storybook through `composeStories` (#1307).
 * Each story wraps the page in a `LibraryProvider` over a fake client, so the
 * library loads asynchronously and every check waits for it.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story shows a browse page: per story, the level-1 heading's text
 *    (`Movies` or `Series`).
 * 3. `Movies` shows the movies' grid: the list named `Movies` and its number
 *    of direct `li`s (at least one), and the heading `Movies`.
 * 4. `Series` shows the series' grid: the list named `Series` and its number
 *    of direct `li`s (at least one), and the heading `Series`.
 * 5. `FilteredByGenre` starts on a genre that narrows its grid: the `value`
 *    of the combobox named `Genre` (not `""`), and its grid's number of
 *    direct `li`s (at least one, and fewer than the unfiltered story of the
 *    same kind shows).
 * 6. `Loading` draws the grid's skeleton, since its listings never answer:
 *    the number of `.skeleton--grid` elements (one) and the `status` role's
 *    text.
 * 7. `Empty` says there is nothing of its kind: the `.notice--info`'s
 *    `p.notice__title` text (`No movies yet.` or `No series yet.`).
 * 8. Every image a story shows is fixture data: per story, once settled
 *    (loaded, or still loading for `Loading`), each `<img>`'s `src` starts
 *    with `data:`.
 * 9. Rendering any story persists nothing: per story, once settled,
 *    `localStorage.length` and `sessionStorage.length`.
 *
 * Out of scope: the page's behaviour (`BrowsePage.test.tsx`), and the
 * Storybook UI and its addons, which run in the Storybook dev server rather
 * than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./BrowsePage.stories";

/** Every story of `BrowsePage.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "Empty",
  "FilteredByGenre",
  "Loading",
  "Movies",
  "Series",
];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/** Lets pending promise callbacks and the renders they cause run. */
async function flush(): Promise<void> {
  await act(async () => {
    await new Promise((settle) => setTimeout(settle, 0));
  });
}

/**
 * Waits until a story's library has answered: its grid skeleton is gone.
 *
 * @param name - The story's name, for the failure message.
 */
async function settled(name: string): Promise<void> {
  await waitFor(() =>
    expect(document.querySelector(".skeleton--grid"), name).toBeNull(),
  );
  await flush();
}

/**
 * The number of direct items of a grid.
 *
 * @param list - The grid's list element.
 * @returns How many `li` children it has.
 */
function itemCount(list: HTMLElement): number {
  return Array.from(list.children).filter((child) => child.tagName === "LI")
    .length;
}

/**
 * The page's level-1 heading text.
 *
 * @returns The text, or an empty string without one.
 */
function pageHeading(): string {
  return screen.getByRole("heading", { level: 1 }).textContent ?? "";
}

describe("BrowsePage stories", () => {
  it("declares exactly Empty, FilteredByGenre, Loading, Movies and Series", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("shows a Movies or Series heading in every story", () => {
    // Asserts: per story, the level-1 heading's text.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      expect(["Movies", "Series"], name).toContain(pageHeading());

      cleanup();
    }
  });

  it("shows the movies' grid in Movies", async () => {
    // Asserts: the list named Movies and its direct li count; the h1 text.
    render(<composed.Movies />);

    const list = await screen.findByRole("list", { name: "Movies" });
    expect(itemCount(list)).toBeGreaterThan(0);
    expect(pageHeading()).toBe("Movies");
  });

  it("shows the series' grid in Series", async () => {
    // Asserts: the list named Series and its direct li count; the h1 text.
    render(<composed.Series />);

    const list = await screen.findByRole("list", { name: "Series" });
    expect(itemCount(list)).toBeGreaterThan(0);
    expect(pageHeading()).toBe("Series");
  });

  it("starts FilteredByGenre on a genre that narrows its grid", async () => {
    // Asserts: the Genre combobox's value; the grid's direct li count against the unfiltered story of the same kind.
    render(<composed.FilteredByGenre />);
    const kind = pageHeading();
    const select = await screen.findByRole<HTMLSelectElement>("combobox", {
      name: "Genre",
    });
    expect(select.value).not.toBe("");
    const filtered = itemCount(screen.getByRole("list", { name: kind }));
    cleanup();

    const Unfiltered = kind === "Series" ? composed.Series : composed.Movies;
    render(<Unfiltered />);
    const all = itemCount(await screen.findByRole("list", { name: kind }));

    expect(filtered).toBeGreaterThan(0);
    expect(filtered).toBeLessThan(all);
  });

  it("draws the grid's skeleton in Loading", async () => {
    // Asserts: count of .skeleton--grid; the status's text.
    const { container } = render(<composed.Loading />);

    expect(container.querySelectorAll(".skeleton--grid").length).toBe(1);
    // The gate lets the text in a frame after the empty status is drawn (#1321).
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(
        "Loading the library…",
      ),
    );
  });

  it("says there is nothing of its kind in Empty", async () => {
    // Asserts: the .notice--info's p.notice__title text.
    const { container } = render(<composed.Empty />);

    await waitFor(() =>
      expect(container.querySelector(".notice--info")).not.toBeNull(),
    );
    expect(
      container.querySelector(".notice--info p.notice__title")?.textContent,
    ).toMatch(/^No (movies|series) yet\.$/);
  });

  it("loads every story image from a data: URL and persists nothing", async () => {
    // Asserts: per story, once settled, each img src starts with data:; localStorage.length and sessionStorage.length.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);
      if (name === "Loading") {
        await flush();
      } else {
        await settled(name);
      }

      for (const image of Array.from(document.querySelectorAll("img"))) {
        expect(image.getAttribute("src") ?? "", name).toMatch(/^data:/);
      }
      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
