/**
 * Tests for `createApiClient`, the thin same-origin client the player uses to
 * read a title's metadata and ask for its signed stream URL.
 *
 * Scenarios and the attributes each one checks:
 * 1. `getMovie` asks for the movie with the device token: the fetched URL, the
 *    `Authorization` and `Accept` request headers, and the resolved body.
 * 2. `getEpisode` asks for the episode: the fetched URL and the resolved body.
 * 3. `createStreamUrl` asks for the item's stream URL: the fetched URL and the
 *    resolved body.
 * 4. An identifier is percent-encoded into the path: the fetched URL for an id
 *    holding `/` and a space, for `getMovie` and `createStreamUrl`.
 * 5. The token travels only in a header: the fetched URL does not contain it.
 * 6. The token is read on every request: the `Authorization` header of two
 *    requests made after the token changed in between.
 * 7. The caller's abort signal is forwarded: the `signal` of the fetch init.
 * 8. A non-2xx JSON error becomes an `ApiError`: its class, `name`, `status`,
 *    `code`, and a `message` that does not repeat the server's text — for a
 *    404 on `getMovie` and a 409 on `createStreamUrl`.
 * 9. A non-2xx body without a usable `code` maps to `unknown`: `status` and
 *    `code` for a non-JSON body, a JSON body with no `code`, and a JSON body
 *    whose `code` is not a string.
 * 10. A 401 reports the device as unpaired: `status`, `code` and the number of
 *     calls to `onUnauthorized`; without an `onUnauthorized` it still rejects
 *     with an `ApiError` 401.
 * 11. No token means no request: the number of fetch calls, the rejection's
 *     `status` and `code`, and the number of calls to `onUnauthorized`.
 * 12. Transport failures pass through untouched: a network `TypeError` and an
 *     `AbortError` reject as the very same object, not as an `ApiError`.
 * 13. Nothing reaches the console: the number of calls to `console.log`,
 *     `info`, `warn`, `error` and `debug` across successful and failing
 *     requests, so neither the token nor a stream URL is logged.
 * 14. An id that would become a dot segment or an empty segment is refused
 *     before anything else happens: for `.`, `..` and `""` on `getMovie`,
 *     `getEpisode` and `createStreamUrl`, the rejection's class, `status` and
 *     `code`, and the number of calls to `fetch`, `getToken` and
 *     `onUnauthorized`.
 * 15. `getSubtitle` fetches one WebVTT track with the device token: the
 *     fetched URL (with the id percent-encoded), the `Authorization` and
 *     `Accept` request headers, the forwarded `signal`, and the resolved
 *     string, which is the body verbatim.
 * 16. `getSubtitle` fails like every other operation: a 404 rejects with an
 *     `ApiError` carrying `status` and `code`; a 401 does too and calls
 *     `onUnauthorized` once; with no token it rejects with `ApiError` 401
 *     without calling `fetch`.
 * 17. `getSubtitle` refuses an id of `.`, `..` and `""`: the rejection's class,
 *     `status` and `code`, and the number of calls to `fetch`.
 * 18. `claimPairing` posts the device code without a token: the fetched URL,
 *     the request `method`, the JSON-decoded request body, the `Content-Type`
 *     and `Accept` request headers, the absence of an `Authorization` header
 *     even when `getToken` holds one, and that it resolves when `getToken`
 *     answers null without calling `onUnauthorized`.
 * 19. `claimPairing` maps its two success answers: a 200 resolves
 *     `{ status: "approved", token }` and a 202 resolves
 *     `{ status: "pending", pending }`, each with the body verbatim.
 * 20. `claimPairing` maps a refusal to an `ApiError`: class, `status` and
 *     `code` for a 404 and a 400; on a 429, `retryAfterSeconds` read from a
 *     delta-seconds `Retry-After`, surrounding whitespace allowed, and
 *     undefined when the header is missing, not a number, fractional or an
 *     HTTP-date; on any other status (a 503) a `Retry-After` is ignored and
 *     `retryAfterSeconds` is undefined. `ApiError` itself carries
 *     `retryAfterSeconds` from its third argument and leaves it undefined
 *     without one.
 * 21. `claimPairing` keeps the device code out of the URL and the console: the
 *     fetched URL, and the number of calls to every console method across
 *     approved, pending and refused answers.
 * 22. `claimPairing` forwards the caller's abort signal: the `signal` of the
 *     fetch init.
 * 23. A `base` option prefixes every request, so the app works under Home
 *     Assistant Ingress (#762): the fetched URL of `getMovie`, `getSubtitle`
 *     and `claimPairing` with `base` set to an Ingress prefix.
 * 24. `createStreamUrl` resolves its signed `url` against the same `base`:
 *     the fetched URL, the resolved `url` (prefixed) and `expiresAt`
 *     (unchanged).
 * 25. `startPairing` posts the device name without a token: the fetched URL,
 *     the request `method`, the JSON-decoded request body, the `Content-Type`
 *     and `Accept` request headers, the absence of an `Authorization` header,
 *     and the number of calls to `getToken` (zero, even when it holds a token)
 *     and to `onUnauthorized`.
 * 26. `startPairing` resolves a 201 with the `PairingSession` verbatim: the
 *     resolved `userCode`, `deviceCode`, `expiresAt` and `pollIntervalSeconds`.
 * 27. `startPairing` maps a refusal to an `ApiError`: class, `status` and
 *     `code` for a 400 and a 500; a non-JSON body maps to `unknown`; on a 429,
 *     `retryAfterSeconds` read from `Retry-After: 30`; on a 503 the same header
 *     is ignored; a 401 rejects with `ApiError` 401 and the number of calls to
 *     `onUnauthorized` is zero.
 * 28. `startPairing` forwards the caller's abort signal and lets an abort
 *     through: the `signal` of the fetch init, and the rejection is the very
 *     object `fetch` rejected with, not an `ApiError`.
 * 29. `startPairing` takes the `base` prefix: the fetched URL with `base` set
 *     to an Ingress prefix.
 * 30. `issuePairing` posts the device name behind the admin token: the fetched
 *     URL, the request `method`, the JSON-decoded request body, the
 *     `Content-Type` and `Accept` request headers, an `Authorization` header of
 *     `Bearer <admin token>` even when `getToken` holds a different device
 *     token or none, and the number of calls to `getToken` (zero).
 * 31. `issuePairing` resolves a 201 with the `IssuedPairing` verbatim: the
 *     resolved `deviceCode`, `expiresAt` and `device`.
 * 32. `issuePairing` maps a refusal to an `ApiError`: class, `status` and `code`
 *     for a 400, 401, 403, 421, 500 and a 200 (not the contract's 201); a
 *     non-JSON body maps to `unknown`; on a 401 and a 403 the number of calls to
 *     `onUnauthorized` is zero, so a wrong admin token never forgets this
 *     device's own pairing.
 * 33. `issuePairing` refuses an empty admin token locally: the rejection's
 *     class, `status` and `code`, and the number of calls to `fetch`,
 *     `getToken` and `onUnauthorized`.
 * 34. `issuePairing` keeps the admin token out of the URL, web storage and the
 *     console: the fetched URL, every `localStorage` and `sessionStorage`
 *     value and every `Storage.setItem` call, and the number of calls to every
 *     console method, across issued and refused answers.
 * 35. `issuePairing` forwards the caller's abort signal and lets an abort
 *     through: the `signal` of the fetch init, and the rejection is the very
 *     object `fetch` rejected with, not an `ApiError`.
 * 36. `issuePairing` takes the `base` prefix: the fetched URL with `base` set
 *     to an Ingress prefix.
 * 37. `imageUrl` builds the `getImage` URL an `<img src>` loads, with no
 *     request: the returned string, and the number of calls to `fetch`,
 *     `getToken` and `onUnauthorized` (all zero), also when no token is held
 *     (`getImage` is unauthenticated, ADR 0010), and that the string holds no
 *     device token.
 * 38. `imageUrl` percent-encodes the id with `encodeURIComponent`: the
 *     returned string for `a/b` and for an id holding a space, `?` and `#`.
 * 39. `imageUrl` takes the `base` prefix: the returned string with `base` set
 *     to an Ingress prefix.
 * 40. `imageUrl` refuses an id of `.`, `..` and `""` like every other
 *     operation: the thrown error's class, `status` and `code`, and the number
 *     of calls to `fetch` and `getToken`.
 * 41. `listMovies`, `listSeries` and `listContinueWatching` fetch their
 *     listing with the device token (#1305): per operation, the number of
 *     fetch calls, the fetched URL, the `Authorization` and `Accept` request
 *     headers, the forwarded `signal`, and the resolved body.
 * 42. The three listings take the `base` prefix: per operation, the fetched
 *     URL with `base` set to an Ingress prefix.
 * 43. The three listings fail like every other operation: per operation, a
 *     500 rejects with an `ApiError` carrying `status` and `code` and calls
 *     `onUnauthorized` zero times; a 401 rejects with `ApiError` 401 and calls
 *     it once.
 * 44. `getSeries` fetches one series with the device token: the fetched URL,
 *     the `Authorization` and `Accept` request headers, the forwarded
 *     `signal`, the resolved body; the fetched URL for an id holding `/` and a
 *     space; and the fetched URL with `base` set.
 * 45. `getSeries` fails like `getMovie`: a 404 rejects with an `ApiError`
 *     carrying `status` and `code`; a 401 rejects with `ApiError` 401 and
 *     calls `onUnauthorized` once.
 * 46. `getSeries` refuses an id of `.`, `..` and `""` before anything else
 *     happens: the rejection's class, `status` and `code`, and the number of
 *     calls to `fetch` and `getToken`.
 * 47. `upsertProgress` puts the position with the device token (#1309): the
 *     number of fetch calls, the fetched URL, the request `method` (`PUT`),
 *     the `Authorization`, `Content-Type` and `Accept` request headers, the
 *     body text (exactly `JSON.stringify` of the update, so no `completed`
 *     key when the update has none), the forwarded `signal`, `keepalive`
 *     (not set), and the resolved `Progress`.
 * 48. `upsertProgress` sends `completed` when given and `keepalive` only when
 *     asked: the body text of an episode's finished update and the fetched
 *     URL, and the init's `keepalive` for `keepalive: true`, `false` and
 *     absent.
 * 49. `upsertProgress` percent-encodes the id and takes the `base` prefix: the
 *     fetched URL for an id holding `/` and a space, and with `base` set.
 * 50. `upsertProgress` fails like every other operation: with no token it
 *     rejects with `ApiError` 401 without fetching and calls
 *     `onUnauthorized` once; a 401 answer does the same after one fetch; a
 *     400 (a position past the runtime) and a 404 reject with `status` and
 *     `code` and call `onUnauthorized` zero times.
 * 51. `upsertProgress` refuses an id of `.`, `..` and `""`: the rejection's
 *     class, `status` and `code`, and the number of calls to `fetch` and
 *     `onUnauthorized`.
 * 52. `upsertProgress` writes nothing to the console: the number of calls to
 *     every console method across a stored and a refused update.
 * 53. `upsertProgress` lets a network failure through as it is: the rejection
 *     is the very `TypeError` `fetch` threw, and `onUnauthorized` is called
 *     zero times.
 * 54. Only the server's own 401 forgets the device (#1331): for `getMovie`
 *     and `upsertProgress`, a JSON 401 whose `code` is `unauthorized` calls
 *     `onUnauthorized` once; a 401 a proxy such as Home Assistant Ingress
 *     could send (a plain-text or HTML body, a JSON body with another `code`
 *     or none) still rejects with an `ApiError` carrying `status` 401 and
 *     the body's `code` (or `unknown`), and calls `onUnauthorized` zero times.
 * 55. A late refusal of a token the browser has since replaced does not
 *     unpair it: for `getMovie` and `upsertProgress`, a request sent with one
 *     token (its `Authorization` header) whose JSON 401 `unauthorized` arrives
 *     after `getToken` switched to another rejects with an `ApiError` 401
 *     `unauthorized` and calls `onUnauthorized` zero times; when `getToken`
 *     answers null by then it calls it once (an unchanged token is scenario
 *     10 and 54). `getToken` is re-read only for that 401: on a 500, a 404 and
 *     a proxy's plain-text 401 it is called once, with the rejection's
 *     `status` and `code` and zero calls to `onUnauthorized`.
 * 56. `isUnpaired` recognises only the server's own refusal of the device
 *     token (#1391): its boolean answer is true for an `ApiError` with
 *     `status` 401 and `code` `UNAUTHORIZED_CODE`, and false for a 401 with
 *     another `code` (`session_expired`) or the `unknown` code a body without
 *     one maps to (a proxy's 401, #1331), for a 403 carrying
 *     `UNAUTHORIZED_CODE`, and for a plain `Error`, a string and `undefined`.
 * 57. `probeIdentity` asks without a token whether the request's own
 *     identity is enough (#1583): at the root and under an Ingress `base`, the
 *     number of fetch calls (one), the fetched URL (`base` +
 *     `/api/v1/continue-watching`), the method (`GET`), the `Accept` header,
 *     the absence of an `Authorization` header although `getToken` holds a
 *     token, the number of calls to `getToken` and `onUnauthorized` (zero),
 *     and the resolved value (`accepted` on a 200).
 * 58. `probeIdentity` tells the server's own refusal from no usable answer
 *     (#1588): `refused` for the server's own 401 `unauthorized` alone, and
 *     `unreachable` for a proxy's HTML 401, a JSON 401 with no code or with
 *     another one, a 401 `unauthorized` whose `redirected` is true, a 403
 *     carrying `unauthorized`, a 500, a 502, a 204 (a 2xx that is not 200), a
 *     200 whose `redirected` is true (reached only through a redirect, a
 *     proxy's login page say), a 200 that is an HTML page (a proxy's
 *     catch-all) and a 200 that declares no content type: the resolved value,
 *     the number of fetch calls (one) and of calls to `getToken` and
 *     `onUnauthorized` (zero).
 * 59. `probeIdentity` lets a transport failure through and forwards the
 *     caller's signal: the rejection is the very `TypeError` or `AbortError`
 *     `fetch` rejected with, not an `ApiError`, with zero calls to `getToken`
 *     and `onUnauthorized`; the `signal` of the fetch init.
 * 60. `tokenOptional` lets a request go without a token (#1583): with it
 *     answering true and no token held, for `getMovie`, `createStreamUrl`,
 *     `listContinueWatching`, `getSubtitle` and `upsertProgress`, the number
 *     of fetch calls (one), the fetched URL, the absence of an
 *     `Authorization` header, that the call resolves, and the number of calls
 *     to `onUnauthorized` (zero).
 * 61. Without a token the 401 rule still holds: with `tokenOptional` true and
 *     no token, for `getMovie` and `upsertProgress`, the server's own JSON 401
 *     `unauthorized` rejects with an `ApiError` 401 `unauthorized` after one
 *     fetch and calls `onUnauthorized` once; a proxy's HTML 401 rejects with
 *     an `ApiError` 401 `unknown` and calls it zero times; and a 401
 *     `unauthorized` that arrives after `getToken` started answering a token
 *     calls it zero times.
 * 62. A held token still wins, and `tokenOptional` is read per request: with
 *     it true and a token held, the `Authorization` header (`Bearer <token>`);
 *     with it false and no token, the local refusal as before (zero fetch
 *     calls, `ApiError` 401 `unauthorized`, one call to `onUnauthorized`);
 *     and when it turns from false to true between two requests, the number
 *     of fetch calls after each (zero, then one) and the second request's
 *     missing `Authorization` header.
 * 63. `probeIdentity` leaves no body open: the response's `bodyUsed` after a
 *     JSON 200, the server's own 401, a 401 reached through a redirect and a
 *     502; with a body whose `cancel` rejects, the number of calls to that
 *     `cancel` (one) and the resolved value (`accepted`, unchanged by the
 *     failed release); for a JSON 200 with no body at all, the resolved value
 *     (`accepted`); and for a 200 declared as `Application/JSON;
 *     charset=utf-8`, the resolved value (`accepted`: the media type is
 *     matched without regard to case or parameters).
 * 64. `previewPairing` and `approvePairing` post the user code with no device
 *     token (#5), authorised by the Home Assistant identity the Ingress proxy
 *     adds: per operation, the number of fetch calls (one), the fetched URL
 *     (`/api/v1/admin/pairing/preview` and `/api/v1/admin/pairing/approve`),
 *     the request `method` (`POST`), the JSON-decoded body (`{ userCode }`),
 *     the `Content-Type` and `Accept` request headers, the absence of an
 *     `Authorization` header although `getToken` holds a token, and the number
 *     of calls to `getToken` and `onUnauthorized` (zero); with no token held,
 *     the same single fetch without `Authorization`.
 * 65. `previewPairing` resolves a 200 with the `PairingPreview` verbatim and
 *     `approvePairing` a 200 with the `Device` verbatim: the resolved value.
 * 66. Both map a refusal to an `ApiError` without unpairing: per operation,
 *     class, `status` and `code`, and a `message` not repeating the server's
 *     text, for a 400, the server's own 401 `unauthorized`, a 403, a 404, a
 *     409, a 500 and a 201 (not the contract's 200); a non-JSON 502 maps to
 *     `unknown`; the number of calls to `onUnauthorized` is zero throughout.
 * 67. Both read the wait of a 429: per operation, `retryAfterSeconds` (30) for
 *     `Retry-After: 30`, and undefined with no header.
 * 68. Both take the `base` prefix: per operation, the fetched URL with `base`
 *     set to an Ingress prefix.
 * 69. Both forward the caller's abort signal and let an abort through: per
 *     operation, the `signal` of the fetch init, and the rejection is the very
 *     object `fetch` rejected with, not an `ApiError`.
 * 70. `startScan` posts an empty scan request behind the admin token (#11):
 *     the number of fetch calls (one), the fetched URL (`/api/v1/admin/scan`),
 *     the `method` (`POST`), the JSON-decoded body (`{}`: every library,
 *     incremental), the `Content-Type` and `Accept` headers, the
 *     `Authorization` header (`Bearer <admin token>`, not the held device
 *     token), and the number of calls to `getToken` and `onUnauthorized`
 *     (zero). `getScanStatus` gets the status the same way: the fetched URL
 *     (`/api/v1/admin/scan/status`), the `method` (`GET`, or fetch's default),
 *     the `Accept` and `Authorization` headers, and the same zero counts. Both
 *     send the admin token when no device token is held.
 * 71. `startScan` resolves a 202 and `getScanStatus` a 200 with the
 *     `ScanStatus` verbatim: the resolved value.
 * 72. Both map a refusal to an `ApiError` without unpairing: per operation,
 *     class, `status` and `code`, and a `message` not repeating the server's
 *     text, for a 400, the server's own 401 `unauthorized`, a 403, a 409
 *     `scan_in_progress`, a 421, a 500 and the other 2xx (`startScan`'s 200,
 *     `getScanStatus`'s 202); a non-JSON 502 maps to `unknown`; the number of
 *     calls to `onUnauthorized` and to `getToken` is zero throughout.
 * 73. Both refuse an empty admin token locally: the rejection's class,
 *     `status` (401) and `code` (`unauthorized`), and the number of calls to
 *     `fetch`, `getToken` and `onUnauthorized` (zero).
 * 74. Both keep the admin token out of the URL, web storage and the console:
 *     the fetched URLs, every stored key and value, the `Storage.setItem`
 *     calls, and the number of `console` calls, over an answered and a
 *     refused request.
 * 75. Both take the `base` prefix: the fetched URL with `base` set to an
 *     Ingress prefix.
 * 76. Both forward the caller's abort signal and let an abort through: the
 *     `signal` of the fetch init, and the rejection is the very object `fetch`
 *     rejected with, not an `ApiError`.
 *
 * Out of scope: the response body's shape (the server is trusted to answer per
 * the contract; the generated types describe it), and retries, which the
 * client does not make (the pairing poll's backoff is tested in
 * `pairing.test.ts`).
 */
