/**
 * Tests for `fakeClient`, the stand-in `ApiClient` tests and stories build
 * on, whose every operation fails loudly unless the scenario supplies it.
 *
 * Scenarios and the attributes each one checks:
 * 1. Every async operation the scenario did not supply rejects, naming
 *    itself: per operation — the movie, episode, stream and subtitle reads,
 *    the three pairing calls, the library listings and `getSeries` added
 *    for the home page (#1305), `upsertProgress` (#1309), and
 *    `probeIdentity`, the token-less Ingress probe (#1583), and
 *    `previewPairing` and `approvePairing`, the approval page's two calls
 *    (#5), and `startScan` and `getScanStatus`, the rescan screen's two
 *    calls (#11) — the rejection's class and `message`.
 * 2. `imageUrl` throws, naming itself and the id: the thrown error's class
 *    and `message`.
 * 3. A supplied operation replaces the failing default: the value
 *    `listMovies` resolves when an override answers it.
 *
 * Out of scope: the real client's behaviour (`client.test.ts`).
 */
import { describe, expect, it } from "vitest";

import { fakeClient } from "./fakeClient";

/** Every asynchronous operation of `ApiClient`, which a bare fake must reject. */
const ASYNC_OPERATIONS = [
  "getMovie",
  "getEpisode",
  "createStreamUrl",
  "getSubtitle",
  "claimPairing",
  "startPairing",
  "issuePairing",
  "listMovies",
  "listSeries",
  "listContinueWatching",
  "getSeries",
  "upsertProgress",
  "probeIdentity",
  "previewPairing",
  "approvePairing",
  "startScan",
  "getScanStatus",
] as const;

/**
 * Calls one operation of a client with no arguments, turning a synchronous
 * throw (an operation that is missing altogether) into a rejection, so every
 * outcome can be awaited the same way.
 *
 * @param operation - The operation, read off the client.
 * @returns What the call settled to.
 */
function settle(operation: unknown): Promise<unknown> {
  return Promise.resolve().then(() => (operation as () => Promise<unknown>)());
}

describe("fakeClient", () => {
  it.each(ASYNC_OPERATIONS)(
    "rejects a call to %s the scenario did not supply, naming it",
    async (name) => {
      // Asserts: the rejection's class and message.
      const client = fakeClient();

      await expect(settle(client[name])).rejects.toThrow(
        new Error(`unexpected call to ${name}`),
      );
    },
  );

  it("throws from imageUrl when the scenario did not supply it, naming it and the id", () => {
    // Asserts: the thrown error's class and message.
    const client = fakeClient();

    expect(() => client.imageUrl("img-1")).toThrow(
      new Error("unexpected call to imageUrl(img-1)"),
    );
  });

  it("answers with the operation a scenario supplies", async () => {
    // Asserts: the value listMovies resolves.
    const listing = { items: [], total: 0 };
    const client = fakeClient({ listMovies: () => Promise.resolve(listing) });

    await expect(client.listMovies()).resolves.toBe(listing);
  });
});
