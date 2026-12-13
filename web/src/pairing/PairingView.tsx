import "../ui/buttons.css";
import "../ui/authScreen.css";

import { type ReactElement, type SubmitEvent, useId } from "react";

import { routeHash } from "../route";
import { IsolatedText } from "../ui/IsolatedText";
import { MAX_DEVICE_NAME_LENGTH } from "./deviceName";
import { HOME_SCREEN_HINT } from "./standalone";

/**
 * The longest issued code the field takes: the contract's 256-character
 * `deviceCode`, plus one space per group of four, since the admin screen
 * shows the code grouped and a code typed from it keeps the spaces, which
 * `PairingPage` removes before the claim.
 */
const MAX_ISSUED_CODE_LENGTH = 320;

/**
 * What the pairing screen shows. `naming` asks for the name an approver will
 * see, `starting` while `startPairing` is in flight; `waiting` shows the user
 * code to approve. The five end states each say what happened and offer to
 * start over: `refused` (the code was turned down or is gone), `expired` (it
 * ran out unapproved), `gave-up` (the server kept failing), `failed`
 * (pairing could not start at all, with the server's `Retry-After` when it
 * named one), and `unsaved` (the server issued a token but this browser would
 * not store it, #1288). `paired` is the token stored.
 *
 * `naming` also carries the code an administrator issued (#1008): the code
 * typed so far, whether `claimPairing` is checking it, and why the last one
 * failed, `rejected` (the server will never accept it) or `failed` (it could
 * not be checked, so the same code may work later). `codeRetryAfterSeconds`
 * is the server's `Retry-After` from a rate-limited check, which a `failed`
 * error then words as the wait (#1289).
 *
 * `alreadyRunning` marks a press of either button that started nothing
 * because another view in the same tab is already pairing (#1287). The form
 * stays usable, so the same press works once that attempt has ended.
 */
export type PairingViewState =
  | {
      status: "naming";
      deviceName: string;
      starting: boolean;
      issuedCode: string;
      claiming: boolean;
      codeError?: "rejected" | "failed";
      codeRetryAfterSeconds?: number;
      alreadyRunning?: boolean;
    }
  | { status: "waiting"; deviceName: string; userCode: string }
  | { status: "refused" }
  | { status: "expired" }
  | { status: "gave-up" }
  | { status: "failed"; retryAfterSeconds?: number }
  | { status: "unsaved" }
  | { status: "paired" };

/** What {@link PairingView} renders and whom it tells about the user's actions. */
export interface PairingViewProps {
  /** The state to show. */
  state: PairingViewState;
  /** Called with the field's new value on every edit of the device name. */
  onDeviceNameChange: (name: string) => void;
  /** Called once when the user asks to pair under the current name. */
  onPair: () => void;
  /** Called once when the user asks to start over from an end state. */
  onStartOver: () => void;
  /** Called with the field's new value on every edit of the issued code. */
  onIssuedCodeChange: (code: string) => void;
  /** Called once when the user asks to pair with the issued code. */
  onClaimCode: () => void;
  /**
   * Whether to suggest adding Media Player to the Home Screen, under every
   * state (#1298): true in Safari outside a Home Screen web app, where the
   * stored token can be cleared after a week without a visit. `PairingPage`
   * decides; the view only draws it. Off when omitted.
   */
  homeScreenHint?: boolean;
}

/** What each {@link PairingViewState} `codeError` says, when no wait was named. */
const CODE_ERRORS = {
  rejected: "That code was not accepted.",
  failed: "Could not check the code. Try again.",
} as const;

/** What a `failed` code error says before the wait, when the server named one. */
const CODE_FAILED_PREFIX = "Could not check the code.";

/**
 * Words a code error: a `failed` check with a wait still to come names it
 * (#1289), as the `failed` end state does; otherwise the fixed message. A
 * `rejected` code will never work, so no wait is offered for it.
 *
 * @param codeError - Why the last code did not pair the device.
 * @param retryAfterSeconds - The server's `Retry-After`, when it named one.
 * @returns The sentence to show.
 */
