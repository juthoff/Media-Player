import "../ui/buttons.css";
import "../ui/authScreen.css";

import {
  type ReactElement,
  type RefObject,
  type SubmitEvent,
  useEffect,
  useRef,
} from "react";

import { retryHint } from "../pairing/PairingView";
import { IsolatedText } from "../ui/IsolatedText";

/**
 * Why the last lookup or approval did not go through: `invalid` (400, not a
 * well-formed user code), `unknown` (404, the code is unknown or has
 * expired), `already` (409, already approved or claimed, or matching more
 * than one waiting device), `rateLimited` (429), `notAllowed` (401 or 403:
 * the page was not opened through Home Assistant), `misdirected` (421, the
 * request reached the server under an address it does not answer for) or
 * `failed` (anything else).
 */
export type ApproveError =
  | "invalid"
  | "unknown"
  | "already"
  | "rateLimited"
  | "notAllowed"
  | "misdirected"
  | "failed";

/**
 * What the approval page shows (#5). `entry` takes the user code the waiting
 * device shows; `busy` while `previewPairing` is in flight. `confirm` names
 * the device that code would approve, with its expiry; `busy` while
 * `approvePairing` is in flight. `approved` says the device will connect.
 * `retryAfterSeconds` is the server's `Retry-After` for a `rateLimited`
 * error, when it named one.
 */
export type ApproveViewState =
  | {
      status: "entry";
      userCode: string;
      busy: boolean;
      error?: ApproveError;
      retryAfterSeconds?: number;
    }
  | {
      status: "confirm";
      userCode: string;
      deviceName: string;
      expiresAt: string;
      busy: boolean;
      error?: ApproveError;
      retryAfterSeconds?: number;
    }
  | { status: "approved"; deviceName: string };

/** What {@link ApproveView} renders and whom it tells about the user's actions. */
export interface ApproveViewProps {
  /** The state to show. */
  state: ApproveViewState;
  /** Called with the field's new value on every edit of the user code. */
  onUserCodeChange: (code: string) => void;
  /** Called once when the user asks to look the code up. */
  onContinue: () => void;
  /** Called once when the user approves the named device. */
  onApprove: () => void;
  /** Called when the user backs out of the confirmation. */
  onCancel: () => void;
  /** Called when the user is finished with an approval. */
  onDone: () => void;
}

/**
 * What each error says. Fixed words only: an error's own message is never
 * shown, since nothing the server or a proxy wrote belongs on this page.
 */
const ERRORS: Record<ApproveError, string> = {
  invalid: "That is not a valid code. Check it and try again.",
  unknown: "The code is unknown or has expired.",
  already:
    "That code was already used, or matches more than one waiting device. Ask the device for a new code.",
  rateLimited: "Too many attempts.",
  notAllowed: "Not allowed. Open Media Player from the Home Assistant sidebar.",
  misdirected:
    "The server does not answer under this address. Open Media Player from its usual address.",
  failed: "Could not reach the server. Try again.",
};

/**
 * Words an error, adding the wait to a rate limit when the server named one.
 *
 * @param error - Why the last request did not go through.
 * @param retryAfterSeconds - The server's `Retry-After`, when it named one.
 * @returns The sentence to show.
 */
function errorMessage(
  error: ApproveError,
  retryAfterSeconds: number | undefined,
): string {
  const hint =
    error === "rateLimited" ? retryHint(retryAfterSeconds) : undefined;
  return hint === undefined ? ERRORS[error] : `${ERRORS[error]} ${hint}`;
}

/**
 * The page where a Home Assistant user approves a waiting device (#5, ADR
 * 0038), drawn entirely from its props: it holds no state and calls no API.
 * `ApprovePage` owns the requests. Drawn as the themed card of
 * `ui/authScreen.css`, like the pairing screens.
 *
 * The device's name is text whoever started the pairing typed, so it is
 * shown through {@link IsolatedText}, and the user is asked to approve only a
 * device they are holding.
 *
 * It owns the focus: when the status changes the pressed control is gone, so
 * the focus moves to the confirmation question, to the result, or back to the
 * `User code` field. The first render, and an error arriving, move nothing,
 * except an approval that fails and keeps the confirmation: Approve was
 * disabled while it ran, so the focus goes back to it.
 *
 * @example
 * ```tsx
 * <ApproveView
 *   state={{ status: "entry", userCode: "", busy: false }}
 *   onUserCodeChange={setCode}
 *   onContinue={lookUp}
 *   onApprove={approve}
 *   onCancel={cancel}
 *   onDone={done}
 * />
 * ```
 */
