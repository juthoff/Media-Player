// Package api implements the HTTP surface generated from the OpenAPI contract.
//
// Server satisfies gen.ServerInterface, so the contract decides what handlers
// exist and what they are called; adding an endpoint means editing
// contracts/openapi.yaml and regenerating, never adding a route here.
//
// # What is implemented
//
// Everything the index can answer: the movie and series listings, the three
// detail operations, continue-watching, the progress write, and the two admin
// scan operations, alongside the two that answer from the process itself.
// GetHealth is the liveness probe and says only that; GetServerInfo reports the
// build and the uptime, and is behind the admin token because the answer would
// otherwise go to anyone who can reach the port. Playback is served too —
// createStreamUrl mints a signed URL and streamMedia serves the bytes behind it,
// both through internal/streaming. So is the whole credential lifecycle: the two pairing
// routes a device reaches before it has a token, the approval behind the admin
// token, the device listing and the revocation, all of them driving
// internal/auth.
//
// One operation answers 501 with the contract's error body, and it waits on
// something outside this package rather than on work here; see
// notimplemented.go. getImage waits on the auth model an <img> tag can satisfy,
// which is issue #26 and not this package's to settle. 501 is the
// honest status for a route that exists and is not served yet: 404 would deny
// the route exists, 500 would claim something failed, and 503 would invite a
// client to retry forever. It is a single line calling notImplemented, so what
// is outstanding stays one grep.
//
// Note that the contract declares no 501 anywhere, so this server can currently
// answer with a status the contract does not describe. That is tracked with the
// wider question of how unexpected failures are specified.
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
// than a computation, and internal/naming is not imported here at all.
//
// What the handlers do own is what storage deliberately does not check.
// upsertProgress reads the title before it writes a position, because storage is
// written never to refuse one: playback progress is the only thing in the index
// a rescan cannot rebuild, so refusing a write there would lose the irreplaceable
// value to protect a derived one.
//
// Request bodies are validated here or nowhere. The generated server is the
// non-strict one, which binds path and header parameters and does nothing at all
// with a body, so the rules every body shares — a size cap, the contract's
// closed objects, one document per request — live in body.go, and the rest, a
// required field or an array bound that only one operation can state, stays in
// the handler that takes it.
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
// /stream/ entirely, because no single number suits both a JSON response and a
// feature film, and internal/streaming sets its own rolling idle deadline as it
// copies instead.
//
// # What authenticates, and where
//
// Every route does, except four. The authenticate middleware refuses a request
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
// The four exemptions are the contract's, not this package's: /healthz, so the
// add-on supervisor can probe a container; /stream/{token}, which carries an
// HMAC signature internal/streaming checks instead — a route with its own
// credential is a different thing from an unenforced one; and the two pairing
// routes, because a device with no token cannot present one to ask for one.
// Those two are the only route this API has from no credential to a credential,
// which is why they are also the only ones under a rate limit. server's
// contract_test.go asserts the same four against the specification, so the list
// in auth.go and the contract cannot drift apart quietly.
//
// A device token and the admin token are indistinguishable on the wire — the
// contract declares both as bearer — so the split lives in the route table
// rather than in the credential. A valid device token on an administration route
// is 403 rather than 401, which is the contract's distinction between a
// credential that is no good and one that is real and does not reach that far.
//
// Authentication bounds who may ask for something and not what the something
// means, which is why the one irreversible request this API accepts carries a
// field of its own. allowEmptyRoot on a scan request is what lets the scanner
// reconcile a root that walked to nothing; identifiers are minted rather than
// derived from a path, so the delete-and-recreate that follows orphans every
// progress row for good — the one thing in the index a rescan cannot rebuild. It
// used to be a meaning of full, where an operator asking to re-probe after a
// parser change got it by accident, and separating the two was #65. The flag also
// has to name the libraries it applies to, so that one request cannot empty every
// root that happens to be unreachable; the admin token is still what bounds who
// can send either.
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
// generated code.
//
// It is also what makes the authentication middleware possible in the shape it
// has. Generated middleware runs inside a per-route wrapper, after the router
// has already chosen — so it could not refuse a request before routing, and it
// is applied uniformly to every operation, which is exactly the thing a control
// that has to tell three route classes apart cannot be.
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
package api
