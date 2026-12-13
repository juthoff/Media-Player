import type { components, paths } from "@media-player/api-client";

/** The shape of a `GET` operation whose 200 answer is JSON of type `Body`. */
interface JsonGet<Body> {
  /** The operation; only its 200 JSON body is constrained, so any parameters match. */
  get: { responses: { 200: { content: { "application/json": Body } } } };
}

/**
 * Every contract path with a `GET` that answers 200 with JSON. Constraining a
 * path to this union makes a contract change that drops or reshapes such an
 * operation a compile error at the call site, rather than a silent `never`.
 */
type JsonGetPath = {
  [P in keyof paths]: paths[P] extends JsonGet<unknown> ? P : never;
}[keyof paths];

/** The 200 body of the `GET` on contract path `P`, as the generated types declare it. */
type OkBody<P extends JsonGetPath> =
  paths[P] extends JsonGet<infer Body> ? Body : never;

/**
 * The path parameters of the `GET` on contract path `P`, as the generated
 * types declare them; an empty record for a path with none, such as a listing.
 */
type PathParams<P extends JsonGetPath> = paths[P] extends {
  get: { parameters: { path: infer Params } };
}
  ? Params
  : Record<string, never>;

/** A `{name}` placeholder in a contract path template. */
const PATH_PLACEHOLDER = /\{(\w+)\}/g;

/** The code an error answer maps to when its body names no usable `code`. */
const UNKNOWN_CODE = "unknown";

/**
 * The contract's `Error.code` for a missing, malformed, unknown or revoked
 * token: the code the server's own 401 carries, which a proxy's 401 does not.
 * A 401 means "this browser is not paired" only with this code (#1331).
 *
 * Test for it with {@link isUnpaired}.
 *
 * @example
 * ```ts
 * if (isUnpaired(error)) showPairing();
 * ```
 */
export const UNAUTHORIZED_CODE = "unauthorized";

/**
 * A non-2xx answer from the API, or a request refused locally because this
 * browser holds no device token.
 *
 * `code` is the contract's machine-readable `Error.code` (an open set: treat a
 * code you do not know as a generic failure), or `"unknown"` when the body
 * carried none. The server's human-readable `message` is deliberately not
 * copied into `message`: it is meant for logs, not for viewers.
 *
 * @example
 * ```ts
 * try {
 *   await client.createStreamUrl("movie", id);
 * } catch (error) {
 *   if (error instanceof ApiError && error.code === "not_playable") showUnplayable();
 * }
 * ```
 */
export class ApiError extends Error {
  /** The HTTP status of the answer; 401 for a request refused for lack of a token. */
  readonly status: number;
  /** The contract's `Error.code`, or `"unknown"`. */
  readonly code: string;
  /**
   * The `Retry-After` delay a `429` named, in whole seconds; undefined when the
   * answer named none, or named it in a form this client does not read.
   */
  readonly retryAfterSeconds?: number;

  /**
   * Builds the error. Its `message` names only the status and the code, never
   * the server's message, so it is safe to show in a log.
   *
   * @param status - The HTTP status of the answer.
   * @param code - The contract's error code, or `"unknown"`.
   * @param retryAfterSeconds - The server's `Retry-After` delay, when it gave one.
   */
  constructor(status: number, code: string, retryAfterSeconds?: number) {
    super(`API request failed with status ${status} (${code})`);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    // Set only when given, so an error without one has no own `undefined` property.
    if (retryAfterSeconds !== undefined) {
      this.retryAfterSeconds = retryAfterSeconds;
    }
  }
}

/**
 * Whether a failure is the server's own refusal of the request's credential,
 * the device token or the identity sent in its place: a 401 carrying
 * {@link UNAUTHORIZED_CODE}, which means this browser has to pair.
 * A proxy's 401 carries no such code and keeps the token (#1331), so it is an
 * ordinary failure. The one place this test is written (#1391).
 *
 * @param error - Whatever a request rejected with.
 * @returns True only for an {@link ApiError} with status 401 and that code.
 *
 * @example
 * ```ts
 * isUnpaired(new ApiError(401, UNAUTHORIZED_CODE)); // true
 * isUnpaired(new ApiError(401, "unknown")); // false: a proxy's 401
 * ```
 */
export function isUnpaired(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status === 401 &&
    error.code === UNAUTHORIZED_CODE
  );
}

/**
 * What one `claimPairing` poll found: the device token, issued exactly once, or
 * an attempt still waiting for approval. Every refusal is an {@link ApiError}.
 */