export function ApproveView(props: ApproveViewProps): ReactElement {
  const status = props.state.status;
  /** The element the focus lands on for each status. */
  const codeField = useRef<HTMLInputElement>(null);
  const question = useRef<HTMLParagraphElement>(null);
  const result = useRef<HTMLDivElement>(null);
  /**
   * The status the focus was last placed for. Compared rather than a
   * first-render flag, so StrictMode's simulated remount moves nothing.
   */
  const focusedFor = useRef(status);
  useEffect(() => {
    if (focusedFor.current === status) {
      return;
    }
    focusedFor.current = status;
    const target = { entry: codeField, confirm: question, approved: result }[
      status
    ];
    target.current?.focus();
  }, [status]);
  const approveButton = useRef<HTMLButtonElement>(null);
  /** Whether the confirmation was waiting on an approval at the last commit. */
  const wasApproving = useRef(false);
  const approving = props.state.status === "confirm" && props.state.busy;
  const approvalError =
    props.state.status === "confirm" ? props.state.error : undefined;
  // An approval that fails but keeps the confirmation (#26) changes no
  // status, so the effect above moves nothing; the browser dropped the focus
  // when Approve was disabled, so it is put back there, ready to try again.
  useEffect(() => {
    if (wasApproving.current && !approving && approvalError !== undefined) {
      approveButton.current?.focus();
    }
    wasApproving.current = approving;
  }, [approving, approvalError]);
  return (
    <section className="auth-card" aria-labelledby="approve-heading">
      <h2 id="approve-heading">Approve a device</h2>
      {body(props, { codeField, question, result, approveButton })}
    </section>
  );
}

/** The refs {@link ApproveView} moves the focus to, one per status. */
interface FocusTargets {
  /** The `User code` field, in entry. */
  codeField: RefObject<HTMLInputElement | null>;
  /** The `Pair <name>?` question, in confirm. */
  question: RefObject<HTMLParagraphElement | null>;
  /** The outcome, in approved. */
  result: RefObject<HTMLDivElement | null>;
  /** The Approve button, in confirm, after an approval that failed. */
  approveButton: RefObject<HTMLButtonElement | null>;
}

/**
 * Renders the part of the page that depends on the state.
 *
 * @param props - The view's props.
 * @param targets - Where the focus may be moved to.
 * @returns The state's content.
 */
function body(
  {
    state,
    onUserCodeChange,
    onContinue,
    onApprove,
    onCancel,
    onDone,
  }: ApproveViewProps,
  { codeField, question, result, approveButton }: FocusTargets,
): ReactElement {
  switch (state.status) {
    case "entry": {
      const disabled = state.busy || state.userCode.trim() === "";
      /**
       * Looks the code up instead of navigating. Checked again here because a
       * form can be submitted with its button disabled (Enter in a field).
       */
      const onSubmit = (event: SubmitEvent<HTMLFormElement>): void => {
        event.preventDefault();
        if (!disabled) {
          onContinue();
        }
      };
      return (
        <form onSubmit={onSubmit}>
          <p>Enter the code the waiting device shows.</p>
          <label>
            User code{" "}
            <input
              ref={codeField}
              type="text"
              value={state.userCode}
              readOnly={state.busy}
              autoComplete="off"
              autoCapitalize="characters"
              spellCheck={false}
              // The contract's PairingApproval allows at most 32 characters.
              maxLength={32}
              onChange={(event) => onUserCodeChange(event.target.value)}
            />
          </label>
          <button
            type="submit"
            className="button button--primary"
            disabled={disabled}
          >
            Continue
          </button>
          <ErrorAlert {...state} />
        </form>
      );
    }
    case "confirm":
      return (
        <>
          <p ref={question} tabIndex={-1}>
            Pair <IsolatedText text={state.deviceName} />?
          </p>
          <p>Only approve a device you are holding.</p>
          <p className="auth-card__meta">
            The code expires at{" "}
            <time dateTime={state.expiresAt}>
              {new Date(state.expiresAt).toLocaleTimeString()}
            </time>
          </p>
          <div className="auth-card__actions">
            <button
              ref={approveButton}
              type="button"
              className="button button--primary"
              disabled={state.busy}
              onClick={onApprove}
            >
              Approve
            </button>
            <button
              type="button"
              className="button button--secondary"
              // An approval in flight may already have reached the server;
              // Cancel then could not undo it, so it is not offered.
              disabled={state.busy}
              onClick={onCancel}
            >
              Cancel
            </button>
          </div>
          <ErrorAlert {...state} />
        </>
      );
    case "approved":
      return (
        <>
          <div ref={result} tabIndex={-1} className="auth-card__outcome">
            <p>
              Approved <IsolatedText text={state.deviceName} />.
            </p>
            <p>The device will connect in a few seconds.</p>
          </div>
          <div className="auth-card__actions">
            <button
              type="button"
              className="button button--secondary"
              onClick={onDone}
            >
              Done
            </button>
          </div>
        </>
      );
  }
}

/**
 * The alert for a state's error, or nothing when it has none.
 *
 * @param props - The state's error and the server's wait, if any.
 * @returns The alert, or null.
 */
function ErrorAlert({
  error,
  retryAfterSeconds,
}: {
  error?: ApproveError;
  retryAfterSeconds?: number;
}): ReactElement | null {
  return error === undefined ? null : (
    <p className="auth-card__error" role="alert">
      {errorMessage(error, retryAfterSeconds)}
    </p>
  );
}