import type { components } from "@media-player/api-client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { jsonResponse, urlOf } from "../testing/fixtures";
import {
  ApiError,
  UNAUTHORIZED_CODE,
  createApiClient,
  isUnpaired,
} from "./client";

/** A movie as `getMovie` answers it. */
type Movie = components["schemas"]["Movie"];

/** An episode as `getEpisode` answers it. */
type Episode = components["schemas"]["Episode"];

/** A signed stream URL as `createStreamUrl` answers it. */
type StreamUrl = components["schemas"]["StreamUrl"];

/** The device token every request in these tests carries unless a test says otherwise. */
const TOKEN = "device-token-0123";

/** The probed media details both fixture titles share. */
const MEDIA_INFO: Movie["mediaInfo"] = {
  container: "mp4",
  videoCodec: "h264",
  audioCodec: "aac",
  durationSeconds: 5460.5,
  width: 1920,
  height: 1080,
  playable: true,
  audioTracks: [],
  subtitleTracks: [],
};

/** The movie the fake server answers `getMovie` with. */
const MOVIE: Movie = {
  id: "42",
  libraryId: "lib-1",
  title: "The Third Man",
  mediaInfo: MEDIA_INFO,
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The episode the fake server answers `getEpisode` with. */
const EPISODE: Episode = {
  id: "7",
  seriesId: "series-1",
  seasonId: "season-4",
  seasonNumber: 4,
  episodeNumber: 1,
  title: "The Wench Is Dead",
  seriesTitle: "Inspector Morse",
  mediaInfo: MEDIA_INFO,
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The stream URL the fake server answers `createStreamUrl` with. */
const STREAM: StreamUrl = {
  url: "/stream/v1.client-test.sig",
  expiresAt: "2026-08-14T22:15:00Z",
};

/** A server error message no client-side text should ever repeat. */
const SERVER_MESSAGE = "no movie with that identifier (server-side detail)";

/** The console methods a stray log of the token or a stream URL could go through. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

afterEach(() => {
  vi.restoreAllMocks();
});

/** What one fetch call asked for, normalised from its arguments. */
interface SeenRequest {
  /** The URL as passed to fetch. */
  url: string;
  /** The request headers, whatever form the init gave them in. */
  headers: Headers;
  /** The abort signal the init carried, if any. */
  signal: AbortSignal | null | undefined;
  /** The HTTP method the init named; undefined means fetch's default `GET`. */
  method: string | undefined;
  /** The request body the init carried, if any. */
  body: RequestInit["body"];
  /** The init's `keepalive` flag; undefined when the init did not set it. */
  keepalive: boolean | undefined;
}

/**
 * Reads the `index`th call of a fetch mock back as a {@link SeenRequest}.
 *
 * @param fetchMock - The mock passed to the client as `fetch`.
 * @param index - Which call to read, zero-based.
 * @returns The URL, headers, signal, method and body of that call.
 */
function seenRequest(
  fetchMock: ReturnType<typeof vi.fn<typeof fetch>>,
  index: number,
): SeenRequest {
  const call = fetchMock.mock.calls[index];
  if (call === undefined) {
    throw new Error(`expected fetch call #${index}`);
  }
  const [input, init] = call;
  return {
    url: urlOf(input),
    headers: new Headers(init?.headers),
    signal: init?.signal,
    method: init?.method,
    body: init?.body,
    keepalive: init?.keepalive,
  };
}

/**
 * Parses a request body the client sent as JSON text, failing the test when
 * it sent anything else (a missing body, a Blob, a FormData).
 *
 * @param body - The body of a {@link SeenRequest}.
 * @returns The parsed JSON.
 * @throws Error when the body is not a string.
 */
function jsonBody(body: RequestInit["body"]): unknown {
  if (typeof body !== "string") {
    throw new Error(`expected a JSON text body, got ${typeof body}`);
  }
  return JSON.parse(body);
}

/**
 * Awaits a promise that must reject and returns what it rejected with.
 *
 * @param promise - The promise expected to reject.
 * @returns The rejection reason.
 */
async function rejectionOf(promise: Promise<unknown>): Promise<unknown> {
  try {
    await promise;
  } catch (error) {
    return error;
  }
  throw new Error("expected the promise to reject");
}

describe("createApiClient", () => {
  it("fetches a movie with the bearer token and JSON accept header and resolves its body", async () => {
    // Asserts: fetched URL, Authorization and Accept headers, resolved body.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    const movie = await client.getMovie("42");

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/movies/42");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(movie).toEqual(MOVIE);
  });

  it("fetches an episode from the episodes path and resolves its body", async () => {
    // Asserts: fetched URL, resolved body.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, EPISODE),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    const episode = await client.getEpisode("7");

    expect(seenRequest(fetchMock, 0).url).toBe("/api/v1/episodes/7");
    expect(episode).toEqual(EPISODE);
  });

  it("asks for a stream URL under the item's type and id and resolves it", async () => {
    // Asserts: fetched URL, Authorization header, resolved body.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, STREAM),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    const stream = await client.createStreamUrl("episode", "7");

    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/items/episode/7/stream-url");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
    expect(stream).toEqual(STREAM);
  });

  it("percent-encodes an identifier holding a slash and a space into the path", async () => {
    // Asserts: fetched URL of getMovie and createStreamUrl for id "a/b c".
    const fetchMock = vi.fn<typeof fetch>(async (input) =>
      (input instanceof Request ? input.url : input.toString()).includes(
        "stream-url",
      )
        ? jsonResponse(200, STREAM)
        : jsonResponse(200, MOVIE),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.getMovie("a/b c");
    await client.createStreamUrl("movie", "a/b c");

    expect(seenRequest(fetchMock, 0).url).toBe("/api/v1/movies/a%2Fb%20c");
    expect(seenRequest(fetchMock, 1).url).toBe(
      "/api/v1/items/movie/a%2Fb%20c/stream-url",
    );
  });

  it("never puts the device token into the URL", async () => {
    // Asserts: the fetched URL does not contain the token.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, STREAM),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.createStreamUrl("movie", "42");

    expect(seenRequest(fetchMock, 0).url).not.toContain(TOKEN);
  });

  it("reads the token afresh for every request", async () => {
    // Asserts: the Authorization header of two requests, after the token changed.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    let current = "first-token";
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => current,
    });

    await client.getMovie("42");
    current = "second-token";
    await client.getMovie("42");

    expect(seenRequest(fetchMock, 0).headers.get("Authorization")).toBe(
      "Bearer first-token",
    );
    expect(seenRequest(fetchMock, 1).headers.get("Authorization")).toBe(
      "Bearer second-token",
    );
  });

  it("forwards the caller's abort signal to fetch", async () => {
    // Asserts: the signal of the fetch init is the caller's signal.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, STREAM),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });
    const controller = new AbortController();

    await client.createStreamUrl("movie", "42", controller.signal);

    expect(seenRequest(fetchMock, 0).signal).toBe(controller.signal);
  });

  it.each([
    { status: 404, code: "not_found", call: "getMovie" },
    { status: 409, code: "not_playable", call: "createStreamUrl" },
  ] as const)(
    "rejects a $status from $call with an ApiError carrying the status and code but not the server's message",
    async ({ status, code, call }) => {
      // Asserts: error class and name, status, code, message not repeating the server text.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(status, { code, message: SERVER_MESSAGE }),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const error = await rejectionOf(
        call === "getMovie"
          ? client.getMovie("42")
          : client.createStreamUrl("movie", "42"),
      );

      expect(error).toBeInstanceOf(ApiError);
      expect(error).toBeInstanceOf(Error);
      const apiError = error as ApiError;
      expect(apiError.name).toBe("ApiError");
      expect(apiError.status).toBe(status);
      expect(apiError.code).toBe(code);
      expect(apiError.message).not.toContain(SERVER_MESSAGE);
    },
  );

  it.each([
    {
      label: "a non-JSON body",
      body: () => new Response("<html>Bad Gateway</html>", { status: 502 }),
    },
    {
      label: "a JSON body without a code",
      body: () => jsonResponse(500, { message: SERVER_MESSAGE }),
    },
    {
      label: "a JSON body whose code is not a string",
      body: () => jsonResponse(500, { code: 17 }),
    },
  ])(
    "maps an error response with $label to the code unknown",
    async ({ body }) => {
      // Asserts: error class, status equals the HTTP status, code is "unknown".
      const fetchMock = vi.fn<typeof fetch>(async () => body());
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });
      const expectedStatus = body().status;

      const error = await rejectionOf(client.getMovie("42"));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(expectedStatus);
      expect((error as ApiError).code).toBe("unknown");
    },
  );

  it("reports a 401 to onUnauthorized once and rejects with an ApiError 401", async () => {
    // Asserts: error status and code, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized,
    });

    const error = await rejectionOf(client.createStreamUrl("movie", "42"));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("still rejects a 401 with an ApiError when no onUnauthorized is given", async () => {
    // Asserts: error class and status.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(401, { code: "unauthorized" }),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    const error = await rejectionOf(client.getMovie("42"));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
  });

  it("rejects as unauthorized without fetching when there is no token", async () => {
    // Asserts: number of fetch calls, error status and code, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      onUnauthorized,
    });

    const error = await rejectionOf(client.getMovie("42"));

    expect(fetchMock).not.toHaveBeenCalled();
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it.each([
    {
      label: "a network TypeError",
      make: () => new TypeError("Failed to fetch"),
    },
    {
      label: "an AbortError",
      make: () => new DOMException("The operation was aborted.", "AbortError"),
    },
  ])(
    "lets $label through as the same object, not an ApiError",
    async ({ make }) => {
      // Asserts: the rejection is the identical object fetch rejected with; not an ApiError.
      const failure = make();
      const fetchMock = vi.fn<typeof fetch>(async () => {
        throw failure;
      });
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const error = await rejectionOf(client.createStreamUrl("movie", "42"));

      expect(error).toBe(failure);
      expect(error).not.toBeInstanceOf(ApiError);
    },
  );

  it("writes nothing to the console on success or failure", async () => {
    // Asserts: total calls to console.log/info/warn/error/debug is zero.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const responses = [
      jsonResponse(200, MOVIE),
      jsonResponse(200, STREAM),
      jsonResponse(404, { code: "not_found", message: SERVER_MESSAGE }),
      jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
      new Response("not json", { status: 500 }),
    ];
    const fetchMock = vi.fn<typeof fetch>(async () => {
      const next = responses.shift();
      if (next === undefined) {
        throw new TypeError("Failed to fetch");
      }
      return next;
    });
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized: () => undefined,
    });

    await client.getMovie("42");
    await client.createStreamUrl("movie", "42");
    await rejectionOf(client.getMovie("42"));
    await rejectionOf(client.createStreamUrl("movie", "42"));
    await rejectionOf(client.getEpisode("7"));
    await rejectionOf(client.getEpisode("7"));

    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it.each([
    { id: ".", call: "getMovie" },
    { id: "..", call: "getMovie" },
    { id: "", call: "getMovie" },
    { id: ".", call: "getEpisode" },
    { id: "..", call: "getEpisode" },
    { id: "", call: "getEpisode" },
    { id: ".", call: "createStreamUrl" },
    { id: "..", call: "createStreamUrl" },
    { id: "", call: "createStreamUrl" },
  ] as const)(
    "refuses the id $id on $call as invalid_request without reading the token or fetching",
    async ({ id, call }) => {
      // Asserts: error class, status 400, code invalid_request; fetch, getToken and onUnauthorized call counts are zero.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, MOVIE),
      );
      const getToken = vi.fn(() => TOKEN);
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken,
        onUnauthorized,
      });

      const error = await rejectionOf(
        call === "getMovie"
          ? client.getMovie(id)
          : call === "getEpisode"
            ? client.getEpisode(id)
            : client.createStreamUrl("movie", id),
      );

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(400);
      expect((error as ApiError).code).toBe("invalid_request");
      expect(fetchMock).not.toHaveBeenCalled();
      expect(getToken).not.toHaveBeenCalled();
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );
});

