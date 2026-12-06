import { type ReactElement, useEffect, useRef, useState } from "react";

import { ApiError, type ApiClient, type ClaimResult } from "../api/client";
import { writeDeviceToken } from "../api/deviceToken";
import {
  type PollOptions,
  type PollOutcome,
  pollForToken,
} from "../api/pairing";
import { guessDeviceName } from "./deviceName";
import { PairingView, type PairingViewState } from "./PairingView";
import { readBrowserEnvironment, shouldSuggestHomeScreen } from "./standalone";

/**
 * The controller of this tab's running pairing attempt, or null: set when one
 * starts, cleared when it ends however it ends. An abort clears it at once,
 * without waiting for the request it cancels to settle, so a page that
 * unmounts mid-request frees the tab even if that request never answers.
 *
 * INVARIANT: at most one attempt per tab, whether it pairs by name or with an
 * issued code. Every pairing operation draws on one per-address budget on the
 * server (#361), so two pages pairing at once in the same tab would only spend
 * it twice. Module state, because two mounted pages share nothing else; no
 * cross-tab lock, which the issue does not ask for.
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
  /** Called once, after the device token is stored; never when it could not be. */
  onPaired: () => void;
  /** The name to prefill; a guess from the user agent when omitted. */
  defaultDeviceName?: string;
  /** The poll to run; {@link pollForToken} unless a test injects another. */
  poll?: (options: PollOptions) => Promise<PollOutcome>;
  /**
   * Whether to suggest adding Media Player to the Home Screen (#1298); when
   * omitted, {@link shouldSuggestHomeScreen} of the running browser, read once
   * on mount.
   */
  suggestHomeScreen?: boolean;
}

/** The naming state's own fields, without the two fields the page keeps apart. */
type NamingPhase = Omit<
  Extract<PairingViewState, { status: "naming" }>,
  "deviceName" | "issuedCode"
>;

/**
 * Where the page is. The name and the issued code live in their own state, so
 * they survive every phase and Start over finds them as the user left them.
 */
type Phase = NamingPhase | Exclude<PairingViewState, { status: "naming" }>;

/** The form, idle, with no error. */
const IDLE: NamingPhase = {
  status: "naming",
  starting: false,
  claiming: false,
};

/**
 * The end state a poll that ended without a token leads to. An approval is
 * not one of them: it must go through storing the token, which can still end
 * in `unsaved` (#1288).
 *
 * @param outcome - How the poll ended, other than approved.
 * @returns The phase to show.
 */
function endPhase(outcome: Exclude<PollOutcome["outcome"], "approved">): Phase {
  switch (outcome) {
    case "refused":
      return { status: "refused" };
    case "expired":
      return { status: "expired" };
    case "gave-up":
      return { status: "gave-up" };
  }
}

/**
 * Whether a failed claim of an issued code means the server will never accept
 * it: a 4xx other than the rate limit (unknown, expired, already claimed, or
 * malformed). A 429, a 5xx or a network failure says nothing about the code,
 * so the same code may work later; a 429 keeps the server's `Retry-After`, as
 * a rate-limited `startPairing` does, so the error can say how long (#1289).
 *
 * @param error - What `claimPairing` rejected with.
 * @returns The `codeError` to show, with `codeRetryAfterSeconds` when the
 *   server named a wait.
 */
function claimError(
  error: unknown,
): Pick<NamingPhase, "codeError" | "codeRetryAfterSeconds"> {
  if (!(error instanceof ApiError)) {
    return { codeError: "failed" };
  }
  if (error.status >= 400 && error.status < 500 && error.status !== 429) {
    return { codeError: "rejected" };
  }
  return error.retryAfterSeconds === undefined
    ? { codeError: "failed" }
    : { codeError: "failed", codeRetryAfterSeconds: error.retryAfterSeconds };
}

