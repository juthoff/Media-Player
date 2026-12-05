/**
 * Tests for `useNextEpisode`, the hook that fetches an episode's series and
 * answers the episode after it as a `NextUp` (#1310, ADR 0036).
 *
 * The client is a fake whose `getSeries` returns a promise the test settles by
 * hand, so the loading state and late answers are observable.
 *
 * Scenarios and the attributes each one checks:
 * 1. Both ids given: `result.current` (null) while loading, and the number
 *    and arguments of `getSeries` calls (the series id and an `AbortSignal`).
 * 2. The answer becomes the next episode: `result.current` equals the whole
 *    `NextUp` (`id`, `title`, `episodeLabel`, `href`, `imageUrl`) built with
 *    the client's `imageUrl`.
 * 3. The series' last episode has no next: `result.current` is null after the
 *    answer.
 * 4. A movie (no episode id) and an episode without a series id fetch
 *    nothing: `result.current` and the number of `getSeries` calls.
 * 5. Any failure is null and quiet, a 401 included: `result.current` after a
 *    rejection with a `TypeError` and with an `ApiError` 401 and 404, and the number
 *    of calls to every console method (an unhandled rejection fails the run).
 * 6. A rerender with the same ids fetches nothing more: the number of
 *    `getSeries` calls.
 * 7. Unmounting aborts the request and a late answer is quiet: the signal's
 *    `aborted`, and the number of `console.error` calls after it settles.
 * 8. New ids abort the old request and a stale answer never shows: the first
 *    signal's `aborted`, the second call's arguments, `result.current` right
 *    after the change (null, not the previous episode's next), after the old
 *    answer lands late (null), and after the new answer.
 * 9. Turning to a movie drops the offer at once: `result.current` after a
 *    rerender with no episode id, and the number of `getSeries` calls.
 * 10. A next episode whose frame id the client refuses is still offered,
 *     without a frame: `result.current`'s `id` and `href`, the absence of an
 *     `imageUrl` key, and the calls to every console method.
 *
 * Out of scope: the ordering rule (`nextEpisode.test.ts`) and HTTP
 * (`api/client.test.ts`); the `ApiError` here is produced by the real client
 * over a fake `fetch` so its shape stays the client's.
 */
