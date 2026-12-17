/**
 * Tests for `AdminScanView.stories`, the Storybook stories of the operator's
 * rescan screen in each of its states (#11), rendered outside Storybook
 * through `composeStories`.
 *
 * Scenarios and the attributes each one checks:
 * 1. The module declares exactly the expected stories: the sorted names of
 *    the composed stories.
 * 2. Every story renders: per story, that `render` does not throw and the
 *    container has at least one child element.
 * 3. `Form` is ready to start: the `disabled` flag of the button named
 *    `Rescan library`.
 * 4. `Starting` cannot be submitted twice: the `disabled` flag of
 *    `Rescan library`.
 * 5. `Unauthorized` and `Unreachable` each show their own error: the `alert`
 *    role's `textContent`.
 * 6. `RunningWithoutCounts` and `Running` say they are scanning: the
 *    `status` role's `textContent` (`Scanning…` alone, and holding the
 *    `Found … files` sentence).
 * 7. `Completed` shows the result: the text `Scan complete.` and at least one
 *    item in the list named `Libraries`.
 * 8. `CompletedRtlName` shows a right-to-left library name in an isolate: a
 *    `bdi[dir="auto"]` whose `textContent` holds a Hebrew or Arabic letter.
 * 9. `ScanFailed` quotes the server's reason and `ScanFailedWithoutReason`
 *    does not: the text `Scan failed.` in both, and the number of isolates
 *    (at least one, then zero).
 * 10. `Lost` says contact with the server was lost (#27): the text `Lost
 *     contact with the server. The scan may still be running; check again
 *     later.` and the button named `Done`.
 * 11. Rendering any story and pressing its buttons persists nothing and
 *     fetches nothing: per story, `localStorage.length`,
 *     `sessionStorage.length` and the number of calls to a stubbed `fetch`.
 * 12. `Running` and `RunningWithoutCounts` show the indeterminate progress bar
 *     (#45) and `Completed`, `ScanFailed` and `Lost` do not: the
 *     `progressbar` role named `Scan progress` and the absence of its `value`
 *     attribute; the absence of any `progressbar` role.
 *
 * Out of scope: message wording beyond the checks above and callback
 * behaviour (`AdminScanView.test.tsx`), and the Storybook UI and its addons,
 * which run in the Storybook dev server rather than under Vitest.
 */
import { composeStories } from "@storybook/react-vite";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { isolatedTexts } from "../testing/dom";
import * as stories from "./AdminScanView.stories";

/** Every story of `AdminScanView.stories`, composed with its meta and the default project annotations. */
const composed = composeStories(stories);

/** The story names the module is specified to export, sorted. */
const EXPECTED_STORIES = [
  "Completed",
  "CompletedRtlName",
  "Form",
  "Lost",
  "Running",
  "RunningWithoutCounts",
  "ScanFailed",
  "ScanFailedWithoutReason",
  "Starting",
  "Unauthorized",
  "Unreachable",
];

/** Any Hebrew or Arabic letter (U+0590 to U+06FF), the right-to-left text `CompletedRtlName` must hold. */
const RTL_LETTER = new RegExp(
  "[" + String.fromCodePoint(0x0590) + "-" + String.fromCodePoint(0x06ff) + "]",
);

/**
 * Returns the submit button by its accessible name.
 *
 * @returns The button named `Rescan library`.
 */
function startButton(): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", {
    name: "Rescan library",
  });
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
  vi.unstubAllGlobals();
});

describe("AdminScanView stories", () => {
  it("declares exactly Completed, CompletedRtlName, Form, Lost, Running, RunningWithoutCounts, ScanFailed, ScanFailedWithoutReason, Starting, Unauthorized and Unreachable", () => {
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

  it("renders Form with Rescan library enabled", () => {
    // Asserts: disabled flag of the button named Rescan library.
    render(<composed.Form />);

    expect(startButton().disabled).toBe(false);
  });

  it("renders Starting with Rescan library disabled", () => {
    // Asserts: disabled flag of the button named Rescan library.
    render(<composed.Starting />);

    expect(startButton().disabled).toBe(true);
  });

  it.each([
    { name: "Unauthorized", message: "The admin token was not accepted." },
    { name: "Unreachable", message: "Could not reach the server. Try again." },
  ] as const)(
    "renders $name with its error in an alert",
    ({ name, message }) => {
      // Asserts: alert role textContent.
      const Story = composed[name];
      render(<Story />);

      expect(screen.getByRole("alert").textContent).toBe(message);
    },
  );

  it("renders RunningWithoutCounts as Scanning… alone", () => {
    // Asserts: status role textContent.
    render(<composed.RunningWithoutCounts />);

    expect(screen.getByRole("status").textContent).toBe("Scanning…");
  });

  it("renders Running as Scanning… with its counts", () => {
    // Asserts: status role textContent holds Scanning… and Found.
    render(<composed.Running />);

    const status = screen.getByRole("status").textContent;
    expect(status).toContain("Scanning…");
    expect(status).toMatch(/Found \d+ files/);
  });

  it("renders Completed with the result and at least one library", () => {
    // Asserts: the text Scan complete.; the number of items in the list named Libraries.
    render(<composed.Completed />);

    expect(screen.getByText("Scan complete.")).not.toBeNull();
    expect(
      screen.getByRole("list", { name: "Libraries" }).querySelectorAll("li")
        .length,
    ).toBeGreaterThan(0);
  });

  it("renders CompletedRtlName with a right-to-left library name in an isolate", () => {
    // Asserts: some bdi[dir=auto] textContent holds a Hebrew or Arabic letter.
    const { container } = render(<composed.CompletedRtlName />);

    expect(
      isolatedTexts(container).some((text) => RTL_LETTER.test(text ?? "")),
    ).toBe(true);
  });

  it("renders ScanFailed with the server's reason in an isolate", () => {
    // Asserts: the text Scan failed.; the number of isolates.
    const { container } = render(<composed.ScanFailed />);

    expect(screen.getByText("Scan failed.")).not.toBeNull();
    expect(isolatedTexts(container).length).toBeGreaterThan(0);
  });

  it("renders ScanFailedWithoutReason with no isolate", () => {
    // Asserts: the text Scan failed.; the number of isolates.
    const { container } = render(<composed.ScanFailedWithoutReason />);

    expect(screen.getByText("Scan failed.")).not.toBeNull();
    expect(isolatedTexts(container)).toEqual([]);
  });

  it("renders Lost with the lost-contact sentence and Done", () => {
    // Asserts: the lost-contact text; the button named Done.
    render(<composed.Lost />);

    expect(
      screen.getByText(
        "Lost contact with the server. The scan may still be running; check again later.",
      ),
    ).not.toBeNull();
    expect(screen.getByRole("button", { name: "Done" })).not.toBeNull();
  });

  it.each(["Running", "RunningWithoutCounts"] as const)(
    "renders %s with an indeterminate Scan progress bar",
    (name) => {
      // Asserts: progressbar named Scan progress; absence of its value attribute.
      const Story = composed[name];
      render(<Story />);

      const bar = screen.getByRole("progressbar", { name: "Scan progress" });
      expect(bar.hasAttribute("value")).toBe(false);
    },
  );

  it.each(["Completed", "ScanFailed", "Lost"] as const)(
    "renders %s with no progress bar",
    (name) => {
      // Asserts: absence of the progressbar role.
      const Story = composed[name];
      render(<Story />);

      expect(screen.queryByRole("progressbar")).toBeNull();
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
