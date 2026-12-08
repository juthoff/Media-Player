/// <reference types="vite/client" />
/**
 * The scripted form of `deploy/README.md`'s "Playing a title from a browser"
 * walkthrough (#902): against the development container that
 * `tools/playback-check.sh` starts, wait for the startup scan, pair a device
 * with the admin token, find the generated clip's id, and assert that headless
 * Google Chrome plays `#/play/movie/<id>` — its `<video>` element's
 * `currentTime` advances.
 *
 * Chrome rather than Playwright's bundled Chromium: the server direct-plays
 * only H.264 with AAC (`server/internal/media/verdict.go`), and the bundled
 * Chromium carries neither decoder.
 *
 * Scenarios:
 *  1. The clip plays — checks: the scan completes, an issued pairing claims
 *     to a token, the movie list names the clip, and the page's `<video>`
 *     reaches {@link PLAYED_SECONDS}.
 *
 * Reads `MEDIAPLAYER_URL` (the server's origin) and `MEDIAPLAYER_ADMIN_TOKEN`
 * from the environment; neither token nor stream URL is ever printed.
 */
import type { components, paths } from "@media-player/api-client";
import { chromium, type Browser } from "playwright";
import { afterAll, beforeAll, expect, test } from "vitest";

import { createApiClient, type ApiClient } from "../src/api/client";
import { DEVICE_TOKEN_KEY } from "../src/api/deviceToken";

/** The `getScanStatus` route; checked against the contract's `paths` so a rename fails `tsc`. */
const SCAN_STATUS_PATH = "/api/v1/admin/scan/status" satisfies keyof paths;

/** How long the startup scan, including the server coming up, may take. */
const SCAN_DEADLINE_MS = 60_000;

/** The wait between two scan-status polls. */
const POLL_INTERVAL_MS = 500;

/** How long one request to the server may take before it is abandoned. */
const REQUEST_TIMEOUT_MS = 10_000;

/** How far into the clip playback must get to count as playing; below the script's 10-second `-t`. */
const PLAYED_SECONDS = 1;

/** How long the page has to load, fetch its stream URL and play that far. */
const PLAY_DEADLINE_MS = 30_000;

/** The title `tools/playback-check.sh` names its generated clip after. */
const CLIP_TITLE = "Playback Check";

/**
 * Reads one required environment variable.
 *
 * @param name - The variable's name.
 * @returns Its value.
 * @throws {Error} When it is unset or empty; the message names it, never a value.
 */
function requiredEnv(name: string): string {
  // Vitest backs import.meta.env with process.env, so unprefixed names are visible here (Vite proper
  // exposes only VITE_*); process.env itself would need Node types web/tsconfig.json does not load.
  const value: unknown = import.meta.env[name];
  if (typeof value !== "string" || value === "") {
    throw new Error(`${name} is not set; run this through make test-playback`);
  }
  return value;
}

/** The server's origin, e.g. `http://127.0.0.1:8080`. */
const origin = requiredEnv("MEDIAPLAYER_URL");

/** The admin token the container was started with. Never printed. */
const adminToken = requiredEnv("MEDIAPLAYER_ADMIN_TOKEN");

/**
 * Reads the scan status with the admin token. `getScanStatus` is an admin
 * operation the web client never calls, so its API client has no method for
 * it; this is the one request here that is written out by hand.
 *
 * @returns The decoded status; not validated beyond its contract type.
 * @throws {Error} On a non-2xx answer, naming the path and status only.
 */
async function scanStatus(): Promise<components["schemas"]["ScanStatus"]> {
  const response = await fetch(origin + SCAN_STATUS_PATH, {
    // A server that accepts the connection and never answers must not stall the poll past its deadline.
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
    headers: {
      Authorization: `Bearer ${adminToken}`,
      Accept: "application/json",
    },
  });
  if (!response.ok) {
    throw new Error(`${SCAN_STATUS_PATH} answered ${response.status}`);
  }
  return (await response.json()) as components["schemas"]["ScanStatus"];
}

/**
 * Builds the web client's own API client against the server under test.
 *
 * @param token - The device token its authorised operations send; null before
 *   a device is paired, which the pairing operations do not need.
 * @returns The client.
 */