/** A WebVTT body as `getSubtitle` answers it, with a cue so it is not just the header. */
const SUBTITLE_BODY = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n";

/**
 * Builds a 200 response carrying a WebVTT body, the way the server answers
 * `getSubtitle`.
 *
 * @param body - The WebVTT text.
 * @returns The response.
 */
function vttResponse(body: string): Response {
  return new Response(body, {
    status: 200,
    headers: { "Content-Type": "text/vtt" },
  });
}

describe("createApiClient getSubtitle", () => {
  it("fetches a subtitle with the bearer token and a WebVTT accept header and resolves its text", async () => {
    // Asserts: fetched URL, Authorization and Accept headers, forwarded signal, resolved string.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      vttResponse(SUBTITLE_BODY),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });
    const controller = new AbortController();

    const text = await client.getSubtitle("sb_en-1", controller.signal);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/subtitles/sb_en-1");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
    expect(request.headers.get("Accept")).toBe("text/vtt");
    expect(request.signal).toBe(controller.signal);
    expect(text).toBe(SUBTITLE_BODY);
  });

  it("percent-encodes the subtitle id into the path", async () => {
    // Asserts: fetched URL for id "a/b c".
    const fetchMock = vi.fn<typeof fetch>(async () =>
      vttResponse(SUBTITLE_BODY),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.getSubtitle("a/b c");

    expect(seenRequest(fetchMock, 0).url).toBe("/api/v1/subtitles/a%2Fb%20c");
  });

  it("rejects a 404 with an ApiError carrying the status and code", async () => {
    // Asserts: error class, status, code, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(404, { code: "not_found", message: SERVER_MESSAGE }),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized,
    });

    const error = await rejectionOf(client.getSubtitle("sb_en-1"));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(404);
    expect((error as ApiError).code).toBe("not_found");
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("reports a 401 to onUnauthorized once and rejects with an ApiError 401", async () => {
    // Asserts: error status and code, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized,
    });

    const error = await rejectionOf(client.getSubtitle("sb_en-1"));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("rejects as unauthorized without fetching when there is no token", async () => {
    // Asserts: number of fetch calls, error status and code.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      vttResponse(SUBTITLE_BODY),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const error = await rejectionOf(client.getSubtitle("sb_en-1"));

    expect(fetchMock).not.toHaveBeenCalled();
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
  });

  it.each([{ id: "." }, { id: ".." }, { id: "" }])(
    "refuses the subtitle id $id as invalid_request without fetching",
    async ({ id }) => {
      // Asserts: error class, status 400, code invalid_request; fetch call count is zero.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        vttResponse(SUBTITLE_BODY),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const error = await rejectionOf(client.getSubtitle(id));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(400);
      expect((error as ApiError).code).toBe("invalid_request");
      expect(fetchMock).not.toHaveBeenCalled();
    },
  );
});

/** The device token and device a 200 from `claimPairing` carries. */
type DeviceToken = components["schemas"]["DeviceToken"];

/** The body of a 202 from `claimPairing`. */
type PairingPending = components["schemas"]["PairingPending"];

/** The long secret `startPairing` hands the device; never allowed into a URL or a log. */
const DEVICE_CODE = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN";

/** The token and device the fake server answers an approved claim with. */
const ISSUED: DeviceToken = {
  token: "mpt_7Fq2LxV9nR4sYb1KdW8jHcZ0aTgE",
  device: { id: "device-1", name: "Living room iPad" },
};

/** The body the fake server answers a still-waiting claim with. */
const PENDING: PairingPending = {
  expiresAt: "2026-11-14T12:10:00Z",
  pollIntervalSeconds: 5,
};

/**
 * Builds a 429 the way the server answers a claim polled too fast.
 *
 * @param retryAfter - The `Retry-After` header value, or undefined to send none.
 * @returns The response.
 */
function tooManyRequests(retryAfter: string | undefined): Response {
  const headers = new Headers({ "Content-Type": "application/json" });
  if (retryAfter !== undefined) {
    headers.set("Retry-After", retryAfter);
  }
  return new Response(
    JSON.stringify({ code: "rate_limited", message: SERVER_MESSAGE }),
    { status: 429, headers },
  );
}

describe("createApiClient claimPairing", () => {
  it("posts the device code as JSON with no Authorization header even when a token is held", async () => {
    // Asserts: fetched URL, method, decoded body, Content-Type, Accept, no Authorization.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, ISSUED),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.claimPairing(DEVICE_CODE);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/pairing/claim");
    expect(request.method).toBe("POST");
    expect(jsonBody(request.body)).toEqual({
      deviceCode: DEVICE_CODE,
    });
    expect(request.headers.get("Content-Type")).toBe("application/json");
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(request.headers.has("Authorization")).toBe(false);
  });

  it("claims without a held token and never reports the device as unpaired", async () => {
    // Asserts: fetch call count, resolved status, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, ISSUED),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      onUnauthorized,
    });

    const result = await client.claimPairing(DEVICE_CODE);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(result.status).toBe("approved");
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("resolves a 200 as approved carrying the issued token verbatim", async () => {
    // Asserts: the resolved ClaimResult equals { status: "approved", token: body }.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, ISSUED),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const result = await client.claimPairing(DEVICE_CODE);

    expect(result).toEqual({ status: "approved", token: ISSUED });
  });

  it("resolves a 202 as pending carrying the poll interval and expiry verbatim", async () => {
    // Asserts: the resolved ClaimResult equals { status: "pending", pending: body }.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(202, PENDING),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const result = await client.claimPairing(DEVICE_CODE);

    expect(result).toEqual({ status: "pending", pending: PENDING });
  });

  it.each([
    { status: 404, code: "not_found" },
    { status: 400, code: "invalid_request" },
  ])(
    "rejects a $status claim with an ApiError carrying the status and code",
    async ({ status, code }) => {
      // Asserts: error class, status, code, message not repeating the server text.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(status, { code, message: SERVER_MESSAGE }),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
      });

      const error = await rejectionOf(client.claimPairing(DEVICE_CODE));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(status);
      expect((error as ApiError).code).toBe(code);
      expect((error as ApiError).message).not.toContain(SERVER_MESSAGE);
    },
  );

  it("reads a delta-seconds Retry-After on a 429 into retryAfterSeconds", async () => {
    // Asserts: error class, status 429, code, retryAfterSeconds is 7.
    const fetchMock = vi.fn<typeof fetch>(async () => tooManyRequests("7"));
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const error = await rejectionOf(client.claimPairing(DEVICE_CODE));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(429);
    expect((error as ApiError).code).toBe("rate_limited");
    expect((error as ApiError).retryAfterSeconds).toBe(7);
  });

  it("reads a delta-seconds Retry-After with surrounding whitespace", async () => {
    // Asserts: status 429, retryAfterSeconds is 12.
    const fetchMock = vi.fn<typeof fetch>(async () => tooManyRequests(" 12 "));
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const error = await rejectionOf(client.claimPairing(DEVICE_CODE));

    expect((error as ApiError).status).toBe(429);
    expect((error as ApiError).retryAfterSeconds).toBe(12);
  });

  it("ignores a Retry-After on a status other than 429", async () => {
    // Asserts: error class, status 503, code, retryAfterSeconds is undefined.
    const fetchMock = vi.fn<typeof fetch>(
      async () =>
        new Response(
          JSON.stringify({ code: "unavailable", message: SERVER_MESSAGE }),
          {
            status: 503,
            headers: {
              "Content-Type": "application/json",
              "Retry-After": "30",
            },
          },
        ),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const error = await rejectionOf(client.claimPairing(DEVICE_CODE));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(503);
    expect((error as ApiError).code).toBe("unavailable");
    expect((error as ApiError).retryAfterSeconds).toBeUndefined();
  });

  it.each([
    { label: "no Retry-After header", retryAfter: undefined },
    { label: "a Retry-After that is not a number", retryAfter: "soon" },
    { label: "a fractional Retry-After", retryAfter: "1.5" },
    {
      label: "an HTTP-date Retry-After",
      retryAfter: "Sat, 14 Nov 2026 12:00:30 GMT",
    },
  ])(
    "leaves retryAfterSeconds undefined on a 429 with $label",
    async ({ retryAfter }) => {
      // Asserts: error class, status 429, retryAfterSeconds is undefined.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        tooManyRequests(retryAfter),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
      });

      const error = await rejectionOf(client.claimPairing(DEVICE_CODE));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(429);
      expect((error as ApiError).retryAfterSeconds).toBeUndefined();
    },
  );

  it("carries retryAfterSeconds from ApiError's third argument and leaves it undefined without one", () => {
    // Asserts: retryAfterSeconds of an ApiError built with and without a third argument.
    expect(new ApiError(429, "rate_limited", 12).retryAfterSeconds).toBe(12);
    expect(new ApiError(404, "not_found").retryAfterSeconds).toBeUndefined();
  });

  it("never puts the device code into the URL", async () => {
    // Asserts: the fetched URL does not contain the device code.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(202, PENDING),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    await client.claimPairing(DEVICE_CODE);

    expect(seenRequest(fetchMock, 0).url).not.toContain(DEVICE_CODE);
  });

  it("writes nothing to the console on approved, pending or refused claims", async () => {
    // Asserts: total calls to console.log/info/warn/error/debug is zero.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const responses = [
      jsonResponse(202, PENDING),
      jsonResponse(200, ISSUED),
      jsonResponse(404, { code: "not_found", message: SERVER_MESSAGE }),
      tooManyRequests("7"),
      new Response("not json", { status: 500 }),
    ];
    const fetchMock = vi.fn<typeof fetch>(async () => {
      const next = responses.shift();
      if (next === undefined) {
        throw new TypeError("Failed to fetch");
      }
      return next;
    });
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      onUnauthorized: () => undefined,
    });

    await client.claimPairing(DEVICE_CODE);
    await client.claimPairing(DEVICE_CODE);
    await rejectionOf(client.claimPairing(DEVICE_CODE));
    await rejectionOf(client.claimPairing(DEVICE_CODE));
    await rejectionOf(client.claimPairing(DEVICE_CODE));
    await rejectionOf(client.claimPairing(DEVICE_CODE));

    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("forwards the caller's abort signal to fetch", async () => {
    // Asserts: the signal of the fetch init is the caller's signal.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(202, PENDING),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });
    const controller = new AbortController();

    await client.claimPairing(DEVICE_CODE, controller.signal);

    expect(seenRequest(fetchMock, 0).signal).toBe(controller.signal);
  });
});

