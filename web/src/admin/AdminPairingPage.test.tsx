/**
 * Tests for `AdminPairingPage`, the container behind `AdminPairingView` that
 * issues a pairing code with an admin token the operator types (#1007): it
 * calls `issuePairing`, shows the code until it expires or the operator is
 * done, and copies it on request, holding the token and the code in component
 * state only.
 *
 * The client and the clipboard are fakes whose calls return promises the test
 * settles by hand, so in-flight states and late answers are observable. The
 * clock is an injected `now`; only `setTimeout` and `clearTimeout` are faked,
 * in the tests about expiry.
 *
 * Scenarios and the attributes each one checks:
 * 1. The form starts empty and quiet: the `Admin token` and `Device name`
 *    fields' `value`s, `Issue code`'s `disabled` flag, and `issuePairing`'s
 *    call count (0).
 * 2. Issue code calls `issuePairing` once with the trimmed name and the token
 *    as typed: its call count and arguments (name, token, an `AbortSignal`),
 *    `Issue code`'s `disabled` flag and both fields' `readOnly` while it is in
 *    flight, and the call count after a second click.
 * 3. An issued code is shown grouped, with its expiry and the server's name
 *    for the device, and the token is not rendered: the `<code>` element's
 *    `textContent`, the `<time>` element's `datetime`, the isolates' text (the
 *    answered `device.name`, not the typed one), the absence of the
 *    `Admin token` field, and the token's absence from the document's
 *    `textContent`, `innerHTML` and every input's `value`.
 * 4. A rejection is told apart without leaking its message: a 401 and a 403
 *    show `The admin token was not accepted.`; a 400, a 429, a 500 and a
 *    `TypeError` show `Could not issue a code. Try again.` (the `alert`
 *    role's `textContent`), both fields keep their `value`s, and `Issue code`
 *    is enabled again; a `TypeError` whose message names the bearer leaves
 *    that text out of the document's `textContent`.
 * 5. Copy writes the bare code once and says how it went: `writeText`'s call
 *    count and argument (the code without spaces), and the `status` role's
 *    `textContent` after it resolves (`Copied.`) or rejects (`Could not
 *    copy. Select the code instead.`); with no clipboard given and none in
 *    the browser, the failure message and no throw; with none given, the
 *    browser's `navigator.clipboard` is the one written to.
 * 6. The code expires on time: with `now` fixed at issue time, the `<code>`
 *    element 1 ms before `expiresAt` and its absence at `expiresAt`, then the
 *    `alert` role's text (`expired`) and both fields' `value`s; an `expiresAt`
 *    already past when the answer arrives shows the expired form at once;
 *    unmounting while a code is shown leaves no timer behind
 *    (`vi.getTimerCount()`) and `console.error` uncalled.
 * 7. Done returns to the form and forgets the admin token (#1291): the
 *    `<code>` element's absence, the absence of every error message (also
 *    after the old `expiresAt` passes), the `Admin token` field's `value`
 *    (empty), the `Device name` field's `value` (kept), `Issue code`'s
 *    `disabled` flag until the token is typed again, and `issuePairing`'s
 *    call count and token argument after a second Issue code.
 * 8. Unmounting while issuing aborts the request and ignores its late answer:
 *    the `aborted` flag of the signal given to `issuePairing`, and
 *    `console.error`'s call count after the late answer.
 * 9. Neither the admin token nor the code leaves the component: neither
 *    appears in `location.href`, in any key or value of `localStorage` or
 *    `sessionStorage`, or in any `console` call's arguments, after typing,
 *    after issuing, after copying, and after an error.
 * 10. Typing in either field clears a form error: the absence of the
 *     `unauthorized` message after editing the token, and after editing the
 *     name.
 * 11. An issued code takes the focus (#1290): `document.activeElement` is the
 *     `<code>` element once `issuePairing` answers, and its `tabIndex` (-1,
 *     focusable without joining the tab order).
 * 12. Leaving the code returns the focus to the form (#1290):
 *     `document.activeElement` is the `Admin token` field after Done, and
 *     after `expiresAt` passes.
 * 13. The copy status is one live region for the code's whole life (#1290):
 *     the `status` role's element and its `textContent` (empty) before Copy,
 *     and that the element after Copy resolves is the same node, now holding
 *     `Copied.`.
 * 14. Expiry is re-checked when the tab becomes visible again (#1291), since a
 *     hidden tab's timers may be throttled: with the clock moved to
 *     `expiresAt` while hidden and the timer not yet fired, a
 *     `visibilitychange` to `visible` removes the `<code>` element and shows
 *     the `alert` role's `expired` text at once; a `visibilitychange` to
 *     `hidden` leaves the code; a clock 1 ms short of `expiresAt` leaves the
 *     code on `visible`; and unmounting removes the `visibilitychange`
 *     listener (the handler given to `document.removeEventListener` is the
 *     one given to `addEventListener`).
 * 15. The typed admin token never reaches the page's HTML (#23): the token's
 *     absence from `document.body.innerHTML` straight after a `change` on the
 *     `Admin token` field, and after a refused issue (401) re-renders the form
 *     with the token kept, where the field's `value` is still the token; and
 *     after the code expires and the form is mounted again with the token
 *     kept, the field's `value` is the token, it has no `value` attribute,
 *     and the token is absent from `document.body.innerHTML`.
 *
 * Out of scope: HTTP and the empty-token refusal (`api/client.test.ts`), how
 * each state is drawn (`AdminPairingView.test.tsx`), and routing to the page
 * (`App.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, describe, expect, it, onTestFinished, vi } from "vitest";

import { type ApiClient, ApiError } from "../api/client";
import { type Deferred, deferred, nth } from "../testing/async";
import { AdminPairingPage } from "./AdminPairingPage";

/** What `issuePairing` answers. */
type IssuedPairing = components["schemas"]["IssuedPairing"];

