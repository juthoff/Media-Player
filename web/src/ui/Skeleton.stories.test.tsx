/**
 * Tests for `Skeleton.stories`, the Storybook stories of the loading
 * skeletons, rendered outside Storybook through `composeStories` (#1311).
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story draws its own skeleton, hidden: per story, the number of
 *    `.skeleton` elements (one), its `skeleton--{billboard,row,grid,detail}`
 *    class, and its `aria-hidden` (`true`).
 * 3. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 * 4. `PortraitRow` draws the row skeleton in the portrait shape of the
 *    library rows (#117): its root's `skeleton--row` and `skeleton--portrait`
 *    classes (both present).
 *
 * Out of scope: the skeletons' shapes (`Skeleton.test.tsx`), the shimmer
 * (checked by eye), and the Storybook UI and its addons, which run in the
 * Storybook dev server rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./Skeleton.stories";

/** Every story of `Skeleton.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["Billboard", "Detail", "Grid", "PortraitRow", "Row"];

/** The class each story's skeleton root is specified to carry. */
const ROOT_CLASS: Record<string, string> = {
  Billboard: "skeleton--billboard",
  Row: "skeleton--row",
  PortraitRow: "skeleton--row",
  Grid: "skeleton--grid",
  Detail: "skeleton--detail",
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("Skeleton stories", () => {
  it("declares exactly Billboard, Detail, Grid, PortraitRow and Row", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("draws each story's own skeleton, hidden from assistive technology", () => {
    // Asserts: per story, the count of .skeleton, its own class and its aria-hidden.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      const roots = container.querySelectorAll(".skeleton");
      expect(roots.length, name).toBe(1);
      const root = roots[0] as HTMLElement;
      expect(root.classList.contains(ROOT_CLASS[name] ?? name), name).toBe(
        true,
      );
      expect(root.getAttribute("aria-hidden"), name).toBe("true");

      cleanup();
    }
  });

  it("draws PortraitRow as a portrait row skeleton", () => {
    // Asserts: the PortraitRow story's root skeleton--row and skeleton--portrait classes.
    const Story = (composed as Record<string, typeof composed.Row | undefined>)
      .PortraitRow;
    expect(Story, "PortraitRow story").toBeDefined();
    if (Story === undefined) return;
    const { container } = render(<Story />);

    const root = container.querySelector(".skeleton");
    expect(root?.classList.contains("skeleton--row")).toBe(true);
    expect(root?.classList.contains("skeleton--portrait")).toBe(true);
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