function codeErrorMessage(
  codeError: "rejected" | "failed",
  retryAfterSeconds: number | undefined,
): string {
  const hint =
    codeError === "failed" ? retryHint(retryAfterSeconds) : undefined;
  return hint === undefined
    ? CODE_ERRORS[codeError]
    : `${CODE_FAILED_PREFIX} ${hint}`;
}

/**
 * What a press refused by the tab's one-attempt lock says, and the way on:
 * the buttons stay enabled, so pressing again once the other view's attempt
 * has ended starts this one.
 */
const ALREADY_RUNNING =
  "Pairing is already running in another view of this tab. Try again once it ends.";

/**
 * The message each end state shows. Distinct on purpose: "refused" means
 * start a new pairing, while "gave-up" means the server was unreachable and
 * the same request may work later.
 */
const END_MESSAGES = {
  refused: "Pairing was refused.",
  expired: "The pairing code expired before it was approved.",
  "gave-up": "Could not reach the server.",
  failed: "Pairing could not start.",
  unsaved: "This browser would not keep the pairing.",
} as const;

/**
 * What a browser that refused to store the token can do about it. The usual
 * causes are a private window or full storage, and only the user can lift
 * either before starting over. The server already registered the device when
 * it issued the token, so that record is orphaned; an administrator can
 * revoke it (`listDevices`, `revokeDevice`), an accepted consequence (#1314).
 */
const UNSAVED_DETAIL =
  "Private browsing or full storage can cause this. Allow this site to store data, then start over. The server has already registered this device, so an administrator can revoke the unused one.";

/**
 * The device-pairing screen, drawn entirely from its props (#1004): it holds
 * no state, fetches nothing and never restarts by itself. `PairingPage` owns
 * the pairing and passes the state in.
 *
 * The device's name is shown through {@link IsolatedText}, since it is text
 * the user typed and the approver will read beside the code.
 *
 * Drawn as the themed card of `ui/authScreen.css` (#1312): the code large
 * and monospaced, three pulsing dots while it waits (decoration, hidden from
 * assistive technology), and an "or" between the two ways to pair.
 *
 * The naming state also links the approval page, `#/approve` (#5), for a
 * household member holding this screen who means to approve another device.
 *
 * With `homeScreenHint`, every state ends with a suggestion to add Media
 * Player to the Home Screen (#1298). It is plain text, not a live region:
 * advice that stays the same through every state is not news to announce.
 *
 * @example
 * ```tsx
 * <PairingView
 *   state={{ status: "waiting", deviceName: "Living room iPad", userCode: "ABCD-1234" }}
 *   onDeviceNameChange={setName}
 *   onPair={pair}
 *   onStartOver={startOver}
 *   onIssuedCodeChange={setCode}
 *   onClaimCode={claim}
 * />
 * ```
 */
export function PairingView(props: PairingViewProps): ReactElement {
  return (
    <section className="auth-card" aria-labelledby="pairing-heading">
      <h2 id="pairing-heading">Pair this device</h2>
      {body(props)}
      {props.homeScreenHint === true && (
        <p className="auth-card__hint">{HOME_SCREEN_HINT}</p>
      )}
    </section>
  );
}

/**
 * Renders the part of the screen that depends on the state.
 *
 * @param props - The view's props; see {@link PairingViewProps}.
 * @returns The state's content.
 */
