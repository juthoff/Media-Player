/**
 * Tests for `useTitle`, the one fetch of a title's detail (`getMovie` or
 * `getSeries`) that the billboard and the detail dialog share (#1340).
 *
 * The client is a fake whose calls return promises the test settles by hand,
 * so the loading state and late answers are observable.
 *
 * Scenarios and the attributes each one checks:
 * 1. A movie is asked for once, with a signal, and is loading until it
 *    answers: `state` while pending, and the number and arguments of
 *    `getMovie` calls.
 * 2. A movie's answer is ready, tagged movie: `state` after it resolves.
 * 3. A series is asked for with `getSeries` and is ready, tagged series:
 *    the `getSeries` arguments and `state`.
 * 4. A failure is the error itself: `state` after a rejection.
 * 5. `retry` asks again, showing loading until the new answer: `state` right
 *    after `retry`, the number of calls, and `state` once it resolves.
 * 6. A new id aborts the old request, shows loading at once, and a late
 *    answer for the old id never shows: the first signal's `aborted`,
 *    `state` after the rerender, after the old answer lands, and after the
 *    new one.
 * 7. Unmounting aborts the request: the signal's `aborted`.
 *
 * Out of scope: what the callers draw from the state
 * (`home/Billboard.test.tsx`, `detail/TitleDetail.test.tsx`) and HTTP
 * (`api/client.test.ts`).
 */
import type { components } from "@media-player/api-client";
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { ApiClient } from "../api/client";
import { fakeClient } from "../api/fakeClient";
import { useTitle } from "./useTitle";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** A series as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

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
 * Returns the `index`th recorded item, failing the test if it is missing.
 *
 * @param list - The recorded items.
 * @param index - Which one, zero-based.
 * @returns The item.
 */
function nth<T>(list: T[], index: number): T {
  const entry = list[index];
  if (entry === undefined) {
    throw new Error(`expected entry #${index}`);
  }
  return entry;
}

/** A movie the fake answers. */
const MOVIE = {
  id: "m-1",
  libraryId: "lib-1",
  title: "The Third Man",
} as unknown as Movie;

/** A series the fake answers. */
const SERIES = {
  id: "s-1",
  libraryId: "lib-2",
  title: "Inspector Morse",
  seasons: [],
} as unknown as Series;

/** A fake client whose detail calls return promises the test settles. */
interface FakeDetailClient {
  /** The client handed to the hook. */
  client: ApiClient;
  /** The `getMovie` mock. */
  getMovie: ReturnType<typeof vi.fn<ApiClient["getMovie"]>>;
  /** The `getSeries` mock. */
  getSeries: ReturnType<typeof vi.fn<ApiClient["getSeries"]>>;
  /** One deferred per `getMovie` call, in call order. */
  movies: Deferred<Movie>[];
  /** One deferred per `getSeries` call, in call order. */
  series: Deferred<Series>[];
}

/**
 * Builds a {@link FakeDetailClient}.
 *
 * @returns The fake and its recorded deferreds.
 */
function detailClient(): FakeDetailClient {
  const movies: Deferred<Movie>[] = [];
  const series: Deferred<Series>[] = [];
  const getMovie = vi.fn<ApiClient["getMovie"]>(() => {
    const next = deferred<Movie>();
    movies.push(next);
    return next.promise;
  });
  const getSeries = vi.fn<ApiClient["getSeries"]>(() => {
    const next = deferred<Series>();
    series.push(next);
    return next.promise;
  });
  return {
    client: fakeClient({ getMovie, getSeries }),
    getMovie,
    getSeries,
    movies,
    series,
  };
}

/** The hook's props, so a rerender can change them. */
interface Props {
  /** Movie or series. */
  type: "movie" | "series";
  /** The title's id. */
  id: string;
}

/**
 * Renders `useTitle` against `client` with `props`.
 *
 * @param client - The client.
 * @param props - The first type and id.
 * @returns The `renderHook` result.
 */
