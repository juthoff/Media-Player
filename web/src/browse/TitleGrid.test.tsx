/**
 * Tests for `TitleGrid`'s shape (#86): a grid of series' portrait cards is a
 * portrait grid, so its columns fit the narrower cards.
 *
 * Scenarios and the attributes each one checks:
 * 1. A grid of portrait cards is a portrait grid, and each card is portrait:
 *    the list named by `label`, its `title-grid` and `title-grid--portrait`
 *    classes (present), and every `article.title-card`'s
 *    `title-card--portrait` class (present).
 * 2. A grid mixing portrait and landscape cards is not a portrait grid, but
 *    each card keeps its own shape: the list's `title-grid--portrait` class
 *    (absent) and, per card in order, its `title-card--portrait` class.
 * 3. A grid of landscape cards, shaped or not, is not a portrait grid: the
 *    list's `title-grid--portrait` class (absent) and the number of
 *    `.title-card--portrait` elements (zero).
 * 4. An empty grid is not a portrait grid: the list's `title-grid--portrait`
 *    class (absent) and its number of items (zero).
 *
 * Out of scope: the grid's look and its column count (checked by eye in
 * Storybook), the grid inside a page and its order (`BrowsePage.test.tsx`)
 * and the card itself (`ui/TitleCard.test.tsx`).
 */
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { itemCount } from "../testing/dom";
import type { CardShape } from "../ui/TitleCard";
import type { TitleRowItem } from "../ui/TitleRow";
import { TitleGrid } from "./TitleGrid";

/** The grid's accessible name in every test. */
const LABEL = "Series";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * Builds one fixture item per entry of `shapes`, `s-1` onwards, each with only
 * the props a card requires and the shape given; an undefined entry leaves
 * the shape out.
 *
 * @param shapes - Each item's shape, in order.
 * @returns The items.
 */
function items(shapes: readonly (CardShape | undefined)[]): TitleRowItem[] {
  return shapes.map((shape, index) => {
    const id = `s-${index + 1}`;
    return {
      key: id,
      title: `Series ${index + 1}`,
      href: `#/title/series/${id}`,
      playHref: `#/title/series/${id}`,
      placeholderSeed: id,
      ...(shape === undefined ? {} : { shape }),
    };
  });
}

/**
 * Renders a grid named {@link LABEL} holding `gridItems` and returns its list.
 *
 * @param gridItems - The grid's items.
 * @returns The list named {@link LABEL}.
 */
function renderGrid(gridItems: readonly TitleRowItem[]): HTMLElement {
  render(<TitleGrid label={LABEL} items={gridItems} />);
  return screen.getByRole("list", { name: LABEL });
}

/**
 * Reports, per card of `list` in order, whether it is a portrait card.
 *
 * @param list - The grid's list.
 * @returns Each `article.title-card`'s `title-card--portrait` class presence.
 */
function portraitCards(list: HTMLElement): boolean[] {
  return Array.from(list.querySelectorAll("article.title-card")).map((card) =>
    card.classList.contains("title-card--portrait"),
  );
}

describe("TitleGrid shape (#86)", () => {
  it("marks a grid of portrait cards title-grid--portrait, and every card portrait", () => {
    // Asserts: the list's title-grid and title-grid--portrait classes; every card's title-card--portrait class.
    const list = renderGrid(items(["portrait", "portrait", "portrait"]));

    expect(list.classList.contains("title-grid")).toBe(true);
    expect(list.classList.contains("title-grid--portrait")).toBe(true);
    expect(portraitCards(list)).toEqual([true, true, true]);
  });

  it("keeps a grid mixing portrait and landscape cards a landscape grid, each card in its own shape", () => {
    // Asserts: the list's title-grid--portrait class; per card, its title-card--portrait class.
    const list = renderGrid(items(["portrait", "landscape", undefined]));

    expect(list.classList.contains("title-grid--portrait")).toBe(false);
    expect(portraitCards(list)).toEqual([true, false, false]);
  });

  it("keeps a grid of landscape cards, shaped or not, a landscape grid", () => {
    // Asserts: the list's title-grid--portrait class; the count of .title-card--portrait.
    const list = renderGrid(items(["landscape", undefined]));

    expect(list.classList.contains("title-grid--portrait")).toBe(false);
    expect(list.querySelectorAll(".title-card--portrait").length).toBe(0);
  });

  it("keeps an empty grid a landscape grid", () => {
    // Asserts: the list's title-grid--portrait class; its item count.
    const list = renderGrid([]);

    expect(list.classList.contains("title-grid--portrait")).toBe(false);
    expect(itemCount(list)).toBe(0);
  });
});
