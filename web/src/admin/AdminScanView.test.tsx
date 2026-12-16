/**
 * Tests for `AdminScanView`, the stateless view of the operator's rescan
 * screen (#11): it renders the one `AdminScanViewState` it is given and
 * reports the operator's actions through its three callbacks.
 *
 * Scenarios and the attributes each one checks:
 * 1. Every state sits in a region named by its heading: the region found by
 *    the accessible name `Rescan library` and the level-2 heading's text.
 * 2. Every state links to the pairing screen: the link named
 *    `Issue a pairing code` and its `href` (`#/admin/pairing`).
 * 3. The form takes the admin token in one form with its button: the field
 *    found by the label `Admin token`, its `type` (`password`), its
 *    `autocomplete` (`new-password`) and `value`, with no `value` attribute
 *    and the token absent from the form's HTML; the button named
 *    `Rescan library`, its `disabled` flag, and that both share one form.
 * 4. Typing reports the field's new value: `onAdminTokenChange` call count and
 *    argument, and `onStart`'s call count.
 * 5. Clicking `Rescan library` starts once without navigating: `onStart` call
 *    count and the `defaultPrevented` flag of every `submit` reaching
 *    `document`; submitting the form (Enter) does the same: `onStart` call
 *    count and the return value of dispatching `submit`.
 * 6. `Rescan library` is disabled for an empty or blank token and while
 *    starting, and then starts nothing: the button's `disabled` flag and
 *    `onStart` call count after a click and a form submit; a token with
 *    surrounding spaces enables it.
 * 7. Each form error shows its own fixed message in an alert, and not the
 *    other: the `alert` role's `textContent`, the absence of the other
 *    message, and the token field's `value`; with no error, neither message.
 * 8. Running says it is scanning, with the counts once known: the `status`
 *    role's `textContent` (`Scanning…` alone with no counts; holding
 *    `Scanning…` and `Found 412 files, 3 added, 1 updated, 0 removed.` with
 *    them), and the absence of the `Admin token` field and of any button.
 * 9. Completed says so and lists each library with its counts: the text
 *    `Scan complete.`, the list named `Libraries` with one `li` per library
 *    whose `textContent` is `<name>: <seen> files, <added> added, <updated>
 *    updated, <removed> removed`, the library names among the isolates'
 *    text, and the text `Unmatched files: 2`.
 * 10. A library name is drawn in its own isolate, Hebrew and markup alike:
 *     the isolates' text and the number of `<b>` elements.
 * 11. Failed says so, quotes the server's reason in an isolate, and lists the
 *     libraries it did reconcile: the text `Scan failed.`, the isolates' text
 *     (the error), the list named `Libraries` and its items' text; with a
 *     null error, `Scan failed.` and no isolate; with no libraries, no list
 *     named `Libraries`.
 * 12. Completed, failed and lost offer Done, reporting once: `onDone`'s call
 *     count before and after a click, and the absence of the `Admin token`
 *     field.
 * 13. The view is stateless: per state, after rendering and pressing every
 *     button, `localStorage.length`, `sessionStorage.length` and the number of
 *     calls to a stubbed `fetch` are all 0.
 * 14. Focus moves only when the status changes: after the first render of any
 *     state `document.activeElement` is `document.body`; a rerender from form
 *     to running focuses the `status` element, from running to completed the
 *     element reading `Scan complete.`, from running to failed the element
 *     reading `Scan failed.`, and from completed to form the `Admin token`
 *     field; a rerender within the form (an error arriving) and within
 *     running (new counts) leaves the focus where it was.
 * 15. Lost says contact with the server was lost (#27): the text `Lost
 *     contact with the server. The scan may still be running; check again
 *     later.`, the absence of the `status` role and the `Admin token` field,
 *     and the buttons' names (`Done` alone); a rerender from running to lost
 *     focuses the element reading that sentence.
 * 16. Running shows an indeterminate progress bar beside its status line
 *     (#45), with and without counts: the `progressbar` role named `Scan
 *     progress`, its `tagName` (`PROGRESS`), the absence of its `value`
 *     attribute, and that the `status` element does not contain it; form,
 *     completed, failed and lost show no `progressbar` role.
 * 17. Completed with unmatched files offers them in a closed native
 *     disclosure: the number of `details` elements (1), its `open` flag
 *     (false), its `summary`'s `textContent` (`Show unmatched files`), the
 *     list named `Unmatched files` inside it, and its `li` count and order
 *     (each item's isolates); the `Unmatched files: N` line is still shown.
 * 18. Each unmatched item draws its path and reason in isolates, after its
 *     library's name when `libraryId` names a library in `libraries`: the
 *     item's isolates' text (`[name, path, reason]`, or `[path, reason]` for
 *     an unknown or missing `libraryId`); markup in a path or reason is
 *     literal: the isolates' text and the number of `<b>` elements (0).
 * 19. An empty path reads `No path given`, as plain text: the item's
 *     `textContent` holds `No path given` and its isolates' text is the
 *     library name and the reason alone.
 * 20. A truncated list says how much it shows: inside the `details`, the
 *     element whose whole text is `Showing the first 2 of 640.`; untruncated,
 *     the container's `textContent` holds no `Showing the first`.
 * 21. Completed with no unmatched entries shows no disclosure: the absence of
 *     any `details` element and of a list named `Unmatched files`, and the
 *     text `Unmatched files: 2`.
 * 22. An entry whose reason the server sends gets a "How to fix" line as
 *     plain text: inside its `li`, the element whose whole text is `How to
 *     fix: ` plus `unmatchedHint(reason)`, and the item's isolates' text still
 *     `[name, path, reason]`; an entry with a reason the server never sends
 *     has no `How to fix` in its `li`'s `textContent`.
 *
 * Out of scope: how the states follow one another and the API calls behind
 * them (`AdminScanPage.test.tsx`), the Storybook stories
 * (`AdminScanView.stories.test.tsx`), and which hint each reason gets
 * (`unmatchedHints.test.ts`).
 */
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi, type Mock } from "vitest";

