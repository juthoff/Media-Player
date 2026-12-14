/**
 * Tests for `ApprovePage`, the container behind `ApproveView` that approves
 * a waiting device by its user code (#5): it looks the code up with
 * `previewPairing`, asks to confirm the device it names, and approves it with
 * `approvePairing`, authorised by the Home Assistant identity rather than a
 * token.
 *
 * The client is a fake whose calls return promises the test settles by hand,
 * so in-flight states and late answers are observable.
 *
 * Scenarios and the attributes each one checks:
 * 1. The page starts on an empty entry and sends nothing: the `User code`
 *    field's `value`, `Continue`'s `disabled` flag, and the call counts of
 *    `previewPairing` and `approvePairing` (zero).
 * 2. Continue looks the trimmed code up once: `previewPairing`'s call count
 *    and arguments (the code without surrounding spaces, an `AbortSignal`),
 *    `Continue`'s `disabled` flag while it is in flight, and the call count
 *    after a second click and a form submit.
 * 3. A preview leads to the confirmation: the element whose whole text is
 *    `Pair <deviceName>?`, the `<time>` element's `datetime` (the answer's
 *    `expiresAt`), the text `Only approve a device you are holding.`, and
 *    `document.activeElement` (the question).
 * 4. Approve approves the same code once: `approvePairing`'s call count and
 *    arguments (the trimmed code, an `AbortSignal`), and the call count after
 *    a second click while it is in flight.
 * 5. An approval says the device will connect and Done starts afresh: the
 *    text `The device will connect in a few seconds.`, `document.activeElement`
 *    holding it, then, after Done, the `User code` field's `value` (empty)
 *    and the absence of that text.
 * 6. Cancel returns to entry keeping the typed code: the `User code` field's
 *    `value`, the absence of `Approve`, and `approvePairing`'s call count
 *    (zero). While an approval is in flight Cancel is not offered, and the
 *    approval's answer still lands: `Cancel`'s `disabled` flag, the question
 *    still shown and the `User code` field absent after a click, then, once
 *    `approvePairing` resolves, the text `The device will connect in a few
 *    seconds.` and the `User code` field still absent.
 * 7. Each failed lookup shows its fixed words and keeps the code: per answer
 *    (400, 404, 409, 421, 429 with and without `Retry-After`, 401, 403, 500,
 *    a network `TypeError`), the `alert` role's `textContent`, the `User
 *    code` field's `value`, and `Continue`'s `disabled` flag (false). A 400
 *    says the code is not valid, a 421 that the server does not answer under
 *    this address (#25).
 * 8. An approval the code itself rules out returns to entry with its error:
 *    per answer (400, 404, 409, 401, 403), the `alert` role's `textContent`,
 *    the `User code` field's `value`, and the absence of `Approve`. A
 *    transient one keeps the confirmation (#26): per answer (500, a network
 *    `TypeError`, 429 with and without `Retry-After`, 421), the element whose
 *    whole text is `Pair <deviceName>?`, the `alert` role's `textContent`,
 *    `Approve`'s and `Cancel`'s `disabled` flags (false), and the absence of
 *    the `User code` field. Approve then sends the same code again:
 *    `approvePairing`'s call count and second code, then the text `The device
 *    will connect in a few seconds.`. Cancel from such a confirmation returns
 *    to entry without the error: the `User code` field's `value`, and the
 *    absence of the `alert` and of `Approve`.
 * 9. An error's own message is never shown: the `alert`'s `textContent` and
 *    the document's `textContent`, which lacks the `TypeError`'s message.
 * 10. Editing the code clears an error: the absence of the `alert` after a
 *     change of the `User code` field, and the field's `value`.
 * 11. Unmounting aborts the request in flight and ignores its late answer:
 *     for `previewPairing` and for `approvePairing`, the `aborted` flag of
 *     the signal it was given, and `console.error`'s call count after the
 *     late answer.
 * 12. Nothing is persisted: `localStorage.length`, `sessionStorage.length`
 *     and `location.href` (lacking the code) after a whole approval.
 *
 * Out of scope: HTTP and the absence of a token (`api/client.test.ts`), how
 * each state is drawn (`ApproveView.test.tsx`), and routing to the page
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
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError } from "../api/client";
import { type Deferred, deferred, nth } from "../testing/async";
import { byWholeText } from "../testing/dom";
import { ApprovePage } from "./ApprovePage";

/** What `previewPairing` answers. */
type PairingPreview = components["schemas"]["PairingPreview"];

