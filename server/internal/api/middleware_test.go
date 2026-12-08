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
//  1. a streaming, image or subtitle path is redacted and every other path is
//     not — checks: the string redactPath returns for each path, including the
//     prefix boundaries of all three routes
//  2. a panicking handler becomes a 500 in the contract's error shape — checks:
//     the status code, the decoded Error.Code, that neither the panic value nor
//     a stack trace reaches the body, and the logged record, which names the
//     panic value's type and withholds its text
//  3. a deliberate abort is left alone — checks, for the bare sentinel and for
//     one wrapped with fmt.Errorf: that the value propagating out is identical
//     to http.ErrAbortHandler rather than converted into a response or re-raised
//     as the wrapper, and that the log records neither a panic nor the
//     wrapper's text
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
//  8. a panic after the response has begun drops the connection rather than
//     appending a second one — checks: the value that propagates out, the status
//     and body the client had already been sent, and the logged record, which
//     withholds the panic value's text
//  9. a panic before the response has begun is still answered through the whole
//     chain — checks: that nothing propagated, the status code, the decoded
//     Error.Code, and both of the records the request leaves
//  10. a writer that will not take a deadline is reported once and served anyway
//     — checks, per writer: whether a record was written, what it names, and that
//     the request still reached the handler
//  11. a percent-encoded route literal is redacted as its plain spelling is —
//     checks: the string redactPath returns for encoded literals of the stream,
//     image and subtitle routes,
//     and — for escaped separators and parent segments that keep a path off
//     them while its decoded form still names one — that the segments the
//     router matched are kept and the rest withheld
//  12. an encoded stream literal is redacted and left unbounded through the
//     whole chain — checks: the write deadlines set and the logged path, for the
//     plain and the encoded spelling
//  13. the stream, image and subtitle classifiers agree with the mux they sit in
//     front of — checks, per target and method: that a request routed to any of
//     the three handlers is classified as that route, and that one classified as
//     it routes there or to the fallback; FuzzPathClassifiers holds the same
//     rule for targets the corpus does not name. The subtitle route is
//     classified by what redactPath renders rather than by a predicate of its
//     own, so the rule is stated about the log line itself
//  14. a recovered panic is logged by its type unless it is a runtime error —
//     checks, per panic value (a string and an *fs.PathError naming a mount
//     path, and a real out-of-range index): the text the record carries and the
//     path and token substrings it must not
//
// TestLoggablePanic pins the exact string recoverPanic logs for each kind of
// panic value; its scenarios are listed on the test itself.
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
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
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
func testServer(t testing.TB) (*Server, *bytes.Buffer) {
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
		Logger:       logger,
		DB:           db,
		Scanner:      idleScanner{},
		Streamer:     stream,
		Auth:         credentials,
		ThumbnailDir: t.TempDir(),
		SubtitleDir:  t.TempDir(),
		// The Host httptest.NewRequest writes, which public DNS can resolve and
		// the host check would otherwise refuse before any middleware here ran.
		AllowedHosts: []string{"example.com"},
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

// refusingDeadlineWriter is a ResponseWriter whose SetWriteDeadline fails with
// whatever a scenario puts in it.
//
// Separate from deadlineWriter above, which accepts every deadline: the
// middleware's two failure branches turn on which error came back, and a single
// writer that could do both would need a mode flag read at every call site.
type refusingDeadlineWriter struct {
	// ResponseWriter is the recorder the response is actually written to.
	http.ResponseWriter
	// err is what SetWriteDeadline refuses with.
	err error
}

// SetWriteDeadline refuses with the configured error.
func (w *refusingDeadlineWriter) SetWriteDeadline(time.Time) error { return w.err }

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

// redactedSubtitleLiteral is the contract's spelling of the subtitle route,
// which is what a getSubtitle request's path must be logged as.
//
// Spelled out here rather than taken from the package's own constant, so that
// the rule is stated against the contract and not agreed with whatever the
// middleware happens to declare.
const redactedSubtitleLiteral = "/api/v1/subtitles/{id}"

// isRedactedAsSubtitle reports whether redactPath logs req as the subtitle
// route. It is the subtitle route's classifier for checkClassifiersAgree: the
// property that matters is the log line, so it is asked of that directly.
func isRedactedAsSubtitle(req *http.Request) bool {
	return redactPath(req) == redactedSubtitleLiteral
}

// redactedImageLiteral is the contract's spelling of the image route, spelled
// out for the reason redactedSubtitleLiteral is.
const redactedImageLiteral = "/api/v1/images/{id}"

// isRedactedAsImage reports whether redactPath logs req as the image route. It
// is the image route's classifier for checkClassifiersAgree, asked of the log
// line as isRedactedAsSubtitle is.
func isRedactedAsImage(req *http.Request) bool {
	return redactPath(req) == redactedImageLiteral
}

// checkClassifiersAgree fails t when isStreamPath, the image redaction or the
// subtitle redaction disagrees with the route mux picks for req.
//
// The rule is an implication in each direction rather than an equality, on
// purpose. A request the mux sends to the stream, image or subtitle handler
// must be classified as that route, or its credential or id is logged. A request classified
// as one must be routed there, to the "/" fallback, or to a redirect — which
// reports "" for a cleaned path no route claims — because over-redacting a
// 404 or a redirect costs nothing: neither writes more than a few bytes.
//
// The patterns are spelled out rather than taken from openPatterns, so a
// change to the registered routes shows up here instead of being agreed with.
func checkClassifiersAgree(t testing.TB, mux *http.ServeMux, req *http.Request) {
	t.Helper()

	const (
		streamPattern   = "GET /stream/{token}"
		imagePattern    = "GET /api/v1/images/{id}"
		subtitlePattern = "GET /api/v1/subtitles/{id}"
	)
	fallback := map[string]bool{"/": true, "": true}

	_, pattern := mux.Handler(req)
	for _, route := range []struct {
		pattern  string
		classify func(*http.Request) bool
	}{
		{pattern: streamPattern, classify: isStreamPath},
		{pattern: imagePattern, classify: isRedactedAsImage},
		{pattern: subtitlePattern, classify: isRedactedAsSubtitle},
	} {
		classified := route.classify(req)
		if pattern == route.pattern && !classified {
			t.Errorf("%s %s routes to %q but is not classified as that route",
				req.Method, req.URL.EscapedPath(), pattern)
		}
		if classified && pattern != route.pattern && !fallback[pattern] {
			t.Errorf("%s %s is classified as %q but routes to %q",
				req.Method, req.URL.EscapedPath(), route.pattern, pattern)
		}
	}
}

// FuzzPathClassifiers holds isStreamPath and the image and subtitle
// redactions to the server's own routing table for request targets nobody
// thought to list.
//
// #353 was exactly a spelling nobody had listed, so the mux is the oracle and
// checkClassifiersAgree the property. A target the server would refuse to
// parse never reaches either, so it is skipped rather than reported.
func FuzzPathClassifiers(f *testing.F) {
	for _, seed := range []string{
		"/stream/a-signed-token",
		"/%73tream/a-signed-token",
		"//stream/a-signed-token",
		"/stream%2Fa-signed-token",
		"/%2E%2E/stream/a-signed-token",
		"/api/v1/images/im_abc123",
		"/api/v1/image%73/im_abc123",
		"/api%2Fv1/images/im_abc123",
		"/api/v1/series/%2E%2E%2F%2E%2E%2F%2E%2E%2Fstream%2Fx",
		"/api/v1/subtitles/sb_abc123",
		"/api/v1/%73ubtitles/sb_abc123",
		"/api/v1/subtitles%2Fsb_abc123",
	} {
		f.Add(seed)
	}

	server, _ := testServer(f)
	mux := server.routes()
	f.Fuzz(func(t *testing.T, target string) {
		if !strings.HasPrefix(target, "/") {
			t.Skip("a request line's target starts with a separator")
		}
		u, err := url.ParseRequestURI(target)
		if err != nil {
			t.Skip("net/http refuses this target before any handler runs")
		}
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			checkClassifiersAgree(t, mux, &http.Request{
				Method: method, URL: u, Host: "mediaserver.local", RequestURI: target,
			})
		}
	})
}