/** The admin token the operator types in most tests; a fixture, never a real one. */
const ADMIN_TOKEN = "secret-admin-fixture";

/** The device name the operator types in most tests. */
const TYPED_NAME = "Kitchen iPad";

/** The clock reading `now` returns: the moment the code is issued. */
const NOW = Date.parse("2026-12-03T12:00:00Z");

/** How long {@link ISSUED}'s code lives after {@link NOW}, in milliseconds. */
const LIFETIME_MS = 600_000;

/** A made-up device code, 24 characters, so six groups of four. */
const DEVICE_CODE = "FAKEc0deF0rTestsOnly1234";

/** {@link DEVICE_CODE} as the page must show it. */
const GROUPED_CODE = "FAKE c0de F0rT ests Only 1234";

/** The server's answer: a name that differs from the typed one, so the test can tell which is shown. */
const ISSUED: IssuedPairing = {
  deviceCode: DEVICE_CODE,
  expiresAt: new Date(NOW + LIFETIME_MS).toISOString(),
  device: { id: "device-issued-1", name: "Kitchen iPad (server)" },
};

/** The message a refused admin token shows. */
const UNAUTHORIZED = "The admin token was not accepted.";

/** The message any other failure to issue shows. */
const FAILED = "Could not issue a code. Try again.";

/** The message an expired code leaves behind. */
const EXPIRED = "The code expired before it was used. Issue a new one.";

/** The message a successful copy shows. */
const COPIED = "Copied.";

/** The message a failed copy shows. */
const COPY_FAILED = "Could not copy. Select the code instead.";

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works". Unmounting also clears any expiry timer.
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

