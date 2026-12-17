/**
 * Tests for `AdminScanPage`, the container behind `AdminScanView` that
 * rescans the library with an admin token the operator types (#11): it calls
 * `startScan`, polls `getScanStatus` until the scan ends, and shows the
 * result, holding the token in component state only.
 *
 * The client is a fake whose calls return promises the test settles by hand,
 * so in-flight states and late answers are observable. In the tests about
 * polling only `setTimeout` and `clearTimeout` are faked, and the page is
 * given a `pollMs` of {@link POLL_MS} unless the test is about its default.
 *
 * Scenarios and the attributes each one checks:
 * 1. The form starts empty and quiet: the `Admin token` field's `value`,
 *    `Rescan library`'s `disabled` flag, and the call counts of `startScan`
 *    and `getScanStatus` (0).
 * 2. Rescan library calls `startScan` once with the token as typed: its call
 *    count and arguments (token, an `AbortSignal`), `Rescan library`'s
 *    `disabled` flag while it is in flight, and the call count after a second
 *    click.
 * 3. A 202 shows the scan running with the counts it carried: the `status`
 *    role's `textContent` (`Scanning…` and `Found 0 files, 0 added, 0
 *    updated, 0 removed.`), and the absence of the `Admin token` field.
 * 4. A 409 `scan_in_progress` is a scan already running, not an error: the
 *    `status` role's `textContent` (`Scanning…`), the absence of an `alert`,
 *    and a `getScanStatus` call one `pollMs` later.
 * 5. Any other refusal of the start is told apart without leaking its
 *    message: a 401 and a 403 show `The admin token was not accepted.`; a 400,
 *    a 500 and a `TypeError` show `Could not reach the server. Try again.`
 *    (the `alert` role's `textContent`); the token field keeps its `value`,
 *    `Rescan library` is enabled again, and `getScanStatus` is never called;
 *    a `TypeError` whose message names the bearer leaves that text out of
 *    the document.
 * 6. Polling waits `pollMs` after each answer and runs one request at a time:
 *    `getScanStatus`'s call count 1 ms before and at `pollMs` after the 202,
 *    its arguments (token, an `AbortSignal`), the count while that request is
 *    unanswered however long the timers run (1), and the count 1 ms before
 *    and at `pollMs` after it answers (1, then 2). With no `pollMs`, the first
 *    poll goes 1000 ms after the 202.
 * 7. A running answer updates the counts: the `status` role's `textContent`
 *    holding `Found 900 files, 4 added, 2 updated, 1 removed.`.
 * 8. A completed answer stops polling and shows the result: the text
 *    `Scan complete.`, the items of the list named `Libraries` (from
 *    `report.libraries`), the text `Unmatched files: 7` (from
 *    `unmatchedCount`), `getScanStatus`'s call count after five more
 *    `pollMs` (unchanged), and `vi.getTimerCount()` (0).
 * 9. A failed answer stops polling and shows why: the text `Scan failed.`,
 *    the isolates' text (`status.error`), the items of the list named
 *    `Libraries`, and the call count after five more `pollMs`; with a null
 *    `error` and no report, `Scan failed.` and no isolate. A poll answering
 *    `idle`, the run lost to a server restart, ends the same way: the text
 *    `Scan failed.`, the `Done` button, the call count after five more
 *    `pollMs` and `vi.getTimerCount()` (0).
 * 10. A poll that fails for a network error, a 500 or a 502 is transient: the
 *     `status` role still reads `Scanning…`, there is no `alert`, and
 *     `getScanStatus` is called again `2 × pollMs` later, not 1 ms before
 *     (#27).
 * 11. A 401 or 403 while polling ends it at the form: the `alert` role's
 *     `textContent` (`The admin token was not accepted.`), the token field's
 *     `value` (kept), and `getScanStatus`'s call count after five more
 *     `pollMs` (unchanged).
 * 12. Done returns to an empty form and forgets the admin token: the absence
 *     of `Scan complete.`, of an `alert`, the `Admin token` field's `value`
 *     (empty), `Rescan library`'s `disabled` flag until the token is typed
 *     again, and `startScan`'s call count and token after a second Rescan.
 * 13. The focus follows the screen: `document.activeElement` is the `status`
 *     element once the 202 arrives, the element reading `Scan complete.` once
 *     the scan completes, and the `Admin token` field after Done.
 * 14. Unmounting aborts and stops: while starting, the `aborted` flag of the
 *     signal given to `startScan` and `console.error`'s call count after its
 *     late answer; while a poll is in flight, the same for `getScanStatus`'s
 *     signal and its call count after the timers run on; while waiting for
 *     the next poll, `vi.getTimerCount()` (0) and `getScanStatus`'s call
 *     count after the timers run on (unchanged).
 * 15. The admin token never leaves the component: it appears in neither
 *     `location.href`, any key or value of `localStorage` or `sessionStorage`,
 *     nor any `console` call's arguments, after typing, starting, polling,
 *     completing and a refusal; nor in `document.body.innerHTML` while the
 *     form is shown, while running and once completed.
 * 16. Consecutive failed polls back off (#27): with a `pollMs` of 1000, the
 *     n-th consecutive failure delays the next poll `pollMs × 2^n`, capped at
 *     30 000 ms: `getScanStatus`'s call count 1 ms before and at 2 s, 4 s,
 *     8 s, 16 s and 30 s after each failure.
 * 17. A running answer resets the back-off (#27): after a failure and then a
 *     running answer, `getScanStatus`'s call count 1 ms before and at
 *     `pollMs`; a later failure waits `2 × pollMs` again; five more failures
 *     back off 2 s to 30 s and still poll, with no lost-contact text.
 * 18. Six consecutive failed polls end the poll as lost contact (#27): the
 *     text `Lost contact with the server. The scan may still be running;
 *     check again later.`, the `Done` button, the absence of the `status`
 *     role, `getScanStatus`'s call count after the timers run on (6), and
 *     `vi.getTimerCount()` (0). Done there returns to an empty form: the
 *     absence of the lost-contact text, the `Admin token` field's `value`
 *     (empty) and `Rescan library`'s `disabled` flag.
 * 19. A completed answer lists its unmatched files: with `report.unmatched`
 *     holding one entry with a `libraryId` and one without (both with
 *     `seenAt`) and `report.truncated` true, the `summary` reading `Show
 *     unmatched files`, each item's isolates' text in the list named
 *     `Unmatched files` (`[library name, path, reason]`, then `[path,
 *     reason]`), the absence of `seenAt` from the list's `textContent`, and
 *     the element whose whole text is `Showing the first 2 of 7.`. A completed
 *     answer with no `report` shows no `details` element and still the text
 *     `Unmatched files: 3`. A completed answer whose `report.truncated` is
 *     false says nothing about truncation: the `details` count (1) and the
 *     absence of `Showing the first` from the container's `textContent`.
 *
 * Out of scope: HTTP and the empty-token refusal (`api/client.test.ts`), how
 * each state is drawn (`AdminScanView.test.tsx`), routing to the page and
 * the device token surviving a refusal (`App.test.tsx`).
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError } from "../api/client";
import { type Deferred, deferred, nth } from "../testing/async";
import { byWholeText, isolatedTexts } from "../testing/dom";
import { AdminScanPage } from "./AdminScanPage";

/** What `startScan` and `getScanStatus` answer. */
type ScanStatus = components["schemas"]["ScanStatus"];

