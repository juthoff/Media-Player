/**
 * Tests for `PairingPage`, the container that runs one device pairing behind
 * `PairingView`: it starts the attempt, polls for the token, stores it and
 * tells the app.
 *
 * The client and the poll are fakes whose every call returns a promise the
 * test settles by hand, so in-flight states and late answers are observable.
 *
 * Scenarios and the attributes each one checks:
 * 1. Naming is prefilled and quiet: the `Device name` field's `value`, from
 *    `defaultDeviceName` and, without it, `guessDeviceName` of a stubbed
 *    `navigator.userAgent`; the call counts of `startPairing`, `claimPairing`
 *    and `poll` (0).
 * 2. Pair starts once with the trimmed name: the field's `value` after an edit,
 *    `startPairing`'s call count and arguments (the trimmed name and an
 *    `AbortSignal`), the button's `disabled` and the field's `readOnly` while
 *    it is in flight, and the call count after a second click.
 * 3. A started session waits on the code and polls once: the element showing
 *    `userCode`, the name's isolate text, the absence of `deviceCode` from the
 *    page's text, `poll`'s call count and its options (`deviceCode`, `session`,
 *    a live `signal`), and that `options.claim` forwards its arguments and
 *    result to `claimPairing`.
 * 4. An approved poll stores the token before telling the app: the value under
 *    `media-player.device-token` read inside `onPaired`, and `onPaired`'s call
 *    count.
 * 5. Refused, expired and gave-up show their own message: the element holding
 *    it, `onPaired`'s call count and the stored token (none).
 * 6. Failures: a `429` from `startPairing` shows `Pairing could not start` and
 *    `Try again in 30 seconds`; a network `TypeError` the first without any
 *    `Try again`; a poll that rejects with a non-abort error shows `Could not
 *    reach the server`.
 * 7. Start over, from each end state (unsaved included), returns to naming
 *    with the last name and a new Pair starts a new attempt: the field's
 *    `value`, `startPairing`'s call count and its last name argument.
 * 8. Unmounting mid-attempt aborts it and ignores late answers: the `aborted`
 *    flag of the signal given to `startPairing` and to `poll`, then after the
 *    late answer `poll`'s call count, `onPaired`'s call count, the stored token
 *    and `console.error`'s call count.
 * 9. One attempt per tab: with two pages mounted, `startPairing`'s call count
 *    after Pair on both, and again after the first attempt ends by approval,
 *    refusal, a failed start, an approval whose token cannot be stored, or the
 *    first page unmounting.
 * 10. Under `StrictMode` a full pairing still starts and polls once:
 *     `startPairing` and `poll` call counts, `onPaired`'s call count and the
 *     stored token.
 * 11. Typing a code from an administrator (#1008) shows it and sends nothing:
 *     the `Code from an administrator` field's `value`, the call counts of
 *     `claimPairing`, `startPairing` and `poll` (0), and that the code is in
 *     neither `localStorage`, `sessionStorage` nor `location.href`.
 * 12. Use code claims once with the trimmed code: `claimPairing`'s call count
 *     and arguments (the trimmed code and an `AbortSignal`), `Use code`'s and
 *     `Pair this device`'s `disabled` and the code field's `readOnly` while it
 *     is in flight, the call count after a second click, and the call counts
 *     of `startPairing` and `poll` (0).
 * 13. An approved claim stores its token before telling the app: the value
 *     under `media-player.device-token` read inside `onPaired`, `onPaired`'s
 *     call count, the text `This device is paired`, and the call counts of
 *     `startPairing` and `poll` (0).
 * 14. A pending answer, a `404` and a `400` reject the code: the text `That
 *     code was not accepted.`, the field's `value`, `onPaired`'s call count,
 *     the stored token (none), and the code's absence from web storage and
 *     `location.href`.
 * 15. A `500`, a `503`, a `429` without a `Retry-After` and a network
 *     `TypeError` fail the check: the text `Could not check the code. Try
 *     again.`, the absence of the rejection text and of any `Try again in`,
 *     the field's `value`, `onPaired`'s call count and the stored token (none).
 * 16. Editing the code after an error clears it, and the new code can be
 *     used: the absence of the error text, the field's `value`, and
 *     `claimPairing`'s call count and last code argument.
 * 17. Unmounting mid-claim aborts it and ignores a late approval: the
 *     `aborted` flag of the signal given to `claimPairing`, then the stored
 *     token, `onPaired`'s call count and `console.error`'s call count.
 * 18. A claim shares the tab's one-attempt lock with Pair: with two pages
 *     mounted, `claimPairing`'s call count while the first page's Pair is in
 *     flight, `startPairing`'s call count while the first page's claim is in
 *     flight, and again after that claim is rejected.
 * 19. A token the browser will not keep ends in `unsaved`, by either route
 *     (#1288): with `Storage.prototype.setItem` throwing a
 *     `QuotaExceededError`, after an approved poll and after an approved
 *     claim, the text `This browser would not keep the pairing`, the absence
 *     of `This device is paired`, `onPaired`'s call count (0), the stored
 *     token (none), and that `setItem` was asked to store the token.
 * 20. A press the tab's lock refuses says so (#1287): with two pages mounted
 *     and the first page's attempt in flight, after Pair and after Use code on
 *     the second page, the text `Pairing is already running in another view
 *     of this tab.` in the second page's `alert` and its absence from the
 *     first page; the first page's attempt goes on (its user code shown, or
 *     its claim's approval stored and `onPaired` called once); the second
 *     page's code field keeps its `value`; and once the first attempt has
 *     ended, a new Pair on the second page clears the text and starts
 *     (`startPairing`'s call count).
 * 21. A rate-limited claim says when to retry (#1289): after a `429` whose
 *     `retryAfterSeconds` is 30, the exact text `Could not check the code.
 *     Try again in 30 seconds.` in the code's `alert`, the absence of the
 *     generic `Could not check the code. Try again.` and of the rejection
 *     text, and the field's `value`; the hint survives an edit of the name
 *     field and goes with an edit of the code.
 * 22. The Add to Home Screen hint follows the browser (#1298): with
 *     `suggestHomeScreen` true, the hint text on the naming screen and, after
 *     an approved claim, beside `This device is paired`; with it false, the
 *     absence of the hint in both; with it omitted, the hint for a stubbed
 *     Safari `navigator.userAgent` in the browser, and its absence when a
 *     stubbed `navigator.standalone` or `matchMedia("(display-mode:
 *     standalone)")` says the page runs from the Home Screen, and for jsdom's
 *     own user agent.
 *
 * The per-tab lock is module state, so every test unmounts all it rendered in
 * `afterEach`, which aborts and releases any attempt left in flight.
 *
 * Out of scope: the poll's own timing and retry rules (`api/pairing.test.ts`),
 * HTTP (`api/client.test.ts`), how each state is drawn (`PairingView.test.tsx`),
 * the guess itself (`deviceName.test.ts`), and every browser the hint's
 * detection tells apart (`standalone.test.ts`).
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, describe, expect, it, type MockInstance, vi } from "vitest";

import { type ApiClient, ApiError, type ClaimResult } from "../api/client";
import type { PollOptions, PollOutcome } from "../api/pairing";
import { guessDeviceName } from "./deviceName";
import { PairingPage } from "./PairingPage";

/** What `startPairing` answers. */
type PairingSession = components["schemas"]["PairingSession"];

