import type { components } from "@media-player/api-client";

import { ApiError, type ClaimResult } from "./client";

/** The longest a backed-off poll waits, unless the server's `Retry-After` asks for longer. */
export const MAX_BACKOFF_SECONDS = 60;

/**
 * How many retryable failures in a row (`429`, `5xx`, network errors) end the
 * poll. Any `202` in between starts the count again.
 */
export const MAX_CONSECUTIVE_FAILURES = 5;

/** Milliseconds in a second; the contract speaks seconds, timers speak milliseconds. */
const SECOND_MS = 1000;

/** The shortest wait between polls, whatever interval the server names. */
const MIN_INTERVAL_MS = SECOND_MS;

/** {@link MAX_BACKOFF_SECONDS} in milliseconds. */
const MAX_BACKOFF_MS = MAX_BACKOFF_SECONDS * SECOND_MS;

/** What {@link pollForToken} needs. */
export interface PollOptions {
  /** One `claimPairing` call; in the app, `client.claimPairing`. */
  claim: (deviceCode: string, signal?: AbortSignal) => Promise<ClaimResult>;
  /** The `deviceCode` from `startPairing` or `issuePairing`. Never logged. */
  deviceCode: string;
  /** When the attempt expires and how often to poll, from `startPairing`'s `PairingSession`. */
  session: { expiresAt: string; pollIntervalSeconds: number };
  /** Stops the poll; it then rejects with the signal's reason. */
  signal?: AbortSignal;
  /** The clock, in epoch milliseconds; injected for tests. Defaults to `Date.now`. */
  now?: () => number;
  /** Waits, rejecting with the signal's reason on abort; injected for tests. */
  sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
}

/**
 * How a poll ended. `refused` is a `404`: the code is unknown, expired, already
 * claimed or was claimed from another address, and the device must start a new
 * pairing. `expired` is the attempt running out unapproved. `gave-up` is
 * {@link MAX_CONSECUTIVE_FAILURES} retryable failures in a row.
 */
export type PollOutcome =
  | { outcome: "approved"; token: components["schemas"]["DeviceToken"] }
  | { outcome: "refused" }
  | { outcome: "expired" }
  | { outcome: "gave-up" };

/**
 * The longest delay `setTimeout` honours, in milliseconds (about 24.8 days);
 * a longer one overflows and fires at once, which would turn a huge
 * server-named wait into an immediate claim, or a far-off expiry into an
 * instant one. Every timer set for a time the server names is capped at it:
 * the poll's waits here and the admin screen's expiry timer.
 *
 * @example
 * ```ts
 * setTimeout(expire, Math.min(remaining, MAX_TIMER_MS));
 * ```
 */
export const MAX_TIMER_MS = 2 ** 31 - 1;

/**
 * Turns the server's poll interval into a wait, never shorter than a second.
 * A value that is not a number (a body missing the field, say) counts as a
 * second too, rather than as a `NaN` wait that `setTimeout` runs at once.
 *
 * @param seconds - `pollIntervalSeconds` as the server sent it.
 * @returns The wait in milliseconds.
 */
function intervalMs(seconds: number): number {
  const ms = seconds * SECOND_MS;
  return Number.isNaN(ms) ? MIN_INTERVAL_MS : Math.max(ms, MIN_INTERVAL_MS);
}

/**
 * Whether a failed claim may be retried: rate limiting, a server fault, or a
 * network failure (anything that is not an {@link ApiError}).
 *
 * @param error - What `claim` rejected with.
 * @returns True for a `429`, a `5xx` or a non-`ApiError`.
 */
function isRetryable(error: unknown): boolean {
  if (!(error instanceof ApiError)) {
    return true;
  }
  return error.status === 429 || error.status >= 500;
}

/**
 * The error an aborted wait rejects with: the signal's own reason, the same
 * object, so a caller can tell its abort apart by identity. `abort()` with no
 * argument makes that an `AbortError` `DOMException`. A reason that is neither
 * an `Error` nor a `DOMException` (`abort("stop")`) is wrapped in one, since
 * such a rejection carries no stack and slips past `instanceof` checks.
 *
 * @param signal - An aborted signal.
 * @returns The reason, or an `AbortError` naming it.
 */
function abortReason(signal: AbortSignal): Error {
  const reason: unknown = signal.reason;
  // DOMException is checked on its own: in some runtimes (jsdom among them)
  // it does not inherit from Error, though the DOM types say it does.
  return reason instanceof Error || reason instanceof DOMException
    ? reason
    : new DOMException(String(reason), "AbortError");
}

