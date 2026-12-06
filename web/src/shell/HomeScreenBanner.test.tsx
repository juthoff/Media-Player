/**
 * Tests for `HomeScreenBanner`, the dismissible Add to Home Screen hint the
 * paired app shows below the top bar in Safari (#1298).
 *
 * Scenarios and the attributes each one checks:
 * 1. It is a labelled landmark holding the hint: the `complementary`
 *    landmark named `Add to Home Screen`, and the paragraph inside it whose
 *    `textContent` is exactly `HOME_SCREEN_HINT`, the pairing screen's text.
 * 2. Dismiss reports once: the button named `Dismiss`, its `type`
 *    (`button`), and `onDismiss`'s call count before (0) and after (1) a
 *    click.
 * 3. It is not announced as news: the absence of any `alert` or `status`.
 * 4. It stores nothing itself: `localStorage.length` after a click on
 *    Dismiss (the caller remembers the dismissal).
 *
 * Out of scope: when the banner shows and how its dismissal is kept
 * (`App.test.tsx`, `homeScreenHintDismissal.test.ts`), and the stories
 * (`HomeScreenBanner.stories.test.tsx`).
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { HOME_SCREEN_HINT } from "../pairing/standalone";
import { HomeScreenBanner } from "./HomeScreenBanner";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
});

describe("HomeScreenBanner", () => {
  it("is a landmark named Add to Home Screen holding the pairing screen's hint", () => {
    // Asserts: the complementary landmark named Add to Home Screen; the exact hint text within it.
    render(<HomeScreenBanner onDismiss={vi.fn<() => void>()} />);

    const banner = screen.getByRole("complementary", {
      name: "Add to Home Screen",
    });
    expect(banner.querySelector("p")?.textContent).toBe(HOME_SCREEN_HINT);
  });

  it("reports Dismiss once, from a plain button", () => {
    // Asserts: the button named Dismiss and its type; onDismiss call count before and after a click.
    const onDismiss = vi.fn<() => void>();
    render(<HomeScreenBanner onDismiss={onDismiss} />);
    const button = screen.getByRole<HTMLButtonElement>("button", {
      name: "Dismiss",
    });

    expect(button.type).toBe("button");
    expect(onDismiss).not.toHaveBeenCalled();

    fireEvent.click(button);

    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("is neither an alert nor a status", () => {
    // Asserts: absence of any alert and any status.
    render(<HomeScreenBanner onDismiss={vi.fn<() => void>()} />);

    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("stores nothing when dismissed", () => {
    // Asserts: localStorage.length after a click on Dismiss.
    render(<HomeScreenBanner onDismiss={vi.fn<() => void>()} />);

    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));

    expect(localStorage.length).toBe(0);
  });
});
