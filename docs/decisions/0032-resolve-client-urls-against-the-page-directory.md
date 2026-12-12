# 0032. Resolve the client's URLs against the directory it was served from

## Status

Accepted, 2026-11-16, for
[#762](https://github.com/juthoff/Media-Player-archive/issues/762). Extends
[0031](0031-serve-the-web-client-outside-the-contract.md), which assumed the
client is always served at `/`.

A consequence was added 2026-12-05 for
[#1271](https://github.com/juthoff/Media-Player-archive/issues/1271), the decision unchanged: under
Ingress the device token shares Home Assistant's origin, an accepted risk.

## Context

Home Assistant's Ingress serves an add-on in its sidebar at
`/api/hassio_ingress/<token>/`, behind Home Assistant's own login. The
Supervisor's proxy strips that prefix before forwarding, so the server still
sees `/`, `/assets/…`, `/api/v1/…` and `/stream/…`, and its router, its
reserved namespaces and `internal/webui` need no change.

The browser, though, is at the prefixed address, and every URL the client used
was root-absolute:

- the bundle's asset URLs, because Vite's `base` defaulted to `/`;
- the contract paths the client fills (`/api/v1/movies/{id}`, …);
- the stream URL the server returns (`/stream/<token>`), which goes straight
  into `<video src>`.

Each would leave the prefix and reach Home Assistant instead of the add-on.

The prefix holds a token that changes per session, so it can't be fixed at build
time. The Supervisor also tells the add-on the prefix in `X-Ingress-Path`.

## Decision

The client works out the prefix from its own address and puts it in front of
every root-absolute path. The server and the contract stay unaware of it.

- Vite builds with `base: "./"`, so `index.html` loads `./assets/…` relative to
  wherever it was served from.
- `documentBase(location.pathname)` is the page's directory without its trailing
  slash: `""` on the LAN port, `/api/hassio_ingress/<token>` behind Ingress.
- `createApiClient` takes that as `base` and prefixes it to every path it sends
  and to the `url` of every stream grant it returns. Nothing else in the client
  builds a URL.

## Alternatives considered and rejected

- **Read `X-Ingress-Path` on the server** and rewrite `index.html` or the
  stream URL with it. Any client on the LAN port can send that header, and
  [0029](0029-attribute-pairing-through-an-explicitly-trusted-proxy.md) already
  refuses to infer the proxy from it. It would also make the server rewrite a
  response body it now serves byte for byte from the embedded bundle.
- **Return a relative stream URL (`stream/<token>`) from the server.** This is
  a contract change for every client. A native client would then have to resolve
  the URL against a base it does not have, and the PWA would still need `base`
  for its own requests.
- **Make the client's paths relative (`api/v1/…`) and let `fetch` resolve
  them.** This also works, but the prefix becomes implicit in the document's
  address, so no test can state it. It also breaks the moment the page is served
  at any address other than its directory.

## Consequences

- The LAN port is unchanged: there `base` is `""` and every URL is what it was.
- The server answers Ingress requests from the Supervisor's proxy, addressed by
  the container's IP literal, which
  [0017](0017-answer-only-to-host-names-public-dns-cannot-produce.md) accepts
  without configuration. Pairing attribution behind the proxy needs the
  add-on's `trusted_proxies` and `trusted_hops` defaults (0029).
- Ingress renders the add-on in an iframe of Home Assistant's own page. A
  framing header added under 0031's consequences must allow that, or the
  sidebar panel goes blank.
- Any URL the client builds later (for example an `<img src>` for an `imageId`)
  has to take the same `base`. Building it anywhere other than the client
  reintroduces the bug.
- Behind Ingress the page's origin is Home Assistant's, not the add-on's, so the device token
  [0026](0026-keep-the-device-token-in-localstorage.md) keeps in `localStorage` is readable by
  every script Home Assistant's frontend runs (custom cards, other panels), and the add-on's
  Content-Security-Policy, which governs only its own document, cannot keep them out (#1271).
  Accepted: that script is installed by a Home Assistant administrator, who already holds the
  add-on's `admin_token`; a leaked device token grants only library reads and streams, and
  `revokeDevice` ends it. The LAN port is a separate origin with separate storage, for a household
  that would rather not share it. 0026's consequences carry the full reasoning.