/** What `approvePairing` answers. */
type Device = components["schemas"]["Device"];

/** The user code the household member types, as the waiting device shows it. */
const USER_CODE = "KRPD-9F4T";

/** The server's answer to the lookup. */
const PREVIEW: PairingPreview = {
  deviceName: "Bedroom TV",
  expiresAt: "2026-12-13T12:10:00Z",
};

/** The server's answer to the approval. */
const DEVICE: Device = { id: "device-7", name: "Bedroom TV", pairedAt: null };

/** The question confirm asks about {@link PREVIEW}'s device. */
const QUESTION = `Pair ${PREVIEW.deviceName}?`;

/** The exact sentence approved shows. */
const WILL_CONNECT = "The device will connect in a few seconds.";

/** The fixed words each error shows. */
const ERRORS = {
  invalid: "That is not a valid code. Check it and try again.",
  unknown: "The code is unknown or has expired.",
  already:
    "That code was already used, or matches more than one waiting device. Ask the device for a new code.",
  rateLimited: "Too many attempts.",
  rateLimitedFor30: "Too many attempts. Try again in 30 seconds.",
  notAllowed: "Not allowed. Open Media Player from the Home Assistant sidebar.",
  misdirected:
    "The server does not answer under this address. Open Media Player from its usual address.",
  failed: "Could not reach the server. Try again.",
} as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

/** A fake client whose calls return promises the test settles. */
interface Fakes {
  /** The client handed to the page. */
  client: Pick<ApiClient, "previewPairing" | "approvePairing">;
  /** The `previewPairing` mock. */
  previewPairing: ReturnType<typeof vi.fn<ApiClient["previewPairing"]>>;
  /** One deferred per `previewPairing` call, in call order. */
  previews: Deferred<PairingPreview>[];
  /** The `approvePairing` mock. */
  approvePairing: ReturnType<typeof vi.fn<ApiClient["approvePairing"]>>;
  /** One deferred per `approvePairing` call, in call order. */
  approvals: Deferred<Device>[];
}

/**
 * Builds a {@link Fakes}. Each call records a fresh deferred and returns its
 * promise.
 *
 * @returns The fakes and their recorded deferreds.
 */
function fakes(): Fakes {
  const previews: Deferred<PairingPreview>[] = [];
  const approvals: Deferred<Device>[] = [];
  const previewPairing = vi.fn<ApiClient["previewPairing"]>(() => {
    const next = deferred<PairingPreview>();
    previews.push(next);
    return next.promise;
  });
  const approvePairing = vi.fn<ApiClient["approvePairing"]>(() => {
    const next = deferred<Device>();
    approvals.push(next);
    return next.promise;
  });
  return {
    client: { previewPairing, approvePairing },
    previewPairing,
    previews,
    approvePairing,
    approvals,
  };
}

/**
 * Renders the page over fresh fakes.
 *
 * @returns The fakes, the container and `unmount`.
 */
