/**
 * Tests for `PairingView.stories`, the Storybook stories of the pairing view
 * in each of its states, rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders: per story, that `render` does not throw and the
 *    container has at least one child element.
 * 3. `Waiting` shows its pairing code: the element found by the exact text of
 *    the story's own `args.state.userCode`.
 * 4. `WaitingRtlName` shows a right-to-left name in an isolate: a
 *    `bdi[dir="auto"]` whose `textContent` holds a Hebrew or Arabic letter.
 * 5. `Refused`, `Expired`, `GaveUp`, `Failed` and `FailedRetryAfter` offer a
 *    way back: the button named `Start over`.
 * 6. `FailedRetryAfter` says when to retry: the text `Try again in`.
 * 7. `Starting` cannot be submitted twice: the `disabled` flag of the button
 *    named `Pair this device`.
 * 8. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 *
 * Out of scope: message wording and callback behaviour (`PairingView.test.tsx`),
 * and the Storybook UI and its addons, which run in the Storybook dev server
 * rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import * as stories from "./PairingView.stories";

/** Every story of `PairingView.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "Expired",
  "Failed",
  "FailedRetryAfter",
  "GaveUp",
  "Naming",
  "Paired",
  "Refused",
  "Starting",
  "Waiting",
  "WaitingRtlName",
];

/** Any Hebrew or Arabic letter (U+0590 to U+06FF), the right-to-left text `WaitingRtlName` must hold. */
const RTL_LETTER = new RegExp(
  "[" + String.fromCodePoint(0x0590) + "-" + String.fromCodePoint(0x06ff) + "]",
);

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
});

describe("PairingView stories", () => {
  it("declares exactly Expired, Failed, FailedRetryAfter, GaveUp, Naming, Paired, Refused, Starting, Waiting and WaitingRtlName", () => {
    // Asserts: the sorted names of the composed stories.
    expect(Object.keys(composed).sort()).toEqual(EXPECTED_STORIES);
  });

  it("renders every story without throwing", () => {
    // Asserts: per story, render does not throw and the container has a child element.
    for (const [name, Story] of Object.entries(composed)) {
      const { container } = render(<Story />);

      expect(container.childElementCount, name).toBeGreaterThan(0);

      cleanup();
    }
  });

  it("renders Waiting with its pairing code", () => {
    // Asserts: an element whose own text is exactly the story's userCode.
    const state = composed.Waiting.args.state;
    if (state?.status !== "waiting") {
      throw new Error("Waiting must be given a waiting state");
    }

    render(<composed.Waiting />);

    expect(screen.getByText(state.userCode).textContent).toBe(state.userCode);
  });

  it("renders WaitingRtlName with a right-to-left name in an isolate", () => {
    // Asserts: some bdi[dir=auto] textContent holds a Hebrew or Arabic letter.
    const { container } = render(<composed.WaitingRtlName />);

    const isolates = Array.from(
      container.querySelectorAll('bdi[dir="auto"]'),
    ).map((bdi) => bdi.textContent ?? "");
    expect(isolates.some((text) => RTL_LETTER.test(text))).toBe(true);
  });

  it.each([
    "Refused",
    "Expired",
    "GaveUp",
    "Failed",
    "FailedRetryAfter",
  ] as const)("renders %s with a Start over button", (name) => {
    // Asserts: the button named Start over.
    const Story = composed[name];
    render(<Story />);

    expect(screen.getByRole("button", { name: "Start over" })).not.toBeNull();
  });

  it("renders FailedRetryAfter with a time to try again", () => {
    // Asserts: the text Try again in.
    render(<composed.FailedRetryAfter />);

    expect(screen.getByText(/Try again in/)).not.toBeNull();
  });

  it("renders Starting with Pair this device disabled", () => {
    // Asserts: disabled flag of the button named Pair this device.
    render(<composed.Starting />);

    const button = screen.getByRole("button", {
      name: "Pair this device",
    }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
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