/** A fake client and clipboard whose calls return promises the test settles. */
interface Fakes {
  /** The client handed to the page. */
  client: Pick<ApiClient, "issuePairing">;
  /** The `issuePairing` mock. */
  issuePairing: ReturnType<typeof vi.fn<ApiClient["issuePairing"]>>;
  /** One deferred per `issuePairing` call, in call order. */
  issues: Deferred<IssuedPairing>[];
  /** The clipboard handed to the page. */
  clipboard: Pick<Clipboard, "writeText">;
  /** The `writeText` mock. */
  writeText: ReturnType<typeof vi.fn<Clipboard["writeText"]>>;
  /** One deferred per `writeText` call, in call order. */
  writes: Deferred<void>[];
}

/**
 * Builds a {@link Fakes}. Each `issuePairing` and `writeText` call records a
 * fresh deferred and returns its promise.
 *
 * @returns The fakes and their recorded deferreds.
 */
function fakes(): Fakes {
  const issues: Deferred<IssuedPairing>[] = [];
  const writes: Deferred<void>[] = [];
  const issuePairing = vi.fn<ApiClient["issuePairing"]>(() => {
    const next = deferred<IssuedPairing>();
    issues.push(next);
    return next.promise;
  });
  const writeText = vi.fn<Clipboard["writeText"]>(() => {
    const next = deferred<void>();
    writes.push(next);
    return next.promise;
  });
  return {
    client: { issuePairing },
    issuePairing,
    issues,
    clipboard: { writeText },
    writeText,
    writes,
  };
}

/** What {@link renderPage} returns. */
interface Rendered {
  /** The fakes the page was given. */
  fake: Fakes;
  /** The container the page was mounted into. */
  container: HTMLElement;
  /** Unmounts the page. */
  unmount: () => void;
}

/**
 * Renders the page over fresh fakes, with `now` fixed at {@link NOW} unless a
 * test hands in a clock it moves itself.
 *
 * @param now - The clock the page measures expiry on.
 * @returns The fakes, the container and `unmount`.
 */
function renderPage(now: () => number = () => NOW): Rendered {
  const fake = fakes();
  const { container, unmount } = render(
    <AdminPairingPage
      client={fake.client}
      clipboard={fake.clipboard}
      now={now}
    />,
  );
  return { fake, container, unmount };
}

/**
 * Sets `document.visibilityState` and dispatches `visibilitychange`, as a
 * browser does when the tab is hidden or shown. The property is restored when
 * the test finishes.
 *
 * @param state - The visibility the tab moves to.
 */
function setVisibility(state: DocumentVisibilityState): void {
  Object.defineProperty(document, "visibilityState", {
    value: state,
    configurable: true,
  });
  onTestFinished(() => {
    delete (document as { visibilityState?: unknown }).visibilityState;
  });
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"));
  });
}

/**
 * Returns the admin-token field by its label; a password input has no
 * `textbox` role.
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
 * Types `token` and `name` into the form and presses Issue code.
 *
 * @param token - The admin token to type.
 * @param name - The device name to type.
 */
function typeAndIssue(token = ADMIN_TOKEN, name = TYPED_NAME): void {
  fireEvent.change(tokenField(), { target: { value: token } });
  fireEvent.change(nameField(), { target: { value: name } });
  fireEvent.click(issueButton());
}

/**
 * Types, presses Issue code, and lets `issuePairing` answer `answer`.
 *
 * @param fake - The page's fakes.
 * @param answer - What the server issues.
 */
async function issue(
  fake: Fakes,
  answer: IssuedPairing = ISSUED,
): Promise<void> {
  typeAndIssue();
  await act(async () => {
    nth(fake.issues, 0).resolve(answer);
  });
}

/**
 * Returns the one `<code>` element on the page, or null when none is shown.
 *
 * @param container - The page's container.
 * @returns The element, or null.
 */
function codeElement(container: HTMLElement): HTMLElement | null {
  return container.querySelector("code");
}

/**
 * Fails the test if `secret` is held anywhere outside the page's own state: a
 * key or value in `localStorage` or `sessionStorage`, or the page's URL.
 *
 * @param secret - The admin token or device code that must not leak.
 */
