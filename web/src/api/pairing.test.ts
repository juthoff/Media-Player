/**
 * Tests for `pollForToken`, the loop that polls `claimPairing` until the
 * attempt is approved, refused, expired, or has failed too often in a row.
 *
 * Every test but those under "default clock" drives the loop with an injected
 * fake clock: `sleep` records each wait and advances the fake `now` by it, and
 * `claim` is a scripted fake that answers or rejects per call.
 *
 * Scenarios and the attributes each one checks:
 * 1. The loop waits the poll interval before every claim, taking it from each
 *    202 body, and never waits less than one second, an interval that is zero,
 *    negative, NaN or missing included: the list of `sleep` durations, the
 *    number of claims, and the device code and signal each claim was given.
 * 2. A 200 ends the loop as approved: `outcome`, `token`, and the number of
 *    claims.
 * 3. A 404 ends the loop as refused after one claim: `outcome`, the number of
 *    claims, and the `sleep` durations.
 * 4. The attempt's expiry ends the loop: `outcome` is expired, no claim is made
 *    once `now()` reaches `expiresAt`, and no `sleep` outlasts the time left —
 *    the `sleep` durations and the number of claims, for an expiry already
 *    past, one shorter than the interval, and one reached after a pending
 *    answer; an `expiresAt` that is not a date resolves expired with no
 *    `sleep` and no claim.
 * 5. A 429 backs off: the `sleep` durations grow as interval × 2^n, are capped
 *    at `MAX_BACKOFF_SECONDS`, give way to a longer `retryAfterSeconds`, and
 *    return to the plain interval after a 202.
 * 6. A network failure or a 5xx backs off the same way and, after
 *    `MAX_CONSECUTIVE_FAILURES` in a row (429s included), ends the loop as
 *    gave-up: `outcome`, the number of claims and the `sleep` durations; a 202
 *    in between resets the count.
 * 7. A 400, 401 or 403 rejects the loop with that very `ApiError`: the
 *    rejection's identity, the number of claims.
 * 8. An abort rejects the loop with the signal's reason: before the start (no
 *    claim made), during a sleep and after a sleep that resolved regardless
 *    (no claim after it), and during a claim, whatever that claim then fails
 *    with (an abort error, a network error, even a 404: never refused, never
 *    retried) — the rejection's identity and the number of claims.
 * 9. The loop always ends: with every claim pending for an hour-long attempt
 *    polled each second, `outcome` is expired and the number of claims is at
 *    most expiry ÷ interval + 1; with a clock that never advances, `outcome`
 *    is expired after exactly ceil(life ÷ 1 s) + 1 claims.
 * 10. The exported limits: `MAX_BACKOFF_SECONDS` and
 *     `MAX_CONSECUTIVE_FAILURES`.
 * 11. Without an injected clock the loop uses real timers (Vitest's fake
 *     timers): the number of claims before and after the interval elapses, and
 *     `outcome`; after a normal wait the abort listener removed is the one
 *     added and no timer is left pending; an abort during the wait rejects with
 *     the signal's reason and clears the timer (pending timer count, number of
 *     claims); an abort just before the wait rejects at once; a wait longer
 *     than `setTimeout` allows, from the interval or a `Retry-After`, is
 *     clamped to 2^31 − 1 ms rather than overflowing into an immediate claim —
 *     the number of claims one second in, just before and at that delay.
 *
 * Side effects: none beyond the injected `claim` and `sleep`; storing the token
 * is the caller's job and is out of scope here.
 */
import type { components } from "@media-player/api-client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError, type ClaimResult } from "./client";
import {
  MAX_BACKOFF_SECONDS,
  MAX_CONSECUTIVE_FAILURES,
  pollForToken,
  type PollOptions,
} from "./pairing";

/** The token and device a 200 from `claimPairing` carries. */
type DeviceToken = components["schemas"]["DeviceToken"];

/** The fake clock's starting instant, in ms since the epoch. */
const START_MS = Date.parse("2026-11-14T12:00:00Z");

/** One second, in ms. */
const SECOND = 1000;

/** The long secret the device kept from `startPairing`. */
const DEVICE_CODE = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN";

/** The token and device an approved claim answers with. */
const ISSUED: DeviceToken = {
  token: "mpt_7Fq2LxV9nR4sYb1KdW8jHcZ0aTgE",
  device: { id: "device-1", name: "Living room iPad" },
};

