import type { FormEvent, ReactElement } from "react";

import { IsolatedText } from "../ui/IsolatedText";

/**
 * The longest device name the contract's `PairingRequest.deviceName` accepts,
 * measured after the server's stripping; the field stops the user there.
 */
const MAX_DEVICE_NAME_LENGTH = 64;

/**
 * What the pairing screen shows. `naming` asks for the name an approver will
 * see, `starting` while `startPairing` is in flight; `waiting` shows the user
 * code to approve. The four end states each say what happened and offer to
 * start over: `refused` (the code was turned down or is gone), `expired` (it
 * ran out unapproved), `gave-up` (the server kept failing), and `failed`
 * (pairing could not start at all, with the server's `Retry-After` when it
 * named one). `paired` is the token stored.
 */
export type PairingViewState =
  | { status: "naming"; deviceName: string; starting: boolean }
  | { status: "waiting"; deviceName: string; userCode: string }
  | { status: "refused" }
  | { status: "expired" }
  | { status: "gave-up" }
  | { status: "failed"; retryAfterSeconds?: number }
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
}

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
} as const;

/**
 * The device-pairing screen, drawn entirely from its props (#1004): it holds
 * no state, fetches nothing and never restarts by itself. `PairingPage` owns
 * the pairing and passes the state in.
 *
 * The device's name is shown through {@link IsolatedText}, since it is text
 * the user typed and the approver will read beside the code.
 *
 * @example
 * ```tsx
 * <PairingView
 *   state={{ status: "waiting", deviceName: "Living room iPad", userCode: "ABCD-1234" }}
 *   onDeviceNameChange={setName}
 *   onPair={pair}
 *   onStartOver={startOver}
 * />
 * ```
 */
export function PairingView({
  state,
  onDeviceNameChange,
  onPair,
  onStartOver,
}: PairingViewProps): ReactElement {
  return (
    <section aria-labelledby="pairing-heading">
      <h2 id="pairing-heading">Pair this device</h2>
      {body(state, onDeviceNameChange, onPair, onStartOver)}
    </section>
  );
}

/**
 * Renders the part of the screen that depends on the state.
 *
 * @param state - The state to show.
 * @param onDeviceNameChange - Called on every edit of the name field.
 * @param onPair - Called when the naming form is submitted with a usable name.
 * @param onStartOver - Called from an end state's "Start over" button.
 * @returns The state's content.
 */
function body(
  state: PairingViewState,
  onDeviceNameChange: (name: string) => void,
  onPair: () => void,
  onStartOver: () => void,
): ReactElement {
  switch (state.status) {
    case "naming":
      return (
        <NamingForm
          deviceName={state.deviceName}
          starting={state.starting}
          onDeviceNameChange={onDeviceNameChange}
          onPair={onPair}
        />
      );
    case "waiting":
      return (
        <>
          <p>
            Approve <IsolatedText text={state.deviceName} /> on the server with
            this code:
          </p>
          <p>
            <code>{state.userCode}</code>
          </p>
        </>
      );
    case "paired":
      return <p>This device is paired.</p>;
    case "failed":
      return (
        <EndState
          message={END_MESSAGES.failed}
          detail={retryHint(state.retryAfterSeconds)}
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
function retryHint(seconds: number | undefined): string | undefined {
  if (seconds === undefined || seconds <= 0) {
    return undefined;
  }
  return `Try again in ${seconds} ${seconds === 1 ? "second" : "seconds"}.`;
}

/** What {@link NamingForm} needs. */
interface NamingFormProps {
  /** The name in the field. */
  deviceName: string;
  /** Whether `startPairing` is in flight, which disables the button. */
  starting: boolean;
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
  starting,
  onDeviceNameChange,
  onPair,
}: NamingFormProps): ReactElement {
  const disabled = starting || deviceName.trim() === "";
  /**
   * Starts pairing instead of navigating. Checked again here because a form
   * can be submitted with its button disabled (Enter in the field, a script).
   */
  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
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
          // An edit made while the request is in flight would never be sent.
          readOnly={starting}
          autoComplete="off"
          onChange={(event) => onDeviceNameChange(event.target.value)}
        />
      </label>
      <button type="submit" disabled={disabled}>
        Pair this device
      </button>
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
      <div role="status">
        <p>{message}</p>
        {detail !== undefined && <p>{detail}</p>}
      </div>
      <button type="button" onClick={onStartOver}>
        Start over
      </button>
    </>
  );
}