function expectNotPersisted(secret: string): void {
  for (const storage of [localStorage, sessionStorage]) {
    for (let i = 0; i < storage.length; i += 1) {
      const key = storage.key(i) ?? "";
      expect(key).not.toContain(secret);
      expect(storage.getItem(key) ?? "").not.toContain(secret);
    }
  }
  expect(location.href).not.toContain(secret);
}

/**
 * Spies on every `console` method a component might log through, silencing
 * them, and returns a check that no call carried a secret.
 *
 * @returns A function that fails the test if any recorded call's arguments,
 *   stringified, contain `secret`.
 */
function watchConsole(): (secret: string) => void {
  const spies = (["log", "info", "warn", "error", "debug"] as const).map(
    (method) => vi.spyOn(console, method).mockImplementation(() => undefined),
  );
  return (secret) => {
    for (const spy of spies) {
      for (const args of spy.mock.calls) {
        expect(args.map((arg) => String(arg)).join(" ")).not.toContain(secret);
      }
    }
  };
}

describe("AdminPairingPage", () => {
  describe("form", () => {
    it("starts with an empty token and name, Issue code disabled, and sends nothing", () => {
      // Asserts: Admin token and Device name values; Issue code disabled flag; issuePairing call count.
      const { fake } = renderPage();

      expect(tokenField().value).toBe("");
      expect(nameField().value).toBe("");
      expect(issueButton().disabled).toBe(true);
      expect(fake.issuePairing).not.toHaveBeenCalled();
    });

    it("issues once with the trimmed name and the token as typed, locking the form while it is in flight", () => {
      // Asserts: issuePairing call count and arguments; Issue code disabled and both fields readOnly while issuing; call count after a second click.
      const { fake } = renderPage();

      typeAndIssue(` ${ADMIN_TOKEN} `, "  Kitchen iPad  ");

      expect(fake.issuePairing).toHaveBeenCalledTimes(1);
      const [name, token, signal] = fake.issuePairing.mock.calls[0] ?? [];
      expect(name).toBe("Kitchen iPad");
      expect(token).toBe(` ${ADMIN_TOKEN} `);
      expect(signal).toBeInstanceOf(AbortSignal);
      expect(issueButton().disabled).toBe(true);
      expect(tokenField().readOnly).toBe(true);
      expect(nameField().readOnly).toBe(true);

      fireEvent.click(issueButton());
      expect(fake.issuePairing).toHaveBeenCalledTimes(1);
    });
  });

  describe("issued", () => {
    it("shows the code in groups of four, its expiry and the server's name for the device", async () => {
      // Asserts: <code> textContent; <time> datetime; isolate texts hold device.name, not the typed name.
      const { fake, container } = renderPage();

      await issue(fake);

      expect(codeElement(container)?.textContent).toBe(GROUPED_CODE);
      expect(container.querySelector("time")?.getAttribute("datetime")).toBe(
        ISSUED.expiresAt,
      );
      const isolates = Array.from(
        container.querySelectorAll('bdi[dir="auto"]'),
      ).map((bdi) => bdi.textContent);
      expect(isolates).toContain(ISSUED.device.name);
      expect(isolates).not.toContain(TYPED_NAME);
    });

    it("does not render the admin token once the code is shown", async () => {
      // Asserts: absence of the Admin token field; the token absent from document textContent, innerHTML and every input value.
      const { fake } = renderPage();

      await issue(fake);

      expect(screen.queryByLabelText("Admin token")).toBeNull();
      expect(document.body.textContent).not.toContain(ADMIN_TOKEN);
      expect(document.body.innerHTML).not.toContain(ADMIN_TOKEN);
      for (const input of Array.from(document.querySelectorAll("input"))) {
        expect(input.value).not.toContain(ADMIN_TOKEN);
      }
    });
  });

  describe("errors", () => {
    it.each([
      {
        label: "a 401",
        reason: new ApiError(401, "unauthorized"),
        shown: UNAUTHORIZED,
      },
      {
        label: "a 403",
        reason: new ApiError(403, "forbidden"),
        shown: UNAUTHORIZED,
      },
      {
        label: "a 400",
        reason: new ApiError(400, "bad_request"),
        shown: FAILED,
      },
      {
        label: "a 429",
        reason: new ApiError(429, "rate_limited", 30),
        shown: FAILED,
      },
      { label: "a 500", reason: new ApiError(500, "internal"), shown: FAILED },
      {
        label: "a network TypeError",
        reason: new TypeError("Failed to fetch"),
        shown: FAILED,
      },
    ])(
      "says $shown after $label, keeping both fields and enabling Issue code again",
      async ({ reason, shown }) => {
        // Asserts: alert textContent; Admin token and Device name values; Issue code disabled flag.
        const { fake } = renderPage();

        typeAndIssue();
        await act(async () => {
          nth(fake.issues, 0).reject(reason);
        });

        expect(screen.getByRole("alert").textContent).toBe(shown);
        expect(tokenField().value).toBe(ADMIN_TOKEN);
        expect(nameField().value).toBe(TYPED_NAME);
        expect(issueButton().disabled).toBe(false);
      },
    );

    it("never shows an error's own message", async () => {
      // Asserts: alert textContent; document textContent lacks the TypeError's message.
      const { fake } = renderPage();

      typeAndIssue();
      await act(async () => {
        nth(fake.issues, 0).reject(
          new TypeError("request failed: Bearer secret-admin rejected"),
        );
      });

      expect(screen.getByRole("alert").textContent).toBe(FAILED);
      expect(document.body.textContent).not.toContain("Bearer secret-admin");
    });

    it.each([
      { label: "the token", field: tokenField, value: "admin-retyped" },
      { label: "the name", field: nameField, value: "Bedroom TV" },
    ])("clears the error when $label is edited", async ({ field, value }) => {
      // Asserts: absence of the unauthorized message after the edit; the edited field's value.
      const { fake } = renderPage();
      typeAndIssue();
      await act(async () => {
        nth(fake.issues, 0).reject(new ApiError(401, "unauthorized"));
      });
      expect(screen.getByText(UNAUTHORIZED)).not.toBeNull();

      fireEvent.change(field(), { target: { value } });

      expect(screen.queryByText(UNAUTHORIZED)).toBeNull();
      expect(field().value).toBe(value);
    });
  });

  describe("copy", () => {
    it("writes the code without its spaces once and says Copied. when the write succeeds", async () => {
      // Asserts: writeText call count and argument; status textContent after it resolves.
      const { fake } = renderPage();
      await issue(fake);

      fireEvent.click(screen.getByRole("button", { name: "Copy" }));
      expect(fake.writeText).toHaveBeenCalledTimes(1);
      expect(fake.writeText).toHaveBeenCalledWith(DEVICE_CODE);
      await act(async () => {
        nth(fake.writes, 0).resolve();
      });

      expect(screen.getByRole("status").textContent).toBe(COPIED);
    });

    it("says it could not copy when the write is refused", async () => {
      // Asserts: status textContent after writeText rejects.
      const { fake } = renderPage();
      await issue(fake);

      fireEvent.click(screen.getByRole("button", { name: "Copy" }));
      await act(async () => {
        nth(fake.writes, 0).reject(
          new DOMException("denied", "NotAllowedError"),
        );
      });

      expect(screen.getByRole("status").textContent).toBe(COPY_FAILED);
    });

    it("says it could not copy, without throwing, when there is no clipboard", async () => {
      // Asserts: navigator.clipboard is absent (precondition); status textContent after Copy.
      expect(navigator.clipboard).toBeUndefined();
      const fake = fakes();
      render(
        <AdminPairingPage
          client={fake.client}
          clipboard={undefined}
          now={() => NOW}
        />,
      );
      await issue(fake);

      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "Copy" }));
      });

      expect(screen.getByRole("status").textContent).toBe(COPY_FAILED);
    });

    it("writes to navigator.clipboard when no clipboard is given", async () => {
      // Asserts: the browser clipboard's writeText call count and argument; status textContent.
      const writeText = vi.fn<Clipboard["writeText"]>(() => Promise.resolve());
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText },
        configurable: true,
      });
      onTestFinished(() => {
        delete (navigator as { clipboard?: unknown }).clipboard;
      });
      const fake = fakes();
      render(<AdminPairingPage client={fake.client} now={() => NOW} />);
      await issue(fake);

      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "Copy" }));
      });

      expect(writeText).toHaveBeenCalledTimes(1);
      expect(writeText).toHaveBeenCalledWith(DEVICE_CODE);
      expect(screen.getByRole("status").textContent).toBe(COPIED);
    });
  });

  describe("expiry", () => {
    it("removes the code and shows the expired form, keeping both fields, when expiresAt passes", async () => {
      // Asserts: <code> present 1 ms before expiresAt and absent at it; alert textContent; Admin token and Device name values.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();
      await issue(fake);

      act(() => {
        vi.advanceTimersByTime(LIFETIME_MS - 1);
      });
      expect(codeElement(container)?.textContent).toBe(GROUPED_CODE);

      act(() => {
        vi.advanceTimersByTime(1);
      });

      expect(codeElement(container)).toBeNull();
      expect(document.body.textContent).not.toContain(GROUPED_CODE);
      expect(screen.getByRole("alert").textContent).toBe(EXPIRED);
      expect(tokenField().value).toBe(ADMIN_TOKEN);
      expect(nameField().value).toBe(TYPED_NAME);
    });

    it("goes straight to the expired form when expiresAt has already passed", async () => {
      // Asserts: absence of <code>; alert textContent; Admin token and Device name values.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();

      await issue(fake, {
        ...ISSUED,
        expiresAt: new Date(NOW - 1000).toISOString(),
      });
      act(() => {
        vi.advanceTimersByTime(0);
      });

      expect(codeElement(container)).toBeNull();
      expect(screen.getByRole("alert").textContent).toBe(EXPIRED);
      expect(tokenField().value).toBe(ADMIN_TOKEN);
      expect(nameField().value).toBe(TYPED_NAME);
    });

    it("leaves no timer behind when it is unmounted while a code is shown", async () => {
      // Asserts: vi.getTimerCount() after unmount; console.error call count after expiresAt passes.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, unmount } = renderPage();
      await issue(fake);

      unmount();

      expect(vi.getTimerCount()).toBe(0);
      act(() => {
        vi.advanceTimersByTime(LIFETIME_MS);
      });
      expect(consoleError).not.toHaveBeenCalled();
    });
  });

  describe("expiry on becoming visible", () => {
    it("shows the expired form at once when the tab becomes visible after expiresAt passed while hidden", async () => {
      // Asserts: <code> present after the hidden change; absent after the visible change; alert textContent.
      const clock = { at: NOW };
      const { fake, container } = renderPage(() => clock.at);
      await issue(fake);

      setVisibility("hidden");
      clock.at = NOW + LIFETIME_MS;
      // The real timer is still 10 minutes out, as a throttled one would be.
      expect(codeElement(container)?.textContent).toBe(GROUPED_CODE);

      setVisibility("visible");

      expect(codeElement(container)).toBeNull();
      expect(screen.getByRole("alert").textContent).toBe(EXPIRED);
    });

    it("leaves a code that has not yet expired when the tab becomes visible", async () => {
      // Asserts: <code> textContent after the visible change; absence of an alert.
      const clock = { at: NOW };
      const { fake, container } = renderPage(() => clock.at);
      await issue(fake);

      setVisibility("hidden");
      clock.at = NOW + LIFETIME_MS - 1;
      setVisibility("visible");

      expect(codeElement(container)?.textContent).toBe(GROUPED_CODE);
      expect(screen.queryByRole("alert")).toBeNull();
    });

    it("removes its visibilitychange listener on unmount", async () => {
      // Asserts: the handler document.removeEventListener receives for visibilitychange is the one addEventListener received.
      const added = vi.spyOn(document, "addEventListener");
      const removed = vi.spyOn(document, "removeEventListener");
      const { fake, unmount } = renderPage();
      await issue(fake);
      const listener = added.mock.calls.find(
        ([type]) => type === "visibilitychange",
      )?.[1];
      expect(listener).toBeDefined();

      unmount();

      expect(removed).toHaveBeenCalledWith("visibilitychange", listener);
    });
  });

  describe("done", () => {
    it("returns to the form with no error and no code, and forgets the admin token", async () => {
      // Asserts: absence of <code> and of every error message, also after expiresAt passes; Admin token value (empty); Device name value (kept); Issue code disabled until the token is retyped; issuePairing call count and token after a second Issue code.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();
      await issue(fake);

      fireEvent.click(screen.getByRole("button", { name: "Done" }));

      expect(codeElement(container)).toBeNull();
      expect(document.body.textContent).not.toContain(GROUPED_CODE);
      for (const message of [UNAUTHORIZED, FAILED, EXPIRED]) {
        expect(screen.queryByText(message), message).toBeNull();
      }
      expect(tokenField().value).toBe("");
      expect(nameField().value).toBe(TYPED_NAME);
      expect(issueButton().disabled).toBe(true);

      act(() => {
        vi.advanceTimersByTime(LIFETIME_MS);
      });
      for (const message of [UNAUTHORIZED, FAILED, EXPIRED]) {
        expect(screen.queryByText(message), message).toBeNull();
      }

      fireEvent.click(issueButton());
      expect(fake.issuePairing).toHaveBeenCalledTimes(1);

      fireEvent.change(tokenField(), { target: { value: "admin-retyped" } });
      fireEvent.click(issueButton());
      expect(fake.issuePairing).toHaveBeenCalledTimes(2);
      expect(fake.issuePairing.mock.calls[1]?.[1]).toBe("admin-retyped");
    });
  });

  describe("focus and announcements", () => {
    it("moves the focus to the issued code", async () => {
      // Asserts: document.activeElement is the <code> element; its tabIndex.
      const { fake, container } = renderPage();
      await issue(fake);

      const code = codeElement(container);
      expect(code).not.toBeNull();
      expect(document.activeElement).toBe(code);
      expect(code?.tabIndex).toBe(-1);
    });

    it("returns the focus to the Admin token field after Done", async () => {
      // Asserts: document.activeElement is the Admin token field.
      const { fake } = renderPage();
      await issue(fake);

      fireEvent.click(screen.getByRole("button", { name: "Done" }));

      expect(document.activeElement).toBe(tokenField());
    });

    it("returns the focus to the Admin token field when the code expires", async () => {
      // Asserts: document.activeElement is the Admin token field.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();
      await issue(fake);

      act(() => {
        vi.advanceTimersByTime(LIFETIME_MS);
      });

      expect(document.activeElement).toBe(tokenField());
    });

    it("announces Copied. by changing a status that was already there, empty", async () => {
      // Asserts: status element and textContent before Copy; the same node and its textContent after Copy resolves.
      const { fake } = renderPage();
      await issue(fake);
      const before = screen.getByRole("status");
      expect(before.textContent).toBe("");

      fireEvent.click(screen.getByRole("button", { name: "Copy" }));
      await act(async () => {
        nth(fake.writes, 0).resolve();
      });

      const after = screen.getByRole("status");
      expect(after).toBe(before);
      expect(after.textContent).toBe(COPIED);
    });
  });

  describe("unmount", () => {
    it("aborts issuePairing on unmount and ignores its late answer", async () => {
      // Asserts: aborted flag of issuePairing's signal; console.error call count after the late answer.
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, unmount } = renderPage();
      typeAndIssue();
      const signal = fake.issuePairing.mock.calls[0]?.[2];

      unmount();
      await act(async () => {
        nth(fake.issues, 0).resolve(ISSUED);
      });

      expect(signal?.aborted).toBe(true);
      expect(consoleError).not.toHaveBeenCalled();
    });
  });

  describe("secrets stay in the component", () => {
    it("keeps the token and the code out of the URL, web storage and the console through typing, issuing and copying", async () => {
      // Asserts: neither secret in location.href, any web storage key or value, or any console call, after each step.
      const noSecretLogged = watchConsole();
      const { fake } = renderPage();

      fireEvent.change(tokenField(), { target: { value: ADMIN_TOKEN } });
      fireEvent.change(nameField(), { target: { value: TYPED_NAME } });
      expectNotPersisted(ADMIN_TOKEN);

      fireEvent.click(issueButton());
      await act(async () => {
        nth(fake.issues, 0).resolve(ISSUED);
      });
      expectNotPersisted(ADMIN_TOKEN);
      expectNotPersisted(DEVICE_CODE);

      fireEvent.click(screen.getByRole("button", { name: "Copy" }));
      await act(async () => {
        nth(fake.writes, 0).resolve();
      });
      expectNotPersisted(ADMIN_TOKEN);
      expectNotPersisted(DEVICE_CODE);

      noSecretLogged(ADMIN_TOKEN);
      noSecretLogged(DEVICE_CODE);
    });

    it("keeps the token out of the URL, web storage and the console after an error", async () => {
      // Asserts: the token absent from location.href, any web storage key or value, and any console call.
      const noSecretLogged = watchConsole();
      const { fake } = renderPage();

      typeAndIssue();
      await act(async () => {
        nth(fake.issues, 0).reject(new ApiError(401, "unauthorized"));
      });

      expect(screen.getByRole("alert").textContent).toBe(UNAUTHORIZED);
      expectNotPersisted(ADMIN_TOKEN);
      noSecretLogged(ADMIN_TOKEN);
    });

    it("keeps the typed token out of the page's HTML straight after it is typed", () => {
      // Asserts: the token absent from document.body.innerHTML right after the change event.
      renderPage();

      fireEvent.change(tokenField(), { target: { value: ADMIN_TOKEN } });

      expect(document.body.innerHTML).not.toContain(ADMIN_TOKEN);
    });

    it("keeps the token out of the page's HTML, but in the field, after a refused issue", async () => {
      // Asserts: alert textContent; the token absent from document.body.innerHTML; Admin token value.
      const { fake } = renderPage();

      typeAndIssue();
      await act(async () => {
        nth(fake.issues, 0).reject(new ApiError(401, "unauthorized"));
      });

      expect(screen.getByRole("alert").textContent).toBe(UNAUTHORIZED);
      expect(document.body.innerHTML).not.toContain(ADMIN_TOKEN);
      expect(tokenField().value).toBe(ADMIN_TOKEN);
    });

    it("keeps the token out of the page's HTML, but in the remounted field, after the code expires", async () => {
      // Asserts: alert textContent; Admin token value and value attribute; the token absent from document.body.innerHTML.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();
      await issue(fake);

      act(() => {
        vi.advanceTimersByTime(LIFETIME_MS);
      });

      expect(screen.getByRole("alert").textContent).toBe(EXPIRED);
      expect(tokenField().value).toBe(ADMIN_TOKEN);
      expect(tokenField().getAttribute("value")).toBeNull();
      expect(document.body.innerHTML).not.toContain(ADMIN_TOKEN);
    });
  });
});
