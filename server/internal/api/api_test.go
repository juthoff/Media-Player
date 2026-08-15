// Tests for internal/api's HTTP surface: the health endpoint, the twelve
// operations this build does not serve yet, and what a request that matches no
// route gets back.
//
// Every scenario drives the real handler — the generated routing table, the
// fallback and the whole middleware chain — through httptest, rather than
// calling a method on Server directly. That is deliberate: the routing table is
// generated from the contract, so a request that reaches the wrong handler, or
// no handler, is exactly the kind of drift a direct call cannot see.
//
// Package api_test rather than package api, so the assertions go through the
// same exported surface cmd/mediaserver uses. The unexported helpers behind the
// chain — redactPath, levelFor, recoverPanic and the recorder — are asserted
// from inside the package in middleware_test.go and log_test.go, which say why.
//
// Scenarios:
//  1. New refuses to build a server that cannot log — checks: the returned
//     error, and that no Server came back with it
//  2. /healthz reports that the process is up — checks: the status code, the
//     Content-Type, the decoded HealthStatus.Status and UptimeSeconds
//  3. the version is omitted when the build has none and present when it does —
//     checks: the presence of the `version` key in the decoded body, and its
//     value
//  4. every operation this build does not serve answers 501 — checks, per
//     route: the status code, the Content-Type, and the decoded Error's Code
//     and Details
//  5. a path that matches no route answers in the contract's error shape —
//     checks: the status code, the Content-Type, and the decoded Error.Code
//  6. the request log carries the request and never the stream token — checks:
//     the logged method, path, status and byte count, that the token does not
//     appear anywhere in the record, and that it does not appear in the
//     response body either
//
// Out of scope:
//   - The bind-error handler. Every parameter the contract declares binds to a
//     string, and a string cannot fail to parse, so nothing can reach it
//     through a request today; net/http rejects a malformed percent-escape
//     before any handler runs. It is wired so the first typed parameter does
//     not silently inherit the generated plain-text default.
//   - Authentication. No middleware enforces it yet; the contract test asserts
//     which operations are declared to require it.
package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// newHandler builds the server's real handler, including the middleware chain.
func newHandler(t *testing.T, opts api.Options) http.Handler {
	t.Helper()

	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	server, err := api.New(opts)
	if err != nil {
		t.Fatalf("api.New() = %v, want a server", err)
	}
	return server.Handler()
}

// do sends one request through a handler and returns the recorded response.
func do(t *testing.T, handler http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// decodeJSON parses a response body into v, failing the test when the body is
// not the JSON the contract says every response carries.
func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()

	if got, want := rec.Header().Get("Content-Type"), "application/json"; got != want {
		t.Errorf("Content-Type = %q, want %q — no client of this API parses anything else", got, want)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body.String(), err)
	}
}