/** An expiry an hour after {@link START_MS}, far enough that no test but the expiry ones reaches it. */
const FAR_EXPIRY = new Date(START_MS + 3600 * SECOND).toISOString();

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/**
 * Formats an instant a given number of seconds after {@link START_MS}.
 *
 * @param seconds - The offset from the start, negative for the past.
 * @returns The instant as an ISO 8601 string, as the contract's `expiresAt`.
 */
function secondsFromStart(seconds: number): string {
  return new Date(START_MS + seconds * SECOND).toISOString();
}

/**
 * A 202 answer as `claimPairing` resolves it.
 *
 * @param pollIntervalSeconds - The interval the body names.
 * @returns The pending claim result.
 */
function pending(pollIntervalSeconds: number): ClaimResult {
  return {
    status: "pending",
    pending: { expiresAt: FAR_EXPIRY, pollIntervalSeconds },
  };
}

/** A 200 answer as `claimPairing` resolves it. */
const APPROVED: ClaimResult = { status: "approved", token: ISSUED };

/** One scripted answer: a result to resolve with, or an error to reject with. */
type Step = ClaimResult | Error;

/**
 * Builds a fake `claim` that answers each call with the next scripted step.
 * Running out of script rejects with a non-retryable `ApiError` 400 coded
 * `script_exhausted`, so an unexpected extra claim fails the test loudly.
 *
 * @param steps - The answers, in call order.
 * @returns The fake, whose `mock.calls` record each claim's arguments.
 */
function scriptedClaim(steps: readonly Step[]) {
  const queue = [...steps];
  return vi.fn<PollOptions["claim"]>(async () => {
    const next = queue.shift();
    if (next === undefined) {
      throw new ApiError(400, "script_exhausted");
    }
    if (next instanceof Error) {
      throw next;
    }
    return next;
  });
}

/** A fake clock: a `now` and a `sleep` that advances it, plus the waits it saw. */
interface FakeClock {
  /** The fake current instant, in ms since the epoch. */
  now: () => number;
  /** Records the wait, rejects with the signal's reason if aborted, else advances `now`. */
  sleep: (ms: number, signal?: AbortSignal) => Promise<void>;
  /** Every duration `sleep` was asked for, in order. */
  sleeps: number[];
}

/**
 * Builds a {@link FakeClock} starting at {@link START_MS}.
 *
 * @param onSleep - Called with the 1-based index of each sleep before it
 *   settles, so a test can abort "during" a given sleep.
 * @returns The clock.
 */
function fakeClock(onSleep?: (index: number) => void): FakeClock {
  let nowMs = START_MS;
  const sleeps: number[] = [];
  return {
    now: () => nowMs,
    sleeps,
    sleep: async (ms, signal) => {
      sleeps.push(ms);
      onSleep?.(sleeps.length);
      if (signal?.aborted) {
        throw signal.reason;
      }
      nowMs += ms;
    },
  };
}

/**
 * Awaits a promise that must reject and returns what it rejected with.
 *
 * @param promise - The promise expected to reject.
 * @returns The rejection reason.
 */
async function rejectionOf(promise: Promise<unknown>): Promise<unknown> {
  try {
    await promise;
  } catch (error) {
    return error;
  }
  throw new Error("expected the promise to reject");
}

describe("pollForToken polling cadence", () => {
  it("waits the session interval before the first claim and each 202's interval after it", async () => {
    // Asserts: sleep durations, claim count, device code and signal passed to every claim.
    const clock = fakeClock();
    const claim = scriptedClaim([pending(5), pending(3), APPROVED]);
    const controller = new AbortController();

    await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
      signal: controller.signal,
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(clock.sleeps).toEqual([5 * SECOND, 5 * SECOND, 3 * SECOND]);
    expect(claim).toHaveBeenCalledTimes(3);
    for (const call of claim.mock.calls) {
      expect(call).toEqual([DEVICE_CODE, controller.signal]);
    }
  });

  it.each([{ interval: 0 }, { interval: -2 }, { interval: Number.NaN }])(
    "treats an interval of $interval as one second, from the session and from a 202",
    async ({ interval }) => {
      // Asserts: sleep durations are 1000 ms each, claim count.
      const clock = fakeClock();
      const claim = scriptedClaim([pending(interval), APPROVED]);

      await pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: interval },
        now: clock.now,
        sleep: clock.sleep,
      });

      expect(clock.sleeps).toEqual([SECOND, SECOND]);
      expect(claim).toHaveBeenCalledTimes(2);
    },
  );

  it("treats a session and a 202 that carry no interval at all as one second", async () => {
    // Asserts: sleep durations are 1000 ms each, claim count.
    const clock = fakeClock();
    // An off-contract body missing the field: the types say it is always there.
    const noInterval = {
      status: "pending",
      pending: { expiresAt: FAR_EXPIRY },
    } as unknown as ClaimResult;
    const claim = scriptedClaim([noInterval, APPROVED]);

    await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY } as PollOptions["session"],
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(clock.sleeps).toEqual([SECOND, SECOND]);
    expect(claim).toHaveBeenCalledTimes(2);
  });
});

