/**
 * Tests for `PairingView`, the stateless view of a device pairing: it renders
 * the one `PairingViewState` it is given and reports the viewer's actions
 * through its five callbacks.
 *
 * Scenarios and the attributes each one checks:
 * 1. Naming shows the device name in a bounded, labelled field: the textbox
 *    found by the accessible name `Device name`, its `value` and `maxLength`
 *    (64, the contract's limit), and the button named `Pair this device`.
 * 2. Typing reports the field's new value: `onDeviceNameChange` call count
 *    and argument, for a name and for a cleared field, and `onPair` call count.
 * 3. Clicking `Pair this device` pairs once without navigating: `onPair` call
 *    count and the `defaultPrevented` flag of every `submit` event that
 *    reaches `document`.
 * 4. Submitting the form (Enter) pairs once without navigating: `onPair` call
 *    count and the return value of dispatching `submit` (false when
 *    default-prevented).
 * 5. The button is disabled while starting and for a blank name, and then
 *    pairs nothing: the button's `disabled` flag, and `onPair` call count
 *    after a click and after a form submit.
 * 6. A name with surrounding spaces still pairs: the button's `disabled` flag.
 * 7. Waiting shows the pairing code by its exact text: the element found by
 *    the text `ABCD-1234`.
 * 8. Waiting shows the device name in its own isolate, Latin, Hebrew and
 *    markup alike: an isolate (`bdi[dir="auto"]`) whose `textContent` is
 *    exactly the name, so the code is outside it, the container's
 *    `textContent` holding the code, and the number of `<b>` elements.
 * 9. Waiting offers no Start over: the button named `Start over` is absent.
 * 10. Each end state (refused, expired, gave up, failed, unsaved) shows its
 *     own message and none of the other four: the element found by its
 *     message, and the absence of the others.
 * 11. The five end-state messages are pairwise distinct: the number of
 *     distinct `textContent` values of the five renders.
 * 12. Failed says when to retry only when the server said so: the text
 *     `Try again in 30 seconds` with `retryAfterSeconds` 30, and no
 *     `Try again in` without it; `Try again in 1 second.` for 1, and nothing
 *     for 0.
 * 13. Each end state restarts only when asked: `onStartOver` call count after
 *     render (0) and after one click on `Start over` (1).
 * 14. Paired says so and offers nothing to press: the text
 *     `This device is paired` and the number of buttons (0).
 * 15. The view is stateless: per state, after rendering and pressing every
 *     button, `localStorage.length`, `sessionStorage.length` and the number of
 *     calls to a stubbed `fetch` are all 0.
 * 16. Naming offers a code from an administrator in its own form below the
 *     name form (#1008): the textbox named `Code from an administrator`, its
 *     `value` (the state's `issuedCode`), its `autocomplete`, `spellcheck`,
 *     `autocapitalize` and `autocorrect` attributes (`off`, `false`, `none`,
 *     `off`: the code is case-sensitive), its `maxLength` (320), its
 *     `aria-invalid` (`false`), its `form` (not the name field's, and after
 *     it in document order), and the button named `Use code`.
 * 17. Typing a code reports the field's new value: `onIssuedCodeChange` call
 *     count and argument, for a code and for a cleared field, and the call
 *     counts of `onClaimCode`, `onDeviceNameChange` and `onPair` (0).
 * 18. Clicking `Use code` claims once without navigating and without pairing:
 *     `onClaimCode` and `onPair` call counts and the `defaultPrevented` flag of
 *     every `submit` reaching `document`.
 * 19. Submitting the code form (Enter) claims once without navigating:
 *     `onClaimCode` call count and the return value of dispatching `submit`.
 * 20. `Use code` is disabled for an empty or blank code, while claiming and
 *     while starting, and then claims nothing: the button's `disabled` flag,
 *     and `onClaimCode` call count after a click and after a form submit.
 * 21. The code field is read-only while claiming, and editable otherwise: its
 *     `readOnly` flag.
 * 22. `Pair this device` is disabled while claiming and pairs nothing: the
 *     button's `disabled` flag and `onPair` call count after a click and a
 *     submit of the name form.
 * 23. A rejected code and a failed check each show their own message and keep
 *     the code in the field: the text `That code was not accepted.` or
 *     `Could not check the code. Try again.`, the absence of the other, and
 *     the field's `value`, its `aria-invalid` (`true`) and its accessible
 *     description (the message); with no `codeError`, neither message.
 * 24. Unsaved says why and what to do, in one status region (#1288): the
 *     exact texts `This browser would not keep the pairing.` and `Private
 *     browsing or full storage can cause this. Allow this site to store data,
 *     then start over. The server has already registered this device, so an
 *     administrator can revoke the unused one.` (#1314), each found inside
 *     the element with role `status`.
 * 25. A press refused because another view of this tab is already pairing
 *     says so and leaves the way forward open (#1287): with `alreadyRunning`,
 *     the element with role `alert` and its exact text `Pairing is already
 *     running in another view of this tab. Try again once it ends.`, the
 *     `disabled` flags of `Pair this device` and `Use code` (false) and the
 *     code field's `value`; without it, the absence of that text and of any
 *     `alert`.
 * 26. A failed check says when to retry only when the server said so
 *     (#1289): with `codeError` `failed` and `codeRetryAfterSeconds` 30, the
 *     exact text `Could not check the code. Try again in 30 seconds.` of the
 *     `alert`, the code field's accessible description (the same text) and
 *     the absence of `Could not check the code. Try again.`; `Try again in 1
 *     second.` for 1; the generic message for 0; and for a `rejected` code,
 *     `That code was not accepted.` with no `Try again in`.
 * 27. With `homeScreenHint`, every state, paired and naming included, says to
 *     add Media Player to the Home Screen so the pairing is kept (#1298): per
 *     state, the element found by the exact hint text, and that it is neither
 *     an `alert` nor a `status`, so it is not announced as news.
 * 28. Without `homeScreenHint`, or with it false, no state shows the hint
 *     (#1298): per state, the absence of the hint text.
 * 29. Naming offers the approval page to a household member holding this
 *     screen who wants to approve another device (#5): the number of links
 *     named `Approve a device` (one) and its `href` (`#/approve`).
 * 30. Waiting says where the code is entered (#6, ADR 0038): an element whose
 *     whole text is `To pair <name>, open Media Player in Home Assistant,
 *     choose Approve a device and enter this code:`, for a Latin and a Hebrew
 *     name, and the absence of the old `on the server` wording.
 *
 * Out of scope: how the states follow one another and the API calls behind
 * them (the pairing hook that drives this view), whether this browser should
 * be told to add the page to the Home Screen (`standalone.test.ts`), the
 * wording of a
 * `retryAfterSeconds` other than 30 (singular or zero is not specified), and
 * the Storybook stories (`PairingView.stories.test.tsx`).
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
import { PairingView, type PairingViewState } from "./PairingView";

/** The pairing code a waiting view shows in these tests. */
const USER_CODE = "ABCD-1234";

