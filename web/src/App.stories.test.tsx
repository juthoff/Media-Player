/**
 * Tests for `App.stories`, the Storybook stories of the application shell,
 * rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares stories: the number of composed stories.
 * 2. Every story renders the shell: for each composed story, the
 *    `textContent` of its level-1 heading.
 *
 * Out of scope: the Storybook UI and its addons (a11y panel) — they run in
 * the Storybook dev server, not under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./App.stories";

/** Every story in `App.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

describe("App stories", () => {
  it("declares at least one story", () => {
    // Asserts: the number of composed stories.
    expect(Object.keys(composed).length).toBeGreaterThan(0);
  });

  it("renders a level-1 heading reading Media Player in every story", () => {
    // Asserts: per story, the level-1 heading's textContent.
    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);

      const heading = screen.getByRole("heading", { level: 1 });
      expect(heading.textContent, name).toBe("Media Player");

      cleanup();
    }
  });
});
