import type { components } from "@media-player/api-client";
import { type ReactElement, useEffect, useRef, useState } from "react";

import { ApiError, type ApiClient } from "../api/client";
import {
  AdminScanView,
  type AdminScanViewState,
  type LibraryCounts,
} from "./AdminScanView";

/** What `startScan` and `getScanStatus` answer. */
type ScanStatus = components["schemas"]["ScanStatus"];

/** How long to wait after each status answer before asking again, by default. */
const DEFAULT_POLL_MS = 1000;

/** The longest wait between two polls while they keep failing (#27). */
const MAX_BACKOFF_MS = 30_000;

/**
 * How many polls in a row may fail before the page stops asking and says it
 * lost contact (#27). With the default `pollMs` that is about a minute.
 */
const MAX_FAILED_POLLS = 6;

/** What {@link AdminScanPage} needs. */
export interface AdminScanPageProps {
  /** The operations that start a scan and report on it; in the app, the shared client. */
  client: Pick<ApiClient, "startScan" | "getScanStatus">;
  /**
   * How long to wait after each `getScanStatus` answer before the next
   * request, in milliseconds; {@link DEFAULT_POLL_MS} when omitted.
   */
  pollMs?: number;
}

/** The form state's own fields, without the token the page keeps apart. */
type FormPhase = Omit<
  Extract<AdminScanViewState, { status: "form" }>,
  "adminToken"
>;

/** Where the page is; the admin token lives in its own state. */
type Phase = FormPhase | Exclude<AdminScanViewState, { status: "form" }>;

/** The form, idle, with no error. */
const IDLE: FormPhase = { status: "form", starting: false };

/** The form after the server refused the admin token. */
const REFUSED: FormPhase = {
  status: "form",
  starting: false,
  error: "unauthorized",
};

/**
 * Whether a failure judges the admin token: a 401 or 403. Only the status is
 * read: an error's message can quote the request, token included.
 *
 * @param error - What a request rejected with.
 * @returns True for a 401 or 403 `ApiError`.
 */
function isRefusal(error: unknown): boolean {
  return (
    error instanceof ApiError && (error.status === 401 || error.status === 403)
  );
}

/**
 * The phase a status answer leads to.
 *
 * @param status - What the server reported.
 * @returns The result for a run that has ended, else the running phase with
 *   the counts it carried. An `idle` answer, after a scan was started, means
 *   the server lost the run (the scan state lives only in its memory, so a
 *   restart forgets it): that ends as a failure with no reason, rather than
 *   a poll that never ends.
 */
function phaseOf(status: ScanStatus): Phase {
  const libraries: LibraryCounts[] = status.report?.libraries ?? [];
  switch (status.state) {
    case "completed":
      return {
        status: "completed",
        libraries,
        unmatchedCount: status.unmatchedCount ?? 0,
        // Only the fields the view draws: seenAt is not shown.
        unmatched: (status.report?.unmatched ?? []).map(
          ({ path, reason, libraryId }) => ({ path, reason, libraryId }),
        ),
        unmatchedTruncated: status.report?.truncated ?? false,
      };
    case "failed":
      return { status: "failed", error: status.error ?? null, libraries };
    case "idle":
      return { status: "failed", error: null, libraries: [] };
    case "running":
      return {
        status: "running",
        filesSeen: status.filesSeen,
        filesAdded: status.filesAdded,
        filesUpdated: status.filesUpdated,
        filesRemoved: status.filesRemoved,
      };
  }
}

/**
 * The operator's rescan screen (#11), at `#/admin/scan`, outside the
 * device-token gate: the operator types the admin token and starts a scan of
 * every library, then watches it run and end.
 *
 * `startScan` starts it; a 409 `scan_in_progress` means one is already
 * running, which is shown and followed like a scan just started. While it
 * runs, `getScanStatus` is asked `pollMs` after each answer, one request at
 * a time, until the run completes or fails. A poll that fails for any other
 * reason than the token is taken as passing and asked again, each failure in
 * a row doubling the wait up to {@link MAX_BACKOFF_MS}; after
 * {@link MAX_FAILED_POLLS} in a row the page stops asking and says it lost
 * contact (#27). A 401 or 403 returns to the form.
 *
 * The admin token lives in this component's state only: never in the URL,
 * storage or a log, gone on Done and when the page unmounts. Unmounting also
 * aborts the request in flight and stops the poll.
 *
 * @example
 * ```tsx
 * <AdminScanPage client={client} />
 * ```
 */
