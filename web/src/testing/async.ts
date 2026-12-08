/**
 * Helpers for tests that settle a request at a moment of their choosing:
 * promises settled by hand, the list of them a fake records, and a wait for
 * what a settled promise causes.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import { act } from "@testing-library/react";

/** A promise together with the functions that settle it. */
export interface Deferred<T> {
  /** The pending promise handed to the code under test. */
  promise: Promise<T>;
  /** Fulfils {@link Deferred.promise} with a value. */
  resolve: (value: T) => void;
  /** Rejects {@link Deferred.promise} with a reason. */
  reject: (reason: unknown) => void;
}

/**
 * Creates a promise the test settles by hand, so an in-flight state and a
 * late answer are observable. Settling it a second time changes nothing, as
 * with any promise.
 *
 * @returns The promise and its resolve and reject functions.
 *
 * @example
 * ```ts
 * const answer = deferred<Movie>();
 * const getMovie = vi.fn<ApiClient["getMovie"]>(() => answer.promise);
 * // … render, assert on the loading state …
 * await act(async () => answer.resolve(MOVIE));
 * ```
 */
export function deferred<T>(): Deferred<T> {
  let resolve: (value: T) => void = () => undefined;
  let reject: (reason: unknown) => void = () => undefined;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/**
 * Returns the `index`th entry a fake recorded, failing the test if that call
 * never happened. An entry that is itself `undefined` counts as missing.
 *
 * @param list - The recorded entries, one per call, in call order.
 * @param index - Which call, zero-based.
 * @returns The entry of that call.
 * @throws Error when `list` holds nothing at `index`, naming the index.
 *
 * @example
 * ```ts
 * await act(async () => nth(fake.answers, 1).resolve(SERIES));
 * ```
 */
export function nth<T>(list: readonly T[], index: number): T {
  const entry = list[index];
  if (entry === undefined) {
    throw new Error(`expected call #${index} to have been made`);
  }
  return entry;
}

/**
 * Lets pending promise callbacks and the renders they cause run: waits, inside
 * `act`, for a zero-delay timer, which fires after every microtask already
 * queued. It needs real timers; under `vi.useFakeTimers()` the timer never
 * fires by itself.
 *
 * @returns A promise that resolves once React has applied the updates.
 *
 * @example
 * ```ts
 * await waitFor(() => expect(getMovie).toHaveBeenCalledTimes(1));
 * await flush();
 * expect(screen.queryAllByRole("alert").length).toBe(0);
 * ```
 */
export async function flush(): Promise<void> {
  await act(async () => {
    await new Promise((settle) => setTimeout(settle, 0));
  });
}
