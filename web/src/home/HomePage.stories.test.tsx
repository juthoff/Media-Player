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
 *    watching`, `Recently added`, `Movies` and `Series`, and the number of
 *    genre rows
 *    (`section.title-row` regions with any other heading), at least one.
 * 3. `NoContinueWatching` has no Continue watching row but has the rest: the
 *    number of regions named `Continue watching` (zero) and the region named
 *    `Movies`.
 * 4. `EmptyLibrary` says so: the text `Your library is empty.`.
 * 5. `Loading` draws the page's skeleton, since its listings never answer
 *    (#1311): the number of `.skeleton--billboard` elements (one) and the
 *    `status` role's text.
 * 6. `Error` shows the error notice with a retry (#1311): the `alert` role's
 *    text containing `The library could not be loaded.` and the button named
 *    `Try again` inside it.
 * 7. Every image a story shows is fixture data: per story, once settled
 *    (loaded, failed, or still loading for `Loading`), each `<img>`'s `src`
 *    starts with `data:`.
 * 8. Rendering any story persists nothing: per story, once settled,
 *    `localStorage.length` and `sessionStorage.length`.
 * 9. `FullLibrary`'s Continue watching shows its series once, at the newer
 *    of the two episodes the fixture lists (#54): the text of the row's links
 *    whose name ends `% watched` (the series card first, `S8:E1 Inspector
 *    Morse`, then the movie), and the `href` of the row's link named
 *    `More info about Inspector Morse` (the series' title route).
 *
 * Out of scope: the page's behaviour (`HomePage.test.tsx`), and the Storybook
 * UI and its addons, which run in the Storybook dev server rather than under
 * Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { routeHash } from "../route";
import * as stories from "./HomePage.stories";

/** Every story of `HomePage.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "EmptyLibrary",
  "Error",
  "FullLibrary",
  "Loading",
  "NoContinueWatching",
];

/** The row headings that are not genres. */
const FIXED_ROWS = new Set([
  "Continue watching",
  "Recently added",
  "Movies",
  "Series",
]);

/** Each story and the text that shows once it has settled: loaded, failed, or still loading. */
const LOADED_TEXT: Record<string, string> = {
  FullLibrary: "Movies",
  NoContinueWatching: "Movies",
  EmptyLibrary: "Your library is empty.",
  Loading: "Loading the library…",
  Error: "The library could not be loaded.",
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("HomePage stories", () => {
  it("declares exactly EmptyLibrary, Error, FullLibrary, Loading and NoContinueWatching", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("shows continue watching, recently added, a genre, movies and series in FullLibrary", async () => {
    // Asserts: the regions named Continue watching, Recently added, Movies and Series; the count of genre rows.
    const { container } = render(<composed.FullLibrary />);

    await screen.findByRole("region", { name: "Movies" });
    expect(
      screen.getByRole("region", { name: "Continue watching" }),
    ).not.toBeNull();
    expect(
      screen.getByRole("region", { name: "Recently added" }),
    ).not.toBeNull();
    expect(screen.getByRole("region", { name: "Series" })).not.toBeNull();
    const genreRows = Array.from(
      container.querySelectorAll("section.title-row"),
    ).filter(
      (row) => !FIXED_ROWS.has(row.querySelector("h2")?.textContent ?? ""),
    );
    expect(genreRows.length).toBeGreaterThan(0);
  });

  it("shows the series in progress once, at its newer episode, in FullLibrary", async () => {
    // Asserts: the text of the Continue watching links named "…% watched"; the href of its More info about Inspector Morse link.
    render(<composed.FullLibrary />);

    const row = await screen.findByRole("region", {
      name: "Continue watching",
    });
    expect(
      within(row)
        .getAllByRole("link", { name: /% watched$/ })
        .map((link) => link.textContent),
    ).toEqual([
      "S8:E1 Inspector Morse, 32% watched",
      "Night and the City, 69% watched",
    ]);
    expect(
      within(row)
        .getByRole("link", { name: "More info about Inspector Morse" })
        .getAttribute("href"),
    ).toBe(routeHash({ page: "title", type: "series", id: "s-1" }));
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

  it("draws the billboard's skeleton in Loading", async () => {
    // Asserts: count of .skeleton--billboard; the status's text.
    const { container } = render(<composed.Loading />);

    expect(container.querySelectorAll(".skeleton--billboard").length).toBe(1);
    // The gate lets the text in a frame after the empty status is drawn (#1321).
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(
        "Loading the library…",
      ),
    );
  });

  it("shows the error notice with Try again in Error", async () => {
    // Asserts: the alert's text; the Try again button inside it.
    render(<composed.Error />);

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("The library could not be loaded.");
    expect(
      within(alert).getByRole("button", { name: "Try again" }),
    ).not.toBeNull();
  });

  it("loads every story image from a data: URL and persists nothing", async () => {
    // Asserts: per story, once settled, each img src starts with data:; localStorage.length and sessionStorage.length.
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