import { byWholeText, isolatedTexts, watchSubmits } from "../testing/dom";
import {
  AdminScanView,
  type AdminScanViewState,
  type UnmatchedEntry,
} from "./AdminScanView";
import { unmatchedHint } from "./unmatchedHints";

/** The admin token typed into the form in these tests; a fixture, never a real one. */
const ADMIN_TOKEN = "admin-scan-fixture-token";

/** The message each form error shows. */
const FORM_ERRORS = {
  unauthorized: "The admin token was not accepted.",
  failed: "Could not reach the server. Try again.",
} as const;

/** The two form errors, in the order their messages are checked. */
const FORM_ERROR_KINDS = ["unauthorized", "failed"] as const;

/** A Hebrew library name ("movies"), which must not reorder the text around it. */
const HEBREW_NAME = "סרטים";

/** The form state, which takes the token. */
type FormState = Extract<AdminScanViewState, { status: "form" }>;

/** The running state, which shows the counts so far. */
type RunningState = Extract<AdminScanViewState, { status: "running" }>;

/** The completed state, which shows what the scan did. */
type CompletedState = Extract<AdminScanViewState, { status: "completed" }>;

/** The failed state, which shows why and what was reconciled. */
type FailedState = Extract<AdminScanViewState, { status: "failed" }>;

/** One library's counts, as the result states list them. */
type LibraryCounts = CompletedState["libraries"][number];

/** The first library's counts. */
const MOVIES_LIBRARY: LibraryCounts = {
  libraryId: "lib-1",
  name: "Movies",
  filesSeen: 412,
  filesAdded: 3,
  filesUpdated: 1,
  filesRemoved: 0,
};

/** Two libraries' counts, for the result states. */
const LIBRARIES: LibraryCounts[] = [
  MOVIES_LIBRARY,
  {
    libraryId: "lib-2",
    name: "Series",
    filesSeen: 1204,
    filesAdded: 0,
    filesUpdated: 2,
    filesRemoved: 5,
  },
];

