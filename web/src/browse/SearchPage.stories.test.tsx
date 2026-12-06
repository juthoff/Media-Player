/**
 * Tests for `SearchPage.stories`, the Storybook stories of the search page,
 * rendered outside Storybook through `composeStories` (#1307). Each story
 * wraps the page in a `LibraryProvider` over a fake client, so the library
 * loads asynchronously and every check waits for it.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story shows the search page: per story, the level-1 heading's
 *    text (`Search`).
 * 3. `Results` shows its matches: the list named `Results` and its number of
 *    direct `li`s (at least one), and the text of the one non-empty `status`
 *    role (the library's loading status stays mounted, empty), which counts
 *    them and quotes the query.
 * 4. `NoResults` says nothing matches: the `.notice--info`'s
 *    `p.notice__title` text (`No titles match.`), and the text of the one
 *    non-empty `status` role (`No titles match “Metropolis”.`, #1322).
 * 5. `EmptyQuery` asks for a query: the `.notice--info`'s `p.notice__title`
 *    text (`Search the library.`) and the number of lists (zero).
 * 6. Every image a story shows is fixture data: per story, once settled,
 *    each `<img>`'s `src` starts with `data:`.
 * 7. Rendering any story persists nothing: per story, once settled,
 *    `localStorage.length` and `sessionStorage.length`.
 *
 * Out of scope: the page's behaviour (`SearchPage.test.tsx`), and the
 * Storybook UI and its addons, which run in the Storybook dev server rather
 * than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./SearchPage.stories";

/** Every story of `SearchPage.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["EmptyQuery", "NoResults", "Results"];

/** Each notice story and the text that shows once it has settled. */
const SETTLED_TEXT: Record<string, string> = {
  NoResults: "No titles match.",
  EmptyQuery: "Search the library.",
};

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
 * Waits until a story's library has answered: its results, or its notice,
 * are there.
 *
 * @param name - The story's name.
 */
async function settled(name: string): Promise<void> {
  if (name === "Results") {
    await screen.findByRole("list", { name: "Results" });
  } else {
    await screen.findByText(SETTLED_TEXT[name] ?? name);
  }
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
 * The statuses that say something: the page's count status once it holds
 * its sentence, never the gate's emptied loading status.
 *
 * @returns The `status` roles whose `textContent` is not empty.
 */
function nonEmptyStatuses(): HTMLElement[] {
  return screen
    .getAllByRole("status")
    .filter((status) => status.textContent !== "");
}

describe("SearchPage stories", () => {
  it("declares exactly EmptyQuery, NoResults and Results", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("shows the Search heading in every story", () => {
    // Asserts: per story, the level-1 heading's text.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      expect(screen.getByRole("heading", { level: 1 }).textContent, name).toBe(
        "Search",
      );

      cleanup();
    }
  });

  it("shows the matches and their count in Results", async () => {
    // Asserts: the list named Results and its direct li count; the status's text.
    render(<composed.Results />);

    const list = await screen.findByRole("list", { name: "Results" });
    expect(itemCount(list)).toBeGreaterThan(0);
    // The gate's loading status stays mounted, empty, beside the count (#1321).
    const counts = await waitFor(() => {
      const spoken = nonEmptyStatuses();
      expect(spoken.length).toBe(1);
      return spoken;
    });
    expect(counts[0]?.textContent).toMatch(
      /^(1 title matches|\d+ titles match) “.+”\.$/,
    );
  });

  it("says no titles match in NoResults", async () => {
    // Asserts: the .notice--info's p.notice__title text; the one non-empty status's text.
    const { container } = render(<composed.NoResults />);

    await screen.findByText("No titles match.");
    expect(
      container.querySelector(".notice--info p.notice__title")?.textContent,
    ).toBe("No titles match.");
    await waitFor(() =>
      expect(nonEmptyStatuses().map((status) => status.textContent)).toEqual([
        "No titles match “Metropolis”.",
      ]),
    );
  });

  it("asks for a query in EmptyQuery", async () => {
    // Asserts: the .notice--info's p.notice__title text; count of lists.
    const { container } = render(<composed.EmptyQuery />);

    await settled("EmptyQuery");
    expect(
      container.querySelector(".notice--info p.notice__title")?.textContent,
    ).toBe("Search the library.");
    expect(screen.queryAllByRole("list").length).toBe(0);
  });

  it("loads every story image from a data: URL and persists nothing", async () => {
    // Asserts: per story, once settled, each img src starts with data:; localStorage.length and sessionStorage.length.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);
      await settled(name);

      for (const image of Array.from(document.querySelectorAll("img"))) {
        expect(image.getAttribute("src") ?? "", name).toMatch(/^data:/);
      }
      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
