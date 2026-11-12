# 0029. Attribute pairing through an explicitly trusted proxy

## Status

Accepted 2026-11-12, for [#85](https://github.com/juthoff/Media-Player/issues/85). Amends
[0027](0027-bind-a-pairing-claim-to-the-literal-source-address.md) in one respect only: the address a
pairing claim is bound to may now come from a forwarded header, when the request comes from a
configured proxy. Everything else in 0027 stands. In particular, the address is still taken
literally, with nothing folded.

## Context

Three things key on the address a pairing request is attributed to:

- the pairing rate limit (`limitPairing`);
- the per-address-group cap on open attempts, from
  [#84](https://github.com/juthoff/Media-Player/issues/84);
- the binding of a claim to the address that opened the attempt, from
  [#83](https://github.com/juthoff/Media-Player/issues/83).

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
through it, so the one setting restores a per-client value for all three together. The add-on is
expected to list the two Ingress hops: the Supervisor, `172.30.32.2`, which is the connecting peer,
and Core, `172.30.32.1`, whose address the Supervisor appends to the header. It does not list the
whole `hassio` network, `172.30.32.0/23`. Every other add-on's container has an address in that
network, and trusting it would let any of them forward for whichever client it chose.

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
- A listed address is trusted both as the connecting peer and as a hop in the header. That matters
  for `172.30.32.1`, which is listed only because Core appears as a hop. Anything in the host's
  network namespace reaches the add-on from that same gateway address: Core itself, host-network
  add-ons such as a terminal, and possibly LAN connections to a published port if Docker proxies
  them. Any of those could set the header and be believed. Telling apart "trusted as a peer" from
  "skipped as a hop" would close this. It is a follow-up to #85, to settle against the real
  Supervisor networking before the add-on ships.
- The connection caps (`api.LimitConnections`) count connections at the listener. They see no
  headers, so they still collapse behind Ingress. That is tracked as a follow-up to #85, not
  settled here.
