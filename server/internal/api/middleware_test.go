// Tests for internal/api's middleware chain: path redaction, panic recovery,
// the response recorder and the write deadline.
//
// Placement note: this file is `package api` rather than `package api_test`,
// which is the exception in this repository. All four subjects are unexported,
// and three of them cannot be reached through the exported surface at all — no
// registered handler panics, no registered handler streams incrementally, and
// httptest's ResponseRecorder does not support deadlines, so the middleware's
// effect is invisible from outside. Testing them through Handler() would mean
// asserting nothing and calling it coverage. api_test.go asserts everything
// that *is* reachable from outside, from outside.
//
// Scenarios:
//  1. a streaming path is redacted and every other path is not — checks: the
//     string redactPath returns for each of eight paths, including the prefix
//     boundaries
//  2. a panicking handler becomes a 500 in the contract's error shape — checks:
//     the status code, the decoded Error.Code, that neither the panic value nor
//     a stack trace reaches the body, and the logged record
//  3. a deliberate abort is left alone — checks: that http.ErrAbortHandler
//     propagates rather than being converted into a response
//  4. the recorder reports what was written — checks: the status it captured,
//     the byte count, the default status for a handler that writes no header,
//     and that the wrapped writer still received everything
//  5. the recorder does not hide the interfaces net/http looks for — checks:
//     Unwrap's return value, that Flush reaches the wrapped writer, and that
//     ReadFrom uses the wrapped writer's own ReadFrom and counts what it copied
//  6. the write deadline applies to JSON routes and not to streaming — checks:
//     whether SetWriteDeadline was called, per path
//  7. every route pattern is classified as the contract requires — checks: the
//     requirement requirementFor returns for eleven patterns, covering all three
//     classes, both spellings the mux reports, and the patterns no route is
//     registered at today
//
// Out of scope:
//   - The deadline's duration. Thirty seconds is policy; asserting the constant
//     would restate the line that declares it.
//   - Recovering a panic from the logger itself. Panic recovery is outermost so
//     that it covers logging, which the ordering in Handler expresses; a test
//     would need a deliberately broken slog.Handler to say no more than that.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// idleScanner is an api.Scanner that has never run anything.
//
// New requires a scanner, and none of the scenarios below reaches a handler that
// drives one: they exercise the chain around the routing table rather than what
// is behind it.
type idleScanner struct{}

// Start admits nothing, because nothing here asks it to.
func (idleScanner) Start(context.Context, scanner.Request) (scanner.Status, error) {
	return scanner.Status{State: scanner.StateIdle}, nil
}

// Status reports a server on which no scan has run.
func (idleScanner) Status() scanner.Status {
	return scanner.Status{State: scanner.StateIdle}
}

// testServer builds a Server whose log is captured, so a scenario can assert on
// what a middleware recorded as well as on what it wrote.
//
// The index is a real, migrated SQLite file in the test's own temporary
// directory. New requires one and no scenario in this file reads it, but a
// handler reached through the chain may: the deadline scenario drives
// /api/v1/movies.
func testServer(t *testing.T) (*Server, *bytes.Buffer) {
	t.Helper()

	db, err := storage.Open(t.Context(), storage.Options{
		Path:   filepath.Join(t.TempDir(), "index.db"),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})

	stream, err := streaming.New(streaming.Options{
		DB:     db,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		// No signing key. Nothing in this file reaches a playback handler — the
		// middleware is the subject — so the streamer only has to exist.
	})
	if err != nil {
		t.Fatalf("streaming.New() = %v, want a streamer", err)
	}

	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// An authenticator with no admin token. New requires one, and the scenarios
	// here drive routes that need either no credential or a device one, so what
	// it holds does not matter — only that it exists and refuses what it should.
	credentials, err := auth.New(auth.Options{DB: db, Logger: logger})
	if err != nil {
		t.Fatalf("auth.New() = %v, want an authenticator", err)
	}

	server, err := New(Options{
		Logger:   logger,
		DB:       db,
		Scanner:  idleScanner{},
		Streamer: stream,
		Auth:     credentials,
	})
	if err != nil {
		t.Fatalf("New() = %v, want a server", err)
	}
	return server, &logged
}

