/**
 * Tests for `AdminPairingView.stories`, the Storybook stories of the
 * operator's pairing screen in each of its states (#1007), rendered outside
 * Storybook through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders: per story, that `render` does not throw and the
 *    container has at least one child element.
 * 3. `Form` is ready to issue: the `disabled` flag of the button named
 *    `Issue code`.
 * 4. `Issuing` cannot be submitted twice or edited: the `disabled` flag of
 *    `Issue code` and the `readOnly` flags of the `Admin token` and
 *    `Device name` fields.
 * 5. `Unauthorized`, `Failed` and `Expired` each show their own error: the
 *    `alert` role's `textContent`.
 * 6. `Issued` shows its own code, which is an obvious fixture: the `<code>`
 *    element's `textContent` with its spaces removed (the story's own
 *    `args.state.deviceCode`), and that code matching `fake` or `fixture`.
 * 7. `IssuedRtlName` shows a right-to-left name in an isolate: a
 *    `bdi[dir="auto"]` whose `textContent` holds a Hebrew or Arabic letter.
 * 8. `Copied` and `CopyFailed` show their copy outcome: the `status` role's
 *    `textContent`.
 * 9. Rendering any story and pressing its buttons persists nothing and
 *    fetches nothing: per story, `localStorage.length`, `sessionStorage.length`
 *    and the number of calls to a stubbed `fetch`.
 *
 * Out of scope: message wording beyond the checks above and callback
 * behaviour (`AdminPairingView.test.tsx`), and the Storybook UI and its
 * addons, which run in the Storybook dev server rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import * as stories from "./AdminPairingView.stories";

/** Every story of `AdminPairingView.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "Copied",
  "CopyFailed",
  "Expired",
  "Failed",
  "Form",
  "Issued",
  "IssuedRtlName",
  "Issuing",
  "Unauthorized",
];

/** Any Hebrew or Arabic letter (U+0590 to U+06FF), the right-to-left text `IssuedRtlName` must hold. */
const RTL_LETTER = new RegExp(
  "[" + String.fromCodePoint(0x0590) + "-" + String.fromCodePoint(0x06ff) + "]",
);

/**
 * Returns the submit button by its accessible name.
 *
 * @returns The button named `Issue code`.
 */
function issueButton(): HTMLButtonElement {
  return screen.getByRole("button", {
    name: "Issue code",
  }) as HTMLButtonElement;
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
  vi.unstubAllGlobals();
});

describe("AdminPairingView stories", () => {
  it("declares exactly Copied, CopyFailed, Expired, Failed, Form, Issued, IssuedRtlName, Issuing and Unauthorized", () => {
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

  it("renders Form with Issue code enabled", () => {
    // Asserts: disabled flag of the button named Issue code.
    render(<composed.Form />);

    expect(issueButton().disabled).toBe(false);
  });

  it("renders Issuing with Issue code disabled and both fields read-only", () => {
    // Asserts: Issue code disabled flag; readOnly of Admin token and Device name.
    render(<composed.Issuing />);

    expect(issueButton().disabled).toBe(true);
    expect(
      (screen.getByLabelText("Admin token") as HTMLInputElement).readOnly,
    ).toBe(true);
    expect(
      (screen.getByRole("textbox", { name: "Device name" }) as HTMLInputElement)
        .readOnly,
    ).toBe(true);
  });

  it.each([
    { name: "Unauthorized", message: "The admin token was not accepted." },
    { name: "Failed", message: "Could not issue a code. Try again." },
    {
      name: "Expired",
      message: "The code expired before it was used. Issue a new one.",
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

  it("renders Issued with its own obviously fake code", () => {
    // Asserts: <code> textContent without spaces equals the story's deviceCode; that code matches fake or fixture.
    const state = composed.Issued.args.state;
    if (state?.status !== "issued") {
      throw new Error("Issued must be given an issued state");
    }

    const { container } = render(<composed.Issued />);

    expect(
      container.querySelector("code")?.textContent?.split(" ").join(""),
    ).toBe(state.deviceCode);
    expect(state.deviceCode).toMatch(/fake|fixture/i);
  });

  it("renders IssuedRtlName with a right-to-left name in an isolate", () => {
    // Asserts: some bdi[dir=auto] textContent holds a Hebrew or Arabic letter.
    const { container } = render(<composed.IssuedRtlName />);

    const isolates = Array.from(
      container.querySelectorAll('bdi[dir="auto"]'),
    ).map((bdi) => bdi.textContent ?? "");
    expect(isolates.some((text) => RTL_LETTER.test(text))).toBe(true);
  });

  it.each([
    { name: "Copied", message: "Copied." },
    { name: "CopyFailed", message: "Could not copy. Select the code instead." },
  ] as const)(
    "renders $name with its copy outcome in a status",
    ({ name, message }) => {
      // Asserts: status role textContent.
      const Story = composed[name];
      render(<Story />);

      expect(screen.getByRole("status").textContent).toBe(message);
    },
  );

  it("persists nothing and fetches nothing when any story renders and its buttons are pressed", () => {
    // Asserts: per story, localStorage.length, sessionStorage.length and stubbed fetch call count.
    const fetchMock = vi.fn<typeof fetch>();
    vi.stubGlobal("fetch", fetchMock);

    for (const [name, Story] of Object.entries(composed)) {
      render(<Story />);
      for (const button of screen.queryAllByRole("button")) {
        fireEvent.click(button);
      }

      expect(localStorage.length, name).toBe(0);
      expect(sessionStorage.length, name).toBe(0);
      expect(fetchMock, name).not.toHaveBeenCalled();

      cleanup();
    }
  });
});