export function AdminScanPage({
  client,
  pollMs = DEFAULT_POLL_MS,
}: AdminScanPageProps): ReactElement {
  /** The admin token as typed; kept apart so a result or an error keeps it. */
  const [adminToken, setAdminToken] = useState("");
  /** Where the page is. */
  const [phase, setPhase] = useState<Phase>(IDLE);
  /** The request in flight, aborted on unmount; null when idle. */
  const request = useRef<AbortController | null>(null);
  /** The timer that sends the next poll. */
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  /** How many polls in a row have failed for a reason other than the token. */
  const failedPolls = useRef(0);

  // Aborts the request and stops the poll on unmount. Nothing starts here, so
  // StrictMode's simulated remount has nothing to cut short.
  useEffect(
    () => () => {
      request.current?.abort();
      request.current = null;
      clearTimeout(timer.current);
    },
    [],
  );

  /**
   * Sends one request with a fresh controller, unless one is in flight.
   *
   * @param send - Sends it with the given signal.
   * @returns Its answer, or undefined when another request was in flight or
   *   the page lost interest; a failure rejects, unless the page lost interest.
   */
  const sendExclusive = async <T,>(
    send: (signal: AbortSignal) => Promise<T>,
  ): Promise<{ answer: T } | undefined> => {
    if (request.current !== null) {
      return undefined;
    }
    const controller = new AbortController();
    request.current = controller;
    try {
      const answer = await send(controller.signal);
      // Wrapped so an answer that is itself undefined is not read as dropped.
      return controller.signal.aborted ? undefined : { answer };
    } catch (error) {
      if (controller.signal.aborted) {
        return undefined;
      }
      throw error;
    } finally {
      if (request.current === controller) {
        request.current = null;
      }
    }
  };

  /**
   * Shows what a status answer says and, while the run goes on, asks again
   * `pollMs` later.
   *
   * @param token - The admin token the scan was started with.
   * @param next - The phase the answer leads to.
   */
  const follow = (token: string, next: Phase): void => {
    failedPolls.current = 0;
    setPhase(next);
    if (next.status === "running") {
      schedule(token, pollMs);
    }
  };

  /**
   * Sets the next poll `delay` from now. Called only once an answer is in,
   * so polls never overlap.
   *
   * @param token - The admin token the scan was started with.
   * @param delay - How long to wait, in milliseconds.
   */
  const schedule = (token: string, delay: number): void => {
    timer.current = setTimeout(() => {
      timer.current = undefined;
      void poll(token);
    }, delay);
  };

  /**
   * Asks how the scan is going once.
   *
   * @param token - The admin token the scan was started with.
   */
  const poll = async (token: string): Promise<void> => {
    try {
      const result = await sendExclusive((signal) =>
        client.getScanStatus(token, signal),
      );
      if (result !== undefined) {
        follow(token, phaseOf(result.answer));
      }
    } catch (error) {
      if (isRefusal(error)) {
        failedPolls.current = 0;
        setPhase(REFUSED);
        return;
      }
      // A dropped connection or a passing server error says nothing about
      // the scan: keep showing the counts already known and ask again, each
      // time twice as late, until the server has stayed away too long (#27).
      failedPolls.current += 1;
      if (failedPolls.current >= MAX_FAILED_POLLS) {
        failedPolls.current = 0;
        setPhase({ status: "lost" });
        return;
      }
      schedule(
        token,
        Math.min(pollMs * 2 ** failedPolls.current, MAX_BACKOFF_MS),
      );
    }
  };

  /** Starts one scan; a second press while one is starting does nothing. */
  const start = async (): Promise<void> => {
    if (request.current !== null) {
      return;
    }
    const token = adminToken;
    setPhase({ status: "form", starting: true });
    try {
      const result = await sendExclusive((signal) =>
        client.startScan(token, signal),
      );
      if (result !== undefined) {
        follow(token, phaseOf(result.answer));
      }
    } catch (error) {
      // The code mirrors codeScanInProgress in server/internal/api/errors.go.
      if (error instanceof ApiError && error.code === "scan_in_progress") {
        // Already running: shown and followed like the one just asked for.
        follow(token, { status: "running" });
        return;
      }
      setPhase(
        isRefusal(error)
          ? REFUSED
          : { status: "form", starting: false, error: "failed" },
      );
    }
  };

  /** What the view draws: the phase, with the token added on the form. */
  const viewState: AdminScanViewState =
    phase.status === "form" ? { ...phase, adminToken } : phase;

  return (
    <AdminScanView
      state={viewState}
      onAdminTokenChange={(token) => {
        setAdminToken(token);
        // An edit drops a form error: it was about the token being replaced.
        setPhase((current) =>
          current.status === "form"
            ? { status: "form", starting: current.starting }
            : current,
        );
      }}
      onStart={() => void start()}
      onDone={() => {
        // The operator is finished: the token is not kept for a next scan.
        setAdminToken("");
        setPhase(IDLE);
      }}
    />
  );
}
