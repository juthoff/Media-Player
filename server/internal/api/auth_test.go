// Tests for the credential check in front of every route: which routes need
// which credential, what a request carrying the wrong one is told, and what a
// malformed Authorization header counts as.
//
// Package api_test, from outside the package, and every scenario drives the real
// handler through httptest. That is not a preference here but the subject: the
// middleware decides what a request needs by asking the mux which route will
// match it, so a test that called a classifier directly would assert the one
// thing that cannot go wrong. What can go wrong is a route reaching a handler it
// should not have, and only a real request through the real chain can show it.
//
// The route matrix is not written out by hand either. It is collected from the
// generated routing table — the same table the server registers — by handing
// oapi-codegen's registrar a mux that records patterns instead of serving them.
// An operation added to the contract therefore appears in this test the moment
// `make generate` runs, and if nobody has decided what credential it needs, this
// is what says so.
//
// The harness — newHandler, doAs, sendAs, newAuth, harness and decodeJSON —
// lives in api_test.go and handlers_test.go.
//
// Scenarios:
//  1. every generated route requires a credential unless it is one of the five
//     that may not — checks, per route: the status code for a request carrying
//     no Authorization header at all, and the number of routes that answer
//     something other than 401
//  2. a device token reaches the library and stops at the administration
//     boundary — checks: the status code on a device route and on an admin
//     route, and the Error.Code on the refusal
//  3. the admin token reaches administration and nothing else — checks: the
//     status code on an admin route and on a device route
//  4. a credential that is no good at all is refused before it is compared —
//     checks: the status code and Error.Code for a garbage token on an admin
//     route and on a device route
//  5. the Authorization header is read the way RFC 9110 says — checks, per
//     header: the status code for a lower-case scheme, an upper-case one, a
//     missing scheme, the wrong scheme, an empty token and a padded one
//  6. a revoked device is refused on its next request — checks: the status code
//     before and after the revocation, and the Error.Code afterwards
//  7. a path that matches no route is a 404 rather than a 401 — checks: the
//     status code and Error.Code for two unrouted paths, sent with no credential
//  8. a non-canonical path fails closed — checks: the status code for a
//     doubled separator with no credential, and with one
//  9. with no admin token configured, administration is closed and nothing can
//     pair — checks: the status code on two admin routes presenting the token
//     the deployment forgot to set, and the status of a claim that follows a
//     refused approval
//  10. a refusal carries the contract's error shape and no credential challenge
//     — checks: the Content-Type, Error.Code, Error.Message, the absence of
//     Error.Details, and the absence of a WWW-Authenticate header
//  11. an index that cannot answer is a 500 and never a refusal — checks: the
//     status code for a good device token the index could not resolve, the
//     Error.Code, the absence of the underlying cause from the body, and the
//     operation the log names
//  12. an index that cannot answer while an administration request is being
//     refused still refuses it — checks: the status code, the Error.Code, the
//     absence of Error.Details, and the logged record
//
// Out of scope:
//   - Which credential the contract declares per operation. That is
//     server/contract_test.go's subject. contract_auth_test.go compares the
//     routes this server leaves open with the operations the document marks
//     open, so the two statements cannot drift apart quietly.
//   - What a valid credential then reaches. The nine index operations are
//     handlers_test.go's subject and the five pairing ones are
//     pairing_test.go's; this file stops at the point a request is let through.
//   - The stream and image endpoints' own credentials. Each carries its
//     capability in the URL rather than a header — stream_test.go covers the
//     signed token, and the image id itself needs no test here because it is
//     not compared against anything this middleware holds — here they are only
//     two of the five routes that must not demand a bearer token.
package api_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// openRoutes are the routes that may be reached with no credential at all,
// spelled as the generated table registers them.
//
// Restated here rather than read from the package, which is the point: the
// server's own list is unexported, and a test that borrowed it would agree with
// whatever it said. A sixth entry appearing in the server without appearing here
// is a widening of what an unauthenticated caller can reach, and scenario 1 is
// what refuses to let that happen quietly.
var openRoutes = map[string]bool{
	"GET /healthz":               true,
	"GET /stream/{token}":        true,
	"GET /api/v1/images/{id}":    true,
	"POST /api/v1/pairing":       true,
	"POST /api/v1/pairing/claim": true,
}

