# 0017. Answer only to host names public DNS cannot produce

## Status

Accepted 2026-10-30, for [#372](https://github.com/juthoff/Media-Player-archive/issues/372). Extends
[0006](0006-lan-only-plain-http.md), which stands: the server is still LAN-only over plain HTTP.
This record settles how the server holds that boundary against a browser inside it.

## Context

[0006](0006-lan-only-plain-http.md) makes the LAN the boundary: the server listens on plain HTTP
and is reachable only by a direct connection from the home network. Its own consequences already
note the gap in that. Any page open in a household browser can send requests to the server, and
while the same-origin policy and the `application/json` body requirement
([#359](https://github.com/juthoff/Media-Player-archive/issues/359)) stop a cross-origin page from reading
an answer or sending a body without a preflight, DNS rebinding goes around both.

The attack needs nothing but a domain. A page is served from a name its owner controls; the owner
then re-points that name, with a short TTL, at the server's LAN address. The browser still thinks
it is talking to the page's own origin, so every request the page sends to that name now reaches
the server as same-origin, and the page reads the answers. From inside the household's browser it
can map the route table — 401 against 404, the fingerprint
[#88](https://github.com/juthoff/Media-Player-archive/issues/88) accepted as a residual partly because only
a host on the LAN could probe it — spend the pairing routes' rate-limit budget, and open pairing attempts that an approver then sees
on the admin screen. Every one of those is something 0006 assumed only a LAN host could do.

What the page cannot change is the name its requests carry. The browser addresses the server by the
page's own hostname, so it sends that name in `Host`, and it is a name the attacker had to be able
to publish in public DNS.

## Decision

**The server answers a request only if the name it carries is one public DNS could not have handed
a browser, or one the operator listed exactly. Everything else is refused with
`421 Misdirected Request`, code `misdirected_request`, before routing, authentication or any rate
limit.**

- Answered without configuration: IP literals, v4 and v6, with a port and with an IPv6 zone;
  `localhost`; a single-label name such as `mediaserver`; and any name under `.local` (multicast
  DNS, RFC 6762), `.home.arpa` (RFC 8375) or `.internal` (reserved by ICANN for private use).
- Further names come from `http.allowedHosts` in the file, or `MEDIAPLAYER_HTTP_ALLOWED_HOSTS` as
  a comma-separated list that replaces the file's. There is no flag.
- Matching ignores ASCII case and one trailing dot, and is exact: a listed name does not admit its
  subdomains, and there are no wildcards.
- The name judged is the one net/http reports, which is the request line's authority when that is
  in absolute form and the `Host` header otherwise.
- The check runs inside request logging, panic recovery and the write deadline, and outside
  authentication, so a refusal is logged and bounded like any response and reveals nothing the
  inner layers would.
- A refusal adds no log record of its own: its request line, at WARN like any 4xx, carries the
  refused host, stripped of control and bidi characters and capped at 255 bytes. One record rather
  than two keeps a page looping on fetch from doubling what it costs the log. The response body
  does not echo the host.
- `Origin` is not consulted.

## Alternatives considered and rejected

- **Accept the residual.** 0006 already named rebinding as open, and the server holds nothing a
  stranger could not already see the shape of in the contract. Rejected because what is reachable
  is more than shape: the pairing routes are the one path from no credential to a credential, and
  letting any web page spend their budget or put attempts in front of an approver undoes what the
  rate limits and the address binding were built for.
- **Answer only to the address the server is bound to.** The simplest rule to state. Rejected
  because the add-on binds an empty host, which means every interface, and the container's own
  address is not knowable from inside it; and a server reached by its LAN address through Docker's
  port mapping would be refusing the one name every client uses.
- **An allowlist with no defaults.** The strictest form: nothing is answered until it is listed.
  Rejected because it breaks `make run`, which has to start a usable server with no arguments, and
  because a household reaching the server by its IP address — the ordinary case on a LAN with no
  local DNS — would have to configure something before anything worked, for names no rebinding
  page can carry anyway.
- **Check `Origin` instead of, or as well as, `Host`.** Rejected because a rebinding page is
  same-origin: its `Origin` names the same attacker-controlled host its `Host` does, so it adds
  nothing to the check, and many requests — a navigation, a `<video>` fetch — send no `Origin` at
  all. Cross-origin simple requests are a different problem, settled by the body media-type rule
  ([#359](https://github.com/juthoff/Media-Player-archive/issues/359)).
- **Suffix or wildcard entries** such as `*.fritz.box`. Rejected because a suffix is safe only for
  a zone the household controls end to end, which is hard to state and easy to get wrong, and the
  real case is one name for one server. The configuration refuses a leading dot or a `*` with
  advice rather than silently treating it as a literal.
- **Add `.lan`, `.home` or `fritz.box` to the defaults.** They are what routers commonly hand out,
  so the lockout below would shrink. Rejected because none of them is reserved: `.lan` and `.home`
  are not guaranteed never to be delegated, `fritz.box` sits under `.box`, a TLD anyone can
  register under, and a default that a stranger could one day publish a record for is exactly the
  hole this record closes.
- **Answer with 400, 403 or 404, or drop the connection.** 400 says the request was malformed, and
  it was not; 403 says the caller lacks a right a credential could grant, which invites retrying
  with one; 404 says the path does not exist, which is false and would mislead the operator
  diagnosing a lockout. Dropping the connection gives the household's own client nothing to show.
  421 is HTTP's own answer for a request sent to a server not configured to respond for that
  authority, and the contract can declare it with the shared error shape.

## Consequences

- A household that reaches the server by a router-assigned or otherwise public-looking name —
  `nas.lan`, a Tailscale `*.ts.net` name, a reverse proxy's name — is locked out
  until that name is listed. Every request answers 421, and the WARN line naming the host is the
  diagnostic: it says which name to add.
- A listed name under a TLD that exists in public DNS gives the protection back for that name.
  Whoever controls the zone above it — for `fritz.box`, a registrant under `.box` — can publish the
  exact name, and a browser that resolves through DNS over HTTPS and falls back to the router on a
  private answer can be rebound through it. The configuration accepts such a name, since it may be
  the only one a household has, and the server warns about each one at startup. The warning trusts
  a short list of labels routers use and the root zone does not delegate today (`lan`, `home`,
  `corp` and a few reserved ones); it steers rather than guarantees.
- Single-label names remain an accepted residual. No registrable name lacks a dot, but a dotless
  record at a TLD apex can exist in principle, and a client whose resolver appends an
  ISP-controlled DNS search suffix could resolve a single label through someone else's zone. Both
  need control of infrastructure well beyond publishing a web page.
- An attacker already on the LAN is unaffected: it can connect directly and send any `Host` it
  likes. This record closes the path in through a household browser, not the boundary itself.
- How Home Assistant's ingress proxy and the Supervisor's watchdog address the container is not yet
  known, because no add-on has been built. Both must be checked against this rule in M4; a
  watchdog probing by container hostname would be a single label and pass, but that is to be
  verified rather than assumed.
- `.localhost` names (RFC 6761) are as safe as `localhost` itself and could be added to the
  defaults later without revisiting this record.
- Every operation in the contract declares the 421, so all three generated clients carry a typed
  branch for it.
