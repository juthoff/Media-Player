// Tests for the two branches of internal/api's error writing that no request
// can reach: the encoder failing after the status line has already gone out,
// and a retry window too short to state in whole seconds.
//
// Placement note: this file is `package api` rather than `package api_test`.
// Both subjects are unexported methods on Server, and neither branch is
// observable from outside. writeJSON's log line is written only when the
// connection fails mid-response, which httptest's recorder cannot do, and
// tooManyRequests is only ever called with a window the pairing limiter
// computed, which is positive by construction. Everything either helper does
// that a request can see is asserted from outside, in api_test.go,
// pairing_test.go and handlers_test.go.
//
// Scenarios:
//  1. a response body that cannot be written is logged rather than lost —
//     checks: the status code and Content-Type the client was already sent,
//     that no body followed them, and the log record's level, message, error
//     and path attributes
//  2. a wait shorter than a whole second is still reported as one — checks, per
//     window: the Retry-After header, the status code, and the decoded
//     Error.Code, Error.Message and Error.Details
//
// Out of scope:
//   - The other seven helpers in errors.go. Each is a single call to writeError,
//     and each is asserted through the response it produces in the test file of
//     the handler that emits it.
//   - A half-written body. json.Encoder marshals the whole value into a buffer
//     and writes it in one call, so a failing writer takes all of it or none of
//     it; there is no third case to assert.
//   - Which callers reach tooManyRequests and with what window. That is
//     ratelimit_test.go's and pairing_test.go's subject.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// failingWriter is a ResponseWriter that accepts a status line and headers and
// then refuses every body write, standing in for a client that hung up in
// between.
//
// httptest's recorder cannot fail a write, and no handler in this package can
// produce a value the encoder itself would refuse — a non-finite float is the
// only one, and both routes into the index reject those on the way in. So a
// writer that fails is the only way to reach the branch at all.
type failingWriter struct {
	// ResponseWriter is the recorder the status and headers still reach, so a
	// scenario can assert what the client was sent before the body failed.
	http.ResponseWriter
	// err is what every body write is refused with.
	err error
}

// Write refuses with the configured error, having written nothing.
func (w *failingWriter) Write([]byte) (int, error) { return 0, w.err }

// lastRecord decodes the most recent line of a captured JSON log.
//
// Decoded rather than matched as a substring, because what is asserted here is
// which attribute carries which value — a record that logged the path as the
// error would satisfy any substring check over the whole line.
func lastRecord(t *testing.T, logged *bytes.Buffer) map[string]any {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
	last := lines[len(lines)-1]
	if last == "" {
		t.Fatal("nothing was logged, want one record")
	}

	var record map[string]any
	if err := json.Unmarshal([]byte(last), &record); err != nil {
		t.Fatalf("decoding the log record %q: %v", last, err)
	}
	return record
}

