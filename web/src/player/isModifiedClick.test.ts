/**
 * Tests for `isModifiedClick`, which tells a link's click handler that the
 * viewer asked the browser for a new tab or window, so the handler leaves the
 * click to the link instead of taking over its navigation.
 *
 * Every test clicks a real link rendered by React, so the event is the one a
 * handler receives.
 *
 * Scenarios and the attributes each one checks:
 * 1. A click with Cmd, Ctrl, Shift or Alt held is modified: the result for a
 *    click carrying each of `metaKey`, `ctrlKey`, `shiftKey` and `altKey`.
 * 2. A click with no modifier is not: the result for a plain click.
 *
 * Out of scope: what each link does with the answer (`PlayerOverlay.test.tsx`,
 * `NextEpisodeCard.test.tsx`), and a middle-click, which fires `auxclick`,
 * never `click`.
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createElement, type MouseEvent } from "react";
import { afterEach, describe, expect, it } from "vitest";

import { isModifiedClick } from "./isModifiedClick";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

/**
 * Renders a link, clicks it with `init`, and returns what `isModifiedClick`
 * said about that click. The handler prevents the default so the click never
 * navigates.
 *
 * @param init - The modifier keys the click carries.
 * @returns The answers, one per click the handler received.
 */
function answersFor(init: MouseEventInit): boolean[] {
  const answers: boolean[] = [];
  /**
   * Records the answer for the click and keeps the link from navigating.
   *
   * @param event - The link's click.
   */
  const onClick = (event: MouseEvent<HTMLAnchorElement>): void => {
    answers.push(isModifiedClick(event));
    event.preventDefault();
  };
  render(createElement("a", { href: "#/elsewhere", onClick }, "Link"));
  fireEvent.click(screen.getByRole("link", { name: "Link" }), init);
  return answers;
}

describe("isModifiedClick", () => {
  it.each([
    { key: "Cmd", init: { metaKey: true } },
    { key: "Ctrl", init: { ctrlKey: true } },
    { key: "Shift", init: { shiftKey: true } },
    { key: "Alt", init: { altKey: true } },
  ])("is true for a click with $key held", ({ init }) => {
    // Asserts: the result for a click carrying the one modifier.
    expect(answersFor(init)).toEqual([true]);
  });

  it("is false for a click with no modifier held", () => {
    // Asserts: the result for a plain click.
    expect(answersFor({})).toEqual([false]);
  });
});
