# 0039. A Home Assistant user authorised through Ingress has no device

## Status

Accepted 2026-12-09, for [#1560](https://github.com/juthoff/Media-Player-archive/issues/1560). Extends
[0038](0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md), which
stands: a request through Ingress is authorised by the Home Assistant identity alone. That record
left open what such a request is where the server names a device today, and this one settles it.

Extended 2026-12-09 by [0040](0040-believe-the-home-assistant-identity-only-from-proxies-listed-for-it.md):
where this record says `http.trustedProxies`, the list that decides the identity is now
`http.identityProxies`.

## Context

0038 decided that the Home Assistant identity, believed only from a peer in `http.trustedProxies`,
authorises a request without a device token. Three things on the device routes were written for a
caller that is a device:

- **The stream URL names one.** `createStreamUrl` signs the authenticated device's id into the URL.
  The contract calls that attribution, not authorisation: `streamMedia` checks the signature and
  nothing against the device.
- **A device is marked as seen.** Authenticating a token writes `last_seen_at`, at most once an
  interval, so `listDevices` shows which device has gone quiet and is the one to revoke.
- **A device can be revoked.** `revokeDevice` ends one token and nothing else.

Playback progress is not among them. It is stored under one household profile
(`library.HouseholdUserID`, migration 0001), which every paired device already shares.

## Decision

**No device stands behind a request the identity authorised.** No row is created for a Home
Assistant user, `listDevices` shows none, and nothing is marked as seen.

**A stream URL issued to a Home Assistant user is attributed to that user**: its device slot holds
`homeassistant:` followed by the user's id. The prefix cannot begin a device id, so the two cannot
be taken for each other wherever the slot is read.

**Progress goes to the household profile**, as it does for every device. Who watched is not
recorded, through Ingress or otherwise.

**The identity decides when a bearer token is sent beside it.** On a device route, as on
`approvePairing`, a request the Supervisor delivered is the Home Assistant user's. The token is not
examined: a stale one does not refuse the request, and a valid one is not marked as seen by it.

## Alternatives considered and rejected

- **One implicit device per Home Assistant user**, minted on the user's first request and listed
  with a last-seen time. It would give an administrator a row to look at, and then a row to revoke,
  and revoking it would have to mean something: either the next request mints it again, which makes
  the revocation a lie, or the server keeps a list of refused Home Assistant users, which is a
  second user directory beside Home Assistant's. It also needs a migration and a write on a read
  path, for a record whose one purpose, choosing what to revoke, does not apply.
- **One constant for every Ingress stream URL.** It keeps the user id out of the URL, and leaves the
  URL unable to say whose it was, which is all the slot is for. Nothing reads the slot at stream
  time today. A log line about playback is what would, and a URL issued under a constant could not
  be given its user afterwards.

## Consequences

- An administrator cannot end one Home Assistant user's access from this server. Removing or
  disabling the user in Home Assistant is the revocation, and how soon it bites is Home Assistant's
  to say: this server keeps nothing of its own that would outlive it. Emptying
  `http.trustedProxies` ends it for every user at once.
- A stream URL issued through Ingress carries the Home Assistant user id in the clear: the payload
  is signed, not encrypted. The URL goes to that user's own browser and is already a credential
  that is never logged or stored, and the id is an opaque identifier, not a login name.
- `listDevices` no longer shows everything that can read the library. A household that uses only
  the sidebar has an empty device list and a fully used library.
- The state-changing device route, `upsertProgress`, is now reachable on Home Assistant's ambient
  Ingress cookie. The rule 0038 names for approval covers it: the server reads a body only as
  `application/json`, and the operation is a `PUT`, so a cross-origin page needs a preflight the
  server never grants. A device route added later that changes state has to keep to that rule. The
  reads are `GET`s whose answers a cross-origin page cannot see, since no response carries a CORS
  header.
- The web client still pairs under Ingress until it is changed to rely on the identity, which is
  the rest of #1560. Until then the Supervisor adds the identity to every request that client
  makes, so the token it stored is never examined: the device it paired as is not marked as seen,
  and revoking that device does not stop that browser. In `listDevices` such a device looks like
  one that has gone quiet, and is not. Ended by
  [#1583](https://github.com/juthoff/Media-Player-archive/issues/1583): the web client now asks the server
  whether it accepts the identity and, where it does, shows no pairing screen, removes the token
  an earlier version stored and sends none. A device paired through the sidebar before that stays
  in `listDevices`, unused, until an administrator revokes it.
