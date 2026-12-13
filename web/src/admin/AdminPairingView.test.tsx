/**
 * Tests for `AdminPairingView`, the stateless view of the operator's pairing
 * screen (#1007): it renders the one `AdminPairingViewState` it is given and
 * reports the operator's actions through its five callbacks.
 *
 * Scenarios and the attributes each one checks:
 * 1. Every state sits in a region named by its heading: the region found by
 *    the accessible name `Issue a pairing code` and the level-2 heading's text.
 * 2. The form holds both fields and the button in one form: the field found
 *    by the label `Admin token`, its `type` (`password`), its `autocomplete`
 *    (`new-password`, which password managers honour) and `value`, with no
 *    `value` attribute and the token absent from the form's HTML; the textbox named `Device name`, its `value` and
 *    `maxLength` (64); the button named `Issue code`, its `disabled` flag, and
 *    that all three share one non-null `form`; after a rerender with another
 *    token, then an empty one, the field's `value` follows the state and it
 *    still has no `value` attribute (#23).
 * 3. Typing reports the field's new value: `onAdminTokenChange` and
 *    `onDeviceNameChange` call counts and arguments, and `onIssue`'s call count.
 * 4. Clicking `Issue code` issues once without navigating: `onIssue` call count
 *    and the `defaultPrevented` flag of every `submit` reaching `document`.
 * 5. Submitting the form (Enter) issues once without navigating: `onIssue` call
 *    count and the return value of dispatching `submit`.
 * 6. `Issue code` is disabled for an empty or blank token or name and while
 *    issuing, and then issues nothing: the button's `disabled` flag and
 *    `onIssue` call count after a click and a form submit; a token and a name
 *    with surrounding spaces enable it.
 * 7. Both fields are read-only while issuing, and editable otherwise: each
 *    field's `readOnly` flag.
 * 8. Each form error shows its own message in an alert, and none of the
 *    others: the `alert` role's `textContent`, the absence of the other two
 *    messages, and the fields' `value`s; with no error, none of the three.
 * 9. Issued shows the code in groups of four: the number of `<code>` elements
 *    (1) and its `textContent`, for a 32-character code, one with a short last
 *    group, one of exactly four, and one shorter than four.
 * 10. Issued names the device in its own isolate, Latin, Hebrew and markup
 *     alike: the text `Code for`, an isolate (`bdi[dir="auto"]`) whose
 *     `textContent` is exactly the name, and the number of `<b>` elements.
 * 11. Issued says when the code expires: the text `Expires at` and the `<time>`
 *     element's `datetime` attribute (the state's `expiresAt`).
 * 12. Issued offers Copy and Done, each reporting once: `onCopy` and `onDone`
 *     call counts after render (0) and after one click (1), and the absence of
 *     the `Admin token` field and the `Issue code` button.
 * 13. The copy outcome shows its own message in a status: the `status` role's
 *     `textContent` for `copied` and `failed`, and for `idle` a `status` that
 *     is present but empty (#1290), with neither message.
 * 14. The view is stateless: per state, after rendering and pressing every
 *     button, `localStorage.length`, `sessionStorage.length` and the number of
 *     calls to a stubbed `fetch` are all 0.
 * 15. Focus moves only when the status changes (#1290): after the first
 *     render of either state `document.activeElement` is `document.body`; a
 *     rerender from form to issued focuses the `<code>` element, one from
 *     issued to form the `Admin token` field, and a rerender within the form
 *     (an error arriving) leaves the focus where it was.
 * 16. Every state links to the rescan screen (#11): the link named
 *     `Rescan library` and its `href` (`#/admin/scan`).
 *
 * Out of scope: how the states follow one another and the API call behind
 * them (`AdminPairingPage.test.tsx`), the format of the `<time>` element's own
 * text (locale-dependent), and the Storybook stories
 * (`AdminPairingView.stories.test.tsx`).
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi, type Mock } from "vitest";

import { isolatedTexts, watchSubmits } from "../testing/dom";
import {
  AdminPairingView,
  type AdminPairingViewState,
} from "./AdminPairingView";

/** The admin token typed into the form in these tests; a fixture, never a real one. */
const ADMIN_TOKEN = "admin-fixture-token";

