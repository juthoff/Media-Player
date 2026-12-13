# The web client's API access

How the browser talks to the server: a small client typed by the generated contract, and the
device token that authorises it. Everything in `web/` that reaches `/api/v1` goes through here.

## What's in here

| Path | |
|---|---|
| `client.ts` | `createApiClient({ fetch, getToken, tokenOptional, onUnauthorized, base })`: `probeIdentity`, the token-less probe that asks whether the server authorises this browser by the Home Assistant identity (#1583) and answers `accepted`, `refused` or `unreachable` (#1588), `getMovie`, `getEpisode`, `getSeries`, the listings `listMovies`, `listSeries` and `listContinueWatching`, `createStreamUrl`, `getSubtitle` (WebVTT as text), `upsertProgress` (a `PUT`, with an optional `keepalive` for a closing page), the unauthenticated `startPairing` and `claimPairing`, `issuePairing` behind an explicit admin token, and `previewPairing` and `approvePairing`, authorised by the Home Assistant identity alone (#5), and `startScan` and `getScanStatus` behind an explicit admin token (#11), typed from `@media-player/api-client`, plus `imageUrl(id)`, the unauthenticated `getImage` URL for an `<img src>` (ADR 0010). A non-2xx answer becomes `ApiError { status, code, retryAfterSeconds? }`. |
| `client.test.ts` | Paths and id encoding, the Bearer header (never the URL), the `Accept` type, error mapping, 401 handling (only the server's own `unauthorized` 401 calls `onUnauthorized`, never a proxy's), `startPairing`'s and `claimPairing`'s bodies, missing token header and `Retry-After`, `issuePairing`'s admin bearer (never the device token, never stored or logged, no `onUnauthorized` on 401/403), `previewPairing`'s and `approvePairing`'s paths, bodies and absent `Authorization`, their errors and `Retry-After`, and the Ingress prefix, `startScan`'s and `getScanStatus`'s methods, admin bearer, success statuses, errors (409 `scan_in_progress` included) and empty-token refusal, and nothing written to the console; `isUnpaired` true only for a 401 carrying `unauthorized`; `probeIdentity`'s one token-less request, `accepted` only on a JSON 200 and `refused` only on the server's own 401, neither reached through a redirect, `unreachable` on anything else, its body never left open, never reading the token or calling `onUnauthorized`; and `tokenOptional`: requests sent without `Authorization` when no token is held, a held token still sent, the server's own 401 still reported. |
| `documentBase.ts` | `documentBase(pathname)`: the page's directory without its trailing slash, the `base` `App` passes to the client. |
| `documentBase.test.ts` | The root, a file at the root, the Ingress prefix with and without `index.html`, and leading slashes collapsed so no base starts with `//` (which would send the token to another host). |
| `fakeClient.ts` | `fakeClient(overrides)`: an `ApiClient` for tests and stories whose every operation fails loudly unless the scenario supplies it, so a fake keeps compiling as the client grows. Never imported by the app, which the lint enforces (#1551). |
| `fakeClient.test.ts` | Every unlisted operation, `probeIdentity` included, rejects naming itself, `imageUrl` throws, and a supplied operation answers. |
| `pairing.ts` | `pollForToken`: polls `claimPairing` until the token arrives, capped and backed off (#361). `MAX_TIMER_MS`: the longest delay `setTimeout` honours, the one cap on a timer set for a server-named time — the poll's waits and the admin screen's expiry timer. |
| `pairing.test.ts` | Cadence, approval, a 404 ending the poll, expiry, 429 and failure backoff, the consecutive-failure cap, abort, and the claim ceiling, on an injected clock. |
| `deviceToken.ts` | `readDeviceToken`, `writeDeviceToken` (true once stored, false when storage refuses), `clearDeviceToken` on `localStorage` key `media-player.device-token`. |
| `deviceToken.test.ts` | Round trip, clear, the empty-string case, storage that throws, and what a write reports. |

## How it works

```
App ──createApiClient──► client.getMovie(id) ──fetch──► GET /api/v1/movies/{id}
                │                                        Authorization: Bearer <readDeviceToken()>
                └─ onUnauthorized = clearDeviceToken ◄── 401 { code: "unauthorized" }
```

`fetch` is injected, so tests and stories run against a fake with no network and no mocking library.
`App` passes the browser's own `fetch` and wires the server's 401 to `clearDeviceToken` and to
leaving for the pairing screen (#1330). Served under a prefix it first asks `probeIdentity`,
and where the answer is `accepted` it removes any stored token and sends none (#1583). `isUnpaired(error)` is exported so `ui/LoadFailure` and
`player/usePlayback` read "not paired" through one test — a 401 carrying `UNAUTHORIZED_CODE` — never
from a 401 status alone (#1391). Each operation's
return type is read from the contract's `paths[...].get.responses[200]`, so `make generate`
followed by `tsc` finds every caller a contract change breaks.

## Design

- **Here, not in `packages/api-client`.** That package is types only; a runtime export there would
  need its own build step first ([`../../../packages/api-client/README.md`](../../../packages/api-client/README.md)).
- **The token lives in `localStorage`**
  ([ADR 0026](../../../docs/decisions/0026-keep-the-device-token-in-localstorage.md)): plain HTTP
  rules out secure cookies and Web Crypto
  ([ADR 0006](../../../docs/decisions/0006-lan-only-plain-http.md)). It travels only as a header,
  is never logged, and the server's own 401 forgets it.
- **Only the server's own 401 unpairs** (#1331). Behind Home Assistant Ingress a 401 can be the
  proxy's, for its own expired session, and a background progress `PUT` would otherwise clear a
  token the server still honours. `send` reads the error body once, through `errorCode`, and calls
  `onUnauthorized` only for a 401 whose JSON `code` is the contract's `unauthorized`. A 401 with a
  plain-text or HTML body, or JSON with another `code` or none, rejects as an ordinary `ApiError`
  (code `unknown` when there is none) and keeps the token. A request with no token held at all still
  calls `onUnauthorized` before any fetch, unless a token is optional (below).
- **Behind a proxy that names a Home Assistant user, no token is needed** (#1583,
  [ADR 0038](../../../docs/decisions/0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md)).
  The server authorises a request through Ingress by the identity the Supervisor adds, and the
  client learns that by asking: `probeIdentity` sends one `listContinueWatching` with no
  `Authorization` header, whatever token is stored, and has three answers (#1588): `accepted` for a
  JSON 200, `refused` for a 401 whose `code` is `unauthorized`, and `unreachable` for anything
  else. The first two count only if no redirect led to them, so a proxy's own login or catch-all
  page cannot pass for the server's answer, and only `refused` sends a browser to pairing. A
  network failure or an abort rejects, and `App` reads a failure as `unreachable`. The route it asks must stay one the server wants a credential for: an open one would
  answer 200 to every browser, and each would drop its token. It bypasses
  `send`, so it reads no token and a refusal calls no `onUnauthorized`. `App` asks once, and again
  when the viewer presses Try again, and only when the page is served under a prefix; on the LAN port nothing is sent. Once it is `accepted`,
  `tokenOptional` answers true, and `send` lets a request go out with no header when no token is
  held. A held token is still sent, and the server's own 401 to a token-less request still calls
  `onUnauthorized`, which is how an identity the server stops accepting leads back to pairing.
  There is no contract operation for the question: an existing device operation already answers
  it, 200 through Ingress and 401 elsewhere, so the contract and the server stay as they are.
- **The server's error `message` is not passed on.** The contract reserves it for logs; `ApiError`
  carries `status` and the machine-readable `code`, and the page picks the words.
- **The URL comes from the contract key.** `get("/api/v1/movies/{id}", { id })` fills the template
  that also types the answer, so a path typo or a contract change fails `tsc`. A parameter of `.`,
  `..` or the empty string is refused with `ApiError` 400 before any request, because
  `encodeURIComponent` leaves dots alone and a dot segment would send the token to another route.
- **Every URL takes the page's base.** Behind Home Assistant Ingress the page is served under
  `/api/hassio_ingress/<token>/`, which the proxy strips. `send`, the pairing calls and the `url` of
  every stream grant are all prefixed with `base`, which `App` reads from `location.pathname` through
  `documentBase`. It is never read from a header
  ([ADR 0032](../../../docs/decisions/0032-resolve-client-urls-against-the-page-directory.md)). On
  the LAN port `base` is `""`. A URL added later, an `<img src>` for an `imageId` for example, takes
  the same prefix and is built here.
- **`getSubtitle` returns text, not JSON.** A `<track src>` cannot send the token, so the player
  fetches the WebVTT here and makes a Blob URL of it
  ([ADR 0025](../../../docs/decisions/0025-authorise-subtitle-fetches-with-the-device-token.md)).
  It shares `get`'s token, header and error handling through `send`, and checks its path against
  the contract's `paths` with `satisfies`, since `get` admits only JSON answers.
- **Network failures and aborts are not wrapped.** They reject with what `fetch` gave, so a caller
  can tell an abort from a refusal.
- **`startPairing` and `claimPairing` send no token.** A device that is pairing has none, so both
  skip `send` for `postJson`: no `Authorization` header, and a 401 does not call
  `onUnauthorized`. The device name and the `deviceCode` go in the body, never the URL. All three
  pairing calls map an error answer through `apiError`, which reads `Retry-After` on a 429 only.
- **`issuePairing` takes the admin token as an argument** (#1006). It goes through `postJson` as
  that one request's bearer, never through `getToken`, so the stored device token is never sent to
  the admin route and the admin token is never stored, logged or put in a URL. A 401 or 403 judges
  the admin token, so it does not call `onUnauthorized`: a typo must not unpair the operator's
  browser. An empty admin token is refused before any request.
- **`previewPairing` and `approvePairing` send no token at all** (#5, ADR 0038). Behind Ingress
  the proxy's `X-Remote-User-Id` is the credential, so both go through `postJson` with no bearer:
  the device token is never offered to an admin route, and a 401 or 403 says the page was not
  opened from Home Assistant rather than that this device is unpaired, so it does not call
  `onUnauthorized`. The user code goes in the body, never the URL.
- **`startScan` and `getScanStatus` take the admin token as an argument** (#11), as `issuePairing`
  does: `startScan` through `postJson`, `getScanStatus` through its own `fetch`, each sending it as
  that request's bearer, so `getToken`
  is never read, a 401 or 403 never calls `onUnauthorized`, and an empty token is refused before
  any request. `startScan` sends an empty body: every library, incrementally.
- **The pairing poll spends the rate limit sparingly.** All three pairing operations share one
  per-address budget on the server, so one tab polling carelessly can deny pairing to the rest of
  the household (#361). `pollForToken` therefore treats a `404` as final, since the contract says it
  never turns into a token on retry (unknown, expired, claimed, or claimed from another address),
  and it never starts a new pairing by itself. Only answers that can still succeed are retried: a
  `202` after `pollIntervalSeconds` (at least a second), and a `429`, `5xx` or network failure after
  an exponential backoff capped at 60 s, or the server's `Retry-After` when that is longer. Five such
  failures in a row give up. No wait outlasts `expiresAt`, and claims are capped at one per second of
  the attempt's life.

## Not covered here

The pairing screen that calls `startPairing`, shows the user code and runs `pollForToken` is in
[`../pairing/README.md`](../pairing/README.md).
The player that uses `createStreamUrl` is in [`../player/README.md`](../player/README.md).
`listingClient` and `pendingClient`, the page tests' clients built on `fakeClient`, are in
`../testing/library.ts`, which imports Vitest; see [`../testing/README.md`](../testing/README.md).
