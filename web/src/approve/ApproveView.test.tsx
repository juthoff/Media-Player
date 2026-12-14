/**
 * Tests for `ApproveView`, the stateless view of the approval page in the
 * Home Assistant sidebar (#5): it renders the one `ApproveViewState` it is
 * given and reports what the household member did through its five
 * callbacks.
 *
 * Scenarios and the attributes each one checks:
 * 1. Every state sits in a region named by its heading: the region found by
 *    the accessible name `Approve a device` and the level-2 heading's text.
 * 2. Entry asks for the user code in one form: the textbox named `User code`,
 *    its `value` (the state's `userCode`), and that it and the button named
 *    `Continue` share one non-null `form`.
 * 3. Typing reports the field's new value: `onUserCodeChange` call count and
 *    argument, for a code and for a cleared field, and `onContinue`'s call
 *    count (zero).
 * 4. Clicking `Continue` continues once without navigating: `onContinue` call
 *    count and the `defaultPrevented` flag of every `submit` reaching
 *    `document`; submitting the form (Enter) does the same: the call count
 *    and the return value of dispatching `submit`.
 * 5. `Continue` is disabled for an empty or blank code and while busy, and
 *    then continues nothing: its `disabled` flag, and `onContinue` call count
 *    after a click and after a form submit; a code with surrounding spaces
 *    enables it.
 * 6. Each error shows its own fixed words in an alert and none of the
 *    others, in entry and in confirm alike: the `alert` role's `textContent`
 *    and the absence of every other message; with no error, no `alert`.
 *    Among them (#25): `invalid` says `That is not a valid code. Check it and
 *    try again.`, `already` says `That code was already used, or matches more
 *    than one waiting device. Ask the device for a new code.`, and
 *    `misdirected` says `The server does not answer under this address. Open
 *    Media Player from its usual address.`
 * 7. A rate limit says how long to wait when the server said so: the
 *    `alert`'s `textContent` for `retryAfterSeconds` 30 (`Try again in 30
 *    seconds.`), 1 (`Try again in 1 second.`), 0 and none (the bare
 *    message).
 * 8. Confirm asks about the device by name, in its own isolate: an element
 *    whose whole text is `Pair <name>?`, an isolate (`bdi[dir="auto"]`)
 *    whose `textContent` is exactly the name, for a Latin, a Hebrew and a
 *    markup name, and the number of `<b>` elements (zero).
 * 9. Confirm warns and says when the code expires: the text `Only approve a
 *    device you are holding.`, and the `<time>` element's `datetime`
 *    attribute (the state's `expiresAt`).
 * 10. Confirm offers Approve and Cancel, each reporting once, and no code
 *     field: `onApprove` and `onCancel` call counts before and after a click
 *     each, and the absence of the `User code` textbox and `Continue`.
 * 11. Approve does nothing while busy: its `disabled` flag and `onApprove`'s
 *     call count after a click. Cancel does nothing while busy either, since
 *     an approval in flight may already have landed: its `disabled` flag, and
 *     the call counts of `onCancel` and `onApprove` after a click.
 * 12. Approved says the device will connect, names it, and offers Done:
 *     the text `The device will connect in a few seconds.`, the isolates'
 *     text (the name), the absence of the `User code` textbox and of
 *     `Approve`, and `onDone`'s call count before and after a click.
 * 13. Focus moves only when the status changes, as `AdminPairingView`'s
 *     does: after the first render of any state `document.activeElement` is
 *     `document.body`; from entry to confirm it is the element whose whole
 *     text is `Pair <name>?`, with `tabIndex` -1; from confirm to approved
 *     it is an element holding `The device will connect in a few seconds.`,
 *     with `tabIndex` -1; from confirm or approved back to entry it is the
 *     `User code` field; an error arriving in entry leaves it where it was;
 *     a busy confirmation coming back with an error puts it on `Approve`
 *     (#26), and coming back without one moves nothing.
 * 14. The view is stateless: per state, after rendering and pressing every
 *     button, `localStorage.length`, `sessionStorage.length` and the number
 *     of calls to a stubbed `fetch` are all 0.
 *
 * Out of scope: how the states follow one another and the API calls behind
 * them (`ApprovePage.test.tsx`), the `<time>` element's own text
 * (locale-dependent), and the Storybook stories
 * (`ApproveView.stories.test.tsx`).
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi, type Mock } from "vitest";

import { byWholeText, isolatedTexts, watchSubmits } from "../testing/dom";
import { ApproveView, type ApproveViewState } from "./ApproveView";

/** The user code typed in these tests, as a waiting device shows it. */
const USER_CODE = "KRPD-9F4T";

