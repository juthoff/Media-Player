/**
 * Storybook stories for {@link AdminScanView}, one per state of the
 * operator's rescan screen (#11): the form ready to start, starting, its two
 * errors, a scan running with and without counts, a completed scan (with a
 * left-to-right and a right-to-left library name, with its unmatched files
 * listed, and with that list truncated), and a failed one with and without
 * the server's reason.
 *
 * The view is stateless, so every story is a fixture state; typing and the
 * buttons log actions but change nothing, and nothing is stored or fetched.
 * The admin token is a made-up fixture. `AdminScanView.stories.test.tsx`
 * renders each story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> AdminScanView / Completed
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import type { ReactElement } from "react";
import { fn } from "storybook/test";

import { AuthPage } from "../ui/AuthPage";
import {
  type AdminScanViewState,
  AdminScanView,
  type LibraryCounts,
  type UnmatchedEntry,
} from "./AdminScanView";

/**
 * The page the card sits on, as `App` draws it, bare: a story adds no
 * landmark and no heading of its own.
 *
 * @param Story - The story being decorated.
 * @returns The story on the page.
 */
function OnAuthPage(Story: () => ReactElement): ReactElement {
  return (
    <AuthPage bare>
      <Story />
    </AuthPage>
  );
}

/** The form, filled in and ready to start. */
const FORM = {
  status: "form",
  adminToken: "fixture-admin-token",
  starting: false,
} as const satisfies AdminScanViewState;

/** The first library's counts. */
const MOVIES: LibraryCounts = {
  libraryId: "lib-1",
  name: "Movies",
  filesSeen: 412,
  filesAdded: 3,
  filesUpdated: 1,
  filesRemoved: 0,
};

/** Two libraries' counts, as a finished scan reports them. */
const LIBRARIES: LibraryCounts[] = [
  MOVIES,
  {
    libraryId: "lib-2",
    name: "Series",
    filesSeen: 1204,
    filesAdded: 0,
    filesUpdated: 2,
    filesRemoved: 5,
  },
];

/** Shared meta: every story renders {@link AdminScanView} with its own state. */
const meta = {
  title: "AdminScanView",
  component: AdminScanView,
  decorators: [OnAuthPage],
  parameters: { layout: "fullscreen" },
  args: {
    state: FORM,
    onAdminTokenChange: fn(),
    onStart: fn(),
    onDone: fn(),
  },
} satisfies Meta<typeof AdminScanView>;

export default meta;

/** A story of {@link AdminScanView}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The token filled in: Rescan library is enabled. */
export const Form: Story = {};

/** `startScan` in flight: the field is read-only and the button disabled. */
export const Starting: Story = { args: { state: { ...FORM, starting: true } } };

/** The server refused the admin token. */
export const Unauthorized: Story = {
  args: { state: { ...FORM, error: "unauthorized" } },
};

/** Starting failed for another reason. */
export const Unreachable: Story = {
  args: { state: { ...FORM, error: "failed" } },
};

/** The scan has started and the server has reported no counts yet. */
export const RunningWithoutCounts: Story = {
  args: { state: { status: "running" } },
};

/** The scan is running, with the counts so far. */
export const Running: Story = {
  args: {
    state: {
      status: "running",
      filesSeen: 1616,
      filesAdded: 3,
      filesUpdated: 3,
      filesRemoved: 5,
    },
  },
};

/** The scan finished: each library's counts and the unmatched total. */
export const Completed: Story = {
  args: {
    state: {
      status: "completed",
      libraries: LIBRARIES,
      unmatchedCount: 2,
      unmatched: [],
      unmatchedTruncated: false,
    },
  },
};

/** A Hebrew library name, isolated so the counts after it keep their order. */
export const CompletedRtlName: Story = {
  args: {
    state: {
      status: "completed",
      libraries: [{ ...MOVIES, name: "סרטים" }],
      unmatchedCount: 0,
      unmatched: [],
      unmatchedTruncated: false,
    },
  },
};

/**
 * Three entries a scan could not place, each with a reason text the server
 * really sends, so each shows its "How to fix" hint: an episode in the Series
 * library with no season folder, a whole-root condition with no path (the
 * walk stopping early), and an episode the library plays withheld beside a
 * lookalike, its path holding markup that must show literally.
 */
const UNMATCHED: UnmatchedEntry[] = [
  {
    path: "Show/Episode 01.mkv",
    reason: "no season folder above the file",
    libraryId: "lib-2",
  },
  {
    path: "",
    reason:
      "the scan stopped early because this library holds more files than one scan will process",
    libraryId: "lib-1",
  },
  {
    path: "Show/Season 01/01 - <b>x</b>.mkv",
    reason:
      "more than one file in this season claims this episode number, and at least two of their names look the same or differ only by extension, leading zeros or punctuation around the title, or one of their titles mixes writing systems not normally used together; this file is one the library currently plays",
    libraryId: "lib-2",
  },
];

/** The scan finished with files it could not place, listed in a closed disclosure. */
export const CompletedWithUnmatched: Story = {
  args: {
    state: {
      status: "completed",
      libraries: LIBRARIES,
      unmatchedCount: UNMATCHED.length,
      unmatched: UNMATCHED,
      unmatchedTruncated: false,
    },
  },
};

/** The server cut the unmatched list short: it shows the first of many more. */
export const CompletedTruncated: Story = {
  args: {
    state: {
      status: "completed",
      libraries: LIBRARIES,
      unmatchedCount: 640,
      unmatched: UNMATCHED,
      unmatchedTruncated: true,
    },
  },
};

/** The scan failed: the server's reason and the library it did reconcile. */
export const ScanFailed: Story = {
  args: {
    state: {
      status: "failed",
      error: "library root unreachable: Series",
      libraries: [MOVIES],
    },
  },
};

/** The scan failed with no reason given and nothing reconciled. */
export const ScanFailedWithoutReason: Story = {
  args: { state: { status: "failed", error: null, libraries: [] } },
};

/** The server stayed unreachable through several polls, so the page stopped asking (#27). */
export const Lost: Story = { args: { state: { status: "lost" } } };