function renderPage(): {
  fake: Fakes;
  container: HTMLElement;
  unmount: () => void;
} {
  const fake = fakes();
  const { container, unmount } = render(<ApprovePage client={fake.client} />);
  return { fake, container, unmount };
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
 * Types `code` into the field and presses Continue.
 *
 * @param code - The user code to type.
 */
function typeAndContinue(code = USER_CODE): void {
  fireEvent.change(codeField(), { target: { value: code } });
  fireEvent.click(continueButton());
}

/**
 * Types, presses Continue, and lets `previewPairing` answer {@link PREVIEW},
 * which shows the confirmation.
 *
 * @param fake - The page's fakes.
 * @param code - The user code to type.
 */
async function reachConfirm(fake: Fakes, code = USER_CODE): Promise<void> {
  typeAndContinue(code);
  await act(async () => {
    nth(fake.previews, 0).resolve(PREVIEW);
  });
}

/**
 * Reaches the confirmation, presses Approve, and lets `approvePairing`
 * answer {@link DEVICE}.
 *
 * @param fake - The page's fakes.
 */
async function reachApproved(fake: Fakes): Promise<void> {
  await reachConfirm(fake);
  fireEvent.click(screen.getByRole("button", { name: "Approve" }));
  await act(async () => {
    nth(fake.approvals, 0).resolve(DEVICE);
  });
}

describe("ApprovePage", () => {
  describe("entry", () => {
    it("starts with an empty code, Continue disabled, and sends nothing", () => {
      // Asserts: User code value; Continue disabled flag; previewPairing and approvePairing call counts.
      const { fake } = renderPage();

      expect(codeField().value).toBe("");
      expect(continueButton().disabled).toBe(true);
      expect(fake.previewPairing).not.toHaveBeenCalled();
      expect(fake.approvePairing).not.toHaveBeenCalled();
    });

    it("looks the trimmed code up once, and a second press while it is in flight does nothing", () => {
      // Asserts: previewPairing call count and arguments; Continue disabled flag while busy; call count after a second click and a submit.
      const { fake } = renderPage();

      typeAndContinue(`  ${USER_CODE} `);

      expect(fake.previewPairing).toHaveBeenCalledTimes(1);
      const [code, signal] = fake.previewPairing.mock.calls[0] ?? [];
      expect(code).toBe(USER_CODE);
      expect(signal).toBeInstanceOf(AbortSignal);
      expect(continueButton().disabled).toBe(true);

      fireEvent.click(continueButton());
      const form = codeField().form;
      if (form !== null) {
        fireEvent.submit(form);
      }
      expect(fake.previewPairing).toHaveBeenCalledTimes(1);
    });
  });

  describe("confirm", () => {
    it("asks to pair the device the code names, warns, says when it expires, and takes the focus", async () => {
      // Asserts: the element whose whole text is the question; <time> datetime; the warning text; document.activeElement.
      const { fake, container } = renderPage();

      await reachConfirm(fake);

      const question = screen.getByText(byWholeText(QUESTION));
      expect(container.querySelector("time")?.getAttribute("datetime")).toBe(
        PREVIEW.expiresAt,
      );
      expect(
        screen.getByText("Only approve a device you are holding."),
      ).not.toBeNull();
      expect(document.activeElement).toBe(question);
    });

    it("approves the same trimmed code once, and a second press while it is in flight does nothing", async () => {
      // Asserts: approvePairing call count and arguments; call count after a second click.
      const { fake } = renderPage();
      await reachConfirm(fake, ` ${USER_CODE}  `);

      fireEvent.click(screen.getByRole("button", { name: "Approve" }));
      fireEvent.click(screen.getByRole("button", { name: "Approve" }));

      expect(fake.approvePairing).toHaveBeenCalledTimes(1);
      const [code, signal] = fake.approvePairing.mock.calls[0] ?? [];
      expect(code).toBe(USER_CODE);
      expect(signal).toBeInstanceOf(AbortSignal);
    });

    it("returns to entry on Cancel, keeping the typed code and approving nothing", async () => {
      // Asserts: User code value; absence of Approve; approvePairing call count.
      const { fake } = renderPage();
      await reachConfirm(fake);

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      expect(codeField().value).toBe(USER_CODE);
      expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
      expect(fake.approvePairing).not.toHaveBeenCalled();
    });

    it("does not cancel while the approval is in flight, and shows approved when it lands", async () => {
      // Asserts: Cancel disabled flag; question shown and User code absent after a click; will-connect text and User code absent after the answer.
      const { fake } = renderPage();
      await reachConfirm(fake);
      fireEvent.click(screen.getByRole("button", { name: "Approve" }));
      const cancel = screen.getByRole<HTMLButtonElement>("button", {
        name: "Cancel",
      });

      expect(cancel.disabled).toBe(true);
      fireEvent.click(cancel);

      expect(screen.getByText(byWholeText(QUESTION))).not.toBeNull();
      expect(screen.queryByRole("textbox", { name: "User code" })).toBeNull();

      await act(async () => {
        nth(fake.approvals, 0).resolve(DEVICE);
      });

      expect(screen.getByText(byWholeText(WILL_CONNECT))).not.toBeNull();
      expect(screen.queryByRole("textbox", { name: "User code" })).toBeNull();
    });
  });

  describe("approved", () => {
    it("says the device will connect, with the focus on it, and Done returns to an empty entry", async () => {
      // Asserts: the will-connect text; document.activeElement holds it; after Done, User code value and absence of the text.
      const { fake } = renderPage();

      await reachApproved(fake);

      expect(screen.getByText(byWholeText(WILL_CONNECT))).not.toBeNull();
      expect(document.activeElement?.textContent).toContain(WILL_CONNECT);

      fireEvent.click(screen.getByRole("button", { name: "Done" }));

      expect(codeField().value).toBe("");
      expect(screen.queryByText(byWholeText(WILL_CONNECT))).toBeNull();
    });
  });

  describe("errors", () => {
    it.each([
      {
        label: "a 404",
        reason: new ApiError(404, "not_found"),
        shown: ERRORS.unknown,
      },
      {
        label: "a 409",
        reason: new ApiError(409, "conflict"),
        shown: ERRORS.already,
      },
      {
        label: "a 429 with Retry-After",
        reason: new ApiError(429, "rate_limited", 30),
        shown: ERRORS.rateLimitedFor30,
      },
      {
        label: "a 429 without Retry-After",
        reason: new ApiError(429, "rate_limited"),
        shown: ERRORS.rateLimited,
      },
      {
        label: "a 401",
        reason: new ApiError(401, "unauthorized"),
        shown: ERRORS.notAllowed,
      },
      {
        label: "a 403",
        reason: new ApiError(403, "forbidden"),
        shown: ERRORS.notAllowed,
      },
      {
        label: "a 400",
        reason: new ApiError(400, "invalid_request"),
        shown: ERRORS.invalid,
      },
      {
        label: "a 421",
        reason: new ApiError(421, "misdirected_request"),
        shown: ERRORS.misdirected,
      },
      {
        label: "a 500",
        reason: new ApiError(500, "internal"),
        shown: ERRORS.failed,
      },
      {
        label: "a network TypeError",
        reason: new TypeError("Failed to fetch"),
        shown: ERRORS.failed,
      },
    ])(
      "says $shown when the lookup fails with $label, keeping the code and enabling Continue again",
      async ({ reason, shown }) => {
        // Asserts: alert textContent; User code value; Continue disabled flag.
        const { fake } = renderPage();

        typeAndContinue();
        await act(async () => {
          nth(fake.previews, 0).reject(reason);
        });

        expect(screen.getByRole("alert").textContent).toBe(shown);
        expect(codeField().value).toBe(USER_CODE);
        expect(continueButton().disabled).toBe(false);
      },
    );

    it.each([
      {
        label: "a 400",
        reason: new ApiError(400, "invalid_request"),
        shown: ERRORS.invalid,
      },
      {
        label: "a 404",
        reason: new ApiError(404, "not_found"),
        shown: ERRORS.unknown,
      },
      {
        label: "a 409",
        reason: new ApiError(409, "conflict"),
        shown: ERRORS.already,
      },
      {
        label: "a 401",
        reason: new ApiError(401, "unauthorized"),
        shown: ERRORS.notAllowed,
      },
      {
        label: "a 403",
        reason: new ApiError(403, "forbidden"),
        shown: ERRORS.notAllowed,
      },
    ])(
      "returns to entry saying $shown when the approval fails with $label",
      async ({ reason, shown }) => {
        // Asserts: alert textContent; User code value; absence of Approve.
        const { fake } = renderPage();
        await reachConfirm(fake);

        fireEvent.click(screen.getByRole("button", { name: "Approve" }));
        await act(async () => {
          nth(fake.approvals, 0).reject(reason);
        });

        expect(screen.getByRole("alert").textContent).toBe(shown);
        expect(codeField().value).toBe(USER_CODE);
        expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
      },
    );

    it.each([
      {
        label: "a 500",
        reason: new ApiError(500, "internal"),
        shown: ERRORS.failed,
      },
      {
        label: "a network TypeError",
        reason: new TypeError("Failed to fetch"),
        shown: ERRORS.failed,
      },
      {
        label: "a 429 with Retry-After",
        reason: new ApiError(429, "rate_limited", 30),
        shown: ERRORS.rateLimitedFor30,
      },
      {
        label: "a 429 without Retry-After",
        reason: new ApiError(429, "rate_limited"),
        shown: ERRORS.rateLimited,
      },
      {
        label: "a 421",
        reason: new ApiError(421, "misdirected_request"),
        shown: ERRORS.misdirected,
      },
    ])(
      "stays on the confirmation saying $shown when the approval fails with $label, with Approve and Cancel enabled again",
      async ({ reason, shown }) => {
        // Asserts: the question still shown; alert textContent; Approve and Cancel disabled flags; absence of User code.
        const { fake } = renderPage();
        await reachConfirm(fake);

        fireEvent.click(screen.getByRole("button", { name: "Approve" }));
        await act(async () => {
          nth(fake.approvals, 0).reject(reason);
        });

        expect(screen.getByText(byWholeText(QUESTION))).not.toBeNull();
        expect(screen.getByRole("alert").textContent).toBe(shown);
        expect(
          screen.getByRole<HTMLButtonElement>("button", { name: "Approve" })
            .disabled,
        ).toBe(false);
        expect(
          screen.getByRole<HTMLButtonElement>("button", { name: "Cancel" })
            .disabled,
        ).toBe(false);
        expect(screen.queryByRole("textbox", { name: "User code" })).toBeNull();
      },
    );

    it("approves the same code again when Approve is pressed after a failed approval, and shows approved when it lands", async () => {
      // Asserts: approvePairing call count and second call's code; the will-connect text after the answer.
      const { fake } = renderPage();
      await reachConfirm(fake, ` ${USER_CODE}  `);
      fireEvent.click(screen.getByRole("button", { name: "Approve" }));
      await act(async () => {
        nth(fake.approvals, 0).reject(new TypeError("Failed to fetch"));
      });

      fireEvent.click(screen.getByRole("button", { name: "Approve" }));

      expect(fake.approvePairing).toHaveBeenCalledTimes(2);
      expect(fake.approvePairing.mock.calls[1]?.[0]).toBe(USER_CODE);

      await act(async () => {
        nth(fake.approvals, 1).resolve(DEVICE);
      });

      expect(screen.getByText(byWholeText(WILL_CONNECT))).not.toBeNull();
    });

    it("returns to entry without the error on Cancel from a confirmation that shows one", async () => {
      // Asserts: User code value; absence of the alert; absence of Approve.
      const { fake } = renderPage();
      await reachConfirm(fake);
      fireEvent.click(screen.getByRole("button", { name: "Approve" }));
      await act(async () => {
        nth(fake.approvals, 0).reject(new ApiError(500, "internal"));
      });

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      expect(codeField().value).toBe(USER_CODE);
      expect(screen.queryByRole("alert")).toBeNull();
      expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
    });

    it("never shows an error's own message", async () => {
      // Asserts: alert textContent; document textContent lacks the TypeError's message.
      const { fake } = renderPage();

      typeAndContinue();
      await act(async () => {
        nth(fake.previews, 0).reject(
          new TypeError("request failed: internal detail 7f3a"),
        );
      });

      expect(screen.getByRole("alert").textContent).toBe(ERRORS.failed);
      expect(document.body.textContent).not.toContain("internal detail 7f3a");
    });

    it("clears the error when the code is edited", async () => {
      // Asserts: absence of the alert after the edit; the field's value.
      const { fake } = renderPage();
      typeAndContinue();
      await act(async () => {
        nth(fake.previews, 0).reject(new ApiError(404, "not_found"));
      });
      expect(screen.getByRole("alert").textContent).toBe(ERRORS.unknown);

      fireEvent.change(codeField(), { target: { value: "ABCD-1234" } });

      expect(screen.queryByRole("alert")).toBeNull();
      expect(codeField().value).toBe("ABCD-1234");
    });
  });

  describe("unmount", () => {
    it("aborts previewPairing on unmount and ignores its late answer", async () => {
      // Asserts: aborted flag of previewPairing's signal; console.error call count after the late answer.
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, unmount } = renderPage();
      typeAndContinue();
      const signal = fake.previewPairing.mock.calls[0]?.[1];

      unmount();
      await act(async () => {
        nth(fake.previews, 0).resolve(PREVIEW);
      });

      expect(signal?.aborted).toBe(true);
      expect(consoleError).not.toHaveBeenCalled();
    });

    it("aborts approvePairing on unmount and ignores its late answer", async () => {
      // Asserts: aborted flag of approvePairing's signal; console.error call count after the late answer.
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, unmount } = renderPage();
      await reachConfirm(fake);
      fireEvent.click(screen.getByRole("button", { name: "Approve" }));
      const signal = fake.approvePairing.mock.calls[0]?.[1];

      unmount();
      await act(async () => {
        nth(fake.approvals, 0).resolve(DEVICE);
      });

      expect(signal?.aborted).toBe(true);
      expect(consoleError).not.toHaveBeenCalled();
    });
  });

  it("keeps the code out of web storage and the URL through a whole approval", async () => {
    // Asserts: localStorage.length, sessionStorage.length; location.href lacks the code.
    const { fake } = renderPage();

    await reachApproved(fake);

    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    expect(location.href).not.toContain(USER_CODE);
  });
});
