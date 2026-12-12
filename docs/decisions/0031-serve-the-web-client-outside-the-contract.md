# 0031. Serve the web client outside the contract, from the fallback route

## Status

Accepted, 2026-11-14, for
[#21](https://github.com/juthoff/Media-Player-archive/issues/21). Extends
[0007](0007-openapi-as-the-shared-contract.md), which still stands: every
operation a client calls is defined in the contract. This record settles that
the files of the client itself are not such an operation.

## Context

[0004](0004-react-pwa-instead-of-native-ios.md) ships the client as a PWA
embedded in the server binary, so the add-on is one artifact. Once
`make build-web` copies `web/dist` next to a `go:embed` directive, the server
has a bundle — `index.html` and content-hashed files under `assets/` — and has
to answer requests for it from the same origin as the API.

Two things constrain where those answers come from:

- **The contract is where the API is defined** (0007), and `internal/api`
  derives authentication from it. Every route `make generate` registers needs a
  credential unless it is one of five open patterns, and three tests guard that
  set against growing: `server/contract_test.go`, `api/auth_test.go` and
  `api/contract_auth_test.go`.
- **The bundle has to be reachable with no credential.** A device loads the
  client before it holds a token — pairing is how it gets one.

The routing table already has an open route that is not an operation: the `"/"`
fallback, which answers every path no generated pattern claims with the
contract's 404, and which the authentication middleware leaves open because
there is nothing behind it to protect.

## Decision

The client's files are served from that fallback, and they do not appear in the
contract.

- The fallback serves a bundle file for GET and HEAD only. Any other method,
  and any path under `/api/`, `/healthz` or `/stream/`, gets the contract's 404
  without the bundle being looked at, so no file in `web/dist` can answer for a
  path an operation owns or might own.
- `internal/webui` serves exactly the files the bundle holds. A missing name, a
  directory, a dotfile or an invalid name goes back to the server's own 404, so
  every 404 still carries the error shape.
- There is no fallback to `index.html`: the client routes on the URL fragment,
  so every deep link is a request for `/`.
- The bundle passes through the same middleware as everything else, the host
  check of [0017](0017-answer-only-to-host-names-public-dns-cannot-produce.md)
  included.

## Alternatives considered and rejected

- **Declare `/`, `/index.html` and `/assets/{file}` in the contract.** Each
  would generate a server method returning HTML and a TypeScript client method
  nothing calls. Worse, each would be default-deny: making them reachable means
  a sixth open pattern and `security: []` in the contract, which is exactly the
  growth the three guard tests are there to resist, for routes that carry no
  API behaviour.
- **A separate listener or path prefix for the UI.** A second port is a second
  thing to expose from the add-on, and a prefix (`/ui/`) still needs `/` to
  answer something. Neither buys anything the fallback does not already give.
- **`http.FileServerFS` on the fallback.** It lists directories, redirects
  `/index.html` to `./`, and answers a miss in plain text, which no client of
  this API parses.

## Consequences

- Serving the client widens nothing an unauthenticated caller can reach: every
  path the fallback now answers with a file was reachable before and answered
  404. `openPatterns` stays at five and the guard tests are unchanged.
- An operation added to the contract always wins over a bundle file, because a
  generated pattern is more specific than `"/"`.
- A binary compiled without a web build embeds only the tracked placeholder,
  logs that it has no client at startup, and answers `/` with a 404. CI's
  `make test` builds that way.
- Response headers the bundle needs beyond `nosniff` and `Cache-Control` — a
  Content-Security-Policy and framing protection in particular — are set in
  `internal/webui`, not in the contract, and are tracked separately.
- Switching the client to path routing would need a fallback to `index.html`
  for unknown paths outside the reserved namespaces, and this record would need
  extending.
