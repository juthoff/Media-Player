# 0006. LAN-only over plain HTTP

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full.
Corrected 2026-09-06 for
[#31](https://github.com/juthoff/Media-Player-archive/issues/31): the decision stands,
but two statements of fact in it do not — see **Corrections** at the end.
Extended 2026-10-29 by [0016](0016-metadata-comes-from-sidecars-not-the-network.md), which rules
out fetching a title's metadata from the network on the strength of this record.
Extended 2026-10-30 by [0017](0017-answer-only-to-host-names-public-dns-cannot-produce.md), which
enforces against DNS rebinding the boundary this record assumes.
Corrected 2026-10-30 for
[#373](https://github.com/juthoff/Media-Player-archive/issues/373): a signed URL's
lifetime is measured on a clock that can read behind — see **Corrections**.
Extended 2026-11-09 by [0026](0026-keep-the-device-token-in-localstorage.md), which settles where
the web client keeps its device token, given that this record rules out secure cookies.
Extended 2026-11-10 by [0027](0027-bind-a-pairing-claim-to-the-literal-source-address.md), which
keeps a pairing claim bound to the literal source address on a dual-stack LAN.

## Context

Serving the client over HTTPS would unlock Service Workers, and with them the
PWA behaviours people expect: offline caching, an install prompt that behaves
like a native app, background sync.

On a home network there is no certificate authority to get a certificate from.
The options are a self-signed certificate — which every device rejects until it
is trusted by hand — or running a local CA and installing its root on every
phone, tablet and laptop in the house, then maintaining it. That is real ongoing
work, and it buys offline caching for a server that is unreachable when you are
away from home anyway.

## Decision

The server listens on plain HTTP and is reachable only from the LAN. There is no
Service Worker. Access control is a device token rather than user accounts, and
stream URLs are signed with an HMAC so a URL cannot be shared or guessed.

## Alternatives considered and rejected

- **A local CA with a trusted root on every device.** Certificate lifecycle
  management for a household, plus onboarding friction for every new device, in
  exchange for caching that has no use case here.
- **A self-signed certificate.** Browser warnings on every device, and iOS in
  particular makes accepting one deliberately awkward. Worse than plain HTTP,
  which at least does not pretend.
- **Exposing the server to the internet behind a real certificate.** Turns a
  household file server into an attack surface and puts a personal video library
  one misconfiguration away from being public. Out of scope entirely.
- **A tunnel or VPN for remote access.** Would work, and would justify HTTPS,
  but remote viewing is not a requirement. Nothing here prevents adding one
  later; it would supersede this record.

## Consequences

- No Service Worker, so no offline caching and no installable-app behaviour.
  Combined with [0004](0004-react-pwa-instead-of-native-ios.md), the client is
  online-only by design.
- Traffic is unencrypted on the local network. Accepted: the threat model is a
  home LAN, and the content is a personal video collection.
- Authentication cannot lean on secure cookies or the Web Crypto API, both of
  which require a secure context. Device tokens and HMAC-signed stream URLs are
  the mechanism instead, and the signing key never reaches the client.
- Signed stream URLs must expire, because a plain-HTTP URL is trivially
  observable on the network it travels over.
- "Reachable only from the LAN" does not mean only LAN *software* reaches it:
  any page open in a household browser can send requests to it. The server
  sends no CORS headers, but that only blocks requests the browser preflights.
  So every request body must be `application/json`, which a cross-origin page
  can send only after a preflight
  ([#359](https://github.com/juthoff/Media-Player-archive/issues/359)). Without that
  rule, a `text/plain` POST could open pairing attempts against the
  credential-free routes from any tab. DNS rebinding gets around both,
  because the page then counts as same-origin; that is
  [#372](https://github.com/juthoff/Media-Player-archive/issues/372).

## Corrections

Corrected 2026-09-06 for
[#31](https://github.com/juthoff/Media-Player-archive/issues/31). The decision above
stands: the server is still LAN-only, plain HTTP, with device tokens and
HMAC-signed stream URLs as the mechanism the lack of TLS forces. Two
statements of fact in it do not hold as written.

- **"stream URLs are signed with an HMAC so a URL cannot be shared or
  guessed."** The signature makes a URL unguessable; nothing makes it
  unshareable. `contracts/openapi.yaml`'s `StreamToken` parameter — the
  description `streamMedia` inherits, and the specification the server is
  written against — states the actual guarantee directly: a signed URL is
  "a bearer credential for one file until it expires", and revocation cannot
  reach one that has already been issued and shared, so `revokeDevice` stops
  a device obtaining new URLs without invalidating any it already holds. What
  this record's decision buys is that a URL cannot be forged and cannot
  outlive its signed lifetime — not that it cannot be handed to someone else.
- **"Traffic is unencrypted on the local network. Accepted: the threat model
  is a home LAN, and the content is a personal video collection."** Written
  when credential issuance was explicitly out of band — the v1 contract had
  no pairing endpoint. [#28](https://github.com/juthoff/Media-Player-archive/issues/28)
  moved pairing onto the wire, which widens what an on-path observer gets:
  sniffing an `Authorization` header only clones a device already approved,
  but sniffing a pairing exchange lets an attacker enrol an *additional*
  device the household never held, and the pairing flow's single-use rule
  makes that theft look to the real device like a glitch worth retrying
  rather than an intrusion. `contracts/openapi.yaml`'s `startPairing`
  description states this consequence directly, along with the mitigations
  that bound it: short expiry, a per-address rate limit, a global cap on
  open attempts, and binding a claim to the address that opened it. Those
  narrow the window rather than close it — the address check answers a
  captured code replayed from anywhere else with the same `404` an unknown
  one gets, but an observer already able to spoof an address on the segment
  can claim from the victim's own. This record's original acceptance did not
  have that exposure in view.

  [#362](https://github.com/juthoff/Media-Player-archive/issues/362) gives back part
  of that binding, deliberately and for one kind of code only. The
  per-address-group cap cannot tell a flood from the household on a LAN that
  shares one IPv6 `/64`, so `issuePairing` lets someone holding the admin
  token open an already-approved attempt on a new device's behalf, outside
  both caps. The operator is not the device that claims it, so that code is
  not bound to an address: captured in transit, it can be claimed from
  anywhere. It is bounded by single use, the same short expiry, revoking the
  device the response names, and the admin token needed to mint one at all.
  Attempts opened through `startPairing` keep the address binding unchanged.

Corrected 2026-10-30 for
[#373](https://github.com/juthoff/Media-Player-archive/issues/373). The round above
says a signed URL "cannot outlive its signed lifetime". That holds only as
measured by the server's clock, and the Pi has no battery-backed RTC: before
NTP first synchronises after a boot, or after a backward step, that clock reads
behind, and a captured URL whose expiry it has not yet reached verifies again.
Verify now refuses an expiry more than the one-hour cap ahead of its clock,
which bounds what a step can revive to one hour's worth of expiries without
closing it. `server/internal/streaming/doc.go` records the accepted remainder.