export type ClaimResult =
  | { status: "approved"; token: components["schemas"]["DeviceToken"] }
  | { status: "pending"; pending: components["schemas"]["PairingPending"] };

/**
 * What {@link ApiClient.probeIdentity} learned about a request with no token:
 *
 * - `accepted`: the server answered it, so this browser needs no device token.
 * - `refused`: the server itself answered 401 with {@link UNAUTHORIZED_CODE},
 *   so this browser has to pair.
 * - `unreachable`: something answered, but not the server's yes or no (a
 *   proxy's 401 or login page, a 5xx while the add-on restarts, #1588), so
 *   asking again later may tell.
 */
export type IdentityAnswer = "accepted" | "refused" | "unreachable";

/** What {@link createApiClient} needs from its host. */
export interface ApiClientOptions {
  /** The fetch implementation; injected so tests and stories need no network. */
  fetch: typeof globalThis.fetch;
  /** Returns the device token, read afresh for every request; null when unpaired. */
  getToken: () => string | null;
  /**
   * Called once per request refused for lack of a valid credential: when no
   * device token is held and none is optional ({@link tokenOptional}), or
   * when the server itself answers 401 with the contract's `unauthorized`
   * code, to a token or to a request sent without one. A 401 without that code (a proxy such as Home
   * Assistant Ingress refusing its own session, #1331) rejects as an ordinary
   * {@link ApiError} and does not call it, so the token is kept.
   */
  onUnauthorized?: () => void;
  /**
   * Whether a request may go out with no device token, read afresh for every
   * request: true once the server has shown, through
   * {@link ApiClient.probeIdentity}, that it authorises this browser by the
   * Home Assistant identity its proxy adds (ADR 0038). While it answers true
   * and no token is held, a request is sent without an `Authorization` header
   * in place of being refused locally; a held token is still sent. Defaults to
   * never.
   */
  tokenOptional?: () => boolean;
  /**
   * Prefixed to every path the client sends and to every stream URL it hands
   * out: the page's directory from `documentBase`, so the client works behind a
   * proxy that serves it under a prefix (ADR 0032). Defaults to `""`, the root.
   */
  base?: string;
}

/**
 * The API operations the player uses, each typed by the generated contract.
 *
 * Every method rejects with {@link ApiError} on a non-2xx answer or when no
 * device token is held and none is optional
 * ({@link ApiClientOptions.tokenOptional}), and with `fetch`'s own error on a
 * network failure or an abort through `signal`. Ids are passed raw; the client
 * percent-encodes them.
 */