describe("pollForToken outcomes", () => {
  it("resolves approved with the issued token and stops claiming", async () => {
    // Asserts: outcome, token, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([pending(5), APPROVED]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(result).toEqual({ outcome: "approved", token: ISSUED });
    expect(claim).toHaveBeenCalledTimes(2);
  });

  it("resolves refused on a 404 after exactly one claim and waits no further", async () => {
    // Asserts: outcome, claim count, sleep durations.
    const clock = fakeClock();
    const claim = scriptedClaim([new ApiError(404, "not_found"), APPROVED]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(result).toEqual({ outcome: "refused" });
    expect(claim).toHaveBeenCalledTimes(1);
    expect(clock.sleeps).toEqual([5 * SECOND]);
  });

  it.each([400, 401, 403])(
    "rejects with the very ApiError a %i claim answered and does not retry",
    async (status) => {
      // Asserts: rejection is the identical ApiError object, claim count.
      const clock = fakeClock();
      const refusal = new ApiError(status, "refused_here");
      const claim = scriptedClaim([refusal, APPROVED]);

      const error = await rejectionOf(
        pollForToken({
          claim,
          deviceCode: DEVICE_CODE,
          session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
          now: clock.now,
          sleep: clock.sleep,
        }),
      );

      expect(error).toBe(refusal);
      expect(claim).toHaveBeenCalledTimes(1);
    },
  );
});

describe("pollForToken expiry", () => {
  it("resolves expired without claiming when the attempt has already expired", async () => {
    // Asserts: outcome, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([APPROVED]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: secondsFromStart(-1), pollIntervalSeconds: 5 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(result).toEqual({ outcome: "expired" });
    expect(claim).not.toHaveBeenCalled();
  });

  it("sleeps only the two seconds left of a five-second interval, then resolves expired without claiming", async () => {
    // Asserts: sleep durations, outcome, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([APPROVED]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: secondsFromStart(2), pollIntervalSeconds: 5 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(clock.sleeps).toEqual([2 * SECOND]);
    expect(result).toEqual({ outcome: "expired" });
    expect(claim).not.toHaveBeenCalled();
  });

  it("stops claiming once the expiry is reached after a pending answer", async () => {
    // Asserts: sleep durations, outcome, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([pending(5), APPROVED]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: secondsFromStart(7), pollIntervalSeconds: 5 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(clock.sleeps).toEqual([5 * SECOND, 2 * SECOND]);
    expect(result).toEqual({ outcome: "expired" });
    expect(claim).toHaveBeenCalledTimes(1);
  });

  it("ends an hour of pending answers polled each second as expired within the claim ceiling", async () => {
    // Asserts: outcome, claim count is at most 3600 / 1 + 1.
    const clock = fakeClock();
    const claim = vi.fn<PollOptions["claim"]>(async () => pending(1));

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 1 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(result).toEqual({ outcome: "expired" });
    expect(claim.mock.calls.length).toBeGreaterThan(0);
    expect(claim.mock.calls.length).toBeLessThanOrEqual(3600 / 1 + 1);
  });

  it("resolves expired without sleeping or claiming when expiresAt is not a date", async () => {
    // Asserts: outcome, sleep durations, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([APPROVED]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: "not a date", pollIntervalSeconds: 5 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(result).toEqual({ outcome: "expired" });
    expect(clock.sleeps).toEqual([]);
    expect(claim).not.toHaveBeenCalled();
  });

  it("stops at ceil(life / 1 s) + 1 claims when the clock never advances", async () => {
    // Asserts: outcome, claim count is exactly ceil(9.5) + 1 = 11.
    const claim = vi.fn<PollOptions["claim"]>(async () => pending(1));

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: secondsFromStart(9.5), pollIntervalSeconds: 1 },
      // A stuck clock: time never passes, so only the claim ceiling can end the loop.
      now: () => START_MS,
      sleep: async () => undefined,
    });

    expect(result).toEqual({ outcome: "expired" });
    expect(claim).toHaveBeenCalledTimes(11);
  });
});

