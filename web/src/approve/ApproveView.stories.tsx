/**
 * Storybook stories for {@link ApproveView}, one per state of the approval
 * page in the Home Assistant sidebar (#5): the empty and filled entry, the
 * lookup in flight, each of its errors, the confirmation (with a
 * left-to-right and a right-to-left name, and while approving), and the
 * approved result.
 *
 * The view is stateless, so every story is a fixture state; typing and the
 * buttons log actions but change nothing, and nothing is stored or fetched.
 * The user code and device names are made-up fixtures.
 * `ApproveView.stories.test.tsx` renders each story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> ApproveView / Confirm
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import type { ReactElement } from "react";
import { fn } from "storybook/test";

import { AuthPage } from "../ui/AuthPage";
import { ApproveView, type ApproveViewState } from "./ApproveView";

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

/** The entry, a fixture code typed and ready to look up. */
const ENTRY = {
  status: "entry",
  userCode: "FAKE-0000",
  busy: false,
} as const satisfies ApproveViewState;

/** The confirmation for a fixture device. */
const CONFIRM = {
  status: "confirm",
  userCode: "FAKE-0000",
  deviceName: "Bedroom TV",
  expiresAt: "2026-12-13T12:10:00Z",
  busy: false,
} as const satisfies ApproveViewState;

/** Shared meta: every story renders {@link ApproveView} with its own state. */
const meta = {
  title: "ApproveView",
  component: ApproveView,
  decorators: [OnAuthPage],
  parameters: { layout: "fullscreen" },
  args: {
    state: ENTRY,
    onUserCodeChange: fn(),
    onContinue: fn(),
    onApprove: fn(),
    onCancel: fn(),
    onDone: fn(),
  },
} satisfies Meta<typeof ApproveView>;

export default meta;

/** A story of {@link ApproveView}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** Nothing typed yet: Continue is disabled. */
export const Empty: Story = {
  args: { state: { ...ENTRY, userCode: "" } },
};

/** A code typed: Continue is enabled. */
export const Entry: Story = {};

/** `previewPairing` in flight: Continue is disabled. */
export const Checking: Story = { args: { state: { ...ENTRY, busy: true } } };

/** The server refused the code as malformed (400). */
export const Invalid: Story = {
  args: { state: { ...ENTRY, error: "invalid" } },
};

/** No device is waiting under the code, or it expired. */
export const Unknown: Story = {
  args: { state: { ...ENTRY, error: "unknown" } },
};

/** The code was already used, or matches more than one waiting device. */
export const Already: Story = {
  args: { state: { ...ENTRY, error: "already" } },
};

/** Too many attempts, with the server's wait. */
export const RateLimited: Story = {
  args: {
    state: { ...ENTRY, error: "rateLimited", retryAfterSeconds: 30 },
  },
};

/** The server did not accept the Home Assistant identity. */
export const NotAllowed: Story = {
  args: { state: { ...ENTRY, error: "notAllowed" } },
};

/** The server does not answer under the address the page was reached by (421). */
export const Misdirected: Story = {
  args: { state: { ...ENTRY, error: "misdirected" } },
};

/** Anything else went wrong. */
export const Failed: Story = {
  args: { state: { ...ENTRY, error: "failed" } },
};

/** The device the code names, its expiry, Approve and Cancel. */
export const Confirm: Story = { args: { state: CONFIRM } };

/** An approval hit the rate limit: the confirmation stays, Approve ready again. */
export const ConfirmRateLimited: Story = {
  args: {
    state: { ...CONFIRM, error: "rateLimited", retryAfterSeconds: 30 },
  },
};

/** A Hebrew device name, isolated so the question around it keeps its order. */
export const ConfirmRtlName: Story = {
  args: { state: { ...CONFIRM, deviceName: "חדר שינה TV" } },
};

/** `approvePairing` in flight: Approve is disabled. */
export const Approving: Story = {
  args: { state: { ...CONFIRM, busy: true } },
};

/** The device is approved and will connect. */
export const Approved: Story = {
  args: { state: { status: "approved", deviceName: "Bedroom TV" } },
};
