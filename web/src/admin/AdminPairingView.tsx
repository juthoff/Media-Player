import "../ui/buttons.css";
import "../ui/authScreen.css";

import {
  type ReactElement,
  type RefObject,
  type SubmitEvent,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
} from "react";

import { MAX_DEVICE_NAME_LENGTH } from "../pairing/deviceName";
import { routeHash } from "../route";
import { IsolatedText } from "../ui/IsolatedText";

/**
 * What the admin pairing screen shows. `form` asks for the admin token and the
 * new device's name, `issuing` while `issuePairing` is in flight, with the
 * last attempt's error: `unauthorized` (the server refused the admin token),
 * `failed` (anything else went wrong) or `expired` (a code was issued but ran
 * out before the operator was done with it). `issued` shows the code to hand
 * to the device, its expiry, the device's name as the server recorded it, and
 * what became of the last Copy.
 *
 * `issued` carries no admin token: the screen draws only what it is given, so
 * the token cannot reach the page while a code is on it.
 */
export type AdminPairingViewState =
  | {
      status: "form";
      adminToken: string;
      deviceName: string;
      issuing: boolean;
      error?: "unauthorized" | "failed" | "expired";
    }
  | {
      status: "issued";
      deviceCode: string;
      expiresAt: string;
      deviceName: string;
      copy: "idle" | "copied" | "failed";
    };

/** What {@link AdminPairingView} renders and whom it tells about the operator's actions. */
export interface AdminPairingViewProps {
  /** The state to show. */
  state: AdminPairingViewState;
  /** Called with the field's new value on every edit of the admin token. */
  onAdminTokenChange: (token: string) => void;
  /** Called with the field's new value on every edit of the device name. */
  onDeviceNameChange: (name: string) => void;
  /** Called once when the operator asks for a code. */
  onIssue: () => void;
  /** Called when the operator asks to copy the code. */
  onCopy: () => void;
  /** Called when the operator is finished with the code. */
  onDone: () => void;
}

/**
 * What each form error says. Fixed words only: an error's own message can
 * quote the request, admin token included, so it is never shown.
 */
const FORM_ERRORS = {
  unauthorized: "The admin token was not accepted.",
  failed: "Could not issue a code. Try again.",
  expired: "The code expired before it was used. Issue a new one.",
} as const;

/** What each Copy outcome says; `idle` says nothing. */
const COPY_MESSAGES = {
  copied: "Copied.",
  failed: "Could not copy. Select the code instead.",
} as const;

/**
 * Splits a code into groups of four separated by single spaces, so a person
 * can read it out or type it without losing their place. The last group may
 * be shorter. The device side removes the spaces before claiming.
 *
 * @param code - The `deviceCode`.
 * @returns The grouped code.
 *
 * @example
 * ```ts
 * groupsOfFour("8Qm2vTn6xY"); // "8Qm2 vTn6 xY"
 * ```
 */
export function groupsOfFour(code: string): string {
  return (code.match(/.{1,4}/g) ?? []).join(" ");
}

/**
 * The operator's screen for issuing a pairing code (#1007), drawn entirely
 * from its props: it holds no state and calls no API. `AdminPairingPage`
 * owns the request, the expiry and the clipboard. Drawn as the themed card
 * of `ui/authScreen.css` (#1312), the code large and monospaced.
 *
 * It does own the focus (#1290): when the status changes, the control that
 * held it is gone, so the focus moves to the issued code, or back to the
 * `Admin token` field when the form returns (Done or expiry). The first
 * render moves nothing, so opening the page does not jump the focus.
 *
 * Every state links the other admin screen, `#/admin/scan` (#11).
 *
 * @example
 * ```tsx
 * <AdminPairingView
 *   state={{ status: "form", adminToken: "", deviceName: "", issuing: false }}
 *   onAdminTokenChange={setToken}
 *   onDeviceNameChange={setName}
 *   onIssue={issue}
 *   onCopy={copy}
 *   onDone={done}
 * />
 * ```
 */
export function AdminPairingView(props: AdminPairingViewProps): ReactElement {
  const status = props.state.status;
  /** The admin-token field, while the form is shown. */
  const tokenField = useRef<HTMLInputElement>(null);
  /** The issued code, while it is shown. */
  const code = useRef<HTMLElement>(null);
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
    (status === "issued" ? code : tokenField).current?.focus();
  }, [status]);
  /** The token the form must show, or null when no form is shown. */
  const shownToken =
    props.state.status === "form" ? props.state.adminToken : null;
  // The token field is given no `value` prop: React would copy a controlled
  // value into the `value` attribute, and it writes it again after each
  // change event, past any effect that removed it, so the admin token would
  // be in the page's HTML (#23). Only the live `value` property is set, to
  // what the state holds, after every commit; typing already leaves the two
  // equal. Here rather than in IssueForm, which holds the ref only as a prop:
  // `react-hooks/immutability` refuses a write through it there.
  useLayoutEffect(() => {
    const field = tokenField.current;
    if (field !== null && shownToken !== null && field.value !== shownToken) {
      field.value = shownToken;
    }
  });
  return (
    <section className="auth-card" aria-labelledby="admin-pairing-heading">
      <h2 id="admin-pairing-heading">Issue a pairing code</h2>
      {props.state.status === "form" ? (
        <IssueForm {...props} state={props.state} focusTarget={tokenField} />
      ) : (
        <IssuedCode {...props} state={props.state} focusTarget={code} />
      )}
      <p className="auth-card__meta">
        <a href={routeHash({ page: "admin-scan" })}>Rescan library</a>
      </p>
    </section>
  );
}