/** The waiting device's name, as `previewPairing` reports it. */
const DEVICE_NAME = "Bedroom TV";

/** When the waiting device's code stops being accepted. */
const EXPIRES_AT = "2026-12-13T12:10:00Z";

/** A Hebrew device name ("living room iPad"), which must not reorder the text around it. */
const HEBREW_NAME = "סלון iPad";

/** The exact warning confirm shows before Approve. */
const HOLDING_WARNING = "Only approve a device you are holding.";

/** The exact sentence approved shows. */
const WILL_CONNECT = "The device will connect in a few seconds.";

/** The fixed words each error shows; never the error's own message. */
const ERRORS = {
  invalid: "That is not a valid code. Check it and try again.",
  unknown: "The code is unknown or has expired.",
  already:
    "That code was already used, or matches more than one waiting device. Ask the device for a new code.",
  rateLimited: "Too many attempts.",
  notAllowed: "Not allowed. Open Media Player from the Home Assistant sidebar.",
  misdirected:
    "The server does not answer under this address. Open Media Player from its usual address.",
  failed: "Could not reach the server. Try again.",
} as const;

/** Every error a state can carry, in the order their messages are checked. */
const ERROR_KINDS = [
  "invalid",
  "unknown",
  "already",
  "rateLimited",
  "notAllowed",
  "misdirected",
  "failed",
] as const;

/** The entry state, which takes the user code. */
type EntryState = Extract<ApproveViewState, { status: "entry" }>;

/** The confirm state, which names the waiting device. */
type ConfirmState = Extract<ApproveViewState, { status: "confirm" }>;

/** The approved state, which says the device will connect. */
type ApprovedState = Extract<ApproveViewState, { status: "approved" }>;

/**
 * Builds an entry state holding {@link USER_CODE} with nothing in flight,
 * changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function entry(overrides: Partial<EntryState> = {}): EntryState {
  return { status: "entry", userCode: USER_CODE, busy: false, ...overrides };
}

/**
 * Builds a confirm state for {@link DEVICE_NAME} with nothing in flight,
 * changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function confirm(overrides: Partial<ConfirmState> = {}): ConfirmState {
  return {
    status: "confirm",
    userCode: USER_CODE,
    deviceName: DEVICE_NAME,
    expiresAt: EXPIRES_AT,
    busy: false,
    ...overrides,
  };
}

/**
 * Builds an approved state for {@link DEVICE_NAME}, changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function approved(overrides: Partial<ApprovedState> = {}): ApprovedState {
  return { status: "approved", deviceName: DEVICE_NAME, ...overrides };
}

/** One of every state the view can be given, for the checks that span them all. */
const EVERY_STATE: ApproveViewState[] = [
  entry({ userCode: "" }),
  entry(),
  entry({ busy: true }),
  ...ERROR_KINDS.map((error) => entry({ error })),
  entry({ error: "rateLimited", retryAfterSeconds: 30 }),
  confirm(),
  confirm({ busy: true }),
  confirm({ deviceName: HEBREW_NAME }),
  approved(),
];