// TestMiddleware checks the four unexported pieces of the request chain. See
// the file header for why this test is in-package.
func TestMiddleware(t *testing.T) {
	t.Parallel()

	t.Run("a streaming, image or subtitle path is redacted and every other path is not", func(t *testing.T) {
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
				// Unlike an ordinary identifier, an image id is redacted: ADR 0010
				// makes it getImage's whole authentication, and a credential that
				// never expires is a stronger reason to keep it out of the log,
				// not a weaker one.
				name: "an image id collapses to the contract's spelling",
				path: "/api/v1/images/im_abc123",
				want: redactedImagePath,
			},
			{
				name: "a doubled separator before the image route",
				path: "//api/v1/images/im_abc123",
				want: redactedImagePath,
			},
			{
				name: "the image route named without its trailing separator",
				path: "/api/v1/images",
				want: redactedImagePath,
			},
			{
				name: "a path that merely starts with the same letters as the image route",
				path: "/api/v1/imagestore/im_abc123",
				want: "/api/v1/imagestore/im_abc123",
			},
			{
				// A subtitle id is redacted as an image id is (ADR 0019): it names a
				// file cut from the household's library by its bytes, and a log is
				// not where a list of those belongs.
				name: "a subtitle id collapses to the contract's spelling",
				path: "/api/v1/subtitles/sb_abc123",
				want: redactedSubtitleLiteral,
			},
			{
				name: "a doubled separator before the subtitle route",
				path: "//api/v1/subtitles/sb_abc123",
				want: redactedSubtitleLiteral,
			},
			{
				name: "a current-directory segment before the subtitle route",
				path: "/./api/v1/subtitles/sb_abc123",
				want: redactedSubtitleLiteral,
			},
			{
				name: "a parent segment that resolves onto the subtitle route",
				path: "/media/../api/v1/subtitles/sb_abc123",
				want: redactedSubtitleLiteral,
			},
			{
				name: "the subtitle route named without its trailing separator",
				path: "/api/v1/subtitles",
				want: redactedSubtitleLiteral,
			},
			{
				name: "a path that merely starts with the same letters as the subtitle route",
				path: "/api/v1/subtitlestore/sb_abc123",
				want: "/api/v1/subtitlestore/sb_abc123",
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

	t.Run("a percent-encoded route literal is redacted as its plain spelling is", func(t *testing.T) {
		t.Parallel()

		// ServeMux splits the escaped path on its literal separators and
		// unescapes each segment before matching it, so /%73tream/TOKEN is the
		// streaming route (#353). An escaped separator is the opposite case: it
		// stays inside its segment, so /stream%2FTOKEN is one segment named
		// "stream/TOKEN" and reaches the fallback. Each request is parsed rather
		// than assigned, because the escaped form is the whole subject here and
		// requestFor's Path-only URL has none.
		tests := []struct {
			name   string
			target string
			want   string
		}{
			{
				name:   "one encoded letter in the stream literal",
				target: "/%73tream/a-signed-token",
				want:   redactedStreamPath,
			},
			{
				name:   "the whole stream literal encoded",
				target: "/%73%74%72%65%61%6D/a-signed-token",
				want:   redactedStreamPath,
			},
			{
				name:   "an encoded literal behind a doubled separator",
				target: "//%73tream/a-signed-token",
				want:   redactedStreamPath,
			},
			{
				name:   "the encoded stream literal on its own",
				target: "/%73tream",
				want:   redactedStreamPath,
			},
			{
				name:   "one encoded letter in the image literal",
				target: "/api/v1/image%73/im_abc123",
				want:   redactedImagePath,
			},
			{
				name:   "an encoded letter in the first segment of the image route",
				target: "/%61pi/v1/images/im_abc123",
				want:   redactedImagePath,
			},
			{
				name:   "an encoded middle segment of the image route",
				target: "/api/%76%31/images/im_abc123",
				want:   redactedImagePath,
			},
			{
				// One segment, "stream/a-signed-token", which no route names: the
				// fallback answers it. It is not playback, but its decoded path
				// still spells a token out, so everything from the segment where
				// the two readings part is withheld.
				name:   "an escaped separator keeps the stream literal and token one segment",
				target: "/stream%2Fa-signed-token",
				want:   "/" + redactedTail,
			},
			{
				name:   "an escaped separator keeps the image route's first two segments one",
				target: "/api%2Fv1/images/im_abc123",
				want:   "/" + redactedTail,
			},
			{
				name:   "an escaped separator after the image literal",
				target: "/api/v1/images%2Fim_abc123",
				want:   "/api/v1/" + redactedTail,
			},
			{
				name:   "one encoded letter in the subtitle literal",
				target: "/api/v1/%73ubtitles/sb_abc123",
				want:   redactedSubtitleLiteral,
			},
			{
				name:   "an encoded letter in the first segment of the subtitle route",
				target: "/%61pi/v1/subtitles/sb_abc123",
				want:   redactedSubtitleLiteral,
			},
			{
				name:   "an encoded literal behind a doubled separator on the subtitle route",
				target: "//api/v1/%73ubtitles/sb_abc123",
				want:   redactedSubtitleLiteral,
			},
			{
				name:   "an escaped separator keeps the subtitle route's first two segments one",
				target: "/api%2Fv1/subtitles/sb_abc123",
				want:   "/" + redactedTail,
			},
			{
				name:   "an escaped separator after the subtitle literal",
				target: "/api/v1/subtitles%2Fsb_abc123",
				want:   "/api/v1/" + redactedTail,
			},
			{
				// As for the stream route: an escaped parent is a segment named
				// "..", so the router never reaches getSubtitle, while the decoded
				// path cleans onto it.
				name:   "an escaped parent segment before the subtitle route is a segment, not a step up",
				target: "/%2E%2E/api/v1/subtitles/sb_abc123",
				want:   "/" + redactedTail,
			},
			{
				// The mux does not collapse an escaped parent segment, so this is a
				// segment named ".." and the route behind it is never reached.
				name:   "an escaped parent segment is a segment, not a step up",
				target: "/%2E%2E/stream/a-signed-token",
				want:   "/" + redactedTail,
			},
			{
				// GetSeries answers this, so it must not be filed as playback; the
				// segments the router really matched are kept, so the line still
				// says which route was probed.
				name:   "a metadata probe whose decoded path names the stream keeps its own route",
				target: "/api/v1/series/%2E%2E%2F%2E%2E%2F%2E%2E%2Fstream%2Fx",
				want:   "/api/v1/series/" + redactedTail,
			},
			{
				name:   "an escaped separator elsewhere is logged as it is",
				target: "/api/v1/movies/mv%2Fabc123",
				want:   "/api/v1/movies/mv/abc123",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the string redactPath returns.
				t.Parallel()

				req := httptest.NewRequest(http.MethodGet, tc.target, nil)
				if got := redactPath(req); got != tc.want {
					t.Errorf("redactPath(%q) = %q, want %q", tc.target, got, tc.want)
				}
			})
		}
	})

	t.Run("an encoded stream literal is redacted and left unbounded through the whole chain", func(t *testing.T) {
		// Attributes checked: the number of write deadlines set on the writer, and
		// the path the request log recorded together with the absence of the
		// token from it — once for the plain spelling as a control, and once for
		// the encoded one.
		t.Parallel()

		// The two policies keyed off isStreamPath have to agree with each other
		// and with routing, and this is the one place both are visible for the
		// same request. The streamer has no signing key, so it refuses the token;
		// the plain spelling shows what that refusal costs in deadlines, and the
		// encoded spelling must cost the same.
		for _, target := range []string{"/stream/not-a-signed-token", "/%73tream/not-a-signed-token"} {
			server, logged := testServer(t)
			w := &deadlineWriter{ResponseWriter: httptest.NewRecorder()}
			server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))

			if w.deadlines != 0 {
				t.Errorf("%s: %d write deadline(s) were set, want none on the streaming route",
					target, w.deadlines)
			}
			record := logged.String()
			if strings.Contains(record, "not-a-signed-token") {
				t.Errorf("%s: the request log carries the token: %s", target, record)
			}
			if !strings.Contains(record, `"path":"/stream/{token}"`) {
				t.Errorf("%s: the request log is %s, want the path logged as playback", target, record)
			}
		}
	})

	t.Run("the stream, image and subtitle classifiers agree with the mux they sit in front of", func(t *testing.T) {
		// Attributes checked, per target and method: that a request the mux
		// routes to the streaming or image handler is classified as such, and
		// that a request classified as one is routed there, to the fallback, or
		// nowhere.
		t.Parallel()

		// The classifiers parse the path a second time, which is only safe for as
		// long as that parse cannot disagree with the one that routes. This holds
		// them to the server's own routing table rather than to a description of
		// it. The patterns are spelled out rather than taken from openPatterns, so
		// a change to the registered routes shows up here instead of being agreed
		// with.
		//
		// checkClassifiersAgree holds the rule itself; this is the corpus of
		// spellings worth naming, and FuzzPathClassifiers looks for the rest.
		targets := []string{
			"/stream/a-signed-token",
			"//stream/a-signed-token",
			"/./stream/a-signed-token",
			"/media/../stream/a-signed-token",
			"/%73tream/a-signed-token",
			"/%73%74%72%65%61%6D/a-signed-token",
			"/stream%2Fa-signed-token",
			"/%2E%2E/stream/a-signed-token",
			"/stream/%2F",
			"/stream/a/b",
			"/STREAM/a-signed-token",
			"/streams/a-signed-token",
			"/api/v1/series/%2E%2E%2F%2E%2E%2F%2E%2E%2Fstream%2Fx",
			"/api/v1/images/im_abc123",
			"//api/v1/images/im_abc123",
			"/./api/v1/images/im_abc123",
			"/media/../api/v1/images/im_abc123",
			"/api/v1/image%73/im_abc123",
			"/%61pi/v1/images/im_abc123",
			"/api%2Fv1/images/im_abc123",
			"/api/v1/imagestore/im_abc123",
			"/api/v1/subtitles/sb_abc123",
			"//api/v1/subtitles/sb_abc123",
			"/./api/v1/subtitles/sb_abc123",
			"/media/../api/v1/subtitles/sb_abc123",
			"/api/v1/%73ubtitles/sb_abc123",
			"/%61pi/v1/subtitles/sb_abc123",
			"/api%2Fv1/subtitles/sb_abc123",
			"/api/v1/subtitles%2Fsb_abc123",
			"/api/v1/subtitlestore/sb_abc123",
			"/api/v1/movies/mv_abc123",
		}

		server, _ := testServer(t)
		mux := server.routes()
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			for _, target := range targets {
				checkClassifiersAgree(t, mux, httptest.NewRequest(method, target, nil))
			}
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

		// It has to be recorded, or the request is lost entirely — but as the
		// panic value's type, not its text, which may quote a path or a token.
		record := logged.String()
		if !strings.Contains(record, "value of type string withheld") {
			t.Errorf("the log is %s, want it to record the panic as %q", record,
				"value of type string withheld")
		}
		if strings.Contains(record, panicValue) {
			t.Errorf("the log carries the raw panic value %q: %s", panicValue, record)
		}
		if !strings.Contains(record, "/api/v1/movies") {
			t.Errorf("the log is %s, want it to name the request that panicked", record)
		}
	})

	t.Run("a deliberate abort is left alone", func(t *testing.T) {
		// Attributes checked, per panic value: the value that propagates out of
		// the middleware, compared by identity with http.ErrAbortHandler, and the
		// logged record, which must say nothing about the abort.
		t.Parallel()

		// http.ErrAbortHandler is net/http's documented way for a handler to give
		// up on a connection deliberately — a client that stopped reading a
		// stream, say. Recovering it would turn an intentional abort into an error
		// response on a connection the handler has already decided to drop, and
		// net/http would no longer suppress the log line it exists to suppress.
		tests := []struct {
			// name describes the panic value the handler raises.
			name string
			// panicValue is what the handler panics with.
			panicValue error
		}{
			{name: "the bare sentinel", panicValue: http.ErrAbortHandler},
			{
				name:       "a wrapped sentinel",
				panicValue: fmt.Errorf("client went away: %w", http.ErrAbortHandler),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				server, logged := testServer(t)
				handler := server.recoverPanic(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					panic(tc.panicValue)
				}))

				var recovered any
				func() {
					defer func() { recovered = recover() }()
					handler.ServeHTTP(httptest.NewRecorder(),
						httptest.NewRequest(http.MethodGet, "/stream/token", nil))
				}()

				// Identity, not errors.Is: net/http suppresses its own panic log
				// line only for a value equal to http.ErrAbortHandler and prints
				// anything else — a wrapper included — with %v to its ErrorLog.
				// errors.Is would accept a re-raised wrapper and miss exactly that.
				if recovered != any(http.ErrAbortHandler) {
					t.Errorf("recover() = %#v, want the bare http.ErrAbortHandler to have propagated "+
						"so net/http drops the connection without logging it", recovered)
				}

				// A deliberate abort is not a failure, so recoverPanic records
				// nothing for it — least of all a wrapper's text, which is free
				// text from whoever panicked.
				record := logged.String()
				if strings.Contains(record, "handler panicked") {
					t.Errorf("the log records the abort as a panic: %s", record)
				}
				if strings.Contains(record, "client went away") {
					t.Errorf("the log carries the wrapper's text: %s", record)
				}
			})
		}
	})

	t.Run("a panic after the response has begun drops the connection rather than appending a second one", func(t *testing.T) {
		// Attributes checked: the value that propagates out of the chain, the
		// status and body the client had already been sent, that no error document
		// was appended, and the logged record.
		t.Parallel()

		// The chain is built as Handler builds it — logRequest around recoverPanic
		// — rather than recoverPanic alone, and that is the whole setup. The
		// recorder recovery inspects is the one logRequest creates; handed a plain
		// writer instead, the type assertion fails and the branch under test is
		// unreachable by construction. So the two middlewares have to be composed
		// for this to mean anything.
		//
		// The condition it is testing is a real one as soon as a handler streams:
		// the status line for the partial response has already gone out, so
		// WriteHeader(500) on top of it produces a corrupt body and a
		// "superfluous WriteHeader" line, and the client is left parsing a range
		// of video with an error document glued to the end of it. Re-panicking is
		// how net/http is told to drop the connection instead, which is the only
		// honest outcome left.
		server, logged := testServer(t)
		const (
			panicValue = "the file handle was closed underneath the copy"
			partial    = "the first megabyte of a film, notionally"
		)

		handler := server.logRequest(server.recoverPanic(
			http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusPartialContent)
				if _, err := w.Write([]byte(partial)); err != nil {
					t.Errorf("writing the partial response: %v", err)
				}
				panic(panicValue)
			})))

		under := httptest.NewRecorder()
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			handler.ServeHTTP(under, httptest.NewRequest(http.MethodGet, "/stream/a-signed-token", nil))
		}()

		// The sentinel rather than the original value: net/http drops the
		// connection for either, but prints any value other than
		// http.ErrAbortHandler to its ErrorLog with %v — the add-on log — which
		// would put back the text loggablePanic just withheld.
		if err, isError := recovered.(error); !isError || err != http.ErrAbortHandler {
			t.Fatalf("recover() = %v, want http.ErrAbortHandler to have propagated so net/http "+
				"drops the connection without printing the panic value", recovered)
		}
		if under.Code != http.StatusPartialContent {
			t.Errorf("the client was sent %d, want %d — the status line had already gone out and "+
				"nothing may replace it", under.Code, http.StatusPartialContent)
		}
		if got := under.Body.String(); got != partial {
			t.Errorf("the client was sent %q, want exactly the bytes the handler wrote (%q) — an "+
				"error document appended to a partial body is a response no client can parse",
				got, partial)
		}
		if strings.Contains(under.Body.String(), codeInternal) {
			t.Errorf("the body carries an error document as well as the partial response: %s",
				under.Body)
		}

		// Dropping the connection is not a reason to drop the record: this is the
		// only trace the request leaves anywhere.
		record := logged.String()
		if !strings.Contains(record, "handler panicked") {
			t.Errorf("the log is %s, want it to record the panic", record)
		}
		if !strings.Contains(record, "value of type string withheld") {
			t.Errorf("the log is %s, want it to record the panic as %q", record,
				"value of type string withheld")
		}
		if strings.Contains(record, panicValue) {
			t.Errorf("the log carries the raw panic value %q: %s", panicValue, record)
		}
		// The path is a streaming one, so what reaches the log is the contract's
		// spelling rather than the signed token the request carried.
		if !strings.Contains(record, redactedStreamPath) {
			t.Errorf("the log is %s, want it to name the route as %q", record, redactedStreamPath)
		}
		if strings.Contains(record, "a-signed-token") {
			t.Errorf("the log carries the stream token: %s", record)
		}
	})

	t.Run("a panic before the response has begun is still answered through the whole chain", func(t *testing.T) {
		// Attributes checked: that nothing propagated out, the status code, the
		// decoded Error.Code, and that the request was logged as well as the panic.
		t.Parallel()

		// The other half of the pair above, and the reason it is asserted through
		// the composed chain rather than left to scenario 2. Scenario 2 hands
		// recoverPanic a plain httptest recorder, so the writer is not a *recorder*
		// at all and recovery reaches the 500 by failing a type assertion. Here the
		// recorder is present and reports that nothing has been written, which is
		// the case every JSON handler would actually produce — a panic while
		// querying the index, before a byte has gone out. The two arrive at the
		// same answer by different routes, and only this one says the recorder's
		// own bookkeeping is what admits it.
		server, logged := testServer(t)
		const panicValue = "the index handle was nil"

		handler := server.logRequest(server.recoverPanic(
			http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				panic(panicValue)
			})))

		under := httptest.NewRecorder()
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			handler.ServeHTTP(under, httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil))
		}()

		if recovered != nil {
			t.Fatalf("recover() = %v, want nothing to have propagated — no byte had gone out, so "+
				"the response could still be replaced with an honest one", recovered)
		}
		if under.Code != http.StatusInternalServerError {
			t.Fatalf("a panic before any write produced %d, want %d (body: %s)",
				under.Code, http.StatusInternalServerError, under.Body)
		}
		var body gen.Error
		if err := json.Unmarshal(under.Body.Bytes(), &body); err != nil {
			t.Fatalf("decoding %q: %v", under.Body.String(), err)
		}
		if got, want := body.Code, codeInternal; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}

		// Two records, not one: the panic says what went wrong and the deferred
		// request line says what was asked for, and neither is much use alone.
		record := logged.String()
		if !strings.Contains(record, "handler panicked") {
			t.Errorf("the log is %s, want it to record the panic", record)
		}
		if !strings.Contains(record, `"status":500`) {
			t.Errorf("the log is %s, want the deferred request line to report the 500 the caller "+
				"was actually sent", record)
		}
	})

	t.Run("a recovered panic is logged by its type unless it is a runtime error", func(t *testing.T) {
		// Attributes checked, per panic value: that the log records the panic,
		// the text it must carry in place of the value, and the sensitive
		// substrings it must not carry.
		t.Parallel()

		// A panic value is whatever the handler had in hand, and a handler's
		// hands hold mount paths and tokens. Only a runtime.Error is known to be
		// built by the runtime from fixed text plus numbers, so only its message
		// is worth the risk of logging; anything else is named by type alone.
		tests := []struct {
			// name is the subtest's name.
			name string
			// panicWith is the handler's body, which panics.
			panicWith func()
			// want is a substring the panic record must contain.
			want string
			// forbidden are substrings the whole log must not contain.
			forbidden []string
		}{
			{
				name:      "a string naming a mount path and a token",
				panicWith: func() { panic("open /media/films/Secret.mkv: token abc.def") },
				want:      "value of type string withheld",
				forbidden: []string{"/media/films/Secret.mkv", "abc.def"},
			},
			{
				name: "an *fs.PathError naming a mount path",
				panicWith: func() {
					panic(&fs.PathError{Op: "open", Path: "/media/films/Secret.mkv", Err: fs.ErrNotExist})
				},
				want:      "value of type *fs.PathError withheld",
				forbidden: []string{"/media/films/Secret.mkv"},
			},
			{
				name: "a genuine runtime panic keeps the runtime's message",
				panicWith: func() {
					values := []int{1}
					index := len(values) + 2
					_ = values[index]
				},
				want: "index out of range",
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				t.Parallel()

				server, logged := testServer(t)
				handler := server.recoverPanic(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					test.panicWith()
				}))
				handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil))

				record := logged.String()
				if !strings.Contains(record, "handler panicked") {
					t.Errorf("the log is %s, want it to record the panic", record)
				}
				if !strings.Contains(record, test.want) {
					t.Errorf("the log is %s, want it to carry %q", record, test.want)
				}
				for _, secret := range test.forbidden {
					if strings.Contains(record, secret) {
						t.Errorf("the log carries %q from the panic value: %s", secret, record)
					}
				}
			})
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
				write:      func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"status":"ok"}`)) },
				wantStatus: http.StatusOK,
				wantBytes:  15,
				wantBody:   `{"status":"ok"}`,
			},
			{
				name: "a handler that sets a status first",
				write: func(w http.ResponseWriter) {
					w.WriteHeader(http.StatusNotImplemented)
					_, _ = w.Write([]byte(`{"code":"not_implemented"}`))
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
					_, _ = w.Write([]byte("first"))
					_, _ = w.Write([]byte("second"))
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
			{
				// ServeMux unescapes each literal segment before matching it, so
				// this reaches the streaming handler; a thirty-second bound on it
				// would cut the film off (#353).
				name:          "an encoded letter in the stream literal still names the streaming route",
				path:          "/%73tream/a-signed-token",
				wantDeadlines: 0,
			},
			{
				name:          "the encoded stream literal on its own",
				path:          "/%73tream",
				wantDeadlines: 0,
			},
			{
				// An image is small enough for the JSON bound, encoded or not.
				name:          "an encoded image route is still bounded",
				path:          "/api/v1/image%73/im_abc123",
				wantDeadlines: 1,
			},
			{
				// The escaped separators keep this one segment under /api/v1/series/,
				// which is where the mux sends it, so it is bounded like any other
				// metadata request however its decoded form reads.
				name:          "an escaped path whose decoded form names the stream is still bounded",
				path:          "/api/v1/series/%2E%2E%2F%2E%2E%2F%2E%2E%2Fstream%2Fx",
				wantDeadlines: 1,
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

	t.Run("a writer that will not take a deadline is reported once and served anyway", func(t *testing.T) {
		t.Parallel()

		// The two ways this fails are worth telling apart, which is why the
		// middleware does. A writer that supports no deadlines at all is the
		// ordinary case under httptest and is nothing to say anything about; a
		// writer that supports them and refused is either a connection already in
		// trouble or — the reason the branch is not a silent one — a future
		// middleware wrapping the writer without an Unwrap method, which would
		// disable the deadline on every request rather than on this one, and would
		// otherwise leave no trace anywhere.
		tests := []struct {
			name string
			// writer wraps a recorder in whatever this case needs.
			writer func(http.ResponseWriter) http.ResponseWriter
			// wantRecord is the message the log should carry, or empty for a case
			// that must say nothing at all.
			wantRecord string
		}{
			{
				name: "a writer that takes the deadline says nothing",
				writer: func(w http.ResponseWriter) http.ResponseWriter {
					return &deadlineWriter{ResponseWriter: w}
				},
			},
			{
				name: "a writer that supports no deadlines is the ordinary case and says nothing",
				// No wrapper: httptest's recorder implements no deadline method and
				// offers no Unwrap, which is exactly what the controller reports as
				// unsupported.
				writer: func(w http.ResponseWriter) http.ResponseWriter { return w },
			},
			{
				name: "a writer that supports deadlines and refused one is recorded",
				writer: func(w http.ResponseWriter) http.ResponseWriter {
					return &refusingDeadlineWriter{
						ResponseWriter: w,
						err:            errors.New("use of closed network connection"),
					}
				},
				wantRecord: "could not set a write deadline",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: whether a record was written, the message and
				// path it names, and that the handler still ran.
				t.Parallel()

				server, logged := testServer(t)
				var served bool
				handler := server.writeDeadline(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					served = true
				}))

				handler.ServeHTTP(tc.writer(httptest.NewRecorder()),
					httptest.NewRequest(http.MethodGet, "/api/v1/movies", nil))

				record := logged.String()
				switch {
				case tc.wantRecord == "" && strings.Contains(record, "could not set a write deadline"):
					t.Errorf("the log is %s, want nothing said — a writer that never offered "+
						"deadlines is every httptest request and every future one, and a warning "+
						"per request is a warning nobody reads", record)
				case tc.wantRecord != "" && !strings.Contains(record, tc.wantRecord):
					t.Errorf("the log is %s, want it to carry %q", record, tc.wantRecord)
				}
				if tc.wantRecord != "" && !strings.Contains(record, "/api/v1/movies") {
					t.Errorf("the log is %s, want it to name the request the deadline was refused on",
						record)
				}
				// The bound is a bound and not a precondition: a writer that would
				// not take one still gets its response.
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

// secretStringer is a panic value whose String method would quote a mount
// path, standing in for any type that renders itself with what it holds.
type secretStringer struct{}

// String returns a mount path, which loggablePanic must never ask for.
func (secretStringer) String() string { return "/media/films/Secret.mkv" }

// captureRuntimeError provokes a real out-of-range index and returns the
// runtime.Error the runtime panicked with, so the case under test is the
// runtime's own value rather than a hand-built imitation of one.
func captureRuntimeError(t *testing.T) runtime.Error {
	t.Helper()

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		values := []int{1}
		index := len(values) + 2
		_ = values[index]
	}()

	err, ok := recovered.(runtime.Error)
	if !ok {
		t.Fatalf("indexing out of range panicked with %T (%v), want a runtime.Error", recovered, recovered)
	}
	return err
}

// TestLoggablePanic pins what recoverPanic may write to the log for each kind of
// panic value.
//
// Scenarios:
//  1. a value of any type but runtime.Error is withheld and named by its type —
//     checks: the exact string returned for a string, a plain error, an
//     *fs.PathError, a fmt.Stringer and an int
//  2. a runtime.Error keeps its message — checks: the exact string returned
//  3. a runtime.Error wrapped by fmt.Errorf is withheld — checks: the exact
//     string returned, which names the wrapper's type, so the match is a type
//     assertion that fails closed rather than errors.As
func TestLoggablePanic(t *testing.T) {
	t.Parallel()

	runtimeErr := captureRuntimeError(t)

	tests := []struct {
		// name is the subtest's name.
		name string
		// recovered is the value a handler panicked with.
		recovered any
		// want is the exact string loggablePanic must return for it.
		want string
	}{
		{
			name:      "a string is withheld",
			recovered: "open /media/films/Secret.mkv: token abc.def",
			want:      "value of type string withheld",
		},
		{
			name:      "a plain error is withheld",
			recovered: errors.New("open /media/films/Secret.mkv: permission denied"),
			want:      "value of type *errors.errorString withheld",
		},
		{
			name:      "an *fs.PathError is withheld",
			recovered: &fs.PathError{Op: "open", Path: "/media/films/Secret.mkv", Err: fs.ErrNotExist},
			want:      "value of type *fs.PathError withheld",
		},
		{
			name:      "a runtime error keeps its message",
			recovered: runtimeErr,
			want:      "runtime error: index out of range [3] with length 1",
		},
		{
			name:      "a wrapped runtime error is withheld, failing closed",
			recovered: fmt.Errorf("serving /media/films/Secret.mkv: %w", runtimeErr),
			want:      "value of type *fmt.wrapError withheld",
		},
		{
			name:      "a fmt.Stringer is withheld without being asked to render itself",
			recovered: secretStringer{},
			want:      "value of type api.secretStringer withheld",
		},
		{
			name:      "an int is withheld",
			recovered: 42,
			want:      "value of type int withheld",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := loggablePanic(tc.recovered); got != tc.want {
				t.Errorf("loggablePanic(%T) = %q, want %q", tc.recovered, got, tc.want)
			}
		})
	}
}