describe("pollForToken backoff", () => {
  it("doubles the wait after each consecutive 429 and returns to the interval after a 202", async () => {
    // Asserts: sleep durations, outcome, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([
      new ApiError(429, "rate_limited"),
      new ApiError(429, "rate_limited"),
      new ApiError(429, "rate_limited"),
      pending(2),
      APPROVED,
    ]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 2 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(clock.sleeps).toEqual([
      2 * SECOND,
      4 * SECOND,
      8 * SECOND,
      16 * SECOND,
      2 * SECOND,
    ]);
    expect(result).toEqual({ outcome: "approved", token: ISSUED });
    expect(claim).toHaveBeenCalledTimes(5);
  });

  it("caps the backoff wait at MAX_BACKOFF_SECONDS", async () => {
    // Asserts: sleep durations never exceed 60 000 ms, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([
      new ApiError(429, "rate_limited"),
      new ApiError(429, "rate_limited"),
      new ApiError(429, "rate_limited"),
      new ApiError(429, "rate_limited"),
      pending(20),
      APPROVED,
    ]);

    await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 20 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(clock.sleeps).toEqual([
      20 * SECOND,
      40 * SECOND,
      60 * SECOND,
      60 * SECOND,
      60 * SECOND,
      20 * SECOND,
    ]);
    expect(claim).toHaveBeenCalledTimes(6);
  });

  it("waits a Retry-After longer than the backoff, and the backoff when it is longer", async () => {
    // Asserts: sleep durations, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([
      new ApiError(429, "rate_limited", 30),
      new ApiError(429, "rate_limited", 1),
      pending(2),
      APPROVED,
    ]);

    await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 2 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(clock.sleeps).toEqual([
      2 * SECOND,
      30 * SECOND,
      8 * SECOND,
      2 * SECOND,
    ]);
    expect(claim).toHaveBeenCalledTimes(4);
  });

  it.each([
    {
      label: "network TypeErrors",
      make: () => new TypeError("Failed to fetch"),
    },
    { label: "500s", make: () => new ApiError(500, "internal") },
    { label: "503s", make: () => new ApiError(503, "unknown") },
  ])(
    "backs off through consecutive $label and gives up after MAX_CONSECUTIVE_FAILURES claims",
    async ({ make }) => {
      // Asserts: outcome, claim count is 5, sleep durations with no wait after the last failure.
      const clock = fakeClock();
      const claim = scriptedClaim([
        make(),
        make(),
        make(),
        make(),
        make(),
        APPROVED,
      ]);

      const result = await pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 2 },
        now: clock.now,
        sleep: clock.sleep,
      });

      expect(result).toEqual({ outcome: "gave-up" });
      expect(claim).toHaveBeenCalledTimes(5);
      expect(clock.sleeps).toEqual([
        2 * SECOND,
        4 * SECOND,
        8 * SECOND,
        16 * SECOND,
        32 * SECOND,
      ]);
    },
  );

  it("counts 429s with network and server failures toward the consecutive-failure cap", async () => {
    // Asserts: outcome, claim count.
    const clock = fakeClock();
    const claim = scriptedClaim([
      new TypeError("Failed to fetch"),
      new ApiError(503, "unknown"),
      new ApiError(429, "rate_limited"),
      new ApiError(500, "internal"),
      new ApiError(429, "rate_limited"),
      APPROVED,
    ]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 1 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(result).toEqual({ outcome: "gave-up" });
    expect(claim).toHaveBeenCalledTimes(5);
  });

  it("resets the failure count and the wait after a 202", async () => {
    // Asserts: outcome, claim count, sleep durations.
    const clock = fakeClock();
    const failure = () => new TypeError("Failed to fetch");
    const claim = scriptedClaim([
      failure(),
      failure(),
      failure(),
      failure(),
      pending(1),
      failure(),
      failure(),
      failure(),
      failure(),
      APPROVED,
    ]);

    const result = await pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 1 },
      now: clock.now,
      sleep: clock.sleep,
    });

    expect(result).toEqual({ outcome: "approved", token: ISSUED });
    expect(claim).toHaveBeenCalledTimes(10);
    expect(clock.sleeps).toEqual([
      1 * SECOND,
      2 * SECOND,
      4 * SECOND,
      8 * SECOND,
      16 * SECOND,
      1 * SECOND,
      2 * SECOND,
      4 * SECOND,
      8 * SECOND,
      16 * SECOND,
    ]);
  });

  it("exports a 60-second backoff cap and a five-failure limit", () => {
    // Asserts: MAX_BACKOFF_SECONDS and MAX_CONSECUTIVE_FAILURES values.
    expect(MAX_BACKOFF_SECONDS).toBe(60);
    expect(MAX_CONSECUTIVE_FAILURES).toBe(5);
  });
});