/** The device name typed into the form in these tests. */
const DEVICE_NAME = "Kitchen iPad";

/** The contract's example `deviceCode`, 32 characters long. */
const DEVICE_CODE = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN";

/** {@link DEVICE_CODE} in groups of four, as the view must show it. */
const GROUPED_CODE = "8Qm2 vTn6 xYc0 LpJh R3sW bA7d KfZg 1EuN";

/** When {@link DEVICE_CODE} stops being accepted. */
const EXPIRES_AT = "2026-12-03T12:10:00Z";

/** A Hebrew device name ("living room iPad"), which must not reorder the text around it. */
const HEBREW_NAME = "סלון iPad";

/** The message each form error shows. */
const FORM_ERRORS = {
  unauthorized: "The admin token was not accepted.",
  failed: "Could not issue a code. Try again.",
  expired: "The code expired before it was used. Issue a new one.",
} as const;

/** The three form errors, in the order their messages are checked. */
const FORM_ERROR_KINDS = ["unauthorized", "failed", "expired"] as const;

/** The message a successful copy shows. */
const COPIED = "Copied.";

/** The message a failed copy shows. */
const COPY_FAILED = "Could not copy. Select the code instead.";

/** The form state, which takes the token and the name. */
type FormState = Extract<AdminPairingViewState, { status: "form" }>;

/** The issued state, which shows the code. */
type IssuedState = Extract<AdminPairingViewState, { status: "issued" }>;

/**
 * Builds a form state with a usable token and name and nothing in flight,
 * changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function form(overrides: Partial<FormState> = {}): FormState {
  return {
    status: "form",
    adminToken: ADMIN_TOKEN,
    deviceName: DEVICE_NAME,
    issuing: false,
    ...overrides,
  };
}

/**
 * Builds an issued state for {@link DEVICE_CODE} with nothing copied yet,
 * changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function issued(overrides: Partial<IssuedState> = {}): IssuedState {
  return {
    status: "issued",
    deviceCode: DEVICE_CODE,
    expiresAt: EXPIRES_AT,
    deviceName: DEVICE_NAME,
    copy: "idle",
    ...overrides,
  };
}

/** One of every state the view can be given, for the checks that span them all. */
const EVERY_STATE: AdminPairingViewState[] = [
  form({ adminToken: "", deviceName: "" }),
  form(),
  form({ issuing: true }),
  form({ error: "unauthorized" }),
  form({ error: "failed" }),
  form({ error: "expired" }),
  issued(),
  issued({ deviceName: HEBREW_NAME }),
  issued({ copy: "copied" }),
  issued({ copy: "failed" }),
];

/** The five callbacks a render was given, each a mock to count calls on. */
interface Callbacks {
  /** Mock for `onAdminTokenChange`. */
  onAdminTokenChange: Mock<(token: string) => void>;
  /** Mock for `onDeviceNameChange`. */
  onDeviceNameChange: Mock<(name: string) => void>;
  /** Mock for `onIssue`. */
  onIssue: Mock<() => void>;
  /** Mock for `onCopy`. */
  onCopy: Mock<() => void>;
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
function renderView(state: AdminPairingViewState): {
  container: HTMLElement;
  rerender: (next: AdminPairingViewState) => void;
} & Callbacks {
  const callbacks: Callbacks = {
    onAdminTokenChange: vi.fn<(token: string) => void>(),
    onDeviceNameChange: vi.fn<(name: string) => void>(),
    onIssue: vi.fn<() => void>(),
    onCopy: vi.fn<() => void>(),
    onDone: vi.fn<() => void>(),
  };
  const { container, rerender } = render(
    <AdminPairingView state={state} {...callbacks} />,
  );
  return {
    container,
    rerender: (next) =>
      rerender(<AdminPairingView state={next} {...callbacks} />),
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
 * Returns the device-name field by its accessible name.
 *
 * @returns The textbox labelled `Device name`.
 */
function nameField(): HTMLInputElement {
  return screen.getByRole<HTMLInputElement>("textbox", {
    name: "Device name",
  });
}

/**
 * Returns the submit button by its accessible name.
 *
 * @returns The button named `Issue code`.
 */
function issueButton(): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", {
    name: "Issue code",
  });
}

