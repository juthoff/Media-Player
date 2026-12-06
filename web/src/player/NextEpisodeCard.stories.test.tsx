/**
 * Tests for `NextEpisodeCard.stories`, the Storybook stories of the "Up next"
 * card (#1310), rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories are `Counting`, `Ended`, `HiddenUnderPanel`,
 *    `UntrustedTitle` and `WithoutFrame`.
 * 2. `Counting` is the card before the end, with a frame, counting: the region
 *    named `Up next`, its one `<img>` with `alt` "", the `Playing in {n}`
 *    text, the link named `Play now`, and the button named `Watch credits`
 *    (no `Cancel`).
 * 3. `WithoutFrame` draws no frame: the region and the number of `<img>`
 *    elements (none).
 * 4. `Ended` offers `Cancel` instead of `Watch credits`: the buttons named
 *    each way.
 * 5. `UntrustedTitle` shows markup as text: the region's text holds a `<`, and
 *    the number of `<script>` and `<b>` elements (none) and of `<img>`
 *    elements beyond the frame (at most one, each with `alt` "").
 * 6. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 * 7. `HiddenUnderPanel` shows the open panel and keeps the card out of sight
 *    (#1336): the group named `Audio & subtitles`, the region named `Up next`
 *    (absent), and the `hidden` attribute of the section labelled `Up next`.
 *
 * Out of scope: the look (checked by eye in the workshop), and the card's
 * behaviour (`NextEpisodeCard.test.tsx`).
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./NextEpisodeCard.stories";

/** Every story of `NextEpisodeCard.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "Counting",
  "Ended",
  "HiddenUnderPanel",
  "UntrustedTitle",
  "WithoutFrame",
];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the region named `Up next`.
 *
 * @returns The card.
 */
function card(): HTMLElement {
  return screen.getByRole("region", { name: "Up next" });
}

describe("NextEpisodeCard stories", () => {
  it("declares exactly Counting, Ended, HiddenUnderPanel, UntrustedTitle and WithoutFrame", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders Counting with a frame, the countdown, Play now and Watch credits", () => {
    // Asserts: the region; its one img and alt; the Playing in text; the Play now link; Watch credits and no Cancel.
    render(<composed.Counting />);

    const region = card();
    const images = region.querySelectorAll("img");
    expect(images.length).toBe(1);
    expect(images[0]?.getAttribute("alt")).toBe("");
    expect(region.textContent).toMatch(/Playing in \d+/);
    expect(
      within(region).getByRole("link", { name: "Play now" }),
    ).toBeDefined();
    expect(
      within(region).getByRole("button", { name: "Watch credits" }),
    ).toBeDefined();
    expect(within(region).queryByRole("button", { name: "Cancel" })).toBeNull();
  });

  it("renders WithoutFrame with no image", () => {
    // Asserts: the region; the number of img elements.
    const { container } = render(<composed.WithoutFrame />);

    expect(card()).toBeDefined();
    expect(container.querySelectorAll("img").length).toBe(0);
  });

  it("renders Ended with Cancel instead of Watch credits", () => {
    // Asserts: the buttons named Cancel and Watch credits.
    render(<composed.Ended />);

    const region = card();
    expect(
      within(region).getByRole("button", { name: "Cancel" }),
    ).toBeDefined();
    expect(
      within(region).queryByRole("button", { name: "Watch credits" }),
    ).toBeNull();
  });

  it("renders UntrustedTitle's markup as text", () => {
    // Asserts: a < in the region's text; script and b counts; img count and alt.
    const { container } = render(<composed.UntrustedTitle />);

    expect(card().textContent).toContain("<");
    expect(container.querySelectorAll("script").length).toBe(0);
    expect(container.querySelectorAll("b").length).toBe(0);
    const images = Array.from(container.querySelectorAll("img"));
    expect(images.length).toBeLessThanOrEqual(1);
    expect(images.map((image) => image.getAttribute("alt"))).toEqual(
      images.map(() => ""),
    );
  });

  it("renders HiddenUnderPanel with the panel open and the card out of sight", () => {
    // Asserts: the group named Audio & subtitles; the region named Up next; the hidden attribute of the section labelled Up next.
    render(<composed.HiddenUnderPanel />);

    expect(
      screen.getByRole("group", { name: "Audio & subtitles" }),
    ).toBeDefined();
    expect(screen.queryByRole("region", { name: "Up next" })).toBeNull();
    expect(
      document
        .querySelector('section[aria-label="Up next"]')
        ?.hasAttribute("hidden"),
    ).toBe(true);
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