describe("pollForToken abort", () => {
  it("rejects with the signal's reason and claims nothing when aborted before it starts", async () => {
    // Asserts: rejection is the abort reason, claim count is zero.
    const clock = fakeClock();
    const claim = scriptedClaim([APPROVED]);
    const controller = new AbortController();
    const reason = new DOMException("pairing cancelled", "AbortError");
    controller.abort(reason);

    const error = await rejectionOf(
      pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
        signal: controller.signal,
        now: clock.now,
        sleep: clock.sleep,
      }),
    );

    expect(error).toBe(reason);
    expect(claim).not.toHaveBeenCalled();
  });

  it("rejects with the signal's reason and claims no more when aborted during a sleep", async () => {
    // Asserts: rejection is the abort reason, claim count stays at one.
    const controller = new AbortController();
    const reason = new DOMException("pairing cancelled", "AbortError");
    const clock = fakeClock((index) => {
      if (index === 2) {
        controller.abort(reason);
      }
    });
    const claim = scriptedClaim([pending(5), APPROVED]);

    const error = await rejectionOf(
      pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
        signal: controller.signal,
        now: clock.now,
        sleep: clock.sleep,
      }),
    );

    expect(error).toBe(reason);
    expect(claim).toHaveBeenCalledTimes(1);
  });

  it("rejects with the signal's reason and claims nothing when a sleep resolves after the signal aborted", async () => {
    // Asserts: rejection is the abort reason, claim count is zero.
    const controller = new AbortController();
    const reason = new DOMException("pairing cancelled", "AbortError");
    const claim = scriptedClaim([APPROVED]);

    const error = await rejectionOf(
      pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
        signal: controller.signal,
        now: () => START_MS,
        // A sleep that ignores the signal and resolves anyway.
        sleep: async () => {
          controller.abort(reason);
        },
      }),
    );

    expect(error).toBe(reason);
    expect(claim).not.toHaveBeenCalled();
  });

  it.each([
    {
      label: "the fetch's own abort error",
      make: () => new DOMException("The operation was aborted.", "AbortError"),
    },
    {
      label: "a network TypeError",
      make: () => new TypeError("Failed to fetch"),
    },
    { label: "a 404", make: () => new ApiError(404, "not_found") },
  ])(
    "rejects with the signal's reason, not refused or a retry, when a claim aborted mid-flight fails with $label",
    async ({ make }) => {
      // Asserts: rejection is the abort reason, claim count stays at one.
      const clock = fakeClock();
      const controller = new AbortController();
      const reason = new DOMException("pairing cancelled", "AbortError");
      const claim = vi.fn<PollOptions["claim"]>(async () => {
        controller.abort(reason);
        throw make();
      });

      const error = await rejectionOf(
        pollForToken({
          claim,
          deviceCode: DEVICE_CODE,
          session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
          signal: controller.signal,
          now: clock.now,
          sleep: clock.sleep,
        }),
      );

      expect(error).toBe(reason);
      expect(claim).toHaveBeenCalledTimes(1);
    },
  );
});

