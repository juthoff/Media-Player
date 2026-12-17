/**
 * Tests for `PlayerOverlay.stories`, the Storybook stories of the player's
 * overlay (#1308), rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories are `Buffering`, `Episode`, `Hidden`, `PanelOpen`,
 *    `Paused` and `Visible`.
 * 2. `Visible` is a playing movie with its controls shown: the overlay's
 *    `player-overlay--hidden` class, the button named `Pause`, the level-2
 *    heading's text (no ` · ` separator), no group named
 *    `Audio & subtitles`, and no `.player-overlay__buffering` spinner (the
 *    meta does not buffer).
 * 3. `Hidden` is a playing movie with its controls hidden: the overlay's
 *    `player-overlay--hidden` class and the button named `Pause`.
 * 4. `Paused` shows its controls on a paused video: the overlay's
 *    `player-overlay--hidden` class and the button named `Play`.
 * 5. `PanelOpen` opens the panel with both track menus: the panel button's
 *    `aria-expanded`, the group named `Audio & subtitles`, and the comboboxes
 *    named `Subtitles` and `Audio` inside it.
 * 6. `Episode` heads the overlay with series, label and name: the level-2
 *    heading's text split on ` · ` (three non-empty parts) and the number of
 *    `bdi` elements in it.
 * 7. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 * 8. `Buffering` shows the spinner over hidden controls (#61): the overlay's
 *    `player-overlay--hidden` class and the number of
 *    `.player-overlay__buffering` elements.
 *
 * Out of scope: the look (checked by eye in the workshop), and the overlay's
 * behaviour (`PlayerOverlay.test.tsx`).
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./PlayerOverlay.stories";

/** Every story of `PlayerOverlay.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "Buffering",
  "Episode",
  "Hidden",
  "PanelOpen",
  "Paused",
  "Visible",
];

/** The name of the panel button and of the panel group. */
const PANEL = "Audio & subtitles";

/** What separates the parts of an episode's heading. */
const SEPARATOR = " · ";

/** The class of the buffering spinner. */
const SPINNER = ".player-overlay__buffering";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Whether the rendered overlay carries its hidden class, failing the test if
 * there is no overlay.
 *
 * @param container - The element `render` mounted into.
 * @returns True when `.player-overlay` has `player-overlay--hidden`.
 */
function isHidden(container: HTMLElement): boolean {
  const overlay = container.querySelector(".player-overlay");
  if (overlay === null) {
    throw new Error("expected a .player-overlay");
  }
  return overlay.classList.contains("player-overlay--hidden");
}

describe("PlayerOverlay stories", () => {
  it("declares exactly Buffering, Episode, Hidden, PanelOpen, Paused and Visible", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders Visible as a playing movie with its controls shown", () => {
    // Asserts: hidden class; Pause button; h2 text without a separator; no panel group; no spinner.
    const { container } = render(<composed.Visible />);

    expect(isHidden(container)).toBe(false);
    expect(screen.getByRole("button", { name: "Pause" })).toBeDefined();
    const heading = screen.getByRole("heading", { level: 2 }).textContent;
    expect(heading).not.toBe("");
    expect(heading).not.toContain(SEPARATOR);
    expect(screen.queryByRole("group", { name: PANEL })).toBeNull();
    expect(container.querySelectorAll(SPINNER).length).toBe(0);
  });

  it("renders Buffering as the spinner over hidden controls", () => {
    // Asserts: hidden class; the number of spinners.
    const { container } = render(<composed.Buffering />);

    expect(isHidden(container)).toBe(true);
    expect(container.querySelectorAll(SPINNER).length).toBe(1);
  });

  it("renders Hidden as a playing movie with its controls hidden", () => {
    // Asserts: hidden class; Pause button.
    const { container } = render(<composed.Hidden />);

    expect(isHidden(container)).toBe(true);
    expect(screen.getByRole("button", { name: "Pause" })).toBeDefined();
  });

  it("renders Paused with its controls shown on a paused video", () => {
    // Asserts: hidden class; Play button.
    const { container } = render(<composed.Paused />);

    expect(isHidden(container)).toBe(false);
    expect(screen.getByRole("button", { name: "Play" })).toBeDefined();
  });

  it("renders PanelOpen with both track menus in the open panel", () => {
    // Asserts: the panel button's aria-expanded; the group; the Subtitles and Audio comboboxes inside it.
    render(<composed.PanelOpen />);

    expect(
      screen.getByRole("button", { name: PANEL }).getAttribute("aria-expanded"),
    ).toBe("true");
    const group = screen.getByRole("group", { name: PANEL });
    expect(
      within(group).getByRole("combobox", { name: "Subtitles" }),
    ).toBeDefined();
    expect(
      within(group).getByRole("combobox", { name: "Audio" }),
    ).toBeDefined();
  });

  it("renders Episode with series, label and name in its heading", () => {
    // Asserts: the h2 text's three non-empty parts; the number of bdi elements in it.
    render(<composed.Episode />);

    const heading = screen.getByRole("heading", { level: 2 });
    const parts = (heading.textContent ?? "").split(SEPARATOR);
    expect(parts.length).toBe(3);
    expect(parts.every((part) => part.length > 0)).toBe(true);
    expect(heading.querySelectorAll("bdi").length).toBe(2);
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