function body({
  state,
  onDeviceNameChange,
  onPair,
  onStartOver,
  onIssuedCodeChange,
  onClaimCode,
}: PairingViewProps): ReactElement {
  switch (state.status) {
    case "naming": {
      // One request at a time: either form's request locks both forms.
      const busy = state.starting || state.claiming;
      return (
        <>
          <NamingForm
            deviceName={state.deviceName}
            busy={busy}
            onDeviceNameChange={onDeviceNameChange}
            onPair={onPair}
          />
          <div className="auth-card__divider" aria-hidden="true">
            <span />
          </div>
          <IssuedCodeForm
            issuedCode={state.issuedCode}
            busy={busy}
            codeError={state.codeError}
            codeRetryAfterSeconds={state.codeRetryAfterSeconds}
            onIssuedCodeChange={onIssuedCodeChange}
            onClaimCode={onClaimCode}
          />
          {state.alreadyRunning === true && (
            <p className="auth-card__error" role="alert">
              {ALREADY_RUNNING}
            </p>
          )}
          <p className="auth-card__meta">
            Another device is waiting?{" "}
            <a href={routeHash({ page: "approve" })}>Approve a device</a>
          </p>
        </>
      );
    }
    case "waiting":
      return (
        <>
          {/* Names the place to approve rather than linking it (ADR 0038, #6):
              a fragment on the panel URL never reaches this page, and the
              server cannot know Home Assistant's address as this device sees
              it. The admin screen stays possible and is not mentioned. */}
          <p>
            To pair <IsolatedText text={state.deviceName} />, open Media Player
            in Home Assistant, choose Approve a device and enter this code:
          </p>
          <p>
            <code className="auth-card__code">{state.userCode}</code>
          </p>
          <div className="auth-card__waiting" aria-hidden="true">
            <span />
            <span />
            <span />
          </div>
        </>
      );
    case "paired":
      return <p className="auth-card__meta">This device is paired.</p>;
    case "failed":
      return (
        <EndState
          message={END_MESSAGES.failed}
          detail={retryHint(state.retryAfterSeconds)}
          onStartOver={onStartOver}
        />
      );
    case "unsaved":
      return (
        <EndState
          message={END_MESSAGES.unsaved}
          detail={UNSAVED_DETAIL}
          onStartOver={onStartOver}
        />
      );
    // Exhaustive by narrowing: a new status missing from END_MESSAGES fails tsc here.
    default:
      return (
        <EndState
          message={END_MESSAGES[state.status]}
          onStartOver={onStartOver}
        />
      );
  }
}

/**
 * Words the server's `Retry-After` delay as advice, or nothing when it named
 * none, or a delay that has already passed.
 *
 * @param seconds - The delay from the `429`, in whole seconds.
 * @returns The sentence, or undefined.
 */
export function retryHint(seconds: number | undefined): string | undefined {
  if (seconds === undefined || seconds <= 0) {
    return undefined;
  }
  return `Try again in ${seconds} ${seconds === 1 ? "second" : "seconds"}.`;
}

/** What {@link NamingForm} needs. */
interface NamingFormProps {
  /** The name in the field. */
  deviceName: string;
  /**
   * Whether a pairing request is in flight, which disables the button and
   * makes the field read-only: an edit made then would never be sent.
   */
  busy: boolean;
  /** Called on every edit of the field. */
  onDeviceNameChange: (name: string) => void;
  /** Called when the form is submitted with a usable name. */
  onPair: () => void;
}

/**
 * The name field and the button that starts pairing. A name of only spaces
 * would be refused by the server as missing, so it cannot be submitted.
 *
 * @param props - See {@link NamingFormProps}.
 * @returns The form.
 */
function NamingForm({
  deviceName,
  busy,
  onDeviceNameChange,
  onPair,
}: NamingFormProps): ReactElement {
  const disabled = busy || deviceName.trim() === "";
  /**
   * Starts pairing instead of navigating. Checked again here because a form
   * can be submitted with its button disabled (Enter in the field, a script).
   */
  const onSubmit = (event: SubmitEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (!disabled) {
      onPair();
    }
  };
  return (
    <form onSubmit={onSubmit}>
      <label>
        Device name{" "}
        <input
          type="text"
          value={deviceName}
          maxLength={MAX_DEVICE_NAME_LENGTH}
          readOnly={busy}
          autoComplete="off"
          onChange={(event) => onDeviceNameChange(event.target.value)}
        />
      </label>
      <button
        type="submit"
        className="button button--primary"
        disabled={disabled}
      >
        Pair this device
      </button>
    </form>
  );
}