/**
 * Runs one device pairing for a browser that holds no token, by either of two
 * routes. By name (#1005): `startPairing`, the user code shown while
 * `pollForToken` waits for approval. With an issued code (#1008): the code an
 * administrator got from `issuePairing`, claimed once with `claimPairing`.
 * Both end by storing the token and only then calling `onPaired`; a browser
 * that refuses to store it ends in `unsaved` instead. Everything
 * it shows is drawn by {@link PairingView}.
 *
 * An attempt starts only when the user presses a button, never on mount, and
 * a second attempt in the same tab cannot start while one runs: its press
 * shows that pairing is already running in another view (#1287). The attempt's
 * `AbortController` is aborted when the page unmounts, which ends the request
 * or poll in flight and releases the tab's lock; a late answer is then
 * ignored, so nothing is stored after the page is gone.
 *
 * The issued code is a credential until it is claimed, so it is held in this
 * component's state only: never in the URL, storage or a log.
 *
 * In Safari outside a Home Screen web app every state, paired included,
 * suggests adding Media Player to the Home Screen (#1298), since Safari
 * clears a tab's stored token after a week without a visit (ADR 0026).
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
  suggestHomeScreen,
}: PairingPageProps): ReactElement {
  const [deviceName, setDeviceName] = useState(
    () => defaultDeviceName ?? guessDeviceName(navigator.userAgent),
  );
  // Read once: neither the browser nor its display mode changes under a page.
  const [homeScreenHint] = useState(
    () =>
      suggestHomeScreen ?? shouldSuggestHomeScreen(readBrowserEnvironment()),
  );
  const [issuedCode, setIssuedCode] = useState("");
  const [phase, setPhase] = useState<Phase>(IDLE);
  /** The running attempt's controller, aborted on unmount; null when idle. */
  const attempt = useRef<AbortController | null>(null);

  // Aborts the attempt on unmount. Nothing starts here, so StrictMode's
  // simulated unmount and remount finds no attempt to cut short.
  useEffect(() => () => attempt.current?.abort(), []);

  /**
   * Takes the tab's lock for a new attempt. When another attempt holds it, the
   * press starts nothing and the form says why (#1287), keeping whatever else
   * it showed; the next press, once that attempt has ended, clears the notice.
   *
   * @returns The attempt's controller, or null when another attempt holds the
   *   lock.
   */
  const begin = (): AbortController | null => {
    if (runningAttempt !== null) {
      // Both buttons live only in the naming form, so the phase is naming.
      setPhase((previous) =>
        previous.status === "naming"
          ? { ...previous, alreadyRunning: true }
          : previous,
      );
      return null;
    }
    const controller = new AbortController();
    runningAttempt = controller;
    attempt.current = controller;
    controller.signal.addEventListener("abort", () => release(controller), {
      once: true,
    });
    return controller;
  };

  /**
   * Ends an attempt: frees the tab's lock and forgets the controller, each
   * only if this attempt still holds it.
   *
   * @param controller - The attempt that ended.
   */
  const end = (controller: AbortController): void => {
    release(controller);
    if (attempt.current === controller) {
      attempt.current = null;
    }
  };

  /**
   * Shows `next` unless the attempt behind it was aborted, so a late answer
   * after unmount changes nothing.
   *
   * @param signal - The attempt's signal.
   * @param next - The phase to show.
   */
  const show = (signal: AbortSignal, next: Phase): void => {
    if (!signal.aborted) {
      setPhase(next);
    }
  };

  /**
   * Stores the issued token, then tells the app. In that order: App reads the
   * token back as soon as `onPaired` runs. Named for what it does rather than
   * the outcome, because the outcome is not always `paired` (#1315): a browser
   * that refuses to store the token shows `unsaved` and the app is never told
   * (#1288), since its every request would go out without a token.
   *
   * @param token - The device token the server issued.
   */
  const storeToken = (token: string): void => {
    if (!writeDeviceToken(token)) {
      setPhase({ status: "unsaved" });
      return;
    }
    setPhase({ status: "paired" });
    onPaired();
  };

  /** Runs one attempt by name, from `startPairing` to its end. */
  const pair = async (): Promise<void> => {
    const controller = begin();
    if (controller === null) {
      return;
    }
    const { signal } = controller;
    const name = deviceName.trim();
    try {
      setPhase({ ...IDLE, starting: true });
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
        storeToken(result.token.token);
        return;
      }
      setPhase(endPhase(result.outcome));
    } finally {
      end(controller);
    }
  };

  /** Claims the issued code once; an error keeps the code in the field. */
  const claim = async (): Promise<void> => {
    const controller = begin();
    if (controller === null) {
      return;
    }
    const { signal } = controller;
    try {
      setPhase({ ...IDLE, claiming: true });
      let result: ClaimResult;
      try {
        // No whitespace can be part of a code (the contract's alphabet is
        // A-Z, a-z, 0-9, _ and -), and the admin screen shows it in groups.
        result = await client.claimPairing(
          issuedCode.replace(/\s+/g, ""),
          signal,
        );
      } catch (error) {
        show(signal, { ...IDLE, ...claimError(error) });
        return;
      }
      if (signal.aborted) {
        return;
      }
      if (result.status === "approved") {
        storeToken(result.token.token);
        return;
      }
      // An issued code is approved when it is issued; one that is still
      // pending came from a device's own attempt, not from an administrator.
      setPhase({ ...IDLE, codeError: "rejected" });
    } finally {
      end(controller);
    }
  };

  const viewState: PairingViewState =
    phase.status === "naming" ? { ...phase, deviceName, issuedCode } : phase;

  // The edit and Start over handlers abort any attempt still running before
  // going back to the form. The view offers none of them while one runs (the
  // fields are read-only while a request is in flight, and Start over appears
  // only at an end), so this is a guard: an attempt the user has left must not
  // pair the device behind the form, or hold the tab's lock against the next.
  return (
    <PairingView
      state={viewState}
      homeScreenHint={homeScreenHint}
      onDeviceNameChange={(name) => {
        attempt.current?.abort();
        setDeviceName(name);
        // The name has nothing to do with the code, so the code's error, and
        // the wait it names, stay.
        setPhase((previous) =>
          previous.status === "naming"
            ? {
                ...IDLE,
                codeError: previous.codeError,
                codeRetryAfterSeconds: previous.codeRetryAfterSeconds,
              }
            : IDLE,
        );
      }}
      onIssuedCodeChange={(code) => {
        attempt.current?.abort();
        setIssuedCode(code);
        setPhase(IDLE);
      }}
      onPair={() => void pair()}
      onClaimCode={() => void claim()}
      onStartOver={() => {
        attempt.current?.abort();
        setPhase(IDLE);
      }}
    />
  );
}