/** An open pairing attempt as `startPairing` answers it. */
type PairingSession = components["schemas"]["PairingSession"];

/** The label this device asks to be paired under. */
const DEVICE_NAME = "Living room iPad";

/** The pairing attempt the fake server answers `startPairing` with. */
const SESSION: PairingSession = {
  userCode: "KRPD-9F4T",
  deviceCode: DEVICE_CODE,
  expiresAt: "2026-11-14T12:10:00Z",
  pollIntervalSeconds: 5,
};

describe("createApiClient startPairing", () => {
  it("posts the device name as JSON with no Authorization header and never reads the token", async () => {
    // Asserts: fetched URL, method, decoded body, Content-Type, Accept, no Authorization, getToken and onUnauthorized call counts.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, SESSION),
    );
    const getToken = vi.fn(() => TOKEN);
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken,
      onUnauthorized,
    });

    await client.startPairing(DEVICE_NAME);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/pairing");
    expect(request.method).toBe("POST");
    expect(jsonBody(request.body)).toEqual({
      deviceName: DEVICE_NAME,
    });
    expect(request.headers.get("Content-Type")).toBe("application/json");
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(request.headers.has("Authorization")).toBe(false);
    expect(getToken).not.toHaveBeenCalled();
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("starts pairing when no token is held and never reports the device as unpaired", async () => {
    // Asserts: fetch call count, resolved deviceCode, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, SESSION),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      onUnauthorized,
    });

    const session = await client.startPairing(DEVICE_NAME);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(session.deviceCode).toBe(DEVICE_CODE);
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("resolves a 201 with the pairing session verbatim", async () => {
    // Asserts: resolved userCode, deviceCode, expiresAt and pollIntervalSeconds equal the body's.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, SESSION),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const session = await client.startPairing(DEVICE_NAME);

    expect(session).toEqual(SESSION);
  });

  it.each([
    { status: 400, code: "invalid_request" },
    { status: 421, code: "misdirected_request" },
    { status: 500, code: "internal" },
    // Only the contract's 201 opens an attempt; another 2xx is not a session.
    { status: 200, code: "unexpected" },
  ])(
    "rejects a $status with an ApiError carrying the status and code",
    async ({ status, code }) => {
      // Asserts: error class, status, code, message not repeating the server text.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(status, { code, message: SERVER_MESSAGE }),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
      });

      const error = await rejectionOf(client.startPairing(DEVICE_NAME));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(status);
      expect((error as ApiError).code).toBe(code);
      expect((error as ApiError).message).not.toContain(SERVER_MESSAGE);
    },
  );

  it("maps an error response with a non-JSON body to the code unknown", async () => {
    // Asserts: error class, status 502, code "unknown".
    const fetchMock = vi.fn<typeof fetch>(
      async () => new Response("<html>Bad Gateway</html>", { status: 502 }),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const error = await rejectionOf(client.startPairing(DEVICE_NAME));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(502);
    expect((error as ApiError).code).toBe("unknown");
  });

  it("reads a delta-seconds Retry-After on a 429 into retryAfterSeconds", async () => {
    // Asserts: error class, status 429, code, retryAfterSeconds is 30.
    const fetchMock = vi.fn<typeof fetch>(async () => tooManyRequests("30"));
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const error = await rejectionOf(client.startPairing(DEVICE_NAME));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(429);
    expect((error as ApiError).code).toBe("rate_limited");
    expect((error as ApiError).retryAfterSeconds).toBe(30);
  });

  it("ignores a Retry-After on a status other than 429", async () => {
    // Asserts: error class, status 503, code, retryAfterSeconds is undefined.
    const fetchMock = vi.fn<typeof fetch>(
      async () =>
        new Response(
          JSON.stringify({ code: "unavailable", message: SERVER_MESSAGE }),
          {
            status: 503,
            headers: {
              "Content-Type": "application/json",
              "Retry-After": "30",
            },
          },
        ),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });

    const error = await rejectionOf(client.startPairing(DEVICE_NAME));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(503);
    expect((error as ApiError).code).toBe("unavailable");
    expect((error as ApiError).retryAfterSeconds).toBeUndefined();
  });

  it("rejects a 401 with an ApiError without calling onUnauthorized", async () => {
    // Asserts: error class, status 401, code, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized,
    });

    const error = await rejectionOf(client.startPairing(DEVICE_NAME));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("forwards the caller's abort signal to fetch", async () => {
    // Asserts: the signal of the fetch init is the caller's signal.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, SESSION),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });
    const controller = new AbortController();

    await client.startPairing(DEVICE_NAME, controller.signal);

    expect(seenRequest(fetchMock, 0).signal).toBe(controller.signal);
  });

  it("lets fetch's abort error through as the same object, not an ApiError", async () => {
    // Asserts: the rejection is the identical object fetch rejected with; not an ApiError.
    const failure = new DOMException(
      "The operation was aborted.",
      "AbortError",
    );
    const fetchMock = vi.fn<typeof fetch>(async () => {
      throw failure;
    });
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });
    const controller = new AbortController();
    controller.abort();

    const error = await rejectionOf(
      client.startPairing(DEVICE_NAME, controller.signal),
    );

    expect(error).toBe(failure);
    expect(error).not.toBeInstanceOf(ApiError);
  });
});

/** An approved pairing attempt as `issuePairing` answers it. */
type IssuedPairing = components["schemas"]["IssuedPairing"];

/** The operator's admin token; distinct from {@link TOKEN} so a mix-up shows. */
const ADMIN_TOKEN = "admin-token-9c4e71b2";

/** The approved attempt the fake server answers `issuePairing` with. */
const ISSUED_PAIRING: IssuedPairing = {
  deviceCode: DEVICE_CODE,
  expiresAt: "2026-11-14T12:10:00Z",
  device: { id: "device-2", name: DEVICE_NAME, pairedAt: null },
};

/**
 * Lists every value held in `localStorage` and `sessionStorage`.
 *
 * @returns The stored values, in no particular order.
 */
function storedValues(): string[] {
  const values: string[] = [];
  for (const storage of [localStorage, sessionStorage]) {
    for (let index = 0; index < storage.length; index += 1) {
      const key = storage.key(index);
      if (key !== null) {
        values.push(key, storage.getItem(key) ?? "");
      }
    }
  }
  return values;
}

