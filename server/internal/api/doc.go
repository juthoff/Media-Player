// Package api implements the HTTP surface generated from the OpenAPI contract.
//
// Server satisfies gen.ServerInterface, so the contract decides what handlers
// exist and what they are called; adding an endpoint means editing
// contracts/openapi.yaml and regenerating, never adding a route here.
//
// # What is implemented
//
// GetHealth, and nothing else. The other twelve operations answer 501 with the
// contract's error body, which is the honest status for a route that exists and
// is not served yet: 404 would deny the route exists, 500 would claim something
// failed, and 503 would invite a client to retry forever. Each one is a single
// line calling notImplemented, so replacing them is a visible diff and finding
// the remaining ones is one grep.
//
// Note that the contract declares no 501 anywhere, so this server can currently
// answer with a status the contract does not describe. That is tracked with the
// wider question of how unexpected failures are specified.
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
