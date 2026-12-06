/**
 * Tests for `TitleDetail.stories`, the Storybook stories of a title's detail,
 * rendered outside Storybook through `composeStories` (#1306). Each story
 * wraps the detail in its own `LibraryProvider` over a fake client, so the
 * title loads asynchronously and every check waits for the dialog.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders one detail: per story, the number of `dialog`s
 *    (one).
 * 3. `MovieStarted` offers Start over: the link named `Start over`.
 * 4. `SeasonWithTitle` isolates its season's title in the picker: an option
 *    of the select labelled `Season` whose text holds U+2068 FIRST STRONG
 *    ISOLATE.
 * 5. `AbsoluteNumbered` shows an episode's absolute number: the number of
 *    `.detail__absolute` elements (at least one).
 * 6. `Loading` draws the detail's skeleton, since its title never answers:
 *    the number of `.skeleton--detail` elements (one).
 * 7. `NotFound` says the title is not in the library: the text `This title is
 *    not in the library.`.
 * 8. Every image a story shows is fixture data: per story, once its dialog
 *    is there and the listings have settled, each `<img>`'s `src` starts with
 *    `data:`.
 * 9. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 * 10. `SeriesFinishedEpisodes` shows finished episodes full and plays the
 *    next one (#1387): the primary link named `Play S1:E4`, and the play links
 *    of episodes 1 to 3 each holding `100% watched`.
 *
 * Out of scope: the detail's behaviour (`TitleDetail.test.tsx`), and the
 * Storybook UI and its addons, which run in the Storybook dev server rather
 * than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./TitleDetail.stories";

/** Every story of `TitleDetail.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "AbsoluteNumbered",
  "Loading",
  "MovieStarted",
  "MovieUnstarted",
  "NotFound",
  "SeasonWithTitle",
  "SeriesFinishedEpisodes",
  "SeriesSeveralSeasons",
];

/** U+2068 FIRST STRONG ISOLATE, written by code point so no tool re-encodes it. */
const FSI = String.fromCodePoint(0x2068);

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

describe("TitleDetail stories", () => {
  it("declares exactly the eight stories of the detail's states", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders one dialog in every story", async () => {
    // Asserts: per story, the dialog count.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      expect((await screen.findAllByRole("dialog")).length, name).toBe(1);

      cleanup();
    }
  });

  it("offers Start over in MovieStarted", async () => {
    // Asserts: the link named Start over.
    render(<composed.MovieStarted />);

    expect(
      await screen.findByRole("link", { name: "Start over" }),
    ).not.toBeNull();
  });

  it("isolates the season's title in SeasonWithTitle's picker", async () => {
    // Asserts: an option of the Season select whose text holds U+2068.
    render(<composed.SeasonWithTitle />);

    const select = await screen.findByLabelText<HTMLSelectElement>("Season");
    expect(
      Array.from(select.options).some((option) => option.text.includes(FSI)),
    ).toBe(true);
  });

  it("shows an absolute number in AbsoluteNumbered", async () => {
    // Asserts: the count of .detail__absolute elements.
    render(<composed.AbsoluteNumbered />);

    await screen.findByLabelText("Season");
    expect(
      document.querySelectorAll(".detail__absolute").length,
    ).toBeGreaterThanOrEqual(1);
  });

  it("draws the detail's skeleton in Loading", async () => {
    // Asserts: the count of .skeleton--detail elements.
    render(<composed.Loading />);

    const dialog = await screen.findByRole("dialog");
    expect(dialog.querySelectorAll(".skeleton--detail").length).toBe(1);
  });

  it("says the title is not in the library in NotFound", async () => {
    // Asserts: the dialog's not-in-the-library text.
    render(<composed.NotFound />);

    const dialog = await screen.findByRole("dialog", {
      name: "Title not found",
    });
    expect(
      within(dialog).getByText("This title is not in the library.").textContent,
    ).toBe("This title is not in the library.");
  });

  it("shows finished episodes full and plays the next in SeriesFinishedEpisodes", async () => {
    // Asserts: the primary link named Play S1:E4; the play links of S1:E1–E3 each holding 100% watched.
    render(<composed.SeriesFinishedEpisodes />);

    expect(
      await screen.findByRole("link", { name: "Play S1:E4" }),
    ).not.toBeNull();
    for (const episode of [1, 2, 3]) {
      const link = document.querySelector(
        `a[href="#/play/episode/e-1-${episode}"]`,
      );
      expect(link?.textContent, `E${episode}`).toContain("100% watched");
    }
  });

  it("loads every story image from a data: URL and persists nothing", async () => {
    // Asserts: per story, once settled, each img src starts with data:; localStorage.length and sessionStorage.length.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);
      await screen.findByRole("dialog");
      if (name !== "Loading") {
        // Settled: the title has answered and its skeleton is gone.
        await waitFor(() =>
          expect(document.querySelector(".skeleton--detail"), name).toBeNull(),
        );
      }
      await flush();

      for (const image of Array.from(document.querySelectorAll("img"))) {
        expect(image.getAttribute("src") ?? "", name).toMatch(/^data:/);
      }
      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