/** The token and device an approved claim carries. */
type DeviceToken = components["schemas"]["DeviceToken"];

/**
 * The `localStorage` key the device token lives under. Spelled out rather
 * than imported, as `App.test.tsx` does; `api/deviceToken.test.ts` pins
 * `DEVICE_TOKEN_KEY` to this same value.
 */
const DEVICE_TOKEN_KEY = "media-player.device-token";

/** The name the page is prefilled with in most tests. */
const DEVICE_NAME = "Living room iPad";

/** The session `startPairing` answers. */
const SESSION: PairingSession = {
  userCode: "ABCD-1234",
  deviceCode: "dc-secret-8Qm2vTn6xYc0LpJh",
  expiresAt: "2026-12-03T12:10:00Z",
  pollIntervalSeconds: 5,
};

/** The token an approved poll carries. */
const ISSUED: DeviceToken = {
  token: "tok-1",
  device: { id: "device-1", name: DEVICE_NAME },
};

/** An iPhone Safari user agent, for the prefill that guesses. */
const IPHONE_UA =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1";

/** A device code an administrator issued through `issuePairing`. */
const ISSUED_CODE = "dc-issued-7Rk3wPz9";

/** The token an approved claim of {@link ISSUED_CODE} carries. */
const CLAIMED: DeviceToken = {
  token: "tok-c",
  device: { id: "device-c", name: DEVICE_NAME },
};

/** The message a code the server turned down shows. */
const CODE_REJECTED = "That code was not accepted.";

/** The message a code that could not be checked shows. */
const CODE_FAILED = "Could not check the code. Try again.";

/** The message a code whose check hit the rate limit with a 30-second wait shows. */
const CODE_RATE_LIMITED = "Could not check the code. Try again in 30 seconds.";

/** The message a press shows when another view of this tab is already pairing. */
const ALREADY_RUNNING =
  /Pairing is already running in another view of this tab\./;

/** The message the end state for a token the browser would not keep shows. */
const UNSAVED_MESSAGE = /This browser would not keep the pairing/;

/** The message each poll end state shows. */
const END_MESSAGES = {
  refused: /Pairing was refused/,
  expired: /The pairing code expired/,
  "gave-up": /Could not reach the server/,
} as const;

/** The Add to Home Screen hint, matched anywhere in an element's own text (#1298). */
const HOME_SCREEN_HINT = /add Media Player to your Home Screen/;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works". Unmounting also releases the per-tab lock.
  cleanup();
  vi.restoreAllMocks();
  // Neither exists in jsdom; scenario 22 defines them for one test.
  Reflect.deleteProperty(navigator, "standalone");
  Reflect.deleteProperty(window, "matchMedia");
  localStorage.clear();
  sessionStorage.clear();
});

/** A promise together with the functions that settle it. */
interface Deferred<T> {
  /** The pending promise handed to the page. */
  promise: Promise<T>;
  /** Fulfils {@link Deferred.promise} with a value. */
  resolve: (value: T) => void;
  /** Rejects {@link Deferred.promise} with a reason. */
  reject: (reason: unknown) => void;
}

/**
 * Creates a promise the test settles by hand.
 *
 * @returns The promise and its resolve and reject functions.
 */
