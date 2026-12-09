// Package api implements the HTTP surface generated from the OpenAPI contract.
//
// Server satisfies gen.ServerInterface, so the contract decides what handlers
// exist and what they are called; adding an endpoint means editing
// contracts/openapi.yaml and regenerating, never adding a route here.
//
// # What is implemented
//
// Every operation the contract declares. GetSubtitle serves a track's cached
// WebVTT file behind a credential like any library read (ADR 0025), with
// the same confinement inside its cache directory GetImage applies to
// thumbnails; see subtitle.go. The movie
// and series listings, the three detail operations — the movie and episode
// ones with every audio and subtitle track of the file, sidecars included —
// continue-watching, the progress write, and the two
// admin scan operations answer from the index; GetHealth and GetServerInfo
// answer from the process itself — GetHealth is the liveness probe and says
// only that, GetServerInfo reports the build and the uptime and is behind the
// admin token because the answer would otherwise go to anyone who can reach
// the port. Playback is served too — createStreamUrl mints a signed URL and
// streamMedia serves the bytes behind it, both through internal/streaming.
// GetImage reads a cached frame off disk by its image id and serves that,
// unauthenticated per ADR 0010 since the id itself is the capability; see
// image.go. So is the whole credential lifecycle: the two pairing routes a
// device reaches before it has a token, the approval and its read-only
// preview behind the admin token or a Home Assistant user identified through
// Ingress (ingress.go, ADR 0038), the device listing and the revocation, all of
// them driving internal/auth.
//
// GetImage and GetSubtitle take the name of the file an id opens from
// internal/cachefile, which gives one only for an id of the shape the minter
// produces, and which is where the scanner takes the name it writes that file
// under.
//
// # Reading and writing the index
//
// Every library operation is a query and a conversion, with the conversions kept
// together in convert.go so that a handler reads as one and then the other. The
// index is queried directly rather than through a service layer: there is no
// business logic between the two, because everything the contract asks a
// response to have was decided when the scanner wrote the row. Episode ordering
// is the clearest case — the numbering mode was resolved per season folder at
// scan time, so serving episodes in the contract's order is an ORDER BY rather
// than a computation. The one import that might suggest otherwise is
// internal/textsafe's, and it does not sit on this path at all: beside
// misdirected, which strips a refused Host header for its log line, its call
// site here is pairingDeviceName, behind StartPairing and IssuePairing, which
// runs a pairing device's deviceName through textsafe.SingleLine rather than
// growing a second normaliser beside it, since that name is untrusted text an
// approver reads off a screen — the class of string that package exists to
// defuse — even though nothing here touches a filename (#79). SingleLine is
// StripControlAndBidi and then a collapse of what survives with
// strings.Fields, the step StripControlAndBidi's own doc assumes a caller
// takes, and pairingDeviceName then asks VisiblyEmpty of the result in
// place of a test for "", because the strip keeps a few runes that draw
// nothing and a name of nothing but those is as blank on the approval screen
// as an empty one (#369). internal/scanner calls SingleLine too, on a scan
// report row's reason (#310, #371).
//
// What the handlers do own is what storage deliberately does not check.
// upsertProgress reads the title before it writes a position, because storage is
// written never to refuse one: playback progress is the only thing in the index
// a rescan cannot rebuild, so refusing a write there would lose the irreplaceable
// value to protect a derived one. The order writes apply in is storage's: a
// write carrying an older writtenAt than the stored one is ignored there, and
// the handler answers it 200 with the stored position (#1388).
//
// The other is which roots a title may be shown from. The index keeps every
// root a boot ever configured, because LibraryRepo.Sync never deletes one, and
// a title under a root this boot was not given cannot be played — streaming
// refuses it. So every catalog read is held to the configured set main.go
// passes as Options.LibraryIDs: the listings and continue-watching leave such a
// title out, and its own routes, upsertProgress included, answer the 404 an
// unknown identifier gets (#350). getImage and getSubtitle refuse, with their
// own miss, a cached id only such titles carry (#639). Nothing is deleted, so
// configuring the root again brings its titles back with their identifiers,
// positions, thumbnails and subtitles.
//
// Request bodies are validated here or nowhere. The generated server is the
// non-strict one, which binds path and header parameters and does nothing at all
// with a body, so the rules every body shares — an application/json media type,
// a size cap, the contract's closed objects, one document per request — live in
// body.go, and the rest, a required field or an array bound that only one
// operation can state, stays in the handler that takes it.
//
// # The streaming seam
//
// Two packages write a streaming response between them, and the split is by
// outcome rather than by step. internal/streaming writes only what succeeds —
// 200, 206 and 304, all of them produced by http.ServeContent, which is why the
// generated server is the non-strict one and StreamMedia can hand the raw
// ResponseWriter over. Every refusal comes back as an error and is rendered
// here through writeError, so the contract's error shape stays defined in one
// place and internal/streaming never imports gen.
//
// What makes that total rather than merely tidy is that http.ServeContent
// returns nothing and discards its own copy error: there is no error to report
// after the handoff even in principle. Every error Serve can return is therefore
// raised before a byte is written, which is the whole reason StreamMedia can
// still put a status line on a response it has already handed away.
//
// The write deadline is split along the same seam. The middleware below skips
// the streaming route entirely, in every spelling the router sends there —
// /%73tream/ included — because no single number suits both a JSON response
// and a feature film, and internal/streaming sets its own rolling idle deadline
// as it copies instead.
//
// # Which hosts the server answers to
//
// Before anything asks what a request wants, checkHost asks which server it
// was addressed to. The name it carries — the Host header, or the authority of
// an absolute-form request line, which net/http prefers — must be one public
// DNS could not have produced: an IP literal, port and IPv6 zone tolerated;
// localhost; a single label; a name under .local, .home.arpa or .internal; or
// one of the exact names the operator configured as Options.AllowedHosts.
// ASCII case and one trailing dot are ignored, and a configured name matches
// itself only, never a subdomain. Anything else is answered 421 with
// misdirected_request, and the refusal is logged once at WARN naming the host,
// stripped and capped, since that line is how an operator learns which name a
// locked-out device is using. Reading the name out of the Host value is this
// package's; the spelling names are compared in and the list of LAN-only zones
// are internal/hostname's, which internal/config and cmd/mediaserver ask too,
// so a name the configuration accepts is one this check matches.
//
// The reason is DNS rebinding (#372, ADR 0017). ADR 0006's boundary is a
// direct connection from the LAN, and a household browser sits inside it: a
// page on the internet can re-point its own name at this server's address,
// and the browser then sends that page's requests here as same-origin and
// lets it read the answers. The name is the one thing such a request cannot
// choose.
//
// The check sits in the chain after the write deadline and ahead of
// authentication, so a refused request is still logged, recovered and
// bounded, and learns nothing the inner layers would have said: not 401
// against 404, not whether a credential would do, and nothing against the
// pairing limiter's budget. Origin is deliberately not consulted. A rebinding
// page is same-origin, so its Origin names the same host its Host does and
// adds nothing; a cross-origin page cannot read a response in the first
// place, and what it can still send blind is the body media-type rule's
// concern (#359), not this one's.
//
// # What authenticates, and where
//
// Every route does, except five. The authenticate middleware refuses a request
// that does not carry what its route requires, and hands the device it
// authenticated to the handlers that need one; internal/auth owns the
// credentials themselves and this package owns only the decision about which
// route needs which.
//
// That decision is not made from the request path. It is asked of the mux the
// middleware wraps, so the classifier and the router are one matcher over one
// request. See authenticate in auth.go, which says why a path test would be a
// worse mechanism here than it already is for redaction.
//
// The five exemptions are the contract's, not this package's: /healthz, so the
// add-on supervisor can probe a container; /stream/{token} and /images/{id},
// which carry their own credential in the URL because neither a video element
// nor an <img> tag will attach a header — an HMAC signature internal/streaming
// checks for the first, and for the second the id itself: 128 bits of an HMAC
// keyed on a secret no response ever discloses, so producing one cannot be
// done from a file's path, size and modification time alone (ADR 0010). A
// route with a credential of its own is a different thing from an unenforced
// one, which is the distinction both of those rest on. And the two pairing
// routes, because a device with no token cannot present one to ask for one;
// those two are the only route this API has from no credential to a
// credential, which is why they are also the only unauthenticated routes under
// a rate limit (approvePairing and previewPairing share their budget; see
// limitedPatterns).
//
// /images/{id} is left out of that limit on purpose (#683). A flood of
// well-shaped random ids costs the server, per request, the shape check, the
// owning-libraries lookup (three partial-index probes) and a handful of
// syscalls opening the cache directory and missing the entry. That is the same
// order of cost a LAN host already imposes on any device route by sending an
// invented bearer token, which buys one indexed lookup to be refused and is
// not rate limited either. Neither is bounded in rate. The connection caps
// under "Bounding connections" below bound only concurrency: how many
// connections one host, one /64 or everyone together may hold. ADR 0006's LAN
// boundary is what keeps the senders to the household's own machines.
//
// One sender reaches getImage that the bearer comparison does not cover: a
// web page open in a household browser. It can fire cross-origin <img> or
// no-cors GETs at random ids, but cannot attach an Authorization header, so
// getImage is the one route where such a page makes the server touch the
// index and the disk. What it gets is load while the tab is open, bounded by
// the browser's own per-host connection limit, and nothing it can read back.
// A per-address limit would not separate that page from the household either,
// since both arrive from the same address.
//
// Nor would a limit buy anything against guessing, which is the pairing
// limiter's whole job: there it protects a forty-bit code, while an image id is
// 128 bits of HMAC (ADR 0010). And it would have to admit the burst of
// thumbnails a library page fetches at once, from every IPv6 device sharing
// the household's /64 if it were keyed by address group, so it would be loose
// enough to bound nothing worth bounding.
//
// contract_auth_test.go sends every generated route through the server with no
// credential and compares the ones it lets through with the operations the
// specification marks `security: []`, so the list in auth.go and the contract
// cannot drift apart quietly.
//
// A device token and the admin token are indistinguishable on the wire — the
// contract declares both as bearer — so the split lives in the route table
// rather than in the credential. A valid device token on an administration route
// is 403 rather than 401, which is the contract's distinction between a
// credential that is no good and one that is real and does not reach that far.
//
// A third caller presents no token at all: a Home Assistant user the
// Supervisor identifies on a request it forwards through Ingress, believed
// only from a peer in Options.IdentityProxies (ingress.go, ADR 0038 and 0040;
// Options.TrustedProxies grants no identity). The
// identity stands in for a device token on every device route and for the
// admin token on approvePairing and previewPairing alone. Such a request
// carries the user on its context and no device, since none stands behind it;
// createStreamUrl names the user where it would name the device (ADR 0039).
//
// Authentication bounds who may ask for something and not what the something
// means, which is why the one irreversible request this API accepts carries a
// field of its own. allowEmptyRoot on a scan request is what lets the scanner
// reconcile a root that walked to nothing. Its titles are tombstoned and, once
// the retention window passes with their files still absent, reaped — sooner
// when a later scan needs their rows gone (docs/decisions/0011, 0013 and 0014);
// identifiers are minted rather than derived from a path, so a file returning
// after that is a new title, and the progress rows of the old one are orphaned
// for good — the one thing in the index a rescan cannot rebuild. It used to be a
// meaning of full, where an operator asking to re-probe after a parser change
// got it by accident, and separating the two was #65. The flag also has to name
// the libraries it applies to, so that one request cannot empty every root that
// happens to be unreachable; the admin token is still what bounds who can send
// either.
//
// # Why the middleware wraps the mux
//
// The generated router accepts middleware of its own, and this package does not
// use it. That middleware runs inside each per-route wrapper, so it never sees
// a request that matched no route: a 404 would go unlogged, unrecovered by the
// panic handler, and would return net/http's plain-text "404 page not found"
// instead of the error shape every other response uses. Wrapping the mux from
// outside fixes all three at once, and keeps the chain as ordinary
// func(http.Handler) http.Handler values that can be tested without touching
// generated code. The same holds for the embedded web client, which the
// fallback route serves outside the contract (ADR 0031): its files go through
// the host check and the log like any response.
//
// It is also what makes the authentication middleware possible in the shape it
// has. Generated middleware runs inside a per-route wrapper, after the router
// has already chosen — so it could not refuse a request before routing, and it
// is applied uniformly to every operation, which is exactly the thing a control
// that has to tell three route classes apart cannot be.
//
// # Bounding connections, not just requests
//
// One export here is not a handler and has no operation behind it:
// LimitConnections in connlimit.go wraps the listener, so it runs before
// there is a request to authenticate or a route to match. That is the only
// place the bound can go. Authentication is per request, so a LAN host that
// opens connections and sends nothing on them is refused by nothing in the
// chain above — it never reaches the chain — and each connection is real
// memory on a 1 GB Pi.
//
// cmd/mediaserver owns the three settings and passes them to the one call
// that wraps the listener; the per-address and per-address-group checks run
// first inside it, so a connection over its address's or its /64's quota is
// refused before it can claim a slot in the shared total at all. Deciding how
// a connection is admitted lives here rather than in cmd/mediaserver for the
// reason the pairing limiter does, that rationing a shared resource between
// callers is policy and the entry point holds as little of that as it can.
// The connection caps and the pairing limiter do not consult each other: a
// caller inside its connection allowance is still rate limited on the pairing
// routes, and a caller inside the pairing budget is still refused a
// connection past the cap.
//
// # Redaction
//
// The request log records the path with anything under /stream/ collapsed to
// /stream/{token}, and never records a query string. A signed stream URL is a
// credential until it expires, the LAN runs plain HTTP, and a log file outlives
// the token in it by a wide margin. Every playback now arrives with a working
// credential in its path, so this is the control that keeps it out of the log
// rather than a precaution against one: internal/streaming is written never to
// name a token in anything it produces, and the request path is the one place it
// cannot redact for itself.
//
// An image id is getImage's whole credential and never expires, so a path under
// /api/v1/images/ is collapsed to /api/v1/images/{id} the same way, and a
// subtitle id under /api/v1/subtitles/ to /api/v1/subtitles/{id}: not a
// credential, since getSubtitle asks for one of its own, but a never-expiring
// name for a file of the film's dialogue, which ADR 0019 keeps out of the log
// wherever an image id is. All three routes
// are recognised in every spelling the router sends to them — a doubled
// separator, a dot segment, a percent-encoded letter such as /%73tream/ — since
// a spelling the log missed would write the credential out in full (#353). A
// path the router sends elsewhere but whose decoded form still names one of
// them, such as /stream%2FTOKEN, keeps the segments the router matched and
// has the rest replaced with {redacted}: it is not logged as playback, and it
// does not spell the credential out either.
//
// A parameter the generated code could not bind is logged with the binder's
// own error, which may quote the value — except on those three routes, where only
// the stream's range and conditional headers keep their value: any other
// parameter is logged by name alone, and an error that does not name its
// parameter is withheld entirely.
package api
