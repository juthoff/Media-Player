/**
 * Stand-ins and fixture builders for tests: a frozen input, a recognisable
 * image URL, a JSON answer as the server gives it, the `ApiError` the real
 * client makes of one, and the URL a fake `fetch` was called with.
 *
 * Nothing in the app imports this file, so it never reaches the bundle.
 */
import { ApiError, createApiClient } from "../api/client";

/**
 * Freezes a value and everything reachable from it, so a function that
 * mutates its input throws a `TypeError` instead of passing. A primitive is
 * returned as it is.
 *
 * @param value - The value to freeze; it must not contain a cycle.
 * @returns The same value, frozen throughout.
 *
 * @example
 * ```ts
 * const data = deepFreeze<LibraryData>({
 *   movies: [movieSummary("m1", "Zulu")],
 *   series: [],
 *   continueWatching: [],
 * });
 * expect(() => titlesOfKind(data, "movies")).not.toThrow();
 * ```
 */
export function deepFreeze<T>(value: T): T {
  if (typeof value === "object" && value !== null) {
    for (const child of Object.values(value)) {
      deepFreeze(child);
    }
    Object.freeze(value);
  }
  return value;
}

/**
 * A stand-in for `ApiClient.imageUrl` that shows which id it was given.
 *
 * @param id - The frame's id, used as it is, without encoding.
 * @returns A recognisable URL for it: `/img/` followed by the id.
 *
 * @example
 * ```ts
 * const client = fakeClient({ imageUrl: fakeImageUrl });
 * client.imageUrl("img-m-1"); // "/img/img-m-1"
 * ```
 */
export function fakeImageUrl(id: string): string {
  return `/img/${id}`;
}

/**
 * Builds a response with a JSON body, the way the server answers: the body
 * serialised and `Content-Type: application/json`.
 *
 * @param status - The HTTP status; one that allows a body, so not 204 or 304.
 * @param body - The value to serialise as the body.
 * @returns The response.
 * @throws TypeError when `body` cannot be serialised, `undefined` included.
 *
 * @example
 * ```ts
 * const fetch = vi.fn<typeof globalThis.fetch>(async () =>
 *   jsonResponse(404, { code: "not_found", message: "server text" }),
 * );
 * ```
 */
export function jsonResponse(status: number, body: unknown): Response {
  return Response.json(body, { status });
}

/**
 * The URL a `fetch` was called with, whichever of its three input forms the
 * caller passed: a string as it is, a `URL`'s `href`, a `Request`'s `url`.
 *
 * @param input - The first argument a fake `fetch` received.
 * @returns The URL as a string.
 *
 * @example
 * ```ts
 * const [input] = nth(fetch.mock.calls, 0);
 * expect(urlOf(input)).toBe("/api/v1/movies");
 * ```
 */
export function urlOf(input: Parameters<typeof fetch>[0]): string {
  return typeof input === "string"
    ? input
    : input instanceof URL
      ? input.href
      : input.url;
}

/**
 * Produces a real `ApiError` with the given status by running the real client
 * against a fake `fetch`, so the test does not depend on the error's
 * constructor and the error's shape stays the client's.
 *
 * @param status - The HTTP status the fake server answers; an error status.
 * @param code - The error code in the body.
 * @returns The `ApiError` the client rejected with.
 * @throws Error when the client did not reject, as for a 2xx `status`.
 *
 * @example
 * ```ts
 * const getMovie = vi
 *   .fn<ApiClient["getMovie"]>()
 *   .mockRejectedValue(await apiError(404, "not_found"));
 * ```
 */
export async function apiError(
  status: number,
  code: string,
): Promise<ApiError> {
  const client = createApiClient({
    fetch: () =>
      Promise.resolve(jsonResponse(status, { code, message: "server text" })),
    getToken: () => "test-token",
  });
  try {
    await client.getMovie("x");
  } catch (error) {
    if (error instanceof ApiError) {
      return error;
    }
    throw error;
  }
  throw new Error(`expected an ApiError for status ${status}`);
}
