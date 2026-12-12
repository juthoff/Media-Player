# 0027. Bind a pairing claim to the literal source address, dual-stack included

## Status

Accepted 2026-11-10, for [#360](https://github.com/juthoff/Media-Player-archive/issues/360). Extends
[0006](0006-lan-only-plain-http.md). That record's 2026-09-06 correction names the binding of a
claim to the address that opened the attempt as one of the mitigations for pairing over plain HTTP.
This record settles how literal that address is, and 0006 still stands.

## Context

[#83](https://github.com/juthoff/Media-Player-archive/issues/83) bound a pairing attempt to the address that
opened it. `startPairing` records `clientAddr(r)`, which is the host half of the connection's
`RemoteAddr` with the port dropped. Once the attempt is approved, `claimPairing` hands over the token
only to a request from the same string (`open_addr = ?` in `storage.PairingRepo.Claim`). A claim
from anywhere else gets the same `404` as an unknown, expired or already-claimed code. This closes
the window against an observer who captures a code and replays it from elsewhere. It does not close
it against one who can spoof ARP or NDP on the segment. #83 accepted that a device whose address
changes between the two calls must start over, and had roaming and DHCP renewal in mind.

On an ordinary dual-stack home LAN, the address can change with nobody moving and no lease
renewing:

- **Address family.** The server can be reached by a host name
  [0017](0017-answer-only-to-host-names-public-dns-cannot-produce.md) admits, such as a `.local`
  name, and on a dual-stack LAN such a name commonly resolves to both an `A` and an `AAAA` record.
  Happy Eyeballs (RFC 8305) races the two families for each new connection. If `startPairing`
  lands on IPv6 and a later poll lands on IPv4, or the other way round, the two calls carry
  unrelated addresses. An IP literal pins the family; a name does not.
- **IPv6 source address.** An IPv6 host holds several addresses at once: a stable one, temporary
  privacy addresses (RFC 8981), and possibly a ULA beside a global address. Source selection
  (RFC 6724) is deterministic for one destination, but picks a different source once a temporary
  address is replaced, or when a later connection goes to a different one of the server's
  addresses, such as its ULA rather than its global address.

Either one produces a claim that the binding refuses with the indistinguishable `404`.

## Decision

**A pairing claim stays bound to the literal host `clientAddr` returns: no folding of address
families, prefixes or IPv4-mapped forms.** An address-family or source-address switch between
`startPairing` and `claimPairing` is an address change like any other. It is accepted as a residual
cost, on the same terms #83 accepted roaming. The device starts pairing over, and an operator who
hits it repeatedly uses `issuePairing`, whose attempts carry no address binding.

The residual is accepted for three reasons:

- **It is rare.** Happy Eyeballs tries the first address in RFC 6724 destination order and starts
  the other family only after a short delay, or sooner if the preferred family's DNS answer lags.
  That first address is IPv6 for a global destination, but IPv4 ahead of a ULA under RFC 6724's
  default policy table. Either way one family is consistently preferred, so on a LAN where both
  work, both calls land on it. Getting a switch takes a path or a resolver flaky enough to lose a
  race against that delay. A temporary IPv6 address is replaced on the scale of hours to a
  day, while an attempt lives for 5 minutes by default and 30 at most (`auth.DefaultLifetime`,
  `auth.MaxLifetime`).
- **It is cheap when it happens.** The cost is one failed pairing and a retry, not a lost
  credential or a wider exposure.
- **There is a way around it.** `issuePairing` gives the household a route to pairing that no
  address question can block.

## Alternatives considered and rejected

- **Bind on the address group (an IPv6 `/64`, as `addrgroup.Key` computes for the rate limits).**
  This would absorb temporary-address rotation. But the contract says every device on an ordinary
  home LAN shares one delegated `/64`, so the key would admit any host on the LAN. That is the
  replaying observer the binding exists to refuse. It also does nothing for an IPv4/IPv6 switch.
- **Unmap IPv4-mapped IPv6 addresses in `clientAddr`.** This would fold `::ffff:192.0.2.1` into
  `192.0.2.1`. It is a no-op for the server as it is built: on a dual-stack listener, Go's `net/http`
  already reports an IPv4 peer in dotted-quad form. A test in
  `server/internal/api/ratelimit_test.go` pins that ("an IPv4 peer on a dual-stack listener is a
  dotted quad"). It would also not help the case in question, because a host's IPv4 address and its
  IPv6 address are unrelated rather than mapped forms of each other. The rate-limit grouping already
  unmaps, because `net.IP` carries IPv4 in its mapped 16-byte form as often as not and a group key
  must not split one host into two.
- **Correlate a host's IPv4 and IPv6 addresses through its link-layer address (the ARP and NDP
  neighbour tables).** The add-on cannot rely on reading the host's neighbour tables from its
  container. Even if it could, the link-layer address is only the client's own on the server's
  segment: a client beyond a router arrives with the router's MAC, so the key would admit every
  host behind that router. On the segment, a MAC is exactly what the ARP or NDP spoofer #83
  already concedes to can forge, so the binding would not be stronger than it is today.
- **Out-of-band confirmation of the claim.** This would make the address binding unnecessary rather
  than fix it. #83 named it as what would close the ARP/NDP residual as well. It is a larger design
  question than this record, and not something it settles.
- **Proof of possession.** The device would generate a key at `startPairing` (or run a key
  exchange) and sign a server nonce on each claim. That would bind the claim to the device rather
  than to its address, absorbing a family switch and still refusing a passive tap or a replayed
  capture. It is rejected for the cost. [0006](0006-lan-only-plain-http.md) leaves the PWA without
  Web Crypto, so it needs a bundled crypto library, and it changes the contract of two operations
  and every client. That is out of proportion to a residual that costs one retry.

## Consequences

- A household on a dual-stack LAN can occasionally see pairing fail with no visible cause. Starting
  over, which `startPairing`'s contract already asks of a device whose address changed, is what
  recovers it. The `404` stays indistinguishable on purpose: a
  distinct answer for "approved, but from another address" would tell someone replaying a captured
  code that it was live.
- `clientAddr` is shared by the pairing rate limit and the binding. Any change to how it derives an
  address, such as folding a prefix, mapping a family or honouring a forwarded header, changes who
  may claim an attempt, and needs a record that supersedes this one.
- If the deployment ever sits behind a proxy that rewrites the source address
  ([#85](https://github.com/juthoff/Media-Player-archive/issues/85)), every claim arrives from the proxy's
  address. The binding would then pass every claim rather than refuse legitimate ones, which is a
  separate weakening tracked there. [0029](0029-attribute-pairing-through-an-explicitly-trusted-proxy.md)
  settles it: from a configured proxy, the client it forwards for is the address, still taken
  literally.