/** What {@link IssuedCodeForm} needs. */
interface IssuedCodeFormProps {
  /** The code in the field. */
  issuedCode: string;
  /**
   * Whether a pairing request is in flight, which disables the button and
   * makes the field read-only.
   */
  busy: boolean;
  /** Why the last code did not pair the device, if it did not. */
  codeError: "rejected" | "failed" | undefined;
  /** The server's `Retry-After` from a rate-limited check, if it named one. */
  codeRetryAfterSeconds: number | undefined;
  /** Called on every edit of the field. */
  onIssuedCodeChange: (code: string) => void;
  /** Called when the form is submitted with a usable code. */
  onClaimCode: () => void;
}

/**
 * The field for a code an administrator issued with `issuePairing`, for a
 * device that cannot wait for an approval (#1008). It is its own form, so
 * Enter in it uses the code and Enter in the name field still pairs by name.
 *
 * The code is a credential until it is claimed, so the field asks the browser
 * not to remember or spell-check it. On an error the code stays in the field,
 * so a typo can be fixed rather than typed again.
 *
 * @param props - See {@link IssuedCodeFormProps}.
 * @returns The form, with the last error under it.
 */
function IssuedCodeForm({
  issuedCode,
  busy,
  codeError,
  codeRetryAfterSeconds,
  onIssuedCodeChange,
  onClaimCode,
}: IssuedCodeFormProps): ReactElement {
  const disabled = busy || issuedCode.trim() === "";
  const errorId = useId();
  /** Uses the code instead of navigating; checked again, as in {@link NamingForm}. */
  const onSubmit = (event: SubmitEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (!disabled) {
      onClaimCode();
    }
  };
  return (
    <form onSubmit={onSubmit}>
      <label>
        Code from an administrator{" "}
        <input
          type="text"
          value={issuedCode}
          maxLength={MAX_ISSUED_CODE_LENGTH}
          readOnly={busy}
          autoComplete="off"
          spellCheck={false}
          // The code is case-sensitive: iOS would capitalise its first letter.
          autoCapitalize="none"
          autoCorrect="off"
          aria-invalid={codeError !== undefined}
          aria-describedby={codeError !== undefined ? errorId : undefined}
          onChange={(event) => onIssuedCodeChange(event.target.value)}
        />
      </label>
      <button
        type="submit"
        className="button button--secondary"
        disabled={disabled}
      >
        Use code
      </button>
      {codeError !== undefined && (
        <p id={errorId} className="auth-card__error" role="alert">
          {codeErrorMessage(codeError, codeRetryAfterSeconds)}
        </p>
      )}
    </form>
  );
}

/** What {@link EndState} needs. */
interface EndStateProps {
  /** What happened. */
  message: string;
  /** Called from the "Start over" button. */
  onStartOver: () => void;
  /** A further sentence shown with the message, such as when to retry. */
  detail?: string;
}

/**
 * An end of the pairing attempt: what happened, and a way to start over. The
 * view never starts over by itself; a new attempt spends the shared
 * per-address pairing budget, so only the user asks for one.
 *
 * The message and its detail share one status region, so a screen reader
 * that announces it reads both.
 *
 * @param props - See {@link EndStateProps}.
 * @returns The message and the button.
 */
function EndState({
  message,
  onStartOver,
  detail,
}: EndStateProps): ReactElement {
  return (
    <>
      <div className="auth-card__outcome" role="status">
        <p>{message}</p>
        {detail !== undefined && <p>{detail}</p>}
      </div>
      <div className="auth-card__actions">
        <button
          type="button"
          className="button button--primary"
          onClick={onStartOver}
        >
          Start over
        </button>
      </div>
    </>
  );
}
