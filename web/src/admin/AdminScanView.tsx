import "../ui/buttons.css";
import "../ui/authScreen.css";

import {
  type ReactElement,
  type RefObject,
  type SubmitEvent,
  useEffect,
  useId,
  useRef,
} from "react";

import { routeHash } from "../route";
import { IsolatedText } from "../ui/IsolatedText";
import { unmatchedHint } from "./unmatchedHints";
import { useUncontrolledToken } from "./useUncontrolledToken";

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
 * One entry of a finished scan's unmatched list: a file, folder or whole-root
 * condition the scan could not place, as `ScanReport.unmatched` reports it.
 */
export interface UnmatchedEntry {
  /**
   * Where it was found, relative to its library root; untrusted, drawn
   * isolated. Empty for a condition of a whole root, and for a path outside
   * its root that the server would not name.
   */
  path: string;
  /** Why the scan could not place it, as display prose; drawn isolated. */
  reason: string;
  /** The library it was found in; absent when the scan could not tell. */
  libraryId?: string | undefined;
}

/**
 * What the rescan screen shows (#11). `form` asks for the admin token,
 * `starting` while `startScan` is in flight, with the last attempt's error:
 * `unauthorized` (the server refused the token) or `failed` (anything else).
 * `running` shows an indeterminate progress bar at once and the counts so
 * far once the server reports them (#45).
 * `completed` lists each library's counts and the unmatched total, with the
 * unmatched entries the report carries behind a closed disclosure, and says
 * when the server cut that list short (`unmatchedTruncated`); `failed`
 * gives the server's reason, when it named one, and the libraries the run
 * did reconcile. `lost` says the page gave up asking after the server stayed
 * unreachable through several polls (#27); the scan itself may go on.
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
  | {
      status: "completed";
      libraries: LibraryCounts[];
      unmatchedCount: number;
      unmatched: UnmatchedEntry[];
      unmatchedTruncated: boolean;
    }
  | { status: "failed"; error: string | null; libraries: LibraryCounts[] }
  | { status: "lost" };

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
  /**
   * The `Admin token` field, where the focus lands on the form; kept out of
   * the HTML by {@link useUncontrolledToken}, as on the pairing screen.
   */
  const tokenField = useUncontrolledToken(
    props.state.status === "form" ? props.state.adminToken : null,
  );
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
      lost: outcome,
    }[status];
    target.current?.focus();
    // tokenField is the hook's ref, the same object every render.
  }, [status, tokenField]);
  const { state, onAdminTokenChange, onStart, onDone } = props;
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
        <>
          <p ref={progress} tabIndex={-1} role="status">
            Scanning…
            {state.filesSeen !== undefined &&
              ` Found ${state.filesSeen} files, ${state.filesAdded ?? 0} added, ${state.filesUpdated ?? 0} updated, ${state.filesRemoved ?? 0} removed.`}
          </p>
          {/*
            Indeterminate (no value): ScanStatus reports counts so far but no
            total to fill towards (#45). Outside the status, so only the
            status line is announced on each poll.
          */}
          <progress
            className="auth-card__progress"
            aria-label="Scan progress"
          />
        </>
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
          <UnmatchedList
            entries={state.unmatched}
            truncated={state.unmatchedTruncated}
            total={state.unmatchedCount}
            libraries={state.libraries}
          />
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
      {state.status === "lost" && (
        <>
          <p ref={outcome} tabIndex={-1}>
            Lost contact with the server. The scan may still be running; check
            again later.
          </p>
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

/** What {@link UnmatchedList} needs. */
interface UnmatchedListProps {
  /** The entries the report listed, in its order. */
  entries: UnmatchedEntry[];
  /** Whether the server cut the list at its cap. */
  truncated: boolean;
  /** The uncapped total, said beside a truncated list. */
  total: number;
  /** The report's libraries, which name each entry's `libraryId`. */
  libraries: LibraryCounts[];
}

/**
 * The unmatched entries behind a native disclosure, closed at first so a
 * long list (the server sends up to 500) does not push Done off the card.
 * Each item gives the library's name when the report names that library, the
 * path (`No path given` when the report names none), the reason, and, for a
 * reason {@link unmatchedHint} knows, a `How to fix:` line;
 * server text is drawn through {@link IsolatedText}. Nothing when there are
 * no entries.
 *
 * @param props - See {@link UnmatchedListProps}.
 * @returns The disclosure, or null.
 */
function UnmatchedList({
  entries,
  truncated,
  total,
  libraries,
}: UnmatchedListProps): ReactElement | null {
  if (entries.length === 0) {
    return null;
  }
  const names = new Map(
    libraries.map((library) => [library.libraryId, library.name]),
  );
  return (
    <details className="auth-card__unmatched">
      <summary>Show unmatched files</summary>
      {truncated && (
        <p className="auth-card__meta">
          Showing the first {entries.length} of {total}.
        </p>
      )}
      {/*
        INVARIANT: kept in the report's order, which ranks security-relevant
        reasons first (ScanReport.unmatched in contracts/openapi.yaml);
        sorting would bury them, and "the first" above means that order.
      */}
      <ul aria-label="Unmatched files">
        {entries.map((entry, index) => {
          const name =
            entry.libraryId === undefined
              ? undefined
              : names.get(entry.libraryId);
          const hint = unmatchedHint(entry.reason);
          return (
            // The index is the key: a path is not unique even within one
            // library (the server cuts it at 1024 characters; see
            // UnmatchedFile.path in contracts/openapi.yaml), and the list
            // is drawn once per result, never reordered.
            <li key={index}>
              {name !== undefined && (
                <>
                  <IsolatedText text={name} />:{" "}
                </>
              )}
              {/*
                Empty for a whole-root condition and for a path outside its
                root that nothing safe could name, so the label claims
                neither; the reason below says which.
              */}
              {entry.path === "" ? (
                "No path given"
              ) : (
                <IsolatedText text={entry.path} />
              )}
              <span className="auth-card__unmatched-reason">
                <IsolatedText text={entry.reason} />
              </span>
              {hint !== undefined && (
                // Our own words, so plain text rather than an isolate.
                <span className="auth-card__unmatched-hint">
                  How to fix: {hint}
                </span>
              )}
            </li>
          );
        })}
      </ul>
    </details>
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