/** One library's counts in a finished scan's report. */
type LibraryScanSummary = components["schemas"]["LibraryScanSummary"];

/** One entry a finished scan could not place. */
type UnmatchedFile = components["schemas"]["UnmatchedFile"];

/** The admin token the operator types in most tests; a fixture, never a real one. */
const ADMIN_TOKEN = "secret-scan-admin-fixture";

/** The poll interval the page is given in these tests, in milliseconds. */
const POLL_MS = 250;

/** The poll interval the back-off tests give the page, in milliseconds: the default's value. */
const BACKOFF_POLL_MS = 1000;

/**
 * The wait before the next poll after the 1st to 5th consecutive failure,
 * for {@link BACKOFF_POLL_MS}: doubling from 2 s, the last capped at 30 s.
 */
const BACKOFF_DELAYS = [2000, 4000, 8000, 16000, 30000];

/** What the page says once it has given up on the server. */
const LOST =
  "Lost contact with the server. The scan may still be running; check again later.";

/** The message a refused admin token shows. */
const UNAUTHORIZED = "The admin token was not accepted.";

/** The message any other failure to start shows. */
const FAILED = "Could not reach the server. Try again.";

/** The scan as the 202 reports it: just started, nothing counted yet. */
const STARTED: ScanStatus = {
  state: "running",
  startedAt: "2026-12-13T19:00:00Z",
  finishedAt: null,
  currentLibraryId: "lib-1",
  filesSeen: 0,
  filesAdded: 0,
  filesUpdated: 0,
  filesRemoved: 0,
  unmatchedCount: 0,
  error: null,
};

/** The scan part-way through, as a poll reports it. */
const PROGRESS: ScanStatus = {
  ...STARTED,
  filesSeen: 900,
  filesAdded: 4,
  filesUpdated: 2,
  filesRemoved: 1,
  unmatchedCount: 3,
};

