# 0010. A thumbnail's own id is its capability

## Status

Accepted, 2026-09-05. Settles [#26](https://github.com/juthoff/Media-Player-archive/issues/26).
Extended 2026-09-08 by [0012](0012-keep-the-image-id-as-the-cache-filename.md)
for [#354](https://github.com/juthoff/Media-Player-archive/issues/354): the id is also
the cached frame's filename on disk, and 0012 records why that exposure is
accepted rather than renamed away.

## Context

`getImage` (`GET /api/v1/images/{id}`) inherited the contract's global bearer
requirement by default, the same as every other read. `streamMedia` needed its
own exemption from the start, for the reason [0006](0006-lan-only-plain-http.md)
already records: a `<video>` element cannot attach an `Authorization` header,
so the credential travels in the URL instead, as an HMAC-signed, time-limited
token. `<img src>` has the identical limitation, and `getImage` had no answer
to it — the two exits available to an implementer were a long-lived device
token pasted into a query string, which never expires and sits in browser
history and server logs, or exempting the route with no capability at all,
which serves any thumbnail to anyone on the LAN who can guess or enumerate an
id sequentially.

`imageId` was already content-addressed before this record: `library.ImageID`
hashes the thumbnail recipe, the file's `library_id`, its relative path, size
and modification time, truncates to 128 bits, and encodes the result as
unpadded lowercase base32 — 29 characters in all: `im_` and 26 of `[a-z2-7]`.
An early draft of this record treated `library_id` — minted
by `crypto/rand`, not derived from anything on the share — as the value's only
secret, on the theory that the hash could not be reconstructed from filesystem
metadata alone. That theory does not survive contact with the rest of the
contract: `library_id` is a required field on every summary a paired device
receives, so any device that has made one authenticated call already holds it,
and could then compute the id of a file it was never shown from nothing more
than that file's path, size and modification time — all readable from the
share by anyone with an SMB mount, a threat actor this project already treats
as realistic elsewhere. A revoked device's already-learned `library_id` would
keep producing valid ids forever, since nothing about it can be rotated per
device.

The hash is keyed instead: `library.ImageID` takes a key, and
`library.DeriveImageIDKey` derives it via HKDF from the same configured secret
`streaming.NewSigner` derives its own signing key from — independently, via a
distinct HKDF info string, so the two derived keys share no material even
though they trace back to one configured value. No API response ever
discloses this key, so producing a valid id for any file — shown to that
caller or not — now requires holding it, not merely having listed a library
once. An unkeyed HMAC is still a valid one, so the key is enforced rather than
assumed (#355): `library.ImageID` returns `library.ErrNoImageIDKey` instead of
an id for any key that is not the `sha256.Size` bytes `DeriveImageIDKey`
returns, and `DeriveImageIDKey` refuses an empty secret.

Extending `streamMedia`'s exact pattern to images was the other option on the
table: a signed, expiring token minted by a `createImageUrl`-style operation,
mirroring `createStreamUrl`. It was rejected for two reasons specific to how
images are used, not because the pattern is wrong for streaming:

- `imageId` appears inline on every summary a list operation returns —
  `MovieSummary`, `SeriesSummary`, `EpisodeSummary`, `ContinueWatchingItem` —
  precisely so a grid of a few thousand titles can render its poster tiles
  from the same response that populated the grid. A signed-URL issuance step
  would turn one list request into one list request plus one image-URL
  request per tile visible at once.
- A time-limited token defeats the caching #196 wants for exactly this
  resource: a poster is requested once per page load and should never be
  requested again while it has not changed, which needs a URL stable enough
  for a browser to cache indefinitely and revalidate cheaply. A token that
  expires forces a new URL, and therefore a fresh request, on every list
  reload regardless of whether the underlying frame changed.

## Decision

`getImage` is declared `security: []`. The id in the path is the sole
capability: a 128-bit HMAC keyed on a secret no API response ever discloses
is what stands between an unauthenticated request and a thumbnail, the same
way `streamMedia`'s signature is what stands between an unauthenticated
request and a stream. Producing a valid id without that key is
computationally infeasible; *observing* one already produced is a different
question, addressed honestly in Consequences rather than assumed away.

## Alternatives considered and rejected

- **A long-lived device token in a query string.** Never expires, appears in
  server access logs and browser history, and is exactly the credential every
  other operation exists to protect — reusing it here would make a poster
  request as powerful as pairing a new device.
- **`security: []` with no capability at all (sequential or short ids).**
  `imageId` was already 128 bits wide before this record, so the marginal
  cost of keeping the width is zero; giving it up would let any LAN host
  enumerate every thumbnail with no credential of any kind. Width alone was
  not enough, though — see Context on why the pre-record derivation still
  needed correcting to make that width mean what it was supposed to.
- **Extend `streamMedia`'s signed, expiring token to images.** Rejected for
  the two reasons in Context: it adds a request per grid tile that today
  costs nothing, and it defeats the long-lived caching a content-addressed id
  is otherwise able to offer.

## Consequences

- An `imageId` is not a stream token: it does not expire, and this server
  cannot revoke one individually. What can end its validity is the frame
  changing (which mints a new id under the same key) or the underlying title
  leaving the index and its cached frame being swept — and the sweep only
  runs after a scan that reconciled every configured root cleanly, so one
  persistently failing root can leave a removed title's id valid indefinitely.
  Whoever holds a still-valid id can fetch that thumbnail for as long as it
  stays valid, from anywhere on the LAN, with no further credential. Replacing
  the configured secret moves every id in the index at once, which is the
  closest thing to bulk revocation available here, but it is not immediate
  either: the frames the old ids name stay on disk under their old filenames
  until a sweep collects them, and the whole cache is re-extracted afterwards.
  See `library.ImageID` for what that costs.
- Producing an id without the key is infeasible, but *reaching* one a legitimate
  caller already produced is not gated on holding the key at all, the same
  gap [#31](https://github.com/juthoff/Media-Player-archive/issues/31) records for
  stream URLs: this server runs on plain HTTP by [0006](0006-lan-only-plain-http.md),
  so a passive observer on the LAN segment collects an id from a poster
  request the same way one could collect a stream URL, with no time bound
  once it is seen, unlike a stream URL. #31's own correction is "unguessable
  **and time-bounded**, not unshareable" — this record can only claim the
  first half. The trade this decision makes is deliberate — see Context and
  Alternatives — but it means an image id observed once is not meaningfully
  less exposed for having been "authenticated" to reach.
- The request log does not record an image id: `server/internal/api/middleware.go`'s
  `redactPath` collapses `/api/v1/images/{id}` the same way it collapses
  `/stream/{token}`, on the same reasoning — a credential that never expires
  is a *stronger* reason to keep it out of an unrotated log, not a weaker one,
  which an earlier draft of this record had backwards.
- `getImage` joins `getHealth`, `streamMedia`, `startPairing` and
  `claimPairing` as the fifth route this API leaves reachable with no
  credential — `server/internal/api/auth.go`'s `openPatterns` and the two
  test files that mirror it by design record the full, closed set.
- [#196](https://github.com/juthoff/Media-Player-archive/issues/196) can now implement
  serving against a fixed contract: read the cached file for the id, answer
  `404` for one with no file, and validate the id's shape before it is ever
  joined into a path — none of that depends on how the id reached the client.
  That last part was #196's own work and not something it inherited: when
  this record was written nothing enforced the contract's `Id` pattern on the
  serving side, because nothing yet bound an untrusted `id` to a filesystem
  path. The generated server takes `id` as a plain string with no pattern
  check, and `server/internal/scanner/thumbnail.go`'s `thumbnailPath` joins
  only ids it minted itself — which its own comment says in as many words,
  having claimed the opposite before this record was written. #196 closed the
  gap with `imageIDPattern` in `server/internal/api/image.go`, first as the
  contract's `Id` pattern, and
  [#364](https://github.com/juthoff/Media-Player-archive/issues/364) tightened it to
  exactly the shape `library.ImageID` mints: the contract's pattern admits
  uppercase, so an uppercased id passed it and was then served from a
  case-insensitive filesystem (APFS, an SMB share) with the lowercase frame
  and an ETag no scan ever issued, while ext4 on the Pi missed — the same URL
  answering differently by host. The contract's shared `Id` schema is
  unchanged; the server-side check is a strict subset of it, and the server
  mints nothing that subset refuses.