describe("pollForToken default clock", () => {
  it("waits on real timers and Date.now when no clock is injected", async () => {
    // Asserts: claim count before and after one second elapses, outcome.
    vi.useFakeTimers({ now: START_MS });
    const claim = scriptedClaim([APPROVED]);

    const polling = pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: secondsFromStart(60), pollIntervalSeconds: 1 },
    });
    await vi.advanceTimersByTimeAsync(SECOND - 1);
    expect(claim).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);

    expect(claim).toHaveBeenCalledTimes(1);
    await expect(polling).resolves.toEqual({
      outcome: "approved",
      token: ISSUED,
    });
  });

  it("removes its abort listener once a real-timer sleep ends normally", async () => {
    // Asserts: the listener removed is the one added, pending timer count, outcome.
    vi.useFakeTimers({ now: START_MS });
    const controller = new AbortController();
    const added = vi.spyOn(controller.signal, "addEventListener");
    const removed = vi.spyOn(controller.signal, "removeEventListener");
    const claim = scriptedClaim([APPROVED]);

    const polling = pollForToken({
      claim,
      deviceCode: DEVICE_CODE,
      session: { expiresAt: secondsFromStart(60), pollIntervalSeconds: 1 },
      signal: controller.signal,
    });
    await vi.advanceTimersByTimeAsync(SECOND);

    await expect(polling).resolves.toEqual({
      outcome: "approved",
      token: ISSUED,
    });
    expect(added).toHaveBeenCalledTimes(1);
    expect(added.mock.calls[0]?.[0]).toBe("abort");
    expect(removed).toHaveBeenCalledWith("abort", added.mock.calls[0]?.[1]);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("rejects with the signal's reason and clears its timer when aborted during a real-timer sleep", async () => {
    // Asserts: rejection is the abort reason, claim count is zero, pending timer count.
    vi.useFakeTimers({ now: START_MS });
    const controller = new AbortController();
    const reason = new DOMException("pairing cancelled", "AbortError");
    const claim = scriptedClaim([APPROVED]);

    const outcome = rejectionOf(
      pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: { expiresAt: secondsFromStart(60), pollIntervalSeconds: 5 },
        signal: controller.signal,
      }),
    );
    await vi.advanceTimersByTimeAsync(SECOND);
    expect(vi.getTimerCount()).toBe(1);
    controller.abort(reason);

    expect(await outcome).toBe(reason);
    expect(claim).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("rejects at once with the signal's reason when it aborts just before a real-timer sleep starts", async () => {
    // Asserts: rejection is the abort reason, claim count is zero.
    const controller = new AbortController();
    const reason = new DOMException("pairing cancelled", "AbortError");
    const claim = scriptedClaim([APPROVED]);
    let clockReads = 0;

    const error = await rejectionOf(
      pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: { expiresAt: FAR_EXPIRY, pollIntervalSeconds: 5 },
        signal: controller.signal,
        // The second read is the time-left check right before the sleep:
        // aborting there hands the default sleep an already-aborted signal.
        now: () => {
          clockReads += 1;
          if (clockReads === 2) {
            controller.abort(reason);
          }
          return START_MS;
        },
      }),
    );

    expect(error).toBe(reason);
    expect(claim).not.toHaveBeenCalled();
  });

  it.each([
    {
      label: "a session interval",
      pollIntervalSeconds: 3_000_000,
      steps: [APPROVED],
      claimsBefore: 0,
    },
    {
      label: "a Retry-After",
      pollIntervalSeconds: 1,
      steps: [new ApiError(429, "rate_limited", 3_000_000), APPROVED],
      claimsBefore: 1,
    },
  ])(
    "clamps a wait from $label longer than setTimeout allows to 2^31 - 1 ms instead of claiming at once",
    async ({ pollIntervalSeconds, steps, claimsBefore }) => {
      // Asserts: claim count one second in, just before and at 2^31 - 1 ms of the long wait; outcome.
      const maxTimerMs = 2 ** 31 - 1;
      vi.useFakeTimers({ now: START_MS });
      const claim = scriptedClaim(steps);

      const polling = pollForToken({
        claim,
        deviceCode: DEVICE_CODE,
        session: {
          expiresAt: secondsFromStart(10_000_000),
          pollIntervalSeconds,
        },
      });
      // Reach the long wait: the Retry-After case spends its first second on the 429.
      await vi.advanceTimersByTimeAsync(claimsBefore * SECOND);
      expect(claim).toHaveBeenCalledTimes(claimsBefore);

      await vi.advanceTimersByTimeAsync(SECOND);
      expect(claim).toHaveBeenCalledTimes(claimsBefore);
      await vi.advanceTimersByTimeAsync(maxTimerMs - SECOND - 1);
      expect(claim).toHaveBeenCalledTimes(claimsBefore);
      await vi.advanceTimersByTimeAsync(1);

      expect(claim).toHaveBeenCalledTimes(claimsBefore + 1);
      await expect(polling).resolves.toEqual({
        outcome: "approved",
        token: ISSUED,
      });
    },
  );
});
