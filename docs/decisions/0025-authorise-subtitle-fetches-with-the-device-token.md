# 0025. Authorise subtitle fetches with the device token

## Status

Accepted 2026-11-06, for [#608](https://github.com/juthoff/Media-Player-archive/issues/608). Extends
[0019](0019-select-tracks-in-the-player-and-convert-subtitles-once-at-scan-time.md), which left
open how the operation serving a cached subtitle is authorised; everything 0019 decided stands,
including the three things it fixed whatever this record chose. Leaves
[0010](0010-image-ids-are-the-capability.md) standing for thumbnails: this record declines to
extend it to subtitles.

## Context

`getSubtitle` returns one subtitle track of a title as the WebVTT file the scan converted and cached
on the server's SSD. Its id, the `id` of a `SubtitleTrack` in a movie's or an episode's `mediaInfo`,
is an HMAC under its own key over the converted bytes (0019), so it is unguessable and never changes
for an unchanged file.

Three ways to authorise the fetch were on the table, and the constraint between them is the browser:
a `<track src>` element, like an `<img src>`, cannot attach the `Authorization` header every other
library read requires. 0010 answered that constraint for thumbnails by making the id the capability.
0019 declined to inherit that answer by default, because a subtitle carries the film's dialogue —
closer to the film than a poster is.

## Decision

**`getSubtitle` inherits the contract's global `bearerAuth`, like every library read. A client
fetches the file itself with its device token and gives the player the body, not the URL.**

- **Web.** The PWA calls `fetch` with its token, makes a Blob URL from the response, and sets that as
  the `<track>` element's `src`. A `blob:` URL is same-origin by construction, so no `crossorigin`
  attribute is needed and no `Access-Control-Allow-Origin` is sent, as 0019 already required.
- **iOS.** AVPlayer's subtitle loading goes through the app's own request, which carries the header
  as any other API call does.
- **Caching.** The id is content-addressed, so a response may be cached for a long time, but only
  `private`: it was fetched with a credential. The contract describes this as its own
  `SubtitleCacheControl` header, `private, max-age=31536000, immutable`, rather than reusing the
  image header, which is public.
- **The id stays keyed and redacted.** It no longer authorises anything on its own, but 0019's
  reasons for keying it and keeping it out of logs — a plain hash would confirm the household owns a
  title, and a never-expiring name has no business in a log — hold either way.
- **The open operations stay five.** `getHealth`, `startPairing`, `claimPairing`, `streamMedia` and
  `getImage` are still the only operations without a device token; no allowlist changes.

## Alternatives considered and rejected

- **The id is the capability, as 0010 does for images.** No fetch-and-Blob step, and a `<track src>`
  could name the route directly. Rejected for 0019's reason: the dialogue of a film is closer to the
  film than its poster, and an id observed on the plain-HTTP LAN would open it forever, with no
  expiry and no per-device revocation to bound it.
- **A signed, expiring URL, as for streams.** Revocable by expiry, and still usable as a bare
  `<track src>`. Rejected because it needs an issuance round-trip and a second signed-token type
  for a file of a few kilobytes that a player fetches once per playback, when the client already
  holds a credential that works.
- **CORS headers so `<track crossorigin>` works.** Rejected: the PWA is served from the server
  itself, so nothing is cross-origin, and the contract's `servers` description forbids a wildcard
  origin. Adding one would open the route to any page the household visits.

## Consequences

- The web player holds the subtitle in memory as a Blob for as long as the `<track>` uses it, and
  revokes the URL when it is done. At a few kilobytes per track that is nothing on a phone.
- A request from a revoked device is refused, as for any other library read. That is the property
  the id-as-capability model could not offer.
- Of the three operations tagged `media`, `getSubtitle` is the one behind the device token, which
  is why it declares a `401` and `streamMedia` and `getImage` do not.
