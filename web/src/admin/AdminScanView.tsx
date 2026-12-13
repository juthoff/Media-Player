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

import { routeHash } from "../route";
import { IsolatedText } from "../ui/IsolatedText";

/** One library's part in a finished scan, as the report lists it. */
export interface LibraryCounts {
  /** The library's id, the row's key. */
  libraryId: string;
  /** The library's configured name; untrusted, drawn isolated. */
  name: string;
  /** Matching files the walk found, unchanged ones included. */
  filesSeen: number;
  /** Files indexed for the first time. */
  filesAdded: number;
  /** Existing entries re-probed. */
  filesUpdated: number;
  /** Entries newly marked as no longer found. */
  filesRemoved: number;
}

/**
 * What the rescan screen shows (#11). `form` asks for the admin token,
 * `starting` while `startScan` is in flight, with the last attempt's error:
 * `unauthorized` (the server refused the token) or `failed` (anything else).
 * `running` shows the counts so far, once the server reports them.
 * `completed` lists each library's counts and the unmatched total; `failed`
 * gives the server's reason, when it named one, and the libraries the run
 * did reconcile.
 *
 * Only `form` carries the admin token: the screen draws what it is given, so
 * the token is not in the page while a scan runs or its result is shown.
 */
export type AdminScanViewState =
  | {
      status: "form";
      adminToken: string;
      starting: boolean;
      error?: "unauthorized" | "failed";
    }
  | {
      status: "running";
      filesSeen?: number;
      filesAdded?: number;
      filesUpdated?: number;
      filesRemoved?: number;
    }
  | { status: "completed"; libraries: LibraryCounts[]; unmatchedCount: number }
  | { status: "failed"; error: string | null; libraries: LibraryCounts[] };

/** What {@link AdminScanView} renders and whom it tells about the operator's actions. */
export interface AdminScanViewProps {
  /** The state to show. */
  state: AdminScanViewState;
  /** Called with the field's new value on every edit of the admin token. */
  onAdminTokenChange: (token: string) => void;
  /** Called once when the operator asks for a scan. */
  onStart: () => void;
  /** Called when the operator is finished with a result. */
  onDone: () => void;
}

/**
 * What each form error says. Fixed words only: an error's own message can
 * quote the request, admin token included, so it is never shown.
 */
const FORM_ERRORS = {
  unauthorized: "The admin token was not accepted.",
  failed: "Could not reach the server. Try again.",
} as const;

/**
 * The operator's rescan screen (#11), at `#/admin/scan`, drawn entirely from
 * its props: it holds no state and calls no API. `AdminScanPage` owns the
 * requests and the polling. Drawn as the themed card of `ui/authScreen.css`,
 * like the admin pairing screen it links to.
 *
 * Library names and the server's failure reason come from configuration and
 * the server, so both are drawn through {@link IsolatedText}.
 *
 * It owns the focus, as `AdminPairingView` does: when the status changes the
 * pressed control is gone, so the focus moves to the scan's status, to the
 * result, or back to the `Admin token` field. The first render, an error
 * arriving and new counts move nothing.
 *
 * @example
 * ```tsx
 * <AdminScanView
 *   state={{ status: "form", adminToken: "", starting: false }}
 *   onAdminTokenChange={setToken}
 *   onStart={start}
 *   onDone={done}
 * />
 * ```
 */
