/**
 * Tests for `ApproveView.stories`, the Storybook stories of the approval
 * page in each of its states (#5), rendered outside Storybook through
 * `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders: per story, that `render` does not throw and the
 *    container has at least one child element.
 * 3. `Empty`, `Entry` and `Checking` gate Continue: the `disabled` flag of
 *    the button named `Continue` (true, false, true).
 * 4. `Invalid`, `Unknown`, `Already`, `RateLimited`, `NotAllowed`,
 *    `Misdirected`, `Failed` and `ConfirmRateLimited` each show
 *    their own error: the `alert` role's `textContent`.
 * 5. `Confirm` asks about its own device: an element whose whole text is
 *    `Pair <the story's deviceName>?`, and the button named `Approve`
 *    enabled; `Approving` has it and the button named `Cancel` disabled.
 * 6. `ConfirmRtlName` shows a right-to-left name in an isolate: a
 *    `bdi[dir="auto"]` whose `textContent` holds a Hebrew or Arabic letter.
 * 7. `Approved` says the device will connect: the text `The device will
 *    connect in a few seconds.` and the button named `Done`.
 * 8. Rendering any story and pressing its buttons persists nothing and
 *    fetches nothing: per story, `localStorage.length`, `sessionStorage.length`
 *    and the number of calls to a stubbed `fetch`.
 *
 * Out of scope: wording beyond the checks above and callback behaviour
 * (`ApproveView.test.tsx`), and the Storybook UI and its addons, which run in
 * the Storybook dev server rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { byWholeText } from "../testing/dom";
import * as stories from "./ApproveView.stories";

/** Every story of `ApproveView.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "Already",
  "Approved",
  "Approving",
  "Checking",
  "Confirm",
  "ConfirmRateLimited",
  "ConfirmRtlName",
  "Empty",
  "Entry",
  "Failed",
  "Invalid",
  "Misdirected",
  "NotAllowed",
  "RateLimited",
  "Unknown",
];

/** Any Hebrew or Arabic letter (U+0590 to U+06FF), the right-to-left text `ConfirmRtlName` must hold. */
const RTL_LETTER = new RegExp(
  "[" + String.fromCodePoint(0x0590) + "-" + String.fromCodePoint(0x06ff) + "]",
);

/**
 * Returns a button by its accessible name.
 *
 * @param name - The button's name.
 * @returns The button.
 */
function button(name: string): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", { name });
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
  vi.unstubAllGlobals();
});

describe("ApproveView stories", () => {
  it("declares exactly the fifteen expected stories", () => {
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

  it.each([
    { name: "Empty", disabled: true },
    { name: "Entry", disabled: false },
    { name: "Checking", disabled: true },
  ] as const)(
    "renders $name with Continue disabled: $disabled",
    ({ name, disabled }) => {
      // Asserts: Continue disabled flag.
      const Story = composed[name];
      render(<Story />);

      expect(button("Continue").disabled).toBe(disabled);
    },
  );

  it.each([
    {
      name: "Invalid",
      message: "That is not a valid code. Check it and try again.",
    },
    { name: "Unknown", message: "The code is unknown or has expired." },
    {
      name: "Already",
      message:
        "That code was already used, or matches more than one waiting device. Ask the device for a new code.",
    },
    {
      name: "RateLimited",
      message: "Too many attempts. Try again in 30 seconds.",
    },
    {
      name: "NotAllowed",
      message:
        "Not allowed. Open Media Player from the Home Assistant sidebar.",
    },
    {
      name: "Misdirected",
      message:
        "The server does not answer under this address. Open Media Player from its usual address.",
    },
    { name: "Failed", message: "Could not reach the server. Try again." },
    {
      name: "ConfirmRateLimited",
      message: "Too many attempts. Try again in 30 seconds.",
    },
  ] as const)(
    "renders $name with its error in an alert",
    ({ name, message }) => {
      // Asserts: alert role textContent.
      const Story = composed[name];
      render(<Story />);

      expect(screen.getByRole("alert").textContent).toBe(message);
    },
  );

  it("renders Confirm asking about its own device, with Approve enabled", () => {
    // Asserts: the element whose whole text is Pair <deviceName>?; Approve disabled flag.
    const state = composed.Confirm.args.state;
    if (state?.status !== "confirm") {
      throw new Error("Confirm must be given a confirm state");
    }

    render(<composed.Confirm />);

    expect(
      screen.getByText(byWholeText(`Pair ${state.deviceName}?`)),
    ).not.toBeNull();
    expect(button("Approve").disabled).toBe(false);
  });

  it("renders Approving with Approve and Cancel disabled", () => {
    // Asserts: Approve and Cancel disabled flags.
    render(<composed.Approving />);

    expect(button("Approve").disabled).toBe(true);
    expect(button("Cancel").disabled).toBe(true);
  });

  it("renders ConfirmRtlName with a right-to-left name in an isolate", () => {
    // Asserts: some bdi[dir=auto] textContent holds a Hebrew or Arabic letter.
    const { container } = render(<composed.ConfirmRtlName />);

    const isolates = Array.from(
      container.querySelectorAll('bdi[dir="auto"]'),
    ).map((bdi) => bdi.textContent ?? "");
    expect(isolates.some((text) => RTL_LETTER.test(text))).toBe(true);
  });

  it("renders Approved saying the device will connect, with Done", () => {
    // Asserts: the will-connect text; the Done button.
    render(<composed.Approved />);

    expect(
      screen.getByText(
        byWholeText("The device will connect in a few seconds."),
      ),
    ).not.toBeNull();
    expect(button("Done")).not.toBeNull();
  });

  it("persists nothing and fetches nothing when any story renders and its buttons are pressed", () => {
    // Asserts: per story, localStorage.length, sessionStorage.length and stubbed fetch call count.
    const fetchMock = vi.fn<typeof fetch>();
    vi.stubGlobal("fetch", fetchMock);

    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);
      for (const each of screen.queryAllByRole("button")) {
        fireEvent.click(each);
      }

      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);
      expect(fetchMock, name).not.toHaveBeenCalled();

      cleanup();
    }
  });
});
