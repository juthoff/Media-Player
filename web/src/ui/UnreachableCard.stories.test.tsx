/**
 * Tests for `UnreachableCard.stories`, rendered outside Storybook through
 * `composeStories` (#1588).
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected story: the names of the
 *    composed stories.
 * 2. The story shows the card on a bare auth page: the level-2 heading's
 *    text, the number of `button` roles (one), and the number of `main`
 *    landmarks (none).
 *
 * Out of scope: the card's behaviour (`UnreachableCard.test.tsx`).
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./UnreachableCard.stories";

/** Every story of `UnreachableCard.stories`, composed with its meta. */
const composed = composeStories(stories);

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

describe("UnreachableCard stories", () => {
  it("declares exactly Default", () => {
    // Asserts: the names of the composed stories.
    expect(Object.keys(composed)).toEqual(["Default"]);
  });

  it("shows the card on a bare auth page", () => {
    // Asserts: the level-2 heading's text; the button count; the main count.
    const { Default } = composed;
    render(<Default />);

    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "Could not reach the server",
    );
    expect(screen.getAllByRole("button").length).toBe(1);
    expect(screen.queryAllByRole("main").length).toBe(0);
  });
});