export interface ApiClient {
  /**
   * Asks whether the server authorises this browser without a device token,
   * as it does for a Home Assistant user whose request comes through Ingress
   * (ADR 0038, #1583): one `listContinueWatching` sent with no `Authorization`
   * header, whatever token is stored. It reads no token and never calls
   * `onUnauthorized`, so asking can neither leak a token nor unpair anything.
   *
   * @param signal - Aborts the request.
   * @returns `accepted` for a JSON 200 and `refused` for the server's own 401,
   *   neither reached through a redirect; `unreachable` for every other
   *   answer. A network failure or an abort is no answer and rejects as
   *   `fetch` does.
   */
  probeIdentity(signal?: AbortSignal): Promise<IdentityAnswer>;
  /**
   * `getMovie`: one movie's metadata. A 404 means the id is not in the index.
   *
   * @param id - The movie's id, unencoded.
   * @param signal - Aborts the request.
   */
  getMovie(
    id: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["Movie"]>;
  /**
   * `getEpisode`: one episode's metadata, including its series' title.
   *
   * @param id - The episode's id, unencoded.
   * @param signal - Aborts the request.
   */
  getEpisode(
    id: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["Episode"]>;
  /**
   * `getSeries`: one series with its seasons and their episodes, each in order.
   * A 404 means the id is not in the index.
   *
   * @param id - The series' id, unencoded.
   * @param signal - Aborts the request.
   */
  getSeries(
    id: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["Series"]>;
  /**
   * `listMovies`: every movie in the index, ordered by title.
   *
   * @param signal - Aborts the request.
   */
  listMovies(signal?: AbortSignal): Promise<components["schemas"]["MovieList"]>;
  /**
   * `listSeries`: every series in the index, ordered by title.
   *
   * @param signal - Aborts the request.
   */
  listSeries(
    signal?: AbortSignal,
  ): Promise<components["schemas"]["SeriesList"]>;
  /**
   * `listContinueWatching`: the titles in progress, most recently played first.
   *
   * @param signal - Aborts the request.
   */
  listContinueWatching(
    signal?: AbortSignal,
  ): Promise<components["schemas"]["ContinueWatchingList"]>;
  /**
   * `createStreamUrl`: a fresh signed URL to play the item. Never log or persist
   * its `url`. A 409 means the file cannot be direct-played.
   *
   * @param type - Whether `id` names a movie or an episode.
   * @param id - The item's id, unencoded.
   * @param signal - Aborts the request.
   */
  createStreamUrl(
    type: components["schemas"]["ItemType"],
    id: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["StreamUrl"]>;
  /**
   * `getSubtitle`: one subtitle track as WebVTT text. Fetched here with the
   * device token because a `<track src>` cannot carry it (ADR 0025); the caller
   * turns the text into a Blob URL. A 404 means no cached file has that id.
   *
   * @param id - The track's `SubtitleTrack.id`, unencoded.
   * @param signal - Aborts the request.
   */
  getSubtitle(id: string, signal?: AbortSignal): Promise<string>;
  /**
   * `upsertProgress`: records where the viewer is in a movie or an episode.
   * A position past the title's runtime is a 400, so the caller clamps it;
   * `completed` is sent only to mark the title finished, and left out
   * otherwise so the server decides. `keepalive` lets the request outlive a
   * closing page.
   *
   * @param type - Whether `id` names a movie or an episode.
   * @param id - The item's id, unencoded.
   * @param update - The position, and `completed` when finished.
   * @param options - An abort signal, and whether to keep the request alive.
   */
  upsertProgress(
    type: components["schemas"]["ItemType"],
    id: string,
    update: ProgressUpdate,
    options?: UpsertProgressOptions,
  ): Promise<components["schemas"]["Progress"]>;
  /**
   * `claimPairing`: one poll for the device token. Unauthenticated, since a
   * device that is pairing has no token yet: it sends no `Authorization` header
   * and a 401 does not call `onUnauthorized`. The `deviceCode` travels only in
   * the body. A 404 is final (unknown, expired, claimed, or claimed from another
   * address); a 429 carries `retryAfterSeconds`. Poll it through
   * `pollForToken`, which caps and backs off, never in a loop of your own.
   *
   * @param deviceCode - The `deviceCode` from `startPairing` or `issuePairing`.
   * @param signal - Aborts the request.
   */
  claimPairing(deviceCode: string, signal?: AbortSignal): Promise<ClaimResult>;
  /**
   * `startPairing`: opens a pairing attempt for this browser under the name an
   * approver will see. Unauthenticated, like `claimPairing`: it sends no
   * `Authorization` header and a 401 does not call `onUnauthorized`. The
   * answer's `deviceCode` is a credential until it is claimed or expires: hand
   * it to `pollForToken`, and never log it or put it in a URL. A 429 (the
   * server's per-address pairing limit) carries `retryAfterSeconds`.
   *
   * @param deviceName - The name to show on the approval screen.
   * @param signal - Aborts the request.
   */
  startPairing(
    deviceName: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["PairingSession"]>;
  /**
   * `issuePairing`: an operator pairs another device without the approval
   * round trip, for when a flood holds every `startPairing` slot (#362). The
   * bearer is `adminToken`, never this browser's device token: `getToken` is
   * not read, and a 401 or 403 does not call `onUnauthorized`, because it
   * judges the admin token and must not unpair this browser. The admin token
   * is sent on this one request and kept nowhere. The answer's `deviceCode` is
   * a credential until the new device claims it or it expires: show it, never
   * log it or put it in a URL.
   *
   * @param deviceName - The new device's name.
   * @param adminToken - The server's admin token, as the operator typed it; an
   *   empty one is refused with a 401 `ApiError` before any request.
   * @param signal - Aborts the request.
   */
  issuePairing(
    deviceName: string,
    adminToken: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["IssuedPairing"]>;
  /**
   * `previewPairing`: names the device a user code would approve, so a
   * household member can check it before approving (ADR 0038, #5). It sends
   * no `Authorization` header: behind Home Assistant Ingress the proxy's
   * `X-Remote-User-Id` authorises it, and this browser's device token is
   * never offered for an admin operation. A 401 or 403 therefore says the
   * page was not opened from Home Assistant and does not call
   * `onUnauthorized`. A 429 carries `retryAfterSeconds`.
   *
   * @param userCode - The code the waiting device shows, as typed; the server
   *   removes spaces and dashes and upper-cases it.
   * @param signal - Aborts the request.
   */
  previewPairing(
    userCode: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["PairingPreview"]>;
  /**
   * `approvePairing`: approves the device waiting with `userCode`, which then
   * receives its token on its next claim. Authorised like `previewPairing`,
   * by the Home Assistant identity alone: no `Authorization` header, and a
   * 401 or 403 does not call `onUnauthorized`. A 429 carries
   * `retryAfterSeconds`.
   *
   * @param userCode - The code the waiting device shows, as typed.
   * @param signal - Aborts the request.
   */
  approvePairing(
    userCode: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["Device"]>;
  /**
   * `startScan`: starts a scan of every library (#11), with no `full`
   * re-probe and no `allowEmptyRoot`. Authorised like `issuePairing`: the
   * bearer is `adminToken`, never the device token, and a 401 or 403 does not
   * call `onUnauthorized`. A scan already running answers 409 with the code
   * `scan_in_progress`.
   *
   * @param adminToken - The server's admin token, as the operator typed it; an
   *   empty one is refused with a 401 `ApiError` before any request.
   * @param signal - Aborts the request.
   * @returns The scan's state as the `202` reports it.
   */
  startScan(
    adminToken: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["ScanStatus"]>;
  /**
   * `getScanStatus`: the state of the scan in flight, or of the last one, for
   * polling after `startScan`. Authorised by `adminToken` like `startScan`.
   *
   * @param adminToken - The server's admin token; an empty one is refused
   *   with a 401 `ApiError` before any request.
   * @param signal - Aborts the request.
   */
  getScanStatus(
    adminToken: string,
    signal?: AbortSignal,
  ): Promise<components["schemas"]["ScanStatus"]>;
  /**
   * The `getImage` URL of a title's cached frame, for an `<img src>`. Makes no
   * request and reads no token: `getImage` is unauthenticated because an
   * `<img>` cannot send a header, and the id itself is the capability (ADR
   * 0010). Prefixed with `base`, so it loads under Ingress too (ADR 0032).
   *
   * @param id - The title's `imageId`, unencoded.
   * @returns The same-origin URL, e.g. `/api/v1/images/img-42`.
   * @throws {ApiError} 400 `invalid_request`, synchronously, for an empty,
   *   `.` or `..` id.
   */
  imageUrl(id: string): string;
}

/**
 * The `listContinueWatching` route, which `probeIdentity` probes: a
 * device-authorised `GET` with a small JSON answer. Checked against the
 * contract's JSON `GET`s so a rename or a reshaped operation fails `tsc`.
 *
 * INVARIANT: the route must stay one the server asks a credential for
 * (`requireDevice` in `server/internal/api/auth.go`). An open route would
 * answer 200 to everyone, and `App` would then drop every stored token.
 * Nothing on the server or in the contract records that it is probed.
 */
const PROBE_PATH = "/api/v1/continue-watching" satisfies JsonGetPath;

/**
 * Whether a response declares a JSON body, whatever parameters follow the
 * media type and however it is cased.
 *
 * @param response - The response, body unread.
 * @returns True for `application/json`, with or without parameters.
 */
function declaresJson(response: Response): boolean {
  const mediaType = response.headers.get("Content-Type")?.split(";", 1)[0];
  return mediaType?.trim().toLowerCase() === "application/json";
}

/** The `getImage` route; checked against the contract's `paths` so a rename fails `tsc`. */
const IMAGE_PATH = "/api/v1/images/{id}" satisfies keyof paths;

/** The `getSubtitle` route; checked against the contract's `paths` so a rename fails `tsc`. */
const SUBTITLE_PATH = "/api/v1/subtitles/{id}" satisfies keyof paths;

/** The `upsertProgress` route; checked against the contract's `paths` so a rename fails `tsc`. */
const PROGRESS_PATH = "/api/v1/progress/{type}/{id}" satisfies keyof paths;

/** The `upsertProgress` operation as the generated types declare it. */
type ProgressOperation = paths[typeof PROGRESS_PATH]["put"];

/** What `upsertProgress` stores: a position, and whether the title is finished. */
export type ProgressUpdate =
  ProgressOperation["requestBody"]["content"]["application/json"];

/** How {@link ApiClient.upsertProgress} sends its request. */
export interface UpsertProgressOptions {
  /** Aborts the request. */
  signal?: AbortSignal;
  /**
   * Lets the request outlive the page, for the update sent as the tab is
   * hidden or closed.
   */
  keepalive?: boolean;
}

/** The `claimPairing` route; checked against the contract's `paths` so a rename fails `tsc`. */
const CLAIM_PATH = "/api/v1/pairing/claim" satisfies keyof paths;

/** The `claimPairing` operation as the generated types declare it. */
type ClaimOperation = paths[typeof CLAIM_PATH]["post"];

/** The `startPairing` route; checked against the contract's `paths` so a rename fails `tsc`. */
const START_PATH = "/api/v1/pairing" satisfies keyof paths;

/** The `startPairing` operation as the generated types declare it. */
type StartOperation = paths[typeof START_PATH]["post"];

/** The `issuePairing` route; checked against the contract's `paths` so a rename fails `tsc`. */
const ISSUE_PATH = "/api/v1/admin/pairing" satisfies keyof paths;

/** The `issuePairing` operation as the generated types declare it. */
type IssueOperation = paths[typeof ISSUE_PATH]["post"];

/** The `previewPairing` route; checked against the contract's `paths` so a rename fails `tsc`. */
const PREVIEW_PATH = "/api/v1/admin/pairing/preview" satisfies keyof paths;

/** The `previewPairing` operation as the generated types declare it. */
type PreviewOperation = paths[typeof PREVIEW_PATH]["post"];

/** The `approvePairing` route; checked against the contract's `paths` so a rename fails `tsc`. */
const APPROVE_PATH = "/api/v1/admin/pairing/approve" satisfies keyof paths;

/** The `approvePairing` operation as the generated types declare it. */
type ApproveOperation = paths[typeof APPROVE_PATH]["post"];

/** The `startScan` route; checked against the contract's `paths` so a rename fails `tsc`. */
const SCAN_PATH = "/api/v1/admin/scan" satisfies keyof paths;

/** The `startScan` operation as the generated types declare it. */
type ScanOperation = paths[typeof SCAN_PATH]["post"];

/** The `getScanStatus` route; checked against the contract's `paths` so a rename fails `tsc`. */
const SCAN_STATUS_PATH = "/api/v1/admin/scan/status" satisfies keyof paths;

/** The `getScanStatus` operation as the generated types declare it. */
type ScanStatusOperation = paths[typeof SCAN_STATUS_PATH]["get"];

/** A `Retry-After` value in delta-seconds: digits only, as RFC 9110 writes it. */
const DELTA_SECONDS = /^\d+$/;

/**
 * Reads a `Retry-After` header given in delta-seconds.
 *
 * @param value - The header value, or null when the answer had none.
 * @returns The delay in seconds, or undefined for a missing header or any other
 *   form (an HTTP-date included), which a caller then backs off by itself.
 */
function parseRetryAfter(value: string | null): number | undefined {
  const trimmed = value?.trim();
  if (trimmed === undefined || !DELTA_SECONDS.test(trimmed)) {
    return undefined;
  }
  return Number(trimmed);
}

/**
 * Percent-encodes one path parameter.
 *
 * `encodeURIComponent` leaves `.` alone, so an id of `.` or `..` (which a
 * crafted `#/play/...` link can supply) would become a dot segment the browser
 * resolves, sending the bearer token to a different route. Those, and the
 * empty string, are refused before any request is made.
 *
 * @param value - The raw parameter value.
 * @returns The encoded segment.
 * @throws {ApiError} 400 `invalid_request` for a missing, empty, `.` or `..` value.
 */
function pathSegment(value: string | undefined): string {
  if (value === undefined || value === "" || value === "." || value === "..") {
    throw new ApiError(400, "invalid_request");
  }
  return encodeURIComponent(value);
}

/**
 * Fills a contract path template with encoded parameters, so the URL is
 * derived from the same `paths` key that types the answer.
 *
 * @param template - A contract path such as `/api/v1/movies/{id}`.
 * @param params - The value of every `{name}` in `template`.
 * @returns The same-origin path, e.g. `/api/v1/movies/a%2Fb`.
 * @throws {ApiError} 400 `invalid_request` when a parameter is missing or unsafe.
 *
 * @example
 * ```ts
 * fillPath("/api/v1/items/{type}/{id}/stream-url", { type: "movie", id: "42" });
 * // "/api/v1/items/movie/42/stream-url"
 * ```
 */
function fillPath(
  template: string,
  params: Readonly<Record<string, string>>,
): string {
  return template.replace(PATH_PLACEHOLDER, (_placeholder, name: string) =>
    pathSegment(params[name]),
  );
}

/**
 * Reads the contract's `Error.code` out of an error answer.
 *
 * @param response - A non-2xx response.
 * @returns The body's string `code`, or `"unknown"` when the body is not JSON
 *   or carries no string `code`.
 */
async function errorCode(response: Response): Promise<string> {
  try {
    const body: unknown = await response.json();
    if (
      typeof body === "object" &&
      body !== null &&
      "code" in body &&
      typeof body.code === "string"
    ) {
      return body.code;
    }
  } catch {
    // A body that is not JSON (a proxy's HTML error page, say) has no code.
  }
  return UNKNOWN_CODE;
}

/**
 * Turns an error answer into the {@link ApiError} a method rejects with.
 *
 * @param response - A non-2xx response, body unread.
 * @returns The error, carrying the `Retry-After` delay on a 429 only, the one
 *   status the contract declares that header on (`TooManyRequests`).
 */
async function apiError(response: Response): Promise<ApiError> {
  return new ApiError(
    response.status,
    await errorCode(response),
    response.status === 429
      ? parseRetryAfter(response.headers.get("Retry-After"))
      : undefined,
  );
}

/**
 * Builds the same-origin client the web app reaches the server through.
 *
 * Every request sends the device token as `Authorization: Bearer`, never in
 * the URL (ADR 0026), and nothing is written to the console, so neither the
 * token nor a stream URL can leak through a log. Where the host says a token
 * is optional and none is held, a request carries no credential of its own:
 * the proxy in front of the server names the user (ADR 0038). Network
 * failures and aborts reject with the error `fetch` gave; HTTP failures
 * reject with {@link ApiError}.
 *
 * @param options - The fetch to use, the token source, whether a token is
 *   optional, and the 401 hook.
 * @returns The client.
 *
 * @example
 * ```ts
 * const client = createApiClient({
 *   fetch: (input, init) => fetch(input, init),
 *   getToken: readDeviceToken,
 *   onUnauthorized: clearDeviceToken,
 * });
 * const { url } = await client.createStreamUrl("movie", "42");
 * ```
 */
export function createApiClient(options: ApiClientOptions): ApiClient {
  /** The prefix every contract path and stream URL is resolved under; see {@link ApiClientOptions.base}. */
  const base = options.base ?? "";

  /**
   * Sends one authorised request, a `GET` unless `write` says otherwise, and
   * returns its 2xx response, body unread.
   *
   * @param path - The filled, encoded same-origin path.
   * @param accept - The `Accept` header, the media type the caller will decode.
   * @param signal - Aborts the request when the caller loses interest.
   * @param write - For a write: its method, its JSON body and whether the
   *   request may outlive the page.
   * @returns The successful response.
   * @throws {ApiError} On a non-2xx answer, or when there is no device token
   *   and none is optional. `onUnauthorized` is called first for a token
   *   missing where one is needed, and for a 401 whose body carries the code
   *   `unauthorized`, unless the browser holds a different token by the time
   *   it arrives; any other 401 is not the server's own (a proxy's, ADR 0032)
   *   and does not call it.
   */
  async function send(
    path: string,
    accept: string,
    signal: AbortSignal | undefined,
    write?: { method: "PUT"; body: unknown; keepalive: boolean },
  ): Promise<Response> {
    const token = options.getToken();
    const headers: Record<string, string> = { Accept: accept };
    if (token !== null) {
      headers.Authorization = `Bearer ${token}`;
    } else if (options.tokenOptional?.() !== true) {
      options.onUnauthorized?.();
      throw new ApiError(401, UNAUTHORIZED_CODE);
    }
    // Otherwise no header at all: the proxy in front of the server names the
    // user (ADR 0038), and the server's own 401 below still ends that.
    const init: RequestInit = { headers, signal };
    if (write !== undefined) {
      headers["Content-Type"] = "application/json";
      init.method = write.method;
      init.body = JSON.stringify(write.body);
      if (write.keepalive) {
        init.keepalive = true;
      }
    }
    const response = await options.fetch(base + path, init);
    if (!response.ok) {
      // The body is read once, here, and its code serves both the 401 check
      // and the ApiError the caller receives.
      const code = await errorCode(response);
      // Only the server's own refusal forgets the token. A proxy in front of
      // it, Home Assistant Ingress with an expired session say, can answer 401
      // too, with its own body; that is an ordinary failure, not an unpairing.
      // A refusal of a token this browser has since replaced (a late answer
      // to a request sent before it paired again) says nothing about the new
      // one, so it does not forget it. A request sent without a token is
      // judged the same way: its refusal does not forget one stored since.
      if (response.status === 401 && code === UNAUTHORIZED_CODE) {
        const held = options.getToken();
        if (held === null || held === token) {
          options.onUnauthorized?.();
        }
      }
      throw new ApiError(response.status, code);
    }
    return response;
  }

  /**
   * Sends one authorised `GET` and decodes its JSON answer.
   *
   * @param template - The contract path; it both builds the URL and types the answer.
   * @param params - The path parameters, raw; they are encoded here.
   * @param signal - Aborts the request when the caller loses interest.
   * @returns The decoded body, typed by the contract.
   * @throws {ApiError} On a non-2xx answer, when there is no device token and
   *   none is optional, or when a path parameter is unsafe.
   */
  async function get<P extends JsonGetPath>(
    template: P,
    params: PathParams<P>,
    signal: AbortSignal | undefined,
  ): Promise<OkBody<P>> {
    // Every path parameter in the contract is a string (an id or an enum).
    const path = fillPath(template, params as Readonly<Record<string, string>>);
    const response = await send(path, "application/json", signal);
    // Not validated at runtime: the contract types are compile-time only, so an
    // off-contract server surfaces later as a missing field, not here.
    return (await response.json()) as OkBody<P>;
  }

  /**
   * Sends one JSON `POST` that never touches the device token: for the pairing
   * operations, which a device calls before it holds one, and for the admin
   * operation, which carries the operator's token instead. `getToken` is not
   * read and a 401 never calls `onUnauthorized`, since no device token is at
   * stake.
   *
   * @param path - The same-origin contract path.
   * @param body - The request body, sent as JSON.
   * @param signal - Aborts the request when the caller loses interest.
   * @param bearer - The token to send as `Authorization: Bearer`; none when omitted.
   * @returns The response, whatever its status, body unread.
   */
  function postJson(
    path: string,
    body: unknown,
    signal: AbortSignal | undefined,
    bearer?: string,
  ): Promise<Response> {
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
      Accept: "application/json",
    };
    if (bearer !== undefined) {
      headers.Authorization = `Bearer ${bearer}`;
    }
    return options.fetch(base + path, {
      method: "POST",
      headers,
      body: JSON.stringify(body),
      signal,
    });
  }

  return {
    // Bypasses `send` on purpose: the question is what the server makes of a
    // request with no token, so none is read and a refusal unpairs nothing.
    probeIdentity: async (signal) => {
      const response = await options.fetch(base + PROBE_PATH, {
        headers: { Accept: "application/json" },
        signal,
      });
      // Only the server's own 401 is a refusal; a proxy's carries no such
      // code (#1331), and pairing must not follow from it (#1588). Reading
      // the code uses the body up, so there is nothing left to release.
      if (response.status === 401 && !response.redirected) {
        return (await errorCode(response)) === UNAUTHORIZED_CODE
          ? "refused"
          : "unreachable";
      }
      // Only the server's own 200 counts. One reached through a redirect (a
      // proxy's login page, say) or one that is not JSON (a proxy's catch-all
      // page) is not its answer to this request, and taking it for one would
      // drop the token with nothing left to lead back to pairing.
      const accepted =
        response.status === 200 &&
        !response.redirected &&
        declaresJson(response);
      // Only the status is wanted; release the body so the connection is not
      // held open until the response is garbage collected. A release that
      // fails changes nothing about the answer.
      await response.body?.cancel().catch(() => undefined);
      return accepted ? "accepted" : "unreachable";
    },
    getMovie: (id, signal) => get("/api/v1/movies/{id}", { id }, signal),
    getEpisode: (id, signal) => get("/api/v1/episodes/{id}", { id }, signal),
    getSeries: (id, signal) => get("/api/v1/series/{id}", { id }, signal),
    listMovies: (signal) => get("/api/v1/movies", {}, signal),
    listSeries: (signal) => get("/api/v1/series", {}, signal),
    listContinueWatching: (signal) =>
      get("/api/v1/continue-watching", {}, signal),
    // A GET despite its name: the contract defines createStreamUrl as `get`, and JsonGetPath admits only `get`.
    // The server's url is rooted at its own `/stream/`, so it takes the base too.
    createStreamUrl: async (type, id, signal) => {
      const grant = await get(
        "/api/v1/items/{type}/{id}/stream-url",
        { type, id },
        signal,
      );
      return { ...grant, url: base + grant.url };
    },
    // text/vtt, not JSON, so it bypasses `get`; the path is still filled and checked.
    getSubtitle: async (id, signal) => {
      const response = await send(
        fillPath(SUBTITLE_PATH, { id }),
        "text/vtt",
        signal,
      );
      return response.text();
    },
    // A PUT with a JSON body, so it bypasses `get`; the path is still filled and checked.
    upsertProgress: async (type, id, update, { signal, keepalive } = {}) => {
      const response = await send(
        fillPath(PROGRESS_PATH, { type, id }),
        "application/json",
        signal,
        { method: "PUT", body: update, keepalive: keepalive === true },
      );
      return (await response.json()) as ProgressOperation["responses"][200]["content"]["application/json"];
    },
    claimPairing: async (deviceCode, signal) => {
      const body: ClaimOperation["requestBody"]["content"]["application/json"] =
        { deviceCode };
      // No token: pairing is how a device gets one, so this bypasses `send`.
      const response = await postJson(CLAIM_PATH, body, signal);
      if (response.status === 200) {
        const token =
          (await response.json()) as ClaimOperation["responses"][200]["content"]["application/json"];
        return { status: "approved", token };
      }
      if (response.status === 202) {
        const pending =
          (await response.json()) as ClaimOperation["responses"][202]["content"]["application/json"];
        return { status: "pending", pending };
      }
      throw await apiError(response);
    },
    startPairing: async (deviceName, signal) => {
      const body: StartOperation["requestBody"]["content"]["application/json"] =
        { deviceName };
      const response = await postJson(START_PATH, body, signal);
      if (response.status !== 201) {
        throw await apiError(response);
      }
      return (await response.json()) as StartOperation["responses"][201]["content"]["application/json"];
    },
    issuePairing: async (deviceName, adminToken, signal) => {
      // Refused here, as `send` refuses a missing device token: an empty bearer
      // can only earn a 401. onUnauthorized is not called, since this device's
      // own token is not what is missing.
      if (adminToken === "") {
        throw new ApiError(401, UNAUTHORIZED_CODE);
      }
      const body: IssueOperation["requestBody"]["content"]["application/json"] =
        { deviceName };
      const response = await postJson(ISSUE_PATH, body, signal, adminToken);
      if (response.status !== 201) {
        // A 401 or 403 judges the admin token, not this device's, so it is not
        // passed to onUnauthorized: a typo must not unpair the operator's browser.
        throw await apiError(response);
      }
      return (await response.json()) as IssueOperation["responses"][201]["content"]["application/json"];
    },
    previewPairing: async (userCode, signal) => {
      const body: PreviewOperation["requestBody"]["content"]["application/json"] =
        { userCode };
      // No bearer: the Ingress proxy's identity authorises it (ADR 0038), and
      // a refusal judges where the page was opened, not this device's token.
      const response = await postJson(PREVIEW_PATH, body, signal);
      if (response.status !== 200) {
        throw await apiError(response);
      }
      return (await response.json()) as PreviewOperation["responses"][200]["content"]["application/json"];
    },
    approvePairing: async (userCode, signal) => {
      const body: ApproveOperation["requestBody"]["content"]["application/json"] =
        { userCode };
      // No bearer, as for previewPairing.
      const response = await postJson(APPROVE_PATH, body, signal);
      if (response.status !== 200) {
        throw await apiError(response);
      }
      return (await response.json()) as ApproveOperation["responses"][200]["content"]["application/json"];
    },
    startScan: async (adminToken, signal) => {
      // Refused here, as issuePairing does: an empty bearer can only earn a 401.
      if (adminToken === "") {
        throw new ApiError(401, UNAUTHORIZED_CODE);
      }
      // Every library, incremental: the operator's one control (#11). Partial
      // because openapi-typescript marks `full` and `allowEmptyRoot` required
      // for having defaults; the contract makes both optional (false when
      // left out), and `allowEmptyRoot` without `libraryIds` is a 400.
      const body: Partial<
        NonNullable<ScanOperation["requestBody"]>["content"]["application/json"]
      > = {};
      const response = await postJson(SCAN_PATH, body, signal, adminToken);
      if (response.status !== 202) {
        // A 401 or 403 judges the admin token: no onUnauthorized, as for issuePairing.
        throw await apiError(response);
      }
      return (await response.json()) as ScanOperation["responses"][202]["content"]["application/json"];
    },
    getScanStatus: async (adminToken, signal) => {
      if (adminToken === "") {
        throw new ApiError(401, UNAUTHORIZED_CODE);
      }
      // Bypasses `send`, as startScan does: the admin token, never the device
      // token, so getToken is not read and a 401 calls no onUnauthorized.
      const response = await options.fetch(base + SCAN_STATUS_PATH, {
        headers: {
          Accept: "application/json",
          Authorization: `Bearer ${adminToken}`,
        },
        signal,
      });
      if (response.status !== 200) {
        throw await apiError(response);
      }
      return (await response.json()) as ScanStatusOperation["responses"][200]["content"]["application/json"];
    },
    imageUrl: (id) => base + fillPath(IMAGE_PATH, { id }),
  };
}