function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (reason: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/**
 * Returns the `index`th recorded deferred, failing the test if that call never
 * happened.
 *
 * @param list - The recorded deferreds.
 * @param index - Which call, zero-based.
 * @returns The deferred of that call.
 */
function nth<T>(list: Deferred<T>[], index: number): Deferred<T> {
  const entry = list[index];
  if (entry === undefined) {
    throw new Error(`expected call #${index} to have been made`);
  }
  return entry;
}

/** A fake client and poll whose calls return promises the test settles. */
interface Fakes {
  /** The client handed to the page. */
  client: Pick<ApiClient, "startPairing" | "claimPairing">;
  /** The `startPairing` mock. */
  startPairing: ReturnType<typeof vi.fn<ApiClient["startPairing"]>>;
  /** The `claimPairing` mock; answers a fixed pending result. */
  claimPairing: ReturnType<typeof vi.fn<ApiClient["claimPairing"]>>;
  /** The injected poll. */
  poll: ReturnType<
    typeof vi.fn<(options: PollOptions) => Promise<PollOutcome>>
  >;
  /** One deferred per `startPairing` call, in call order. */
  starts: Deferred<PairingSession>[];
  /** One deferred per `poll` call, in call order. */
  polls: Deferred<PollOutcome>[];
}

/** The result the fake `claimPairing` answers, for the forwarding check. */
const CLAIM_PENDING: ClaimResult = {
  status: "pending",
  pending: { expiresAt: SESSION.expiresAt, pollIntervalSeconds: 5 },
};

/**
 * Builds a {@link Fakes}. Each `startPairing` and `poll` call records a fresh
 * deferred and returns its promise.
 *
 * @returns The fakes and their recorded deferreds.
 */
function fakes(): Fakes {
  const starts: Deferred<PairingSession>[] = [];
  const polls: Deferred<PollOutcome>[] = [];
  const startPairing = vi.fn<ApiClient["startPairing"]>(() => {
    const next = deferred<PairingSession>();
    starts.push(next);
    return next.promise;
  });
  const claimPairing = vi.fn<ApiClient["claimPairing"]>(() =>
    Promise.resolve(CLAIM_PENDING),
  );
  const poll = vi.fn<(options: PollOptions) => Promise<PollOutcome>>(() => {
    const next = deferred<PollOutcome>();
    polls.push(next);
    return next.promise;
  });
  return {
    client: { startPairing, claimPairing },
    startPairing,
    claimPairing,
    poll,
    starts,
    polls,
  };
}

/** What {@link renderPage} returns. */
interface Rendered {
  /** The fakes the page was given. */
  fake: Fakes;
  /** The `onPaired` mock. */
  onPaired: ReturnType<typeof vi.fn<() => void>>;
  /** The container the page was mounted into. */
  container: HTMLElement;
  /** Unmounts the page. */
  unmount: () => void;
}

/**
 * Renders a page prefilled with {@link DEVICE_NAME} over fresh fakes.
 *
 * @param fake - The fakes to hand the page; fresh ones when omitted.
 * @param onPaired - The `onPaired` mock; a fresh one when omitted.
 * @returns The fakes, the `onPaired` mock, the container and `unmount`.
 */
function renderPage(
  fake: Fakes = fakes(),
  onPaired: ReturnType<typeof vi.fn<() => void>> = vi.fn<() => void>(),
): Rendered {
  const { container, unmount } = render(
    <PairingPage
      client={fake.client}
      onPaired={onPaired}
      defaultDeviceName={DEVICE_NAME}
      poll={fake.poll}
    />,
  );
  return { fake, onPaired, container, unmount };
}

/**
 * Returns the device-name field, within `scope` when given.
 *
 * @param scope - The element to search in; the whole document when omitted.
 * @returns The textbox labelled `Device name`.
 */
function nameField(scope?: HTMLElement): HTMLInputElement {
  const queries = scope === undefined ? screen : within(scope);
  return queries.getByRole<HTMLInputElement>("textbox", {
    name: "Device name",
  });
}

/**
 * Returns the Pair button, within `scope` when given.
 *
 * @param scope - The element to search in; the whole document when omitted.
 * @returns The button named `Pair this device`.
 */
function pairButton(scope?: HTMLElement): HTMLButtonElement {
  const queries = scope === undefined ? screen : within(scope);
  return queries.getByRole<HTMLButtonElement>("button", {
    name: "Pair this device",
  });
}

/**
 * Returns the field for a code from an administrator, within `scope` when given.
 *
 * @param scope - The element to search in; the whole document when omitted.
 * @returns The textbox labelled `Code from an administrator`.
 */
function codeField(scope?: HTMLElement): HTMLInputElement {
  const queries = scope === undefined ? screen : within(scope);
  return queries.getByRole<HTMLInputElement>("textbox", {
    name: "Code from an administrator",
  });
}

/**
 * Returns the Use code button, within `scope` when given.
 *
 * @param scope - The element to search in; the whole document when omitted.
 * @returns The button named `Use code`.
 */
function codeButton(scope?: HTMLElement): HTMLButtonElement {
  const queries = scope === undefined ? screen : within(scope);
  return queries.getByRole<HTMLButtonElement>("button", { name: "Use code" });
}

/**
 * Makes every later `claimPairing` call record a fresh deferred and return its
 * promise, in place of the fixed pending answer.
 *
 * @param fake - The fakes whose `claimPairing` to replace.
 * @returns The list the deferreds are appended to, in call order.
 */
function deferClaims(fake: Fakes): Deferred<ClaimResult>[] {
  const claims: Deferred<ClaimResult>[] = [];
  fake.claimPairing.mockImplementation(() => {
    const next = deferred<ClaimResult>();
    claims.push(next);
    return next.promise;
  });
  return claims;
}

/**
 * Types `code` into the code field and presses Use code, within `scope` when
 * given.
 *
 * @param code - The code to type.
 * @param scope - The page's container; the whole document when omitted.
 */
function typeAndUseCode(code: string, scope?: HTMLElement): void {
  fireEvent.change(codeField(scope), { target: { value: code } });
  fireEvent.click(codeButton(scope));
}

/**
 * Fails the test if `code` is held anywhere outside the page's own state: a
 * value in `localStorage` or `sessionStorage`, or the page's URL.
 *
 * @param code - The code that must not leak.
 */
function expectCodeNotPersisted(code: string): void {
  for (const storage of [localStorage, sessionStorage]) {
    for (let i = 0; i < storage.length; i += 1) {
      const key = storage.key(i) ?? "";
      expect(key).not.toContain(code);
      expect(storage.getItem(key) ?? "").not.toContain(code);
    }
  }
  expect(location.href).not.toContain(code);
}

/**
 * Makes every `localStorage` write throw a `QuotaExceededError`, as private
 * browsing or full storage does, until the returned spy is restored (and in
 * any case by `vi.restoreAllMocks` in `afterEach`).
 *
 * @returns The `Storage.prototype.setItem` spy.
 */
function refuseStorageWrites(): MockInstance<Storage["setItem"]> {
  return vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("quota", "QuotaExceededError");
  });
}

/**
 * Presses Pair and lets `startPairing` answer `session`.
 *
 * @param fake - The page's fakes.
 * @param index - Which `startPairing` call this press makes, zero-based.
 * @param session - The session to answer with.
 */
async function pairAndStart(
  fake: Fakes,
  index = 0,
  session: PairingSession = SESSION,
): Promise<void> {
  fireEvent.click(pairButton());
  await act(async () => {
    nth(fake.starts, index).resolve(session);
  });
}

/**
 * Settles the `index`th poll with `outcome`.
 *
 * @param fake - The page's fakes.
 * @param outcome - How the poll ends.
 * @param index - Which poll, zero-based.
 */
async function endPoll(
  fake: Fakes,
  outcome: PollOutcome,
  index = 0,
): Promise<void> {
  await act(async () => {
    nth(fake.polls, index).resolve(outcome);
  });
}

