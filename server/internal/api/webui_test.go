// Tests for the web client the server serves from every path no API route
// claims (Options.WebUI, #21): that the bundle is reachable without a
// credential, and that it can never answer in place of an API route, the
// health probe or the stream route, however its files are named.
//
// Every scenario drives the real handler through newHandler, for the reason
// api_test.go gives: which handler a path reaches is decided by the generated
// routing table and the middleware in front of it, and only a request through
// both can show that the bundle sits behind them rather than beside them.
//
// The fixture is hostile on purpose. Beside its entry document and an asset it
// holds files named api/v1/albums, api/v1/movies, healthz, healthz/x and
// stream/x, so a fallback that consulted the bundle before the routing table —
// or instead of its own 404 for a path under the API — would serve their bytes,
// and every refusal below asserts that it did not.
//
// Scenarios:
//  1. the entry document and an asset are served to a caller holding nothing —
//     checks, for GET /, GET /assets/index-abc.js and GET /healthzfoo (a name
//     that only starts with the health probe's) with no credential: the
//     status code, the Content-Type of the document, and the body
//  2. a path the API or the stream route owns is never answered from the
//     bundle — checks, for an unrouted API path, a device route with no
//     credential and with a device token, the health probe, a stream token,
//     and /api%2Fv1/albums, /stream%2Fx and /healthz%2Fx (an escaped
//     separator the mux routes to "/" while the bundle would read it
//     decoded): that the request carries the escaped path, the status code,
//     the Content-Type and decoded Error.Code where the contract names one,
//     the decoded HealthStatus.Status, and that the body carries none of the
//     fixture's files
//  3. a path the bundle does not hold, and a method other than GET or HEAD,
//     still answer the contract's 404 — checks, for GET /nope.html, POST / and
//     PUT /index.html: the status code, the Content-Type and the decoded
//     Error.Code
//  4. the host check still runs ahead of the bundle — checks: the status code
//     and Error.Code of GET / naming a host a rebinding page could carry
//  5. a server given no bundle answers / with the contract's 404 — checks: the
//     status code, the Content-Type and the decoded Error.Code
//
// Out of scope:
//   - Cache headers, content types beyond the entry document's, range and
//     HEAD requests, dotfiles and directories. internal/webui's own tests
//     cover the file handler; this file is about where it sits in the chain.
//   - Which credential each route needs. auth_test.go is its subject; the two
//     requests here that carry one only prove that a credentialled API call
//     still reaches its handler with a bundle configured.
package api_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

const (
	// webIndex is the fixture's entry document.
	webIndex = "<!doctype html><title>bundle index</title>"
	// webAsset is the fixture's hashed script.
	webAsset = "console.log(\"bundle asset\");"
	// webHealthzLookalike is the fixture's healthzfoo, a file whose name starts
	// with the health probe's but is neither /healthz nor under /healthz/.
	webHealthzLookalike = "bundle file healthzfoo"
)

// webFixture returns a bundle holding an entry document, an asset, and a
// file at every path the API, the health probe and the stream route answer,
// and a file whose name only starts with the health probe's.
func webFixture() fstest.MapFS {
	return fstest.MapFS{
		"index.html":          {Data: []byte(webIndex)},
		"assets/index-abc.js": {Data: []byte(webAsset)},
		"api/v1/albums":       {Data: []byte("bundle bytes at api/v1/albums")},
		"api/v1/movies":       {Data: []byte("bundle bytes at api/v1/movies")},
		"healthz":             {Data: []byte("bundle bytes at healthz")},
		// MapFS looks a name up as a key before it walks directories, so
		// healthz/x is served even beside a file called healthz — which is what
		// lets one fixture hold both the probe's path and a path under it.
		"healthz/x": {Data: []byte("bundle bytes at healthz/x")},
		"stream/x":  {Data: []byte("bundle bytes at stream/x")},
		// healthzfoo only shares the probe's leading letters, so it is the
		// bundle's to serve. Its bytes do not contain those of healthz ("bundle
		// bytes at healthz"), so wantNoBundleBytes still tells the two apart.
		"healthzfoo": {Data: []byte(webHealthzLookalike)},
	}
}

// wantNoBundleBytes fails the test when body carries the content of any file
// in webFixture.
func wantNoBundleBytes(t *testing.T, what string, body []byte) {
	t.Helper()

	for name, file := range webFixture() {
		if bytes.Contains(body, file.Data) {
			t.Errorf("%s answered with the bundle's %s (body: %q) — a file in the web client "+
				"must never stand in for a route the server owns", what, name, body)
		}
	}
}

