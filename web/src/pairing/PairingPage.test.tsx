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
 * 7. Start over, from each end state, returns to naming with the last name and
 *    a new Pair starts a new attempt: the field's `value`, `startPairing`'s call
 *    count and its last name argument.
 * 8. Unmounting mid-attempt aborts it and ignores late answers: the `aborted`
 *    flag of the signal given to `startPairing` and to `poll`, then after the
 *    late answer `poll`'s call count, `onPaired`'s call count, the stored token
 *    and `console.error`'s call count.
 * 9. One attempt per tab: with two pages mounted, `startPairing`'s call count
 *    after Pair on both, and again after the first attempt ends by approval,
 *    refusal, a failed start or the first page unmounting.
 * 10. Under `StrictMode` a full pairing still starts and polls once:
 *     `startPairing` and `poll` call counts, `onPaired`'s call count and the
 *     stored token.
 *
 * The per-tab lock is module state, so every test unmounts all it rendered in
 * `afterEach`, which aborts and releases any attempt left in flight.
 *
 * Out of scope: the poll's own timing and retry rules (`api/pairing.test.ts`),
 * HTTP (`api/client.test.ts`), how each state is drawn (`PairingView.test.tsx`),
 * and the guess itself (`deviceName.test.ts`).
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
import { afterEach, describe, expect, it, vi } from "vitest";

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

/** The message each poll end state shows. */
const END_MESSAGES = {
  refused: /Pairing was refused/,
  expired: /The pairing code expired/,
  "gave-up": /Could not reach the server/,
} as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works". Unmounting also releases the per-tab lock.
  cleanup();
  vi.restoreAllMocks();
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
  return queries.getByRole("textbox", {
    name: "Device name",
  }) as HTMLInputElement;
}

/**
 * Returns the Pair button, within `scope` when given.
 *
 * @param scope - The element to search in; the whole document when omitted.
 * @returns The button named `Pair this device`.
 */
function pairButton(scope?: HTMLElement): HTMLButtonElement {
  const queries = scope === undefined ? screen : within(scope);
  return queries.getByRole("button", {
    name: "Pair this device",
  }) as HTMLButtonElement;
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