describe("createApiClient issuePairing", () => {
  afterEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  it("posts the device name as JSON behind the admin token, not the held device token, and never reads the device token", async () => {
    // Asserts: fetched URL, method, decoded body, Content-Type, Accept, Authorization is the admin token, getToken call count.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, ISSUED_PAIRING),
    );
    const getToken = vi.fn(() => TOKEN);
    const client = createApiClient({ fetch: fetchMock, getToken });

    await client.issuePairing(DEVICE_NAME, ADMIN_TOKEN);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/admin/pairing");
    expect(request.method).toBe("POST");
    expect(jsonBody(request.body)).toEqual({
      deviceName: DEVICE_NAME,
    });
    expect(request.headers.get("Content-Type")).toBe("application/json");
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${ADMIN_TOKEN}`);
    expect(getToken).not.toHaveBeenCalled();
  });

  it("sends the admin token when this browser holds no device token", async () => {
    // Asserts: fetch call count, Authorization is the admin token, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, ISSUED_PAIRING),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      onUnauthorized,
    });

    await client.issuePairing(DEVICE_NAME, ADMIN_TOKEN);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(seenRequest(fetchMock, 0).headers.get("Authorization")).toBe(
      `Bearer ${ADMIN_TOKEN}`,
    );
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("resolves a 201 with the issued pairing verbatim", async () => {
    // Asserts: resolved deviceCode, expiresAt and device equal the body's.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, ISSUED_PAIRING),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    const issued = await client.issuePairing(DEVICE_NAME, ADMIN_TOKEN);

    expect(issued).toEqual(ISSUED_PAIRING);
  });

  it.each([
    { status: 400, code: "invalid_request" },
    { status: 401, code: "unauthorized" },
    { status: 403, code: "forbidden" },
    { status: 421, code: "misdirected_request" },
    { status: 500, code: "internal" },
    // Only the contract's 201 opens an attempt; another 2xx is not an issued pairing.
    { status: 200, code: "unexpected" },
  ])(
    "rejects a $status with an ApiError carrying the status and code without calling onUnauthorized",
    async ({ status, code }) => {
      // Asserts: error class, status, code, message not repeating the server text, number of onUnauthorized calls.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(status, { code, message: SERVER_MESSAGE }),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(
        client.issuePairing(DEVICE_NAME, ADMIN_TOKEN),
      );

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(status);
      expect((error as ApiError).code).toBe(code);
      expect((error as ApiError).message).not.toContain(SERVER_MESSAGE);
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it("maps an error response with a non-JSON body to the code unknown", async () => {
    // Asserts: error class, status 502, code "unknown".
    const fetchMock = vi.fn<typeof fetch>(
      async () => new Response("<html>Bad Gateway</html>", { status: 502 }),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    const error = await rejectionOf(
      client.issuePairing(DEVICE_NAME, ADMIN_TOKEN),
    );

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(502);
    expect((error as ApiError).code).toBe("unknown");
  });

  it("refuses an empty admin token as unauthorized without fetching, reading the device token or reporting the device as unpaired", async () => {
    // Asserts: error class, status 401, code unauthorized; fetch, getToken and onUnauthorized call counts are zero.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, ISSUED_PAIRING),
    );
    const getToken = vi.fn(() => TOKEN);
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken,
      onUnauthorized,
    });

    const error = await rejectionOf(client.issuePairing(DEVICE_NAME, ""));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(fetchMock).not.toHaveBeenCalled();
    expect(getToken).not.toHaveBeenCalled();
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("keeps the admin token out of the URL, web storage and the console on issued and refused answers", async () => {
    // Asserts: fetched URLs, stored localStorage/sessionStorage keys and values, Storage.setItem calls, total console calls.
    localStorage.clear();
    sessionStorage.clear();
    const consoleSpies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const responses = [
      jsonResponse(201, ISSUED_PAIRING),
      jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
      jsonResponse(403, { code: "forbidden", message: SERVER_MESSAGE }),
      new Response("not json", { status: 500 }),
    ];
    const fetchMock = vi.fn<typeof fetch>(async () => {
      const next = responses.shift();
      if (next === undefined) {
        throw new TypeError("Failed to fetch");
      }
      return next;
    });
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized: () => undefined,
    });

    await client.issuePairing(DEVICE_NAME, ADMIN_TOKEN);
    await rejectionOf(client.issuePairing(DEVICE_NAME, ADMIN_TOKEN));
    await rejectionOf(client.issuePairing(DEVICE_NAME, ADMIN_TOKEN));
    await rejectionOf(client.issuePairing(DEVICE_NAME, ADMIN_TOKEN));
    await rejectionOf(client.issuePairing(DEVICE_NAME, ADMIN_TOKEN));

    expect(fetchMock).toHaveBeenCalledTimes(5);
    for (let index = 0; index < 5; index += 1) {
      expect(seenRequest(fetchMock, index).url).not.toContain(ADMIN_TOKEN);
    }
    expect(
      storedValues().filter((value) => value.includes(ADMIN_TOKEN)),
    ).toEqual([]);
    expect(
      setItem.mock.calls.filter((args) =>
        args.some((arg) => String(arg).includes(ADMIN_TOKEN)),
      ),
    ).toEqual([]);
    expect(consoleSpies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("forwards the caller's abort signal to fetch", async () => {
    // Asserts: the signal of the fetch init is the caller's signal.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, ISSUED_PAIRING),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });
    const controller = new AbortController();

    await client.issuePairing(DEVICE_NAME, ADMIN_TOKEN, controller.signal);

    expect(seenRequest(fetchMock, 0).signal).toBe(controller.signal);
  });

  it("lets fetch's abort error through as the same object, not an ApiError", async () => {
    // Asserts: the rejection is the identical object fetch rejected with; not an ApiError.
    const failure = new DOMException(
      "The operation was aborted.",
      "AbortError",
    );
    const fetchMock = vi.fn<typeof fetch>(async () => {
      throw failure;
    });
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });
    const controller = new AbortController();
    controller.abort();

    const error = await rejectionOf(
      client.issuePairing(DEVICE_NAME, ADMIN_TOKEN, controller.signal),
    );

    expect(error).toBe(failure);
    expect(error).not.toBeInstanceOf(ApiError);
  });
});

/** The prefix Home Assistant Ingress serves the app under, as `documentBase` derives it. */
const INGRESS_BASE = "/api/hassio_ingress/abc";

describe("createApiClient with a base", () => {
  it("prefixes the getMovie path with the base", async () => {
    // Asserts: fetched URL.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => TOKEN,
    });

    await client.getMovie("42");

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/movies/42`,
    );
  });

  it("prefixes the getSubtitle path with the base", async () => {
    // Asserts: fetched URL.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      vttResponse(SUBTITLE_BODY),
    );
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => TOKEN,
    });

    await client.getSubtitle("sb_en-1");

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/subtitles/sb_en-1`,
    );
  });

  it("prefixes the claimPairing path with the base", async () => {
    // Asserts: fetched URL.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(202, PENDING),
    );
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => null,
    });

    await client.claimPairing(DEVICE_CODE);

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/pairing/claim`,
    );
  });

  it("prefixes the startPairing path with the base", async () => {
    // Asserts: fetched URL.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, SESSION),
    );
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => null,
    });

    await client.startPairing(DEVICE_NAME);

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/pairing`,
    );
  });

  it("prefixes the issuePairing path with the base", async () => {
    // Asserts: fetched URL.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(201, ISSUED_PAIRING),
    );
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => TOKEN,
    });

    await client.issuePairing(DEVICE_NAME, ADMIN_TOKEN);

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/admin/pairing`,
    );
  });

  it("prefixes createStreamUrl's request and the signed url it resolves, leaving expiresAt alone", async () => {
    // Asserts: fetched URL, resolved url (prefixed) and expiresAt (unchanged).
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, STREAM),
    );
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => TOKEN,
    });

    const stream = await client.createStreamUrl("movie", "42");

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/items/movie/42/stream-url`,
    );
    expect(stream).toEqual({ ...STREAM, url: `${INGRESS_BASE}${STREAM.url}` });
  });
});

/**
 * Calls a function that must throw synchronously and returns what it threw.
 *
 * @param action - The call expected to throw.
 * @returns The thrown value.
 */
function thrownBy(action: () => unknown): unknown {
  try {
    action();
  } catch (error) {
    return error;
  }
  throw new Error("expected the call to throw");
}

describe("createApiClient imageUrl", () => {
  it("returns the getImage path for the id without fetching, reading the token or reporting the device as unpaired", () => {
    // Asserts: returned URL; fetch, getToken and onUnauthorized call counts are zero; URL holds no token.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    const getToken = vi.fn(() => TOKEN);
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken,
      onUnauthorized,
    });

    const url = client.imageUrl("img-42");

    expect(url).toBe("/api/v1/images/img-42");
    expect(url).not.toContain(TOKEN);
    expect(fetchMock).not.toHaveBeenCalled();
    expect(getToken).not.toHaveBeenCalled();
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("returns the same URL when no device token is held, since getImage is unauthenticated", () => {
    // Asserts: returned URL; onUnauthorized call count is zero.
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: vi.fn<typeof fetch>(),
      getToken: () => null,
      onUnauthorized,
    });

    expect(client.imageUrl("img-42")).toBe("/api/v1/images/img-42");
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it.each([
    { id: "a/b", encoded: "a%2Fb" },
    { id: "a b?#", encoded: "a%20b%3F%23" },
  ])("percent-encodes the id $id as $encoded", ({ id, encoded }) => {
    // Asserts: returned URL.
    const client = createApiClient({
      fetch: vi.fn<typeof fetch>(),
      getToken: () => TOKEN,
    });

    expect(client.imageUrl(id)).toBe(`/api/v1/images/${encoded}`);
  });

  it("prefixes the image URL with the base", () => {
    // Asserts: returned URL.
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: vi.fn<typeof fetch>(),
      getToken: () => TOKEN,
    });

    expect(client.imageUrl("img-42")).toBe(
      `${INGRESS_BASE}/api/v1/images/img-42`,
    );
  });

  it.each([{ id: "." }, { id: ".." }, { id: "" }])(
    "refuses the image id $id as invalid_request without fetching or reading the token",
    ({ id }) => {
      // Asserts: thrown error class, status 400, code invalid_request; fetch and getToken call counts are zero.
      const fetchMock = vi.fn<typeof fetch>();
      const getToken = vi.fn(() => TOKEN);
      const client = createApiClient({ fetch: fetchMock, getToken });

      const error = thrownBy(() => client.imageUrl(id));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(400);
      expect((error as ApiError).code).toBe("invalid_request");
      expect(fetchMock).not.toHaveBeenCalled();
      expect(getToken).not.toHaveBeenCalled();
    },
  );
});

/** A page of movies as `listMovies` answers it. */
type MovieList = components["schemas"]["MovieList"];

/** A page of series as `listSeries` answers it. */
type SeriesList = components["schemas"]["SeriesList"];

/** The titles in progress as `listContinueWatching` answers them. */
type ContinueWatchingList = components["schemas"]["ContinueWatchingList"];

/** One series with its seasons, as `getSeries` answers it. */
type Series = components["schemas"]["Series"];

/** The listing the fake server answers `listMovies` with. */
const MOVIE_LIST: MovieList = {
  items: [
    {
      id: "42",
      libraryId: "lib-1",
      title: "The Third Man",
      year: 1949,
      genres: ["Film noir"],
      addedAt: "2026-08-01T09:00:00Z",
    },
  ],
  total: 1,
};

/** The listing the fake server answers `listSeries` with. */
const SERIES_LIST: SeriesList = {
  items: [
    {
      id: "s-1",
      libraryId: "lib-1",
      title: "Inspector Morse",
      seasonCount: 8,
      episodeCount: 33,
      addedAt: "2026-08-01T09:00:00Z",
    },
  ],
  total: 1,
};

/** The listing the fake server answers `listContinueWatching` with. */
const CONTINUE_LIST: ContinueWatchingList = {
  items: [
    {
      itemType: "episode",
      itemId: "7",
      title: "The Wench Is Dead",
      seriesTitle: "Inspector Morse",
      seasonNumber: 4,
      episodeNumber: 1,
      positionSeconds: 1830.25,
      durationSeconds: 5460.5,
      updatedAt: "2026-08-14T20:15:00Z",
    },
  ],
  total: 1,
};

/** The series the fake server answers `getSeries` with. */
const SERIES: Series = {
  id: "s-1",
  libraryId: "lib-1",
  title: "Inspector Morse",
  seasonCount: 1,
  episodeCount: 1,
  description: "An Oxford detective inspector solves murders.",
  seasons: [
    {
      id: "season-4",
      seriesId: "s-1",
      number: 4,
      numberingMode: "season-relative",
      episodeCount: 1,
      episodes: [
        {
          id: "7",
          seriesId: "s-1",
          seasonId: "season-4",
          seasonNumber: 4,
          episodeNumber: 1,
          title: "The Wench Is Dead",
        },
      ],
    },
  ],
  addedAt: "2026-08-01T09:00:00Z",
  updatedAt: "2026-08-01T09:00:00Z",
};

/** The three listing operations, the path each fetches and the body the fake server answers. */
const LIST_OPERATIONS = [
  { call: "listMovies", path: "/api/v1/movies", body: MOVIE_LIST },
  { call: "listSeries", path: "/api/v1/series", body: SERIES_LIST },
  {
    call: "listContinueWatching",
    path: "/api/v1/continue-watching",
    body: CONTINUE_LIST,
  },
] as const;

describe("createApiClient library listings", () => {
  it.each(LIST_OPERATIONS)(
    "$call fetches $path with the bearer token and JSON accept header, forwards the signal and resolves the body",
    async ({ call, path, body }) => {
      // Asserts: fetch call count, fetched URL, Authorization and Accept headers, forwarded signal, resolved body.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, body),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });
      const controller = new AbortController();

      const listing = await client[call](controller.signal);

      expect(fetchMock).toHaveBeenCalledTimes(1);
      const request = seenRequest(fetchMock, 0);
      expect(request.url).toBe(path);
      expect(request.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
      expect(request.headers.get("Accept")).toBe("application/json");
      expect(request.signal).toBe(controller.signal);
      expect(listing).toEqual(body);
    },
  );

  it.each(LIST_OPERATIONS)(
    "$call prefixes $path with the base",
    async ({ call, path, body }) => {
      // Asserts: fetched URL.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, body),
      );
      const client = createApiClient({
        base: INGRESS_BASE,
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      await client[call]();

      expect(seenRequest(fetchMock, 0).url).toBe(`${INGRESS_BASE}${path}`);
    },
  );

  it.each(LIST_OPERATIONS)(
    "$call rejects a 500 with an ApiError carrying the status and code without calling onUnauthorized",
    async ({ call }) => {
      // Asserts: error class, status, code, number of onUnauthorized calls.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(500, { code: "internal", message: SERVER_MESSAGE }),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(client[call]());

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(500);
      expect((error as ApiError).code).toBe("internal");
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(LIST_OPERATIONS)(
    "$call reports a 401 to onUnauthorized once and rejects with an ApiError 401",
    async ({ call }) => {
      // Asserts: error class, status, code, number of onUnauthorized calls.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(client[call]());

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe("unauthorized");
      expect(onUnauthorized).toHaveBeenCalledTimes(1);
    },
  );
});

describe("createApiClient getSeries", () => {
  it("fetches a series with the bearer token and JSON accept header, forwards the signal and resolves its body", async () => {
    // Asserts: fetch call count, fetched URL, Authorization and Accept headers, forwarded signal, resolved body.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, SERIES),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });
    const controller = new AbortController();

    const series = await client.getSeries("s-1", controller.signal);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/series/s-1");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(request.signal).toBe(controller.signal);
    expect(series).toEqual(SERIES);
  });

  it("percent-encodes an identifier holding a slash and a space into the path", async () => {
    // Asserts: fetched URL for id "a/b c".
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, SERIES),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.getSeries("a/b c");

    expect(seenRequest(fetchMock, 0).url).toBe("/api/v1/series/a%2Fb%20c");
  });

  it("prefixes the getSeries path with the base", async () => {
    // Asserts: fetched URL.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, SERIES),
    );
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => TOKEN,
    });

    await client.getSeries("s-1");

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/series/s-1`,
    );
  });

  it("rejects a 404 with an ApiError carrying the status and code", async () => {
    // Asserts: error class, status, code, message not repeating the server text.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(404, { code: "not_found", message: SERVER_MESSAGE }),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    const error = await rejectionOf(client.getSeries("s-1"));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(404);
    expect((error as ApiError).code).toBe("not_found");
    expect((error as ApiError).message).not.toContain(SERVER_MESSAGE);
  });

  it("reports a 401 to onUnauthorized once and rejects with an ApiError 401", async () => {
    // Asserts: error class, status, code, number of onUnauthorized calls.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized,
    });

    const error = await rejectionOf(client.getSeries("s-1"));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it.each([{ id: "." }, { id: ".." }, { id: "" }])(
    "refuses the series id $id as invalid_request without reading the token or fetching",
    async ({ id }) => {
      // Asserts: error class, status 400, code invalid_request; fetch and getToken call counts are zero.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, SERIES),
      );
      const getToken = vi.fn(() => TOKEN);
      const client = createApiClient({ fetch: fetchMock, getToken });

      const error = await rejectionOf(client.getSeries(id));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(400);
      expect((error as ApiError).code).toBe("invalid_request");
      expect(fetchMock).not.toHaveBeenCalled();
      expect(getToken).not.toHaveBeenCalled();
    },
  );
});

/** A stored position as `upsertProgress` answers it. */
type Progress = components["schemas"]["Progress"];

/** The progress the fake server answers `upsertProgress` with. */
const PROGRESS: Progress = {
  itemType: "movie",
  itemId: "42",
  positionSeconds: 1830.25,
  durationSeconds: 5460.5,
  completed: false,
  updatedAt: "2026-08-14T20:15:00Z",
};