function renderTitle(client: ApiClient, props: Props) {
  return renderHook(({ type, id }: Props) => useTitle(client, type, id), {
    initialProps: props,
  });
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("useTitle", () => {
  it("is loading while the movie is asked for, once, with a signal", () => {
    // Asserts: state while pending; getMovie call count and arguments.
    const fake = detailClient();

    const { result } = renderTitle(fake.client, { type: "movie", id: "m-1" });

    expect(result.current.state).toEqual({ status: "loading" });
    expect(fake.getMovie).toHaveBeenCalledTimes(1);
    expect(fake.getMovie).toHaveBeenCalledWith("m-1", expect.any(AbortSignal));
  });

  it("is ready with the movie once it answers", async () => {
    // Asserts: state after the answer.
    const fake = detailClient();
    const { result } = renderTitle(fake.client, { type: "movie", id: "m-1" });

    await act(async () => nth(fake.movies, 0).resolve(MOVIE));

    expect(result.current.state).toEqual({
      status: "ready",
      title: { type: "movie", movie: MOVIE },
    });
  });

  it("asks for a series with getSeries and is ready with it", async () => {
    // Asserts: getSeries arguments; state after the answer.
    const fake = detailClient();
    const { result } = renderTitle(fake.client, { type: "series", id: "s-1" });

    await act(async () => nth(fake.series, 0).resolve(SERIES));

    expect(fake.getSeries).toHaveBeenCalledWith("s-1", expect.any(AbortSignal));
    expect(result.current.state).toEqual({
      status: "ready",
      title: { type: "series", series: SERIES },
    });
  });

  it("holds the very error of a failed request", async () => {
    // Asserts: state after the rejection.
    const fake = detailClient();
    const failure = new TypeError("offline");
    const { result } = renderTitle(fake.client, { type: "movie", id: "m-1" });

    await act(async () => nth(fake.movies, 0).reject(failure));

    expect(result.current.state).toEqual({ status: "error", error: failure });
  });

  it("asks again on retry, loading until the new answer", async () => {
    // Asserts: state right after retry; getMovie call count; state once answered.
    const fake = detailClient();
    const { result } = renderTitle(fake.client, { type: "movie", id: "m-1" });
    await act(async () => nth(fake.movies, 0).reject(new TypeError("offline")));

    act(() => result.current.retry());

    expect(result.current.state).toEqual({ status: "loading" });
    expect(fake.getMovie).toHaveBeenCalledTimes(2);

    await act(async () => nth(fake.movies, 1).resolve(MOVIE));

    expect(result.current.state).toEqual({
      status: "ready",
      title: { type: "movie", movie: MOVIE },
    });
  });

  it("aborts the old request for a new id and never shows its late answer", async () => {
    // Asserts: the first signal's aborted; state after the rerender, after the old answer, after the new one.
    const fake = detailClient();
    const { result, rerender } = renderTitle(fake.client, {
      type: "movie",
      id: "m-1",
    });
    const firstSignal = fake.getMovie.mock.calls[0]?.[1];

    rerender({ type: "movie", id: "m-2" });

    expect(firstSignal?.aborted).toBe(true);
    expect(result.current.state).toEqual({ status: "loading" });

    await act(async () => nth(fake.movies, 0).resolve(MOVIE));

    expect(result.current.state).toEqual({ status: "loading" });

    const second = { ...MOVIE, id: "m-2" };
    await act(async () => nth(fake.movies, 1).resolve(second));

    expect(result.current.state).toEqual({
      status: "ready",
      title: { type: "movie", movie: second },
    });
  });

  it("aborts the request on unmount", () => {
    // Asserts: the signal's aborted.
    const fake = detailClient();
    const { unmount } = renderTitle(fake.client, { type: "movie", id: "m-1" });
    const signal = fake.getMovie.mock.calls[0]?.[1];

    unmount();

    expect(signal?.aborted).toBe(true);
  });
});