/** The five callbacks a render was given, each a mock to count calls on. */
interface Callbacks {
  /** Mock for `onUserCodeChange`. */
  onUserCodeChange: Mock<(code: string) => void>;
  /** Mock for `onContinue`. */
  onContinue: Mock<() => void>;
  /** Mock for `onApprove`. */
  onApprove: Mock<() => void>;
  /** Mock for `onCancel`. */
  onCancel: Mock<() => void>;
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
function renderView(state: ApproveViewState): {
  container: HTMLElement;
  rerender: (next: ApproveViewState) => void;
} & Callbacks {
  const callbacks: Callbacks = {
    onUserCodeChange: vi.fn<(code: string) => void>(),
    onContinue: vi.fn<() => void>(),
    onApprove: vi.fn<() => void>(),
    onCancel: vi.fn<() => void>(),
    onDone: vi.fn<() => void>(),
  };
  const { container, rerender } = render(
    <ApproveView state={state} {...callbacks} />,
  );
  return {
    container,
    rerender: (next) => rerender(<ApproveView state={next} {...callbacks} />),
    ...callbacks,
  };
}

/**
 * Returns the user-code field by its accessible name.
 *
 * @returns The textbox labelled `User code`.
 */
function codeField(): HTMLInputElement {
  return screen.getByRole<HTMLInputElement>("textbox", { name: "User code" });
}

/**
 * Returns the button that looks the code up, by its accessible name.
 *
 * @returns The button named `Continue`.
 */
function continueButton(): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", { name: "Continue" });
}

/**
 * Returns the form the user-code field belongs to, failing the test when the
 * field is not inside one.
 *
 * @returns The field's form.
 */
function codeForm(): HTMLFormElement {
  const owner = codeField().form;
  expect(owner).not.toBeNull();
  return owner as HTMLFormElement;
}

