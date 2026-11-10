# The web client's API access

How the browser talks to the server: a small client typed by the generated contract, and the
device token that authorises it. Everything in `web/` that reaches `/api/v1` goes through here.

## What's in here

| Path | |
|---|---|
| `client.ts` | `createApiClient({ fetch, getToken, onUnauthorized })`: `getMovie`, `getEpisode`, `createStreamUrl` and `getSubtitle` (WebVTT as text), typed from `@media-player/api-client`. A non-2xx answer becomes `ApiError { status, code }`. |
| `client.test.ts` | Paths and id encoding, the Bearer header (never the URL), the `Accept` type, error mapping, 401 handling, and nothing written to the console. |
| `deviceToken.ts` | `readDeviceToken`, `writeDeviceToken`, `clearDeviceToken` on `localStorage` key `media-player.device-token`. |
| `deviceToken.test.ts` | Round trip, clear, the empty-string case, and storage that throws. |

## How it works

```
App ──createApiClient──► client.getMovie(id) ──fetch──► GET /api/v1/movies/{id}
                │                                        Authorization: Bearer <readDeviceToken()>
                └─ onUnauthorized = clearDeviceToken ◄── 401
```

`fetch` is injected, so tests and stories run against a fake with no network and no mocking library.
`App` passes the browser's own `fetch` and wires a 401 to `clearDeviceToken`. Each operation's
return type is read from the contract's `paths[...].get.responses[200]`, so `make generate`
followed by `tsc` finds every caller a contract change breaks.

## Design

- **Here, not in `packages/api-client`.** That package is types only; a runtime export there would
  need its own build step first ([`../../../packages/api-client/README.md`](../../../packages/api-client/README.md)).
- **The token lives in `localStorage`**
  ([ADR 0026](../../../docs/decisions/0026-keep-the-device-token-in-localstorage.md)): plain HTTP
  rules out secure cookies and Web Crypto
  ([ADR 0006](../../../docs/decisions/0006-lan-only-plain-http.md)). It travels only as a header,
  is never logged, and a 401 forgets it.
- **The server's error `message` is not passed on.** The contract reserves it for logs; `ApiError`
  carries `status` and the machine-readable `code`, and the page picks the words.
- **The URL comes from the contract key.** `get("/api/v1/movies/{id}", { id })` fills the template
  that also types the answer, so a path typo or a contract change fails `tsc`. A parameter of `.`,
  `..` or the empty string is refused with `ApiError` 400 before any request, because
  `encodeURIComponent` leaves dots alone and a dot segment would send the token to another route.
- **`getSubtitle` returns text, not JSON.** A `<track src>` cannot send the token, so the player
  fetches the WebVTT here and makes a Blob URL of it
  ([ADR 0025](../../../docs/decisions/0025-authorise-subtitle-fetches-with-the-device-token.md)).
  It shares `get`'s token, header and error handling through `send`, and checks its path against
  the contract's `paths` with `satisfies`, since `get` admits only JSON answers.
- **Network failures and aborts are not wrapped.** They reject with what `fetch` gave, so a caller
  can tell an abort from a refusal.

## Not covered here

Pairing (obtaining a token) is not built yet. The player that uses `createStreamUrl` is in
[`../player/README.md`](../player/README.md).
