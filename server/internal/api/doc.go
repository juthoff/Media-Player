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
// scan operations, alongside GetHealth. The remaining three — getImage,
// createStreamUrl and streamMedia — answer 501 with the contract's error body,
// which is the honest status for a route that exists and is not served yet: 404
// would deny the route exists, 500 would claim something failed, and 503 would
// invite a client to retry forever. Each is a single line calling
// notImplemented, so finding what is outstanding is one grep.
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
// # What does not authenticate
//
// Nothing does, yet. The contract declares bearerAuth on the library operations
// and a separate adminAuth on the two scan ones, and no middleware enforces
// either — that is issue #13, with the pairing endpoints it needs in #28. Until
// then any client on the network can trigger a scan, which is the server's most
// expensive operation, and read the scan report, which discloses the library's
// filesystem layout. The deployment is LAN-only by recorded decision 0006, and
// the exemption for the two intentionally unauthenticated routes has a place to
// go: see the middleware note below.
//
// One half of that exposure is not #13's to close and is tracked as #65. The
// full flag on a scan request is what lets the scanner reconcile a root that
// walked to nothing, and identifiers are minted rather than derived from a path,
// so the delete-and-recreate that follows orphans every progress row for good —
// the one thing in the index a rescan cannot rebuild. Authentication narrows who
// can send that flag; it does not stop the flag from meaning this.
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
// It also leaves one place to exempt the two unauthenticated routes when
// bearer-token authentication arrives: /healthz, which the add-on supervisor
// probes without a token, and /stream/{token}, which authenticates itself.
//
// # Redaction
//
// The request log records the path with anything under /stream/ collapsed to
// /stream/{token}, and never records a query string. A signed stream URL is a
// credential until it expires, the LAN runs plain HTTP, and a log file outlives
// the token in it by a wide margin. That holds whether or not signing exists
// yet, because a log line added later is exactly the kind of change nobody
// re-audits.
package api
