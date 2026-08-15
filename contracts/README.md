# The API contract

`openapi.yaml` is the API, and the only place it is defined. The Go server, the TypeScript client
and — one day — a Swift client are all generated from this file
([ADR 0007](../docs/decisions/0007-openapi-as-the-shared-contract.md)). Nothing in this directory is
generated; it is written by hand and everything else follows from it.

## What's in here

| Path | |
|---|---|
| `openapi.yaml` | OpenAPI 3.0.3. 13 operations across five tags: system, library, playback, media, admin. |

## How it works

```
                              ┌─► oapi-codegen             ─► server/internal/api/gen/gen.go
contracts/openapi.yaml ───────┤
                              └─► openapi-typescript       ─► packages/api-client/src/generated/schema.ts

                                  swift-openapi-generator  ─► .build/, at compile time  (future)
```

Changing the API is always the same three steps, in one commit:

```sh
$EDITOR contracts/openapi.yaml
make generate                  # rewrites both trees
make test                      # the contract tests run against this file directly
```

Both generated trees are committed, so a clone builds without running any generator and a diff shows
exactly what a contract change did to each client. Regenerating both from one command is what stops
the Go and TypeScript views drifting apart within a commit — see
[`../tools/README.md`](../tools/README.md) for how that is arranged.

The Swift path is drawn apart because it works differently, not because it is unfinished:
`swift-openapi-generator` is a SwiftPM build plugin that generates into `.build/` during
`swift build` and commits nothing. See [`../ios/README.md`](../ios/README.md).

## The rules a change has to satisfy

`server/contract_test.go` parses this file directly and fails the build on any of these. They are
tests rather than guidelines because each one is invisible until a client is being written.

- **Every node carries a `description`.** Operations, request bodies, responses, schemas, individual
  properties, parameters and headers. That prose is the API reference every generated client
  inherits; a missing description is documentation that never gets written.
- **`operationId`s are unique document-wide** and present on every operation. They become Go method
  names and TypeScript `operations` keys, so a collision is a compile error somewhere downstream.
- **Every list response is a named component** — `MovieList`, `SeriesList`, `ContinueWatchingList` —
  never an inline object. An inline list gives each generator an anonymous type that consumers
  cannot name.
- **Exactly two operations are unauthenticated.** The document sets `security: [bearerAuth]`
  globally; only `getHealth` and `streamMedia` override it with `security: []`. A third one appearing
  is a test failure, which is the point.

A companion test, `server/generated_output_test.go`, checks the other direction offline: every
`operationId` here appears in both generated trees, and neither tree is stale. It never runs a
generator.

## Design

**3.0.3, not 3.1.** Binary bodies need `type: string, format: binary`, which is unambiguous in 3.0
and handled by all three generators; 3.1's `contentMediaType` is not. The cost is that `nullable:
true` is only meaningful beside a `type`, so a `$ref` property cannot be nullable — such properties
are left out of `required` and omitted from responses instead of being sent as null.

**Two authentication schemes, not one.** `bearerAuth` is a per-device token stored hashed. `adminAuth`
is a separate bootstrap token that only reaches `/api/v1/admin/**`, because a scan is the most
expensive thing the server can be asked to do and its report discloses the filesystem layout.
Device pairing is deliberately absent from v1 — it is [#28](https://github.com/juthoff/Media-Player/issues/28).

**`streamMedia` is unauthenticated by design.** `<video>` and `AVPlayer` want a plain URL they can
issue their own range requests against, and neither will attach a bearer header. The stream token
carries its own HMAC signature instead. The `StreamToken` parameter description is effectively the
specification the server has to implement: constant-time comparison over the full untruncated MAC,
expiry checked against the server's clock, verification **before** the mount is touched so a bad
token cannot probe for file existence, signing key from config with no default, the URI redacted
wherever requests are logged, and a lifetime capped at one hour. Revocation cannot reach a signature
already issued, so the device recorded in the payload is for attribution only.

**`servers: [{url: /}]` is relative on purpose.** The PWA is embedded in the server binary and served
same-origin, so responses carry no CORS headers and none should be added
([ADR 0006](../docs/decisions/0006-lan-only-plain-http.md)).

**Every human-readable string in a response is derived from a filename.** There is no metadata
scraping, so titles come off disk. That makes them untrusted input, and the `info.description` says
so to every client author who generates against this file: render as text, never as markup.

## Not covered here

How each generator is invoked and configured is in [`../tools/README.md`](../tools/README.md). What
the generated Go and TypeScript actually look like is in
[`../server/internal/README.md`](../server/internal/README.md) and
[`../packages/api-client/README.md`](../packages/api-client/README.md) — including the one wart,
`BinaryBody` arriving as `string` on the TypeScript side and `[]byte` on the Go side.
