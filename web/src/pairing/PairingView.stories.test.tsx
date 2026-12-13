/**
 * Tests for `PairingView.stories`, the Storybook stories of the pairing view
 * in each of its states, rendered outside Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders: per story, that `render` does not throw and the
 *    container has at least one child element.
 * 3. `Waiting` shows its pairing code and where to enter it (#6): the element
 *    found by the exact text of the story's own `args.state.userCode`, and an
 *    element whose whole text is `To pair <name>, open Media Player in Home
 *    Assistant, choose Approve a device and enter this code:`.
 * 4. `WaitingRtlName` shows a right-to-left name in an isolate: a
 *    `bdi[dir="auto"]` whose `textContent` holds a Hebrew or Arabic letter.
 * 5. `Refused`, `Expired`, `GaveUp`, `Failed`, `FailedRetryAfter` and
 *    `Unsaved` offer a way back: that the story exists, and the button named
 *    `Start over`.
 * 6. `FailedRetryAfter` says when to retry: the text `Try again in`.
 * 7. `Starting` cannot be submitted twice: the `disabled` flag of the button
 *    named `Pair this device`.
 * 8. Rendering any story persists nothing: per story, `localStorage.length`
 *    and `sessionStorage.length`.
 * 9. `HaveACode` shows its typed code ready to use (#1008): the `value` of the
 *    textbox named `Code from an administrator` (the story's own
 *    `args.state.issuedCode`, not empty) and the `disabled` flag of the
 *    button named `Use code`.
 * 10. `CodeRejected` says the code was not accepted and keeps it: the text
 *     `That code was not accepted.` and the code field's `value`.
 * 11. `Claiming` cannot be submitted twice or edited: the `disabled` flags of
 *     `Use code` and `Pair this device`, and the code field's `readOnly`.
 * 12. `AlreadyRunning` says another view of this tab is pairing and leaves
 *     Pair usable (#1287): the text `Pairing is already running in another
 *     view of this tab.` inside the element with role `alert`, and the
 *     `disabled` flag of `Pair this device` (false).
 * 13. `CodeRetryAfter` says when to retry the code and keeps it (#1289): the
 *     text `Try again in` inside the element with role `alert`, and the code
 *     field's `value` (the story's own `args.state.issuedCode`).
 * 14. `HomeScreenHint` suggests adding Media Player to the Home Screen
 *     (#1298): the story's `args.homeScreenHint` (true), the text `add Media
 *     Player to your Home Screen`, and the name field, so it is the naming
 *     screen; `Naming` shows no such text.
 *
 * Out of scope: message wording and callback behaviour (`PairingView.test.tsx`),
 * and the Storybook UI and its addons, which run in the Storybook dev server
 * rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { byWholeText } from "../testing/dom";
import * as stories from "./PairingView.stories";

/** Every story of `PairingView.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "AlreadyRunning",
  "Claiming",
  "CodeRejected",
  "CodeRetryAfter",
  "Expired",
  "Failed",
  "FailedRetryAfter",
  "GaveUp",
  "HaveACode",
  "HomeScreenHint",
  "Naming",
  "Paired",
  "Refused",
  "Starting",
  "Unsaved",
  "Waiting",
  "WaitingRtlName",
];

/**
 * Returns the field for a code from an administrator.
 *
 * @returns The textbox labelled `Code from an administrator`.
 */
function codeField(): HTMLInputElement {
  return screen.getByRole<HTMLInputElement>("textbox", {
    name: "Code from an administrator",
  });
}

/**
 * Returns the button that claims the code.
 *
 * @returns The button named `Use code`.
 */
function useCodeButton(): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", { name: "Use code" });
}

/**
 * Returns the `issuedCode` a story's naming state carries, failing the test
 * when the story is missing or not in naming.
 *
 * @param name - The story's export name.
 * @returns The code the story shows in the field.
 */