// deadlineWriter is a ResponseWriter that records whether a write deadline was
// set on it. httptest's recorder supports no deadlines at all, so the
// middleware's one observable effect needs a writer that can report it.
//
// http.ResponseController finds SetWriteDeadline by type assertion, walking the
// Unwrap chain, so declaring the method here is what makes the call reach it.
type deadlineWriter struct {
	// ResponseWriter is the recorder the response is actually written to.
	http.ResponseWriter
	// deadlines counts the deadlines that were set.
	deadlines int
}

// SetWriteDeadline records that a deadline was set and accepts it.
func (w *deadlineWriter) SetWriteDeadline(time.Time) error {
	w.deadlines++
	return nil
}

// flushWriter is a ResponseWriter that records flushes, for asserting that the
// recorder forwards one rather than swallowing it.
type flushWriter struct {
	// ResponseWriter is the writer being wrapped.
	http.ResponseWriter
	// flushes counts the flushes that reached it.
	flushes int
}

// Flush records that a flush arrived.
func (w *flushWriter) Flush() { w.flushes++ }

// readerFromWriter is a ResponseWriter that implements io.ReaderFrom, standing
// in for the one net/http hands a handler over a real connection. Preserving
// that path is what keeps the kernel's sendfile copy available to range
// serving; a wrapper that hides it makes every streamed byte cross userspace.
type readerFromWriter struct {
	// ResponseWriter is the writer being wrapped.
	http.ResponseWriter
	// used records that ReadFrom was taken rather than the io.Copy fallback.
	used bool
}

// ReadFrom copies from src and records that this path was taken.
func (w *readerFromWriter) ReadFrom(src io.Reader) (int64, error) {
	w.used = true
	return io.Copy(w.ResponseWriter, src)
}

// requestFor builds a request whose URL carries exactly the path given.
//
// Assigned rather than parsed, so that a scenario can hand redactPath a path no
// URL parser would produce — an empty one, or a doubled separator — and get the
// bytes it wrote rather than something normalised on the way in. Path and
// EscapedPath agree for every case here, which is the point: the divergence
// between them is what the routing scenario below is about.
func requestFor(requestPath string) *http.Request {
	return &http.Request{URL: &url.URL{Path: requestPath}}
}