/** The two libraries a finished scan reports. */
const SUMMARIES: LibraryScanSummary[] = [
  {
    libraryId: "lib-1",
    name: "Movies",
    type: "movie",
    filesSeen: 412,
    filesAdded: 3,
    filesUpdated: 1,
    filesRemoved: 0,
  },
  {
    libraryId: "lib-2",
    name: "Series",
    type: "series",
    filesSeen: 1204,
    filesAdded: 0,
    filesUpdated: 2,
    filesRemoved: 5,
  },
];

/** The text of each {@link SUMMARIES} row. */
const SUMMARY_ROWS = [
  "Movies: 412 files, 3 added, 1 updated, 0 removed",
  "Series: 1204 files, 0 added, 2 updated, 5 removed",
];

/** The scan finished, as a poll reports it. */
const COMPLETED: ScanStatus = {
  state: "completed",
  startedAt: "2026-12-13T19:00:00Z",
  finishedAt: "2026-12-13T19:04:30Z",
  filesSeen: 1616,
  filesAdded: 3,
  filesUpdated: 3,
  filesRemoved: 5,
  unmatchedCount: 7,
  report: { libraries: SUMMARIES, unmatched: [], truncated: false },
  error: null,
};

/** When the server saw each {@link UNMATCHED_FILES} entry; never shown. */
const SEEN_AT = "2026-12-13T19:02:00Z";

/** Two entries a scan could not place: one in the Series library, one in none. */
const UNMATCHED_FILES: UnmatchedFile[] = [
  {
    path: "Show/Episode 01.mkv",
    reason: "no season folder above the file",
    libraryId: "lib-2",
    seenAt: SEEN_AT,
  },
  {
    path: "loose/clip.mkv",
    reason: "not a recognised title",
    seenAt: SEEN_AT,
  },
];

/** The scan finished with its unmatched list cut short, as a poll reports it. */
const COMPLETED_WITH_UNMATCHED: ScanStatus = {
  ...COMPLETED,
  report: { libraries: SUMMARIES, unmatched: UNMATCHED_FILES, truncated: true },
};

/** The server's reason a scan failed. */
const SCAN_ERROR = "library root unreachable: Series (2)";

/** The scan failed after reconciling the first library, as a poll reports it. */
const FAILED_SCAN: ScanStatus = {
  ...COMPLETED,
  state: "failed",
  report: { libraries: SUMMARIES.slice(0, 1), unmatched: [], truncated: false },
  error: SCAN_ERROR,
};

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works". Unmounting also clears any poll timer.
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

/** A fake client whose calls return promises the test settles. */
interface Fakes {
  /** The client handed to the page. */
  client: Pick<ApiClient, "startScan" | "getScanStatus">;
  /** The `startScan` mock. */
  startScan: ReturnType<typeof vi.fn<ApiClient["startScan"]>>;
  /** One deferred per `startScan` call, in call order. */
  starts: Deferred<ScanStatus>[];
  /** The `getScanStatus` mock. */
  getScanStatus: ReturnType<typeof vi.fn<ApiClient["getScanStatus"]>>;
  /** One deferred per `getScanStatus` call, in call order. */
  polls: Deferred<ScanStatus>[];
}

/**
 * Builds a {@link Fakes}. Each `startScan` and `getScanStatus` call records a
 * fresh deferred and returns its promise.
 *
 * @returns The fakes and their recorded deferreds.
 */
function fakes(): Fakes {
  const starts: Deferred<ScanStatus>[] = [];
  const polls: Deferred<ScanStatus>[] = [];
  const startScan = vi.fn<ApiClient["startScan"]>(() => {
    const next = deferred<ScanStatus>();
    starts.push(next);
    return next.promise;
  });
  const getScanStatus = vi.fn<ApiClient["getScanStatus"]>(() => {
    const next = deferred<ScanStatus>();
    polls.push(next);
    return next.promise;
  });
  return {
    client: { startScan, getScanStatus },
    startScan,
    starts,
    getScanStatus,
    polls,
  };
}

/** What {@link renderPage} returns. */
interface Rendered {
  /** The fakes the page was given. */
  fake: Fakes;
  /** The container the page was mounted into. */
  container: HTMLElement;
  /** Unmounts the page. */
  unmount: () => void;
}

/**
 * Renders the page over fresh fakes.
 *
 * @param pollMs - The poll interval to give it; {@link POLL_MS} by default,
 *   `null` to leave the page's own default. Not `undefined`, which a default
 *   parameter would replace with {@link POLL_MS}.
 * @returns The fakes, the container and `unmount`.
 */
function renderPage(pollMs: number | null = POLL_MS): Rendered {
  const fake = fakes();
  const { container, unmount } = render(
    pollMs === null ? (
      <AdminScanPage client={fake.client} />
    ) : (
      <AdminScanPage client={fake.client} pollMs={pollMs} />
    ),
  );
  return { fake, container, unmount };
}