function apiClient(token: string | null): ApiClient {
  return createApiClient({
    // The same per-request bound as the scan poll, so a request that never answers fails fast.
    fetch: (input, init) =>
      fetch(input, {
        ...init,
        signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
      }),
    getToken: () => token,
    base: origin,
  });
}

/**
 * Waits for the scan the server ran at startup to finish, tolerating the
 * connection refusals of a server still coming up.
 *
 * @returns The final status.
 * @throws {Error} When the scan has not completed by {@link SCAN_DEADLINE_MS}.
 */
async function waitForScan(): Promise<components["schemas"]["ScanStatus"]> {
  const deadline = Date.now() + SCAN_DEADLINE_MS;
  let last = "no answer";
  while (Date.now() < deadline) {
    try {
      const status = await scanStatus();
      if (status.state === "completed" || status.state === "failed") {
        return status;
      }
      last = status.state;
    } catch (error) {
      last = error instanceof Error ? error.message : String(error);
    }
    await new Promise((resolve) => setTimeout(resolve, POLL_INTERVAL_MS));
  }
  throw new Error(`the startup scan did not complete in time (last: ${last})`);
}

/**
 * Pairs a device the way the walkthrough does: an issued, already-approved
 * pairing, claimed once, both through the web client's own API client.
 *
 * @returns The device token.
 * @throws {ApiError} When the server refuses either request.
 */
async function pairDevice(): Promise<string> {
  const client = apiClient(null);
  const issued = await client.issuePairing("Playback check", adminToken);
  const claim = await client.claimPairing(issued.deviceCode);
  if (claim.status !== "approved") {
    throw new Error("an issued pairing was not approved on its first claim");
  }
  return claim.token.token;
}

/**
 * Finds the generated clip in the movie list.
 *
 * @param token - The device token.
 * @returns The clip's movie id.
 * @throws {ApiError} When the server refuses the listing.
 * @throws {Error} When no movie carries {@link CLIP_TITLE}.
 */
async function clipId(token: string): Promise<string> {
  const list = await apiClient(token).listMovies();
  const clip = list.items.find((movie) => movie.title === CLIP_TITLE);
  if (clip === undefined) {
    throw new Error(
      `no movie titled ${CLIP_TITLE} among ${list.total} indexed movies`,
    );
  }
  return clip.id;
}

/** The browser, launched once and closed after the test. */
let browser: Browser | undefined;

beforeAll(async () => {
  browser = await chromium.launch({
    channel: "chrome",
    // No viewer clicks play in a headless run, so the autoplay gate is lifted.
    args: ["--autoplay-policy=no-user-gesture-required"],
  });
});

afterAll(async () => {
  await browser?.close();
});

test("the dev container plays a scanned clip in Chrome", async () => {
  const status = await waitForScan();
  // Not filesAdded: a server whose index already holds the clip adds nothing on
  // a rescan, and clipId below is what proves the clip was indexed.
  expect(status.state).toBe("completed");

  const token = await pairDevice();
  const id = await clipId(token);

  if (browser === undefined) {
    throw new Error("the browser did not launch");
  }
  const page = await browser.newPage();
  // The first load only gives the page an origin to store the token under, as step 5 of the
  // walkthrough does by hand.
  await page.goto(`${origin}/`);
  await page.evaluate(
    ([key, value]) => {
      localStorage.setItem(key, value);
    },
    [DEVICE_TOKEN_KEY, token] as const,
  );
  await page.goto(`${origin}/#/play/movie/${encodeURIComponent(id)}`);
  // The app decides whether it is paired once, when it loads, and going to a hash of the page
  // already open does not load it again: without the reload it stays on the pairing screen.
  await page.reload();

  const video = page.locator("video");
  await video.waitFor({ timeout: PLAY_DEADLINE_MS });
  // The player starts playback only after a renewal; a first load waits on its controls.
  await video.evaluate((element: HTMLVideoElement) => element.play());
  await page.waitForFunction(
    (seconds) => {
      const element = document.querySelector("video");
      return element !== null && element.currentTime >= seconds;
    },
    PLAYED_SECONDS,
    { timeout: PLAY_DEADLINE_MS },
  );
});