describe("PairingPage", () => {
  describe("naming", () => {
    it("prefills the name it is given and sends nothing on mount", () => {
      // Asserts: Device name field value; startPairing, claimPairing and poll call counts.
      const { fake } = renderPage();

      expect(nameField().value).toBe(DEVICE_NAME);
      expect(fake.startPairing).not.toHaveBeenCalled();
      expect(fake.claimPairing).not.toHaveBeenCalled();
      expect(fake.poll).not.toHaveBeenCalled();
    });

    it("prefills a name guessed from the user agent when it is given none", () => {
      // Asserts: Device name field value equals guessDeviceName(navigator.userAgent).
      vi.spyOn(navigator, "userAgent", "get").mockReturnValue(IPHONE_UA);
      const fake = fakes();

      render(
        <PairingPage
          client={fake.client}
          onPaired={vi.fn<() => void>()}
          poll={fake.poll}
        />,
      );

      expect(nameField().value).toBe(guessDeviceName(IPHONE_UA));
    });

    it("starts pairing once under the edited, trimmed name and disables Pair while it is in flight", () => {
      // Asserts: field value after the edit; startPairing call count and arguments; button disabled and field readOnly while starting; call count after a second click.
      const { fake } = renderPage();

      fireEvent.change(nameField(), { target: { value: "  Kitchen iPad  " } });
      expect(nameField().value).toBe("  Kitchen iPad  ");
      fireEvent.click(pairButton());

      expect(fake.startPairing).toHaveBeenCalledTimes(1);
      expect(fake.startPairing.mock.calls[0]?.[0]).toBe("Kitchen iPad");
      expect(fake.startPairing.mock.calls[0]?.[1]).toBeInstanceOf(AbortSignal);
      expect(pairButton().disabled).toBe(true);
      expect(nameField().readOnly).toBe(true);

      fireEvent.click(pairButton());
      expect(fake.startPairing).toHaveBeenCalledTimes(1);
    });
  });

  describe("waiting", () => {
    it("shows the user code and the name, never the device code, and polls once with the session", async () => {
      // Asserts: element showing userCode; isolate text of the name; page text lacks deviceCode; poll call count and options; options.claim forwards to claimPairing.
      const { fake, container } = renderPage();

      await pairAndStart(fake);

      expect(screen.getByText(SESSION.userCode).textContent).toBe(
        SESSION.userCode,
      );
      expect(
        Array.from(container.querySelectorAll('bdi[dir="auto"]')).map(
          (bdi) => bdi.textContent,
        ),
      ).toContain(DEVICE_NAME);
      expect(container.textContent).not.toContain(SESSION.deviceCode);

      expect(fake.poll).toHaveBeenCalledTimes(1);
      const options = fake.poll.mock.calls[0]?.[0];
      expect(options?.deviceCode).toBe(SESSION.deviceCode);
      expect(options?.session).toEqual(SESSION);
      expect(options?.signal).toBeInstanceOf(AbortSignal);
      expect(options?.signal?.aborted).toBe(false);

      const claimSignal = new AbortController().signal;
      const claimed = await options?.claim(SESSION.deviceCode, claimSignal);
      expect(fake.claimPairing).toHaveBeenCalledTimes(1);
      expect(fake.claimPairing).toHaveBeenCalledWith(
        SESSION.deviceCode,
        claimSignal,
      );
      expect(claimed).toEqual(CLAIM_PENDING);
    });
  });

  describe("endings", () => {
    it("stores the token before it calls onPaired, once", async () => {
      // Asserts: stored token as read inside onPaired; onPaired call count.
      const seen: (string | null)[] = [];
      const onPaired = vi.fn<() => void>(() => {
        seen.push(localStorage.getItem(DEVICE_TOKEN_KEY));
      });
      const { fake } = renderPage(fakes(), onPaired);

      await pairAndStart(fake);
      await endPoll(fake, { outcome: "approved", token: ISSUED });

      expect(onPaired).toHaveBeenCalledTimes(1);
      expect(seen).toEqual([ISSUED.token]);
    });

    it("says this browser would not keep the pairing, and does not call onPaired, when an approved token cannot be stored", async () => {
      // Asserts: text This browser would not keep the pairing; absence of This device is paired; onPaired call count; stored token; setItem asked to store the token.
      const setItem = refuseStorageWrites();
      const { fake, onPaired } = renderPage();

      await pairAndStart(fake);
      await endPoll(fake, { outcome: "approved", token: ISSUED });

      expect(screen.getByText(UNSAVED_MESSAGE)).not.toBeNull();
      expect(screen.queryByText(/This device is paired/)).toBeNull();
      expect(onPaired).not.toHaveBeenCalled();
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      expect(setItem).toHaveBeenCalledWith(DEVICE_TOKEN_KEY, ISSUED.token);
    });

    it.each(["refused", "expired", "gave-up"] as const)(
      "shows the %s message, stores no token and does not call onPaired",
      async (outcome) => {
        // Asserts: element holding the outcome's message; onPaired call count; stored token.
        const { fake, onPaired } = renderPage();

        await pairAndStart(fake);
        await endPoll(fake, { outcome });

        expect(screen.getByText(END_MESSAGES[outcome])).not.toBeNull();
        expect(onPaired).not.toHaveBeenCalled();
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      },
    );

    it("says pairing could not start and when to retry when startPairing is rate limited", async () => {
      // Asserts: text Pairing could not start; text Try again in 30 seconds; poll call count.
      const { fake } = renderPage();

      fireEvent.click(pairButton());
      await act(async () => {
        nth(fake.starts, 0).reject(new ApiError(429, "rate_limited", 30));
      });

      expect(screen.getByText(/Pairing could not start/)).not.toBeNull();
      expect(screen.getByText(/Try again in 30 seconds/)).not.toBeNull();
      expect(fake.poll).not.toHaveBeenCalled();
    });

    it("says pairing could not start, with no retry time, when startPairing fails on the network", async () => {
      // Asserts: text Pairing could not start; absence of any Try again text.
      const { fake } = renderPage();

      fireEvent.click(pairButton());
      await act(async () => {
        nth(fake.starts, 0).reject(new TypeError("Failed to fetch"));
      });

      expect(screen.getByText(/Pairing could not start/)).not.toBeNull();
      expect(screen.queryByText(/Try again/)).toBeNull();
    });

    it("says it could not reach the server when the poll rejects with a non-abort error", async () => {
      // Asserts: text Could not reach the server; onPaired call count; stored token.
      const { fake, onPaired } = renderPage();

      await pairAndStart(fake);
      await act(async () => {
        nth(fake.polls, 0).reject(new ApiError(400, "bad_request"));
      });

      expect(screen.getByText(/Could not reach the server/)).not.toBeNull();
      expect(onPaired).not.toHaveBeenCalled();
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
    });
  });

  describe("start over", () => {
    /** One way an attempt can end in a state that offers Start over. */
    interface Ending {
      /** The ending, for the test title. */
      label: string;
      /**
       * Drives the page's first attempt to that ending, after the field was
       * set and before Start over.
       */
      end: (fake: Fakes) => Promise<void>;
    }

    /** Every ending that offers Start over. */
    const ENDINGS: Ending[] = [
      {
        label: "refused",
        end: async (fake) => {
          await pairAndStart(fake);
          await endPoll(fake, { outcome: "refused" });
        },
      },
      {
        label: "expired",
        end: async (fake) => {
          await pairAndStart(fake);
          await endPoll(fake, { outcome: "expired" });
        },
      },
      {
        label: "gave-up",
        end: async (fake) => {
          await pairAndStart(fake);
          await endPoll(fake, { outcome: "gave-up" });
        },
      },
      {
        label: "failed",
        end: async (fake) => {
          fireEvent.click(pairButton());
          await act(async () => {
            nth(fake.starts, 0).reject(new ApiError(429, "rate_limited", 30));
          });
        },
      },
      {
        label: "unsaved",
        end: async (fake) => {
          // Only the first attempt's write is refused: storage that has
          // recovered must not stand in the way of the next attempt.
          const setItem = refuseStorageWrites();
          await pairAndStart(fake);
          await endPoll(fake, { outcome: "approved", token: ISSUED });
          setItem.mockRestore();
        },
      },
    ];

    it.each(ENDINGS)(
      "returns from $label to naming with the last name, and a new Pair starts a new attempt",
      async ({ end }) => {
        // Asserts: field value after Start over; startPairing call count and its last name argument.
        const { fake } = renderPage();
        fireEvent.change(nameField(), { target: { value: "Kitchen iPad" } });

        await end(fake);
        fireEvent.click(screen.getByRole("button", { name: "Start over" }));

        expect(nameField().value).toBe("Kitchen iPad");
        fireEvent.click(pairButton());
        expect(fake.startPairing).toHaveBeenCalledTimes(2);
        expect(fake.startPairing.mock.calls[1]?.[0]).toBe("Kitchen iPad");
      },
    );
  });

  describe("unmount", () => {
    it("aborts startPairing on unmount and ignores its late answer", async () => {
      // Asserts: aborted flag of startPairing's signal; poll call count, onPaired call count and console.error call count after the late answer.
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, onPaired, unmount } = renderPage();
      fireEvent.click(pairButton());
      const signal = fake.startPairing.mock.calls[0]?.[1];

      unmount();
      await act(async () => {
        nth(fake.starts, 0).resolve(SESSION);
      });

      expect(signal?.aborted).toBe(true);
      expect(fake.poll).not.toHaveBeenCalled();
      expect(onPaired).not.toHaveBeenCalled();
      expect(consoleError).not.toHaveBeenCalled();
    });

    it("aborts the poll on unmount and stores nothing when it answers late", async () => {
      // Asserts: aborted flag of the poll's signal; stored token, onPaired call count and console.error call count after the late approval.
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, onPaired, unmount } = renderPage();
      await pairAndStart(fake);
      const signal = fake.poll.mock.calls[0]?.[0].signal;

      unmount();
      await endPoll(fake, { outcome: "approved", token: ISSUED });

      expect(signal?.aborted).toBe(true);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      expect(onPaired).not.toHaveBeenCalled();
      expect(consoleError).not.toHaveBeenCalled();
    });
  });

  describe("one attempt per tab", () => {
    /** One way the first page's attempt can end and release the tab. */
    interface Release {
      /** The ending, for the test title. */
      label: string;
      /** Ends the first page's in-flight `startPairing`. */
      release: (first: Rendered) => Promise<void>;
    }

    /** Every way the first attempt can end. */
    const RELEASES: Release[] = [
      {
        label: "is approved",
        release: async ({ fake }) => {
          await act(async () => {
            nth(fake.starts, 0).resolve(SESSION);
          });
          await endPoll(fake, { outcome: "approved", token: ISSUED });
        },
      },
      {
        label: "is refused",
        release: async ({ fake }) => {
          await act(async () => {
            nth(fake.starts, 0).resolve(SESSION);
          });
          await endPoll(fake, { outcome: "refused" });
        },
      },
      {
        label: "fails to start",
        release: async ({ fake }) => {
          await act(async () => {
            nth(fake.starts, 0).reject(new TypeError("Failed to fetch"));
          });
        },
      },
      {
        label: "cannot store the token",
        release: async ({ fake }) => {
          refuseStorageWrites();
          await act(async () => {
            nth(fake.starts, 0).resolve(SESSION);
          });
          await endPoll(fake, { outcome: "approved", token: ISSUED });
        },
      },
      {
        label: "is unmounted",
        release: async ({ unmount }) => {
          unmount();
          await act(async () => undefined);
        },
      },
    ];

    it.each(RELEASES)(
      "lets a second page start only after the first attempt $label",
      async ({ release }) => {
        // Asserts: shared startPairing call count after Pair on both pages, then after the first attempt ends and the second presses Pair again.
        const shared = fakes();
        const first = renderPage(shared);
        const second = renderPage(shared);

        fireEvent.click(pairButton(first.container));
        fireEvent.click(pairButton(second.container));
        expect(shared.startPairing).toHaveBeenCalledTimes(1);

        await release(first);
        fireEvent.click(pairButton(second.container));

        expect(shared.startPairing).toHaveBeenCalledTimes(2);
      },
    );
  });

  describe("code from an administrator", () => {
    /** One answer to a claim of an issued code, and how to give it. */
    interface CodeAnswer {
      /** The answer, for the test title. */
      label: string;
      /** Settles the claim's deferred with that answer. */
      answer: (claim: Deferred<ClaimResult>) => void;
    }

    /** Answers that mean the code is not an approved issued code. */
    const REJECTIONS: CodeAnswer[] = [
      {
        label: "a pending answer",
        answer: (claim) => claim.resolve(CLAIM_PENDING),
      },
      {
        label: "a 404",
        answer: (claim) => claim.reject(new ApiError(404, "not_found")),
      },
      {
        label: "a 400",
        answer: (claim) => claim.reject(new ApiError(400, "bad_request")),
      },
    ];

    /** Answers that mean the code could not be checked. */
    const FAILURES: CodeAnswer[] = [
      {
        label: "a 500",
        answer: (claim) => claim.reject(new ApiError(500, "internal")),
      },
      {
        label: "a 503",
        answer: (claim) => claim.reject(new ApiError(503, "unavailable")),
      },
      {
        label: "a 429 without a Retry-After",
        answer: (claim) => claim.reject(new ApiError(429, "rate_limited")),
      },
      {
        label: "a network TypeError",
        answer: (claim) => claim.reject(new TypeError("Failed to fetch")),
      },
    ];

    it("shows a typed code and sends nothing, keeping the code out of storage and the URL", () => {
      // Asserts: code field value; claimPairing, startPairing and poll call counts; the code absent from web storage and location.href.
      const { fake } = renderPage();

      fireEvent.change(codeField(), { target: { value: ISSUED_CODE } });

      expect(codeField().value).toBe(ISSUED_CODE);
      expect(fake.claimPairing).not.toHaveBeenCalled();
      expect(fake.startPairing).not.toHaveBeenCalled();
      expect(fake.poll).not.toHaveBeenCalled();
      expectCodeNotPersisted(ISSUED_CODE);
    });

    it("claims once with the trimmed code and locks Use code, Pair and the field while it is in flight", () => {
      // Asserts: claimPairing call count and arguments; Use code and Pair disabled, code field readOnly while claiming; call count after a second click; startPairing and poll call counts.
      const { fake } = renderPage();
      deferClaims(fake);

      typeAndUseCode(`  ${ISSUED_CODE}  `);

      expect(fake.claimPairing).toHaveBeenCalledTimes(1);
      expect(fake.claimPairing.mock.calls[0]?.[0]).toBe(ISSUED_CODE);
      expect(fake.claimPairing.mock.calls[0]?.[1]).toBeInstanceOf(AbortSignal);
      expect(codeButton().disabled).toBe(true);
      expect(pairButton().disabled).toBe(true);
      expect(codeField().readOnly).toBe(true);

      fireEvent.click(codeButton());
      expect(fake.claimPairing).toHaveBeenCalledTimes(1);
      expect(fake.startPairing).not.toHaveBeenCalled();
      expect(fake.poll).not.toHaveBeenCalled();
    });

    it("stores the claimed token before it calls onPaired, once, without starting or polling", async () => {
      // Asserts: stored token as read inside onPaired; onPaired call count; text This device is paired; startPairing and poll call counts.
      const seen: (string | null)[] = [];
      const onPaired = vi.fn<() => void>(() => {
        seen.push(localStorage.getItem(DEVICE_TOKEN_KEY));
      });
      const { fake } = renderPage(fakes(), onPaired);
      const claims = deferClaims(fake);

      typeAndUseCode(ISSUED_CODE);
      await act(async () => {
        nth(claims, 0).resolve({ status: "approved", token: CLAIMED });
      });

      expect(onPaired).toHaveBeenCalledTimes(1);
      expect(seen).toEqual(["tok-c"]);
      expect(screen.getByText(/This device is paired/)).not.toBeNull();
      expect(fake.startPairing).not.toHaveBeenCalled();
      expect(fake.poll).not.toHaveBeenCalled();
    });

    it("says this browser would not keep the pairing, and does not call onPaired, when a claimed token cannot be stored", async () => {
      // Asserts: text This browser would not keep the pairing; absence of This device is paired; onPaired call count; stored token; setItem asked to store the token.
      const setItem = refuseStorageWrites();
      const { fake, onPaired } = renderPage();
      const claims = deferClaims(fake);

      typeAndUseCode(ISSUED_CODE);
      await act(async () => {
        nth(claims, 0).resolve({ status: "approved", token: CLAIMED });
      });

      expect(screen.getByText(UNSAVED_MESSAGE)).not.toBeNull();
      expect(screen.queryByText(/This device is paired/)).toBeNull();
      expect(onPaired).not.toHaveBeenCalled();
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      expect(setItem).toHaveBeenCalledWith(DEVICE_TOKEN_KEY, CLAIMED.token);
    });

    it.each(REJECTIONS)(
      "says the code was not accepted after $label, keeps it in the field and stores nothing",
      async ({ answer }) => {
        // Asserts: text That code was not accepted.; code field value; onPaired call count; stored token; the code absent from web storage and location.href.
        const { fake, onPaired } = renderPage();
        const claims = deferClaims(fake);

        typeAndUseCode(ISSUED_CODE);
        await act(async () => {
          answer(nth(claims, 0));
        });

        expect(screen.getByText(CODE_REJECTED)).not.toBeNull();
        expect(codeField().value).toBe(ISSUED_CODE);
        expect(onPaired).not.toHaveBeenCalled();
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
        expectCodeNotPersisted(ISSUED_CODE);
      },
    );

    it.each(FAILURES)(
      "says the code could not be checked after $label and keeps it in the field",
      async ({ answer }) => {
        // Asserts: text Could not check the code. Try again.; absence of the rejection text and of any Try again in; code field value; onPaired call count; stored token.
        const { fake, onPaired } = renderPage();
        const claims = deferClaims(fake);

        typeAndUseCode(ISSUED_CODE);
        await act(async () => {
          answer(nth(claims, 0));
        });

        expect(screen.getByText(CODE_FAILED)).not.toBeNull();
        expect(screen.queryByText(CODE_REJECTED)).toBeNull();
        expect(screen.queryByText(/Try again in/)).toBeNull();
        expect(codeField().value).toBe(ISSUED_CODE);
        expect(onPaired).not.toHaveBeenCalled();
        expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      },
    );

    it("says when to retry the code after a 429 that names a wait", async () => {
      // Asserts: exact text of the alert Could not check the code. Try again in 30 seconds.; absence of the generic failure text and of the rejection text; code field value.
      const { fake } = renderPage();
      const claims = deferClaims(fake);

      typeAndUseCode(ISSUED_CODE);
      await act(async () => {
        nth(claims, 0).reject(new ApiError(429, "rate_limited", 30));
      });

      expect(screen.getByRole("alert").textContent).toBe(CODE_RATE_LIMITED);
      expect(screen.queryByText(CODE_FAILED)).toBeNull();
      expect(screen.queryByText(CODE_REJECTED)).toBeNull();
      expect(codeField().value).toBe(ISSUED_CODE);
    });

    it("keeps the code's retry wait when only the name is edited, and drops it with an edit of the code", async () => {
      // Asserts: the rate-limited text after an edit of the name field; absence of any Try again in after an edit of the code field.
      const { fake } = renderPage();
      const claims = deferClaims(fake);
      typeAndUseCode(ISSUED_CODE);
      await act(async () => {
        nth(claims, 0).reject(new ApiError(429, "rate_limited", 30));
      });

      fireEvent.change(nameField(), { target: { value: "Kitchen" } });
      expect(screen.getByText(CODE_RATE_LIMITED)).not.toBeNull();

      fireEvent.change(codeField(), { target: { value: "dc-other" } });
      expect(screen.queryByText(/Try again in/)).toBeNull();
    });

    it("claims a code typed in groups of four without its spaces", () => {
      // Asserts: claimPairing's code argument.
      const { fake } = renderPage();
      deferClaims(fake);

      typeAndUseCode("dc-i ssue d-7K");

      expect(fake.claimPairing.mock.calls[0]?.[0]).toBe("dc-issued-7K");
    });

    it("keeps the code's error when only the name is edited", async () => {
      // Asserts: the rejection text after an edit of the name field; code field value.
      const { fake } = renderPage();
      const claims = deferClaims(fake);
      typeAndUseCode(ISSUED_CODE);
      await act(async () => {
        nth(claims, 0).reject(new ApiError(404, "not_found"));
      });

      fireEvent.change(nameField(), { target: { value: "Kitchen" } });

      expect(screen.getByText(CODE_REJECTED)).not.toBeNull();
      expect(codeField().value).toBe(ISSUED_CODE);
    });

    it("clears the error on the next edit, and the edited code can be used", async () => {
      // Asserts: absence of the rejection text after the edit; code field value; claimPairing call count and last code argument.
      const { fake } = renderPage();
      const claims = deferClaims(fake);
      typeAndUseCode(ISSUED_CODE);
      await act(async () => {
        nth(claims, 0).reject(new ApiError(404, "not_found"));
      });
      expect(screen.getByText(CODE_REJECTED)).not.toBeNull();

      fireEvent.change(codeField(), { target: { value: "dc-other" } });

      expect(screen.queryByText(CODE_REJECTED)).toBeNull();
      expect(codeField().value).toBe("dc-other");
      fireEvent.click(codeButton());
      expect(fake.claimPairing).toHaveBeenCalledTimes(2);
      expect(fake.claimPairing.mock.calls[1]?.[0]).toBe("dc-other");
    });

    it("aborts the claim on unmount and stores nothing when it is approved late", async () => {
      // Asserts: aborted flag of claimPairing's signal; stored token, onPaired call count and console.error call count after the late approval.
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, onPaired, unmount } = renderPage();
      const claims = deferClaims(fake);
      typeAndUseCode(ISSUED_CODE);
      const signal = fake.claimPairing.mock.calls[0]?.[1];

      unmount();
      await act(async () => {
        nth(claims, 0).resolve({ status: "approved", token: CLAIMED });
      });

      expect(signal?.aborted).toBe(true);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBeNull();
      expect(onPaired).not.toHaveBeenCalled();
      expect(consoleError).not.toHaveBeenCalled();
    });

    it("claims nothing on a second page while the first page's Pair is in flight", () => {
      // Asserts: shared claimPairing call count after Use code on the second page.
      const shared = fakes();
      deferClaims(shared);
      const first = renderPage(shared);
      const second = renderPage(shared);

      fireEvent.click(pairButton(first.container));
      typeAndUseCode(ISSUED_CODE, second.container);

      expect(shared.startPairing).toHaveBeenCalledTimes(1);
      expect(shared.claimPairing).not.toHaveBeenCalled();
    });

    it("starts nothing on a second page while the first page's claim is in flight, and starts once it is rejected", async () => {
      // Asserts: shared startPairing call count after Pair on the second page, before and after the first page's claim is rejected.
      const shared = fakes();
      const claims = deferClaims(shared);
      const first = renderPage(shared);
      const second = renderPage(shared);

      typeAndUseCode(ISSUED_CODE, first.container);
      expect(shared.claimPairing).toHaveBeenCalledTimes(1);
      fireEvent.click(pairButton(second.container));
      expect(shared.startPairing).not.toHaveBeenCalled();

      await act(async () => {
        nth(claims, 0).reject(new ApiError(404, "not_found"));
      });
      fireEvent.click(pairButton(second.container));

      expect(shared.startPairing).toHaveBeenCalledTimes(1);
    });
  });

  describe("a press the tab's lock refuses", () => {
    it("says pairing is already running when Pair is pressed on a second page, leaves the first attempt going, and starts once it has ended", async () => {
      // Asserts: already-running text in the second page's alert and not in the first page; the first page's user code; startPairing call count; absence of the text after the second page's new Pair.
      const shared = fakes();
      const first = renderPage(shared);
      const second = renderPage(shared);

      fireEvent.click(pairButton(first.container));
      fireEvent.click(pairButton(second.container));

      expect(within(second.container).getByRole("alert").textContent).toMatch(
        ALREADY_RUNNING,
      );
      expect(within(first.container).queryByText(ALREADY_RUNNING)).toBeNull();
      expect(shared.startPairing).toHaveBeenCalledTimes(1);

      await act(async () => {
        nth(shared.starts, 0).resolve(SESSION);
      });
      expect(
        within(first.container).getByText(SESSION.userCode).textContent,
      ).toBe(SESSION.userCode);

      await endPoll(shared, { outcome: "refused" });
      fireEvent.click(pairButton(second.container));

      expect(within(second.container).queryByText(ALREADY_RUNNING)).toBeNull();
      expect(shared.startPairing).toHaveBeenCalledTimes(2);
    });

    it("says pairing is already running when Use code is pressed on a second page, keeps the code, and leaves the first claim to pair", async () => {
      // Asserts: already-running text in the second page's alert and not in the first page; the second page's code field value; claimPairing call count; the first claim's token stored and onPaired call count.
      const shared = fakes();
      const claims = deferClaims(shared);
      const first = renderPage(shared);
      const second = renderPage(shared);

      typeAndUseCode(ISSUED_CODE, first.container);
      typeAndUseCode("dc-other-code", second.container);

      expect(within(second.container).getByRole("alert").textContent).toMatch(
        ALREADY_RUNNING,
      );
      expect(within(first.container).queryByText(ALREADY_RUNNING)).toBeNull();
      expect(codeField(second.container).value).toBe("dc-other-code");
      expect(shared.claimPairing).toHaveBeenCalledTimes(1);

      await act(async () => {
        nth(claims, 0).resolve({ status: "approved", token: CLAIMED });
      });

      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(CLAIMED.token);
      expect(first.onPaired).toHaveBeenCalledTimes(1);
      expect(second.onPaired).not.toHaveBeenCalled();
    });
  });

  describe("Add to Home Screen hint", () => {
    /**
     * Renders a page with `suggestHomeScreen` set as given.
     *
     * @param suggestHomeScreen - The prop, or undefined to leave it out.
     * @returns The fakes the page was given.
     */
    function renderWithHint(suggestHomeScreen: boolean | undefined): Fakes {
      const fake = fakes();
      render(
        <PairingPage
          client={fake.client}
          onPaired={vi.fn<() => void>()}
          defaultDeviceName={DEVICE_NAME}
          poll={fake.poll}
          {...(suggestHomeScreen === undefined ? {} : { suggestHomeScreen })}
        />,
      );
      return fake;
    }

    /**
     * Claims an issued code and lets the server approve it, which leaves the
     * page in its paired state.
     *
     * @param fake - The page's fakes.
     */
    async function claimAndApprove(fake: Fakes): Promise<void> {
      const claims = deferClaims(fake);
      typeAndUseCode(ISSUED_CODE);
      await act(async () => {
        nth(claims, 0).resolve({ status: "approved", token: CLAIMED });
      });
      expect(screen.getByText(/This device is paired/)).not.toBeNull();
    }

    it("shows the hint while naming and once paired when told to suggest the Home Screen", async () => {
      // Asserts: the hint text on the naming screen; This device is paired and the hint text after an approved claim.
      const fake = renderWithHint(true);

      expect(screen.getByText(HOME_SCREEN_HINT)).not.toBeNull();

      await claimAndApprove(fake);

      expect(screen.getByText(HOME_SCREEN_HINT)).not.toBeNull();
    });

    it("shows no hint while naming or once paired when told not to", async () => {
      // Asserts: absence of the hint text on the naming screen and after an approved claim.
      const fake = renderWithHint(false);

      expect(screen.queryByText(HOME_SCREEN_HINT)).toBeNull();

      await claimAndApprove(fake);

      expect(screen.queryByText(HOME_SCREEN_HINT)).toBeNull();
    });

    it("shows the hint by itself in Safari in the browser", () => {
      // Asserts: the hint text with a stubbed Safari user agent and neither standalone signal.
      vi.spyOn(navigator, "userAgent", "get").mockReturnValue(IPHONE_UA);

      renderWithHint(undefined);

      expect(screen.getByText(HOME_SCREEN_HINT)).not.toBeNull();
    });

    it.each([
      {
        label: "navigator.standalone",
        stub: (): void => {
          Object.defineProperty(navigator, "standalone", {
            configurable: true,
            value: true,
          });
        },
      },
      {
        label: "display-mode: standalone",
        stub: (): void => {
          Object.defineProperty(window, "matchMedia", {
            configurable: true,
            value: (query: string) => ({
              matches: query === "(display-mode: standalone)",
            }),
          });
        },
      },
    ])(
      "shows no hint by itself in Safari running from the Home Screen by $label",
      ({ stub }) => {
        // Asserts: absence of the hint text with a stubbed Safari user agent and one standalone signal.
        vi.spyOn(navigator, "userAgent", "get").mockReturnValue(IPHONE_UA);
        stub();

        renderWithHint(undefined);

        expect(screen.queryByText(HOME_SCREEN_HINT)).toBeNull();
      },
    );

    it("shows no hint by itself outside Safari", () => {
      // Asserts: absence of the hint text under jsdom's own user agent.
      renderWithHint(undefined);

      expect(screen.queryByText(HOME_SCREEN_HINT)).toBeNull();
    });
  });

  describe("StrictMode", () => {
    it("starts and polls once for a full pairing", async () => {
      // Asserts: startPairing and poll call counts; onPaired call count; stored token.
      const fake = fakes();
      const onPaired = vi.fn<() => void>();
      render(
        <StrictMode>
          <PairingPage
            client={fake.client}
            onPaired={onPaired}
            defaultDeviceName={DEVICE_NAME}
            poll={fake.poll}
          />
        </StrictMode>,
      );

      await pairAndStart(fake);
      await endPoll(fake, { outcome: "approved", token: ISSUED });

      expect(fake.startPairing).toHaveBeenCalledTimes(1);
      expect(fake.poll).toHaveBeenCalledTimes(1);
      expect(onPaired).toHaveBeenCalledTimes(1);
      expect(localStorage.getItem(DEVICE_TOKEN_KEY)).toBe(ISSUED.token);
    });
  });
});
