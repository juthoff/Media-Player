// Tests for the branches of internal/api's error writing that no request can
// reach: a value the encoder refuses, a body write failing after the status
// line has already gone out, a retry window too short to state in whole
// seconds, and a bind error that quotes a credential.
//
// Placement note: this file is `package api` rather than `package api_test`.
// Every subject is an unexported method on Server, and none of these branches
// is observable from outside. No handler can hand writeJSON a value the encoder
// refuses, since both routes into the index reject non-finite floats, and
// writeJSON's write-failure log line is written only when the connection fails
// mid-response, which httptest's recorder cannot do;
// tooManyRequests is only ever called with a window the pairing limiter
// computed, which is positive by construction; and every parameter the contract
// declares binds to a string, so the generated code never hands handleBindError
// an error that quotes a value. Everything these helpers do that a request can
// see is asserted from outside, in api_test.go, pairing_test.go,
// handlers_test.go and stream_test.go.
//
// Scenarios:
//  1. a response body that cannot be written is logged rather than lost —
//     checks: the status code and Content-Type the client was already sent,
//     that no body followed them, and the log record's level, message, error
//     and path attributes
//  2. a value that cannot be encoded is answered as an internal error — checks,
//     per caller status: the status code, the Content-Type, the decoded
//     Error.Code, Error.Message and Error.Details, and the log record's level,
//     error and path attributes, and that the stream token is absent from the log
//  3. a value that encodes is sent as it always was — checks, per caller
//     status: the status code, the Content-Type, and the body byte for byte
//     against json.Marshal plus a trailing newline
//  4. a wait shorter than a whole second is still reported as one — checks, per
//     window: the Retry-After header, the status code, and the decoded
//     Error.Code, Error.Message and Error.Details
//  5. a bind error never logs a credential, and still logs everything else —
//     checks, per case: the status code and Error.Code, whether the secret
//     appears anywhere in the log, and the record's error attribute
//  6. the credential routes — streamMedia, getImage and getSubtitle — report
//     the patterns that scenario 5 keys on — checks, per route: that a failed
//     bind reached the handler, and r.Pattern
//  7. the encode-failure body costs the package's init nothing — checks, at
//     compile time: that encodeFailureBody is a constant (#755)
//  8. the encode-failure body is what the contract type marshals to — checks,
//     per case: encodeFailureBody against json.Marshal of gen.Error{codeInternal,
//     internalErrorMessage} plus a newline, and its count of trailing newlines
//
// Out of scope:
//   - The other seven helpers in errors.go. Each is a single call to writeError,
//     and each is asserted through the response it produces in the test file of
//     the handler that emits it.
//   - A half-written body. writeJSON marshals the whole value before writing
//     and writes it in one call, so a failing writer takes all of it or none of
//     it; there is no third case to assert.
//   - Which callers reach tooManyRequests and with what window. That is
//     ratelimit_test.go's and pairing_test.go's subject.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oapi-codegen/runtime"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// _ asserts that encodeFailureBody is a compile-time constant, so the build
// fails if it ever turns back into a var that package init has to compute.
//
// Package init also runs in the memlimit trampoline, where mediaserver
// re-execs itself under a tight RLIMIT_AS. Marshalling there ran close to
// the address-space floor and panicked with a JSON error that had nothing to
// do with the real cause (#755). A constant needs no work at init, so
// TestEncodeFailureBody guards that the literal stays correct.
const _ = encodeFailureBody

