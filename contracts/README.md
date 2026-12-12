# The API contract

`openapi.yaml` is the API, and the only place it is defined. The Go server, the TypeScript client
and — one day — a Swift client are all generated from this file
([ADR 0007](../docs/decisions/0007-openapi-as-the-shared-contract.md)). Nothing in this directory is
generated; it is written by hand and everything else follows from it.

## What's in here

| Path | |
|---|---|
| `openapi.yaml` | OpenAPI 3.0.3. 21 operations across six tags: system, pairing, library, playback, media, admin. |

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
make test                      # lints this file, and the contract tests run against it directly
```

`make test` also lints the document, through `make lint-contract`. That target runs
`@redocly/cli`, pinned in the root `package.json`, with its `recommended` ruleset. The lint checks
structure: the document is valid OpenAPI and every `$ref` resolves. It fails on errors and only
prints warnings, and it skips with a message where `npm ci` has not run. CI always runs `npm ci`, so
the lint runs on every push and pull request
([#32](https://github.com/juthoff/Media-Player-archive/issues/32)). The rules below are the repository's
own and sit on top of the lint.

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
- **Exactly five operations are unauthenticated.** The document sets `security: [bearerAuth]`
  globally; only `getHealth`, `streamMedia`, `getImage`, `startPairing` and `claimPairing` override
  it with `security: []`. A sixth one appearing is a test failure, which is the point. The list has
  grown twice — for pairing, and for `getImage` in
  [ADR 0010](../docs/decisions/0010-image-ids-are-the-capability.md) — and each reason is recorded
  below rather than left to the diff.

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
build is running, how long it has been up, and whether the signing key it started with is still
usable are read from an admin operation rather than from the liveness probe — a bad key does not
stop the server from starting or from answering `getHealth` with `200`, so this is the only place
that state is visible before a client tries to stream and fails. It is meant for occasional
operator use rather than a polling target, since the admin token it costs travels in the clear on
this LAN and the signing-key state it reports cannot change without a restart — nothing is learned
by asking twice.

**The pairing flow issues two codes, not one.** A device with no token cannot present one to ask for
one, so `startPairing` and `claimPairing` are unauthenticated and are therefore the only route from
no credential to a credential this API has. `startPairing` returns a short `userCode` the device
*displays* and a long `deviceCode` it *keeps*; a person reads the short one and approves it with the
admin token, and only the holder of the long one can then redeem the token. Collapsing them would
make the string being read aloud across a room the same string that mints the credential. The
contract states the rest as server requirements, in the same spirit as `StreamToken`: 128 bits of
entropy in `deviceCode` and 40 in `userCode`, a user-code alphabet with no visually confusable
characters, a `userCode` unique across every open attempt, constant-time comparison, single-use
consumption by one conditional write, a minutes-long expiry on the server's own clock, a cap on open
attempts — both across the whole server and per caller's own address group — and `429`. Both codes
travel in request bodies, never in a path or query, so neither can be left behind in an access log —
on plain HTTP that log outlives the attempt many times over.

Two of those bounds exist for reasons worth stating, because both are the kind of thing that looks
optional. The `userCode` must be unique among open attempts because `approvePairing` names an
attempt by that code alone — without uniqueness, flooding the server with attempts eventually lands
one that collides with the code a household is about to approve. And the per-address rate limit is
not sufficient by itself on a LAN, where one machine can help itself to as many source addresses as
it wants — a SLAAC-delegated /64 hands out an effectively unlimited number, no spoofing required —
which is why the global cap is joined by a third bound on how many attempts one address, or one
IPv6 /64, may hold at once. That third bound has a known limit of its own: on the ordinary home LAN,
where every device shares one delegated /64, it bounds the household's own ceiling rather than
isolating a flooding device from it, so a host already on the pairing LAN can still deny pairing —
more cheaply than exhausting the global cap alone would have required, not less. What it stops
outright is a flooding device reachable from a different address block, such as one already isolated
onto its own VLAN or guest network.

Device tokens do not expire; `revokeDevice` is what ends one, and `listDevices` exists so a lost
device can be named in order to be revoked. Revocation does not reach a stream URL already signed —
see `StreamToken` — which is why that lifetime is capped at an hour.

All of this is enforced as of [#13](https://github.com/juthoff/Media-Player-archive/issues/13).
`server/internal/auth` runs the flow and keeps a hash of every code and every token; `server/internal/api`
decides which credential a route needs by asking its own router which route a request will reach, so
the five unauthenticated operations above are the five it exempts and everything else is refused by
default.

**A scan's expensive flag and its destructive one are two fields, not one.** `ScanRequest.full`
re-probes files that look unchanged: slow, safe, and repeatable. `allowEmptyRoot` lets a root the
walk found nothing under be reconciled anyway, which tombstones every title beneath it and, once the
retention window passes with the files still absent, reaps them — and because an identifier is minted
rather than derived from a path, files returning after that come back as new titles
while the saved playback positions still name the old ones, so continue-watching for that library is
empty for good. `full` meant both until [#65](https://github.com/juthoff/Media-Player-archive/issues/65),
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

**`getImage` is unauthenticated too, and not in the same way.** `<img src>` has the identical
limitation to `<video>` — no bearer header — but the answer is not a second signed-URL flow. An
`imageId` appears inline on every summary a list operation returns, so an issuance step would cost
one extra request per poster tile on screen, and an expiring URL would defeat the caching a
content-addressed identifier otherwise offers. So the id *is* the capability: 128 bits of an HMAC
keyed on a server-side secret no API response ever discloses — not, as an earlier draft of ADR 0010
tried, a plain hash salted by `library_id`, which turned out to be public to every paired device and
therefore no secret at all. The consequence is stated in
[ADR 0010](../docs/decisions/0010-image-ids-are-the-capability.md) and repeated in the operation's
own description — unlike a stream token, an image id does not expire and cannot be revoked short of
the frame changing, and it is observable on the wire the same way a stream URL is, so it is
unguessable rather than unshareable.

**`getSubtitle` is not unauthenticated, though `<track src>` has the same limitation.** A subtitle
carries the film's dialogue, which ADR 0019 judged closer to the film than a poster is, so its id is
not made the capability. The operation inherits `bearerAuth`: a web client fetches the WebVTT with
its token and hands `<track>` a Blob URL, which is same-origin and needs no CORS. Its id is still a
keyed HMAC and still redacted from logs. See
[ADR 0025](../docs/decisions/0025-authorise-subtitle-fetches-with-the-device-token.md). Its
`Cache-Control` is `private` rather than `getImage`'s `public` for the same reason: the body was
fetched with a credential, so no shared cache may hand it on.

**Every operation declares a `500`.** Nothing about a database fault, an unreachable mount or a bug
is specific to the operation that tripped over it, so the one `InternalError` response hangs off all
21 rather than off whichever ones happen to touch storage —
[#29](https://github.com/juthoff/Media-Player-archive/issues/29). `getHealth` included, which reads neither
the index nor the mount: a panic in any handler is recovered and answered that way, so an operation
that declared no `500` would be describing a guarantee the server cannot make. A new operation gets
one too, and because the response is shared that is a single `$ref`. `server/contract_test.go`
enforces it, quantified over every operation, and refuses an inline `500` in place of the `$ref` —
unlike the `429` rule above, which tolerates one — since the whole point of the shared component is
that one sentence reaches all three generated clients.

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
