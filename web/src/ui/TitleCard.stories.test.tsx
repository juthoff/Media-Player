/**
 * Tests for `TitleCard.stories`, the Storybook stories of the title card,
 * rendered outside Storybook through `composeStories` (#1303).
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders one card: per story, the number of
 *    `article.title-card` elements.
 * 3. Every image a story shows is fixture data: per story, each `<img>`'s
 *    `src` starts with `data:`; `WithImage` has exactly one `<img>`.
 * 4. `WithoutImage` shows the placeholder: the number of
 *    `.title-card__placeholder` elements and of `<img>` elements.
 * 5. `BrokenImage` falls back to the placeholder once its image fails: after
 *    an `error` event on its `<img>`, the number of `.title-card__placeholder`
 *    and `<img>` elements.
 * 6. `WithProgress` shows how much was watched (#1323): the number of
 *    `progressbar` roles (zero), the number of `aria-hidden`
 *    `.title-card__progress` bars inside the main link (one), and a link
 *    whose accessible name ends `, 45% watched`.
 * 7. `Episode` shows an episode label: the card's `textContent` matches
 *    `S<digits>:E<digits>`.
 * 8. `LongRtlTitle` holds a right-to-left title: a `<bdi dir="auto">` inside
 *    the card's main link whose `textContent` holds a Hebrew or Arabic letter.
 * 9. `Expanded` is drawn expanded: the article's `title-card--expanded`
 *    class.
 * 10. Rendering any story persists nothing: per story, `localStorage.length`
 *     and `sessionStorage.length`.
 * 11. `Portrait` is a portrait card and `PosterInLandscape` a landscape one
 *     anchored to the top (ADR 0046): the article's `title-card--portrait`
 *     and `title-card--anchor-top` classes.
 * 12. `MoviePoster` and `MovieFrameInPortrait` are portrait cards (#110, ADR
 *     0047), a movie on its poster and a movie on its frame: per story, the
 *     story's presence among the composed stories and the article's
 *     `title-card--portrait` class.
 *
 * Out of scope: the card's behaviour (`TitleCard.test.tsx`), whether a
 * `data:` image really decodes (jsdom loads no images), and the Storybook UI
 * and its addons, which run in the Storybook dev server rather than under
 * Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { type ComponentType, createElement } from "react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./TitleCard.stories";

/** Every story of `TitleCard.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "BrokenImage",
  "Episode",
  "Expanded",
  "LongRtlTitle",
  "MovieFrameInPortrait",
  "MoviePoster",
  "Portrait",
  "PosterInLandscape",
  "WithImage",
  "WithProgress",
  "WithoutImage",
];

/**
 * Any letter of the Hebrew (U+0590–U+05FF) or Arabic (U+0600–U+06FF) blocks,
 * assembled from code points so the source holds no right-to-left text.
 */
const HEBREW_OR_ARABIC = new RegExp(
  "[" + String.fromCodePoint(0x0590) + "-" + String.fromCodePoint(0x06ff) + "]",
);

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the one `article.title-card` a story renders, failing the test
 * otherwise.
 *
 * @param container - The element a render returned.
 * @returns The card's root.
 */
function onlyCard(container: HTMLElement): HTMLElement {
  const cards = container.querySelectorAll("article.title-card");
  expect(cards.length).toBe(1);
  return cards[0] as HTMLElement;
}