// wantNotFoundJSON fails the test unless code, body and contentType are the
// contract's 404 with code not_found.
func wantNotFoundJSON(t *testing.T, what string, code int, body []byte, contentType string) {
	t.Helper()

	if code != http.StatusNotFound {
		t.Fatalf("%s = %d, want %d (body: %q)", what, code, http.StatusNotFound, body)
	}
	if contentType != "application/json" {
		t.Errorf("%s: Content-Type = %q, want %q", what, contentType, "application/json")
	}
	var decoded gen.Error
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("%s: decoding %q: %v", what, body, err)
	}
	if decoded.Code != "not_found" {
		t.Errorf("%s: Error.Code = %q, want %q", what, decoded.Code, "not_found")
	}
}

// TestWebUI checks where the web client sits in the server's handler chain.
// See the file header for the scenario list.
func TestWebUI(t *testing.T) {
	t.Parallel()

	t.Run("the entry document and an asset are served to a caller holding nothing", func(t *testing.T) {
		t.Parallel()

		handler := newHandler(t, api.Options{WebUI: webFixture()})

		tests := []struct {
			name     string
			target   string
			wantType string
			wantBody string
		}{
			{
				name:     "the root",
				target:   "/",
				wantType: "text/html; charset=utf-8",
				wantBody: webIndex,
			},
			{
				name:     "a hashed asset",
				target:   "/assets/index-abc.js",
				wantType: "text/javascript; charset=utf-8",
				wantBody: webAsset,
			},
			{
				// Only /healthz and paths under /healthz/ are the probe's; a
				// name that merely begins with its letters is a bundle file.
				name:     "a file whose name only starts with the health probe's",
				target:   "/healthzfoo",
				wantType: "text/plain; charset=utf-8",
				wantBody: webHealthzLookalike,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the Content-Type and the
				// body, for a request with no Authorization header.
				t.Parallel()

				// No credential, because the page that pairs a device is one of
				// these files: a bundle behind a device token could never be
				// loaded by the browser that has yet to get one.
				rec := doAs(t, handler, http.MethodGet, tc.target, "")
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s with no credential = %d, want %d (body: %q)",
						tc.target, rec.Code, http.StatusOK, rec.Body)
				}
				if got := rec.Header().Get("Content-Type"); got != tc.wantType {
					t.Errorf("GET %s: Content-Type = %q, want %q", tc.target, got, tc.wantType)
				}
				if got := rec.Body.String(); got != tc.wantBody {
					t.Errorf("GET %s: body = %q, want %q", tc.target, got, tc.wantBody)
				}
			})
		}
	})

	t.Run("a path the API or the stream route owns is never answered from the bundle", func(t *testing.T) {
		t.Parallel()

		handler := newHandler(t, api.Options{WebUI: webFixture()})
		device := "Bearer " + harness(t, handler).deviceToken

		// The escaped healthz row is only a test if the bundle could have
		// answered it: healthz/x has to read back beside the file healthz.
		if _, err := fs.ReadFile(webFixture(), "healthz/x"); err != nil {
			t.Fatalf("the fixture cannot serve healthz/x, so the escaped health row proves nothing: %v", err)
		}

		tests := []struct {
			name          string
			target        string
			authorization string
			// check asserts what the server itself answers, beyond the absence
			// of the bundle's bytes that every row asserts.
			check func(t *testing.T, what string, code int, body []byte, contentType string)
		}{
			{
				// No such operation in the contract, and a file of that name in
				// the bundle: the API's own 404 is the answer, because a client of
				// the API parses nothing else.
				name:          "an unrouted API path the bundle holds a file at",
				target:        "/api/v1/albums",
				authorization: device,
				check: func(t *testing.T, what string, code int, body []byte, contentType string) {
					wantNotFoundJSON(t, what, code, body, contentType)
				},
			},
			{
				name:   "a device route sent with no credential",
				target: "/api/v1/movies",
				check: func(t *testing.T, what string, code int, body []byte, _ string) {
					if code != http.StatusUnauthorized {
						t.Errorf("%s = %d, want %d (body: %q)", what, code, http.StatusUnauthorized, body)
					}
				},
			},
			{
				name:          "a device route sent with a device token",
				target:        "/api/v1/movies",
				authorization: device,
				check: func(t *testing.T, what string, code int, body []byte, contentType string) {
					if code != http.StatusOK {
						t.Fatalf("%s = %d, want %d (body: %q)", what, code, http.StatusOK, body)
					}
					if contentType != "application/json" {
						t.Errorf("%s: Content-Type = %q, want %q", what, contentType, "application/json")
					}
					if !json.Valid(body) {
						t.Errorf("%s: body %q is not JSON", what, body)
					}
				},
			},
			{
				name:   "the health probe",
				target: "/healthz",
				check: func(t *testing.T, what string, code int, body []byte, _ string) {
					if code != http.StatusOK {
						t.Fatalf("%s = %d, want %d (body: %q)", what, code, http.StatusOK, body)
					}
					var status gen.HealthStatus
					if err := json.Unmarshal(body, &status); err != nil {
						t.Fatalf("%s: decoding %q: %v", what, body, err)
					}
					if status.Status != gen.Ok {
						t.Errorf("%s: HealthStatus.Status = %q, want %q", what, status.Status, gen.Ok)
					}
				},
			},
			{
				// x is no token this server signed, so the stream route refuses
				// it; what matters is that the refusal is the route's and not a
				// 200 carrying the bundle's stream/x.
				name:   "a stream token the bundle holds a file at",
				target: "/stream/x",
				check: func(t *testing.T, what string, code int, body []byte, _ string) {
					if code == http.StatusOK {
						t.Errorf("%s = %d, want the stream route's refusal (body: %q)", what, code, body)
					}
				},
			},
			{
				// The mux keeps %2F inside its segment, so no operation matches
				// and the request reaches "/", while the bundle would look up the
				// decoded api/v1/albums. The API's 404 has to win there too.
				name:          "an API path whose separator is escaped",
				target:        "/api%2Fv1/albums",
				authorization: device,
				check: func(t *testing.T, what string, code int, body []byte, contentType string) {
					wantNotFoundJSON(t, what, code, body, contentType)
				},
			},
			{
				name:   "a stream path whose separator is escaped",
				target: "/stream%2Fx",
				check: func(t *testing.T, what string, code int, body []byte, contentType string) {
					wantNotFoundJSON(t, what, code, body, contentType)
				},
			},
			{
				name:   "a path under the health probe whose separator is escaped",
				target: "/healthz%2Fx",
				check: func(t *testing.T, what string, code int, body []byte, contentType string) {
					wantNotFoundJSON(t, what, code, body, contentType)
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the escaped path the request carries, the
				// status code, the decoded body where the row names one, and the
				// absence of every fixture file's bytes.
				t.Parallel()

				what := "GET " + tc.target
				r := httptest.NewRequest(http.MethodGet, tc.target, nil)
				// An escaped row is only worth anything if the escape reaches the
				// server: url.Parse keeps it in RawPath, and EscapedPath reads it
				// back only when it still matches the decoded Path.
				if got := r.URL.EscapedPath(); got != tc.target {
					t.Fatalf("%s: request carries escaped path %q, want %q", what, got, tc.target)
				}
				if tc.authorization != "" {
					r.Header.Set("Authorization", tc.authorization)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, r)
				wantNoBundleBytes(t, what, rec.Body.Bytes())
				tc.check(t, what, rec.Code, rec.Body.Bytes(), rec.Header().Get("Content-Type"))
			})
		}
	})

	t.Run("a path the bundle does not hold, and any other method, answer the contract's 404", func(t *testing.T) {
		t.Parallel()

		handler := newHandler(t, api.Options{WebUI: webFixture()})

		tests := []struct {
			name   string
			method string
			target string
		}{
			{name: "a file the bundle does not hold", method: http.MethodGet, target: "/nope.html"},
			{name: "a POST to the root", method: http.MethodPost, target: "/"},
			{name: "a PUT to the entry document", method: http.MethodPut, target: "/index.html"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the Content-Type and the
				// decoded Error.Code.
				t.Parallel()

				what := tc.method + " " + tc.target
				rec := doAs(t, handler, tc.method, tc.target, "")
				wantNoBundleBytes(t, what, rec.Body.Bytes())
				wantNotFoundJSON(t, what, rec.Code, rec.Body.Bytes(), rec.Header().Get("Content-Type"))
			})
		}
	})

	t.Run("the host check still runs ahead of the bundle", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of GET / naming a
		// public host.
		t.Parallel()

		handler := newHandler(t, api.Options{WebUI: webFixture()})

		// The page a rebinding attack most wants to read is the one that holds
		// the pairing flow, so the bundle gets the same refusal as the API.
		rec := serveHost(t, handler, http.MethodGet, "/", "", rebindingHost)
		wantNoBundleBytes(t, "GET / with Host "+rebindingHost, rec.Body.Bytes())
		wantMisdirected(t, rec, "GET / with Host "+rebindingHost)
	})

	t.Run("a server given no bundle answers the root with the contract's 404", func(t *testing.T) {
		// Attributes checked: the status code, the Content-Type and the decoded
		// Error.Code.
		t.Parallel()

		handler := newHandler(t, api.Options{})

		rec := doAs(t, handler, http.MethodGet, "/", "")
		wantNotFoundJSON(t, "GET / with no bundle", rec.Code, rec.Body.Bytes(), rec.Header().Get("Content-Type"))
	})
}
