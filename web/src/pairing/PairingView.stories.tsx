/**
 * Storybook stories for {@link PairingView}, one per state the pairing screen
 * shows: naming the device, starting, a code from an administrator (typed,
 * being checked, rejected, rate limited with a wait), a press refused because another view of the tab
 * is already pairing, waiting for approval (with a
 * left-to-right and a right-to-left name), the five end states, paired, and
 * naming with the Add to Home Screen hint Safari shows outside a Home Screen
 * web app.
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
import type { ReactElement } from "react";
import { fn } from "storybook/test";

import { AuthPage } from "../ui/AuthPage";
import { PairingView, type PairingViewState } from "./PairingView";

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

/** The naming state every naming story starts from: a guessed name, no code. */
const NAMING = {
  status: "naming",
  deviceName: "Living room iPad",
  starting: false,
  issuedCode: "",
  claiming: false,
} as const satisfies PairingViewState;

/** A made-up issued code for the code stories; never a real one. */
const FIXTURE_CODE = "dc-fixture-7Kq2";

/** Shared meta: every story renders {@link PairingView} with its own state. */
const meta = {
  title: "PairingView",
  component: PairingView,
  decorators: [OnAuthPage],
  parameters: { layout: "fullscreen" },
  args: {
    state: NAMING,
    onDeviceNameChange: fn(),
    onPair: fn(),
    onStartOver: fn(),
    onIssuedCodeChange: fn(),
    onClaimCode: fn(),
  },
} satisfies Meta<typeof PairingView>;

export default meta;

/** A story of {@link PairingView}, typed against {@link meta}. */
type Story = StoryObj<typeof meta>;

/** The name field, prefilled with a guess, and the button to pair. */
export const Naming: Story = {};

/** `startPairing` in flight: the button is disabled. */
export const Starting: Story = {
  args: { state: { ...NAMING, starting: true } },
};

/**
 * Naming in Safari outside a Home Screen web app (#1298): the card ends with
 * the suggestion to add Media Player to the Home Screen, so the pairing
 * survives Safari's seven-day storage cleanup.
 */
export const HomeScreenHint: Story = {
  args: { homeScreenHint: true },
};

/** A code from an administrator typed in, ready to use. */
export const HaveACode: Story = {
  args: { state: { ...NAMING, issuedCode: FIXTURE_CODE } },
};

/** `claimPairing` checking the code: both buttons are disabled. */
export const Claiming: Story = {
  args: { state: { ...NAMING, issuedCode: FIXTURE_CODE, claiming: true } },
};

/** The server did not accept the code, which stays in the field. */
export const CodeRejected: Story = {
  args: {
    state: { ...NAMING, issuedCode: FIXTURE_CODE, codeError: "rejected" },
  },
};

/**
 * Checking the code hit the rate limit, and the server named its wait
 * (#1289); the code stays in the field to be used once the wait is over.
 */
export const CodeRetryAfter: Story = {
  args: {
    state: {
      ...NAMING,
      issuedCode: FIXTURE_CODE,
      codeError: "failed",
      codeRetryAfterSeconds: 30,
    },
  },
};

/**
 * A press refused because another view of this tab is already pairing
 * (#1287): the form stays usable for a press once that attempt has ended.
 */
export const AlreadyRunning: Story = {
  args: { state: { ...NAMING, alreadyRunning: true } },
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

/** The server issued a token, but this browser would not store it. */
export const Unsaved: Story = { args: { state: { status: "unsaved" } } };

/** The device token is stored. */
export const Paired: Story = { args: { state: { status: "paired" } } };