/** The text of each {@link LIBRARIES} row. */
const LIBRARY_ROWS = [
  "Movies: 412 files, 3 added, 1 updated, 0 removed",
  "Series: 1204 files, 0 added, 2 updated, 5 removed",
];

/** The server's reason a scan failed. */
const SCAN_ERROR = "library root unreachable: Series (2)";

/** What the view says once the page has given up on the server. */
const LOST_TEXT =
  "Lost contact with the server. The scan may still be running; check again later.";

/** The lost state: the poll gave up after repeated failures (#27). */
const LOST: AdminScanViewState = { status: "lost" };

/**
 * Builds a form state with a usable token and nothing in flight, changed by
 * `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function form(overrides: Partial<FormState> = {}): FormState {
  return {
    status: "form",
    adminToken: ADMIN_TOKEN,
    starting: false,
    ...overrides,
  };
}

/**
 * Builds a running state with every count known, changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function running(overrides: Partial<RunningState> = {}): RunningState {
  return {
    status: "running",
    filesSeen: 412,
    filesAdded: 3,
    filesUpdated: 1,
    filesRemoved: 0,
    ...overrides,
  };
}

/**
 * Builds a completed state for {@link LIBRARIES} with two unmatched files
 * counted but none listed, changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function completed(overrides: Partial<CompletedState> = {}): CompletedState {
  return {
    status: "completed",
    libraries: LIBRARIES,
    unmatchedCount: 2,
    unmatched: [],
    unmatchedTruncated: false,
    ...overrides,
  };
}

/**
 * An episode the Series library (`lib-2`) could not place, for a reason the
 * server sends, so it has a hint.
 */
const EPISODE_ENTRY: UnmatchedEntry = {
  path: "Show/Episode 01.mkv",
  reason: "no season folder above the file",
  libraryId: "lib-2",
};

/**
 * A file with no `libraryId`, so no library name is shown for it, for a
 * reason the server never sends, so it has no hint.
 */
const ORPHAN_ENTRY: UnmatchedEntry = {
  path: "loose/clip.mkv",
  reason: "not a recognised title",
};

/** The text a truncated list's note starts with. */
const TRUNCATION_PREFIX = "Showing the first";

/**
 * Returns the one `details` element in `container`, failing the test when
 * there is not exactly one.
 *
 * @param container - The render's container.
 * @returns The disclosure.
 */
function disclosure(container: HTMLElement): HTMLDetailsElement {
  const all = container.querySelectorAll("details");
  expect(all.length).toBe(1);
  return all[0] as HTMLDetailsElement;
}

/**
 * The direct items of the list named `Unmatched files` inside `scope`. The
 * list sits in a closed `details`, so hidden elements are included in the
 * query: whether jsdom counts a closed disclosure's content as hidden is not
 * what these tests are about.
 *
 * @param scope - The element to search.
 * @returns Its `li` children, in order.
 */
function unmatchedItems(scope: HTMLElement): HTMLElement[] {
  const list = within(scope).getByRole("list", {
    name: "Unmatched files",
    hidden: true,
  });
  return Array.from(list.children).filter(
    (child): child is HTMLElement => child.tagName === "LI",
  );
}

/**
 * Builds a failed state with {@link SCAN_ERROR} and the first library
 * reconciled, changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function failed(overrides: Partial<FailedState> = {}): FailedState {
  return {
    status: "failed",
    error: SCAN_ERROR,
    libraries: LIBRARIES.slice(0, 1),
    ...overrides,
  };
}

/** One of every state the view can be given, for the checks that span them all. */
const EVERY_STATE: AdminScanViewState[] = [
  form({ adminToken: "" }),
  form(),
  form({ starting: true }),
  form({ error: "unauthorized" }),
  form({ error: "failed" }),
  { status: "running" },
  running(),
  completed(),
  failed(),
  failed({ error: null, libraries: [] }),
  LOST,
];