// TestMiddleware checks the four unexported pieces of the request chain. See
// the file header for why this test is in-package.
func TestMiddleware(t *testing.T) {
	t.Parallel()

	t.Run("a streaming path is redacted and every other path is not", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			path string
			want string
		}{
			{
				name: "a signed token collapses to the contract's spelling",
				path: "/stream/eyJhbGciOiJIUzI1NiJ9.token",
				want: redactedStreamPath,
			},
			{
				name: "a token containing separators still collapses whole",
				path: "/stream/abc/def",
				want: redactedStreamPath,
			},
			{
				name: "the bare prefix, which is a request with no token at all",
				path: "/stream/",
				want: redactedStreamPath,
			},
			{
				name: "the route named without its trailing separator",
				path: "/stream",
				want: redactedStreamPath,
			},
			{
				// r.URL.Path is whatever the client sent. net/http cleans it and
				// redirects only after this middleware has logged, so a raw prefix
				// test would write the token out in full while the request still
				// looked ordinary. The realistic cause is a client joining a URL
				// against a base that already ends in a slash.
				name: "a doubled separator, which a joined base URL produces",
				path: "//stream/a-signed-token",
				want: redactedStreamPath,
			},
			{
				name: "a current-directory segment before the route",
				path: "/./stream/a-signed-token",
				want: redactedStreamPath,
			},
			{
				name: "a parent segment that resolves onto the route",
				path: "/media/../stream/a-signed-token",
				want: redactedStreamPath,
			},
			{
				name: "a path that merely starts with the same letters",
				path: "/streams/abc",
				want: "/streams/abc",
			},
			{
				// Identifiers elsewhere are opaque but not secret. Redacting them
				// would leave a log unable to say which title a request was for.
				name: "an identifier in an ordinary path is kept",
				path: "/api/v1/movies/mv_abc123",
				want: "/api/v1/movies/mv_abc123",
			},
			{
				name: "the root",
				path: "/",
				want: "/",
			},
			{
				name: "the empty path, which a malformed request line can produce",
				path: "",
				want: "",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the string redactPath returns.
				t.Parallel()

				if got := redactPath(requestFor(tc.path)); got != tc.want {
					t.Errorf("redactPath(%q) = %q, want %q", tc.path, got, tc.want)
				}
			})
		}
	})

	t.Run("a panicking handler becomes a 500 in the contract's error shape", func(t *testing.T) {
		// Attributes checked: the status code, the decoded Error.Code and Details,
		// the absence of the panic value from the body, and the logged record.
		t.Parallel()

		// A panic that escaped net/http would kill that request's goroutine
		// without a response and without a record of which request caused it,
		// which is the worst of both.
		server, logged := testServer(t)
		const panicValue = "the index handle was nil"

		handler := server.recoverPanic(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(panicValue)
		}))

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil))

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("a panicking handler produced %d, want %d", rec.Code, http.StatusInternalServerError)
		}

		var body gen.Error
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decoding %q: %v", rec.Body.String(), err)
		}
		if got, want := body.Code, codeInternal; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// The detail stays in the log. A panic value is derived from the server's
		// internals and may name a path, an identifier or a query.
		if body.Details != nil {
			t.Errorf("Error.Details = %v, want nothing: an internal failure's detail belongs "+
				"in the log rather than in a response", *body.Details)
		}
		if strings.Contains(rec.Body.String(), panicValue) {
			t.Errorf("the response body carries the panic value: %s", rec.Body)
		}

		// It has to be recorded, or the request is lost entirely.
		record := logged.String()
		if !strings.Contains(record, panicValue) {
			t.Errorf("the log is %s, want it to carry the panic value", record)
		}
		if !strings.Contains(record, "/api/v1/movies") {
			t.Errorf("the log is %s, want it to name the request that panicked", record)
		}
	})

	t.Run("a deliberate abort is left alone", func(t *testing.T) {
		// Attributes checked: the value that propagates out of the middleware.
		t.Parallel()

		// http.ErrAbortHandler is net/http's documented way for a handler to give
		// up on a connection deliberately — a client that stopped reading a
		// stream, say. Recovering it would turn an intentional abort into an error
		// response on a connection the handler has already decided to drop, and
		// net/http would no longer suppress the log line it exists to suppress.
		server, _ := testServer(t)
		handler := server.recoverPanic(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}))

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			handler.ServeHTTP(httptest.NewRecorder(),
				httptest.NewRequest(http.MethodGet, "/stream/token", nil))
		}()

		err, isError := recovered.(error)
		if !isError || !errors.Is(err, http.ErrAbortHandler) {
			t.Errorf("recover() = %v, want http.ErrAbortHandler to have propagated", recovered)
		}
	})

	t.Run("the recorder reports what was written", func(t *testing.T) {
		// Attributes checked: recorder.status and recorder.bytes, the default
		// status, and what the wrapped writer received.
		t.Parallel()

		tests := []struct {
			name string
			// write is the handler's body, doing whatever a real one would.
			write func(w http.ResponseWriter)
			// wantStatus is what the recorder should have captured.
			wantStatus int
			// wantBytes is the body length it should have counted.
			wantBytes int64
			// wantBody is what should have reached the underlying writer.
			wantBody string
		}{
			{
				name:       "a handler that writes a body without a status",
				write:      func(w http.ResponseWriter) { w.Write([]byte(`{"status":"ok"}`)) },
				wantStatus: http.StatusOK,
				wantBytes:  15,
				wantBody:   `{"status":"ok"}`,
			},
			{
				name: "a handler that sets a status first",
				write: func(w http.ResponseWriter) {
					w.WriteHeader(http.StatusNotImplemented)
					w.Write([]byte(`{"code":"not_implemented"}`))
				},
				wantStatus: http.StatusNotImplemented,
				wantBytes:  26,
				wantBody:   `{"code":"not_implemented"}`,
			},
			{
				name:       "a handler that writes nothing at all",
				write:      func(http.ResponseWriter) {},
				wantStatus: http.StatusOK,
				wantBytes:  0,
			},
			{
				name: "a handler writing in several pieces, as a stream does",
				write: func(w http.ResponseWriter) {
					w.WriteHeader(http.StatusPartialContent)
					w.Write([]byte("first"))
					w.Write([]byte("second"))
				},
				wantStatus: http.StatusPartialContent,
				wantBytes:  11,
				wantBody:   "firstsecond",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				under := httptest.NewRecorder()
				// 200 is the default a handler that writes a body without calling
				// WriteHeader ends up sending, so the log has to report the same.
				rec := &recorder{ResponseWriter: under, status: http.StatusOK}

				tc.write(rec)

				if rec.status != tc.wantStatus {
					t.Errorf("recorder.status = %d, want %d", rec.status, tc.wantStatus)
				}
				if rec.bytes != tc.wantBytes {
					t.Errorf("recorder.bytes = %d, want %d", rec.bytes, tc.wantBytes)
				}
				if got := under.Body.String(); got != tc.wantBody {
					t.Errorf("the wrapped writer received %q, want %q", got, tc.wantBody)
				}
			})
		}
	})

	t.Run("the recorder does not hide the interfaces net/http looks for", func(t *testing.T) {
		t.Parallel()

		t.Run("Unwrap reaches the wrapped writer", func(t *testing.T) {
			// Attributes checked: the writer Unwrap returns.
			t.Parallel()

			// http.ResponseController finds everything this type does not implement
			// itself through Unwrap. The write deadline is set through the
			// controller and would fail without it.
			under := httptest.NewRecorder()
			rec := &recorder{ResponseWriter: under}
			if rec.Unwrap() != http.ResponseWriter(under) {
				t.Error("Unwrap() did not return the wrapped writer")
			}
		})

		t.Run("a flush reaches the wrapped writer", func(t *testing.T) {
			// Attributes checked: the number of flushes the wrapped writer saw.
			t.Parallel()

			under := &flushWriter{ResponseWriter: httptest.NewRecorder()}
			rec := &recorder{ResponseWriter: under}

			rec.Flush()
			if under.flushes != 1 {
				t.Errorf("the wrapped writer saw %d flushes, want 1 — a handler that streams "+
					"incrementally would not reach the client", under.flushes)
			}

			// A writer that cannot flush is not an error; the flush is simply
			// dropped rather than panicking on a failed type assertion.
			plain := &recorder{ResponseWriter: struct{ http.ResponseWriter }{httptest.NewRecorder()}}
			plain.Flush()
		})

		t.Run("ReadFrom keeps the wrapped writer's own copy path", func(t *testing.T) {
			// Attributes checked: that the wrapped writer's ReadFrom was used, the
			// bytes the recorder counted, and what was copied.
			t.Parallel()

			under := httptest.NewRecorder()
			readerFrom := &readerFromWriter{ResponseWriter: under}
			rec := &recorder{ResponseWriter: readerFrom}

			const payload = "the first megabyte of a film, notionally"
			n, err := rec.ReadFrom(strings.NewReader(payload))
			if err != nil {
				t.Fatalf("ReadFrom() = %v, want nil", err)
			}
			if !readerFrom.used {
				t.Error("ReadFrom fell back to a userspace copy even though the wrapped writer " +
					"offered its own; on this box those bytes already cross one gigabit link")
			}
			if n != int64(len(payload)) || rec.bytes != int64(len(payload)) {
				t.Errorf("ReadFrom copied %d bytes and counted %d, want %d for both",
					n, rec.bytes, len(payload))
			}
			if under.Body.String() != payload {
				t.Errorf("the wrapped writer received %q, want %q", under.Body, payload)
			}

			// A writer with no ReadFrom of its own still gets the bytes, through
			// io.Copy, and the count still has to be right.
			plainUnder := httptest.NewRecorder()
			plain := &recorder{ResponseWriter: struct{ http.ResponseWriter }{plainUnder}}
			if _, err := plain.ReadFrom(strings.NewReader(payload)); err != nil {
				t.Fatalf("the fallback ReadFrom() = %v, want nil", err)
			}
			if plain.bytes != int64(len(payload)) || plainUnder.Body.String() != payload {
				t.Errorf("the fallback copied %q and counted %d, want %q and %d",
					plainUnder.Body, plain.bytes, payload, len(payload))
			}
		})
	})

	t.Run("the write deadline applies to JSON routes and not to streaming", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name          string
			path          string
			wantDeadlines int
		}{
			{
				name:          "a metadata route is bounded",
				path:          "/api/v1/movies",
				wantDeadlines: 1,
			},
			{
				name:          "the health probe is bounded",
				path:          "/healthz",
				wantDeadlines: 1,
			},
			{
				// A deadline long enough for a feature film would leave the metadata
				// API open to a slow reader for the same duration. The streaming
				// handler sets its own rolling deadline as it copies instead.
				name:          "a streaming route is left to set its own",
				path:          "/stream/a-signed-token",
				wantDeadlines: 0,
			},
			{
				// The two policies key off the same predicate, and they have to
				// agree: a spelling one recognised and the other did not would
				// either log a credential or cut a stream off after thirty seconds.
				name:          "a doubled separator still names the streaming route",
				path:          "//stream/a-signed-token",
				wantDeadlines: 0,
			},
			{
				name:          "the route named without its trailing separator",
				path:          "/stream",
				wantDeadlines: 0,
			},
		}

		server, _ := testServer(t)
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the number of write deadlines set on the
				// response writer.
				t.Parallel()

				var served bool
				handler := server.writeDeadline(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					served = true
				}))

				w := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
				handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))

				if w.deadlines != tc.wantDeadlines {
					t.Errorf("%d write deadline(s) were set for %s, want %d",
						w.deadlines, tc.path, tc.wantDeadlines)
				}
				// Whatever the deadline did, the request is still served: a writer
				// that does not support deadlines must not cost a response.
				if !served {
					t.Error("the request did not reach the handler")
				}
			})
		}
	})

	t.Run("every route pattern is classified as the contract requires", func(t *testing.T) {
		// Attributes checked: the requirement requirementFor returns for each of
		// eleven patterns, covering all three classes and both spellings the mux
		// reports.
		t.Parallel()

		// Asserted from inside the package because requirementFor is unexported and
		// because the interesting cases are patterns no route is registered at —
		// which is exactly the point. Driving requests through the handler, as
		// auth_test.go does, can only reach the routes that exist today; this reaches
		// the ones somebody adds later.
		tests := []struct {
			name    string
			pattern string
			want    requirement
		}{
			{
				name:    "an administration route",
				pattern: "GET /api/v1/admin/devices",
				want:    requireAdmin,
			},
			{
				// The one that used to fall through. A substring test for
				// "/api/v1/admin/" does not match a route registered at the bare
				// prefix, so an index or summary operation added there would have been
				// reachable by any paired device.
				name:    "a route at the bare administration prefix",
				pattern: "GET /api/v1/admin",
				want:    requireAdmin,
			},
			{
				// The mux reports a bare path rather than "METHOD /path" when it
				// answers a non-canonical request, so both spellings have to reduce to
				// the same requirement.
				name:    "an administration route reported without its method",
				pattern: "/api/v1/admin/scan",
				want:    requireAdmin,
			},
			{
				// A prefix test that forgot the separator would call this one
				// administration and hand it to nobody.
				name:    "a route that merely starts like the administration prefix",
				pattern: "GET /api/v1/administrivia",
				want:    requireDevice,
			},
			{
				name:    "a library route",
				pattern: "GET /api/v1/movies",
				want:    requireDevice,
			},
			{
				name:    "an operation nobody has classified yet",
				pattern: "POST /api/v1/something-new",
				want:    requireDevice,
			},
			{
				name:    "the health probe",
				pattern: "GET /healthz",
				want:    requireNone,
			},
			{
				name:    "the stream route, which carries its own credential",
				pattern: "GET /stream/{token}",
				want:    requireNone,
			},
			{
				name:    "the pairing route a device reaches with no token",
				pattern: "POST /api/v1/pairing",
				want:    requireNone,
			},
			{
				name:    "the fallback that answers a path matching no route",
				pattern: "/",
				want:    requireNone,
			},
			{
				name:    "nothing matched at all",
				pattern: "",
				want:    requireNone,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				if got := requirementFor(tc.pattern); got != tc.want {
					t.Errorf("requirementFor(%q) = %d, want %d — the default is to demand a "+
						"credential, and an operation classified below what it needs is reachable "+
						"by whoever holds the weaker one", tc.pattern, got, tc.want)
				}
			})
		}
	})
}