describe("createApiClient upsertProgress", () => {
  it("puts the position as exact JSON with the bearer token, forwards the signal, sets no keepalive and resolves the stored progress", async () => {
    // Asserts: fetch call count, fetched URL, method, Authorization/Content-Type/Accept headers, body text, signal, keepalive, resolved body.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, PROGRESS),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });
    const controller = new AbortController();

    const progress = await client.upsertProgress(
      "movie",
      "42",
      { positionSeconds: 1830.25 },
      { signal: controller.signal },
    );

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/progress/movie/42");
    expect(request.method).toBe("PUT");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
    expect(request.headers.get("Content-Type")).toBe("application/json");
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(request.body).toBe('{"positionSeconds":1830.25}');
    expect(request.signal).toBe(controller.signal);
    expect(request.keepalive ?? false).toBe(false);
    expect(progress).toEqual(PROGRESS);
  });

  it("sends completed when the update carries it, under the episode path", async () => {
    // Asserts: fetched URL; body text.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, { ...PROGRESS, itemType: "episode", itemId: "7" }),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.upsertProgress("episode", "7", {
      positionSeconds: 5460.5,
      completed: true,
    });

    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/progress/episode/7");
    expect(request.body).toBe('{"positionSeconds":5460.5,"completed":true}');
  });

  it.each([
    { label: "keepalive: true", options: { keepalive: true }, expected: true },
    {
      label: "keepalive: false",
      options: { keepalive: false },
      expected: false,
    },
    { label: "no options", options: undefined, expected: false },
  ])(
    "sets fetch's keepalive to $expected for $label",
    async ({ options, expected }) => {
      // Asserts: the init's keepalive (absent counts as false).
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, PROGRESS),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      await client.upsertProgress(
        "movie",
        "42",
        { positionSeconds: 12 },
        options,
      );

      expect(seenRequest(fetchMock, 0).keepalive ?? false).toBe(expected);
    },
  );

  it("percent-encodes an identifier holding a slash and a space into the path", async () => {
    // Asserts: fetched URL for id "a/b c".
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, PROGRESS),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.upsertProgress("movie", "a/b c", { positionSeconds: 12 });

    expect(seenRequest(fetchMock, 0).url).toBe(
      "/api/v1/progress/movie/a%2Fb%20c",
    );
  });

  it("prefixes the upsertProgress path with the base", async () => {
    // Asserts: fetched URL.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, PROGRESS),
    );
    const client = createApiClient({
      base: INGRESS_BASE,
      fetch: fetchMock,
      getToken: () => TOKEN,
    });

    await client.upsertProgress("movie", "42", { positionSeconds: 12 });

    expect(seenRequest(fetchMock, 0).url).toBe(
      `${INGRESS_BASE}/api/v1/progress/movie/42`,
    );
  });

  it("rejects as unauthorized without fetching when there is no token", async () => {
    // Asserts: fetch call count, error class, status and code, onUnauthorized call count.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, PROGRESS),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      onUnauthorized,
    });

    const error = await rejectionOf(
      client.upsertProgress("movie", "42", { positionSeconds: 12 }),
    );

    expect(fetchMock).not.toHaveBeenCalled();
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("reports a 401 to onUnauthorized once and rejects with an ApiError 401", async () => {
    // Asserts: fetch call count, error class, status and code, onUnauthorized call count.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
    );
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      onUnauthorized,
    });

    const error = await rejectionOf(
      client.upsertProgress("movie", "42", { positionSeconds: 12 }),
    );

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it.each([
    { status: 400, code: "invalid_request" },
    { status: 404, code: "not_found" },
  ])(
    "rejects a $status with an ApiError carrying the status and code without calling onUnauthorized",
    async ({ status, code }) => {
      // Asserts: error class, status, code, message not repeating the server text, onUnauthorized call count.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(status, { code, message: SERVER_MESSAGE }),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(
        client.upsertProgress("movie", "42", { positionSeconds: 99_999 }),
      );

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(status);
      expect((error as ApiError).code).toBe(code);
      expect((error as ApiError).message).not.toContain(SERVER_MESSAGE);
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each([{ id: "." }, { id: ".." }, { id: "" }])(
    "refuses the progress id $id as invalid_request without fetching",
    async ({ id }) => {
      // Asserts: error class, status 400, code invalid_request; fetch and onUnauthorized call counts are zero.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, PROGRESS),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(
        client.upsertProgress("movie", id, { positionSeconds: 12 }),
      );

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(400);
      expect((error as ApiError).code).toBe("invalid_request");
      expect(fetchMock).not.toHaveBeenCalled();
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it("writes nothing to the console on a stored or a refused update", async () => {
    // Asserts: total calls to console.log/info/warn/error/debug is zero.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const responses = [
      jsonResponse(200, PROGRESS),
      jsonResponse(400, { code: "invalid_request", message: SERVER_MESSAGE }),
    ];
    const fetchMock = vi.fn<typeof fetch>(async () => {
      const next = responses.shift();
      if (next === undefined) {
        throw new TypeError("Failed to fetch");
      }
      return next;
    });
    const client = createApiClient({ fetch: fetchMock, getToken: () => TOKEN });

    await client.upsertProgress("movie", "42", { positionSeconds: 12 });
    await rejectionOf(
      client.upsertProgress("movie", "42", { positionSeconds: 99_999 }),
    );
    await rejectionOf(
      client.upsertProgress("movie", "42", { positionSeconds: 12 }),
    );

    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("rejects with fetch's own error when the network fails", async () => {
    // Asserts: the rejection's identity; onUnauthorized call count.
    const failure = new TypeError("Failed to fetch");
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: async () => {
        throw failure;
      },
      getToken: () => TOKEN,
      onUnauthorized,
    });

    const error = await rejectionOf(
      client.upsertProgress(
        "movie",
        "42",
        { positionSeconds: 12 },
        { keepalive: true },
      ),
    );

    expect(error).toBe(failure);
    expect(onUnauthorized).not.toHaveBeenCalled();
  });
});

describe("createApiClient: a 401 that is not the server's own (#1331)", () => {
  it.each([
    {
      call: "getMovie",
      request: (client: ReturnType<typeof createApiClient>) =>
        client.getMovie("42"),
    },
    {
      call: "upsertProgress",
      request: (client: ReturnType<typeof createApiClient>) =>
        client.upsertProgress("movie", "42", { positionSeconds: 12 }),
    },
  ])(
    "$call reports a JSON 401 with the code unauthorized to onUnauthorized once",
    async ({ request }) => {
      // Asserts: error class, status 401, code unauthorized, number of onUnauthorized calls.
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: async () =>
          jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(request(client));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe("unauthorized");
      expect(onUnauthorized).toHaveBeenCalledTimes(1);
    },
  );

  it.each([
    {
      label: "a plain-text body",
      call: "getMovie",
      body: () =>
        new Response("401: Unauthorized", {
          status: 401,
          headers: { "Content-Type": "text/plain" },
        }),
      code: "unknown",
    },
    {
      label: "an HTML body",
      call: "upsertProgress",
      body: () =>
        new Response("<html>Unauthorized</html>", {
          status: 401,
          headers: { "Content-Type": "text/html" },
        }),
      code: "unknown",
    },
    {
      label: "a JSON body with another code",
      call: "upsertProgress",
      body: () => jsonResponse(401, { code: "session_expired" }),
      code: "session_expired",
    },
    {
      label: "a JSON body with no code",
      call: "getMovie",
      body: () => jsonResponse(401, { message: "Unauthorized" }),
      code: "unknown",
    },
  ])(
    "$call rejects a 401 with $label as an ordinary failure without calling onUnauthorized",
    async ({ call, body, code }) => {
      // Asserts: error class, status 401, code, number of onUnauthorized calls.
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: async () => body(),
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(
        call === "getMovie"
          ? client.getMovie("42")
          : client.upsertProgress("movie", "42", { positionSeconds: 12 }),
      );

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe(code);
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );
});

/** The token this browser holds after pairing again while a request was in flight. */
const REPLACEMENT_TOKEN = "device-token-4567";

describe("createApiClient: a late 401 for a token since replaced", () => {
  it.each([
    {
      call: "getMovie",
      request: (client: ReturnType<typeof createApiClient>) =>
        client.getMovie("42"),
    },
    {
      call: "upsertProgress",
      request: (client: ReturnType<typeof createApiClient>) =>
        client.upsertProgress("movie", "42", { positionSeconds: 12 }),
    },
  ])(
    "$call does not forget the new token when the old one's refusal arrives after it was replaced",
    async ({ request }) => {
      // Asserts: Authorization header sent, error class, status 401, code unauthorized, number of onUnauthorized calls.
      let held: string | null = TOKEN;
      const fetchMock = vi.fn<typeof fetch>(async () => {
        held = REPLACEMENT_TOKEN;
        return jsonResponse(401, {
          code: "unauthorized",
          message: SERVER_MESSAGE,
        });
      });
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => held,
        onUnauthorized,
      });

      const error = await rejectionOf(request(client));

      expect(seenRequest(fetchMock, 0).headers.get("Authorization")).toBe(
        `Bearer ${TOKEN}`,
      );
      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe("unauthorized");
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it("still reports the refusal when the token was cleared before it arrived", async () => {
    // Asserts: error class, status 401, code unauthorized, number of onUnauthorized calls.
    let held: string | null = TOKEN;
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: async () => {
        held = null;
        return jsonResponse(401, { code: "unauthorized" });
      },
      getToken: () => held,
      onUnauthorized,
    });

    const error = await rejectionOf(client.getMovie("42"));

    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it.each([
    {
      label: "a 500",
      body: () => jsonResponse(500, { code: "internal" }),
      status: 500,
      code: "internal",
    },
    {
      label: "a 404",
      body: () => jsonResponse(404, { code: "not_found" }),
      status: 404,
      code: "not_found",
    },
    {
      label: "a proxy's plain-text 401",
      body: () => new Response("401: Unauthorized", { status: 401 }),
      status: 401,
      code: "unknown",
    },
  ])("reads the token only once for $label", async ({ body, status, code }) => {
    // Asserts: number of getToken calls, error status and code, number of onUnauthorized calls.
    const getToken = vi.fn((): string | null => TOKEN);
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: async () => body(),
      getToken,
      onUnauthorized,
    });

    const error = await rejectionOf(client.getMovie("42"));

    expect(getToken).toHaveBeenCalledTimes(1);
    expect((error as ApiError).status).toBe(status);
    expect((error as ApiError).code).toBe(code);
    expect(onUnauthorized).not.toHaveBeenCalled();
  });
});

describe("isUnpaired", () => {
  it("answers true for the server's own 401 carrying UNAUTHORIZED_CODE", () => {
    // Asserts: isUnpaired's answer for ApiError(401, UNAUTHORIZED_CODE).
    expect(isUnpaired(new ApiError(401, UNAUTHORIZED_CODE))).toBe(true);
  });

  it.each([
    {
      label: "a 401 with another code",
      error: new ApiError(401, "session_expired"),
    },
    // A body with no code maps to "unknown", as a proxy's 401 does (#1331).
    {
      label: "a 401 with no code",
      error: new ApiError(401, "unknown"),
    },
    {
      label: "a 403 carrying UNAUTHORIZED_CODE",
      error: new ApiError(403, UNAUTHORIZED_CODE),
    },
    { label: "a plain Error", error: new Error("unauthorized") },
    { label: "a string", error: UNAUTHORIZED_CODE },
    { label: "undefined", error: undefined },
  ])("answers false for $label", ({ error }) => {
    // Asserts: isUnpaired's answer is false.
    expect(isUnpaired(error)).toBe(false);
  });
});

/** The path `probeIdentity` fetches: `listContinueWatching`'s, the cheapest authorised read. */
const PROBE_PATH = "/api/v1/continue-watching";

/**
 * Builds the 401 a proxy such as Home Assistant Ingress answers with: an HTML
 * page, so no contract `code`.
 *
 * @returns The response.
 */
function proxyHtml401(): Response {
  return new Response("<html><body>401 Unauthorized</body></html>", {
    status: 401,
    headers: { "Content-Type": "text/html" },
  });
}

/**
 * Marks a response as one the browser reached only by following a redirect,
 * as when a proxy sends the request to its login page. A `Response` built by
 * hand never reports one, so its `redirected` is overridden to read true.
 *
 * @param response - The response to mark.
 * @returns The same response, with `redirected` true.
 */
function redirected(response: Response): Response {
  Object.defineProperty(response, "redirected", { value: true });
  return response;
}

/**
 * Builds the server's own refusal of a request that carries no usable identity.
 *
 * @param status - The HTTP status; 401, as the server answers, by default.
 * @returns The response, whose JSON `code` is `unauthorized`.
 */
function unauthorizedAnswer(status = 401): Response {
  return jsonResponse(status, {
    code: "unauthorized",
    message: SERVER_MESSAGE,
  });
}