// TestErrorResponses checks the two error-writing branches that only a broken
// connection or a degenerate window reaches. See the file header for why this
// test is in-package.
func TestErrorResponses(t *testing.T) {
	t.Parallel()

	t.Run("a response body that cannot be written is logged rather than lost", func(t *testing.T) {
		// Attributes checked: the status code and Content-Type the client was
		// already sent, the body length that followed, and the log record's level,
		// msg, error and path attributes.
		t.Parallel()

		// The status line and the headers are out before the encoder runs, so a
		// failure here cannot be turned into an error response — there is no
		// status left to send. Logging it is the only remaining honest option, and
		// the guarantee this earns is that a response the client never received
		// leaves a trace on the server rather than none at all.
		server, logged := testServer(t)

		const cause = "write tcp 192.0.2.1:8080->192.0.2.9:51234: connection reset by peer"
		under := httptest.NewRecorder()
		w := &failingWriter{ResponseWriter: under, err: errors.New(cause)}
		r := httptest.NewRequest(http.MethodGet, "/stream/a-signed-token", nil)

		server.writeJSON(w, r, http.StatusOK, gen.HealthStatus{Status: gen.Ok})

		if under.Code != http.StatusOK {
			t.Errorf("the client was sent %d, want %d — the status goes out before the encoder "+
				"runs and nothing that happens afterwards may change it", under.Code, http.StatusOK)
		}
		if got, want := under.Header().Get("Content-Type"), "application/json"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
		// Encode marshals into a buffer and writes once, so a write that failed
		// left the client with an empty body rather than a truncated one.
		if under.Body.Len() != 0 {
			t.Errorf("the client was sent %q, want nothing — a body the writer refused must not "+
				"arrive in pieces", under.Body)
		}

		record := lastRecord(t, logged)
		if got, want := record["level"], "ERROR"; got != want {
			t.Errorf("the record's level = %v, want %v — a response the client never got is the "+
				"server's failure", got, want)
		}
		if got, want := record["msg"], "writing a response body failed"; got != want {
			t.Errorf("the record's msg = %v, want %v", got, want)
		}
		if got, ok := record["error"].(string); !ok || !strings.Contains(got, cause) {
			t.Errorf("the record's error = %v, want it to carry %q — the cause is the whole "+
				"reason the line exists", record["error"], cause)
		}
		// The path is a streaming one, so what reaches the log is the contract's
		// spelling of the route rather than the signed token the request carried.
		if got, want := record["path"], redactedStreamPath; got != want {
			t.Errorf("the record's path = %v, want %v", got, want)
		}
		if strings.Contains(logged.String(), "a-signed-token") {
			t.Errorf("the log carries the stream token: %s", logged)
		}
	})

	t.Run("a wait shorter than a whole second is still reported as one", func(t *testing.T) {
		t.Parallel()

		// Retry-After is stated in whole seconds, and the contract declares it on
		// every 429 it describes. A window that rounds to zero would tell a client
		// to retry immediately, which is the one answer guaranteed to be refused
		// again; a fractional one is rounded up, so a caller that waits exactly as
		// long as it was told lands past the window rather than on its last
		// instant.
		const message = "too many pairing attempts"

		tests := []struct {
			name string
			// retryAfter is the window the limiter reports is left.
			retryAfter time.Duration
			// want is the Retry-After header the caller must be given.
			want string
		}{
			{
				// The floor. A window that has already closed is still answered with
				// a second, because zero reads as "retry now".
				name:       "a window that has already closed",
				retryAfter: 0,
				want:       "1",
			},
			{
				// A clock that moved backwards, or a limiter reporting a window it
				// has already passed. Negative seconds would serialise as "-5", which
				// a client is entitled to read as no wait at all.
				name:       "a window reported as already past",
				retryAfter: -5 * time.Second,
				want:       "1",
			},
			{
				name:       "the smallest positive window there is",
				retryAfter: time.Nanosecond,
				want:       "1",
			},
			{
				name:       "most of a second",
				retryAfter: 900 * time.Millisecond,
				want:       "1",
			},
			{
				name:       "exactly a second",
				retryAfter: time.Second,
				want:       "1",
			},
			{
				name:       "a second and a half, which is rounded up rather than down",
				retryAfter: 1500 * time.Millisecond,
				want:       "2",
			},
			{
				name:       "a whole minute, which is reported exactly",
				retryAfter: time.Minute,
				want:       "60",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the Retry-After header, the status code, and the
				// decoded Error.Code, Error.Message and Error.Details.
				t.Parallel()

				server, _ := testServer(t)
				rec := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodPost, "/api/v1/pairing/start", nil)

				server.tooManyRequests(rec, r, tc.retryAfter, message)

				if got := rec.Header().Get("Retry-After"); got != tc.want {
					t.Errorf("Retry-After = %q, want %q — a client told to back off without being "+
						"told for how long backs off by guessing", got, tc.want)
				}
				// Never zero and never negative, whatever the window was: both read as
				// "retry now", which is the one instruction the server knows is wrong.
				if seconds, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || seconds < 1 {
					t.Errorf("Retry-After = %q, want a whole number of seconds of at least 1",
						rec.Header().Get("Retry-After"))
				}
				if rec.Code != http.StatusTooManyRequests {
					t.Fatalf("the status = %d, want %d (body: %s)",
						rec.Code, http.StatusTooManyRequests, rec.Body)
				}

				var body gen.Error
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decoding %q: %v", rec.Body, err)
				}
				if got, want := body.Code, codeRateLimited; got != want {
					t.Errorf("Error.Code = %q, want %q — a client branches on the code", got, want)
				}
				if got, want := body.Message, message; got != want {
					t.Errorf("Error.Message = %q, want %q", got, want)
				}
				if body.Details != nil {
					t.Errorf("Error.Details = %q, want nothing — going too fast blames no field",
						*body.Details)
				}
			})
		}

		// The header is a ceiling of the window rather than a rounding of it, which
		// the table above states case by case and this states as the rule: no
		// caller is ever told to come back before the window it was refused for has
		// closed.
		for _, window := range []time.Duration{time.Nanosecond, 900 * time.Millisecond,
			time.Second, 1500 * time.Millisecond, time.Minute} {
			server, _ := testServer(t)
			rec := httptest.NewRecorder()
			server.tooManyRequests(rec, httptest.NewRequest(http.MethodPost, "/api/v1/pairing/start", nil),
				window, message)

			seconds, err := strconv.Atoi(rec.Header().Get("Retry-After"))
			if err != nil {
				t.Fatalf("Retry-After = %q, want a whole number of seconds", rec.Header().Get("Retry-After"))
			}
			if float64(seconds) < window.Seconds() || float64(seconds) > math.Ceil(window.Seconds()) {
				t.Errorf("a window of %v was answered with Retry-After: %d, want the window rounded "+
					"up — a client that waits that long must be past it", window, seconds)
			}
		}
	})
}
