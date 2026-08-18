# The API contract

`openapi.yaml` is the API, and the only place it is defined. The Go server, the TypeScript client
and — one day — a Swift client are all generated from this file
([ADR 0007](../docs/decisions/0007-openapi-as-the-shared-contract.md)). Nothing in this directory is
generated; it is written by hand and everything else follows from it.

## What's in here

| Path | |
|---|---|
| `openapi.yaml` | OpenAPI 3.0.3. 19 operations across six tags: system, pairing, library, playback, media, admin. |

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
- **Exactly four operations are unauthenticated.** The document sets `security: [bearerAuth]`
  globally; only `getHealth`, `streamMedia`, `startPairing` and `claimPairing` override it with
  `security: []`. A fifth one appearing is a test failure, which is the point. The list grew once,
  for pairing, and the reason is recorded below rather than left to the diff.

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
Pairing sharpens that split rather than blurring it: `approvePairing` is what turns an
unauthenticated request into a device token, so it sits behind `adminAuth` with the scan operations.
`getServerInfo` is there for a third reason: `getHealth` answers to anyone who can reach the port,
and an exact build string is the first step in matching a published advisory to a host, so what
build is running and how long it has been up are read from an admin operation rather than from the
liveness probe.

**The pairing flow issues two codes, not one.** A device with no token cannot present one to ask for
one, so `startPairing` and `claimPairing` are unauthenticated and are therefore the only route from
no credential to a credential this API has. `startPairing` returns a short `userCode` the device
*displays* and a long `deviceCode` it *keeps*; a person reads the short one and approves it with the
admin token, and only the holder of the long one can then redeem the token. Collapsing them would
make the string being read aloud across a room the same string that mints the credential. The
contract states the rest as server requirements, in the same spirit as `StreamToken`: 128 bits of
entropy in `deviceCode` and 40 in `userCode`, a user-code alphabet with no visually confusable
characters, a `userCode` unique across every open attempt, constant-time comparison, single-use
consumption by one conditional write, a minutes-long expiry on the server's own clock, a global cap
on open attempts, and `429`. Both codes travel in request bodies, never in a path or query, so
neither can be left behind in an access log — on plain HTTP that log outlives the attempt many times
over.

Two of those bounds exist for reasons worth stating, because both are the kind of thing that looks
optional. The `userCode` must be unique among open attempts because `approvePairing` names an
attempt by that code alone — without uniqueness, flooding the server with attempts eventually lands
one that collides with the code a household is about to approve. And the per-address rate limit is
not sufficient by itself on a LAN, where one machine can help itself to as many source addresses as
it wants, which is why there is a global cap as well.

Device tokens do not expire; `revokeDevice` is what ends one, and `listDevices` exists so a lost
device can be named in order to be revoked. Revocation does not reach a stream URL already signed —
see `StreamToken` — which is why that lifetime is capped at an hour.

All of this is enforced as of [#13](https://github.com/juthoff/Media-Player/issues/13).
`server/internal/auth` runs the flow and keeps a hash of every code and every token; `server/internal/api`
decides which credential a route needs by asking its own router which route a request will reach, so
the four unauthenticated operations above are the four it exempts and everything else is refused by
default.

**A scan's expensive flag and its destructive one are two fields, not one.** `ScanRequest.full`
re-probes files that look unchanged: slow, safe, and repeatable. `allowEmptyRoot` lets a root the
walk found nothing under be reconciled anyway, which deletes every title beneath it — and because an
identifier is minted rather than derived from a path, the returning files come back as new titles
while the saved playback positions still name the old ones, so continue-watching for that library is
empty for good. `full` meant both until [#65](https://github.com/juthoff/Media-Player/issues/65),
where an operator re-probing after a parser change asked for the second by accident on any day the
NAS happened to be down. Splitting them is what makes the irreversible one deliberate, and it is why
`allowEmptyRoot` also has to name its `libraryIds`: unscoped, the one request that empties a root is
the same request that empties every root at once, which is precisely the outage it exists for.

**`streamMedia` is unauthenticated by design.** `<video>` and `AVPlayer` want a plain URL they can
issue their own range requests against, and neither will attach a bearer header. The stream token
carries its own HMAC signature instead. The `StreamToken` parameter description is effectively the
specification the server has to implement: constant-time comparison over the full untruncated MAC,
expiry checked against the server's clock, verification **before** the mount is touched so a bad
token cannot probe for file existence, no shipped default signing key — configured where an operator
supplies one, generated per install and persisted where they do not — and the HMAC key derived from
that value rather than used as configured, no signing at all below a minimum key length rather
than a signature that only looks strong, the URI redacted wherever requests are logged, and a
lifetime capped at one hour. Revocation cannot reach a signature already issued, so the device
recorded in the payload is for attribution only.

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