// TestServer checks the HTTP surface end to end through the real handler. See
// the file header for the scenario list.
func TestServer(t *testing.T) {
	t.Parallel()

	t.Run("New refuses to build a server that cannot log", func(t *testing.T) {
		// Attributes checked: the returned error and its message, and that no
		// Server came back with it.
		t.Parallel()

		server, err := api.New(api.Options{})
		if err == nil {
			t.Fatal("New() = nil, want an error: a server whose panics and requests go nowhere " +
				"is worse than one that refuses to start")
		}
		if server != nil {
			t.Error("New() returned a server alongside the error")
		}
		if !strings.Contains(err.Error(), "logger") {
			t.Errorf("New() = %v, want the message to name the logger", err)
		}
	})

	t.Run("/healthz reports that the process is up", func(t *testing.T) {
		// Attributes checked: the status code, the Content-Type, and the decoded
		// HealthStatus.Status and UptimeSeconds.
		t.Parallel()

		// The supervisor probes this endpoint to decide whether to restart the
		// container, so it reads two fields of Server and touches nothing else —
		// not the index, not the mount. A healthy answer means the process is
		// serving, deliberately not that the NAS is reachable.
		const uptime = 90 * time.Second
		handler := newHandler(t, api.Options{StartedAt: time.Now().Add(-uptime)})

		rec := do(t, handler, http.MethodGet, "/healthz")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d", rec.Code, http.StatusOK)
		}

		var status gen.HealthStatus
		decodeJSON(t, rec, &status)

		if status.Status != gen.Ok {
			t.Errorf("HealthStatus.Status = %q, want %q", status.Status, gen.Ok)
		}
		// Bounded rather than exact: the clock moves during the test, and an
		// assertion on the exact second would fail on a loaded machine. What is
		// being pinned is that the field counts from StartedAt rather than
		// reporting a constant.
		if status.UptimeSeconds < int64(uptime.Seconds()) || status.UptimeSeconds > int64(uptime.Seconds())+30 {
			t.Errorf("HealthStatus.UptimeSeconds = %d, want about %d",
				status.UptimeSeconds, int64(uptime.Seconds()))
		}

		// A server given no start time measures from when it was built, so the
		// first probe after startup reports a small non-negative uptime rather
		// than a nonsense one derived from the zero time.
		fresh := do(t, newHandler(t, api.Options{}), http.MethodGet, "/healthz")
		var freshStatus gen.HealthStatus
		decodeJSON(t, fresh, &freshStatus)
		if freshStatus.UptimeSeconds < 0 || freshStatus.UptimeSeconds > 30 {
			t.Errorf("a server started now reports UptimeSeconds = %d, want about 0",
				freshStatus.UptimeSeconds)
		}
	})

	t.Run("the version is omitted when the build has none", func(t *testing.T) {
		// Attributes checked: the presence of the `version` key in the response
		// body, and its value when the build has one.
		t.Parallel()

		// Asserted against the raw object rather than the decoded struct: a
		// pointer field reads as nil for both "absent" and "null", and the
		// contract specifies absent.
		var body map[string]any
		decodeJSON(t, do(t, newHandler(t, api.Options{}), http.MethodGet, "/healthz"), &body)
		if _, present := body["version"]; present {
			t.Errorf("the response carries a version key (%v) for a build with no version to "+
				"report; the contract says it is omitted", body["version"])
		}

		body = nil
		decodeJSON(t, do(t, newHandler(t, api.Options{Version: "1.2.3"}), http.MethodGet, "/healthz"), &body)
		if got, want := body["version"], "1.2.3"; got != want {
			t.Errorf("version = %v, want %q", got, want)
		}
	})

	t.Run("every operation this build does not serve answers 501", func(t *testing.T) {
		t.Parallel()

		// One row per operation the contract declares and this build stubs. The
		// table is the checklist: an operation implemented for real fails here and
		// has to be moved out deliberately, and one whose route was mistyped
		// answers 404 instead of 501, which is the difference this catches.
		//
		// The identifiers in the paths are shaped like real ones but name nothing;
		// no handler reads them yet, and the routing is what is under test.
		tests := []struct {
			method string
			target string
			// operation is the contract's operationId, which the handler reports as
			// the error's detail so a client developer knows which operation they
			// reached without mapping a path back to the specification.
			operation string
		}{
			{http.MethodGet, "/api/v1/movies", "listMovies"},
			{http.MethodGet, "/api/v1/movies/mv_abc123", "getMovie"},
			{http.MethodGet, "/api/v1/series", "listSeries"},
			{http.MethodGet, "/api/v1/series/sr_abc123", "getSeries"},
			{http.MethodGet, "/api/v1/episodes/ep_abc123", "getEpisode"},
			{http.MethodGet, "/api/v1/continue-watching", "listContinueWatching"},
			{http.MethodPut, "/api/v1/progress/movie/mv_abc123", "upsertProgress"},
			{http.MethodGet, "/api/v1/items/movie/mv_abc123/stream-url", "createStreamUrl"},
			{http.MethodGet, "/stream/a-signed-token", "streamMedia"},
			{http.MethodGet, "/api/v1/images/im_abc123", "getImage"},
			{http.MethodPost, "/api/v1/admin/scan", "startScan"},
			{http.MethodGet, "/api/v1/admin/scan/status", "getScanStatus"},
		}

		handler := newHandler(t, api.Options{})
		for _, tc := range tests {
			t.Run(tc.operation, func(t *testing.T) {
				// Attributes checked: the status code, the Content-Type, and the
				// decoded Error's Code and Details.
				t.Parallel()

				rec := do(t, handler, tc.method, tc.target)

				// 501 rather than 404, 500 or 503: the route exists, nothing failed,
				// and retrying will not help until a later build ships.
				if rec.Code != http.StatusNotImplemented {
					t.Fatalf("%s %s = %d, want %d (body: %s)",
						tc.method, tc.target, rec.Code, http.StatusNotImplemented, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "not_implemented"; got != want {
					t.Errorf("Error.Code = %q, want %q — a client branches on the code, never "+
						"on the message", got, want)
				}
				if body.Message == "" {
					t.Error("Error.Message is empty")
				}
				if body.Details == nil || *body.Details != tc.operation {
					t.Errorf("Error.Details = %v, want %q", body.Details, tc.operation)
				}
			})
		}
	})

	t.Run("a path that matches no route answers in the contract's error shape", func(t *testing.T) {
		t.Parallel()

		handler := newHandler(t, api.Options{})

		targets := []struct {
			name   string
			target string
		}{
			{name: "an endpoint that does not exist", target: "/api/v1/albums"},
			{name: "a version this server never served", target: "/api/v2/movies"},
			{name: "the root, which a browser asks for first", target: "/"},
			{name: "a path below a real endpoint", target: "/api/v1/movies/mv_abc123/extra"},
		}

		for _, tc := range targets {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the Content-Type, and the
				// decoded Error.Code.
				t.Parallel()

				// net/http's own answer is a plain-text body, which no client of
				// this API is written to parse. Every response this server produces
				// carries the contract's error shape, including the ones the
				// contract does not describe.
				rec := do(t, handler, http.MethodGet, tc.target)
				if rec.Code != http.StatusNotFound {
					t.Fatalf("GET %s = %d, want %d (body: %s)",
						tc.target, rec.Code, http.StatusNotFound, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "not_found"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
			})
		}
	})

	t.Run("the request log carries the request and never the stream token", func(t *testing.T) {
		// Attributes checked: the logged method, path, status and bytes, the
		// absence of the token from the record, and its absence from the response.
		t.Parallel()

		// The rest of a streaming path is an HMAC-signed token: a working
		// credential until it expires. The LAN runs plain HTTP and a log file
		// outlives a token by a wide margin, so it must not reach one.
		const token = "s3cr3t-signed-token-value"

		var logged bytes.Buffer
		handler := newHandler(t, api.Options{
			Logger: slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
		})

		rec := do(t, handler, http.MethodGet, "/stream/"+token+"?download=1")

		record := logged.String()
		if strings.Contains(record, token) {
			t.Errorf("the request log contains the stream token: %s", record)
		}
		if !strings.Contains(record, "/stream/{token}") {
			t.Errorf("the request log records the path as something other than the contract's "+
				"own spelling: %s", record)
		}
		// The query string never reaches a log either, which is why the middleware
		// is handed a path rather than a URL.
		if strings.Contains(record, "download=1") {
			t.Errorf("the request log contains the query string: %s", record)
		}
		for _, want := range []string{`"method":"GET"`, `"status":501`, `"bytes":`, `"duration_ms":`} {
			if !strings.Contains(record, want) {
				t.Errorf("the request log is %s, want it to contain %s", record, want)
			}
		}
		if strings.Contains(rec.Body.String(), token) {
			t.Errorf("the response body echoes the token: %s", rec.Body)
		}

		// An ordinary path is logged as it is: identifiers are opaque but not
		// secret, and without them a log line cannot say which title was asked for.
		logged.Reset()
		do(t, handler, http.MethodGet, "/api/v1/movies/mv_abc123")
		if !strings.Contains(logged.String(), "/api/v1/movies/mv_abc123") {
			t.Errorf("the request log is %s, want the path recorded as it was requested",
				logged.String())
		}
	})
}