/**
 * Returns the form the admin-token field belongs to, failing the test when
 * the field is not inside one.
 *
 * @returns The field's form.
 */
function issueForm(): HTMLFormElement {
  const owner = tokenField().form;
  expect(owner).not.toBeNull();
  return owner as HTMLFormElement;
}

describe("AdminPairingView", () => {
  it.each([
    { label: "form", state: form() },
    { label: "issued", state: issued() },
  ])(
    "shows the $label state in a region headed Issue a pairing code",
    ({ state }) => {
      // Asserts: region named Issue a pairing code; level-2 heading text.
      renderView(state);

      expect(
        screen.getByRole("region", { name: "Issue a pairing code" }),
      ).not.toBeNull();
      expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
        "Issue a pairing code",
      );
    },
  );

  describe("form", () => {
    it("takes the admin token in an unremembered password field and the name in a bounded field, in one form with Issue code", () => {
      // Asserts: Admin token type, autocomplete, value, value attribute and the form's HTML; Device name value and maxLength; Issue code disabled flag; the three share one form.
      renderView(form());

      expect(tokenField().type).toBe("password");
      expect(tokenField().getAttribute("autocomplete")).toBe("new-password");
      expect(tokenField().value).toBe(ADMIN_TOKEN);
      expect(tokenField().getAttribute("value")).toBeNull();
      expect(issueForm().outerHTML).not.toContain(ADMIN_TOKEN);
      expect(nameField().value).toBe(DEVICE_NAME);
      expect(nameField().maxLength).toBe(64);
      expect(issueButton().disabled).toBe(false);
      expect(nameField().form).toBe(issueForm());
      expect(issueButton().form).toBe(issueForm());
    });

    it("shows the token a rerender gives it, and an empty one, without a value attribute", () => {
      // Asserts: Admin token value and value attribute after a rerender with another token, then with an empty one; the form's HTML.
      const { rerender } = renderView(form());

      rerender(form({ adminToken: "admin-other" }));
      expect(tokenField().value).toBe("admin-other");
      expect(tokenField().getAttribute("value")).toBeNull();
      expect(issueForm().outerHTML).not.toContain("admin-other");

      rerender(form({ adminToken: "" }));
      expect(tokenField().value).toBe("");
      expect(tokenField().getAttribute("value")).toBeNull();
    });

    it.each([
      { label: "a new token", typed: "admin-other" },
      { label: "a cleared token", typed: "" },
    ])("reports $label to onAdminTokenChange", ({ typed }) => {
      // Asserts: onAdminTokenChange call count and argument; onDeviceNameChange and onIssue call counts.
      const { onAdminTokenChange, onDeviceNameChange, onIssue } =
        renderView(form());

      fireEvent.change(tokenField(), { target: { value: typed } });

      expect(onAdminTokenChange).toHaveBeenCalledTimes(1);
      expect(onAdminTokenChange).toHaveBeenCalledWith(typed);
      expect(onDeviceNameChange).not.toHaveBeenCalled();
      expect(onIssue).not.toHaveBeenCalled();
    });

    it.each([
      { label: "a new name", typed: "Bedroom TV" },
      { label: "a cleared name", typed: "" },
    ])("reports $label to onDeviceNameChange", ({ typed }) => {
      // Asserts: onDeviceNameChange call count and argument; onAdminTokenChange and onIssue call counts.
      const { onAdminTokenChange, onDeviceNameChange, onIssue } =
        renderView(form());

      fireEvent.change(nameField(), { target: { value: typed } });

      expect(onDeviceNameChange).toHaveBeenCalledTimes(1);
      expect(onDeviceNameChange).toHaveBeenCalledWith(typed);
      expect(onAdminTokenChange).not.toHaveBeenCalled();
      expect(onIssue).not.toHaveBeenCalled();
    });

    it("issues once and does not navigate when Issue code is clicked", () => {
      // Asserts: onIssue call count; defaultPrevented of each submit reaching document.
      const submits = watchSubmits();
      const { onIssue } = renderView(form());

      fireEvent.click(issueButton());

      expect(onIssue).toHaveBeenCalledTimes(1);
      expect(submits).toEqual([true]);
    });

    it("issues once and does not navigate when the form is submitted with Enter", () => {
      // Asserts: onIssue call count; dispatch result of submit (false = default prevented).
      const { onIssue } = renderView(form());

      // jsdom does not implement implicit submission on Enter, so the submit
      // event Enter would raise is dispatched on the form directly.
      const notPrevented = fireEvent.submit(issueForm());

      expect(onIssue).toHaveBeenCalledTimes(1);
      expect(notPrevented).toBe(false);
    });

    it.each([
      { label: "for an empty token", state: form({ adminToken: "" }) },
      {
        label: "for a token of only spaces",
        state: form({ adminToken: "   " }),
      },
      { label: "for an empty name", state: form({ deviceName: "" }) },
      { label: "for a name of only spaces", state: form({ deviceName: "  " }) },
      { label: "while issuing", state: form({ issuing: true }) },
    ])("disables Issue code $label and issues nothing", ({ state }) => {
      // Asserts: Issue code disabled flag; onIssue call count after a click and after a form submit.
      const { onIssue } = renderView(state);

      expect(issueButton().disabled).toBe(true);

      fireEvent.click(issueButton());
      const notPrevented = fireEvent.submit(issueForm());

      expect(onIssue).not.toHaveBeenCalled();
      expect(notPrevented).toBe(false);
    });

    it("enables Issue code for a token and a name with surrounding spaces", () => {
      // Asserts: Issue code disabled flag.
      renderView(form({ adminToken: " admin-x ", deviceName: " iPad " }));

      expect(issueButton().disabled).toBe(false);
    });

    it("makes both fields read-only while issuing, and editable otherwise", () => {
      // Asserts: readOnly of Admin token and Device name with issuing true, then false.
      renderView(form({ issuing: true }));
      expect(tokenField().readOnly).toBe(true);
      expect(nameField().readOnly).toBe(true);
      cleanup();

      renderView(form({ issuing: false }));
      expect(tokenField().readOnly).toBe(false);
      expect(nameField().readOnly).toBe(false);
    });

    it.each(FORM_ERROR_KINDS)(
      "shows the %s error in an alert, keeping both fields, and none of the other errors",
      (error) => {
        // Asserts: alert textContent; absence of the other two messages; Admin token and Device name values; Admin token aria-invalid and the element its aria-describedby names (only for unauthorized).
        renderView(form({ error }));

        expect(screen.getByRole("alert").textContent).toBe(FORM_ERRORS[error]);
        for (const other of FORM_ERROR_KINDS.filter((e) => e !== error)) {
          expect(screen.queryByText(FORM_ERRORS[other]), other).toBeNull();
        }
        expect(tokenField().value).toBe(ADMIN_TOKEN);
        expect(nameField().value).toBe(DEVICE_NAME);
        const refused = error === "unauthorized";
        expect(tokenField().getAttribute("aria-invalid")).toBe(String(refused));
        const describedBy = tokenField().getAttribute("aria-describedby");
        expect(
          describedBy === null
            ? null
            : document.getElementById(describedBy)?.textContent,
        ).toBe(refused ? FORM_ERRORS[error] : null);
      },
    );

    it("shows no error message when there is none", () => {
      // Asserts: absence of all three form error messages.
      renderView(form());

      for (const kind of FORM_ERROR_KINDS) {
        expect(screen.queryByText(FORM_ERRORS[kind]), kind).toBeNull();
      }
    });
  });

  describe("issued", () => {
    it.each([
      { label: "a 32-character code", code: DEVICE_CODE, shown: GROUPED_CODE },
      {
        label: "a short last group",
        code: "abcdefghij",
        shown: "abcd efgh ij",
      },
      { label: "exactly four characters", code: "abcd", shown: "abcd" },
      { label: "fewer than four characters", code: "abc", shown: "abc" },
    ])(
      "shows $label in groups of four in one code element",
      ({ code, shown }) => {
        // Asserts: number of <code> elements; its textContent.
        const { container } = renderView(issued({ deviceCode: code }));

        const codes = container.querySelectorAll("code");
        expect(codes.length).toBe(1);
        expect(codes[0]?.textContent).toBe(shown);
      },
    );

    it.each([
      { label: "a Latin name", deviceName: DEVICE_NAME },
      { label: "a Hebrew name", deviceName: HEBREW_NAME },
    ])(
      "names the device, as $label, in its own isolate after Code for",
      ({ deviceName }) => {
        // Asserts: the text Code for; an isolate whose textContent is exactly the name.
        const { container } = renderView(issued({ deviceName }));

        expect(screen.getByText(/Code for/)).not.toBeNull();
        expect(isolatedTexts(container)).toContain(deviceName);
      },
    );

    it("shows markup in a device name literally inside its isolate", () => {
      // Asserts: count of <b> elements; textContent of the bdi[dir=auto] isolates.
      const { container } = renderView(issued({ deviceName: "<b>x</b>" }));

      expect(container.querySelectorAll("b").length).toBe(0);
      expect(isolatedTexts(container)).toContain("<b>x</b>");
    });

    it("says when the code expires in a time element dated expiresAt", () => {
      // Asserts: the text Expires at; the <time> element's datetime attribute.
      const { container } = renderView(issued());

      expect(screen.getByText(/Expires at/)).not.toBeNull();
      expect(container.querySelector("time")?.getAttribute("datetime")).toBe(
        EXPIRES_AT,
      );
    });

    it("offers Copy and Done, each reporting once when clicked, and no form", () => {
      // Asserts: onCopy and onDone call counts before and after a click each; absence of Admin token field and Issue code button.
      const { onCopy, onDone } = renderView(issued());

      expect(onCopy).not.toHaveBeenCalled();
      expect(onDone).not.toHaveBeenCalled();
      expect(screen.queryByLabelText("Admin token")).toBeNull();
      expect(screen.queryByRole("button", { name: "Issue code" })).toBeNull();

      fireEvent.click(screen.getByRole("button", { name: "Copy" }));
      expect(onCopy).toHaveBeenCalledTimes(1);
      expect(onDone).not.toHaveBeenCalled();

      fireEvent.click(screen.getByRole("button", { name: "Done" }));
      expect(onDone).toHaveBeenCalledTimes(1);
      expect(onCopy).toHaveBeenCalledTimes(1);
    });

    it.each([
      { copy: "copied", shown: COPIED },
      { copy: "failed", shown: COPY_FAILED },
    ] as const)(
      "shows $shown in a status for copy $copy",
      ({ copy, shown }) => {
        // Asserts: status role textContent.
        renderView(issued({ copy }));

        expect(screen.getByRole("status").textContent).toBe(shown);
      },
    );

    it("keeps an empty status and no copy message before a copy", () => {
      // Asserts: status role textContent; absence of both copy messages.
      renderView(issued({ copy: "idle" }));

      expect(screen.getByRole("status").textContent).toBe("");
      expect(screen.queryByText(COPIED)).toBeNull();
      expect(screen.queryByText(COPY_FAILED)).toBeNull();
    });
  });

  describe("focus", () => {
    it.each([
      { label: "form", state: form() },
      { label: "issued", state: issued() },
    ])("moves no focus on the first render of $label", ({ state }) => {
      // Asserts: document.activeElement is document.body.
      renderView(state);

      expect(document.activeElement).toBe(document.body);
    });

    it("focuses the code when the form gives way to it, and the token field when it gives way back", () => {
      // Asserts: document.activeElement after each rerender (<code>, then Admin token).
      const { container, rerender } = renderView(form());

      rerender(issued());
      expect(document.activeElement).toBe(container.querySelector("code"));

      rerender(form());
      expect(document.activeElement).toBe(tokenField());
    });

    it("leaves the focus alone when the form only gains an error", () => {
      // Asserts: document.activeElement is the Device name field after the rerender.
      const { rerender } = renderView(form({ issuing: true }));
      nameField().focus();

      rerender(form({ error: "failed" }));

      expect(document.activeElement).toBe(nameField());
    });
  });

  it.each(EVERY_STATE)(
    "links Rescan library to the rescan screen in the $status state",
    (state) => {
      // Asserts: the link named Rescan library and its href.
      renderView(state);

      expect(
        screen
          .getByRole("link", { name: "Rescan library" })
          .getAttribute("href"),
      ).toBe("#/admin/scan");
    },
  );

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
