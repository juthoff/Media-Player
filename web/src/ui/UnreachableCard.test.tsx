/**
 * Tests for `UnreachableCard`, the card shown on the auth page when the
 * server gave no usable answer, with a way to ask again (#1588).
 *
 * Scenarios and the attributes each one checks:
 * 1. It says what went wrong: the level-2 heading's text and the number of
 *    such headings (one).
 * 2. It announces what to do about it: the number of `alert` roles (one) and
 *    the alert's text.
 * 3. It offers one way on: the number of buttons (one), its text and its
 *    `type` (`button`).
 * 4. Try again calls back: the number of calls to `onRetry` before a click
 *    (zero), after one click (one) and after a second (two).
 *
 * Out of scope: the look (`authScreen.css` and `buttons.css`, checked in the
 * workshop), and what a retry does (`App.test.tsx`).
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { UnreachableCard } from "./UnreachableCard";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
});

describe("UnreachableCard", () => {
  it("says in a level-2 heading that the server could not be reached", () => {
    // Asserts: level-2 heading count and text.
    render(<UnreachableCard onRetry={() => undefined} />);

    const headings = screen.getAllByRole("heading", { level: 2 });
    expect(headings.map((heading) => heading.textContent)).toEqual([
      "Could not reach the server",
    ]);
  });

  it("announces what to check and that a reload may help", () => {
    // Asserts: alert count and text.
    render(<UnreachableCard onRetry={() => undefined} />);

    const alerts = screen.getAllByRole("alert");
    expect(alerts.map((alert) => alert.textContent)).toEqual([
      "Check that the server is running, then try again. If that does not help, reload the page.",
    ]);
  });

  it("offers Try again as its only button", () => {
    // Asserts: button count, text and type.
    render(<UnreachableCard onRetry={() => undefined} />);

    const buttons = screen.getAllByRole("button");
    expect(buttons.map((button) => button.textContent)).toEqual(["Try again"]);
    expect(buttons[0]?.getAttribute("type")).toBe("button");
  });

  it("calls onRetry once per click on Try again, and never by itself", () => {
    // Asserts: onRetry call count before a click, after one and after two.
    const onRetry = vi.fn<() => void>();
    render(<UnreachableCard onRetry={onRetry} />);
    const button = screen.getByRole("button", { name: "Try again" });
    expect(onRetry).toHaveBeenCalledTimes(0);

    fireEvent.click(button);
    expect(onRetry).toHaveBeenCalledTimes(1);

    fireEvent.click(button);
    expect(onRetry).toHaveBeenCalledTimes(2);
  });
});
