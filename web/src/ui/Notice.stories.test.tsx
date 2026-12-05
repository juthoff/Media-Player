/**
 * Tests for `Notice.stories`, the Storybook stories of the themed notice,
 * rendered outside Storybook through `composeStories` (#1311).
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story draws one notice of its tone: per story, the number of
 *    `.notice` elements (one) and its `notice--info` or `notice--error`
 *    class (`Info` info, `Error` and `ErrorWithAction` error).
 * 3. Only the error stories are alerts: per story, the number of `alert`
 *    roles (`Info` 0, `Error` 1, `ErrorWithAction` 1).
 * 4. Only `ErrorWithAction` offers an action: per story, the number of
 *    `button` roles (`ErrorWithAction` 1, the others 0).
 * 5. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: the notice's behaviour (`Notice.test.tsx`), and the Storybook
 * UI and its addons, which run in the Storybook dev server rather than under
 * Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./Notice.stories";

/** Every story of `Notice.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = ["Error", "ErrorWithAction", "Info"];

/** What each story is specified to show: its tone class, alerts and buttons. */
const EXPECTED: Record<
  string,
  { toneClass: string; alerts: number; buttons: number }
> = {
  Info: { toneClass: "notice--info", alerts: 0, buttons: 0 },
  Error: { toneClass: "notice--error", alerts: 1, buttons: 0 },
  ErrorWithAction: { toneClass: "notice--error", alerts: 1, buttons: 1 },
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("Notice stories", () => {
  it("declares exactly Error, ErrorWithAction and Info", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("draws one notice of each story's tone, with its alerts and buttons", () => {
    // Asserts: per story, the .notice count, its tone class, the alert count and the button count.
    for (const [name, Story] of Object.entries(composed)) {
      const expected = EXPECTED[name];
      expect(expected, name).toBeDefined();
      const { container } = render(<Story />);

      const notices = container.querySelectorAll(".notice");
      expect(notices.length, name).toBe(1);
      expect(
        (notices[0] as HTMLElement).classList.contains(
          String(expected?.toneClass),
        ),
        name,
      ).toBe(true);
      expect(screen.queryAllByRole("alert").length, name).toBe(
        expected?.alerts,
      );
      expect(screen.queryAllByRole("button").length, name).toBe(
        expected?.buttons,
      );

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