/** A Hebrew device name ("living room iPad"), which must not reorder the text around it. */
const HEBREW_NAME = "סלון iPad";

/** The message each end state shows, matched anywhere in an element's own text. */
const END_STATE_MESSAGES = {
  refused: /Pairing was refused/,
  expired: /The pairing code expired/,
  "gave-up": /Could not reach the server/,
  failed: /Pairing could not start/,
  unsaved: /This browser would not keep the pairing/,
} as const;

/** The five end states that offer `Start over`, as the status each one carries. */
type EndStatus = keyof typeof END_STATE_MESSAGES;

/** The end states, in the order their messages are checked. */
const END_STATUSES: EndStatus[] = [
  "refused",
  "expired",
  "gave-up",
  "failed",
  "unsaved",
];

/** The exact message the `unsaved` end state shows. */
const UNSAVED_MESSAGE = "This browser would not keep the pairing.";

/** The exact detail the `unsaved` end state shows beside its message. */
const UNSAVED_DETAIL =
  "Private browsing or full storage can cause this. Allow this site to store data, then start over. The server has already registered this device, so an administrator can revoke the unused one.";

/** A code an administrator issued through `issuePairing`, as pasted into the field. */
const ISSUED_CODE = "dc-issued-7Rk3wPz9";

/** The message a code the server turned down shows. */
const CODE_REJECTED = "That code was not accepted.";

