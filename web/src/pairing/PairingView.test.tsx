/**
 * Tests for `PairingView`, the stateless view of a device pairing: it renders
 * the one `PairingViewState` it is given and reports the viewer's actions
 * through its three callbacks.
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
 * 10. Each end state (refused, expired, gave up, failed) shows its own
 *     message and none of the other three: the element found by its message,
 *     and the absence of the others.
 * 11. The four end-state messages are pairwise distinct: the number of
 *     distinct `textContent` values of the four renders.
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
 *
 * Out of scope: how the states follow one another and the API calls behind
 * them (the pairing hook that drives this view), the wording of a
 * `retryAfterSeconds` other than 30 (singular or zero is not specified), and
 * the Storybook stories (`PairingView.stories.test.tsx`).
 */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import {
  afterEach,
  describe,
  expect,
  it,
  onTestFinished,
  vi,
  type Mock,
} from "vitest";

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
} as const;

/** The four end states that offer `Start over`, as the status each one carries. */
type EndStatus = keyof typeof END_STATE_MESSAGES;

/** The end states, in the order their messages are checked. */
const END_STATUSES: EndStatus[] = ["refused", "expired", "gave-up", "failed"];

/** One of every state the view can be given, for the checks that span them all. */
const EVERY_STATE: PairingViewState[] = [
  { status: "naming", deviceName: "Living room iPad", starting: false },
  { status: "naming", deviceName: "Living room iPad", starting: true },
  { status: "waiting", deviceName: "Living room iPad", userCode: USER_CODE },
  { status: "refused" },
  { status: "expired" },
  { status: "gave-up" },
  { status: "failed" },
  { status: "failed", retryAfterSeconds: 30 },
  { status: "paired" },
];

/** The three callbacks a render was given, each a mock to count calls on. */
interface Callbacks {
  /** Mock for `onDeviceNameChange`. */
  onDeviceNameChange: Mock<(name: string) => void>;
  /** Mock for `onPair`. */
  onPair: Mock<() => void>;
  /** Mock for `onStartOver`. */
  onStartOver: Mock<() => void>;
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
  };
  const { container } = render(<PairingView state={state} {...callbacks} />);
  return { container, ...callbacks };
}

/**
 * Returns the device-name field by its accessible name.
 *
 * @returns The textbox labelled `Device name`.
 */
function nameField(): HTMLInputElement {
  return screen.getByRole("textbox", {
    name: "Device name",
  }) as HTMLInputElement;
}

/**
 * Returns the submit button by its accessible name.
 *
 * @returns The button named `Pair this device`.
 */
function pairButton(): HTMLButtonElement {
  return screen.getByRole("button", {
    name: "Pair this device",
  }) as HTMLButtonElement;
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

/**
 * Records, for every `submit` event that bubbles to `document` during the
 * current test, whether its default action was prevented. React handles the
 * event at its root container first, so the flag is final by then. The
 * listener is removed when the test finishes, pass or fail.
 *
 * @returns The list the flags are appended to, one per submit.
 */
function watchSubmits(): boolean[] {
  const prevented: boolean[] = [];
  /**
   * Appends one submit's `defaultPrevented` flag.
   *
   * @param event - The submit event.
   */
  const listener = (event: Event): void => {
    prevented.push(event.defaultPrevented);
  };
  document.addEventListener("submit", listener);
  onTestFinished(() => document.removeEventListener("submit", listener));
  return prevented;
}

/**
 * Returns the text of every `<bdi dir="auto">` isolate inside `container`.
 *
 * @param container - The element a render returned.
 * @returns Each isolate's `textContent`, in document order.
 */
function isolatedTexts(container: HTMLElement): (string | null)[] {
  return Array.from(container.querySelectorAll('bdi[dir="auto"]')).map(
    (bdi) => bdi.textContent,
  );
}

describe("PairingView", () => {
  describe("naming", () => {
    it("shows the device name in a field labelled Device name, limited to 64 characters, beside Pair this device", () => {
      // Asserts: textbox named Device name, its value and maxLength; button named Pair this device.
      renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: false,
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
      });
      expect(nameField().readOnly).toBe(true);
      cleanup();

      renderView({
        status: "naming",
        deviceName: "Living room iPad",
        starting: false,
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
        });

        expect(pairButton().disabled).toBe(true);

        fireEvent.click(pairButton());
        fireEvent.submit(nameForm());

        expect(onPair).not.toHaveBeenCalled();
      },
    );

    it("enables Pair this device for a name with surrounding spaces", () => {
      // Asserts: button disabled flag.
      renderView({ status: "naming", deviceName: " iPad ", starting: false });

      expect(pairButton().disabled).toBe(false);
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
        // Asserts: the element holding this state's message; absence of the other three messages.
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

    it("renders four pairwise distinct end-state texts", () => {
      // Asserts: count of distinct container textContent values across the four end states.
      const texts = END_STATUSES.map((status) => {
        const { container } = renderView({ status });
        const text = container.textContent;
        cleanup();
        return text;
      });

      expect(new Set(texts).size).toBe(4);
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
