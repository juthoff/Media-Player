/**
 * Storybook stories for {@link AdminPairingView}, one per state of the
 * operator's pairing screen: the form ready to issue, issuing, its three
 * errors, the issued code (with a left-to-right and a right-to-left name),
 * and both Copy outcomes.
 *
 * The view is stateless, so every story is a fixture state; typing and the
 * buttons log actions but change nothing, and nothing is stored or fetched.
 * The admin token and code are made-up fixtures. `AdminPairingView.stories.test.tsx`
 * renders each story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> AdminPairingView / Issued
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import type { ReactElement } from "react";
import { fn } from "storybook/test";

import {
  AdminPairingView,
  type AdminPairingViewState,
} from "./AdminPairingView";

/**
 * The page the card sits on, as `App` draws it; the app name is a paragraph
 * here, so a story adds no heading of its own.
 *
 * @param Story - The story being decorated.
 * @returns The story on the page.
 */
function AuthPage(Story: () => ReactElement): ReactElement {
  return (
    <div className="auth-page">
      <p className="auth-page__brand">Media Player</p>
      <Story />
    </div>
  );
}

/** The form, filled in and ready to issue. */
const FORM = {
  status: "form",
  adminToken: "fixture-admin-token",
  deviceName: "Kitchen iPad",
  issuing: false,
} as const satisfies AdminPairingViewState;

/** An issued code; an obvious fixture, never a real one. */
const ISSUED = {
  status: "issued",
  deviceCode: "FAKEfixtureCode0000000xyz",
  expiresAt: "2026-08-16T20:20:00Z",
  deviceName: "Kitchen iPad",
  copy: "idle",
} as const satisfies AdminPairingViewState;

/** Shared meta: every story renders {@link AdminPairingView} with its own state. */
const meta = {
  title: "AdminPairingView",
  component: AdminPairingView,
  decorators: [AuthPage],
  parameters: { layout: "fullscreen" },
  args: {
    state: FORM,
    onAdminTokenChange: fn(),
    onDeviceNameChange: fn(),
    onIssue: fn(),
    onCopy: fn(),
    onDone: fn(),
  },
} satisfies Meta<typeof AdminPairingView>;

export default meta;

/** A story of {@link AdminPairingView}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** Both fields filled in: Issue code is enabled. */
export const Form: Story = {};

/** `issuePairing` in flight: the fields are read-only and the button disabled. */
export const Issuing: Story = { args: { state: { ...FORM, issuing: true } } };

/** The server refused the admin token. */
export const Unauthorized: Story = {
  args: { state: { ...FORM, error: "unauthorized" } },
};

/** Issuing failed for another reason. */
export const Failed: Story = { args: { state: { ...FORM, error: "failed" } } };

/** A code ran out before the operator was done with it. */
export const Expired: Story = {
  args: { state: { ...FORM, error: "expired" } },
};

/** The code in groups of four, its expiry, Copy and Done. */
export const Issued: Story = { args: { state: ISSUED } };

/** A Hebrew device name, isolated so the sentence around it keeps its order. */
export const IssuedRtlName: Story = {
  args: { state: { ...ISSUED, deviceName: "מטבח iPad" } },
};

/** The code was copied to the clipboard. */
export const Copied: Story = { args: { state: { ...ISSUED, copy: "copied" } } };

/** The clipboard was refused or is missing, as on a plain-HTTP LAN page. */
export const CopyFailed: Story = {
  args: { state: { ...ISSUED, copy: "failed" } },
};
