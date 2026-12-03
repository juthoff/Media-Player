/**
 * Storybook stories for {@link PairingView}, one per state the pairing screen
 * shows: naming the device, starting, waiting for approval (with a
 * left-to-right and a right-to-left name), the four end states, and paired.
 *
 * The view is stateless, so every story is a fixture state; typing and the
 * buttons log actions but change nothing, and nothing is stored or fetched.
 * The user code is a made-up fixture. `PairingView.stories.test.tsx` renders
 * each story under Vitest.
 *
 * @example
 * ```sh
 * npm -w web run storybook   # http://127.0.0.1:6006 -> PairingView / Waiting
 * ```
 */
import type { Meta, StoryObj } from "@storybook/react-vite";
import { fn } from "storybook/test";

import { PairingView } from "./PairingView";

/** Shared meta: every story renders {@link PairingView} with its own state. */
const meta = {
  title: "PairingView",
  component: PairingView,
  args: {
    state: {
      status: "naming",
      deviceName: "Living room iPad",
      starting: false,
    },
    onDeviceNameChange: fn(),
    onPair: fn(),
    onStartOver: fn(),
  },
} satisfies Meta<typeof PairingView>;

export default meta;

/** A story of {@link PairingView}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The name field, prefilled with a guess, and the button to pair. */
export const Naming: Story = {};

/** `startPairing` in flight: the button is disabled. */
export const Starting: Story = {
  args: {
    state: { status: "naming", deviceName: "Living room iPad", starting: true },
  },
};

/** The user code to approve, with the device's name beside it. */
export const Waiting: Story = {
  args: {
    state: {
      status: "waiting",
      deviceName: "Living room iPad",
      userCode: "ABCD-1234",
    },
  },
};

/** A Hebrew device name: isolated, so the sentence around it keeps its order. */
export const WaitingRtlName: Story = {
  args: {
    state: {
      status: "waiting",
      deviceName: "סלון iPad",
      userCode: "WXYZ-5678",
    },
  },
};

/** The code was refused, or is unknown or already claimed. */
export const Refused: Story = { args: { state: { status: "refused" } } };

/** The attempt ran out before anyone approved it. */
export const Expired: Story = { args: { state: { status: "expired" } } };

/** The server kept failing, and the poll gave up. */
export const GaveUp: Story = { args: { state: { status: "gave-up" } } };

/** Pairing could not start, and the server named no wait. */
export const Failed: Story = { args: { state: { status: "failed" } } };

/** Pairing could not start because of the rate limit, with the server's wait. */
export const FailedRetryAfter: Story = {
  args: { state: { status: "failed", retryAfterSeconds: 30 } },
};

/** The device token is stored. */
export const Paired: Story = { args: { state: { status: "paired" } } };