// routeParameter matches a path parameter in a registered pattern.
var routeParameter = regexp.MustCompile(`\{[^}]+\}`)

// recordingMux is a gen.ServeMux that records the patterns it is handed instead
// of routing them.
//
// It is how the route matrix is collected from the generated table rather than
// written down twice: handing this to the same registrar the server uses yields
// exactly the routes the server has, including any added since this file was
// written.
type recordingMux struct {
	// patterns are the routes that were registered, in registration order.
	patterns []string
}

// HandleFunc records a pattern and discards the handler.
func (m *recordingMux) HandleFunc(pattern string, _ func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
}

// ServeHTTP satisfies http.Handler, which gen.ServeMux embeds. Nothing calls it:
// this mux is registered against and then read.
func (m *recordingMux) ServeHTTP(http.ResponseWriter, *http.Request) {}

// generatedRoutes returns every route the generated table registers, as
// "METHOD /path" patterns.
func generatedRoutes(t *testing.T) []string {
	t.Helper()

	mux := &recordingMux{}
	gen.HandlerWithOptions(nil, gen.StdHTTPServerOptions{BaseRouter: mux})
	if len(mux.patterns) == 0 {
		t.Fatal("the generated routing table registered no routes, so the matrix below would " +
			"assert nothing")
	}
	return mux.patterns
}

// requestFor turns a registered pattern into a method and a target a request can
// be sent to, substituting a plausible identifier for each path parameter.
//
// The identifiers name nothing. Every scenario using this is refused before a
// handler runs, or is expected to reach one and answer 404 — what is under test
// is which of those two happens.
func requestFor(pattern string) (method, target string) {
	method, path, _ := strings.Cut(pattern, " ")
	target = routeParameter.ReplaceAllStringFunc(path, func(parameter string) string {
		switch parameter {
		case "{type}":
			return "movie"
		case "{token}":
			return "not-a-signed-token"
		default:
			return "mv_abc123"
		}
	})
	return method, target
}

// doUncredentialled sends the request requestFor builds for pattern with no
// Authorization header, which is how the route walks ask whether a route is
// open. It carries the body walkBody gives.
func doUncredentialled(t *testing.T, handler http.Handler, pattern string) *httptest.ResponseRecorder {
	t.Helper()

	method, target := requestFor(pattern)
	return sendAs(t, handler, method, target, walkBody(method), "")
}

// walkBody is the body the route walks send with method: an empty JSON object
// for a POST, and nothing otherwise.
//
// The limited routes refuse a POST with no body, and one not declared JSON,
// with 400 before they look at its credential or count the request (#1565,
// #359). A bodiless POST to one would therefore read as a route that needs no
// credential, or as one that is not limited. With a body only the credential
// and the pairing budget are left to refuse it, and no route is let through
// because of it: both are checked before any handler reads a body.
func walkBody(method string) string {
	if method == http.MethodPost {
		return `{}`
	}
	return ""
}

// capturingLogger returns a logger writing JSON into a buffer the caller can
// read, for the two scenarios that assert on what was recorded rather than only
// on what was answered.
func capturingLogger() (*slog.Logger, *bytes.Buffer) {
	var recorded bytes.Buffer
	return slog.New(slog.NewJSONHandler(&recorded, &slog.HandlerOptions{Level: slog.LevelDebug})), &recorded
}