// failingWriter is a ResponseWriter that accepts a status line and headers and
// then refuses every body write, standing in for a client that hung up in
// between.
//
// httptest's recorder cannot fail a write, and a value the encoder refuses is
// caught before anything is written, so a writer that fails is the only way to
// reach the write-failure branch at all.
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

		// The status line and the headers are out before the body is written, so a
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
			t.Errorf("the client was sent %d, want %d — the status goes out before the body "+
				"and nothing that happens afterwards may change it", under.Code, http.StatusOK)
		}
		if got, want := under.Header().Get("Content-Type"), "application/json"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
		// writeJSON marshals the whole value and writes once, so a write that failed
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

	t.Run("a value that cannot be encoded is answered as an internal error", func(t *testing.T) {
		t.Parallel()

		// A value the encoder refuses is known before anything has gone out, so
		// the client can still be told the truth: the request failed on the
		// server. The guarantee this earns is that no caller is ever handed the
		// status it asked for over an empty body it cannot parse.
		tests := []struct {
			// name is the subtest name.
			name string
			// status is the status the caller asked writeJSON to send.
			status int
		}{
			{name: "a caller asking for 200", status: http.StatusOK},
			{name: "a caller asking for 201", status: http.StatusCreated},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the Content-Type, the decoded
				// Error.Code, Error.Message and Error.Details, the log record's
				// level, error and path attributes, and the token's absence from
				// the log.
				t.Parallel()

				// unencodable is a value json.Marshal refuses: a non-finite float
				// has no JSON spelling.
				type unencodable struct {
					// Value is the field the encoder refuses.
					Value float64
				}

				server, logged := testServer(t)
				rec := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodGet, "/stream/a-signed-token", nil)

				server.writeJSON(rec, r, tc.status, unencodable{Value: math.Inf(1)})

				if rec.Code != http.StatusInternalServerError {
					t.Errorf("the status = %d, want %d — the caller's %d would claim a success the "+
						"body cannot back up", rec.Code, http.StatusInternalServerError, tc.status)
				}
				if got, want := rec.Header().Get("Content-Type"), "application/json"; got != want {
					t.Errorf("Content-Type = %q, want %q", got, want)
				}

				var body gen.Error
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decoding %q as the contract's error shape: %v", rec.Body, err)
				}
				if got, want := body.Code, codeInternal; got != want {
					t.Errorf("Error.Code = %q, want %q — a client branches on the code", got, want)
				}
				if got, want := body.Message, "the request could not be completed"; got != want {
					t.Errorf("Error.Message = %q, want %q", got, want)
				}
				if body.Details != nil {
					t.Errorf("Error.Details = %q, want nothing — the cause stays in the log", *body.Details)
				}

				record := lastRecord(t, logged)
				if got, want := record["level"], "ERROR"; got != want {
					t.Errorf("the record's level = %v, want %v — a value the server cannot encode is "+
						"the server's failure", got, want)
				}
				if got, ok := record["error"].(string); !ok || !strings.Contains(got, "json: unsupported value") {
					t.Errorf("the record's error = %v, want it to carry the encoder's refusal", record["error"])
				}
				if got, want := record["path"], redactedStreamPath; got != want {
					t.Errorf("the record's path = %v, want %v", got, want)
				}
				if strings.Contains(logged.String(), "a-signed-token") {
					t.Errorf("the log carries the stream token: %s", logged)
				}
			})
		}
	})

	t.Run("a value that encodes is sent as it always was", func(t *testing.T) {
		t.Parallel()

		// Encoding before writing must not change what a successful response
		// looks like on the wire: the caller's status, and json.Encoder's exact
		// output, trailing newline included.
		tests := []struct {
			// name is the subtest name.
			name string
			// status is the status the caller asked writeJSON to send.
			status int
		}{
			{name: "a caller asking for 200", status: http.StatusOK},
			{name: "a caller asking for 201", status: http.StatusCreated},
			{name: "a caller asking for 202", status: http.StatusAccepted},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the Content-Type, and the body
				// byte for byte.
				t.Parallel()

				server, _ := testServer(t)
				rec := httptest.NewRecorder()
				r := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
				v := gen.HealthStatus{Status: gen.Ok}

				server.writeJSON(rec, r, tc.status, v)

				if rec.Code != tc.status {
					t.Errorf("the status = %d, want the caller's %d", rec.Code, tc.status)
				}
				if got, want := rec.Header().Get("Content-Type"), "application/json"; got != want {
					t.Errorf("Content-Type = %q, want %q", got, want)
				}
				marshalled, err := json.Marshal(v)
				if err != nil {
					t.Fatalf("marshalling the expected body: %v", err)
				}
				if got, want := rec.Body.String(), string(marshalled)+"\n"; got != want {
					t.Errorf("the body = %q, want %q", got, want)
				}
			})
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
			// name is the subtest name.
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

// TestEncodeFailureBody checks that the hand-written encode-failure body is
// still what the contract's error type marshals to. Because the body is a
// constant literal now rather than marshalled at init (#755), nothing else
// would catch it drifting away from gen.Error, codeInternal or
// internalErrorMessage. See the file header for why this test is in-package.
func TestEncodeFailureBody(t *testing.T) {
	t.Parallel()

	marshalled, err := json.Marshal(gen.Error{Code: codeInternal, Message: internalErrorMessage})
	if err != nil {
		t.Fatalf("marshalling the contract's internal error: %v", err)
	}

	tests := []struct {
		// name is the subtest name.
		name string
		// got is the part of encodeFailureBody the case examines.
		got string
		// want is what that part must be.
		want string
	}{
		{
			// The body a client decodes is the one every other 500 carries, so a
			// client's error handling sees no difference between the two.
			name: "matches gen.Error marshalled",
			got:  encodeFailureBody,
			want: string(marshalled) + "\n",
		},
		{
			// writeJSON ends every other body with a single newline, as
			// json.Encoder.Encode did. The fallback must end the same way, with
			// no blank line after it and no missing newline.
			name: "ends in exactly one newline",
			got:  encodeFailureBody[len(strings.TrimRight(encodeFailureBody, "\n")):],
			want: "\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the examined part of encodeFailureBody, byte
			// for byte.
			t.Parallel()

			if tc.got != tc.want {
				t.Errorf("encodeFailureBody (full value %q): got %q, want %q", encodeFailureBody, tc.got, tc.want)
			}
		})
	}
}