/**
 * Returns the admin-token field by its label; a password input has no
 * `textbox` role.
 *
 * @returns The input labelled `Admin token`.
 */
function tokenField(): HTMLInputElement {
  return screen.getByLabelText<HTMLInputElement>("Admin token");
}

/**
 * Returns the submit button by its accessible name.
 *
 * @returns The button named `Rescan library`.
 */
function startButton(): HTMLButtonElement {
  return screen.getByRole<HTMLButtonElement>("button", {
    name: "Rescan library",
  });
}

/**
 * Types `token` and presses Rescan library.
 *
 * @param token - The admin token to type.
 */
function typeAndStart(token = ADMIN_TOKEN): void {
  fireEvent.change(tokenField(), { target: { value: token } });
  fireEvent.click(startButton());
}

/**
 * Types, presses Rescan library, and lets `startScan` answer 202 with
 * {@link STARTED}.
 *
 * @param fake - The page's fakes.
 */
async function start(fake: Fakes): Promise<void> {
  typeAndStart();
  await act(async () => {
    nth(fake.starts, 0).resolve(STARTED);
  });
}

/**
 * Runs the faked timers forward by `ms`, inside `act`.
 *
 * @param ms - How far to run them, in milliseconds.
 */
function advance(ms: number): void {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

/**
 * Answers the `index`th `getScanStatus` call with `status`, inside `act`.
 *
 * @param fake - The page's fakes.
 * @param index - Which call, zero-based.
 * @param status - The answer.
 */
async function answerPoll(
  fake: Fakes,
  index: number,
  status: ScanStatus,
): Promise<void> {
  await act(async () => {
    nth(fake.polls, index).resolve(status);
  });
}

/**
 * Rejects the `index`th `getScanStatus` call with `reason`, inside `act`.
 *
 * @param fake - The page's fakes.
 * @param index - Which call, zero-based.
 * @param reason - What it rejects with.
 */
async function failPoll(
  fake: Fakes,
  index: number,
  reason: unknown,
): Promise<void> {
  await act(async () => {
    nth(fake.polls, index).reject(reason);
  });
}

/**
 * The text of each direct item of the list named `Libraries`.
 *
 * @returns Each `li`'s `textContent`, in order.
 */
function libraryRows(): (string | null)[] {
  const list = screen.getByRole("list", { name: "Libraries" });
  return Array.from(list.children)
    .filter((child) => child.tagName === "LI")
    .map((item) => item.textContent);
}

/**
 * Fails the test if `secret` is held anywhere outside the page's own state: a
 * key or value in `localStorage` or `sessionStorage`, or the page's URL.
 *
 * @param secret - The admin token that must not leak.
 */
function expectNotPersisted(secret: string): void {
  for (const storage of [localStorage, sessionStorage]) {
    for (let i = 0; i < storage.length; i += 1) {
      const key = storage.key(i) ?? "";
      expect(key).not.toContain(secret);
      expect(storage.getItem(key) ?? "").not.toContain(secret);
    }
  }
  expect(location.href).not.toContain(secret);
}

/**
 * Spies on every `console` method a component might log through, silencing
 * them, and returns a check that no call carried a secret.
 *
 * @returns A function that fails the test if any recorded call's arguments,
 *   stringified, contain `secret`.
 */
function watchConsole(): (secret: string) => void {
  const spies = (["log", "info", "warn", "error", "debug"] as const).map(
    (method) => vi.spyOn(console, method).mockImplementation(() => undefined),
  );
  return (secret) => {
    for (const spy of spies) {
      for (const args of spy.mock.calls) {
        expect(args.map((arg) => String(arg)).join(" ")).not.toContain(secret);
      }
    }
  };
}

describe("AdminScanPage", () => {
  describe("starting", () => {
    it("starts with an empty token, Rescan library disabled, and sends nothing", () => {
      // Asserts: Admin token value; Rescan library disabled flag; startScan and getScanStatus call counts.
      const { fake } = renderPage();

      expect(tokenField().value).toBe("");
      expect(startButton().disabled).toBe(true);
      expect(fake.startScan).not.toHaveBeenCalled();
      expect(fake.getScanStatus).not.toHaveBeenCalled();
    });

    it("starts once with the token as typed, locking the button while it is in flight", () => {
      // Asserts: startScan call count and arguments; Rescan library disabled while starting; call count after a second click.
      const { fake } = renderPage();

      typeAndStart(` ${ADMIN_TOKEN} `);

      expect(fake.startScan).toHaveBeenCalledTimes(1);
      const [token, signal] = fake.startScan.mock.calls[0] ?? [];
      expect(token).toBe(` ${ADMIN_TOKEN} `);
      expect(signal).toBeInstanceOf(AbortSignal);
      expect(startButton().disabled).toBe(true);

      fireEvent.click(startButton());
      expect(fake.startScan).toHaveBeenCalledTimes(1);
    });

    it("shows the scan running with the counts the 202 carried, and no form", async () => {
      // Asserts: status textContent; absence of the Admin token field.
      const { fake } = renderPage();

      await start(fake);

      const status = screen.getByRole("status").textContent;
      expect(status).toContain("Scanning…");
      expect(status).toContain("Found 0 files, 0 added, 0 updated, 0 removed.");
      expect(screen.queryByLabelText("Admin token")).toBeNull();
    });

    it("treats a 409 scan_in_progress as a scan already running, and polls it", async () => {
      // Asserts: status textContent; absence of an alert; getScanStatus call count one pollMs later.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();

      typeAndStart();
      await act(async () => {
        nth(fake.starts, 0).reject(new ApiError(409, "scan_in_progress"));
      });

      expect(screen.getByRole("status").textContent).toContain("Scanning…");
      expect(screen.queryByRole("alert")).toBeNull();
      advance(POLL_MS);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
    });

    it.each([
      {
        label: "a 401",
        reason: new ApiError(401, "unauthorized"),
        shown: UNAUTHORIZED,
      },
      {
        label: "a 403",
        reason: new ApiError(403, "forbidden"),
        shown: UNAUTHORIZED,
      },
      {
        label: "a 400",
        reason: new ApiError(400, "invalid_request"),
        shown: FAILED,
      },
      { label: "a 500", reason: new ApiError(500, "internal"), shown: FAILED },
      {
        label: "a network TypeError",
        reason: new TypeError("Failed to fetch"),
        shown: FAILED,
      },
    ])(
      "says $shown after $label, keeping the token, enabling Rescan library again and polling nothing",
      async ({ reason, shown }) => {
        // Asserts: alert textContent; Admin token value; Rescan library disabled flag; getScanStatus call count after the timers run.
        vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
        const { fake } = renderPage();

        typeAndStart();
        await act(async () => {
          nth(fake.starts, 0).reject(reason);
        });

        expect(screen.getByRole("alert").textContent).toBe(shown);
        expect(tokenField().value).toBe(ADMIN_TOKEN);
        expect(startButton().disabled).toBe(false);
        advance(POLL_MS * 5);
        expect(fake.getScanStatus).not.toHaveBeenCalled();
      },
    );

    it("never shows an error's own message", async () => {
      // Asserts: alert textContent; document textContent lacks the TypeError's message.
      const { fake } = renderPage();

      typeAndStart();
      await act(async () => {
        nth(fake.starts, 0).reject(
          new TypeError("request failed: Bearer secret-scan-admin rejected"),
        );
      });

      expect(screen.getByRole("alert").textContent).toBe(FAILED);
      expect(document.body.textContent).not.toContain("Bearer secret-scan");
    });
  });

  describe("polling", () => {
    it("polls pollMs after each answer, with the token, one request at a time", async () => {
      // Asserts: getScanStatus call count around pollMs after the 202, its arguments, the count while unanswered, and around pollMs after the answer.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();
      await start(fake);

      advance(POLL_MS - 1);
      expect(fake.getScanStatus).not.toHaveBeenCalled();
      advance(1);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
      const [token, signal] = fake.getScanStatus.mock.calls[0] ?? [];
      expect(token).toBe(ADMIN_TOKEN);
      expect(signal).toBeInstanceOf(AbortSignal);

      advance(POLL_MS * 10);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);

      await answerPoll(fake, 0, PROGRESS);
      advance(POLL_MS - 1);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
      advance(1);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(2);
    });

    it("polls 1000 ms after the 202 when given no pollMs", async () => {
      // Asserts: getScanStatus call count at 999 ms and at 1000 ms.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage(null);
      await start(fake);

      advance(999);
      expect(fake.getScanStatus).not.toHaveBeenCalled();
      advance(1);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
    });

    it("updates the counts from a running answer", async () => {
      // Asserts: status textContent holds Scanning… and the new counts.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, PROGRESS);

      const status = screen.getByRole("status").textContent;
      expect(status).toContain("Scanning…");
      expect(status).toContain(
        "Found 900 files, 4 added, 2 updated, 1 removed.",
      );
    });

    it("stops polling and shows each library's counts and the unmatched total once the scan completes", async () => {
      // Asserts: the text Scan complete.; the Libraries items' text; the text Unmatched files: 7; getScanStatus call count after five more pollMs; timer count.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, COMPLETED);

      expect(screen.getByText("Scan complete.")).not.toBeNull();
      expect(libraryRows()).toEqual(SUMMARY_ROWS);
      expect(
        screen.getByText(byWholeText("Unmatched files: 7")),
      ).not.toBeNull();
      advance(POLL_MS * 5);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
      expect(vi.getTimerCount()).toBe(0);
    });

    it("lists the unmatched files a completed answer reports, with their library's name, and says the list was cut short", async () => {
      // Asserts: summary textContent; each Unmatched files item's isolates' text; seenAt absent from the list; the text Showing the first 2 of 7.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, COMPLETED_WITH_UNMATCHED);

      expect(container.querySelector("summary")?.textContent).toBe(
        "Show unmatched files",
      );
      // A closed details' content may count as hidden; that is not under test.
      const list = screen.getByRole("list", {
        name: "Unmatched files",
        hidden: true,
      });
      expect(
        Array.from(list.children)
          .filter((child): child is HTMLElement => child.tagName === "LI")
          .map((item) => isolatedTexts(item)),
      ).toEqual([
        ["Series", "Show/Episode 01.mkv", "no season folder above the file"],
        ["loose/clip.mkv", "not a recognised title"],
      ]);
      expect(list.textContent).not.toContain(SEEN_AT);
      expect(
        screen.getByText(byWholeText("Showing the first 2 of 7.")),
      ).not.toBeNull();
    });

    it("shows no unmatched files disclosure when a completed answer carries no report", async () => {
      // Asserts: count of details elements; the text Unmatched files: 3.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, {
        state: "completed",
        startedAt: COMPLETED.startedAt,
        finishedAt: COMPLETED.finishedAt,
        unmatchedCount: 3,
        error: null,
      });

      expect(container.querySelectorAll("details").length).toBe(0);
      expect(
        screen.getByText(byWholeText("Unmatched files: 3")),
      ).not.toBeNull();
    });

    it("says nothing about truncation when a completed answer's report was not truncated", async () => {
      // Asserts: count of details elements; the container's textContent holds no Showing the first.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, {
        ...COMPLETED_WITH_UNMATCHED,
        report: {
          libraries: SUMMARIES,
          unmatched: UNMATCHED_FILES,
          truncated: false,
        },
      });

      expect(container.querySelectorAll("details").length).toBe(1);
      expect(container.textContent).not.toContain("Showing the first");
    });

    it("stops polling and shows the server's reason and what was reconciled once the scan fails", async () => {
      // Asserts: the text Scan failed.; the isolates' text; the Libraries items' text; getScanStatus call count after five more pollMs.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, FAILED_SCAN);

      expect(screen.getByText("Scan failed.")).not.toBeNull();
      expect(isolatedTexts(container)).toContain(SCAN_ERROR);
      expect(libraryRows()).toEqual(SUMMARY_ROWS.slice(0, 1));
      advance(POLL_MS * 5);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
    });

    it("says only Scan failed. when the failed answer carries no reason and no report", async () => {
      // Asserts: the text Scan failed.; the isolates' text (none); absence of the Libraries list.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, container } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, {
        state: "failed",
        startedAt: FAILED_SCAN.startedAt,
        finishedAt: FAILED_SCAN.finishedAt,
        error: null,
      });

      expect(screen.getByText("Scan failed.")).not.toBeNull();
      expect(isolatedTexts(container)).toEqual([]);
      expect(screen.queryByRole("list", { name: "Libraries" })).toBeNull();
    });

    it("ends at Scan failed. and stops polling when a poll answers idle, the run lost to a server restart", async () => {
      // Asserts: the text Scan failed.; the Done button; getScanStatus call count after five more pollMs; timer count.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();
      await start(fake);
      advance(POLL_MS);

      await answerPoll(fake, 0, { state: "idle" });

      expect(screen.getByText("Scan failed.")).not.toBeNull();
      expect(screen.getByRole("button", { name: "Done" })).not.toBeNull();
      advance(POLL_MS * 5);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
      expect(vi.getTimerCount()).toBe(0);
    });

    it.each([
      {
        label: "a network TypeError",
        reason: new TypeError("Failed to fetch"),
      },
      { label: "a 500", reason: new ApiError(500, "internal") },
      { label: "a 502", reason: new ApiError(502, "unknown") },
    ])(
      "keeps polling after $label, as a passing failure",
      async ({ reason }) => {
        // Asserts: status textContent; absence of an alert; getScanStatus call count 1 ms before and at 2 × pollMs later.
        vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
        const { fake } = renderPage();
        await start(fake);
        advance(POLL_MS);

        await failPoll(fake, 0, reason);

        expect(screen.getByRole("status").textContent).toContain("Scanning…");
        expect(screen.queryByRole("alert")).toBeNull();
        advance(2 * POLL_MS - 1);
        expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
        advance(1);
        expect(fake.getScanStatus).toHaveBeenCalledTimes(2);
      },
    );

    it("backs off after each consecutive failed poll: 2 s, 4 s, 8 s, 16 s, then 30 s", async () => {
      // Asserts: getScanStatus call count 1 ms before and at each back-off delay after each failure.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage(BACKOFF_POLL_MS);
      await start(fake);
      advance(BACKOFF_POLL_MS);

      for (const [index, delay] of BACKOFF_DELAYS.entries()) {
        await failPoll(fake, index, new TypeError("Failed to fetch"));
        advance(delay - 1);
        expect(fake.getScanStatus, `before ${delay} ms`).toHaveBeenCalledTimes(
          index + 1,
        );
        advance(1);
        expect(fake.getScanStatus, `at ${delay} ms`).toHaveBeenCalledTimes(
          index + 2,
        );
      }
    });

    it("goes back to pollMs after a running answer, and doubles from 2 × pollMs again on the next failure", async () => {
      // Asserts: getScanStatus call count around pollMs after the running answer, around each back-off delay after five more failures; absence of the lost-contact text.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage(BACKOFF_POLL_MS);
      await start(fake);
      advance(BACKOFF_POLL_MS);
      await failPoll(fake, 0, new ApiError(503, "unavailable"));
      advance(2 * BACKOFF_POLL_MS);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(2);

      await answerPoll(fake, 1, PROGRESS);
      advance(BACKOFF_POLL_MS - 1);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(2);
      advance(1);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(3);

      // Five failures after the reset: the back-off starts over at 2 s, and
      // the failure before the reset does not count toward losing contact.
      for (const [step, delay] of BACKOFF_DELAYS.entries()) {
        const index = step + 2;
        await failPoll(fake, index, new ApiError(503, "unavailable"));
        advance(delay - 1);
        expect(fake.getScanStatus, `before ${delay} ms`).toHaveBeenCalledTimes(
          index + 1,
        );
        advance(1);
        expect(fake.getScanStatus, `at ${delay} ms`).toHaveBeenCalledTimes(
          index + 2,
        );
      }
      expect(screen.queryByText(LOST)).toBeNull();
    });

    it("stops polling and says contact was lost after six consecutive failed polls", async () => {
      // Asserts: the lost-contact text; the Done button; absence of the status role; getScanStatus call count after the timers run on; timer count.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage(BACKOFF_POLL_MS);
      await start(fake);
      advance(BACKOFF_POLL_MS);
      for (const [index, delay] of BACKOFF_DELAYS.entries()) {
        await failPoll(fake, index, new TypeError("Failed to fetch"));
        advance(delay);
      }

      await failPoll(fake, 5, new TypeError("Failed to fetch"));

      expect(screen.getByText(LOST)).not.toBeNull();
      expect(screen.getByRole("button", { name: "Done" })).not.toBeNull();
      expect(screen.queryByRole("status")).toBeNull();
      advance(30000 * 10);
      expect(fake.getScanStatus).toHaveBeenCalledTimes(6);
      expect(vi.getTimerCount()).toBe(0);
    });

    it.each([
      { label: "a 401", reason: new ApiError(401, "unauthorized") },
      { label: "a 403", reason: new ApiError(403, "forbidden") },
    ])(
      "returns to the form with the token refused after $label while polling, and stops",
      async ({ reason }) => {
        // Asserts: alert textContent; Admin token value; getScanStatus call count after five more pollMs.
        vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
        const { fake } = renderPage();
        await start(fake);
        advance(POLL_MS);

        await failPoll(fake, 0, reason);

        expect(screen.getByRole("alert").textContent).toBe(UNAUTHORIZED);
        expect(tokenField().value).toBe(ADMIN_TOKEN);
        advance(POLL_MS * 5);
        expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
      },
    );
  });

  describe("done", () => {
    it("returns to an empty form and forgets the admin token", async () => {
      // Asserts: absence of Scan complete. and of an alert; Admin token value; Rescan library disabled until retyped; startScan call count and token after a second start.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();
      await start(fake);
      advance(POLL_MS);
      await answerPoll(fake, 0, COMPLETED);

      fireEvent.click(screen.getByRole("button", { name: "Done" }));

      expect(screen.queryByText("Scan complete.")).toBeNull();
      expect(screen.queryByRole("alert")).toBeNull();
      expect(tokenField().value).toBe("");
      expect(startButton().disabled).toBe(true);

      fireEvent.click(startButton());
      expect(fake.startScan).toHaveBeenCalledTimes(1);

      typeAndStart("admin-retyped");
      expect(fake.startScan).toHaveBeenCalledTimes(2);
      expect(fake.startScan.mock.calls[1]?.[0]).toBe("admin-retyped");
    });

    it("returns to an empty form from lost contact", async () => {
      // Asserts: absence of the lost-contact text; Admin token value; Rescan library disabled flag.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage(BACKOFF_POLL_MS);
      await start(fake);
      advance(BACKOFF_POLL_MS);
      for (const [index, delay] of BACKOFF_DELAYS.entries()) {
        await failPoll(fake, index, new TypeError("Failed to fetch"));
        advance(delay);
      }
      await failPoll(fake, 5, new TypeError("Failed to fetch"));

      fireEvent.click(screen.getByRole("button", { name: "Done" }));

      expect(screen.queryByText(LOST)).toBeNull();
      expect(tokenField().value).toBe("");
      expect(startButton().disabled).toBe(true);
    });
  });

  describe("focus", () => {
    it("moves the focus to the status once the scan starts, to Scan complete. when it ends, and to the token field after Done", async () => {
      // Asserts: document.activeElement after the 202, after the completed answer, and after Done.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake } = renderPage();

      await start(fake);
      expect(document.activeElement).toBe(screen.getByRole("status"));

      advance(POLL_MS);
      await answerPoll(fake, 0, COMPLETED);
      expect(document.activeElement).toBe(screen.getByText("Scan complete."));

      fireEvent.click(screen.getByRole("button", { name: "Done" }));
      expect(document.activeElement).toBe(tokenField());
    });
  });

  describe("unmount", () => {
    it("aborts startScan on unmount and ignores its late answer", async () => {
      // Asserts: aborted flag of startScan's signal; console.error call count after the late answer.
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, unmount } = renderPage();
      typeAndStart();
      const signal = fake.startScan.mock.calls[0]?.[1];

      unmount();
      await act(async () => {
        nth(fake.starts, 0).resolve(STARTED);
      });

      expect(signal?.aborted).toBe(true);
      expect(consoleError).not.toHaveBeenCalled();
    });

    it("aborts a poll in flight on unmount, ignores its late answer and polls no more", async () => {
      // Asserts: aborted flag of getScanStatus's signal; console.error call count; getScanStatus call count after the timers run on.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const consoleError = vi
        .spyOn(console, "error")
        .mockImplementation(() => undefined);
      const { fake, unmount } = renderPage();
      await start(fake);
      advance(POLL_MS);
      const signal = fake.getScanStatus.mock.calls[0]?.[1];

      unmount();
      await answerPoll(fake, 0, PROGRESS);
      advance(POLL_MS * 5);

      expect(signal?.aborted).toBe(true);
      expect(consoleError).not.toHaveBeenCalled();
      expect(fake.getScanStatus).toHaveBeenCalledTimes(1);
    });

    it("clears the poll timer on unmount between polls", async () => {
      // Asserts: vi.getTimerCount() after unmount; getScanStatus call count after the timers run on.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const { fake, unmount } = renderPage();
      await start(fake);

      unmount();

      expect(vi.getTimerCount()).toBe(0);
      advance(POLL_MS * 5);
      expect(fake.getScanStatus).not.toHaveBeenCalled();
    });
  });

  describe("the admin token stays in the component", () => {
    it("keeps the token out of the URL, web storage, the console and the page through typing, starting, polling and completing", async () => {
      // Asserts: the token absent from location.href, any web storage key or value, any console call, and document.body.innerHTML after each step.
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const noSecretLogged = watchConsole();
      const { fake } = renderPage();

      fireEvent.change(tokenField(), { target: { value: ADMIN_TOKEN } });
      expectNotPersisted(ADMIN_TOKEN);
      expect(document.body.innerHTML).not.toContain(ADMIN_TOKEN);

      fireEvent.click(startButton());
      await act(async () => {
        nth(fake.starts, 0).resolve(STARTED);
      });
      expectNotPersisted(ADMIN_TOKEN);
      expect(document.body.innerHTML).not.toContain(ADMIN_TOKEN);

      advance(POLL_MS);
      await answerPoll(fake, 0, PROGRESS);
      advance(POLL_MS);
      await answerPoll(fake, 1, COMPLETED);
      expectNotPersisted(ADMIN_TOKEN);
      expect(document.body.innerHTML).not.toContain(ADMIN_TOKEN);

      noSecretLogged(ADMIN_TOKEN);
    });

    it("keeps the token out of the URL, web storage and the console after a refusal", async () => {
      // Asserts: the token absent from location.href, any web storage key or value, and any console call.
      const noSecretLogged = watchConsole();
      const { fake } = renderPage();

      typeAndStart();
      await act(async () => {
        nth(fake.starts, 0).reject(new ApiError(401, "unauthorized"));
      });

      expect(screen.getByRole("alert").textContent).toBe(UNAUTHORIZED);
      expectNotPersisted(ADMIN_TOKEN);
      noSecretLogged(ADMIN_TOKEN);
    });
  });
});