describe("TitleCard stories", () => {
  it("declares exactly the expected stories", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders Portrait as a portrait card and PosterInLandscape anchored to the top", () => {
    // Asserts: each story's shape and anchor classes on the article.
    const portrait = onlyCard(render(<composed.Portrait />).container);
    expect(portrait.classList.contains("title-card--portrait")).toBe(true);
    expect(portrait.classList.contains("title-card--anchor-top")).toBe(false);
    cleanup();

    const cropped = onlyCard(render(<composed.PosterInLandscape />).container);
    expect(cropped.classList.contains("title-card--portrait")).toBe(false);
    expect(cropped.classList.contains("title-card--anchor-top")).toBe(true);
  });

  it.each(["MoviePoster", "MovieFrameInPortrait"])(
    "renders %s as a portrait card",
    (name) => {
      // Asserts: the story is composed; its article's title-card--portrait class.
      const Story = (
        composed as unknown as Record<string, ComponentType | undefined>
      )[name];
      expect(Story, name).toBeDefined();

      const card = onlyCard(
        render(createElement(Story as ComponentType)).container,
      );

      expect(card.classList.contains("title-card--portrait")).toBe(true);
    },
  );

  it("renders exactly one article.title-card in every story", () => {
    // Asserts: per story, the count of article.title-card.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      expect(
        container.querySelectorAll("article.title-card").length,
        name,
      ).toBe(1);

      cleanup();
    }
  });

  it("loads every story image from a data: URL, and WithImage shows one", () => {
    // Asserts: per story, each img src starts with data:; WithImage's img count.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      for (const image of Array.from(container.querySelectorAll("img"))) {
        expect(image.getAttribute("src") ?? "", name).toMatch(/^data:/);
      }

      cleanup();
    }

    const { container } = render(<composed.WithImage />);
    expect(container.querySelectorAll("img").length).toBe(1);
  });

  it("renders WithoutImage with the placeholder and no image", () => {
    // Asserts: placeholder count, img count.
    const { container } = render(<composed.WithoutImage />);

    expect(container.querySelectorAll(".title-card__placeholder").length).toBe(
      1,
    );
    expect(container.querySelectorAll("img").length).toBe(0);
  });

  it("renders BrokenImage with the placeholder once its image fails to load", () => {
    // Asserts: placeholder and img counts after the error event.
    const { container } = render(<composed.BrokenImage />);
    const image = container.querySelector("img");
    expect(image).not.toBeNull();

    fireEvent.error(image as HTMLImageElement);

    expect(container.querySelectorAll(".title-card__placeholder").length).toBe(
      1,
    );
    expect(container.querySelectorAll("img").length).toBe(0);
  });

  it("renders WithProgress with a decorative bar and 45% watched in the link's name", () => {
    // Asserts: progressbar role count; aria-hidden bars in the frame; a link named "…, 45% watched".
    const { container } = render(<composed.WithProgress />);

    expect(screen.queryAllByRole("progressbar").length).toBe(0);
    expect(
      container.querySelectorAll(
        '.title-card__frame .title-card__progress[aria-hidden="true"]',
      ).length,
    ).toBe(1);
    expect(screen.getByRole("link", { name: /, 45% watched$/ })).toBeDefined();
  });

  it("renders Episode with a season and episode label", () => {
    // Asserts: the card's textContent matches S<n>:E<n>.
    const { container } = render(<composed.Episode />);

    expect(onlyCard(container).textContent).toMatch(/S[0-9]+:E[0-9]+/);
  });

  it("renders LongRtlTitle with a Hebrew or Arabic letter in the main link's isolate", () => {
    // Asserts: some bdi[dir=auto] inside .title-card__frame holds a Hebrew or Arabic letter.
    const { container } = render(<composed.LongRtlTitle />);

    const frame = onlyCard(container).querySelector(".title-card__frame");
    expect(frame).not.toBeNull();
    const texts = Array.from(
      (frame as HTMLElement).querySelectorAll('bdi[dir="auto"]'),
      (bdi) => String(bdi.textContent),
    );
    expect(texts.some((text) => HEBREW_OR_ARABIC.test(text))).toBe(true);
  });

  it("renders Expanded with title-card--expanded", () => {
    // Asserts: the article's title-card--expanded class.
    const { container } = render(<composed.Expanded />);

    expect(onlyCard(container).classList.contains("title-card--expanded")).toBe(
      true,
    );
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
