import { type ReactElement, useEffect, useRef, useState } from "react";

import { ApiError, type ApiClient } from "../api/client";
import {
  type ApproveError,
  ApproveView,
  type ApproveViewState,
} from "./ApproveView";

/** What {@link ApprovePage} needs. */
export interface ApprovePageProps {
  /** The operations that look a code up and approve it; in the app, the shared client. */
  client: Pick<ApiClient, "previewPairing" | "approvePairing">;
}

/** The page before anything is typed. */
const EMPTY: ApproveViewState = { status: "entry", userCode: "", busy: false };

/**
 * The approval failures that leave the confirmation in place (#26): a network
 * error or server failure, a rate limit and a misdirected request say nothing
 * about the code, so the same code may still be approved. Every other failure
 * is about the code itself and returns to the code field.
 */
const KEEPS_CONFIRMATION: ReadonlySet<ApproveError> = new Set<ApproveError>([
  "failed",
  "rateLimited",
  "misdirected",
]);

/**
 * The view error a failed lookup or approval leads to, with the server's wait
 * for a rate limit. Only the status is read: an error's message is never shown.
 *
 * @param error - What `previewPairing` or `approvePairing` rejected with.
 * @returns The error, and `retryAfterSeconds` when the server named a wait.
 */
function toViewError(error: unknown): {
  error: ApproveError;
  retryAfterSeconds?: number;
} {
  if (!(error instanceof ApiError)) {
    return { error: "failed" };
  }
  switch (error.status) {
    case 400:
      return { error: "invalid" };
    case 404:
      return { error: "unknown" };
    case 409:
      return { error: "already" };
    case 429:
      return {
        error: "rateLimited",
        retryAfterSeconds: error.retryAfterSeconds,
      };
    case 401:
    case 403:
      return { error: "notAllowed" };
    case 421:
      return { error: "misdirected" };
    default:
      return { error: "failed" };
  }
}

/**
 * The page where a Home Assistant user approves a waiting device (#5, ADR
 * 0038), at `#/approve`, outside the device-token gate. The user types the
 * code the waiting device shows; Continue asks `previewPairing` which device
 * it names, and Approve, after the user has checked the name, approves that
 * same code with `approvePairing`. Both are authorised by the Home Assistant
 * identity Ingress adds, so the page sends no token of its own.
 *
 * One request at a time: a second press while one is in flight does nothing.
 * The request in flight is aborted on unmount and its late answer ignored.
 * Nothing is stored and nothing goes in the URL.
 *
 * @example
 * ```tsx
 * <ApprovePage client={client} />
 * ```
 */
export function ApprovePage({ client }: ApprovePageProps): ReactElement {
  const [state, setState] = useState<ApproveViewState>(EMPTY);
  /** The request in flight, aborted on unmount; null when idle. */
  const request = useRef<AbortController | null>(null);

  // Aborts the request on unmount. Nothing starts here, so StrictMode's
  // simulated remount has nothing to cut short.
  useEffect(() => () => request.current?.abort(), []);

  /**
   * Runs one request unless another is in flight, handing its answer or its
   * failure on only while the page still wants it.
   *
   * @param send - Sends the request with the given signal.
   * @param onAnswer - Acts on the answer.
   * @param onFailure - Acts on the failure.
   */
  // The comma after T keeps TSX from parsing `<T>` as the start of an element.
  const run = async <T,>(
    send: (signal: AbortSignal) => Promise<T>,
    onAnswer: (answer: T) => void,
    onFailure: (error: unknown) => void,
  ): Promise<void> => {
    if (request.current !== null) {
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    const { signal } = controller;
    try {
      const answer = await send(signal);
      if (!signal.aborted) {
        onAnswer(answer);
      }
    } catch (error) {
      if (!signal.aborted) {
        onFailure(error);
      }
    } finally {
      if (request.current === controller) {
        request.current = null;
      }
    }
  };

  /** Looks the typed code up and asks to confirm the device it names. */
  const lookUp = (): void => {
    if (state.status !== "entry") {
      return;
    }
    const userCode = state.userCode.trim();
    setState({ status: "entry", userCode: state.userCode, busy: true });
    void run(
      (signal) => client.previewPairing(userCode, signal),
      (preview) =>
        setState({
          status: "confirm",
          userCode,
          deviceName: preview.deviceName,
          expiresAt: preview.expiresAt,
          busy: false,
        }),
      (error) =>
        setState({
          status: "entry",
          userCode: state.userCode,
          busy: false,
          ...toViewError(error),
        }),
    );
  };

  /** Approves the code the confirmation was shown for. */
  const approve = (): void => {
    if (state.status !== "confirm" || state.busy) {
      return;
    }
    const { userCode, deviceName, expiresAt } = state;
    setState({
      status: "confirm",
      userCode,
      deviceName,
      expiresAt,
      busy: true,
    });
    void run(
      (signal) => client.approvePairing(userCode, signal),
      (device) => setState({ status: "approved", deviceName: device.name }),
      (error) => {
        const failure = toViewError(error);
        // A failure that says nothing about the code keeps the confirmation,
        // so Approve can be pressed again without retyping and rechecking it.
        setState(
          KEEPS_CONFIRMATION.has(failure.error)
            ? {
                status: "confirm",
                userCode,
                deviceName,
                expiresAt,
                busy: false,
                ...failure,
              }
            : { status: "entry", userCode, busy: false, ...failure },
        );
      },
    );
  };

  return (
    <ApproveView
      state={state}
      onUserCodeChange={(userCode) =>
        // An edit drops the last error: it was about another code.
        setState((current) =>
          current.status === "entry"
            ? { status: "entry", userCode, busy: current.busy }
            : current,
        )
      }
      onContinue={lookUp}
      onApprove={approve}
      onCancel={() =>
        // Not while an approval is in flight: it may already have reached the
        // server, and going back to the code field would hide that it landed.
        setState((current) =>
          current.status === "confirm" && !current.busy
            ? { status: "entry", userCode: current.userCode, busy: false }
            : current,
        )
      }
      onDone={() => setState(EMPTY)}
    />
  );
}