/** The message a code that could not be checked shows. */
const CODE_FAILED = "Could not check the code. Try again.";

/** The exact message a press refused by another view's running attempt shows. */
const ALREADY_RUNNING =
  "Pairing is already running in another view of this tab. Try again once it ends.";

/** The exact Add to Home Screen hint a Safari tab not running standalone shows (#1298). */
const HOME_SCREEN_HINT =
  "Safari forgets this pairing after a week without a visit. On iPhone or iPad, add Media Player to your Home Screen so this device stays paired.";

/** The naming state, the only one that offers the code field. */
type NamingState = Extract<PairingViewState, { status: "naming" }>;

/**
 * Builds a naming state with a usable name, an empty code and nothing in
 * flight, changed by `overrides`.
 *
 * @param overrides - The fields that differ from those defaults.
 * @returns The state.
 */
function naming(overrides: Partial<NamingState> = {}): NamingState {
  return {
    status: "naming",
    deviceName: "Living room iPad",
    starting: false,
    issuedCode: "",
    claiming: false,
    ...overrides,
  };
}

/** One of every state the view can be given, for the checks that span them all. */
const EVERY_STATE: PairingViewState[] = [
  {
    status: "naming",
    deviceName: "Living room iPad",
    starting: false,
    issuedCode: "",
    claiming: false,
  },
  {
    status: "naming",
    deviceName: "Living room iPad",
    starting: true,
    issuedCode: "",
    claiming: false,
  },
  naming({ issuedCode: ISSUED_CODE }),
  naming({ issuedCode: ISSUED_CODE, claiming: true }),
  naming({ issuedCode: ISSUED_CODE, codeError: "rejected" }),
  naming({ issuedCode: ISSUED_CODE, codeError: "failed" }),
  naming({
    issuedCode: ISSUED_CODE,
    codeError: "failed",
    codeRetryAfterSeconds: 30,
  }),
  naming({ issuedCode: ISSUED_CODE, alreadyRunning: true }),
  { status: "waiting", deviceName: "Living room iPad", userCode: USER_CODE },
  { status: "refused" },
  { status: "expired" },
  { status: "gave-up" },
  { status: "failed" },
  { status: "failed", retryAfterSeconds: 30 },
  { status: "unsaved" },
  { status: "paired" },
];

/** The five callbacks a render was given, each a mock to count calls on. */
interface Callbacks {
  /** Mock for `onDeviceNameChange`. */
  onDeviceNameChange: Mock<(name: string) => void>;
  /** Mock for `onPair`. */
  onPair: Mock<() => void>;
  /** Mock for `onStartOver`. */
  onStartOver: Mock<() => void>;
  /** Mock for `onIssuedCodeChange`. */
  onIssuedCodeChange: Mock<(code: string) => void>;
  /** Mock for `onClaimCode`. */
  onClaimCode: Mock<() => void>;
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
 * @returns The render's container and the callback mocks.
 */
function renderView(state: PairingViewState): {
  container: HTMLElement;
} & Callbacks {
  const callbacks: Callbacks = {
    onDeviceNameChange: vi.fn<(name: string) => void>(),
    onPair: vi.fn<() => void>(),
    onStartOver: vi.fn<() => void>(),
    onIssuedCodeChange: vi.fn<(code: string) => void>(),
    onClaimCode: vi.fn<() => void>(),
  };
  const { container } = render(<PairingView state={state} {...callbacks} />);
  return { container, ...callbacks };
}

/**
 * Returns the field for a code from an administrator by its accessible name.
 *
 * @returns The textbox labelled `Code from an administrator`.
 */
function codeField(): HTMLInputElement {
  return screen.getByRole<HTMLInputElement>("textbox", {
    name: "Code from an administrator",
  });
}

/**
 * Returns the button that claims the code by its accessible name.
 *
 * @returns The button named `Use code`.
 */
function codeButton(): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", { name: "Use code" });
}

/**
 * Returns the form the code field belongs to, failing the test when the field
 * is not inside one.
 *
 * @returns The code field's form.
 */