function storyIssuedCode(
  name: "HaveACode" | "CodeRejected" | "CodeRetryAfter",
): string {
  const Story = composed[name];
  expect(Story, name).toBeDefined();
  const state = Story.args.state;
  if (state?.status !== "naming") {
    throw new Error(`${name} must be given a naming state`);
  }
  return state.issuedCode;
}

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
  it("declares exactly AlreadyRunning, Claiming, CodeRejected, CodeRetryAfter, Expired, Failed, FailedRetryAfter, GaveUp, HaveACode, HomeScreenHint, Naming, Paired, Refused, Starting, Unsaved, Waiting and WaitingRtlName", () => {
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
    expect(
      screen.getByText(
        byWholeText(
          `To pair ${state.deviceName}, open Media Player in Home Assistant, choose Approve a device and enter this code:`,
        ),
      ),
    ).not.toBeNull();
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
    "Unsaved",
  ] as const)("renders %s with a Start over button", (name) => {
    // Asserts: the story is declared; the button named Start over.
    const Story = composed[name];
    expect(Story, name).toBeDefined();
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

    const button = screen.getByRole<HTMLButtonElement>("button", {
      name: "Pair this device",
    });
    expect(button.disabled).toBe(true);
  });

  it("renders HaveACode with its typed code and Use code enabled", () => {
    // Asserts: code field value equals the story's non-empty issuedCode; Use code disabled flag.
    const issuedCode = storyIssuedCode("HaveACode");
    expect(issuedCode.trim()).not.toBe("");

    render(<composed.HaveACode />);

    expect(codeField().value).toBe(issuedCode);
    expect(useCodeButton().disabled).toBe(false);
  });

  it("renders CodeRejected saying the code was not accepted, with the code still in the field", () => {
    // Asserts: the text That code was not accepted.; code field value equals the story's issuedCode.
    const issuedCode = storyIssuedCode("CodeRejected");

    render(<composed.CodeRejected />);

    expect(screen.getByText("That code was not accepted.")).not.toBeNull();
    expect(codeField().value).toBe(issuedCode);
  });

  it("renders CodeRetryAfter saying when to retry the code, with the code still in the field", () => {
    // Asserts: the text Try again in within the element with role alert; code field value equals the story's issuedCode.
    const issuedCode = storyIssuedCode("CodeRetryAfter");

    render(<composed.CodeRetryAfter />);

    expect(
      within(screen.getByRole("alert")).getByText(/Try again in/),
    ).not.toBeNull();
    expect(codeField().value).toBe(issuedCode);
  });

  it("renders Claiming with Use code and Pair this device disabled and the code read-only", () => {
    // Asserts: disabled flags of Use code and Pair this device; code field readOnly.
    expect(composed.Claiming, "Claiming").toBeDefined();

    render(<composed.Claiming />);

    expect(useCodeButton().disabled).toBe(true);
    expect(
      screen.getByRole<HTMLButtonElement>("button", {
        name: "Pair this device",
      }).disabled,
    ).toBe(true);
    expect(codeField().readOnly).toBe(true);
  });

  it("renders AlreadyRunning saying another view of this tab is pairing, with Pair this device enabled", () => {
    // Asserts: the already-running text within the element with role alert; disabled flag of Pair this device.
    expect(composed.AlreadyRunning, "AlreadyRunning").toBeDefined();

    render(<composed.AlreadyRunning />);

    expect(
      within(screen.getByRole("alert")).getByText(
        /Pairing is already running in another view of this tab\./,
      ),
    ).not.toBeNull();
    expect(
      screen.getByRole<HTMLButtonElement>("button", {
        name: "Pair this device",
      }).disabled,
    ).toBe(false);
  });

  it("renders HomeScreenHint on the naming screen with the Add to Home Screen hint, and Naming without it", () => {
    // Asserts: the story's args.homeScreenHint; the hint text; the Device name field; absence of the hint text in Naming.
    const Story = composed.HomeScreenHint;
    expect(Story, "HomeScreenHint").toBeDefined();
    expect(Story.args.homeScreenHint).toBe(true);

    render(<Story />);

    expect(
      screen.getByText(/add Media Player to your Home Screen/),
    ).not.toBeNull();
    expect(screen.getByRole("textbox", { name: "Device name" })).not.toBeNull();
    cleanup();

    render(<composed.Naming />);

    expect(
      screen.queryByText(/add Media Player to your Home Screen/),
    ).toBeNull();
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