describe("ApproveView", () => {
  it.each([
    { label: "entry", state: entry() },
    { label: "confirm", state: confirm() },
    { label: "approved", state: approved() },
  ])(
    "shows the $label state in a region headed Approve a device",
    ({ state }) => {
      // Asserts: region named Approve a device; level-2 heading text.
      renderView(state);

      expect(
        screen.getByRole("region", { name: "Approve a device" }),
      ).not.toBeNull();
      expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
        "Approve a device",
      );
    },
  );

  describe("entry", () => {
    it("takes the user code in a field labelled User code, in one form with Continue", () => {
      // Asserts: User code value; the field and Continue share one form.
      renderView(entry());

      expect(codeField().value).toBe(USER_CODE);
      expect(continueButton().form).toBe(codeForm());
    });

    it.each([
      { label: "a new code", typed: "ABCD-1234" },
      { label: "a cleared field", typed: "" },
    ])("reports $label to onUserCodeChange", ({ typed }) => {
      // Asserts: onUserCodeChange call count and argument; onContinue call count.
      const { onUserCodeChange, onContinue } = renderView(entry());

      fireEvent.change(codeField(), { target: { value: typed } });

      expect(onUserCodeChange).toHaveBeenCalledTimes(1);
      expect(onUserCodeChange).toHaveBeenCalledWith(typed);
      expect(onContinue).not.toHaveBeenCalled();
    });

    it("continues once and does not navigate when Continue is clicked", () => {
      // Asserts: onContinue call count; defaultPrevented of each submit reaching document.
      const submits = watchSubmits();
      const { onContinue } = renderView(entry());

      fireEvent.click(continueButton());

      expect(onContinue).toHaveBeenCalledTimes(1);
      expect(submits).toEqual([true]);
    });

    it("continues once and does not navigate when the form is submitted with Enter", () => {
      // Asserts: onContinue call count; dispatch result of submit (false = default prevented).
      const { onContinue } = renderView(entry());

      // jsdom does not implement implicit submission on Enter, so the submit
      // event Enter would raise is dispatched on the form directly.
      const notPrevented = fireEvent.submit(codeForm());

      expect(onContinue).toHaveBeenCalledTimes(1);
      expect(notPrevented).toBe(false);
    });

    it.each([
      { label: "for an empty code", state: entry({ userCode: "" }) },
      { label: "for a code of only spaces", state: entry({ userCode: "   " }) },
      { label: "while busy", state: entry({ busy: true }) },
    ])("disables Continue $label and continues nothing", ({ state }) => {
      // Asserts: Continue disabled flag; onContinue call count after a click and a form submit.
      const { onContinue } = renderView(state);

      expect(continueButton().disabled).toBe(true);

      fireEvent.click(continueButton());
      fireEvent.submit(codeForm());

      expect(onContinue).not.toHaveBeenCalled();
    });

    it("enables Continue for a code with surrounding spaces", () => {
      // Asserts: Continue disabled flag.
      renderView(entry({ userCode: ` ${USER_CODE} ` }));

      expect(continueButton().disabled).toBe(false);
    });

    it("shows no alert when there is no error", () => {
      // Asserts: absence of an alert and of every error message.
      renderView(entry());

      expect(screen.queryByRole("alert")).toBeNull();
      for (const kind of ERROR_KINDS) {
        expect(screen.queryByText(ERRORS[kind]), kind).toBeNull();
      }
    });
  });

  describe("errors", () => {
    it.each(
      ERROR_KINDS.flatMap((error) => [
        { error, label: "entry", state: entry({ error }) },
        { error, label: "confirm", state: confirm({ error }) },
      ]),
    )(
      "shows the $error error in an alert in $label, and none of the others",
      ({ error, state }) => {
        // Asserts: alert textContent; absence of the other messages.
        renderView(state);

        expect(screen.getByRole("alert").textContent).toBe(ERRORS[error]);
        for (const other of ERROR_KINDS.filter((kind) => kind !== error)) {
          expect(screen.queryByText(ERRORS[other]), other).toBeNull();
        }
      },
    );

    it.each([
      {
        retryAfterSeconds: 30,
        shown: "Too many attempts. Try again in 30 seconds.",
      },
      {
        retryAfterSeconds: 1,
        shown: "Too many attempts. Try again in 1 second.",
      },
      { retryAfterSeconds: 0, shown: ERRORS.rateLimited },
      { retryAfterSeconds: undefined, shown: ERRORS.rateLimited },
    ])(
      "says $shown for a rate limit with retryAfterSeconds $retryAfterSeconds",
      ({ retryAfterSeconds, shown }) => {
        // Asserts: alert textContent.
        renderView(
          entry(
            retryAfterSeconds === undefined
              ? { error: "rateLimited" }
              : { error: "rateLimited", retryAfterSeconds },
          ),
        );

        expect(screen.getByRole("alert").textContent).toBe(shown);
      },
    );
  });

  describe("confirm", () => {
    it.each([
      { label: "a Latin name", deviceName: DEVICE_NAME },
      { label: "a Hebrew name", deviceName: HEBREW_NAME },
      { label: "a name holding markup", deviceName: "<b>x</b>" },
    ])(
      "asks Pair <name>? about $label, the name in its own isolate",
      ({ deviceName }) => {
        // Asserts: an element whose whole text is Pair <name>?; an isolate whose textContent is exactly the name; <b> count.
        const { container } = renderView(confirm({ deviceName }));

        expect(
          screen.getByText(byWholeText(`Pair ${deviceName}?`)),
        ).not.toBeNull();
        expect(isolatedTexts(container)).toContain(deviceName);
        expect(container.querySelectorAll("b").length).toBe(0);
      },
    );

    it("warns to approve only a device in hand and says when the code expires", () => {
      // Asserts: the warning's text; the <time> element's datetime attribute.
      const { container } = renderView(confirm());

      expect(screen.getByText(HOLDING_WARNING).textContent).toBe(
        HOLDING_WARNING,
      );
      expect(container.querySelector("time")?.getAttribute("datetime")).toBe(
        EXPIRES_AT,
      );
    });

    it("offers Approve and Cancel, each reporting once when clicked, and no code field", () => {
      // Asserts: onApprove and onCancel call counts before and after a click each; absence of the User code textbox and Continue.
      const { onApprove, onCancel } = renderView(confirm());

      expect(onApprove).not.toHaveBeenCalled();
      expect(onCancel).not.toHaveBeenCalled();
      expect(screen.queryByRole("textbox", { name: "User code" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Continue" })).toBeNull();

      fireEvent.click(screen.getByRole("button", { name: "Approve" }));
      expect(onApprove).toHaveBeenCalledTimes(1);
      expect(onCancel).not.toHaveBeenCalled();

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      expect(onCancel).toHaveBeenCalledTimes(1);
      expect(onApprove).toHaveBeenCalledTimes(1);
    });

    it("disables Approve while busy and approves nothing", () => {
      // Asserts: Approve disabled flag; onApprove call count after a click.
      const { onApprove } = renderView(confirm({ busy: true }));
      const approve = screen.getByRole<HTMLButtonElement>("button", {
        name: "Approve",
      });

      expect(approve.disabled).toBe(true);
      fireEvent.click(approve);

      expect(onApprove).not.toHaveBeenCalled();
    });

    it("disables Cancel while busy and cancels nothing", () => {
      // Asserts: Cancel disabled flag; onCancel and onApprove call counts after a click.
      const { onCancel, onApprove } = renderView(confirm({ busy: true }));
      const cancel = screen.getByRole<HTMLButtonElement>("button", {
        name: "Cancel",
      });

      expect(cancel.disabled).toBe(true);
      fireEvent.click(cancel);

      expect(onCancel).not.toHaveBeenCalled();
      expect(onApprove).not.toHaveBeenCalled();
    });
  });

  describe("approved", () => {
    it("says the device will connect, names it, and offers Done", () => {
      // Asserts: the will-connect text; isolate texts; absence of User code and Approve; onDone call count before and after a click.
      const { container, onDone } = renderView(approved());

      expect(screen.getByText(byWholeText(WILL_CONNECT))).not.toBeNull();
      expect(isolatedTexts(container)).toContain(DEVICE_NAME);
      expect(screen.queryByRole("textbox", { name: "User code" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
      expect(onDone).not.toHaveBeenCalled();

      fireEvent.click(screen.getByRole("button", { name: "Done" }));

      expect(onDone).toHaveBeenCalledTimes(1);
    });
  });

  describe("focus", () => {
    it.each([
      { label: "entry", state: entry() },
      { label: "confirm", state: confirm() },
      { label: "approved", state: approved() },
    ])("moves no focus on the first render of $label", ({ state }) => {
      // Asserts: document.activeElement is document.body.
      renderView(state);

      expect(document.activeElement).toBe(document.body);
    });

    it("focuses the confirmation when entry gives way to it, and the result when it gives way to approved", () => {
      // Asserts: document.activeElement and its tabIndex after each rerender.
      const { rerender } = renderView(entry({ busy: true }));

      rerender(confirm());
      const question = screen.getByText(byWholeText(`Pair ${DEVICE_NAME}?`));
      expect(document.activeElement).toBe(question);
      expect(question.tabIndex).toBe(-1);

      rerender(approved());
      expect(document.activeElement?.textContent).toContain(WILL_CONNECT);
      expect((document.activeElement as HTMLElement | null)?.tabIndex).toBe(-1);
    });

    it.each([
      { label: "confirm (Cancel)", from: confirm() },
      { label: "approved (Done)", from: approved() },
    ])(
      "returns the focus to the User code field when $label gives way to entry",
      ({ from }) => {
        // Asserts: document.activeElement is the User code field.
        const { rerender } = renderView(from);

        rerender(entry({ userCode: "" }));

        expect(document.activeElement).toBe(codeField());
      },
    );

    it("leaves the focus alone when entry only gains an error", () => {
      // Asserts: document.activeElement is the Continue button after the rerender.
      const { rerender } = renderView(entry());
      continueButton().focus();

      rerender(entry({ error: "unknown" }));

      expect(document.activeElement).toBe(continueButton());
    });

    it("puts the focus on Approve when a busy confirmation comes back with an error", () => {
      // Asserts: document.activeElement is the Approve button after the rerender (#26).
      const { rerender } = renderView(confirm({ busy: true }));

      rerender(confirm({ busy: false, error: "failed" }));

      expect(document.activeElement).toBe(
        screen.getByRole("button", { name: "Approve" }),
      );
    });

    it("leaves the focus alone when a busy confirmation clears without an error", () => {
      // Asserts: document.activeElement is document.body after the rerender.
      const { rerender } = renderView(confirm({ busy: true }));

      rerender(confirm({ busy: false }));

      expect(document.activeElement).toBe(document.body);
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