function codeForm(): HTMLFormElement {
  const form = codeField().form;
  expect(form).not.toBeNull();
  return form as HTMLFormElement;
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
 * @returns The button named `Pair this device`.
 */
function pairButton(): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", {
    name: "Pair this device",
  });
}

/**
 * Returns the form the device-name field belongs to, failing the test when
 * the field is not inside one.
 *
 * @returns The field's form.
 */
function nameForm(): HTMLFormElement {
  const form = nameField().form;
  expect(form).not.toBeNull();
  return form as HTMLFormElement;
}

describe("PairingView", () => {
  describe("naming", () => {
    it("shows the device name in a field labelled Device name, limited to 64 characters, beside Pair this device", () => {
      // Asserts: textbox named Device name, its value and maxLength; button named Pair this device.
      renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: false,
        issuedCode: "",
        claiming: false,
      });

      expect(nameField().value).toBe("Living room iPad");
      expect(nameField().maxLength).toBe(64);
      expect(pairButton().disabled).toBe(false);
    });

    it.each([
      { label: "a new name", typed: "Kitchen iPad" },
      { label: "a cleared field", typed: "" },
    ])("reports $label to onDeviceNameChange", ({ typed }) => {
      // Asserts: onDeviceNameChange call count and argument; onPair call count.
      const { onDeviceNameChange, onPair } = renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: false,
        issuedCode: "",
        claiming: false,
      });

      fireEvent.change(nameField(), { target: { value: typed } });

      expect(onDeviceNameChange).toHaveBeenCalledTimes(1);
      expect(onDeviceNameChange).toHaveBeenCalledWith(typed);
      expect(onPair).not.toHaveBeenCalled();
    });

    it("pairs once and does not navigate when Pair this device is clicked", () => {
      // Asserts: onPair call count; defaultPrevented of each submit reaching document.
      const submits = watchSubmits();
      const { onPair } = renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: false,
        issuedCode: "",
        claiming: false,
      });

      fireEvent.click(pairButton());

      expect(onPair).toHaveBeenCalledTimes(1);
      expect(submits).toEqual([true]);
    });

    it("pairs once and does not navigate when the form is submitted with Enter", () => {
      // Asserts: onPair call count; dispatch result of submit (false = default prevented).
      const { onPair } = renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: false,
        issuedCode: "",
        claiming: false,
      });

      // jsdom does not implement implicit submission on Enter, so the submit
      // event Enter would raise is dispatched on the form directly.
      const notPrevented = fireEvent.submit(nameForm());

      expect(onPair).toHaveBeenCalledTimes(1);
      expect(notPrevented).toBe(false);
    });

    it("makes the name read-only while starting, and editable otherwise", () => {
      // Asserts: the field's readOnly flag with starting true, then false.
      renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: true,
        issuedCode: "",
        claiming: false,
      });
      expect(nameField().readOnly).toBe(true);
      cleanup();

      renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: false,
        issuedCode: "",
        claiming: false,
      });
      expect(nameField().readOnly).toBe(false);
    });

    it.each([
      {
        label: "while starting",
        deviceName: "Living room iPad",
        starting: true,
      },
      { label: "for an empty name", deviceName: "", starting: false },
      {
        label: "for a name of only spaces",
        deviceName: "   ",
        starting: false,
      },
    ])(
      "disables Pair this device $label and pairs nothing",
      ({ deviceName, starting }) => {
        // Asserts: button disabled flag; onPair call count after a click and after a form submit.
        const { onPair } = renderView({
          status: "naming",
          deviceName,
          starting,
          issuedCode: "",
          claiming: false,
        });

        expect(pairButton().disabled).toBe(true);

        fireEvent.click(pairButton());
        fireEvent.submit(nameForm());

        expect(onPair).not.toHaveBeenCalled();
      },
    );

    it("enables Pair this device for a name with surrounding spaces", () => {
      // Asserts: button disabled flag.
      renderView({
        status: "naming",
        deviceName: " iPad ",
        starting: false,
        issuedCode: "",
        claiming: false,
      });

      expect(pairButton().disabled).toBe(false);
    });
  });

  describe("code from an administrator", () => {
    it("offers an empty, unremembered code field in its own form below the name, with Use code disabled", () => {
      // Asserts: textbox named Code from an administrator, its value, autocomplete, spellcheck, autocapitalize, autocorrect and maxlength attributes, aria-invalid, its form (not the name field's, and after it); button Use code disabled.
      renderView(naming());

      expect(codeField().value).toBe("");
      expect(codeField().getAttribute("autocomplete")).toBe("off");
      expect(codeField().getAttribute("spellcheck")).toBe("false");
      expect(codeField().getAttribute("autocapitalize")).toBe("none");
      expect(codeField().getAttribute("autocorrect")).toBe("off");
      expect(codeField().maxLength).toBe(320);
      expect(codeField().getAttribute("aria-invalid")).toBe("false");
      expect(codeForm()).not.toBe(nameForm());
      expect(
        nameForm().compareDocumentPosition(codeForm()) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).not.toBe(0);
      expect(codeButton().disabled).toBe(true);
    });

    it("shows the code it is given and enables Use code", () => {
      // Asserts: code field value; Use code disabled flag.
      renderView(naming({ issuedCode: ISSUED_CODE }));

      expect(codeField().value).toBe(ISSUED_CODE);
      expect(codeButton().disabled).toBe(false);
    });

    it.each([
      { label: "a pasted code", typed: ISSUED_CODE },
      { label: "a cleared field", typed: "" },
    ])("reports $label to onIssuedCodeChange", ({ typed }) => {
      // Asserts: onIssuedCodeChange call count and argument; onClaimCode, onDeviceNameChange and onPair call counts.
      const { onIssuedCodeChange, onClaimCode, onDeviceNameChange, onPair } =
        renderView(naming({ issuedCode: "dc-old" }));

      fireEvent.change(codeField(), { target: { value: typed } });

      expect(onIssuedCodeChange).toHaveBeenCalledTimes(1);
      expect(onIssuedCodeChange).toHaveBeenCalledWith(typed);
      expect(onClaimCode).not.toHaveBeenCalled();
      expect(onDeviceNameChange).not.toHaveBeenCalled();
      expect(onPair).not.toHaveBeenCalled();
    });

    it("claims once, without pairing or navigating, when Use code is clicked", () => {
      // Asserts: onClaimCode and onPair call counts; defaultPrevented of each submit reaching document.
      const submits = watchSubmits();
      const { onClaimCode, onPair } = renderView(
        naming({ issuedCode: ISSUED_CODE }),
      );

      fireEvent.click(codeButton());

      expect(onClaimCode).toHaveBeenCalledTimes(1);
      expect(onPair).not.toHaveBeenCalled();
      expect(submits).toEqual([true]);
    });

    it("claims once and does not navigate when the code form is submitted with Enter", () => {
      // Asserts: onClaimCode call count; dispatch result of submit (false = default prevented).
      const { onClaimCode } = renderView(naming({ issuedCode: ISSUED_CODE }));

      const notPrevented = fireEvent.submit(codeForm());

      expect(onClaimCode).toHaveBeenCalledTimes(1);
      expect(notPrevented).toBe(false);
    });

    it.each([
      { label: "for an empty code", state: naming({ issuedCode: "" }) },
      {
        label: "for a code of only spaces",
        state: naming({ issuedCode: "   " }),
      },
      {
        label: "while claiming",
        state: naming({ issuedCode: ISSUED_CODE, claiming: true }),
      },
      {
        label: "while starting",
        state: naming({ issuedCode: ISSUED_CODE, starting: true }),
      },
    ])("disables Use code $label and claims nothing", ({ state }) => {
      // Asserts: Use code disabled flag; onClaimCode call count after a click and after a form submit.
      const { onClaimCode } = renderView(state);

      expect(codeButton().disabled).toBe(true);

      fireEvent.click(codeButton());
      fireEvent.submit(codeForm());

      expect(onClaimCode).not.toHaveBeenCalled();
    });

    it("makes the code read-only while claiming, and editable otherwise", () => {
      // Asserts: the code field's readOnly flag with claiming true, then false.
      renderView(naming({ issuedCode: ISSUED_CODE, claiming: true }));
      expect(codeField().readOnly).toBe(true);
      cleanup();

      renderView(naming({ issuedCode: ISSUED_CODE, claiming: false }));
      expect(codeField().readOnly).toBe(false);
    });

    it("disables Pair this device while claiming and pairs nothing", () => {
      // Asserts: Pair this device disabled flag; onPair call count after a click and after a submit of the name form.
      const { onPair } = renderView(
        naming({ issuedCode: ISSUED_CODE, claiming: true }),
      );

      expect(pairButton().disabled).toBe(true);

      fireEvent.click(pairButton());
      fireEvent.submit(nameForm());

      expect(onPair).not.toHaveBeenCalled();
    });

    it.each([
      { codeError: "rejected", shown: CODE_REJECTED, hidden: CODE_FAILED },
      { codeError: "failed", shown: CODE_FAILED, hidden: CODE_REJECTED },
    ] as const)(
      "says so for a $codeError code and keeps it in the field",
      ({ codeError, shown, hidden }) => {
        // Asserts: the element holding this error's message; absence of the other message; code field value; the field's aria-invalid and its accessible description.
        renderView(naming({ issuedCode: ISSUED_CODE, codeError }));

        expect(screen.getByText(shown)).not.toBeNull();
        expect(screen.queryByText(hidden)).toBeNull();
        expect(codeField().value).toBe(ISSUED_CODE);
        expect(codeField().getAttribute("aria-invalid")).toBe("true");
        const describedBy = codeField().getAttribute("aria-describedby") ?? "";
        expect(document.getElementById(describedBy)?.textContent).toBe(shown);
      },
    );

    it("shows no code error when there is none", () => {
      // Asserts: code field value; absence of both code error messages.
      renderView(naming({ issuedCode: ISSUED_CODE }));

      expect(codeField().value).toBe(ISSUED_CODE);
      expect(screen.queryByText(CODE_REJECTED)).toBeNull();
      expect(screen.queryByText(CODE_FAILED)).toBeNull();
    });
  });

  describe("code check rate limited", () => {
    it("says when to retry the code when the server named a wait", () => {
      // Asserts: exact alert text; the code field's accessible description; absence of the generic failure text.
      renderView(
        naming({
          issuedCode: ISSUED_CODE,
          codeError: "failed",
          codeRetryAfterSeconds: 30,
        }),
      );

      const expected = "Could not check the code. Try again in 30 seconds.";
      expect(screen.getByRole("alert").textContent).toBe(expected);
      const describedBy = codeField().getAttribute("aria-describedby") ?? "";
      expect(document.getElementById(describedBy)?.textContent).toBe(expected);
      expect(screen.queryByText(CODE_FAILED)).toBeNull();
    });

    it("says one second in the singular", () => {
      // Asserts: exact alert text for codeRetryAfterSeconds 1.
      renderView(
        naming({
          issuedCode: ISSUED_CODE,
          codeError: "failed",
          codeRetryAfterSeconds: 1,
        }),
      );

      expect(screen.getByRole("alert").textContent).toBe(
        "Could not check the code. Try again in 1 second.",
      );
    });

    it("falls back to the generic message for a wait that has passed", () => {
      // Asserts: exact alert text for codeRetryAfterSeconds 0.
      renderView(
        naming({
          issuedCode: ISSUED_CODE,
          codeError: "failed",
          codeRetryAfterSeconds: 0,
        }),
      );

      expect(screen.getByRole("alert").textContent).toBe(CODE_FAILED);
    });

    it("names no wait for a rejected code", () => {
      // Asserts: exact alert text for a rejected code given a wait; absence of any Try again in.
      renderView(
        naming({
          issuedCode: ISSUED_CODE,
          codeError: "rejected",
          codeRetryAfterSeconds: 30,
        }),
      );

      expect(screen.getByRole("alert").textContent).toBe(CODE_REJECTED);
      expect(screen.queryByText(/Try again in/)).toBeNull();
    });
  });

  describe("already running in another view", () => {
    it("says pairing is already running in another view of this tab, as an alert, and leaves both buttons usable", () => {
      // Asserts: the element with role alert and its exact text; Pair this device and Use code disabled flags; code field value.
      renderView(naming({ issuedCode: ISSUED_CODE, alreadyRunning: true }));

      expect(screen.getByRole("alert").textContent).toBe(ALREADY_RUNNING);
      expect(pairButton().disabled).toBe(false);
      expect(codeButton().disabled).toBe(false);
      expect(codeField().value).toBe(ISSUED_CODE);
    });

    it("says nothing about another view when no press was refused", () => {
      // Asserts: absence of the already-running text and of any alert.
      renderView(naming({ issuedCode: ISSUED_CODE }));

      expect(screen.queryByText(ALREADY_RUNNING)).toBeNull();
      expect(screen.queryByRole("alert")).toBeNull();
    });
  });

  describe("waiting", () => {
    it("shows the pairing code by its exact text", () => {
      // Asserts: an element whose own text is exactly the code.
      renderView({
        status: "waiting",
        deviceName: "Living room iPad",
        userCode: USER_CODE,
      });

      expect(screen.getByText(USER_CODE).textContent).toBe(USER_CODE);
    });

    it.each([
      { label: "a Latin name", deviceName: "Living room iPad" },
      { label: "a Hebrew name", deviceName: HEBREW_NAME },
    ])(
      "shows $label in its own isolate, apart from the code",
      ({ deviceName }) => {
        // Asserts: an isolate whose textContent is exactly the name (so the code is outside it); container textContent holds the code.
        const { container } = renderView({
          status: "waiting",
          deviceName,
          userCode: USER_CODE,
        });

        expect(isolatedTexts(container)).toContain(deviceName);
        expect(container.textContent).toContain(USER_CODE);
      },
    );

    it("shows markup in a device name literally inside its isolate", () => {
      // Asserts: count of <b> elements; textContent of the bdi[dir=auto] isolates.
      const { container } = renderView({
        status: "waiting",
        deviceName: "<b>x</b>",
        userCode: USER_CODE,
      });

      expect(container.querySelectorAll("b").length).toBe(0);
      expect(isolatedTexts(container)).toContain("<b>x</b>");
    });

    it.each([
      { label: "a Latin name", deviceName: "Living room iPad" },
      { label: "a Hebrew name", deviceName: HEBREW_NAME },
    ])(
      "says where to approve $label: Media Player in Home Assistant, Approve a device",
      ({ deviceName }) => {
        // Asserts: an element whose whole text is the instruction around the name; absence of the old on-the-server wording.
        const { container } = renderView({
          status: "waiting",
          deviceName,
          userCode: USER_CODE,
        });

        expect(
          screen.getByText(
            byWholeText(
              `To pair ${deviceName}, open Media Player in Home Assistant, choose Approve a device and enter this code:`,
            ),
          ),
        ).not.toBeNull();
        expect(container.textContent).not.toContain("on the server");
      },
    );

    it("offers no Start over while waiting", () => {
      // Asserts: absence of the button named Start over.
      renderView({
        status: "waiting",
        deviceName: "Living room iPad",
        userCode: USER_CODE,
      });

      expect(screen.queryByRole("button", { name: "Start over" })).toBeNull();
    });
  });

  describe("end states", () => {
    it.each(END_STATUSES)(
      "shows the %s message and none of the other end states'",
      (status) => {
        // Asserts: the element holding this state's message; absence of the other four messages.
        renderView({ status });

        expect(screen.getByText(END_STATE_MESSAGES[status])).not.toBeNull();
        for (const other of END_STATUSES.filter((s) => s !== status)) {
          expect(
            screen.queryByText(END_STATE_MESSAGES[other]),
            other,
          ).toBeNull();
        }
      },
    );

    it("renders five pairwise distinct end-state texts", () => {
      // Asserts: count of distinct container textContent values across the five end states.
      const texts = END_STATUSES.map((status) => {
        const { container } = renderView({ status });
        const text = container.textContent;
        cleanup();
        return text;
      });

      expect(new Set(texts).size).toBe(5);
    });

    it("says why an unsaved pairing failed and what to do, in the same status region as its message", () => {
      // Asserts: the exact message and the exact detail (orphaned-device sentence included, #1314), each found within the element with role status.
      renderView({ status: "unsaved" });

      const region = screen.getByRole("status");
      expect(within(region).getByText(UNSAVED_MESSAGE).textContent).toBe(
        UNSAVED_MESSAGE,
      );
      expect(within(region).getByText(UNSAVED_DETAIL).textContent).toBe(
        UNSAVED_DETAIL,
      );
    });

    it("tells a failed pairing when to try again when the server said so", () => {
      // Asserts: the text Try again in 30 seconds beside the failure message.
      renderView({ status: "failed", retryAfterSeconds: 30 });

      expect(screen.getByText(/Pairing could not start/)).not.toBeNull();
      expect(screen.getByText(/Try again in 30 seconds/)).not.toBeNull();
    });

    it("gives a failed pairing no retry time when the server gave none", () => {
      // Asserts: absence of any Try again in text.
      renderView({ status: "failed" });

      expect(screen.queryByText(/Try again in/)).toBeNull();
    });

    it("says second, not seconds, for a one-second wait", () => {
      // Asserts: the exact retry sentence for retryAfterSeconds 1.
      renderView({ status: "failed", retryAfterSeconds: 1 });

      expect(screen.getByText("Try again in 1 second.")).not.toBeNull();
    });

    it("gives no retry time for a wait of zero seconds", () => {
      // Asserts: absence of any Try again in text for retryAfterSeconds 0.
      renderView({ status: "failed", retryAfterSeconds: 0 });

      expect(screen.queryByText(/Try again in/)).toBeNull();
    });

    it.each(END_STATUSES)(
      "starts over from %s only when Start over is clicked, once",
      (status) => {
        // Asserts: onStartOver call count after render (0) and after one click (1).
        const { onStartOver } = renderView({ status });

        expect(onStartOver).not.toHaveBeenCalled();

        fireEvent.click(screen.getByRole("button", { name: "Start over" }));

        expect(onStartOver).toHaveBeenCalledTimes(1);
      },
    );
  });

  describe("paired", () => {
    it("says the device is paired and offers nothing to press", () => {
      // Asserts: the text This device is paired; button count.
      renderView({ status: "paired" });

      expect(screen.getByText(/This device is paired/)).not.toBeNull();
      expect(screen.queryAllByRole("button").length).toBe(0);
    });
  });

  describe("Add to Home Screen hint", () => {
    it.each(EVERY_STATE)(
      "suggests the Home Screen in the $status state when asked to",
      (state) => {
        // Asserts: the element holding the exact hint text; it is not inside an alert or a status region.
        render(
          <PairingView
            state={state}
            homeScreenHint
            onDeviceNameChange={vi.fn<(name: string) => void>()}
            onPair={vi.fn<() => void>()}
            onStartOver={vi.fn<() => void>()}
            onIssuedCodeChange={vi.fn<(code: string) => void>()}
            onClaimCode={vi.fn<() => void>()}
          />,
        );

        const hint = screen.getByText(HOME_SCREEN_HINT);
        expect(hint.textContent).toBe(HOME_SCREEN_HINT);
        expect(hint.closest('[role="alert"], [role="status"]')).toBeNull();
      },
    );

    it.each(EVERY_STATE)(
      "says nothing of the Home Screen in the $status state by default or when told not to",
      (state) => {
        // Asserts: absence of the hint text without homeScreenHint and with it false.
        renderView(state);
        expect(screen.queryByText(HOME_SCREEN_HINT)).toBeNull();
        cleanup();

        render(
          <PairingView
            state={state}
            homeScreenHint={false}
            onDeviceNameChange={vi.fn<(name: string) => void>()}
            onPair={vi.fn<() => void>()}
            onStartOver={vi.fn<() => void>()}
            onIssuedCodeChange={vi.fn<(code: string) => void>()}
            onClaimCode={vi.fn<() => void>()}
          />,
        );
        expect(screen.queryByText(HOME_SCREEN_HINT)).toBeNull();
      },
    );
  });

  it("offers a link to approve another device while naming this one", () => {
    // Asserts: the number of links named Approve a device; its href.
    renderView(naming());

    const links = screen.getAllByRole("link", { name: "Approve a device" });
    expect(links.length).toBe(1);
    expect(links[0]?.getAttribute("href")).toBe("#/approve");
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