// doWithUnreadableIndex sends one request whose context is already cancelled,
// which is how the two scenarios below make an index read fail.
//
// A cancelled context rather than a closed database, and the difference matters
// for the fixture as much as for the assertion. Closing the index would leave
// the handler's own t.Cleanup closing it a second time, and would break every
// later request through the same handler; cancelling reaches exactly one
// request. It also produces the error these branches are actually written for —
// the index could not answer — rather than a sentinel the credential check has
// its own case for, which is the only thing that distinguishes this from a
// refusal.
func doWithUnreadableIndex(t *testing.T, handler http.Handler, method, target, authorization string) *httptest.ResponseRecorder {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	r := httptest.NewRequest(method, target, nil).WithContext(ctx)
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// TestAuthentication checks the credential check in front of the routing table.
// See the file header for the scenario list.
func TestAuthentication(t *testing.T) {
	t.Parallel()

	t.Run("every generated route requires a credential unless it is one of the five that may not", func(t *testing.T) {
		// Attributes checked: the status code of each generated route for a request
		// carrying no Authorization header, and the number of routes that answer
		// anything other than 401.
		t.Parallel()

		// This is the default-deny assertion. The middleware asks the mux which
		// route will match and refuses anything that is not on the open list, so a
		// route added to the contract is protected the moment it is generated —
		// without anyone remembering to say so. What could still go wrong is
		// somebody adding it to the open list, and that is what the count below
		// catches.
		handler := newHandler(t, api.Options{})
		routes := generatedRoutes(t)

		var open int
		for _, pattern := range routes {
			t.Run(pattern, func(t *testing.T) {
				// Attributes checked: the status code for a request with no credential.
				t.Parallel()

				rec := doUncredentialled(t, handler, pattern)

				if openRoutes[pattern] {
					if rec.Code == http.StatusUnauthorized {
						t.Errorf("%s = %d with no credential, want anything but %d — a device "+
							"with no token cannot present one to ask for one, and a supervisor "+
							"probing health is not given a credential to hold",
							pattern, rec.Code, http.StatusUnauthorized)
					}
					return
				}
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s = %d with no credential, want %d (body: %s) — a route that is "+
						"not on the open list must not be reachable without one",
						pattern, rec.Code, http.StatusUnauthorized, rec.Body)
				}
			})
		}

		for _, pattern := range routes {
			if openRoutes[pattern] {
				open++
			}
		}
		if want := len(openRoutes); open != want {
			t.Errorf("%d of the %d generated routes are on the open list, want %d — a route that "+
				"has left the table is one this list would keep blessing, and one that has joined "+
				"it is a widening of what an unauthenticated caller reaches",
				open, len(routes), want)
		}
	})

	t.Run("a device token reaches the library and stops at the administration boundary", func(t *testing.T) {
		// Attributes checked: the status code on a device route and on an admin
		// route, and the Error.Code on the refusal.
		t.Parallel()

		// 403 rather than 401, and the contract draws that line deliberately: a
		// client that cannot tell "your token is no good" from "your token is not
		// the one this needs" cannot tell a device that must re-pair from a person
		// who must fetch the other credential. On the operation that approves
		// pairings, those are two quite different things to go and do.
		handler := newHandler(t, api.Options{})
		device := "Bearer " + harness(t, handler).deviceToken

		if rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", device); rec.Code != http.StatusOK {
			t.Errorf("GET /api/v1/movies with a device token = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", device)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET /api/v1/admin/devices with a device token = %d, want %d (body: %s) — a "+
				"device that could reach this could enrol itself another credential",
				rec.Code, http.StatusForbidden, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "forbidden"; got != want {
			t.Errorf("Error.Code = %q, want %q — a client branches on the code, never on the "+
				"message", got, want)
		}
	})

	t.Run("the admin token reaches administration and nothing else", func(t *testing.T) {
		// Attributes checked: the status code on an admin route and on a device
		// route.
		t.Parallel()

		// The two credentials are separate on purpose, and the separation only means
		// something if it holds in both directions: an admin token that also read
		// the library would make "the admin token is not issued by this API" a
		// statement about issuance rather than about reach.
		handler := newHandler(t, api.Options{})
		admin := "Bearer " + testAdminToken

		if rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", admin); rec.Code != http.StatusOK {
			t.Errorf("GET /api/v1/admin/devices with the admin token = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}
		if rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", admin); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET /api/v1/movies with the admin token = %d, want %d (body: %s) — the "+
				"admin token is not a device token and names no device to record progress against",
				rec.Code, http.StatusUnauthorized, rec.Body)
		}
	})

	t.Run("a credential that is no good at all is refused before it is compared", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code for a garbage token on
		// an admin route and on a device route.
		t.Parallel()

		handler := newHandler(t, api.Options{})
		garbage := "Bearer not-a-token-anyone-issued"

		for _, target := range []string{"/api/v1/admin/devices", "/api/v1/movies"} {
			rec := doAs(t, handler, http.MethodGet, target, garbage)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("GET %s with an unknown token = %d, want %d (body: %s) — 403 here would "+
					"tell a forger that the token they guessed was a real device's",
					target, rec.Code, http.StatusUnauthorized, rec.Body)
			}
			var body gen.Error
			decodeJSON(t, rec, &body)
			if got, want := body.Code, "unauthorized"; got != want {
				t.Errorf("Error.Code for GET %s = %q, want %q", target, got, want)
			}
		}
	})

	t.Run("the Authorization header is read the way RFC 9110 says", func(t *testing.T) {
		t.Parallel()

		// The scheme is case-insensitive and some clients rely on it; the token is
		// taken exactly as sent, because it is matched against a stored value and
		// trimming it would make two different strings authenticate one device.
		handler := newHandler(t, api.Options{})
		token := harness(t, handler).deviceToken

		tests := []struct {
			name          string
			authorization string
			want          int
		}{
			{
				name:          "the canonical spelling is accepted",
				authorization: "Bearer " + token,
				want:          http.StatusOK,
			},
			{
				name:          "a lower-case scheme is accepted, because the scheme is case-insensitive",
				authorization: "bearer " + token,
				want:          http.StatusOK,
			},
			{
				name:          "a shouted scheme is accepted for the same reason",
				authorization: "BEARER " + token,
				want:          http.StatusOK,
			},
			{
				name:          "a token with no scheme is not a bearer credential",
				authorization: token,
				want:          http.StatusUnauthorized,
			},
			{
				name:          "another scheme is not read as this one",
				authorization: "Basic " + token,
				want:          http.StatusUnauthorized,
			},
			{
				name:          "the scheme with no token behind it is refused",
				authorization: "Bearer ",
				want:          http.StatusUnauthorized,
			},
			{
				name:          "the scheme alone, with no separator, is refused",
				authorization: "Bearer",
				want:          http.StatusUnauthorized,
			},
			{
				name:          "a token padded with a space is a different token",
				authorization: "Bearer  " + token,
				want:          http.StatusUnauthorized,
			},
			{
				name:          "a token with something appended is a different token",
				authorization: "Bearer " + token + "x",
				want:          http.StatusUnauthorized,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code for the header as sent.
				t.Parallel()

				rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", tc.authorization)
				if rec.Code != tc.want {
					t.Errorf("GET /api/v1/movies with %q = %d, want %d (body: %s)",
						tc.authorization, rec.Code, tc.want, rec.Body)
				}
			})
		}
	})

	t.Run("a revoked device is refused on its next request", func(t *testing.T) {
		// Attributes checked: the status code before and after the revocation, and
		// the Error.Code afterwards.
		t.Parallel()

		// Revocation is the only thing that ends a device token — it does not
		// expire — so "the next request is refused" is the whole of what revoking
		// means from a client's side.
		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(),
			auth.Options{AdminToken: testAdminToken})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})
		device := harness(t, handler).device
		token := "Bearer " + harness(t, handler).deviceToken

		if rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", token); rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/movies before the revocation = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		if err := credentials.Revoke(t.Context(), device.ID); err != nil {
			t.Fatalf("revoking the paired device: %v", err)
		}

		rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", token)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/movies after the revocation = %d, want %d (body: %s)",
				rec.Code, http.StatusUnauthorized, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "unauthorized"; got != want {
			t.Errorf("Error.Code = %q, want %q — a revoked token is refused as one that is "+
				"missing, malformed or unknown, and the client's next step is the same either way",
				got, want)
		}
	})

	t.Run("a path that matches no route is a 404 rather than a 401", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code for two unrouted paths
		// sent with no credential.
		t.Parallel()

		// A mistyped URL must not read as an authentication problem: refusing it for
		// want of a token tells the caller nothing useful and sends a developer
		// looking for a credential bug that is not there.
		handler := newHandler(t, api.Options{})

		for _, target := range []string{"/api/v1/albums", "/"} {
			rec := doAs(t, handler, http.MethodGet, target, "")
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s with no credential = %d, want %d (body: %s)",
					target, rec.Code, http.StatusNotFound, rec.Body)
			}
			var body gen.Error
			decodeJSON(t, rec, &body)
			if got, want := body.Code, "not_found"; got != want {
				t.Errorf("Error.Code for GET %s = %q, want %q", target, got, want)
			}
		}
	})

	t.Run("a non-canonical path fails closed", func(t *testing.T) {
		// Attributes checked: the status code for a doubled separator with no
		// credential, and with a device token.
		t.Parallel()

		// ServeMux answers a path that is not in canonical form with a redirect, and
		// reports the path it would match rather than a registered pattern — so such
		// a request matches nothing on the open list and is asked for a credential.
		// That is the direction to fail in, and no client produces these URLs.
		handler := newHandler(t, api.Options{})
		const target = "/api/v1//movies"

		if rec := doAs(t, handler, http.MethodGet, target, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s with no credential = %d, want %d (body: %s) — a spelling that routes "+
				"one way and reads another must not be a way past the check",
				target, rec.Code, http.StatusUnauthorized, rec.Body)
		}

		// With a credential it is whatever ServeMux would have done anyway, which is
		// a redirect to the canonical path rather than a response from a handler.
		// The exact status is net/http's to choose; what matters here is that the
		// middleware admitted the request rather than answering it.
		rec := doAs(t, handler, http.MethodGet, target, "Bearer "+harness(t, handler).deviceToken)
		if rec.Code < 300 || rec.Code > 399 {
			t.Errorf("GET %s with a device token = %d, want a redirect — the middleware admits "+
				"it and lets the router answer", target, rec.Code)
		}
		if got, want := rec.Header().Get("Location"), "/api/v1/movies"; got != want {
			t.Errorf("the redirect points at %q, want %q", got, want)
		}
	})

	t.Run("with no admin token configured, administration is closed and nothing can pair", func(t *testing.T) {
		// Attributes checked: the status code on two admin routes presenting the
		// token the deployment forgot to set, and the status of a claim following
		// the refused approval.
		t.Parallel()

		// New accepts an empty admin token rather than refusing to build, because
		// the add-on supervisor restarts a container that exits and a missing
		// variable must not become a restart loop. This is the other half of that
		// bargain: it fails closed, so nothing can be approved and therefore nothing
		// new can pair, while a household that already paired keeps browsing.
		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})

		// The token an operator believes they configured. Presenting it must not
		// satisfy a server that was configured with nothing.
		admin := "Bearer " + testAdminToken
		for _, route := range []struct {
			method string
			target string
		}{
			{http.MethodGet, "/api/v1/admin/devices"},
			{http.MethodPost, "/api/v1/admin/scan"},
		} {
			if rec := doAs(t, handler, route.method, route.target, admin); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s against a server with no admin token = %d, want %d (body: %s)",
					route.method, route.target, rec.Code, http.StatusUnauthorized, rec.Body)
			}
		}
		// An empty presented token against an empty configured one is the case that
		// would otherwise compare equal and let every request through.
		if rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", "Bearer "); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET /api/v1/admin/devices with an empty token against a server with no "+
				"admin token = %d, want %d — an empty configured value satisfied by an empty "+
				"presented one is the whole administration surface standing open",
				rec.Code, http.StatusUnauthorized)
		}

		// End to end: a device can still ask, and still cannot be let in.
		var session gen.PairingSession
		start := sendAs(t, handler, http.MethodPost, "/api/v1/pairing",
			`{"deviceName":"Kitchen tablet"}`, "")
		if start.Code != http.StatusCreated {
			t.Fatalf("POST /api/v1/pairing = %d, want %d (body: %s) — pairing may be futile here, "+
				"but it must not be broken", start.Code, http.StatusCreated, start.Body)
		}
		decodeJSON(t, start, &session)

		approve := sendAs(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve",
			`{"userCode":"`+session.UserCode+`"}`, admin)
		if approve.Code != http.StatusUnauthorized {
			t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
				approve.Code, http.StatusUnauthorized, approve.Body)
		}

		claim := sendAs(t, handler, http.MethodPost, "/api/v1/pairing/claim",
			`{"deviceCode":"`+session.DeviceCode+`"}`, "")
		if claim.Code != http.StatusAccepted {
			t.Errorf("POST /api/v1/pairing/claim after the refused approval = %d, want %d "+
				"(body: %s) — a token issued here would be one nobody approved",
				claim.Code, http.StatusAccepted, claim.Body)
		}
	})

	t.Run("a refusal carries the contract's error shape and no credential challenge", func(t *testing.T) {
		// Attributes checked: the Content-Type, Error.Code, Error.Message, the
		// absence of Error.Details, and the absence of a WWW-Authenticate header.
		t.Parallel()

		handler := newHandler(t, api.Options{})
		rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", "")

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "unauthorized"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if body.Message == "" {
			t.Error("Error.Message is empty")
		}
		// Which of the four it was — missing, malformed, unknown or revoked — is
		// exactly what a caller working through guesses would like to know.
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted; a refusal that says which of the four "+
				"reasons it was tells a forger whether the structure they guessed was right",
				*body.Details)
		}
		// A browser that saw a challenge on a fetch from the PWA would put up its
		// own credential dialog over an application that has its own pairing screen.
		if challenge := rec.Header().Get("WWW-Authenticate"); challenge != "" {
			t.Errorf("the refusal carries WWW-Authenticate: %q, want no challenge header", challenge)
		}
	})

	t.Run("an index that cannot answer is a 500 and never a refusal", func(t *testing.T) {
		// Attributes checked: the status code for a good device token the index
		// could not resolve, the Error.Code, the absence of the underlying cause
		// and the token from the body, and the operation the log names.
		t.Parallel()

		// The credential presented here is the real one the harness paired in, so
		// the only thing standing between it and a 200 is an index that would not
		// answer. That is the whole scenario: a server that reported this as 401
		// would be telling a household whose disk had gone that their devices need
		// re-pairing, and a device that believed it would throw away a token that
		// was never revoked.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})
		token := harness(t, handler).deviceToken

		rec := doWithUnreadableIndex(t, handler, http.MethodGet, "/api/v1/movies", "Bearer "+token)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/movies against an unreadable index = %d, want %d (body: %s) — a "+
				"failure to read is not a failure to authenticate, and telling them apart is the "+
				"difference between a device that retries and one that re-pairs",
				rec.Code, http.StatusInternalServerError, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "internal_error"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// Everything reaching internalError is a wrapped storage error, and those
		// name tables, columns and identifiers — all of which the contract forbids
		// in an error body.
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted: the cause belongs in the log", *body.Details)
		}
		if strings.Contains(rec.Body.String(), "context canceled") {
			t.Errorf("the response body carries the underlying cause: %s", rec.Body)
		}
		if strings.Contains(rec.Body.String(), token) {
			t.Errorf("the response body echoes the credential it was sent: %s", rec.Body)
		}

		// The cause has to be somewhere, or a 500 on the credential check is
		// indistinguishable from a 500 anywhere else in the chain.
		record := recorded.String()
		if !strings.Contains(record, `"operation":"authenticate"`) {
			t.Errorf("the log is %s, want it to name the operation that failed as the credential "+
				"check", record)
		}
		if strings.Contains(record, token) {
			t.Errorf("the log carries the device token: %s", record)
		}
	})

	t.Run("an index that cannot answer while an administration request is being refused still refuses it", func(t *testing.T) {
		// Attributes checked: the status code, the Error.Code, the absence of
		// Error.Details, and the logged record.
		t.Parallel()

		// The 401/403 split costs one indexed read on a request that has already
		// been refused, and this is the third answer that read can give. The
		// caller is told 401 rather than 500: the credential they sent was not the
		// admin one and that much was settled before the index was asked, so the
		// refusal stands whatever the index says. What must not happen is 403,
		// which would tell a caller holding an unknown token that it is a real
		// device's — from a lookup that never resolved it.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})

		rec := doWithUnreadableIndex(t, handler, http.MethodGet, "/api/v1/admin/devices",
			"Bearer not-the-admin-token")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/admin/devices with a non-admin token against an unreadable "+
				"index = %d, want %d (body: %s) — 403 here would tell a forger that the token "+
				"they guessed was a real device's, on the strength of a lookup that failed",
				rec.Code, http.StatusUnauthorized, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "unauthorized"; got != want {
			t.Errorf("Error.Code = %q, want %q — the same answer a wrong token gets, because the "+
				"caller's next step is the same", got, want)
		}
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted", *body.Details)
		}

		// An index that cannot be read is an operator's problem, and it would
		// otherwise be indistinguishable here from a wrong token.
		record := recorded.String()
		if !strings.Contains(record, "could not tell a device token from an unknown one") {
			t.Errorf("the log is %s, want it to record that the index could not be read", record)
		}
		if !strings.Contains(record, "/api/v1/admin/devices") {
			t.Errorf("the log is %s, want it to name the request that was refused", record)
		}
		if strings.Contains(record, "not-the-admin-token") {
			t.Errorf("the log carries the credential that was presented: %s", record)
		}
	})
}