// typedBindError is what oapi-codegen's binder returns when value is bound to a
// parameter typed as anything but a string — the error a contract constraint
// on the parameter would produce, quoting the value it refused.
//
// The generated code cannot produce one today, because every parameter binds
// to a string. Binding into an int reaches the same branch of the real binder,
// so these tests guard against the error it actually writes, not a
// hand-written imitation of it.
func typedBindError(t *testing.T, location runtime.ParamLocation, name, value string) error {
	t.Helper()

	var dest int
	err := runtime.BindStyledParameterWithOptions("simple", name, value, &dest,
		runtime.BindStyledParameterOptions{ParamLocation: location, Required: true, ValueIsUnescaped: true})
	if err == nil {
		t.Fatalf("binding %q into an int succeeded, want the binder to refuse it", value)
	}
	if !strings.Contains(err.Error(), value) {
		t.Fatalf("the binder's error %q does not quote %q, so a test against it proves nothing", err, value)
	}
	return err
}

// TestHandleBindError checks that a parameter the generated code could not
// bind is logged without the value that is a credential, and with every value
// that is not. See the file header for why this test is in-package.
func TestHandleBindError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// pattern is the route ServeMux matched, which is what decides whether
		// a value may be logged.
		pattern string
		// target is the request path the bind error arrived on.
		target string
		// err builds the error the generated wrapper hands to handleBindError.
		err func(t *testing.T) error
		// secret is a value that must not appear anywhere in the log, or "" when
		// the case is a guard that nothing over-redacts.
		secret string
		// want is the record's whole error attribute, for a case where the exact
		// redacted line is the point, or "" to check only logged.
		want string
		// logged is a value the record's error attribute must still carry, or ""
		// when the case asserts only that the secret is gone.
		logged string
	}{
		{
			// The stream token signs the URL it sits in, and is a credential until
			// it expires.
			name:    "a malformed stream token is not logged",
			pattern: streamMediaPattern,
			target:  "/stream/SECRETTOKEN",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "token",
					Err: typedBindError(t, runtime.ParamLocationPath, "token", "SECRETTOKEN")}
			},
			secret: "SECRETTOKEN",
			want:   "invalid value for parameter token (redacted)",
		},
		{
			// An image id is getImage's whole credential, and unlike a token it
			// never expires (ADR 0010).
			name:    "a malformed image id is not logged",
			pattern: getImagePattern,
			target:  "/api/v1/images/SECRETIMAGEID",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "id",
					Err: typedBindError(t, runtime.ParamLocationPath, "id", "SECRETIMAGEID")}
			},
			secret: "SECRETIMAGEID",
			want:   "invalid value for parameter id (redacted)",
		},
		{
			// A JSON-encoded parameter fails through a different generated type,
			// and its inner error quotes the value just the same.
			name:    "an image id that will not unmarshal is not logged",
			pattern: getImagePattern,
			target:  "/api/v1/images/SECRETIMAGEID",
			err: func(t *testing.T) error {
				return &gen.UnmarshalingParamError{ParamName: "id",
					Err: typedBindError(t, runtime.ParamLocationPath, "id", "SECRETIMAGEID")}
			},
			secret: "SECRETIMAGEID",
			want:   "invalid value for parameter id (redacted)",
		},
		{
			// getImage answers with the id as its ETag, so a revalidating client
			// sends the credential back in If-None-Match.
			name:    "a malformed If-None-Match on the image route is not logged",
			pattern: getImagePattern,
			target:  "/api/v1/images/SECRETIMAGEID",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "If-None-Match",
					Err: typedBindError(t, runtime.ParamLocationHeader, "If-None-Match", "SECRETIMAGEID")}
			},
			secret: "SECRETIMAGEID",
			want:   "invalid value for parameter If-None-Match (redacted)",
		},
		{
			// A parameter name the allowlist does not know — a renamed token, say
			// — keeps its name and loses its value, rather than being trusted.
			name:    "an unlisted parameter on the stream route is not logged",
			pattern: streamMediaPattern,
			target:  "/stream/SECRETTOKEN",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "streamToken",
					Err: typedBindError(t, runtime.ParamLocationPath, "streamToken", "SECRETTOKEN")}
			},
			secret: "SECRETTOKEN",
			want:   "invalid value for parameter streamToken (redacted)",
		},
		{
			// The duplicate-header error that the stream route really can produce
			// today names only the header and a count, and keeps both.
			name:    "a repeated header on the stream route is still logged",
			pattern: streamMediaPattern,
			target:  "/stream/a-token",
			err: func(*testing.T) error {
				return &gen.TooManyValuesForParamError{ParamName: "Range", Count: 2}
			},
			want: "Expected one value for Range, got 2",
		},
		{
			// The same holds on the image route, where every other parameter is
			// redacted: a count quotes nothing.
			name:    "a repeated header on the image route is still logged",
			pattern: getImagePattern,
			target:  "/api/v1/images/an-image",
			err: func(*testing.T) error {
				return &gen.TooManyValuesForParamError{ParamName: "If-None-Match", Count: 2}
			},
			want: "Expected one value for If-None-Match, got 2",
		},
		{
			// getSubtitle's id is redacted from its path as getImage's is, so a
			// value the binder quotes from it must not reach the log by the back
			// door. The pattern is written out rather than named, so a rename
			// of getSubtitlePattern that drifted from the route still fails here.
			name:    "a malformed subtitle id is not logged",
			pattern: http.MethodGet + " /api/v1/subtitles/{id}",
			target:  "/api/v1/subtitles/SECRETSUBTITLEID",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "id",
					Err: typedBindError(t, runtime.ParamLocationPath, "id", "SECRETSUBTITLEID")}
			},
			secret: "SECRETSUBTITLEID",
			want:   "invalid value for parameter id (redacted)",
		},
		{
			// The ETag of a cached WebVTT file is its id, as a thumbnail's is, so
			// a revalidating client sends the id back in If-None-Match.
			name:    "a malformed If-None-Match on the subtitle route is not logged",
			pattern: http.MethodGet + " /api/v1/subtitles/{id}",
			target:  "/api/v1/subtitles/SECRETSUBTITLEID",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "If-None-Match",
					Err: typedBindError(t, runtime.ParamLocationHeader, "If-None-Match", "SECRETSUBTITLEID")}
			},
			secret: "SECRETSUBTITLEID",
			want:   "invalid value for parameter If-None-Match (redacted)",
		},
		{
			// The one bind error a getSubtitle request can actually produce: a
			// name and a count, which quote nothing and are kept.
			name:    "a repeated header on the subtitle route is still logged",
			pattern: http.MethodGet + " /api/v1/subtitles/{id}",
			target:  "/api/v1/subtitles/a-subtitle",
			err: func(*testing.T) error {
				return &gen.TooManyValuesForParamError{ParamName: "If-None-Match", Count: 2}
			},
			want: "Expected one value for If-None-Match, got 2",
		},
		{
			// An error whose shape is not recognised cannot be told apart from one
			// that quotes the credential, so on a capability route it is redacted
			// rather than trusted.
			name:    "an unrecognised error on the stream route is not logged",
			pattern: streamMediaPattern,
			target:  "/stream/SECRETTOKEN",
			err: func(*testing.T) error {
				return errors.New("could not bind SECRETTOKEN")
			},
			secret: "SECRETTOKEN",
			want:   "a parameter could not be bound (redacted)",
		},
		{
			name:    "an unrecognised error on the image route is not logged",
			pattern: getImagePattern,
			target:  "/api/v1/images/SECRETIMAGEID",
			err: func(*testing.T) error {
				return errors.New("could not bind SECRETIMAGEID")
			},
			secret: "SECRETIMAGEID",
			want:   "a parameter could not be bound (redacted)",
		},
		{
			// A wrapper brings its own text, which can quote the value whatever
			// the error inside it says; only a bare generated error is trusted.
			name:    "a wrapped bind error on the stream route is not logged",
			pattern: streamMediaPattern,
			target:  "/stream/SECRETTOKEN",
			err: func(t *testing.T) error {
				return fmt.Errorf("binding SECRETTOKEN: %w", &gen.InvalidParamFormatError{ParamName: "Range",
					Err: typedBindError(t, runtime.ParamLocationHeader, "Range", "bytes=oops")})
			},
			secret: "SECRETTOKEN",
			want:   "a parameter could not be bound (redacted)",
		},
		{
			// A Range header is no credential, and the value that broke it is what
			// someone reading the log needs to see.
			name:    "a malformed header on the stream route is still logged",
			pattern: streamMediaPattern,
			target:  "/stream/a-token",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "Range",
					Err: typedBindError(t, runtime.ParamLocationHeader, "Range", "bytes=oops")}
			},
			logged: "bytes=oops",
		},
		{
			// Six other operations bind a path parameter called id, and none of
			// those is a credential; redacting by name alone would blind them all.
			name:    "a malformed title id is still logged",
			pattern: http.MethodGet + " /api/v1/movies/{id}",
			target:  "/api/v1/movies/not-a-title",
			err: func(t *testing.T) error {
				return &gen.InvalidParamFormatError{ParamName: "id",
					Err: typedBindError(t, runtime.ParamLocationPath, "id", "not-a-title")}
			},
			logged: "not-a-title",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the status code and decoded Error.Code, the
			// absence of the secret from the whole log, and the record's error
			// attribute.
			t.Parallel()

			server, logged := testServer(t)
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, tc.target, nil)
			// Called directly, so nothing has routed the request; set what
			// ServeMux would have.
			r.Pattern = tc.pattern

			server.handleBindError(rec, r, tc.err(t))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("the status = %d, want %d (body: %s)", rec.Code, http.StatusBadRequest, rec.Body)
			}
			var body gen.Error
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decoding %q: %v", rec.Body, err)
			}
			if got, want := body.Code, codeInvalidRequest; got != want {
				t.Errorf("Error.Code = %q, want %q", got, want)
			}

			if tc.secret != "" && strings.Contains(logged.String(), tc.secret) {
				t.Errorf("the log carries the credential %q: %s", tc.secret, logged)
			}
			record := lastRecord(t, logged)
			if tc.want != "" && record["error"] != tc.want {
				t.Errorf("the record's error = %v, want %q", record["error"], tc.want)
			}
			if tc.logged != "" {
				if got, ok := record["error"].(string); !ok || !strings.Contains(got, tc.logged) {
					t.Errorf("the record's error = %v, want it to carry %q — what failed to bind "+
						"is the reason the line exists", record["error"], tc.logged)
				}
			}
		})
	}
}

