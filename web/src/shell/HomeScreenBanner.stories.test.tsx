/**
 * Tests for `HomeScreenBanner.stories`, the Storybook story of the Add to
 * Home Screen banner (#1298), rendered outside Storybook through
 * `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. `BelowTopBar` shows the banner under the top bar: the `complementary`
 *    landmark named `Add to Home Screen`, the button named `Dismiss`, the
 *    one `navigation` landmark named `Primary`, and that the banner follows
 *    the bar's `<header>` in document order.
 * 3. Rendering any story persists nothing, a click on Dismiss included:
 *    per story, `localStorage.length` and `sessionStorage.length`.
 *
 * Out of scope: the banner's behaviour (`HomeScreenBanner.test.tsx`), and
 * the Storybook UI and its addons, which run in the Storybook dev server
 * rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./HomeScreenBanner.stories";

/** Every story of `HomeScreenBanner.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["BelowTopBar"];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("HomeScreenBanner stories", () => {
  it("declares exactly BelowTopBar", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders BelowTopBar with the banner after the top bar", () => {
    // Asserts: the complementary landmark named Add to Home Screen; the Dismiss button; one nav named Primary; the banner after the header in document order.
    const { container } = render(<composed.BelowTopBar />);

    const banner = screen.getByRole("complementary", {
      name: "Add to Home Screen",
    });
    expect(screen.getByRole("button", { name: "Dismiss" })).not.toBeNull();
    expect(screen.getAllByRole("navigation", { name: "Primary" }).length).toBe(
      1,
    );
    const header = container.querySelector("header");
    expect(header).not.toBeNull();
    expect(
      (header as HTMLElement).compareDocumentPosition(banner) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).not.toBe(0);
  });

  it("persists nothing to web storage when any story renders or is dismissed", () => {
    // Asserts: per story, localStorage.length and sessionStorage.length after a click on Dismiss.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);
      fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));

      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);

      cleanup();
    }
  });
});