/**
 * Waits on a real timer, rejecting with the signal's reason if it aborts first.
 *
 * @param ms - How long to wait.
 * @param signal - Cancels the wait.
 * @returns A promise that resolves after `ms`.
 */
function timerSleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted === true) {
      reject(abortReason(signal));
      return;
    }
    /** Cancels the timer and rejects with the abort reason. */
    const onAbort = (): void => {
      clearTimeout(timer);
      // Only ever called by the signal's own abort event, so it is defined.
      if (signal !== undefined) {
        reject(abortReason(signal));
      }
    };
    const timer = setTimeout(
      () => {
        signal?.removeEventListener("abort", onAbort);
        resolve();
      },
      Math.min(ms, MAX_TIMER_MS),
    );
    signal?.addEventListener("abort", onAbort, { once: true });
  });
}

/**
 * Polls `claimPairing` until the device token arrives or the attempt ends,
 * spending as little of the server's pairing rate limit as it can (#361).
 *
 * It waits `pollIntervalSeconds` before each claim, taking the interval afresh
 * from every `202`. A `404` ends the poll at once as `refused`: the contract
 * makes it final, so retrying it would only burn the per-address budget all
 * three pairing operations share. A `429`, a `5xx` or a network failure is
 * retried after an exponential backoff (interval × 2ⁿ, at most
 * {@link MAX_BACKOFF_SECONDS}, or the server's `Retry-After` when longer), and
 * {@link MAX_CONSECUTIVE_FAILURES} of them in a row end the poll as `gave-up`.
 * Nothing waits past `expiresAt`, and the number of claims is capped at one per
 * second of the attempt's life, so no answer can make this loop unbounded. It
 * never starts a new pairing by itself. Any other refusal is rethrown.
 *
 * @param options - The claim call, the session, and the optional signal and clock.
 * @returns How the poll ended.
 * @throws The signal's reason on abort, or the {@link ApiError} of a non-retryable refusal.
 *
 * @example
 * ```ts
 * const session = await startPairing(name);
 * const result = await pollForToken({
 *   claim: (code, signal) => client.claimPairing(code, signal),
 *   deviceCode: session.deviceCode,
 *   session,
 *   signal: controller.signal,
 * });
 * if (result.outcome === "approved" && writeDeviceToken(result.token.token)) {
 *   onPaired(); // only once the token is stored (#1288)
 * }
 * ```
 */
export async function pollForToken(options: PollOptions): Promise<PollOutcome> {
  const { claim, deviceCode, signal } = options;
  const now = options.now ?? Date.now;
  const sleep = options.sleep ?? timerSleep;
  const expiresAtMs = Date.parse(options.session.expiresAt);
  // One claim per second of the attempt's life at most: the backstop that
  // holds even if the clock never advances. The `+ 1` is the fencepost: a poll
  // every second over an N-second life can land on both its first and last second.
  const maxClaims =
    Math.max(0, Math.ceil((expiresAtMs - now()) / MIN_INTERVAL_MS)) + 1;

  let interval = intervalMs(options.session.pollIntervalSeconds);
  let wait = interval;
  let failures = 0;
  let claims = 0;

  for (;;) {
    signal?.throwIfAborted();
    const remaining = expiresAtMs - now();
    // A NaN expiry (an unparsable date) counts as expired rather than as forever.
    if (!(remaining > 0)) {
      return { outcome: "expired" };
    }
    await sleep(Math.min(wait, remaining), signal);
    signal?.throwIfAborted();
    // The sleep is clipped to `remaining`, so it can end on the expiry: claiming then
    // would spend budget on a code the server already refuses and report `refused`.
    if (now() >= expiresAtMs || claims >= maxClaims) {
      return { outcome: "expired" };
    }

    claims += 1;
    let result: ClaimResult;
    try {
      result = await claim(deviceCode, signal);
    } catch (error) {
      // An aborted fetch rejects with a non-ApiError, which the checks below
      // would count as a retryable network failure.
      signal?.throwIfAborted();
      if (error instanceof ApiError && error.status === 404) {
        return { outcome: "refused" };
      }
      if (!isRetryable(error)) {
        throw error;
      }
      failures += 1;
      if (failures >= MAX_CONSECUTIVE_FAILURES) {
        return { outcome: "gave-up" };
      }
      wait = Math.min(interval * 2 ** failures, MAX_BACKOFF_MS);
      if (error instanceof ApiError && error.retryAfterSeconds !== undefined) {
        wait = Math.max(wait, error.retryAfterSeconds * SECOND_MS);
      }
      continue;
    }

    if (result.status === "approved") {
      return { outcome: "approved", token: result.token };
    }
    interval = intervalMs(result.pending.pollIntervalSeconds);
    wait = interval;
    failures = 0;
  }
}
