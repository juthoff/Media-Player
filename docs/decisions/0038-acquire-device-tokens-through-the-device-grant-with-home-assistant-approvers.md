# 0038. Acquire every device token through the device grant, with Home Assistant users as approvers

## Status

Accepted 2026-12-08, for [#1293](https://github.com/juthoff/Media-Player-archive/issues/1293). Extends
[0029](0029-attribute-pairing-through-an-explicitly-trusted-proxy.md), whose list of trusted proxies
now also decides whether a request's Home Assistant identity is believed, and
[0026](0026-keep-the-device-token-in-localstorage.md), which said where the web client keeps its
token but not how a household member gets one without the admin token. Both stand.

The Supervisor behaviour this rests on was observed on a real Raspberry Pi on 2026-12-08
([#1294](https://github.com/juthoff/Media-Player-archive/issues/1294); the record is in
[`deploy/addon/README.md`](../../deploy/addon/README.md)).

Extended 2026-12-09 by [0039](0039-a-home-assistant-user-has-no-device.md), which settles what
stands in for the device on a request the identity authorised.

Extended 2026-12-09 by [0040](0040-believe-the-home-assistant-identity-only-from-proxies-listed-for-it.md):
the peer whose identity headers are believed is named by `http.identityProxies`, not by
`http.trustedProxies`.

## Context

A device gets its token in one of two ways today. The device-code flow runs `startPairing`, shows a
user code on the device, has someone approve that code with `approvePairing`, and ends with
`claimPairing`. The other way is a code an admin issues with `issuePairing`, which the device
claims. Both need the admin token, and household members should not have to handle it. A native
iOS app (M7) and possibly an Apple TV client are planned, so whatever replaces the admin token has
to work for every client, over plain-HTTP LAN ([0006](0006-lan-only-plain-http.md)), without
redirect URIs or custom URL schemes.

When the add-on is reached through Home Assistant Ingress, Home Assistant has already authenticated
the user. On the Pi, every Ingress request reached the add-on from the Supervisor's proxy,
`172.30.32.2`, carrying the user in `X-Remote-User-Id`, `X-Remote-User-Name`,
`X-Remote-User-Display-Name` and `X-Remote-User-Groups` (`system-admin` for an administrator). A
browser could not forge them through Ingress: values it sent itself arrived replaced by the
logged-in user's. On the add-on's host port the same headers arrive exactly as a client wrote them,
but from that client's own LAN address, never from the Supervisor's.

Two more observations bear on the open questions. With the add-on's `panel_admin` at its default,
`true`, a non-admin Home Assistant user has no sidebar entry and is sent to the login page by the
panel URL. And a fragment on the panel URL (`http://<home assistant>:8123/local_mediaplayer#…`)
never reaches the add-on's page: logged in, Home Assistant keeps it in its own address bar and opens
the add-on at its start page; not logged in, the login drops it first.

## Decision

**Every client acquires its token through the OAuth 2.0 Device Authorization Grant (RFC 8628),
which the contract already implements in shape: device code, user code, polling, single issuance and
revocation.** The PWA, the iOS app and any later client start a pairing, show the user code and
poll. `issuePairing` stays as the admin's way to hand a code to a device that cannot show one.

**Our server stays the only issuer.** Clients hold our own per-device, revocable token
(`localStorage` in the PWA per 0026, the Keychain in the iOS app). Home Assistant only answers *who
approved*. No client ever holds a Home Assistant token.

**Approvers are pluggable, and there are two.**

- **The admin token** keeps working unchanged. The development image has no Home Assistant, and it
  is the fallback when Home Assistant is down.
- **A Home Assistant user, identified through Ingress.** A request is attributed to a Home Assistant
  user only when its connecting peer is inside `http.trustedProxies`, the list 0029 introduced, and
  it carries a non-empty `X-Remote-User-Id`. An address in `http.trustedHops` does not count: hops
  are skipped in a header, never trusted as the peer. From every other peer the identity headers are
  ignored, so a request that relies on them alone is refused as unauthenticated. With no trusted
  proxy configured, which is the server's default, no request has an identity.

**Every Home Assistant user may approve a device**, not only administrators. Household members pair
their own phones and tablets. `X-Remote-User-Groups` is therefore not consulted for approval. The
add-on manifest sets `panel_admin: false` so that a non-admin can reach the panel at all; that change
ships with the approval page ([#1296](https://github.com/juthoff/Media-Player-archive/issues/1296)), and what
a non-admin's Ingress requests carry under it is checked on the Pi then.

**The approver is recorded.** A device approved by a Home Assistant user stores that user's id and
name, and `listDevices` shows them, so an administrator can see who let a device in before revoking
it.

**The approval page confirms before it approves.** A preview operation takes the user code in the
request body (never the path, which would put a live code into access logs) and returns the waiting
device's name and expiry without approving anything. It answers the same `404` for an unknown and an
expired code, and it shares the user-code rate limit with `approvePairing`. The page shows the name
through `IsolatedText` ([#370](https://github.com/juthoff/Media-Player-archive/issues/370)) and asks whether
this is the user's own device: the remote-phishing mitigation of RFC 8628 §5.4. There is no list of
pending attempts: a list lets a user tap an attacker's attempt without ever comparing codes, which
defeats the confirmation.

**The waiting device names the place, not a link.** It shows the user code and says to open Media
Player in Home Assistant and enter it there. There is no `verification_uri_complete`: a code in the
panel URL's fragment never reaches the add-on's page, and the server cannot know Home Assistant's
address as each device sees it.

**A request through Ingress is authorised by the Home Assistant identity alone.** The sidebar then
needs no pairing, and no device token sits in `localStorage` on Home Assistant's origin, which
removes the exposure 0026 accepted for
[#1271](https://github.com/juthoff/Media-Player-archive/issues/1271). The same peer rule decides it. This is
built as its own change, after approval through Ingress
([#1295](https://github.com/juthoff/Media-Player-archive/issues/1295)) has landed. Until then, the sidebar
pairs like any other client.

## Alternatives considered and rejected

- **Hand the device token from the sidebar to the browser** (copy, link or QR code). A long-lived
  credential would sit in clipboards, history and screenshots.
- **A password form checked against Home Assistant** (`auth_api`, the resource-owner password
  grant). Our page would handle Home Assistant passwords over plain HTTP and skip their MFA, and the
  grant is dropped from OAuth 2.1.
- **Authorization Code with PKCE against Home Assistant as the primary flow.** It needs redirect-URI
  handling that plain-HTTP LAN and native apps make awkward. It stays possible later as one more
  approver, for a single-device login in the iOS app.
- **Only Home Assistant administrators approve**, enforced from `X-Remote-User-Groups` as well as
  through `panel_admin`. It would keep pairing in fewer hands, but every household member would
  still need an administrator for each new device, which is the burden this decision removes.
- **A link with the user code filled in, through the panel URL's fragment.** It never reaches the
  add-on's page (#1294). A query string on the panel URL was not tried, and nothing here needs it.
- **An add-on option holding Home Assistant's URL**, so the waiting device can show a link to the
  panel. It is one more setting to get right, for a link that saves the user only opening the
  sidebar, and it would still leave the code to be typed.

## Consequences

- Any Home Assistant account can pair a device, including one created for a guest, and the token it
  lets in reads the whole library until it is revoked. The approver's name on the device and
  `revokeDevice` are the remedy. Accepted for a household.
- The identity is only as trustworthy as `http.trustedProxies`. An operator who lists anything but
  the Supervisor, such as the whole `172.30.32.0/23`, lets that host name any Home Assistant user,
  and so approve pairings and, once identity authorises Ingress requests, read the library. 0029
  already made that list a security setting for attribution; it now guards authentication too, and
  its documentation in `internal/config` and the add-on README has to say so. `server/addon_test.go` keeps refusing a default entry with a `/`.
- Approval through Ingress is authenticated by an ambient credential, Home Assistant's
  `ingress_session` cookie, where the admin token was a header no other page could send. A page on
  another origin can still make the browser send a request with that cookie. What stops it is that
  the server reads request bodies only as `application/json`, so a cross-origin request it would
  accept needs a CORS preflight the server never grants. That rule (`server/internal/api/body.go`)
  must stay in force for every operation an Ingress identity can perform.
- Outside Home Assistant, in the development image or under Docker Compose, only the admin token
  approves, as before.
- The headers are Supervisor behaviour, observed on Supervisor 2026.12.0. A Supervisor that stopped
  sending them would leave approval to the admin token; one that started passing a client's own
  values through would be a forgery hole, which is why #1294's capture method is written down to be
  repeated on an upgrade.
- On the waiting device the user types the code. That costs a few keystrokes and keeps the
  confirmation honest: the code is compared by a person on every approval.
