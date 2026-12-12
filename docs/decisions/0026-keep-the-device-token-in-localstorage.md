# 0026. Keep the web client's device token in localStorage

## Status

Accepted 2026-11-09, for [#641](https://github.com/juthoff/Media-Player-archive/issues/641). Extends
[0006](0006-lan-only-plain-http.md), whose consequence that authentication cannot lean on secure
cookies or the Web Crypto API leaves open where a browser keeps the device token it is issued.

Consequences added since acceptance, the decision unchanged: the device a refused write orphans
([#1314](https://github.com/juthoff/Media-Player-archive/issues/1314)), Safari's storage eviction
([#1298](https://github.com/juthoff/Media-Player-archive/issues/1298)), and, accepted 2026-12-05, the
Home Assistant origin the token shares under Ingress
([#1271](https://github.com/juthoff/Media-Player-archive/issues/1271)); the pairing screen the fourth
consequence anticipated now exists.

Extended 2026-12-08 by [0038](0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md),
which settles how a household member acquires the token without the admin token, and under which a
request through Ingress is authorised by the Home Assistant identity instead of a stored token. The
web client relies on that since 2026-12-09
([#1583](https://github.com/juthoff/Media-Player-archive/issues/1583)): where the server accepts the
identity it stores no token, which narrows the last consequence below.

## Context

`claimPairing` hands a device its token once. The token never expires — it ends only through
`revokeDevice` — and every library read sends it as `Authorization: Bearer`. The contract says to
"store it where the client keeps its configuration; never log it, and never put it in a URL", and
says nothing more specific for a browser.

0006 rules out the two places a browser offers for guarding a credential: an `HttpOnly; Secure`
cookie needs a secure context, and so does Web Crypto, which could otherwise wrap the token in a
non-extractable key. The PWA runs on plain HTTP, so neither is available. What remains is storage
script can read.

## Decision

**The web client keeps its device token in `localStorage`, under the key
`media-player.device-token`.**

- **Read on every request.** The client reads the token afresh for each call, so pairing or
  unpairing takes effect without a reload.
- **Only ever a header.** The token goes into `Authorization: Bearer` and nowhere else: never into
  a URL, never into a log.
- **Forgotten on 401.** A 401 from any operation clears it, so a revoked device falls back to its
  unpaired state instead of retrying a dead credential.
- **Unavailable storage reads as unpaired.** A browser that refuses `localStorage` (a privacy mode,
  a quota) gets the unpaired state rather than a crash.
- **Stream URLs are not stored with it.** They stay in the `<video>` `src` only, as the contract
  requires.

`web/src/api/deviceToken.ts` is the only code that touches the key.

## Alternatives considered and rejected

- **IndexedDB.** It persists the same way and is readable by the same scripts, so it offers no more
  protection. Its asynchronous API would make every request wait on a read for no gain, and the only
  thing it buys is room for structured configuration nobody needs yet.
- **`sessionStorage`.** It is lost when the tab closes, so the household would re-pair every
  session, each time asking for an admin approval. Its exposure to script is the same as
  `localStorage` while the tab is open.
- **Memory only.** The same re-pairing on every reload, which on iOS happens whenever Safari evicts
  the tab.
- **A plain cookie (not `HttpOnly`, not `Secure`).** Script can read it just the same, and the
  browser would also send it on every request to the origin, including `/stream/{token}` and
  `getImage`. That would put the token into requests that do not need it and into any log that
  records cookies.

## Consequences

- Any script running in the app's origin can read the token. The defence is keeping hostile script
  out: titles derive from filenames and are rendered as React text, never as HTML, and there is no
  third-party script. If a token does leak, `revokeDevice` ends it.
- On a shared computer the browser stays paired until someone clears site data or an admin revokes
  the device. That is accepted for a household LAN.
- An on-path observer of the plain-HTTP LAN can read the token from any request header whatever the
  storage choice. That exposure was accepted in 0006 and is not changed here.
- A device pairing screen that calls `startPairing` / `claimPairing` writes the token through
  `writeDeviceToken`. Until it exists, a token can be placed by hand from the browser's developer
  tools for a manual check. It now exists: `web/src/pairing/PairingPage.tsx` writes the token
  through `writeDeviceToken` once a claim succeeds, so a hand-placed token is only a debugging aid.
- A browser that refuses to store a token the server has just issued orphans a device record
  (#1314): the server registered the device and keeps the token's hash, but nothing holds the token,
  and starting over pairs again under a second record. The pairing screen does not revoke it with
  the just-issued token; it says an administrator can remove the unused device, which the admin
  operations `listDevices` and `revokeDevice` do. Accepted: the token lived only in page memory and
  the server keeps only its hash, so the orphan grants nothing to anyone, and it needs no contract
  change.
- Safari can lose the token without anyone revoking it (#1298). Its tracking prevention deletes a
  site's script-writable storage, `localStorage` included, after seven days of Safari use without a
  visit to the site, so a tab left alone for a week or two comes back unpaired and has to pair
  again, with another approval and another device record. A web app added to the Home Screen keeps
  its own storage and is exempt. The web client therefore shows a short hint, in Safari only and
  only when the page is not running standalone (`navigator.standalone`, or a match for
  `display-mode: standalone`), to add Media Player to the Home Screen so the device stays paired
  (`web/src/pairing/standalone.ts`), in two places: on the pairing card, and once paired as a
  banner below the top bar of every library page, which the viewer can dismiss (remembered under
  `media-player.home-screen-hint-dismissed`; a storage that refuses it shows the banner again on the
  next load). The player and the admin screen show neither. It is advice, not a fix: a Service Worker or a persistent
  storage grant is not available on plain HTTP (0006), and a user who ignores the hint re-pairs.
- Under Home Assistant Ingress ([0032](0032-resolve-client-urls-against-the-page-directory.md)) the
  app's origin is Home Assistant's, so "the app's origin" in the first consequence includes every
  script Home Assistant's frontend runs: custom cards, other panels, anything installed through
  HACS (#1271). Any of them can read `media-player.device-token` from `localStorage`, whether or
  not the Media Player panel is open. The add-on's Content-Security-Policy (#721) cannot help: it
  governs only the add-on's own document, not Home Assistant's. Accepted, 2026-12-05: such script
  is installed by a Home Assistant administrator, who already holds the add-on's `admin_token` and
  can pair or revoke any device; a leaked device token grants library reads and streams, no more,
  and `revokeDevice` ends it. A household that does not trust its frontend add-ons can use the LAN
  port instead, whose origin, and therefore whose `localStorage`, is separate (a browser paired at
  one is unpaired at the other).

  Since #1583 the token is no longer kept on Home Assistant's origin in the ordinary case. Served
  under a path prefix, the web client asks the server once whether it accepts the Home Assistant
  identity ([0038](0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md)),
  with one library request that carries no token. Where it does, the client shows no pairing
  screen, removes a token an earlier version stored there, and writes none, so there is nothing
  under `media-player.device-token` for another panel's script to read. The exposure above remains
  only where the identity is not accepted: behind a proxy missing from `http.trustedProxies` the
  client pairs and stores its token as before, on whatever origin that proxy serves it from.
