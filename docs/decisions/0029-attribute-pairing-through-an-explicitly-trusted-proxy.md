# 0029. Attribute pairing through an explicitly trusted proxy

## Status

Accepted 2026-11-12, for [#85](https://github.com/juthoff/Media-Player-archive/issues/85). Amends
[0027](0027-bind-a-pairing-claim-to-the-literal-source-address.md) in one respect only: the address a
pairing claim is bound to may now come from a forwarded header, when the request comes from a
configured proxy. Everything else in 0027 stands. In particular, the address is still taken
literally, with nothing folded.

Amended 2026-11-16 by [#765](https://github.com/juthoff/Media-Player-archive/issues/765): a second list,
`http.trustedHops`, names addresses that are skipped as hops in the header but never trusted as the
connecting peer. See the last paragraph of the Decision.

Extended 2026-12-08 by [0038](0038-acquire-device-tokens-through-the-device-grant-with-home-assistant-approvers.md):
the same `http.trustedProxies` list decides whether a request's Home Assistant identity headers are
believed.

Extended 2026-12-09 by [0040](0040-believe-the-home-assistant-identity-only-from-proxies-listed-for-it.md):
that identity is decided by a list of its own, `http.identityProxies`, and `http.trustedProxies`
again decides only whose `X-Forwarded-For` is read.

## Context

Three things key on the address a pairing request is attributed to:

- the pairing rate limit (`limitPairing`);
- the per-address-group cap on open attempts, from
  [#84](https://github.com/juthoff/Media-Player-archive/issues/84);
- the binding of a claim to the address that opened the attempt, from
  [#83](https://github.com/juthoff/Media-Player-archive/issues/83).

Until now that address was always the connection's own `RemoteAddr`. The server reaches the
household directly on the LAN ([0006](0006-lan-only-plain-http.md)), so an `X-Forwarded-For` header
is something a caller writes, and believing it would let any caller pick its own rate-limit bucket
and its own claim address.

Home Assistant Ingress, which the add-on ([0002](0002-run-as-a-home-assistant-add-on.md)) is likely
to be reached through, breaks that assumption. Every Ingress request arrives from the Supervisor's
proxy on the `hassio` network, so all three of these collapse onto one address:

- The household shares one rate-limit budget, and one polling device spends it.
- The per-group cap of 4 open attempts becomes a cap of 4 for the whole house, which is tighter
  than the global cap of 16 it was added beneath.
- Every claim's address matches every attempt's opening address. That reopens the captured-code
  replay #83 closed.

## Decision

**Believe `X-Forwarded-For` only from a peer inside an operator-configured prefix
(`http.trustedProxies`, `MEDIAPLAYER_HTTP_TRUSTED_PROXIES`). With none configured, which is the
default, nothing changes.**

When the peer is trusted, the header is read as follows:

- All of its lines are read in order, as one list, and walked from the right.
- Entries that are themselves inside a trusted prefix are skipped. The first untrusted entry is the
  client.
- That entry is returned exactly as written, after trimming (0027's literal rule).
- If no entry decides, the peer itself is used: the header is absent, every entry is trusted, or the
  deciding entry does not parse as an address. In each of those cases the request lands in the
  proxy's one shared bucket.

The fallback never steps further left. Everything left of the last entry a trusted proxy appended
was written by the client.

`api.Server.pairingAddr` is the single derivation. The rate limit, the cap and the binding all go
through it, so the one setting restores a per-client value for all three together. The add-on
lists the Supervisor, `172.30.32.2`, which is the connecting peer. It does not list the whole
`hassio` network, `172.30.32.0/23`. Every other add-on's container has an address in that network,
and trusting it would let any of them forward for whichever client it chose.

**Being a trusted peer and being a skippable hop are separate settings (#765).** Core,
`172.30.32.1`, appears in the header because the Supervisor appends it, so the walk must skip it.
But `.1` is the bridge gateway: everything in the host's network namespace reaches the add-on from
it, including Core, host-network add-ons such as a terminal, and possibly LAN connections Docker
proxies to a published port. Trusted as a peer, any of them could set the header and be believed.
So `.1` goes in `http.trustedHops` (`MEDIAPLAYER_HTTP_TRUSTED_HOPS`, the add-on's `trusted_hops`).
An entry there is skipped in the header like a trusted proxy, but a connection from it is
attributed to its own address, whatever header it carries. Without `http.trustedProxies` it has no
effect, because no header is read.

## Alternatives considered and rejected

- **Trust `X-Forwarded-For` from anyone.** On a LAN-direct server, any host could then choose its
  own rate-limit bucket. It could also present a victim's address on a claim, and the binding's
  whole point is that it cannot.
- **Move to a dimension Ingress preserves, such as a cookie or a client-generated nonce.** Every such
  value is chosen by the client. The rate limit would gain nothing, since a flooder mints a fresh
  one per request. The claim binding would be weaker than an address, because a replaying observer
  who captured the device code has captured the nonce beside it.
- **Detect the Ingress proxy automatically,** by its address or its `X-Ingress-Path` header. This
  hardcodes one deployment's network layout into the server. The header is also forgeable by the
  same callers `X-Forwarded-For` is. An explicit list keeps the trust visible on the options form.
- **The RFC 7239 `Forwarded` header.** The Supervisor sends `X-Forwarded-For`, so supporting a
  second syntax would be untested surface. It can be added beside this when a proxy needs it.

## Consequences

- An operator who lists an address that is not really a proxy hands that host the power to name any
  client. Both its rate-limit bucket and its claims' address become choosable. The config doc says
  so.
- A request that reaches the server directly while proxies are configured is still attributed to its
  own address, so a LAN client cannot borrow the proxy's trust.
- If something in front of Home Assistant Core is not in the list, such as a reverse proxy or a
  tunnel, every client behind it shares that hop's address again. Each extra hop has to be listed
  too.
- An address in `http.trustedProxies` is trusted both as the connecting peer and as a hop in the
  header. Until #765 that held for `172.30.32.1` too, so anything connecting from the host's gateway
  could forge the header. Moving `.1` to `http.trustedHops` closed that. An add-on install whose
  saved options still list `.1` under `trusted_proxies` keeps the old exposure until the entry is
  moved ([#764](https://github.com/juthoff/Media-Player-archive/issues/764)).
- Skipping a hop trusts that whatever connected to the Supervisor from `.1` was Core. A
  host-namespace process holding a valid Home Assistant Ingress session can connect to the
  Supervisor itself and write the entry left of `.1`. Its header cannot be told apart from Core's.
  That needs an authenticated session, so it is a much narrower opening than trusting `.1` as a
  peer, which needed none.
- The connection caps (`api.LimitConnections`) count connections at the listener. They see no
  headers, so they still collapse behind Ingress. That is tracked as a follow-up to #85, not
  settled here.
