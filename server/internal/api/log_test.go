// Tests for internal/api's request-log helpers: the level a status is logged
// at, and the attributes a request record carries.
//
// Placement note: this file is `package api` rather than `package api_test`.
// Both subjects are unexported, and neither is observable from outside beyond
// what api_test.go already asserts about a single request's record. What is
// worth pinning here is the mapping across the whole status space, which a
// table states in twenty lines and a suite of real requests could not state at
// all — this build has no handler that returns 400, 403 or 503.
//
// Scenarios:
//  1. a status is logged at the level its meaning deserves — checks: the
//     slog.Level returned for each of fourteen statuses, including the
//     boundaries at 400 and 500 and the deliberate exception at 501
//  2. a request record carries what a reader needs and nothing more — checks:
//     the method, path, status, bytes and duration_ms attributes, that the path
//     is redacted, and that no attribute carries the remote address
//
// Out of scope:
//   - Which handler produces which status. That is api_test.go's subject.
package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLog checks the level mapping and the attributes of a request record. See
// the file header for why this test is in-package.
func TestLog(t *testing.T) {
	t.Parallel()

	t.Run("a status is logged at the level its meaning deserves", func(t *testing.T) {
		t.Parallel()

		// A 5xx is the server's fault and worth waking up for; a 4xx is the
		// caller's and worth a warning; everything else is routine. Logging all
		// three at info makes the interesting lines invisible in a log that also
		// carries every thumbnail fetch.
		tests := []struct {
			name   string
			status int
			want   string
		}{
			{name: "a served request", status: http.StatusOK, want: "INFO"},
			{name: "a range response", status: http.StatusPartialContent, want: "INFO"},
			{name: "a cached thumbnail", status: http.StatusNotModified, want: "INFO"},
			{name: "a redirect", status: http.StatusFound, want: "INFO"},
			{name: "the boundary below the client errors", status: 399, want: "INFO"},
			{name: "a malformed request", status: http.StatusBadRequest, want: "WARN"},
			{name: "an unauthenticated request", status: http.StatusUnauthorized, want: "WARN"},
			{name: "a path that matches no route", status: http.StatusNotFound, want: "WARN"},
			{name: "an unsatisfiable range", status: http.StatusRequestedRangeNotSatisfiable, want: "WARN"},
			{name: "the boundary below the server errors", status: 499, want: "WARN"},
			{name: "a handler that failed", status: http.StatusInternalServerError, want: "ERROR"},
			{
				// 501 is the exception among the 5xx codes: it is not a failure but
				// a known state of this build, and twelve stubbed operations would
				// otherwise fill the log with errors nothing can be done about.
				name:   "an operation this build does not serve",
				status: http.StatusNotImplemented,
				want:   "WARN",
			},
			{name: "a dependency that failed", status: http.StatusBadGateway, want: "ERROR"},
			{name: "a server refusing work", status: http.StatusServiceUnavailable, want: "ERROR"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the slog.Level returned for the status.
				t.Parallel()

				if got := levelFor(tc.status).String(); got != tc.want {
					t.Errorf("levelFor(%d) = %s, want %s", tc.status, got, tc.want)
				}
			})
		}
	})

	t.Run("a request record carries what a reader needs and nothing more", func(t *testing.T) {
		// Attributes checked: the method, path, status, bytes and duration_ms
		// attributes, the redaction of the path, and the absence of the remote
		// address.
		t.Parallel()

		req := httptest.NewRequest(http.MethodGet, "/stream/a-signed-token?download=1", nil)
		req.RemoteAddr = "192.168.1.44:51234"
		rec := &recorder{ResponseWriter: httptest.NewRecorder(), status: http.StatusPartialContent, bytes: 1048576}

		got := attrs(req, rec, 1500*time.Millisecond)

		want := map[string]string{
			"method":      "GET",
			"path":        redactedStreamPath,
			"status":      "206",
			"bytes":       "1048576",
			"duration_ms": "1500",
		}
		if len(got) != len(want) {
			t.Errorf("a request record carries %d attributes, want %d: %v", len(got), len(want), got)
		}
		for _, attr := range got {
			expected, known := want[attr.Key]
			if !known {
				t.Errorf("a request record carries an unexpected attribute %q = %v", attr.Key, attr.Value)
				continue
			}
			if attr.Value.String() != expected {
				t.Errorf("%s = %s, want %s", attr.Key, attr.Value, expected)
			}
			delete(want, attr.Key)
		}
		for key := range want {
			t.Errorf("a request record carries no %q attribute", key)
		}

		// The remote address is deliberately absent: on a home LAN it identifies
		// which household member's device made the request, and it distinguishes
		// nothing useful in the ordinary case where every request comes from the
		// same handful of phones.
		for _, attr := range got {
			if strings.Contains(attr.Value.String(), "192.168.1.44") {
				t.Errorf("%s carries the remote address", attr.Key)
			}
			if strings.Contains(attr.Value.String(), "a-signed-token") ||
				strings.Contains(attr.Value.String(), "download=1") {
				t.Errorf("%s carries the stream token or the query string: %v", attr.Key, attr.Value)
			}
		}
	})
}