/** The three callbacks a render was given, each a mock to count calls on. */
interface Callbacks {
  /** Mock for `onAdminTokenChange`. */
  onAdminTokenChange: Mock<(token: string) => void>;
  /** Mock for `onStart`. */
  onStart: Mock<() => void>;
  /** Mock for `onDone`. */
  onDone: Mock<() => void>;
}

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  localStorage.clear();
  sessionStorage.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/**
 * Renders the view in `state` with a fresh mock for every callback.
 *
 * @param state - The state to show.
 * @returns The render's container, a function that rerenders the same view
 *   in another state with the same callbacks, and the callback mocks.
 */
function renderView(state: AdminScanViewState): {
  container: HTMLElement;
  rerender: (next: AdminScanViewState) => void;
} & Callbacks {
  const callbacks: Callbacks = {
    onAdminTokenChange: vi.fn<(token: string) => void>(),
    onStart: vi.fn<() => void>(),
    onDone: vi.fn<() => void>(),
  };
  const { container, rerender } = render(
    <AdminScanView state={state} {...callbacks} />,
  );
  return {
    container,
    rerender: (next) => rerender(<AdminScanView state={next} {...callbacks} />),
    ...callbacks,
  };
}

/**
 * Returns the admin-token field by its label. A password input has no
 * `textbox` role, so it is found by its label rather than by role.
 *
 * @returns The input labelled `Admin token`.
 */
function tokenField(): HTMLInputElement {
  return screen.getByLabelText<HTMLInputElement>("Admin token");
}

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

/**
 * Returns the form the admin-token field belongs to, failing the test when
 * the field is not inside one.
 *
 * @returns The field's form.
 */
function startForm(): HTMLFormElement {
  const owner = tokenField().form;
  expect(owner).not.toBeNull();
  return owner as HTMLFormElement;
}

/**
 * The text of each direct item of the list named `Libraries`.
 *
 * @returns Each `li`'s `textContent`, in order.
 */
function libraryRows(): (string | null)[] {
  const list = screen.getByRole("list", { name: "Libraries" });
  return Array.from(list.children)
    .filter((child) => child.tagName === "LI")
    .map((item) => item.textContent);
}

