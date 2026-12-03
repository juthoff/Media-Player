import { type ReactElement, useEffect, useRef, useState } from "react";

import { ApiError, type ApiClient } from "../api/client";
import { writeDeviceToken } from "../api/deviceToken";
import {
  type PollOptions,
  type PollOutcome,
  pollForToken,
} from "../api/pairing";
import { guessDeviceName } from "./deviceName";
import { PairingView, type PairingViewState } from "./PairingView";

/**
 * The controller of this tab's running pairing attempt, or null: set when one
 * starts, cleared when it ends however it ends. An abort clears it at once,
 * without waiting for the request it cancels to settle, so a page that
 * unmounts mid-request frees the tab even if that request never answers.
 *
 * INVARIANT: at most one attempt per tab. Every pairing operation draws on
 * one per-address budget on the server (#361), so two pages pairing at once
 * in the same tab would only spend it twice. Module state, because two
 * mounted pages share nothing else; no cross-tab lock, which the issue does
 * not ask for.
 */
let runningAttempt: AbortController | null = null;

/**
 * Releases the tab's lock if `controller` holds it; a no-op otherwise, so an
 * attempt that ends after another took over never frees the other's lock.
 *
 * @param controller - The attempt that ended.
 */
function release(controller: AbortController): void {
  if (runningAttempt === controller) {
    runningAttempt = null;
  }
}

/** What {@link PairingPage} needs. */
export interface PairingPageProps {
  /** The two pairing operations; in the app, the shared client. */
  client: Pick<ApiClient, "startPairing" | "claimPairing">;
  /** Called once, after the device token is stored. */
  onPaired: () => void;
  /** The name to prefill; a guess from the user agent when omitted. */
  defaultDeviceName?: string;
  /** The poll to run; {@link pollForToken} unless a test injects another. */
  poll?: (options: PollOptions) => Promise<PollOutcome>;
}

/**
 * The end state a finished poll leads to, or `paired` for an approval.
 *
 * @param outcome - How the poll ended.
 * @returns The state to show.
 */
function endState(outcome: PollOutcome["outcome"]): PairingViewState {
  switch (outcome) {
    case "approved":
      return { status: "paired" };
    case "refused":
      return { status: "refused" };
    case "expired":
      return { status: "expired" };
    case "gave-up":
      return { status: "gave-up" };
  }
}

/**
 * Runs one device pairing for a browser that holds no token (#1005): it
 * names the device, calls `startPairing`, shows the user code while
 * `pollForToken` waits for approval, stores the token, then calls `onPaired`.
 * Everything it shows is drawn by {@link PairingView}.
 *
 * An attempt starts only when the user presses Pair, never on mount, and a
 * second page in the same tab cannot start one while another runs. The
 * attempt's `AbortController` is aborted when the page unmounts, which ends
 * the request or poll in flight and releases the tab's lock; a late answer is
 * then ignored, so nothing is stored after the page is gone.
 *
 * @example
 * ```tsx
 * <PairingPage client={client} onPaired={() => setPaired(true)} />
 * ```
 */
export function PairingPage({
  client,
  onPaired,
  defaultDeviceName,
  poll = pollForToken,
}: PairingPageProps): ReactElement {
  const [deviceName, setDeviceName] = useState(
    () => defaultDeviceName ?? guessDeviceName(navigator.userAgent),
  );
  const [state, setState] = useState<PairingViewState>({
    status: "naming",
    deviceName,
    starting: false,
  });
  /** The running attempt's controller, aborted on unmount; null when idle. */
  const attempt = useRef<AbortController | null>(null);

  // Aborts the attempt on unmount. Nothing starts here, so StrictMode's
  // simulated unmount and remount finds no attempt to cut short.
  useEffect(() => () => attempt.current?.abort(), []);

  /**
   * Shows `next` unless the attempt behind it was aborted, so a late answer
   * after unmount changes nothing.
   *
   * @param signal - The attempt's signal.
   * @param next - The state to show.
   */
  const show = (signal: AbortSignal, next: PairingViewState): void => {
    if (!signal.aborted) {
      setState(next);
    }
  };

  /** Runs one attempt from `startPairing` to its end, holding the tab's lock throughout. */
  const pair = async (): Promise<void> => {
    if (runningAttempt !== null) {
      return;
    }
    const controller = new AbortController();
    runningAttempt = controller;
    attempt.current = controller;
    const { signal } = controller;
    signal.addEventListener("abort", () => release(controller), {
      once: true,
    });
    const name = deviceName.trim();
    try {
      setState({ status: "naming", deviceName, starting: true });
      let session;
      try {
        session = await client.startPairing(name, signal);
      } catch (error) {
        show(signal, {
          status: "failed",
          retryAfterSeconds:
            error instanceof ApiError ? error.retryAfterSeconds : undefined,
        });
        return;
      }
      show(signal, {
        status: "waiting",
        deviceName: name,
        userCode: session.userCode,
      });
      if (signal.aborted) {
        return;
      }
      let result: PollOutcome;
      try {
        result = await poll({
          claim: (code, claimSignal) => client.claimPairing(code, claimSignal),
          deviceCode: session.deviceCode,
          session,
          signal,
        });
      } catch {
        // An abort lands here too, and `show` then changes nothing.
        show(signal, { status: "gave-up" });
        return;
      }
      if (signal.aborted) {
        return;
      }
      if (result.outcome === "approved") {
        // Stored first: App reads it back as soon as onPaired runs.
        writeDeviceToken(result.token.token);
        setState(endState(result.outcome));
        onPaired();
        return;
      }
      setState(endState(result.outcome));
    } finally {
      release(controller);
      if (attempt.current === controller) {
        attempt.current = null;
      }
    }
  };

  // Both handlers abort any attempt still running before going back to the
  // form. The view offers neither while one runs (the field is read-only while
  // starting, and Start over appears only at an end), so this is a guard: an
  // attempt the user has left must not pair the device behind the form, or
  // hold the tab's lock against the next Pair.
  return (
    <PairingView
      state={state}
      onDeviceNameChange={(name) => {
        attempt.current?.abort();
        setDeviceName(name);
        setState({ status: "naming", deviceName: name, starting: false });
      }}
      onPair={() => void pair()}
      onStartOver={() => {
        attempt.current?.abort();
        setState({ status: "naming", deviceName, starting: false });
      }}
    />
  );
}