export function AdminScanView(props: AdminScanViewProps): ReactElement {
  /** Which screen is shown; the focus moves when it changes. */
  const status = props.state.status;
  /** The `Admin token` field, where the focus lands on the form. */
  const tokenField = useRef<HTMLInputElement>(null);
  /** The running status line, where the focus lands while a scan runs. */
  const progress = useRef<HTMLParagraphElement>(null);
  /** The result line, where the focus lands on a completed or failed scan. */
  const outcome = useRef<HTMLParagraphElement>(null);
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
    const target = {
      form: tokenField,
      running: progress,
      completed: outcome,
      failed: outcome,
    }[status];
    target.current?.focus();
  }, [status]);
  const { state, onAdminTokenChange, onStart, onDone } = props;
  /** The token the form must show, or null when no form is shown. */
  const shownToken = state.status === "form" ? state.adminToken : null;
  // The token field is given no `value` prop: React would copy a controlled
  // value into the `value` attribute, and it writes it again after each
  // change event, past any effect that removed it, so the admin token would
  // be in the page's HTML. Only the live `value` property is set, to what the
  // state holds, after every commit; typing already leaves the two equal.
  useLayoutEffect(() => {
    const field = tokenField.current;
    if (field !== null && shownToken !== null && field.value !== shownToken) {
      field.value = shownToken;
    }
  });
  return (
    <section className="auth-card" aria-labelledby="admin-scan-heading">
      <h2 id="admin-scan-heading">Rescan library</h2>
      {state.status === "form" && (
        <StartForm
          state={state}
          tokenField={tokenField}
          onAdminTokenChange={onAdminTokenChange}
          onStart={onStart}
        />
      )}
      {state.status === "running" && (
        <p ref={progress} tabIndex={-1} role="status">
          Scanning…
          {state.filesSeen !== undefined &&
            ` Found ${state.filesSeen} files, ${state.filesAdded ?? 0} added, ${state.filesUpdated ?? 0} updated, ${state.filesRemoved ?? 0} removed.`}
        </p>
      )}
      {state.status === "completed" && (
        <>
          <p ref={outcome} tabIndex={-1}>
            Scan complete.
          </p>
          <LibraryList libraries={state.libraries} />
          <p className="auth-card__meta">
            Unmatched files: {state.unmatchedCount}
          </p>
          <DoneButton onDone={onDone} />
        </>
      )}
      {state.status === "failed" && (
        <>
          <p ref={outcome} tabIndex={-1}>
            Scan failed.
          </p>
          {state.error !== null && (
            <p className="auth-card__error">
              <IsolatedText text={state.error} />
            </p>
          )}
          <LibraryList libraries={state.libraries} />
          <DoneButton onDone={onDone} />
        </>
      )}
      <p className="auth-card__meta">
        <a href={routeHash({ page: "admin-pairing" })}>Issue a pairing code</a>
      </p>
    </section>
  );
}

/** What {@link StartForm} needs. */
interface StartFormProps {
  /** The form state. */
  state: Extract<AdminScanViewState, { status: "form" }>;
  /** The token field's ref, which the focus returns to. */
  tokenField: RefObject<HTMLInputElement | null>;
  /** See {@link AdminScanViewProps.onAdminTokenChange}. */
  onAdminTokenChange: (token: string) => void;
  /** See {@link AdminScanViewProps.onStart}. */
  onStart: () => void;
}

/**
 * The admin-token field and the button that starts a scan. The field is a
 * password field marked `new-password`, so it is neither shown nor offered
 * for saving.
 *
 * @param props - See {@link StartFormProps}.
 * @returns The form.
 */
function StartForm({
  state,
  tokenField,
  onAdminTokenChange,
  onStart,
}: StartFormProps): ReactElement {
  const disabled = state.starting || state.adminToken.trim() === "";
  const errorId = useId();
  /** A refused token is the token field's fault, so the error describes it. */
  const tokenRefused = state.error === "unauthorized";
  /**
   * Starts instead of navigating. Checked again here because a form can be
   * submitted with its button disabled (Enter in a field).
   */
  const onSubmit = (event: SubmitEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (!disabled) {
      onStart();
    }
  };
  return (
    <form onSubmit={onSubmit}>
      <label>
        Admin token{" "}
        <input
          ref={tokenField}
          type="password"
          readOnly={state.starting}
          // Not "off": password managers ignore that and offer to save it.
          autoComplete="new-password"
          aria-invalid={tokenRefused}
          aria-describedby={tokenRefused ? errorId : undefined}
          onChange={(event) => onAdminTokenChange(event.target.value)}
        />
      </label>
      <button
        type="submit"
        className="button button--primary"
        disabled={disabled}
      >
        Rescan library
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
 * Each library's counts, one item per library, its name isolated; nothing
 * when there are none.
 *
 * @param props - The libraries to list.
 * @returns The list, or null.
 */
function LibraryList({
  libraries,
}: {
  libraries: LibraryCounts[];
}): ReactElement | null {
  if (libraries.length === 0) {
    return null;
  }
  return (
    <ul aria-label="Libraries">
      {libraries.map((library) => (
        <li key={library.libraryId}>
          <IsolatedText text={library.name} />: {library.filesSeen} files,{" "}
          {library.filesAdded} added, {library.filesUpdated} updated,{" "}
          {library.filesRemoved} removed
        </li>
      ))}
    </ul>
  );
}

/**
 * The button that leaves a result for an empty form.
 *
 * @param props - What to call on a press.
 * @returns The button.
 */
function DoneButton({ onDone }: { onDone: () => void }): ReactElement {
  return (
    <div className="auth-card__actions">
      <button
        type="button"
        className="button button--secondary"
        onClick={onDone}
      >
        Done
      </button>
    </div>
  );
}
