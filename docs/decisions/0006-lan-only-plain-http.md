# 0006. LAN-only over plain HTTP

## Status

Accepted, 2026-08-14. Taken during planning and first recorded in the project
README; transcribed here in full.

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
