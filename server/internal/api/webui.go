package api

import (
	"net/http"
	"path"
)

// apiSegments is the namespace every contract operation but two sits under, as
// the literal segments routesUnder compares.
var apiSegments = prefixSegments("/api/")

// healthSegments is the health route, which sits outside apiSegments, as the
// literal segments routesUnder compares.
var healthSegments = prefixSegments("/healthz")

// fallback answers every request no generated route claims: with a file of the
// embedded web client where there is one to give, and with the contract's 404
// otherwise.
//
// It is the "/" route, which requirementFor already leaves open, so serving the
// client from here widens nothing an unauthenticated caller could reach: each
// of these paths was reachable before and answered 404. The bundle has to be
// open in any case, since a device loads the client before it can pair. That
// is also why the client is not in the contract and has no entry in
// openPatterns (ADR 0031): generated patterns are always more specific than
// "/", so a bundle file can never stand in for an operation, and an operation's
// request never reaches here.
//
// Only GET and HEAD are served; any other method is the 404 Handler's doc
// describes. The paths the API and the stream route own are refused before the
// bundle is looked at (the API, /healthz and the stream route; see reserved), so
// a file that happened to land at api/…, healthz/… or stream/… in web/dist
// cannot answer for a path the contract owns — an unknown /api/ path
// keeps the error shape a generated client parses, whatever the bundle holds.
func (s *Server) fallback(w http.ResponseWriter, r *http.Request) {
	if s.webui == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) || reserved(r) {
		s.notFound(w, r)
		return
	}
	s.webui.ServeHTTP(w, r)
}

// reserved reports whether r's path, read the way the mux reads it or decoded
// the way the bundle is looked up, is under a namespace the API, the health
// route (/healthz, and /healthz/ beneath it) or the stream route owns.
//
// Both readings are needed. The mux keeps an escaped separator inside its
// segment, so /api%2Fv1/albums is routed to no operation and lands here, while
// the bundle is looked up by the decoded path, api/v1/albums. Checking only the
// routed reading would let such a spelling answer from a bundle file under api/.
func reserved(r *http.Request) bool {
	if routesUnder(r, apiSegments) || routesUnder(r, healthSegments) || routesUnder(r, streamSegments) {
		return true
	}
	// INVARIANT: must reserve every name webui.Handler could open from r.URL.Path;
	// Handler refuses unclean names (fs.ValidPath), so cleaning here only widens the check.
	decoded := path.Clean(r.URL.Path)
	// "/healthz/" keeps its slash so /healthzfoo stays the bundle's; underPrefix
	// still reserves the bare /healthz through its equality clause.
	return underPrefix(decoded, "/api/") || underPrefix(decoded, "/healthz/") || underPrefix(decoded, streamPrefix)
}