describe("createApiClient probeIdentity (#1583, #1588)", () => {
  it.each([
    { label: "at the root", base: undefined, url: PROBE_PATH },
    {
      label: "under an Ingress base",
      base: INGRESS_BASE,
      url: `${INGRESS_BASE}${PROBE_PATH}`,
    },
  ])(
    "sends one GET for continue watching $label with no token, never reading it, and resolves accepted on a 200",
    async ({ base, url }) => {
      // Asserts: fetch call count, fetched URL, method, Accept header, no Authorization, getToken and onUnauthorized call counts, resolved value.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, CONTINUE_LIST),
      );
      const getToken = vi.fn(() => TOKEN);
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        ...(base === undefined ? {} : { base }),
        fetch: fetchMock,
        getToken,
        onUnauthorized,
      });

      const answer = await client.probeIdentity();

      expect(answer).toBe("accepted");
      expect(fetchMock).toHaveBeenCalledTimes(1);
      const request = seenRequest(fetchMock, 0);
      expect(request.url).toBe(url);
      expect(request.method ?? "GET").toBe("GET");
      expect(request.headers.get("Accept")).toBe("application/json");
      expect(request.headers.has("Authorization")).toBe(false);
      expect(getToken).not.toHaveBeenCalled();
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each([
    {
      label: "the server's own 401 unauthorized",
      expected: "refused",
      answer: () => unauthorizedAnswer(),
    },
    {
      label: "a proxy's HTML 401",
      expected: "unreachable",
      answer: proxyHtml401,
    },
    {
      label: "a JSON 401 with no code",
      expected: "unreachable",
      answer: () => jsonResponse(401, { message: "Unauthorized" }),
    },
    {
      label: "a JSON 401 with another code",
      expected: "unreachable",
      answer: () => jsonResponse(401, { code: "session_expired" }),
    },
    {
      label: "a 401 unauthorized reached through a redirect",
      expected: "unreachable",
      answer: () => redirected(unauthorizedAnswer()),
    },
    {
      label: "a 403 carrying unauthorized",
      expected: "unreachable",
      answer: () => unauthorizedAnswer(403),
    },
    {
      label: "a 500",
      expected: "unreachable",
      answer: () =>
        jsonResponse(500, { code: "internal", message: SERVER_MESSAGE }),
    },
    {
      label: "a proxy's HTML 502",
      expected: "unreachable",
      answer: () =>
        new Response("<html><body>502 Bad Gateway</body></html>", {
          status: 502,
          headers: { "Content-Type": "text/html" },
        }),
    },
    {
      label: "a 204",
      expected: "unreachable",
      answer: () => new Response(null, { status: 204 }),
    },
    {
      label: "a 200 reached through a redirect",
      expected: "unreachable",
      answer: () => redirected(jsonResponse(200, CONTINUE_LIST)),
    },
    {
      label: "a 200 that is an HTML page",
      expected: "unreachable",
      answer: () =>
        new Response("<html><body>Welcome</body></html>", {
          status: 200,
          headers: { "Content-Type": "text/html" },
        }),
    },
    {
      label: "a 200 that declares no content type",
      expected: "unreachable",
      answer: () => new Response(null, { status: 200 }),
    },
  ])(
    "resolves $expected on $label without reading the token or calling onUnauthorized",
    async ({ answer, expected }) => {
      // Asserts: resolved value, fetch call count, getToken and onUnauthorized call counts.
      const fetchMock = vi.fn<typeof fetch>(async () => answer());
      const getToken = vi.fn(() => TOKEN);
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken,
        onUnauthorized,
      });

      const identity = await client.probeIdentity();

      expect(identity).toBe(expected);
      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(getToken).not.toHaveBeenCalled();
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each([
    {
      label: "a network TypeError",
      make: () => new TypeError("Failed to fetch"),
    },
    {
      label: "an AbortError",
      make: () => new DOMException("The operation was aborted.", "AbortError"),
    },
  ])(
    "lets $label through as the same object, not an ApiError",
    async ({ make }) => {
      // Asserts: the rejection is the identical object fetch rejected with; not an ApiError; getToken and onUnauthorized call counts.
      const failure = make();
      const getToken = vi.fn(() => TOKEN);
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: async () => {
          throw failure;
        },
        getToken,
        onUnauthorized,
      });

      const error = await rejectionOf(client.probeIdentity());

      expect(error).toBe(failure);
      expect(error).not.toBeInstanceOf(ApiError);
      expect(getToken).not.toHaveBeenCalled();
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it("forwards the caller's abort signal to fetch", async () => {
    // Asserts: the signal of the fetch init is the caller's signal.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, CONTINUE_LIST),
    );
    const client = createApiClient({ fetch: fetchMock, getToken: () => null });
    const controller = new AbortController();

    await client.probeIdentity(controller.signal);

    expect(seenRequest(fetchMock, 0).signal).toBe(controller.signal);
  });

  it.each([
    { label: "a 200", answer: () => jsonResponse(200, CONTINUE_LIST) },
    { label: "the server's own 401", answer: () => unauthorizedAnswer() },
    {
      label: "a 401 reached through a redirect",
      answer: () => redirected(unauthorizedAnswer()),
    },
    { label: "a 502", answer: () => jsonResponse(502, { message: "bad" }) },
  ])("leaves no body open on $label", async ({ answer }) => {
    // Asserts: the response's bodyUsed after the call settles.
    const response = answer();
    const client = createApiClient({
      fetch: async () => response,
      getToken: () => null,
    });

    await client.probeIdentity();

    expect(response.bodyUsed).toBe(true);
  });

  it("still resolves accepted on a 200 whose body refuses to be released", async () => {
    // Asserts: the number of calls to the body's cancel; the resolved value.
    const cancel = vi.fn(() => Promise.reject(new Error("release failed")));
    const client = createApiClient({
      fetch: async () =>
        new Response(new ReadableStream({ cancel }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      getToken: () => null,
    });

    const answer = await client.probeIdentity();

    expect(cancel).toHaveBeenCalledTimes(1);
    expect(answer).toBe("accepted");
  });

  it("resolves accepted on a JSON 200 with no body at all", async () => {
    // Asserts: the resolved value.
    const client = createApiClient({
      fetch: async () =>
        new Response(null, {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
      getToken: () => null,
    });

    await expect(client.probeIdentity()).resolves.toBe("accepted");
  });

  it("resolves accepted on a 200 whose JSON content type is cased differently and carries a charset", async () => {
    // Asserts: the resolved value.
    const client = createApiClient({
      fetch: async () =>
        new Response("{}", {
          status: 200,
          headers: { "Content-Type": "Application/JSON; charset=utf-8" },
        }),
      getToken: () => null,
    });

    await expect(client.probeIdentity()).resolves.toBe("accepted");
  });
});

/**
 * Every operation that goes through `send`, with the path it fetches and an
 * answer that satisfies it, so `tokenOptional` is checked on each kind of
 * request: a JSON read, a stream grant, a listing, a WebVTT read and a write.
 */
const TOKEN_OPTIONAL_OPERATIONS = [
  {
    call: "getMovie",
    path: "/api/v1/movies/42",
    answer: () => jsonResponse(200, MOVIE),
    request: (client: ReturnType<typeof createApiClient>) =>
      client.getMovie("42"),
  },
  {
    call: "createStreamUrl",
    path: "/api/v1/items/movie/42/stream-url",
    answer: () => jsonResponse(200, STREAM),
    request: (client: ReturnType<typeof createApiClient>) =>
      client.createStreamUrl("movie", "42"),
  },
  {
    call: "listContinueWatching",
    path: "/api/v1/continue-watching",
    answer: () => jsonResponse(200, CONTINUE_LIST),
    request: (client: ReturnType<typeof createApiClient>) =>
      client.listContinueWatching(),
  },
  {
    call: "getSubtitle",
    path: "/api/v1/subtitles/sb_en-1",
    answer: () => vttResponse(SUBTITLE_BODY),
    request: (client: ReturnType<typeof createApiClient>) =>
      client.getSubtitle("sb_en-1"),
  },
  {
    call: "upsertProgress",
    path: "/api/v1/progress/movie/42",
    answer: () => jsonResponse(200, PROGRESS),
    request: (client: ReturnType<typeof createApiClient>) =>
      client.upsertProgress("movie", "42", { positionSeconds: 12 }),
  },
] as const;

/** The two operations the 401 rule is checked on: a read and a background write. */
const UNPAIRING_OPERATIONS = TOKEN_OPTIONAL_OPERATIONS.filter(
  ({ call }) => call === "getMovie" || call === "upsertProgress",
);

describe("createApiClient tokenOptional (#1583)", () => {
  it.each(TOKEN_OPTIONAL_OPERATIONS)(
    "$call goes out with no Authorization header when no token is held and a token is optional",
    async ({ path, answer, request }) => {
      // Asserts: fetch call count, fetched URL, no Authorization, the call resolves, onUnauthorized call count.
      const fetchMock = vi.fn<typeof fetch>(async () => answer());
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
        tokenOptional: () => true,
        onUnauthorized,
      });

      await request(client);

      expect(fetchMock).toHaveBeenCalledTimes(1);
      const seen = seenRequest(fetchMock, 0);
      expect(seen.url).toBe(path);
      expect(seen.headers.has("Authorization")).toBe(false);
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(UNPAIRING_OPERATIONS)(
    "$call reports the server's own 401 to onUnauthorized once after sending without a token",
    async ({ request }) => {
      // Asserts: fetch call count, error class, status 401, code unauthorized, onUnauthorized call count.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
        tokenOptional: () => true,
        onUnauthorized,
      });

      const error = await rejectionOf(request(client));

      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe("unauthorized");
      expect(onUnauthorized).toHaveBeenCalledTimes(1);
    },
  );

  it.each(UNPAIRING_OPERATIONS)(
    "$call rejects a proxy's 401 to a token-less request as an ordinary failure without calling onUnauthorized",
    async ({ request }) => {
      // Asserts: fetch call count, error class, status 401, code unknown, onUnauthorized call count.
      const fetchMock = vi.fn<typeof fetch>(async () => proxyHtml401());
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
        tokenOptional: () => true,
        onUnauthorized,
      });

      const error = await rejectionOf(request(client));

      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe("unknown");
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(UNPAIRING_OPERATIONS)(
    "$call does not forget a token stored while its token-less request was in flight",
    async ({ request }) => {
      // Asserts: no Authorization on the request sent; error class, status 401, code unauthorized; onUnauthorized call count.
      let held: string | null = null;
      const fetchMock = vi.fn<typeof fetch>(async () => {
        held = TOKEN;
        return jsonResponse(401, {
          code: "unauthorized",
          message: SERVER_MESSAGE,
        });
      });
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => held,
        tokenOptional: () => true,
        onUnauthorized,
      });

      const error = await rejectionOf(request(client));

      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(seenRequest(fetchMock, 0).headers.has("Authorization")).toBe(
        false,
      );
      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe("unauthorized");
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it("still sends a held token as the bearer when a token is optional", async () => {
    // Asserts: the Authorization header.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => TOKEN,
      tokenOptional: () => true,
    });

    await client.getMovie("42");

    expect(seenRequest(fetchMock, 0).headers.get("Authorization")).toBe(
      `Bearer ${TOKEN}`,
    );
  });

  it("refuses a token-less request locally, as before, when tokenOptional answers false", async () => {
    // Asserts: fetch call count, error class, status 401, code unauthorized, onUnauthorized call count.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      tokenOptional: () => false,
      onUnauthorized,
    });

    const error = await rejectionOf(client.getMovie("42"));

    expect(fetchMock).not.toHaveBeenCalled();
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(401);
    expect((error as ApiError).code).toBe("unauthorized");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("reads tokenOptional afresh for every request", async () => {
    // Asserts: fetch call count after a request with tokenOptional false and after one with it true; the second request's missing Authorization.
    const fetchMock = vi.fn<typeof fetch>(async () => jsonResponse(200, MOVIE));
    let optional = false;
    const client = createApiClient({
      fetch: fetchMock,
      getToken: () => null,
      tokenOptional: () => optional,
    });

    await rejectionOf(client.getMovie("42"));
    expect(fetchMock).toHaveBeenCalledTimes(0);

    optional = true;
    await client.getMovie("42");

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(seenRequest(fetchMock, 0).headers.has("Authorization")).toBe(false);
  });
});

/** The device a user code names, as `previewPairing` answers it. */
type PairingPreview = components["schemas"]["PairingPreview"];

/** A device record, as `approvePairing` answers it. */
type Device = components["schemas"]["Device"];

/** The user code a waiting device shows, which the approval page sends. */
const USER_CODE = "KRPD-9F4T";

/** The waiting device the fake server answers `previewPairing` with. */
const PREVIEW: PairingPreview = {
  deviceName: "Bedroom TV",
  expiresAt: "2026-12-13T12:10:00Z",
};

/** The approved device the fake server answers `approvePairing` with. */
const APPROVED_DEVICE: Device = {
  id: "device-7",
  name: "Bedroom TV",
  pairedAt: null,
};

/**
 * One of the approval page's two operations, described so each test can run
 * against both: its name, the path it posts to, the answer a 200 carries,
 * and how to call it on a client.
 */
interface ApprovalOperation {
  /** The operation's name, for the test titles. */
  name: "previewPairing" | "approvePairing";
  /** The same-origin contract path it posts to, without a base. */
  path: string;
  /** What the fake server answers a 200 with. */
  answer: PairingPreview | Device;
  /**
   * Calls the operation on `client` with {@link USER_CODE}.
   *
   * @param client - The client under test.
   * @param signal - The abort signal to pass, if any.
   * @returns What the operation settles to.
   */
  call: (
    client: ReturnType<typeof createApiClient>,
    signal?: AbortSignal,
  ) => Promise<unknown>;
}

/** Both of the approval page's operations (#5). */
const APPROVAL_OPERATIONS: ApprovalOperation[] = [
  {
    name: "previewPairing",
    path: "/api/v1/admin/pairing/preview",
    answer: PREVIEW,
    call: (client, signal) => client.previewPairing(USER_CODE, signal),
  },
  {
    name: "approvePairing",
    path: "/api/v1/admin/pairing/approve",
    answer: APPROVED_DEVICE,
    call: (client, signal) => client.approvePairing(USER_CODE, signal),
  },
];

describe("createApiClient previewPairing and approvePairing (#5)", () => {
  it.each(APPROVAL_OPERATIONS)(
    "$name posts the user code as JSON with no Authorization header although a device token is held, never reading it",
    async (operation) => {
      // Asserts: fetch call count, fetched URL, method, decoded body, Content-Type, Accept, no Authorization, getToken and onUnauthorized call counts.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, operation.answer),
      );
      const getToken = vi.fn(() => TOKEN);
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken,
        onUnauthorized,
      });

      await operation.call(client);

      expect(fetchMock).toHaveBeenCalledTimes(1);
      const request = seenRequest(fetchMock, 0);
      expect(request.url).toBe(operation.path);
      expect(request.method).toBe("POST");
      expect(jsonBody(request.body)).toEqual({ userCode: USER_CODE });
      expect(request.headers.get("Content-Type")).toBe("application/json");
      expect(request.headers.get("Accept")).toBe("application/json");
      expect(request.headers.has("Authorization")).toBe(false);
      expect(getToken).not.toHaveBeenCalled();
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(APPROVAL_OPERATIONS)(
    "$name sends the request when this browser holds no device token",
    async (operation) => {
      // Asserts: fetch call count, no Authorization, onUnauthorized call count.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, operation.answer),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
        onUnauthorized,
      });

      await operation.call(client);

      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(seenRequest(fetchMock, 0).headers.has("Authorization")).toBe(
        false,
      );
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(APPROVAL_OPERATIONS)(
    "$name resolves a 200 with its answer verbatim",
    async (operation) => {
      // Asserts: the resolved value equals the body.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, operation.answer),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      await expect(operation.call(client)).resolves.toEqual(operation.answer);
    },
  );

  it.each(
    APPROVAL_OPERATIONS.flatMap((operation) =>
      [
        { status: 400, code: "invalid_request" },
        { status: 401, code: "unauthorized" },
        { status: 403, code: "forbidden" },
        { status: 404, code: "not_found" },
        { status: 409, code: "conflict" },
        { status: 500, code: "internal" },
        // Only the contract's 200 is an answer; another 2xx is not.
        { status: 201, code: "unexpected" },
      ].map((answer) => ({ ...answer, operation, name: operation.name })),
    ),
  )(
    "$name rejects a $status with an ApiError carrying the status and code without calling onUnauthorized",
    async ({ operation, status, code }) => {
      // Asserts: error class, status, code, message not repeating the server text, onUnauthorized call count.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(status, { code, message: SERVER_MESSAGE }),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
        onUnauthorized,
      });

      const error = await rejectionOf(operation.call(client));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(status);
      expect((error as ApiError).code).toBe(code);
      expect((error as ApiError).message).not.toContain(SERVER_MESSAGE);
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(APPROVAL_OPERATIONS)(
    "$name maps an error response with a non-JSON body to the code unknown",
    async (operation) => {
      // Asserts: error class, status 502, code unknown.
      const fetchMock = vi.fn<typeof fetch>(
        async () => new Response("<html>Bad Gateway</html>", { status: 502 }),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const error = await rejectionOf(operation.call(client));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(502);
      expect((error as ApiError).code).toBe("unknown");
    },
  );

  it.each(APPROVAL_OPERATIONS)(
    "$name reads a 429's Retry-After into retryAfterSeconds, and leaves it undefined without one",
    async (operation) => {
      // Asserts: status and retryAfterSeconds of the rejection with Retry-After 30, then without the header.
      const responses = [tooManyRequests("30"), tooManyRequests(undefined)];
      const fetchMock = vi.fn<typeof fetch>(async () => {
        const next = responses.shift();
        if (next === undefined) {
          throw new Error("expected only two requests");
        }
        return next;
      });
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const limited = await rejectionOf(operation.call(client));
      const unnamed = await rejectionOf(operation.call(client));

      expect(limited).toBeInstanceOf(ApiError);
      expect((limited as ApiError).status).toBe(429);
      expect((limited as ApiError).retryAfterSeconds).toBe(30);
      expect(unnamed).toBeInstanceOf(ApiError);
      expect((unnamed as ApiError).retryAfterSeconds).toBeUndefined();
    },
  );

  it.each(APPROVAL_OPERATIONS)(
    "$name prefixes its path with the base",
    async (operation) => {
      // Asserts: fetched URL.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, operation.answer),
      );
      const client = createApiClient({
        base: INGRESS_BASE,
        fetch: fetchMock,
        getToken: () => null,
      });

      await operation.call(client);

      expect(seenRequest(fetchMock, 0).url).toBe(
        `${INGRESS_BASE}${operation.path}`,
      );
    },
  );

  it.each(APPROVAL_OPERATIONS)(
    "$name forwards the caller's abort signal to fetch",
    async (operation) => {
      // Asserts: the signal of the fetch init is the caller's signal.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(200, operation.answer),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });
      const controller = new AbortController();

      await operation.call(client, controller.signal);

      expect(seenRequest(fetchMock, 0).signal).toBe(controller.signal);
    },
  );

  it.each(APPROVAL_OPERATIONS)(
    "$name lets fetch's abort error through as the same object, not an ApiError",
    async (operation) => {
      // Asserts: the rejection is the identical object fetch rejected with; not an ApiError.
      const failure = new DOMException(
        "The operation was aborted.",
        "AbortError",
      );
      const fetchMock = vi.fn<typeof fetch>(async () => {
        throw failure;
      });
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const error = await rejectionOf(operation.call(client));

      expect(error).toBe(failure);
      expect(error).not.toBeInstanceOf(ApiError);
    },
  );
});

