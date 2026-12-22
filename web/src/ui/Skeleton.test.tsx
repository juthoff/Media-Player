/**
 * Tests for `Skeleton.tsx`, the shimmering placeholders a page draws while
 * its data loads (#1311): the billboard, a row of cards, a grid of cards and
 * a title's detail.
 *
 * Scenarios and the attributes each one checks:
 * 1. Every skeleton is one hidden root: per skeleton, the number of elements
 *    the render produced at the top (one), the root's `skeleton` class and
 *    its own `skeleton--{billboard,row,grid,detail}` class, and its
 *    `aria-hidden` (`true`).
 * 2. A skeleton says nothing and offers nothing: per skeleton, the root's
 *    `textContent` (`""`), the number of elements with a `role` attribute,
 *    the root included (zero), and the number of focusable elements — links,
 *    buttons, form fields, `[tabindex]`, `[contenteditable]` — (zero).
 * 3. Every shape inside is a shimmering block: per skeleton, the number of
 *    `.skeleton__block` elements (at least one), and every `.skeleton__heading`,
 *    `__card`, `__title`, `__line`, `__button`, `__backdrop` and `__episode`
 *    element also carrying `skeleton__block`.
 * 4. `RowSkeleton` is one heading bar and six cards: the number of
 *    `.skeleton__heading` (one) and of `.skeleton__card` (six).
 * 5. `GridSkeleton` is twelve cards and no heading: the number of
 *    `.skeleton__card` (12) and of `.skeleton__heading` (zero).
 * 6. `BillboardSkeleton` is a title, text lines and a button: the number of
 *    `.skeleton__title` (one), `.skeleton__line` (at least one) and
 *    `.skeleton__button` (at least one).
 * 7. `DetailSkeleton` is a backdrop, a title, text lines and episodes: the
 *    number of `.skeleton__backdrop` (one), `.skeleton__title` (one),
 *    `.skeleton__line` (at least two) and `.skeleton__episode` (at least
 *    three).
 * 8. `GridSkeleton` takes the shape of the grid it stands for (#86): for
 *    `shape` omitted, `landscape` and `portrait`, the root's `skeleton--grid`
 *    class (present), its `skeleton--portrait` class (present only for
 *    `portrait`) and the number of `.skeleton__card` (12 each).
 * 9. `RowSkeleton` takes the shape of the row it stands for (#117): for
 *    `shape` omitted, `landscape` and `portrait`, the root's `skeleton` and
 *    `skeleton--row` classes (present), its `skeleton--portrait` class
 *    (present only for `portrait`), and the number of `.skeleton__heading`
 *    (one each) and of `.skeleton__card` (six each).
 *
 * Out of scope: the shimmer itself and its reduced-motion variant (CSS,
 * checked by eye in Storybook).
 */
import { cleanup, render } from "@testing-library/react";
import type { ReactElement } from "react";
import { afterEach, describe, expect, it } from "vitest";

import {
  BillboardSkeleton,
  DetailSkeleton,
  GridSkeleton,
  RowSkeleton,
} from "./Skeleton";
import type { CardShape } from "./TitleCard";

/** Every element a keyboard or a pointer could focus or activate. */
const FOCUSABLE =
  "a, button, input, select, textarea, iframe, [tabindex], [contenteditable]";

/** The named shapes a skeleton is built from; each must also be a block. */
const SHAPES = [
  "skeleton__heading",
  "skeleton__card",
  "skeleton__title",
  "skeleton__line",
  "skeleton__button",
  "skeleton__backdrop",
  "skeleton__episode",
] as const;

/** Each skeleton as rendered with its defaults, and the class its root carries. */
const SKELETONS: [string, () => ReactElement, string][] = [
  ["BillboardSkeleton", () => <BillboardSkeleton />, "skeleton--billboard"],
  ["RowSkeleton", () => <RowSkeleton />, "skeleton--row"],
  ["GridSkeleton", () => <GridSkeleton />, "skeleton--grid"],
  ["DetailSkeleton", () => <DetailSkeleton />, "skeleton--detail"],
];

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * Renders `element` and returns its one root, failing the test when the
 * render produced anything other than exactly one top-level element.
 *
 * @param element - The skeleton to render.
 * @returns The skeleton's root element.
 */
function renderRoot(element: ReactElement): HTMLElement {
  const { container } = render(element);
  expect(container.children.length).toBe(1);
  return container.children[0] as HTMLElement;
}

/**
 * Counts the elements inside `root` carrying `className`.
 *
 * @param root - The skeleton's root.
 * @param className - The class to count, without the dot.
 * @returns How many descendants carry it.
 */
function count(root: HTMLElement, className: string): number {
  return root.querySelectorAll(`.${className}`).length;
}