// TestCredentialRoutePatterns checks that the patterns loggableBindError keys on
// are the ones the generated router reports for the two credential routes.
//
// TestHandleBindError sets r.Pattern by hand, so on its own it would go on
// passing after a contract change moved either route — and loggableBindError
// would then log both routes' errors as if they carried nothing. A repeated
// header is the one bind error a real request can produce today, so it is what
// drives each request through the generated binder here.
func TestCredentialRoutePatterns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// target is the request path, routed to the credential route under test.
		target string
		// header is a header the route binds, sent twice so that binding fails.
		header string
		// want is the pattern loggableBindError expects that route to report.
		want string
	}{
		{
			name:   "streamMedia",
			target: "/stream/a-token",
			header: "Range",
			want:   streamMediaPattern,
		},
		{
			name:   "getImage",
			target: "/api/v1/images/an-image",
			header: "If-None-Match",
			want:   getImagePattern,
		},
		{
			name:   "getSubtitle",
			target: "/api/v1/subtitles/a-subtitle",
			header: "If-None-Match",
			want:   http.MethodGet + " /api/v1/subtitles/{id}",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: that the bind error handler ran, and the pattern
			// it saw.
			t.Parallel()

			server, _ := testServer(t)
			var seen *string
			mux := http.NewServeMux()
			gen.HandlerWithOptions(server, gen.StdHTTPServerOptions{
				BaseRouter: mux,
				ErrorHandlerFunc: func(_ http.ResponseWriter, r *http.Request, _ error) {
					seen = &r.Pattern
				},
			})

			r := httptest.NewRequest(http.MethodGet, tc.target, nil)
			r.Header.Add(tc.header, "a")
			r.Header.Add(tc.header, "b")
			mux.ServeHTTP(httptest.NewRecorder(), r)

			if seen == nil {
				t.Fatalf("a repeated %s on %s never reached the bind error handler", tc.header, tc.target)
			}
			if *seen != tc.want {
				t.Errorf("the route's pattern = %q, want %q — loggableBindError would treat this "+
					"route as carrying no credential", *seen, tc.want)
			}
		})
	}
}