/** The state of a scan, as `startScan` and `getScanStatus` answer it. */
type ScanStatus = components["schemas"]["ScanStatus"];

/** The scan the fake server reports as just started. */
const SCAN_RUNNING: ScanStatus = {
  state: "running",
  startedAt: "2026-12-13T19:00:00Z",
  finishedAt: null,
  currentLibraryId: "lib-1",
  filesSeen: 0,
  filesAdded: 0,
  filesUpdated: 0,
  filesRemoved: 0,
  unmatchedCount: 0,
  error: null,
};

/** The scan the fake server reports as finished. */
const SCAN_COMPLETED: ScanStatus = {
  state: "completed",
  startedAt: "2026-12-13T19:00:00Z",
  finishedAt: "2026-12-13T19:04:30Z",
  filesSeen: 412,
  filesAdded: 3,
  filesUpdated: 1,
  filesRemoved: 0,
  unmatchedCount: 2,
  report: {
    libraries: [
      {
        libraryId: "lib-1",
        name: "Movies",
        type: "movie",
        filesSeen: 412,
        filesAdded: 3,
        filesUpdated: 1,
        filesRemoved: 0,
      },
    ],
    unmatched: [],
    truncated: false,
  },
  error: null,
};

/**
 * One of the rescan screen's two operations (#11), described so each test can
 * run against both: its name, its path, the method and success status the
 * contract gives it, the other 2xx it must refuse, the answer it resolves,
 * and how to call it on a client.
 */
interface ScanOperation {
  /** The operation's name, for the test titles. */
  name: "startScan" | "getScanStatus";
  /** The same-origin contract path, without a base. */
  path: string;
  /** The HTTP method the contract gives it. */
  method: "POST" | "GET";
  /** The one status the contract answers it with on success. */
  okStatus: number;
  /** A 2xx the contract does not answer it with, which is no answer. */
  otherOkStatus: number;
  /** What the fake server answers a success with. */
  answer: ScanStatus;
  /**
   * Calls the operation on `client`.
   *
   * @param client - The client under test.
   * @param adminToken - The admin token to authorise with.
   * @param signal - The abort signal to pass, if any.
   * @returns What the operation settles to.
   */
  call: (
    client: ReturnType<typeof createApiClient>,
    adminToken: string,
    signal?: AbortSignal,
  ) => Promise<unknown>;
}

/** Both of the rescan screen's operations (#11). */
const SCAN_OPERATIONS: ScanOperation[] = [
  {
    name: "startScan",
    path: "/api/v1/admin/scan",
    method: "POST",
    okStatus: 202,
    otherOkStatus: 200,
    answer: SCAN_RUNNING,
    call: (client, adminToken, signal) => client.startScan(adminToken, signal),
  },
  {
    name: "getScanStatus",
    path: "/api/v1/admin/scan/status",
    method: "GET",
    okStatus: 200,
    otherOkStatus: 202,
    answer: SCAN_COMPLETED,
    call: (client, adminToken, signal) =>
      client.getScanStatus(adminToken, signal),
  },
];

describe("createApiClient startScan and getScanStatus (#11)", () => {
  afterEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  it("startScan posts an empty scan request as JSON behind the admin token, never reading the device token", async () => {
    // Asserts: fetch call count, fetched URL, method, decoded body, Content-Type, Accept, Authorization is the admin token, getToken and onUnauthorized call counts.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(202, SCAN_RUNNING),
    );
    const getToken = vi.fn(() => TOKEN);
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken,
      onUnauthorized,
    });

    await client.startScan(ADMIN_TOKEN);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/admin/scan");
    expect(request.method).toBe("POST");
    expect(jsonBody(request.body)).toEqual({});
    expect(request.headers.get("Content-Type")).toBe("application/json");
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${ADMIN_TOKEN}`);
    expect(getToken).not.toHaveBeenCalled();
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("getScanStatus gets the status behind the admin token, never reading the device token", async () => {
    // Asserts: fetch call count, fetched URL, method (GET or fetch's default), Accept, Authorization is the admin token, getToken and onUnauthorized call counts.
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(200, SCAN_COMPLETED),
    );
    const getToken = vi.fn(() => TOKEN);
    const onUnauthorized = vi.fn();
    const client = createApiClient({
      fetch: fetchMock,
      getToken,
      onUnauthorized,
    });

    await client.getScanStatus(ADMIN_TOKEN);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = seenRequest(fetchMock, 0);
    expect(request.url).toBe("/api/v1/admin/scan/status");
    expect(request.method ?? "GET").toBe("GET");
    expect(request.headers.get("Accept")).toBe("application/json");
    expect(request.headers.get("Authorization")).toBe(`Bearer ${ADMIN_TOKEN}`);
    expect(getToken).not.toHaveBeenCalled();
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it.each(SCAN_OPERATIONS)(
    "$name sends the admin token when this browser holds no device token",
    async (operation) => {
      // Asserts: fetch call count, Authorization is the admin token, onUnauthorized call count.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(operation.okStatus, operation.answer),
      );
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => null,
        onUnauthorized,
      });

      await operation.call(client, ADMIN_TOKEN);

      expect(fetchMock).toHaveBeenCalledTimes(1);
      expect(seenRequest(fetchMock, 0).headers.get("Authorization")).toBe(
        `Bearer ${ADMIN_TOKEN}`,
      );
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(SCAN_OPERATIONS)(
    "$name resolves its success status with the ScanStatus verbatim",
    async (operation) => {
      // Asserts: the resolved value equals the body.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(operation.okStatus, operation.answer),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      await expect(operation.call(client, ADMIN_TOKEN)).resolves.toEqual(
        operation.answer,
      );
    },
  );

  it.each(
    SCAN_OPERATIONS.flatMap((operation) =>
      [
        { status: 400, code: "invalid_request" },
        { status: 401, code: "unauthorized" },
        { status: 403, code: "forbidden" },
        { status: 409, code: "scan_in_progress" },
        { status: 421, code: "misdirected_request" },
        { status: 500, code: "internal" },
        { status: operation.otherOkStatus, code: "unexpected" },
      ].map((answer) => ({ ...answer, operation, name: operation.name })),
    ),
  )(
    "$name rejects a $status with an ApiError carrying the status and code without unpairing or reading the device token",
    async ({ operation, status, code }) => {
      // Asserts: error class, status, code, message not repeating the server text, onUnauthorized and getToken call counts.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(status, { code, message: SERVER_MESSAGE }),
      );
      const getToken = vi.fn(() => TOKEN);
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken,
        onUnauthorized,
      });

      const error = await rejectionOf(operation.call(client, ADMIN_TOKEN));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(status);
      expect((error as ApiError).code).toBe(code);
      expect((error as ApiError).message).not.toContain(SERVER_MESSAGE);
      expect(onUnauthorized).not.toHaveBeenCalled();
      expect(getToken).not.toHaveBeenCalled();
    },
  );

  it.each(SCAN_OPERATIONS)(
    "$name maps an error response with a non-JSON body to the code unknown",
    async (operation) => {
      // Asserts: error class, status 502, code unknown.
      const fetchMock = vi.fn<typeof fetch>(
        async () => new Response("<html>Bad Gateway</html>", { status: 502 }),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const error = await rejectionOf(operation.call(client, ADMIN_TOKEN));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(502);
      expect((error as ApiError).code).toBe("unknown");
    },
  );

  it.each(SCAN_OPERATIONS)(
    "$name refuses an empty admin token as unauthorized without fetching, reading the device token or unpairing",
    async (operation) => {
      // Asserts: error class, status 401, code unauthorized; fetch, getToken and onUnauthorized call counts are zero.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(operation.okStatus, operation.answer),
      );
      const getToken = vi.fn(() => TOKEN);
      const onUnauthorized = vi.fn();
      const client = createApiClient({
        fetch: fetchMock,
        getToken,
        onUnauthorized,
      });

      const error = await rejectionOf(operation.call(client, ""));

      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(401);
      expect((error as ApiError).code).toBe("unauthorized");
      expect(fetchMock).not.toHaveBeenCalled();
      expect(getToken).not.toHaveBeenCalled();
      expect(onUnauthorized).not.toHaveBeenCalled();
    },
  );

  it.each(SCAN_OPERATIONS)(
    "$name keeps the admin token out of the URL, web storage and the console on answered and refused requests",
    async (operation) => {
      // Asserts: fetched URLs, stored localStorage/sessionStorage keys and values, Storage.setItem calls, total console calls.
      const consoleSpies = CONSOLE_METHODS.map((method) =>
        vi.spyOn(console, method).mockImplementation(() => undefined),
      );
      const setItem = vi.spyOn(Storage.prototype, "setItem");
      const responses = [
        jsonResponse(operation.okStatus, operation.answer),
        jsonResponse(401, { code: "unauthorized", message: SERVER_MESSAGE }),
      ];
      const fetchMock = vi.fn<typeof fetch>(async () => {
        const next = responses.shift();
        if (next === undefined) {
          throw new Error("expected only two requests");
        }
        return next;
      });
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
        onUnauthorized: () => undefined,
      });

      await operation.call(client, ADMIN_TOKEN);
      await rejectionOf(operation.call(client, ADMIN_TOKEN));

      expect(fetchMock).toHaveBeenCalledTimes(2);
      expect(seenRequest(fetchMock, 0).url).not.toContain(ADMIN_TOKEN);
      expect(seenRequest(fetchMock, 1).url).not.toContain(ADMIN_TOKEN);
      expect(
        storedValues().filter((value) => value.includes(ADMIN_TOKEN)),
      ).toEqual([]);
      expect(
        setItem.mock.calls.filter((args) =>
          args.some((arg) => String(arg).includes(ADMIN_TOKEN)),
        ),
      ).toEqual([]);
      expect(consoleSpies.flatMap((spy) => spy.mock.calls)).toEqual([]);
    },
  );

  it.each(SCAN_OPERATIONS)(
    "$name prefixes its path with the base",
    async (operation) => {
      // Asserts: fetched URL.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(operation.okStatus, operation.answer),
      );
      const client = createApiClient({
        base: INGRESS_BASE,
        fetch: fetchMock,
        getToken: () => null,
      });

      await operation.call(client, ADMIN_TOKEN);

      expect(seenRequest(fetchMock, 0).url).toBe(
        `${INGRESS_BASE}${operation.path}`,
      );
    },
  );

  it.each(SCAN_OPERATIONS)(
    "$name forwards the caller's abort signal to fetch",
    async (operation) => {
      // Asserts: the signal of the fetch init is the caller's signal.
      const fetchMock = vi.fn<typeof fetch>(async () =>
        jsonResponse(operation.okStatus, operation.answer),
      );
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });
      const controller = new AbortController();

      await operation.call(client, ADMIN_TOKEN, controller.signal);

      expect(seenRequest(fetchMock, 0).signal).toBe(controller.signal);
    },
  );

  it.each(SCAN_OPERATIONS)(
    "$name lets fetch's abort error through as the same object, not an ApiError",
    async (operation) => {
      // Asserts: the rejection is the identical object fetch rejected with; not an ApiError.
      const failure = new DOMException(
        "The operation was aborted.",
        "AbortError",
      );
      const fetchMock = vi.fn<typeof fetch>(async () => {
        throw failure;
      });
      const client = createApiClient({
        fetch: fetchMock,
        getToken: () => TOKEN,
      });

      const error = await rejectionOf(operation.call(client, ADMIN_TOKEN));

      expect(error).toBe(failure);
      expect(error).not.toBeInstanceOf(ApiError);
    },
  );
});