describe("Skeleton", () => {
  it.each(SKELETONS)(
    "renders %s as one aria-hidden root with skeleton and its own class",
    (_name, make, ownClass) => {
      // Asserts: top-level element count; the root's skeleton and own class; its aria-hidden.
      const root = renderRoot(make());

      expect(root.classList.contains("skeleton")).toBe(true);
      expect(root.classList.contains(ownClass)).toBe(true);
      expect(root.getAttribute("aria-hidden")).toBe("true");
    },
  );

  it.each(SKELETONS)(
    "gives %s no text, no role and nothing focusable",
    (_name, make) => {
      // Asserts: the root's textContent; count of [role] elements, root included; count of focusable elements.
      const root = renderRoot(make());

      expect(root.textContent).toBe("");
      expect(root.hasAttribute("role")).toBe(false);
      expect(root.querySelectorAll("[role]").length).toBe(0);
      expect(root.querySelectorAll(FOCUSABLE).length).toBe(0);
    },
  );

  it.each(SKELETONS)(
    "builds %s from shimmering blocks, every named shape among them",
    (_name, make) => {
      // Asserts: count of .skeleton__block; each named shape also carries skeleton__block.
      const root = renderRoot(make());

      expect(count(root, "skeleton__block")).toBeGreaterThan(0);
      for (const shape of SHAPES) {
        for (const element of Array.from(root.querySelectorAll(`.${shape}`))) {
          expect(element.classList.contains("skeleton__block"), shape).toBe(
            true,
          );
        }
      }
    },
  );

  it("draws RowSkeleton as one heading bar and six cards", () => {
    // Asserts: count of .skeleton__heading and of .skeleton__card.
    const root = renderRoot(<RowSkeleton />);

    expect(count(root, "skeleton__heading")).toBe(1);
    expect(count(root, "skeleton__card")).toBe(6);
  });

  it("draws GridSkeleton as twelve cards and no heading", () => {
    // Asserts: count of .skeleton__card and of .skeleton__heading.
    const root = renderRoot(<GridSkeleton />);

    expect(count(root, "skeleton__card")).toBe(12);
    expect(count(root, "skeleton__heading")).toBe(0);
  });

  it.each<{ shape: CardShape | undefined; portrait: boolean }>([
    { shape: undefined, portrait: false },
    { shape: "landscape", portrait: false },
    { shape: "portrait", portrait: true },
  ])(
    "draws GridSkeleton with shape $shape as twelve cards, skeleton--portrait only when portrait is $portrait",
    ({ shape, portrait }) => {
      // Asserts: the root's skeleton--grid and skeleton--portrait classes; count of .skeleton__card.
      const root = renderRoot(
        shape === undefined ? <GridSkeleton /> : <GridSkeleton shape={shape} />,
      );

      expect(root.classList.contains("skeleton--grid")).toBe(true);
      expect(root.classList.contains("skeleton--portrait")).toBe(portrait);
      expect(count(root, "skeleton__card")).toBe(12);
    },
  );

  it.each<{ shape: CardShape | undefined; portrait: boolean }>([
    { shape: undefined, portrait: false },
    { shape: "landscape", portrait: false },
    { shape: "portrait", portrait: true },
  ])(
    "draws RowSkeleton with shape $shape as a heading and six cards, skeleton--portrait only when portrait is $portrait",
    ({ shape, portrait }) => {
      // Asserts: the root's skeleton, skeleton--row and skeleton--portrait classes; count of .skeleton__heading and of .skeleton__card.
      const root = renderRoot(
        shape === undefined ? <RowSkeleton /> : <RowSkeleton shape={shape} />,
      );

      expect(root.classList.contains("skeleton")).toBe(true);
      expect(root.classList.contains("skeleton--row")).toBe(true);
      expect(root.classList.contains("skeleton--portrait")).toBe(portrait);
      expect(count(root, "skeleton__heading")).toBe(1);
      expect(count(root, "skeleton__card")).toBe(6);
    },
  );

  it("draws BillboardSkeleton as a title, text lines and a button", () => {
    // Asserts: count of .skeleton__title, .skeleton__line and .skeleton__button.
    const root = renderRoot(<BillboardSkeleton />);

    expect(count(root, "skeleton__title")).toBe(1);
    expect(count(root, "skeleton__line")).toBeGreaterThanOrEqual(1);
    expect(count(root, "skeleton__button")).toBeGreaterThanOrEqual(1);
  });

  it("draws DetailSkeleton as a backdrop, a title, two or more lines and three or more episodes", () => {
    // Asserts: count of .skeleton__backdrop, .skeleton__title, .skeleton__line and .skeleton__episode.
    const root = renderRoot(<DetailSkeleton />);

    expect(count(root, "skeleton__backdrop")).toBe(1);
    expect(count(root, "skeleton__title")).toBe(1);
    expect(count(root, "skeleton__line")).toBeGreaterThanOrEqual(2);
    expect(count(root, "skeleton__episode")).toBeGreaterThanOrEqual(3);
  });
});
