import { type ReactElement, useEffect, useRef, useState } from "react";

import { ApiError, type ApiClient } from "../api/client";
import {
  AdminPairingView,
  type AdminPairingViewState,
} from "./AdminPairingView";

/** What {@link AdminPairingPage} needs. */
export interface AdminPairingPageProps {
  /** The operation that issues a code; in the app, the shared client. */
  client: Pick<ApiClient, "issuePairing">;
  /**
   * Where Copy writes the code; `navigator.clipboard` when omitted. Browsers
   * provide that only in a secure context, so on a plain-HTTP LAN page it is
   * missing and Copy says so (ADR 0006).
   */
  clipboard?: Pick<Clipboard, "writeText"> | undefined;
  /** The clock the expiry is measured on; `Date.now` unless a test injects one. */
  now?: () => number;
}

/** The form state's own fields, without the two fields the page keeps apart. */
type FormPhase = Omit<
  Extract<AdminPairingViewState, { status: "form" }>,
  "adminToken" | "deviceName"
>;

/**
 * Where the page is. The admin token and the name live in their own state, so
 * they survive an error or an expired code and the operator can issue again;
 * Done clears the token (#1291).
 */
type Phase = FormPhase | Extract<AdminPairingViewState, { status: "issued" }>;

/** The form, idle, with no error. */
const IDLE: FormPhase = { status: "form", issuing: false };

/** The form after a code ran out. */
const EXPIRED: FormPhase = { status: "form", issuing: false, error: "expired" };

/** The longest delay `setTimeout` honours; a longer one fires at once. */
const MAX_TIMER_DELAY_MS = 2 ** 31 - 1;

/**
 * The form error a failed `issuePairing` leads to. Only the status is read:
 * an error's message can quote the request, admin token included.
 *
 * @param error - What `issuePairing` rejected with.
 * @returns `unauthorized` for a 401 or 403, which judge the admin token,
 *   else `failed`.
 */
function issueError(error: unknown): "unauthorized" | "failed" {
  return error instanceof ApiError &&
    (error.status === 401 || error.status === 403)
    ? "unauthorized"
    : "failed";
}

/**
 * The operator's screen for issuing a pairing code (#1007), at
 * `#/admin/pairing`, outside the device-token gate: the operator types the
 * admin token and the new device's name, gets a `deviceCode` to hand over,
 * and copies it or reads it out.
 *
 * The admin token and the code are credentials, so both live in this
 * component's state only: never in the URL, storage or a log, and gone when
 * the page unmounts. Done drops both: the code, and the token, which the
 * operator types again for the next code (#1291). The code is also dropped
 * the moment it expires, with a timer set for its `expiresAt`, and checked
 * again when the tab becomes visible, since a hidden tab's timer may fire
 * late. A request in flight is aborted on unmount and its late answer
 * ignored.
 *
 * @example
 * ```tsx
 * <AdminPairingPage client={client} />
 * ```
 */
