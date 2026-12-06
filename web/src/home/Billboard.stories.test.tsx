/**
 * Tests for `Billboard.stories`, the Storybook stories of the home page's
 * billboard, rendered outside Storybook through `composeStories` (#1305).
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders one billboard named by its title: per story, the
 *    number of `region`s, and the region found by the `textContent` of its
 *    level-2 heading as its name being that same region.
 * 3. `WithoutImage` draws the placeholder: the number of `<img>` elements
 *    (zero) and of `.billboard__placeholder` elements (one).
 * 4. Every image a story shows is fixture data: per story, each `<img>`'s
 *    `src` starts with `data:`.
 * 5. Rendering any story persists nothing: per story,
 *    `localStorage.length` and `sessionStorage.length`.
 * 6. `ResumedSeries` resumes its episode in progress (#1328): the `href` of
 *    the link named `Resume S1:E1`.
 * 7. `ResumedMovie` resumes its movie in progress (#1398): the `href` of the
 *    link named `Resume from 31:20`.
 *
 * Out of scope: the billboard's behaviour (`Billboard.test.tsx`), and the
 * Storybook UI and its addons, which run in the Storybook dev server rather
 * than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./Billboard.stories";

/** Every story of `Billboard.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "LongRtlTitle",
  "Movie",
  "ResumedMovie",
  "ResumedSeries",
  "Series",
  "WithoutImage",
];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("Billboard stories", () => {
  it("declares exactly LongRtlTitle, Movie, ResumedMovie, ResumedSeries, Series and WithoutImage", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders one billboard named by its title in every story", () => {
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

  it("draws the placeholder in WithoutImage", () => {
    // Asserts: img count; .billboard__placeholder count.
    const { container } = render(<composed.WithoutImage />);

    expect(container.querySelectorAll("img").length).toBe(0);
    expect(container.querySelectorAll(".billboard__placeholder").length).toBe(
      1,
    );
  });

  it("resumes the episode in progress in ResumedSeries", async () => {
    // Asserts: the href of the link named Resume S1:E1 once the fixture detail answered.
    render(<composed.ResumedSeries />);

    const resume = await screen.findByRole("link", { name: "Resume S1:E1" });
    expect(resume.getAttribute("href")).toBe(
      "#/play/episode/s-1-e-1?start=resume",
    );
  });

  it("resumes the movie in progress in ResumedMovie", async () => {
    // Asserts: the href of the link named Resume from 31:20 once the fixture detail answered.
    render(<composed.ResumedMovie />);

    const resume = await screen.findByRole("link", {
      name: "Resume from 31:20",
    });
    expect(resume.getAttribute("href")).toBe("#/play/movie/m-1?start=resume");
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