/**
 * {@link AdminPairingViewProps} narrowed to the state of one status, with the
 * ref of the element that takes the focus when the view switches to it.
 */
type PropsFor<
  S extends AdminPairingViewState["status"],
  E extends HTMLElement,
> = Omit<AdminPairingViewProps, "state"> & {
  state: Extract<AdminPairingViewState, { status: S }>;
  focusTarget: RefObject<E | null>;
};

/**
 * The admin token and device name fields and the button that issues a code.
 * The token field is a password field, so it is neither shown nor remembered.
 * It is also the field the focus returns to, through `focusTarget`.
 *
 * @param props - The view's props, in the `form` state.
 * @returns The form.
 */
function IssueForm({
  state,
  onAdminTokenChange,
  onDeviceNameChange,
  onIssue,
  focusTarget: tokenField,
}: PropsFor<"form", HTMLInputElement>): ReactElement {
  const disabled =
    state.issuing ||
    state.adminToken.trim() === "" ||
    state.deviceName.trim() === "";
  const errorId = useId();
  /** A refused token is the token field's fault, so the error describes it. */
  const tokenRefused = state.error === "unauthorized";
  /**
   * Issues instead of navigating. Checked again here because a form can be
   * submitted with its button disabled (Enter in a field, a script).
   */
  const onSubmit = (event: SubmitEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (!disabled) {
      onIssue();
    }
  };
  return (
    <form onSubmit={onSubmit}>
      <label>
        Admin token{" "}
        <input
          ref={tokenField}
          type="password"
          // No `value` prop: AdminPairingView sets the live value (#23).
          readOnly={state.issuing}
          // Not "off": password managers ignore that and offer to save it.
          autoComplete="new-password"
          aria-invalid={tokenRefused}
          aria-describedby={tokenRefused ? errorId : undefined}
          onChange={(event) => onAdminTokenChange(event.target.value)}
        />
      </label>
      <label>
        Device name{" "}
        <input
          type="text"
          value={state.deviceName}
          maxLength={MAX_DEVICE_NAME_LENGTH}
          readOnly={state.issuing}
          autoComplete="off"
          onChange={(event) => onDeviceNameChange(event.target.value)}
        />
      </label>
      <button
        type="submit"
        className="button button--primary"
        disabled={disabled}
      >
        Issue code
      </button>
      {state.error !== undefined && (
        <p id={errorId} className="auth-card__error" role="alert">
          {FORM_ERRORS[state.error]}
        </p>
      )}
    </form>
  );
}

/**
 * The issued code, grouped and in monospace, its expiry, Copy and Done. The
 * device's name is the server's copy of it, rendered through
 * {@link IsolatedText} since the operator typed it. The code is focusable
 * (`tabIndex={-1}`, outside the tab order) so the focus can land on it, and
 * a screen reader read it, the moment it appears. The Copy status is always
 * rendered, empty while idle, so its message is announced as a change to a
 * live region the reader already knows rather than an insertion it may miss.
 *
 * @param props - The view's props, in the `issued` state.
 * @returns The code and its controls.
 */
function IssuedCode({
  state,
  onCopy,
  onDone,
  focusTarget,
}: PropsFor<"issued", HTMLElement>): ReactElement {
  return (
    <>
      <p>
        Code for <IsolatedText text={state.deviceName} />:
      </p>
      <p>
        <code
          ref={focusTarget}
          tabIndex={-1}
          className="auth-card__code auth-card__code--long"
        >
          {groupsOfFour(state.deviceCode)}
        </code>
      </p>
      <p className="auth-card__meta">
        Expires at{" "}
        <time dateTime={state.expiresAt}>
          {new Date(state.expiresAt).toLocaleTimeString()}
        </time>
      </p>
      <div className="auth-card__actions">
        <button
          type="button"
          className="button button--primary"
          onClick={onCopy}
        >
          Copy
        </button>
        <button
          type="button"
          className="button button--secondary"
          onClick={onDone}
        >
          Done
        </button>
      </div>
      <p className="auth-card__meta" role="status">
        {state.copy === "idle" ? "" : COPY_MESSAGES[state.copy]}
      </p>
    </>
  );
}