describe("AdminScanView", () => {
  it.each(EVERY_STATE)(
    "shows the $status state in a region headed Rescan library, linking to the pairing screen",
    (state) => {
      // Asserts: region named Rescan library; level-2 heading text; the Issue a pairing code link's href.
      renderView(state);

      expect(
        screen.getByRole("region", { name: "Rescan library" }),
      ).not.toBeNull();
      expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
        "Rescan library",
      );
      expect(
        screen
          .getByRole("link", { name: "Issue a pairing code" })
          .getAttribute("href"),
      ).toBe("#/admin/pairing");
    },
  );

  describe("form", () => {
    it("takes the admin token in an unremembered password field, in one form with Rescan library", () => {
      // Asserts: Admin token type, autocomplete, value, value attribute and the form's HTML; Rescan library disabled flag; both share one form.
      renderView(form());

      expect(tokenField().type).toBe("password");
      expect(tokenField().getAttribute("autocomplete")).toBe("new-password");
      expect(tokenField().value).toBe(ADMIN_TOKEN);
      expect(tokenField().getAttribute("value")).toBeNull();
      expect(startForm().outerHTML).not.toContain(ADMIN_TOKEN);
      expect(startButton().disabled).toBe(false);
      expect(startButton().form).toBe(startForm());
    });

    it.each([
      { label: "a new token", typed: "admin-other" },
      { label: "a cleared token", typed: "" },
    ])("reports $label to onAdminTokenChange", ({ typed }) => {
      // Asserts: onAdminTokenChange call count and argument; onStart call count.
      const { onAdminTokenChange, onStart } = renderView(form());

      fireEvent.change(tokenField(), { target: { value: typed } });

      expect(onAdminTokenChange).toHaveBeenCalledTimes(1);
      expect(onAdminTokenChange).toHaveBeenCalledWith(typed);
      expect(onStart).not.toHaveBeenCalled();
    });

    it("starts once and does not navigate when Rescan library is clicked", () => {
      // Asserts: onStart call count; defaultPrevented of each submit reaching document.
      const submits = watchSubmits();
      const { onStart } = renderView(form());

      fireEvent.click(startButton());

      expect(onStart).toHaveBeenCalledTimes(1);
      expect(submits).toEqual([true]);
    });

    it("starts once and does not navigate when the form is submitted with Enter", () => {
      // Asserts: onStart call count; dispatch result of submit (false = default prevented).
      const { onStart } = renderView(form());

      // jsdom does not implement implicit submission on Enter, so the submit
      // event Enter would raise is dispatched on the form directly.
      const notPrevented = fireEvent.submit(startForm());

      expect(onStart).toHaveBeenCalledTimes(1);
      expect(notPrevented).toBe(false);
    });

    it.each([
      { label: "for an empty token", state: form({ adminToken: "" }) },
      {
        label: "for a token of only spaces",
        state: form({ adminToken: "  " }),
      },
      { label: "while starting", state: form({ starting: true }) },
    ])("disables Rescan library $label and starts nothing", ({ state }) => {
      // Asserts: Rescan library disabled flag; onStart call count after a click and after a form submit.
      const { onStart } = renderView(state);

      expect(startButton().disabled).toBe(true);

      fireEvent.click(startButton());
      const notPrevented = fireEvent.submit(startForm());

      expect(onStart).not.toHaveBeenCalled();
      expect(notPrevented).toBe(false);
    });

    it("enables Rescan library for a token with surrounding spaces", () => {
      // Asserts: Rescan library disabled flag.
      renderView(form({ adminToken: " admin-x " }));

      expect(startButton().disabled).toBe(false);
    });

    it.each(FORM_ERROR_KINDS)(
      "shows the %s error in an alert, keeping the token, and not the other error",
      (error) => {
        // Asserts: alert textContent; absence of the other message; Admin token value.
        renderView(form({ error }));

        expect(screen.getByRole("alert").textContent).toBe(FORM_ERRORS[error]);
        for (const other of FORM_ERROR_KINDS.filter((e) => e !== error)) {
          expect(screen.queryByText(FORM_ERRORS[other]), other).toBeNull();
        }
        expect(tokenField().value).toBe(ADMIN_TOKEN);
      },
    );

    it("shows no error message when there is none", () => {
      // Asserts: absence of both form error messages and of an alert.
      renderView(form());

      for (const kind of FORM_ERROR_KINDS) {
        expect(screen.queryByText(FORM_ERRORS[kind]), kind).toBeNull();
      }
      expect(screen.queryByRole("alert")).toBeNull();
    });
  });

  describe("running", () => {
    it("says Scanning… alone in a status before any count is known, with no form and no button", () => {
      // Asserts: status textContent; absence of the Admin token field and of any button.
      renderView({ status: "running" });

      expect(screen.getByRole("status").textContent).toBe("Scanning…");
      expect(screen.queryByLabelText("Admin token")).toBeNull();
      expect(screen.queryAllByRole("button").length).toBe(0);
    });

    it("says Scanning… with the files found, added, updated and removed so far", () => {
      // Asserts: status textContent holds Scanning… and the counts sentence.
      renderView(running());

      const status = screen.getByRole("status").textContent;
      expect(status).toContain("Scanning…");
      expect(status).toContain(
        "Found 412 files, 3 added, 1 updated, 0 removed.",
      );
    });
  });

  describe("progress bar", () => {
    it.each([
      { label: "before any count is known", state: { status: "running" } },
      { label: "with counts", state: running() },
    ] satisfies { label: string; state: AdminScanViewState }[])(
      "shows an indeterminate Scan progress bar outside the status while running $label",
      ({ state }) => {
        // Asserts: progressbar named Scan progress; its tagName; absence of its value attribute; the status does not contain it.
        renderView(state);

        const bar = screen.getByRole("progressbar", { name: "Scan progress" });
        expect(bar.tagName).toBe("PROGRESS");
        expect(bar.hasAttribute("value")).toBe(false);
        expect(screen.getByRole("status").contains(bar)).toBe(false);
      },
    );

    it.each(EVERY_STATE.filter((state) => state.status !== "running"))(
      "shows no progress bar in the $status state",
      (state) => {
        // Asserts: absence of the progressbar role.
        renderView(state);

        expect(screen.queryByRole("progressbar")).toBeNull();
      },
    );
  });

  describe("completed", () => {
    it("says the scan is complete and lists each library with its counts and the unmatched total", () => {
      // Asserts: the text Scan complete.; the Libraries list's item texts; the isolates hold the names; the text Unmatched files: 2.
      const { container } = renderView(completed());

      expect(screen.getByText("Scan complete.")).not.toBeNull();
      expect(libraryRows()).toEqual(LIBRARY_ROWS);
      expect(isolatedTexts(container)).toEqual(["Movies", "Series"]);
      expect(
        screen.getByText(byWholeText("Unmatched files: 2")),
      ).not.toBeNull();
    });

    it.each([
      { label: "a Hebrew name", name: HEBREW_NAME },
      { label: "markup", name: "<b>x</b>" },
    ])(
      "draws $label as a library name literally in its own isolate",
      ({ name }) => {
        // Asserts: the isolates' text; the count of <b> elements.
        const { container } = renderView(
          completed({ libraries: [{ ...MOVIES_LIBRARY, name }] }),
        );

        expect(isolatedTexts(container)).toEqual([name]);
        expect(container.querySelectorAll("b").length).toBe(0);
      },
    );
  });

  describe("unmatched files", () => {
    it("offers the unmatched files in a closed Show unmatched files disclosure, one item per entry in order", () => {
      // Asserts: details count; details open flag; summary textContent; the Unmatched files list inside the details; its li count and order; the text Unmatched files: 2.
      const { container } = renderView(
        completed({ unmatched: [EPISODE_ENTRY, ORPHAN_ENTRY] }),
      );

      const details = disclosure(container);
      expect(details.open).toBe(false);
      expect(details.querySelector("summary")?.textContent).toBe(
        "Show unmatched files",
      );
      const items = unmatchedItems(details);
      expect(items.map((item) => isolatedTexts(item))).toEqual([
        ["Series", EPISODE_ENTRY.path, EPISODE_ENTRY.reason],
        [ORPHAN_ENTRY.path, ORPHAN_ENTRY.reason],
      ]);
      expect(
        screen.getByText(byWholeText("Unmatched files: 2")),
      ).not.toBeNull();
    });

    it.each([
      { label: "a libraryId no library has", libraryId: "lib-unknown" },
      { label: "no libraryId", libraryId: undefined },
    ])(
      "shows only the path and reason in isolates for $label",
      ({ libraryId }) => {
        // Asserts: the item's isolates' text.
        const { container } = renderView(
          completed({ unmatched: [{ ...EPISODE_ENTRY, libraryId }] }),
        );

        const [item] = unmatchedItems(container);
        expect(isolatedTexts(item as HTMLElement)).toEqual([
          EPISODE_ENTRY.path,
          EPISODE_ENTRY.reason,
        ]);
      },
    );

    it("draws markup in a path and a reason literally in their isolates", () => {
      // Asserts: the item's isolates' text; the count of <b> elements.
      const { container } = renderView(
        completed({
          unmatched: [{ path: "<b>x</b>.mkv", reason: "<b>y</b>" }],
        }),
      );

      const [item] = unmatchedItems(container);
      expect(isolatedTexts(item as HTMLElement)).toEqual([
        "<b>x</b>.mkv",
        "<b>y</b>",
      ]);
      expect(container.querySelectorAll("b").length).toBe(0);
    });

    it("reads No path given, as plain text, for an entry with an empty path", () => {
      // Asserts: the item's textContent holds No path given; the item's isolates' text (library name and reason only).
      const { container } = renderView(
        completed({
          unmatched: [
            {
              path: "",
              reason: "library root is empty",
              libraryId: "lib-1",
            },
          ],
        }),
      );

      const [item] = unmatchedItems(container);
      expect(item?.textContent).toContain("No path given");
      expect(isolatedTexts(item as HTMLElement)).toEqual([
        "Movies",
        "library root is empty",
      ]);
    });

    it("says it shows the first entries of the total when the list was truncated", () => {
      // Asserts: inside the details, the element whose whole text is Showing the first 2 of 640.
      const { container } = renderView(
        completed({
          unmatchedCount: 640,
          unmatched: [EPISODE_ENTRY, ORPHAN_ENTRY],
          unmatchedTruncated: true,
        }),
      );

      expect(
        within(disclosure(container)).getByText(
          byWholeText("Showing the first 2 of 640."),
        ),
      ).not.toBeNull();
    });

    it("says nothing about truncation when the list is whole", () => {
      // Asserts: the details exist; the container's textContent holds no Showing the first.
      const { container } = renderView(
        completed({ unmatched: [EPISODE_ENTRY, ORPHAN_ENTRY] }),
      );

      disclosure(container);
      expect(container.textContent).not.toContain(TRUNCATION_PREFIX);
    });

    it("adds a plain-text How to fix line to an entry whose reason the server sends", () => {
      // Asserts: inside the item, the element whose whole text is How to fix: plus the hint; the item's isolates' text.
      const { container } = renderView(
        completed({ unmatched: [EPISODE_ENTRY] }),
      );
      const hint = unmatchedHint(EPISODE_ENTRY.reason);

      const [item] = unmatchedItems(container);
      expect(hint).toBeDefined();
      expect(
        within(item as HTMLElement).getByText(
          byWholeText(`How to fix: ${hint ?? ""}`),
        ),
      ).not.toBeNull();
      expect(isolatedTexts(item as HTMLElement)).toEqual([
        "Series",
        EPISODE_ENTRY.path,
        EPISODE_ENTRY.reason,
      ]);
    });

    it("adds no How to fix line to an entry whose reason the server never sends", () => {
      // Asserts: the item's textContent holds no How to fix.
      const { container } = renderView(
        completed({ unmatched: [ORPHAN_ENTRY] }),
      );

      const [item] = unmatchedItems(container);
      expect(item?.textContent).not.toContain("How to fix");
    });

    it("shows no disclosure and no unmatched list when no entries are listed, keeping the total", () => {
      // Asserts: count of details elements; absence of the Unmatched files list; the text Unmatched files: 2.
      const { container } = renderView(completed());

      expect(container.querySelectorAll("details").length).toBe(0);
      expect(
        screen.queryByRole("list", { name: "Unmatched files", hidden: true }),
      ).toBeNull();
      expect(
        screen.getByText(byWholeText("Unmatched files: 2")),
      ).not.toBeNull();
    });
  });

  describe("failed", () => {
    it("says the scan failed, quotes the server's reason in an isolate, and lists what it reconciled", () => {
      // Asserts: the text Scan failed.; the error among the isolates' text; the Libraries list's item texts.
      const { container } = renderView(failed());

      expect(screen.getByText("Scan failed.")).not.toBeNull();
      expect(isolatedTexts(container)).toContain(SCAN_ERROR);
      expect(libraryRows()).toEqual(LIBRARY_ROWS.slice(0, 1));
    });

    it("says only Scan failed. when the server gave no reason, and lists nothing when nothing was reconciled", () => {
      // Asserts: the text Scan failed.; no isolates; no list named Libraries.
      const { container } = renderView(failed({ error: null, libraries: [] }));

      expect(screen.getByText("Scan failed.")).not.toBeNull();
      expect(isolatedTexts(container)).toEqual([]);
      expect(screen.queryByRole("list", { name: "Libraries" })).toBeNull();
    });
  });

  describe("lost", () => {
    it("says contact with the server was lost, with Done alone and no form", () => {
      // Asserts: the lost-contact text; absence of the status role and of the Admin token field; the buttons' names.
      renderView(LOST);

      expect(screen.getByText(LOST_TEXT)).not.toBeNull();
      expect(screen.queryByRole("status")).toBeNull();
      expect(screen.queryByLabelText("Admin token")).toBeNull();
      expect(
        screen.queryAllByRole("button").map((button) => button.textContent),
      ).toEqual(["Done"]);
    });
  });

  it.each([
    { label: "completed", state: completed() },
    { label: "failed", state: failed() },
    { label: "lost", state: LOST },
  ])(
    "offers Done once $label, reporting once when clicked, and no form",
    ({ state }) => {
      // Asserts: onDone call count before and after a click; absence of the Admin token field.
      const { onDone } = renderView(state);

      expect(onDone).not.toHaveBeenCalled();
      expect(screen.queryByLabelText("Admin token")).toBeNull();

      fireEvent.click(screen.getByRole("button", { name: "Done" }));

      expect(onDone).toHaveBeenCalledTimes(1);
    },
  );

  describe("focus", () => {
    it.each(EVERY_STATE)(
      "moves no focus on the first render of $status",
      (state) => {
        // Asserts: document.activeElement is document.body.
        renderView(state);

        expect(document.activeElement).toBe(document.body);
      },
    );

    it("focuses the status when the scan starts, the result when it completes, and the token field when the form returns", () => {
      // Asserts: document.activeElement after each rerender (status, Scan complete., Admin token).
      const { rerender } = renderView(form({ starting: true }));

      rerender(running());
      expect(document.activeElement).toBe(screen.getByRole("status"));

      rerender(completed());
      expect(document.activeElement).toBe(screen.getByText("Scan complete."));

      rerender(form({ adminToken: "" }));
      expect(document.activeElement).toBe(tokenField());
    });

    it("focuses Scan failed. when a running scan fails", () => {
      // Asserts: document.activeElement after the rerender.
      const { rerender } = renderView(running());

      rerender(failed());

      expect(document.activeElement).toBe(screen.getByText("Scan failed."));
    });

    it("focuses the lost-contact sentence when a running scan loses contact", () => {
      // Asserts: document.activeElement after the rerender.
      const { rerender } = renderView(running());

      rerender(LOST);

      expect(document.activeElement).toBe(screen.getByText(LOST_TEXT));
    });

    it("leaves the focus alone when the form only gains an error", () => {
      // Asserts: document.activeElement is the Admin token field after the rerender.
      const { rerender } = renderView(form({ starting: true }));
      tokenField().focus();

      rerender(form({ error: "failed" }));

      expect(document.activeElement).toBe(tokenField());
    });

    it("leaves the focus alone when a running scan only gains counts", () => {
      // Asserts: document.activeElement is the Issue a pairing code link after the rerender.
      const { rerender } = renderView({ status: "running" });
      const link = screen.getByRole("link", { name: "Issue a pairing code" });
      link.focus();

      rerender(running());

      expect(document.activeElement).toBe(link);
    });
  });

  it.each(EVERY_STATE)(
    "persists nothing and fetches nothing in the $status state",
    (state) => {
      // Asserts: localStorage.length, sessionStorage.length, stubbed fetch call count.
      const fetchMock = vi.fn<typeof fetch>();
      vi.stubGlobal("fetch", fetchMock);
      renderView(state);

      for (const button of screen.queryAllByRole("button")) {
        fireEvent.click(button);
      }

      expect(localStorage.length).toBe(0);
      expect(sessionStorage.length).toBe(0);
      expect(fetchMock).not.toHaveBeenCalled();
    },
  );
});