import type { components } from "@media-player/api-client";
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { type ApiClient, ApiError, createApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { useNextEpisode } from "./useNextEpisode";

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** One episode inside a season. */
type EpisodeSummary = components["schemas"]["EpisodeSummary"];

/** A promise together with the functions that settle it. */
interface Deferred<T> {
  /** The pending promise handed to the hook. */
  promise: Promise<T>;
  /** Fulfils {@link Deferred.promise} with a value. */
  resolve: (value: T) => void;
  /** Rejects {@link Deferred.promise} with a reason. */
  reject: (reason: unknown) => void;
}

/**
 * Creates a promise the test settles by hand.
 *
 * @returns The promise and its resolve and reject functions.
 */
function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (reason: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/**
 * Builds an episode of series `s-7`.
 *
 * @param id - Its id.
 * @param seasonNumber - The season it is in.
 * @param episodeNumber - Its number in that season.
 * @param extra - Fields over the defaults.
 * @returns The episode.
 */
function episode(
  id: string,
  seasonNumber: number,
  episodeNumber: number,
  extra: Partial<EpisodeSummary> = {},
): EpisodeSummary {
  return {
    id,
    seriesId: "s-7",
    seasonId: `season-${seasonNumber}`,
    seasonNumber,
    episodeNumber,
    title: `Episode ${id}`,
    ...extra,
  };
}

/** Season 1 (e-11, e-12 with a frame) and season 2 (e-21), in order. */
const SERIES: Series = {
  id: "s-7",
  libraryId: "lib-1",
  title: "Inspector Morse",
  seasonCount: 2,
  episodeCount: 3,
  seasons: [
    {
      id: "season-1",
      seriesId: "s-7",
      number: 1,
      numberingMode: "season-relative",
      episodeCount: 2,
      episodes: [
        episode("e-11", 1, 1),
        episode("e-12", 1, 2, {
          title: "The Silent World of Nicholas Quinn",
          imageId: "img-e-12",
        }),
      ],
    },
    {
      id: "season-2",
      seriesId: "s-7",
      number: 2,
      numberingMode: "season-relative",
      episodeCount: 1,
      episodes: [episode("e-21", 2, 1, { title: "Last Seen Wearing" })],
    },
  ],
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The console methods a failure must not reach. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

/** A fake client whose `getSeries` calls return promises the test settles. */
interface FakeSeriesClient {
  /** The client handed to the hook. */
  client: ApiClient;
  /** The `getSeries` mock. */
  getSeries: ReturnType<typeof vi.fn<ApiClient["getSeries"]>>;
  /** One deferred per `getSeries` call, in call order. */
  answers: Deferred<Series>[];
}

/**
 * Builds a {@link FakeSeriesClient} with an `imageUrl` that shows its id.
 *
 * @returns The fake and its recorded deferreds.
 */
function seriesClient(): FakeSeriesClient {
  const answers: Deferred<Series>[] = [];
  const getSeries = vi.fn<ApiClient["getSeries"]>(() => {
    const next = deferred<Series>();
    answers.push(next);
    return next.promise;
  });
  return {
    client: fakeClient({ getSeries, imageUrl: (id) => `/img/${id}` }),
    getSeries,
    answers,
  };
}

/**
 * Returns the `index`th recorded deferred, failing the test if that call never
 * happened.
 *
 * @param list - The recorded deferreds.
 * @param index - Which call, zero-based.
 * @returns The deferred of that call.
 */
function nth<T>(list: Deferred<T>[], index: number): Deferred<T> {
  const entry = list[index];
  if (entry === undefined) {
    throw new Error(`expected call #${index} to have been made`);
  }
  return entry;
}

/** The hook's props, so a rerender can change them. */
interface Ids {
  /** The episode playing, or null for a movie. */
  episodeId: string | null;
  /** Its series, when known. */
  seriesId: string | undefined;
}

/**
 * Renders `useNextEpisode` against `client` with `ids` as props.
 *
 * @param client - The client.
 * @param ids - The first ids.
 * @returns The `renderHook` result.
 */
function renderNext(client: ApiClient, ids: Ids) {
  return renderHook(
    ({ episodeId, seriesId }: Ids) =>
      useNextEpisode(client, episodeId, seriesId),
    { initialProps: ids },
  );
}

/**
 * Produces a real `ApiError` with the given status by running the real client
 * against a fake `fetch`.
 *
 * @param status - The HTTP status the fake server answers.
 * @param code - The error code in the body.
 * @returns The `ApiError` the client rejected with.
 */
async function apiError(status: number, code: string): Promise<ApiError> {
  const client = createApiClient({
    fetch: async () =>
      new Response(JSON.stringify({ code, message: "server text" }), {
        status,
        headers: { "Content-Type": "application/json" },
      }),
    getToken: () => "test-token",
  });
  try {
    await client.getSeries("x");
  } catch (error) {
    if (error instanceof ApiError) {
      return error;
    }
    throw error;
  }
  throw new Error(`expected an ApiError for status ${status}`);
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("useNextEpisode", () => {
  it("is null while the series loads, which it asks for once with a signal", () => {
    // Asserts: result.current; getSeries call count and arguments.
    const fake = seriesClient();

    const { result } = renderNext(fake.client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });

    expect(result.current).toBeNull();
    expect(fake.getSeries).toHaveBeenCalledTimes(1);
    expect(fake.getSeries).toHaveBeenCalledWith("s-7", expect.any(AbortSignal));
  });

  it("answers the next episode as a NextUp once the series arrives", async () => {
    // Asserts: result.current equals the whole NextUp.
    const fake = seriesClient();
    const { result } = renderNext(fake.client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });

    await act(async () => {
      nth(fake.answers, 0).resolve(SERIES);
    });

    expect(result.current).toEqual({
      id: "e-12",
      title: "The Silent World of Nicholas Quinn",
      episodeLabel: "S1:E2",
      href: "#/play/episode/e-12",
      imageUrl: "/img/img-e-12",
    });
  });

  it("is null for the series' last episode", async () => {
    // Asserts: result.current after the answer.
    const fake = seriesClient();
    const { result } = renderNext(fake.client, {
      episodeId: "e-21",
      seriesId: "s-7",
    });

    await act(async () => {
      nth(fake.answers, 0).resolve(SERIES);
    });

    expect(result.current).toBeNull();
  });

  it.each([
    { label: "a movie", ids: { episodeId: null, seriesId: undefined } },
    {
      label: "a movie given a series id",
      ids: { episodeId: null, seriesId: "s-7" },
    },
    {
      label: "an episode without a series id",
      ids: { episodeId: "e-11", seriesId: undefined },
    },
  ] satisfies { label: string; ids: Ids }[])(
    "fetches nothing and is null for $label",
    async ({ ids }) => {
      // Asserts: result.current; getSeries call count.
      const fake = seriesClient();

      const { result } = renderNext(fake.client, ids);
      await act(async () => {
        await Promise.resolve();
      });

      expect(result.current).toBeNull();
      expect(fake.getSeries).not.toHaveBeenCalled();
    },
  );

  it.each([
    {
      label: "a network error",
      failure: async () => new TypeError("Failed to fetch"),
    },
    { label: "an ApiError 401", failure: () => apiError(401, "unauthorized") },
    { label: "an ApiError 404", failure: () => apiError(404, "not_found") },
  ])("is null and quiet after $label", async ({ failure }) => {
    // Asserts: result.current; the calls to every console method.
    const reason = await failure();
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const fake = seriesClient();
    const { result } = renderNext(fake.client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });

    await act(async () => {
      nth(fake.answers, 0).reject(reason);
    });

    expect(result.current).toBeNull();
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("does not fetch again when rerendered with the same ids", async () => {
    // Asserts: getSeries call count.
    const fake = seriesClient();
    const { rerender } = renderNext(fake.client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });
    await act(async () => {
      nth(fake.answers, 0).resolve(SERIES);
    });

    rerender({ episodeId: "e-11", seriesId: "s-7" });

    expect(fake.getSeries).toHaveBeenCalledTimes(1);
  });

  it("aborts the request on unmount and stays quiet when it settles late", async () => {
    // Asserts: the signal's aborted flag; console.error call count.
    const consoleError = vi
      .spyOn(console, "error")
      .mockImplementation(() => undefined);
    const fake = seriesClient();
    const { unmount } = renderNext(fake.client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });
    const signal = fake.getSeries.mock.calls[0]?.[1];

    unmount();
    await act(async () => {
      nth(fake.answers, 0).resolve(SERIES);
    });

    expect(signal?.aborted).toBe(true);
    expect(consoleError).not.toHaveBeenCalled();
  });

  it("aborts the old request on new ids and never shows a stale answer", async () => {
    // Asserts: first signal aborted; second call's arguments; result.current after the change, the late old answer and the new answer.
    const fake = seriesClient();
    const { result, rerender } = renderNext(fake.client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });
    await act(async () => {
      nth(fake.answers, 0).resolve(SERIES);
    });
    expect(result.current?.id).toBe("e-12");
    const firstSignal = fake.getSeries.mock.calls[0]?.[1];

    rerender({ episodeId: "e-12", seriesId: "s-7" });

    expect(firstSignal?.aborted).toBe(true);
    expect(fake.getSeries).toHaveBeenCalledTimes(2);
    expect(fake.getSeries).toHaveBeenLastCalledWith(
      "s-7",
      expect.any(AbortSignal),
    );
    expect(result.current).toBeNull();

    // A third id, whose request answers before the second's.
    rerender({ episodeId: "e-21", seriesId: "s-7" });
    await act(async () => {
      nth(fake.answers, 2).resolve(SERIES);
    });
    await act(async () => {
      nth(fake.answers, 1).resolve(SERIES);
    });

    // e-21 is the last episode: the late answer for e-12 (next e-21) must not show.
    expect(result.current).toBeNull();

    rerender({ episodeId: "e-11", seriesId: "s-7" });
    await act(async () => {
      nth(fake.answers, 3).resolve(SERIES);
    });

    expect(result.current?.id).toBe("e-12");
  });

  it("drops the offer at once when the ids turn to a movie's", async () => {
    // Asserts: result.current after the rerender; getSeries call count.
    const fake = seriesClient();
    const { result, rerender } = renderNext(fake.client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });
    await act(async () => {
      nth(fake.answers, 0).resolve(SERIES);
    });
    expect(result.current?.id).toBe("e-12");

    rerender({ episodeId: null, seriesId: undefined });

    expect(result.current).toBeNull();
    expect(fake.getSeries).toHaveBeenCalledTimes(1);
  });

  it("offers a next episode whose frame id the client refuses, without a frame", async () => {
    // Asserts: result.current's id and href; no imageUrl key; the calls to every console method.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const answer = deferred<Series>();
    const client = fakeClient({
      getSeries: () => answer.promise,
      imageUrl: () => {
        throw new Error("unsafe id");
      },
    });
    const { result } = renderNext(client, {
      episodeId: "e-11",
      seriesId: "s-7",
    });

    await act(async () => {
      answer.resolve(SERIES);
    });

    expect(result.current?.id).toBe("e-12");
    expect(result.current?.href).toBe("#/play/episode/e-12");
    expect(result.current !== null && "imageUrl" in result.current).toBe(false);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });
});
