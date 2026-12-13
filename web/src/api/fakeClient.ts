/**
 * A stand-in {@link ApiClient} for tests and stories, so a fake names only the
 * operations its scenario uses and keeps compiling as the client grows.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import type { ApiClient } from "./client";

/**
 * Builds a client whose every operation fails loudly unless `overrides`
 * supplies it: an async one rejects, `imageUrl` throws, each naming the
 * operation, so a scenario that calls something it did not expect fails
 * instead of hanging.
 *
 * @param overrides - The operations this scenario answers.
 * @returns The client.
 *
 * @example
 * ```ts
 * const client = fakeClient({ getMovie: vi.fn().mockResolvedValue(MOVIE) });
 * ```
 */
export function fakeClient(overrides: Partial<ApiClient> = {}): ApiClient {
  /**
   * An operation the scenario did not supply.
   *
   * @param name - The operation's name, for the failure message.
   * @returns A function that rejects naming it.
   */
  const unexpected = (name: string) => (): Promise<never> =>
    Promise.reject(new Error(`unexpected call to ${name}`));
  return {
    probeIdentity: unexpected("probeIdentity"),
    getMovie: unexpected("getMovie"),
    getEpisode: unexpected("getEpisode"),
    getSeries: unexpected("getSeries"),
    listMovies: unexpected("listMovies"),
    listSeries: unexpected("listSeries"),
    listContinueWatching: unexpected("listContinueWatching"),
    createStreamUrl: unexpected("createStreamUrl"),
    getSubtitle: unexpected("getSubtitle"),
    upsertProgress: unexpected("upsertProgress"),
    claimPairing: unexpected("claimPairing"),
    startPairing: unexpected("startPairing"),
    issuePairing: unexpected("issuePairing"),
    previewPairing: unexpected("previewPairing"),
    approvePairing: unexpected("approvePairing"),
    startScan: unexpected("startScan"),
    getScanStatus: unexpected("getScanStatus"),
    imageUrl: (id) => {
      throw new Error(`unexpected call to imageUrl(${id})`);
    },
    ...overrides,
  };
}