export function AdminPairingPage({
  client,
  clipboard,
  now = Date.now,
}: AdminPairingPageProps): ReactElement {
  const [adminToken, setAdminToken] = useState("");
  const [deviceName, setDeviceName] = useState("");
  const [phase, setPhase] = useState<Phase>(IDLE);
  /** The request in flight, aborted on unmount; null when idle. */
  const request = useRef<AbortController | null>(null);
  /** The timer that drops the issued code at its `expiresAt`. */
  const expiry = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  // Aborts the request and stops the expiry timer on unmount. Nothing starts
  // here, so StrictMode's simulated remount has nothing to cut short.
  useEffect(
    () => () => {
      request.current?.abort();
      clearTimeout(expiry.current);
    },
    [],
  );

  /** Stops the expiry timer, if one is set. */
  const stopExpiry = (): void => {
    clearTimeout(expiry.current);
    expiry.current = undefined;
  };

  /** The shown code's `expiresAt`, or null while the form is shown. */
  const shownExpiresAt = phase.status === "issued" ? phase.expiresAt : null;
  // A hidden tab's timers may be throttled or held through sleep, so the
  // expiry timer can fire late. While a code is shown, its expiry is checked
  // again the moment the tab becomes visible, and a code already past it goes
  // at once rather than when the late timer gets round to it.
  useEffect(() => {
    if (shownExpiresAt === null) {
      return undefined;
    }
    /** Drops the code if the tab is visible again and the code has expired. */
    const recheck = (): void => {
      if (
        document.visibilityState === "visible" &&
        // Negated, as in `issue`, so an unparseable expiresAt (NaN) expires.
        !(Date.parse(shownExpiresAt) - now() > 0)
      ) {
        clearTimeout(expiry.current);
        expiry.current = undefined;
        setPhase(EXPIRED);
      }
    };
    document.addEventListener("visibilitychange", recheck);
    return () => document.removeEventListener("visibilitychange", recheck);
  }, [shownExpiresAt, now]);

  /** Issues one code; a second press while one is in flight does nothing. */
  const issue = async (): Promise<void> => {
    if (request.current !== null) {
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    const { signal } = controller;
    stopExpiry();
    setPhase({ status: "form", issuing: true });
    try {
      const issued = await client.issuePairing(
        deviceName.trim(),
        adminToken,
        signal,
      );
      if (signal.aborted) {
        return;
      }
      // The server's expiry on this browser's clock: a skewed clock shows the
      // code for a little too long or too short. The server is the judge
      // either way; this only keeps a dead code off the screen.
      const remaining = Date.parse(issued.expiresAt) - now();
      // Also catches an unparseable expiresAt (NaN): a code of unknown
      // lifetime is not shown.
      if (!(remaining > 0)) {
        setPhase(EXPIRED);
        return;
      }
      setPhase({
        status: "issued",
        deviceCode: issued.deviceCode,
        expiresAt: issued.expiresAt,
        deviceName: issued.device.name,
        copy: "idle",
      });
      expiry.current = setTimeout(
        () => {
          expiry.current = undefined;
          setPhase(EXPIRED);
        },
        Math.min(remaining, MAX_TIMER_DELAY_MS),
      );
    } catch (error) {
      if (!signal.aborted) {
        setPhase({ status: "form", issuing: false, error: issueError(error) });
      }
    } finally {
      if (request.current === controller) {
        request.current = null;
      }
    }
  };

  /** Copies the shown code, without its grouping spaces, and says how it went. */
  const copy = async (): Promise<void> => {
    if (phase.status !== "issued") {
      return;
    }
    const code = phase.deviceCode;
    // Read at the press, not at mount; missing on a plain-HTTP page even
    // though the DOM types say it is always there.
    const fromNavigator: Clipboard | undefined = navigator.clipboard;
    const target = clipboard ?? fromNavigator;
    let outcome: "copied" | "failed" = "failed";
    if (target !== undefined) {
      try {
        await target.writeText(code);
        outcome = "copied";
      } catch {
        // Refused (no permission, no focus): the operator selects it instead.
      }
    }
    // Only if the same code is still shown: it may have expired meanwhile.
    setPhase((current) =>
      current.status === "issued" && current.deviceCode === code
        ? { ...current, copy: outcome }
        : current,
    );
  };

  /** Drops a form error once the operator edits either field. */
  const clearError = (): void => {
    setPhase((current) =>
      current.status === "form"
        ? { status: "form", issuing: current.issuing }
        : current,
    );
  };

  const viewState: AdminPairingViewState =
    phase.status === "form" ? { ...phase, adminToken, deviceName } : phase;

  return (
    <AdminPairingView
      state={viewState}
      onAdminTokenChange={(token) => {
        setAdminToken(token);
        clearError();
      }}
      onDeviceNameChange={(name) => {
        setDeviceName(name);
        clearError();
      }}
      onIssue={() => void issue()}
      onCopy={() => void copy()}
      onDone={() => {
        stopExpiry();
        // The operator is finished: the token is not kept for a next code.
        setAdminToken("");
        setPhase(IDLE);
      }}
    />
  );
}
