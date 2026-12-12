# 0040. Believe the Home Assistant identity only from proxies listed for it

## Status

Accepted 2026-12-09, for [#1584](https://github.com/juthoff/Media-Player-archive/issues/1584). Extends
[0029](0029-attribute-pairing-through-an-explicitly-trusted-proxy.md) and
[0038](0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md), which
both stand. 0029's `http.trustedProxies` goes back to deciding only whose `X-Forwarded-For` is read.
0038's rule that the identity is believed from one kind of peer and no other stands too; this
record changes which list names that peer. [0039](0039-a-home-assistant-user-has-no-device.md)
quotes the older list and is read with this one.

## Context

0038 let the list 0029 introduced decide a second thing. A peer in `http.trustedProxies` had its
`X-Forwarded-For` read, and it also had its `X-Remote-User-Id` believed. Since
[#1295](https://github.com/juthoff/Media-Player-archive/issues/1295) that identity approves a pairing, and
since [#1560](https://github.com/juthoff/Media-Player-archive/issues/1560) it reads the library, mints
stream URLs and writes progress with no credential at all.

The two trusts are not the same trust. The Supervisor replaces the `X-Remote-User-*` headers with
the logged-in user's own values ([#1294](https://github.com/juthoff/Media-Player-archive/issues/1294)). An
ordinary reverse proxy such as nginx, Caddy, Traefik or a tunnel appends to `X-Forwarded-For` and
passes every other request header on as the client wrote it. The README told a standalone operator
to list such a proxy in `http.trustedProxies` so that pairing is attributed per client. Anyone who
could reach that proxy could then send `X-Remote-User-Id: x` and was served the library.

0038 accepted that the identity is only as trustworthy as the list, and the README warned to strip
`X-Remote-User-*` at the proxy before listing it. That left the library's one credential check
depending on an operator reading a paragraph. The security review of #1560 found it.

## Decision

**A separate list, `http.identityProxies`, names the peers whose Home Assistant identity is
believed.** It is empty by default, takes the same entries as `http.trustedProxies` (an IP address
or a CIDR prefix) and has the variable `MEDIAPLAYER_HTTP_IDENTITY_PROXIES` on the same terms. Only
a request whose connecting peer is inside it has its `X-Remote-User-Id` and `X-Remote-User-Name`
read. From every other peer the headers are ignored, so a request that relies on them alone is
refused as unauthenticated.

**`http.trustedProxies` grants no identity.** It decides whose `X-Forwarded-For` is read, as 0029
wrote it, and nothing else. `http.trustedHops` is unchanged and still never counts as a peer.

**The two lists are independent.** An identity proxy that is not also a trusted proxy has no
`X-Forwarded-For` read, and a request from it is attributed to its own address. Neither list
implies the other, so each setting says one thing.

**The add-on fixes the list at the Supervisor, `172.30.32.2`.** `options-to-config.jq` writes it
beside the listen address. There is no option for it on the add-on's form: whatever is listed can
read the library as any user it names, and under a Supervisor there is exactly one such peer. An
existing install keeps working after the update without a change to its options.

## Alternatives considered and rejected

- **An opt-in flag only the add-on sets**, with `http.trustedProxies` still naming the peers. It
  closes the standalone case. In the add-on it would still tie the identity to every entry of
  `trusted_proxies`, which is an option the user can edit, so a second proxy added there for
  attribution would be believed about the user too. A list names the one peer.
- **Keep one list and require the operator to strip the headers.** That is what the README said
  before. It fails open: the setting that looks like an attribution setting grants the library.
- **Offer the list as an add-on option**, defaulting to the Supervisor. Nothing a household could
  enter there is right except the default, and a wrong entry hands over the library.
- **Require an identity proxy to be a trusted proxy as well.** The Supervisor is both in the
  add-on, so it would have cost nothing there. It would make `http.identityProxies` depend on a
  second setting for no gain, and emptying `trusted_proxies` on the form would then switch the
  identity off as a side effect.

## Consequences

- A standalone server with a reverse proxy in `http.trustedProxies` and nothing else configured
  ignores `X-Remote-User-Id` from it: a device route answers `401`, and so do `approvePairing` and
  `previewPairing`.
- The identity is now only as trustworthy as `http.identityProxies`. An operator who lists a proxy
  that does not overwrite the `X-Remote-User-*` headers gives the library to anyone who can reach
  it. The difference from before is that this takes a setting whose only purpose is the identity.
- In the add-on, the `trusted_proxies` option no longer has any part in who is a Home Assistant
  user. Emptying it, which used to leave approval to the admin token and send the sidebar back to
  pairing, now only affects attribution. 0039's remedy of emptying `http.trustedProxies` to end
  every Home Assistant user's access at once becomes emptying `http.identityProxies`, which the
  add-on does not offer: there, removing users in Home Assistant is the remedy.
- With `trusted_proxies` emptied, every approval through Ingress is counted against the
  Supervisor's own address, so all Home Assistant users share one pairing budget and one of them
  typing wrong codes can have the others refused for the window. The admin token on the host port
  is not affected.
- The Supervisor's address is written in two places in the add-on, the `trusted_proxies` default
  and the fixed identity proxy. A Supervisor that moved would need both changed. The second needs
  a new add-on version, since it is not an option.
- A server run outside the add-on behind something that does authenticate users and overwrite the
  headers has to list it in `http.identityProxies` itself. Before this record, listing it in
  `http.trustedProxies` was enough.
