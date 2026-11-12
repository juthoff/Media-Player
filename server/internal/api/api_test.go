// Tests for internal/api's HTTP surface: the health endpoint, the server-info
// endpoint behind it, and what a request that matches no route gets back.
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
// This file also holds the harness the rest of the external tests share: the
// handler builder, the request helpers, a real index in a temporary directory,
// the scanner stub and the streamer builder. handlers_test.go and
// stream_test.go build on all five.
//
// Scenarios:
//  1. New refuses to build a server missing a dependency — checks, per missing
//     option: the returned error, the part of the message that names what is
//     missing, and that no Server came back with it
//  2. /healthz reports that the process is up and says nothing else — checks:
//     the status code, the Content-Type, the decoded HealthStatus.Status, and
//     the keys of the raw response object
//  3. the server info counts uptime from the start time — checks: the status
//     code, the Content-Type, and the decoded ServerInfo.UptimeSeconds for a
//     server started 90 seconds ago and for one started now
//  4. the version is omitted when the build has none and present when it does —
//     checks: the presence of the `version` key in the decoded body, and its
//     value
//  5. the build detail is reachable only with the admin token — checks: the keys
//     of the unauthenticated health body, and the status code of the info
//     operation for no credential, a device token and the admin token, together
//     with the `uptimeSeconds` key it then carries
//  6. the server info says whether this server can sign a stream at all —
//     checks: the decoded ServerInfo.StreamingUnsigned for a server with a
//     usable signing key and for one with none, the raw `streamingUnsigned` key
//     the contract makes required, and the status /healthz still answers the
//     second of those with
//  7. a path that matches no route answers in the contract's error shape —
//     checks: the status code, the Content-Type, and the decoded Error.Code
//  8. the request log carries the request and never the stream token — checks:
//     the logged method, path, status and byte count, that the token does not
//     appear anywhere in the record, and that it does not appear in the
//     response body either
//
// Out of scope:
//   - The bind-error handler, which stream_test.go covers. Every parameter the
//     contract declares still binds to a string, and a string cannot fail to
//     parse — but streamMedia is the first operation to take header parameters,
//     and the generated wrapper refuses a header sent twice before any handler
//     runs, which is what made the handler reachable.
//   - Authentication in general. auth_test.go is its subject: which credential
//     each route demands, what a wrong one is told, and that the default is to
//     demand one. The requests below carry whatever their target needs, through
//     the harness helpers in this file. Scenario 5 is the one deliberate
//     overlap, because what the health endpoint may say to a caller holding
//     nothing is a property of this pair of handlers rather than of the
//     middleware, and it is the whole of what issue #30 was.
//   - The nine operations that read and write the index. They are
//     handlers_test.go's subject, which seeds the index this file only needs to
//     exist.
//   - The two playback operations. They are stream_test.go's subject, which
//     needs a real file under a real root as well as an index row.
//   - getImage, which used to be here only as the operation that answered 501
//     and now serves a real file (#196). What it needs is a cached frame on
//     disk rather than an index row, so it does not belong in this file's
//     harness — see image_test.go, which builds its own. The harness below
//     does hand every server a thumbnail directory, which is what lets that
//     file's tests go through newHandler like every other scenario here.
//   - Non-canonical spellings of getServerInfo's path, both process endpoints
//     answering with the index closed, and getServerInfo's response shape —
//     serverinfo_test.go's subject (#90). What stays here is scenario 5's
//     overlap above and nothing more.
package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// stubScanner is an api.Scanner whose answers a scenario sets directly.
//
// Every branch the two admin handlers have is a sentinel Start returns, and
// reaching them through the real scanner would mean a mounted library, an
// ffprobe on the machine and a race with a background goroutine for each one.
// The interface exists precisely so a test does not need any of that.
type stubScanner struct {
	// mu guards the fields below, because a scenario may drive one handler from
	// several requests and the recorded requests are read after they land.
	mu sync.Mutex
	// startErr is what Start refuses a scan with. Nil admits it.
	startErr error
	// startStatus is what Start returns when it admits a scan.
	startStatus scanner.Status
	// current is what Status reports.
	current scanner.Status
	// requests are the scans Start was asked for, in the order they arrived.
	requests []scanner.Request
}

// Start records the request and answers with whatever the scenario configured.
func (s *stubScanner) Start(_ context.Context, req scanner.Request) (scanner.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.requests = append(s.requests, req)
	if s.startErr != nil {
		return scanner.Status{}, s.startErr
	}
	return s.startStatus, nil
}

// Status reports the run the scenario configured.
func (s *stubScanner) Status() scanner.Status {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.current
}

// asked returns the requests Start was handed.
func (s *stubScanner) asked() []scanner.Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]scanner.Request(nil), s.requests...)
}

// openIndex opens a migrated, empty index in the test's own temporary directory
// and closes it when the test ends.
//
// A real SQLite file rather than a fake: the index is embedded, the handlers are
// query-then-convert with nothing in between, and a mocked repository would
// prove that the mock returns what the test put in it. Cleanup is registered
// with t.Cleanup because this helper returns long before the test does.
func openIndex(t *testing.T) *storage.DB {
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
	return db
}

// testSigningKey is what every scenario that does not care about signing signs
// with. A fixed value, because a token minted here is only ever verified here.
const testSigningKey = "test-signing-key-of-a-reasonable-length"

// newStreamer builds a real streamer over db, logging to logger.
//
// The real thing rather than a stub, because every branch it has is reachable
// with a temporary directory and the index these tests already build — and the
// two seams a stub would exist for, the clock and the URL lifetime, are options
// on it. An empty key is passed through as an empty key: that is the
// unconfigured server, and it is a scenario rather than a mistake.
//
// logger may be nil, meaning discard. A scenario asserting that no token reaches
// a log has to pass the same logger it gave the server: this package redacts the
// request path, but the streamer holds a logger of its own and a record written
// through that one would go unseen.
//
// Roots defaults to every root already synced into db, mirroring main.go: it
// always gives streaming.New the same roots it just gave LibraryRepo.Sync. A
// scenario deliberately testing an unconfigured root builds its own
// streaming.Options instead of calling this helper.
func newStreamer(t *testing.T, db *storage.DB, key string, now func() time.Time, logger *slog.Logger) *streaming.Streamer {
	t.Helper()

	if db == nil {
		db = openIndex(t)
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	synced, err := db.Libraries().List(t.Context())
	if err != nil {
		t.Fatalf("listing synced libraries for default Roots: %v", err)
	}
	roots := make([]string, len(synced))
	for i, lib := range synced {
		roots[i] = lib.Path
	}
	stream, err := streaming.New(streaming.Options{
		DB:         db,
		Logger:     logger,
		SigningKey: []byte(key),
		Now:        now,
		Roots:      roots,
	})
	if err != nil {
		t.Fatalf("streaming.New() = %v, want a streamer", err)
	}
	return stream
}

const (
	// testAdminToken is what the administration routes accept. A fixed value,
	// because it is configured rather than issued and is only ever checked here.
	testAdminToken = "test-admin-token-of-a-reasonable-length"
	// testDeviceName is what the harness's paired device calls itself.
	testDeviceName = "Test device"
	// testClientAddr is the address the harness pairs its device from.
	//
	// It is deliberately what clientAddr derives from the RemoteAddr
	// httptest.NewRequest writes — 192.0.2.1:1234, with the port stripped — so a
	// device paired through pairTestDevice is one that could equally have been
	// paired over HTTP through this handler. A pairing attempt is bound to the
	// address that opened it, so a value that did not match would leave the
	// harness pairing a device no request could have produced.
	testClientAddr = "192.0.2.1"
	// harnessHost is the Host httptest.NewRequest writes on every request it
	// builds. It is a name public DNS can resolve, which the server refuses
	// unless it was configured to answer to it, so the harness configures it.
	harnessHost = "example.com"
)

// testHandler is the server's real handler together with the credentials the
// harness paired into it.
//
// The device token cannot be a constant the way the admin token is: Claim's
// whole point is that the only copy of a token is its own return value, and a
// harness that wrote a chosen one into the table would be asserting against a
// row no pairing could produce. So the token is whatever the flow issued, and it
// travels with the handler it belongs to — which is what lets do and send below
// present it without every scenario having to hold it.
//
// The server behind it is built on the first request rather than by newHandler,
// when the scenario left Options.LibraryIDs unset. Most scenarios build the
// handler first and seed the roots they request afterwards, and the configured
// set main.go hands the server is the roots Sync returned — so the harness's
// stand-in for it can only be read once the seeding is done.
type testHandler struct {
	// build returns the server's real handler. It runs once, on the first
	// request.
	build func() http.Handler
	// once guards the call to build.
	once sync.Once
	// handler is what build returned, and what every request is served by.
	handler http.Handler
	// deviceToken is the token the harness's paired device holds.
	deviceToken string
	// device is that device as the pairing created it.
	device library.Device
}

// ServeHTTP serves r through the server's handler, building it first if no
// request has reached it yet.
func (h *testHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.once.Do(func() { h.handler = h.build() })
	h.handler.ServeHTTP(w, r)
}

// syncedLibraryIDs returns the identifier of every root synced into db, which is
// what main.go would have configured a server over that index with.
//
// A read that fails yields no roots rather than failing the test: it runs on
// whichever goroutine sends the first request, where t.Fatal is not allowed, and
// a scenario whose index cannot be read is one about that failure, which the
// credential check meets before any catalog read.
func syncedLibraryIDs(ctx context.Context, db *storage.DB) []string {
	synced, err := db.Libraries().List(ctx)
	if err != nil {
		return nil
	}
	ids := make([]string, len(synced))
	for i, lib := range synced {
		ids[i] = lib.ID
	}
	return ids
}

// newAuth builds a real authenticator over db, with testAdminToken configured.
//
// The real thing rather than a stub, for the reason newStreamer gives: every
// branch it has is reachable with the index these tests already build, and the
// one seam a stub would exist for — the clock — is an option on it.
//
// opts is applied on top, so a scenario can override the admin token, the clock
// or the attempt cap while leaving the rest.
func newAuth(t *testing.T, db *storage.DB, logger *slog.Logger, opts auth.Options) *auth.Service {
	t.Helper()

	if opts.DB == nil {
		opts.DB = db
	}
	if opts.Logger == nil {
		opts.Logger = logger
	}
	credentials, err := auth.New(opts)
	if err != nil {
		t.Fatalf("auth.New() = %v, want an authenticator", err)
	}
	return credentials
}

// pairTestDevice runs a real pairing through credentials and returns the token
// it issued along with the device that holds it.
//
// It drives the actual flow rather than inserting a row, and that is worth the
// three calls: a device written straight into the table would prove nothing
// about whether pairing produces one that authenticates, which is the property
// every other scenario in this package now rests on.
func pairTestDevice(t *testing.T, credentials *auth.Service) (string, library.Device) {
	t.Helper()

	ctx := t.Context()
	session, err := credentials.Start(ctx, auth.StartRequest{DeviceName: testDeviceName, Addr: testClientAddr})
	if err != nil {
		t.Fatalf("starting a pairing: %v", err)
	}
	if _, err := credentials.Approve(ctx, session.UserCode); err != nil {
		t.Fatalf("approving a pairing: %v", err)
	}
	token, device, err := credentials.Claim(ctx, auth.ClaimRequest{DeviceCode: session.DeviceCode, Addr: testClientAddr})
	if err != nil {
		t.Fatalf("claiming a pairing: %v", err)
	}
	return token, device
}

// newHandler builds the server's real handler, including the middleware chain.
//
// Anything opts leaves unset is filled with what New requires but the scenario
// does not care about: a logger that discards, an empty index, a scanner
// reporting a server on which nothing has run, an authenticator holding
// testAdminToken with a device already paired into it — its token travels on the
// returned testHandler — an empty directory GetImage reads its thumbnails from,
// and another GetSubtitle reads its WebVTT files from.
//
// Pairing a device here is what lets every existing scenario keep sending the
// requests it always sent. The alternative — building a server with
// authentication relaxed — would leave the suite asserting a server nobody runs.
//
// LibraryIDs left nil defaults to every root synced into the index by the time
// the first request arrives, mirroring main.go and newStreamer's Roots. A
// scenario about a root the boot was not configured with passes the set itself,
// and a non-nil empty one is a boot that configured none.
//
// AllowedHosts left nil defaults to harnessHost, the name every request the
// harness builds carries, so the host check passes them all. A scenario about
// what a server answers with nothing configured passes a non-nil empty set,
// which is that server.
func newHandler(t *testing.T, opts api.Options) http.Handler {
	t.Helper()

	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.DB == nil {
		opts.DB = openIndex(t)
	}
	if opts.Scanner == nil {
		opts.Scanner = &stubScanner{current: scanner.Status{State: scanner.StateIdle}}
	}
	if opts.Streamer == nil {
		opts.Streamer = newStreamer(t, opts.DB, testSigningKey, nil, opts.Logger)
	}
	if opts.Auth == nil {
		opts.Auth = newAuth(t, opts.DB, opts.Logger, auth.Options{AdminToken: testAdminToken})
	}
	if opts.ThumbnailDir == "" {
		opts.ThumbnailDir = t.TempDir()
	}
	if opts.SubtitleDir == "" {
		opts.SubtitleDir = t.TempDir()
	}
	if opts.AllowedHosts == nil {
		opts.AllowedHosts = []string{harnessHost}
	}
	// Built once here as well, so that a misconfigured harness fails on the test
	// goroutine. New checks nothing about the library set, so the lazy build
	// below, which differs only in it, cannot fail where this one did not.
	server, err := api.New(opts)
	if err != nil {
		t.Fatalf("api.New() = %v, want a server", err)
	}

	token, device := pairTestDevice(t, opts.Auth)
	h := &testHandler{deviceToken: token, device: device}
	if opts.LibraryIDs != nil {
		h.build = server.Handler
		return h
	}
	ctx := t.Context()
	h.build = func() http.Handler {
		opts.LibraryIDs = syncedLibraryIDs(ctx, opts.DB)
		lazy, err := api.New(opts)
		if err != nil {
			// Answered rather than panicked: this runs on whichever goroutine sent
			// the first request, outside the server's own panic recovery, so a
			// panic would take down the whole test binary instead of failing the
			// one scenario on its status assertion.
			message := fmt.Sprintf("api.New() = %v on the second build of a harness the first accepted", err)
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, message, http.StatusInternalServerError)
			})
		}
		return lazy.Handler()
	}
	return h
}

// harness returns the credentials newHandler paired into a handler, failing the
// test when it was not one newHandler built.
func harness(t *testing.T, handler http.Handler) *testHandler {
	t.Helper()

	h, ok := handler.(*testHandler)
	if !ok {
		t.Fatalf("the handler is a %T, want one built by newHandler", handler)
	}
	return h
}

// credentialFor returns the Authorization header value a target needs, or empty
// where the contract asks for none.
//
// Derived from the target rather than passed in by each scenario, so that
// enforcing authentication changed the harness and not the hundred requests that
// go through it. It is deliberately a cruder rule than the server's own — the
// server asks its router which route will match, and this reads a prefix —
// because a helper that shared the implementation would assert nothing about it.
//
// A handler that is not the harness's own carries no credential, which is what a
// scenario building its own server gets: those are about construction rather
// than about requests.
func credentialFor(handler http.Handler, target string) string {
	harness, ok := handler.(*testHandler)
	if !ok {
		return ""
	}
	switch {
	case strings.HasPrefix(target, "/api/v1/admin/"):
		return "Bearer " + testAdminToken
	case strings.HasPrefix(target, "/api/v1/pairing"),
		strings.HasPrefix(target, "/stream/"),
		strings.HasPrefix(target, "/healthz"):
		return ""
	case strings.HasPrefix(target, "/api/v1/"):
		return "Bearer " + harness.deviceToken
	default:
		return ""
	}
}

// jsonContentType is the media type the harness declares for every body it
// sends, because it is the only one the server reads a body as.
const jsonContentType = "application/json"

// bodyContentType is the Content-Type the harness declares for body: JSON for
// any body at all, and nothing for an empty one, which is what a client that
// sends no body sends.
func bodyContentType(body string) string {
	if body == "" {
		return ""
	}
	return jsonContentType
}

// newBodyRequest builds a request carrying body and declaring contentType.
//
// It is the one place a harness request is given a body, so that every helper
// declares that body the same way. An empty contentType sets no header at all,
// which is how a scenario sends a body with no declared type; an empty body sends
// no body, exactly as a nil reader would.
func newBodyRequest(method, target, body, contentType string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, reader)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	return r
}

// newRequest builds a request carrying body, declared as contentType, and
// whatever credential its target requires.
func newRequest(handler http.Handler, method, target, body, contentType string) *http.Request {
	r := newBodyRequest(method, target, body, contentType)
	if credential := credentialFor(handler, target); credential != "" {
		r.Header.Set("Authorization", credential)
	}
	return r
}

// do sends one credentialled request through a handler and returns the recorded
// response. Scenarios about authentication itself use doAs instead.
func do(t *testing.T, handler http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newRequest(handler, method, target, "", ""))
	return rec
}

// doAs sends one request presenting exactly the credential it is given, which
// may be none.
//
// The header is set verbatim rather than assembled, so a scenario can send a
// malformed one — no scheme, the wrong scheme, an empty token — which is half of
// what there is to assert about a credential check.
func doAs(t *testing.T, handler http.Handler, method, target, authorization string) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequest(method, target, nil)
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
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

	t.Run("New refuses to build a server missing a dependency", func(t *testing.T) {
		t.Parallel()

		// All seven are required, including for a server that would only ever be
		// asked for /healthz. One built without an index, a scanner or a streamer
		// would answer every library operation with a panic while still reporting
		// itself healthy, and the supervisor would keep it running — which is a
		// worse failure than refusing to start. One built without an authenticator
		// is worse again: the middleware asks it what a credential is worth, so a
		// server that started without one would serve the library to the LAN.
		//
		// A streamer with no signing key is a different thing and is accepted:
		// that server starts and browses, and only playback fails.
		db := openIndex(t)
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))

		tests := []struct {
			name string
			opts api.Options
			// want is the part of the message that has to name what is missing, so
			// that the operator reading a startup failure knows which one it was.
			want string
		}{
			{
				name: "no logger, which would send every request and panic nowhere",
				opts: api.Options{DB: db, Scanner: &stubScanner{}, Streamer: newStreamer(t, db, testSigningKey, nil, nil)},
				want: "logger",
			},
			{
				name: "no index, which every library operation reads",
				opts: api.Options{Logger: logger, Scanner: &stubScanner{}, Streamer: newStreamer(t, db, testSigningKey, nil, nil)},
				want: "index",
			},
			{
				name: "no scanner, which the two admin operations drive",
				opts: api.Options{Logger: logger, DB: db, Streamer: newStreamer(t, db, testSigningKey, nil, nil)},
				want: "scanner",
			},
			{
				name: "no streamer, which both playback operations go through",
				opts: api.Options{Logger: logger, DB: db, Scanner: &stubScanner{}},
				want: "streamer",
			},
			{
				// The one whose absence is a security failure rather than an
				// availability one: authenticate asks this for every request, so a
				// server that started without it would either panic on the first
				// request or, worse, answer it.
				name: "no authenticator, which every credentialled route is checked against",
				opts: api.Options{
					Logger:   logger,
					DB:       db,
					Scanner:  &stubScanner{},
					Streamer: newStreamer(t, db, testSigningKey, nil, nil),
				},
				want: "authenticator",
			},
			{
				// Without this, GetImage would have nowhere to open a cached frame
				// from, and every request to it would fail the same way regardless
				// of the id — a misconfiguration indistinguishable from a bug.
				name: "no thumbnail directory, which getImage reads cached frames from",
				// SubtitleDir is set so that this row fails on the thumbnail
				// directory whichever of the two New checks first.
				opts: api.Options{
					Logger:      logger,
					DB:          db,
					Scanner:     &stubScanner{},
					Streamer:    newStreamer(t, db, testSigningKey, nil, nil),
					Auth:        newAuth(t, db, logger, auth.Options{AdminToken: testAdminToken}),
					SubtitleDir: t.TempDir(),
				},
				want: "thumbnail",
			},
			{
				// The thumbnail row's twin: without it GetSubtitle would have
				// nowhere to open a converted track from, and every request would
				// fail the same way whatever the id.
				name: "no subtitle directory, which getSubtitle reads WebVTT files from",
				opts: api.Options{
					Logger:       logger,
					DB:           db,
					Scanner:      &stubScanner{},
					Streamer:     newStreamer(t, db, testSigningKey, nil, nil),
					Auth:         newAuth(t, db, logger, auth.Options{AdminToken: testAdminToken}),
					ThumbnailDir: t.TempDir(),
				},
				want: "subtitle",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error and its message, and that no
				// Server came back with it.
				t.Parallel()

				server, err := api.New(tc.opts)
				if err == nil {
					t.Fatal("New() = nil, want an error")
				}
				if server != nil {
					t.Error("New() returned a server alongside the error")
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("New() = %v, want the message to mention %q", err, tc.want)
				}
			})
		}
	})

	t.Run("/healthz reports that the process is up and says nothing else", func(t *testing.T) {
		// Attributes checked: the status code, the Content-Type, the decoded
		// HealthStatus.Status, and the keys of the raw response object.
		t.Parallel()

		// The supervisor probes this endpoint to decide whether to restart the
		// container, so it reads no field of Server at all and touches nothing
		// else — not the index, not the mount. A healthy answer means the process
		// is serving, deliberately not that the NAS is reachable.
		handler := newHandler(t, api.Options{
			Version:   "1.2.3",
			StartedAt: time.Now().Add(-90 * time.Second),
		})

		rec := do(t, handler, http.MethodGet, "/healthz")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /healthz = %d, want %d", rec.Code, http.StatusOK)
		}

		var status gen.HealthStatus
		decodeJSON(t, rec, &status)
		if status.Status != gen.Ok {
			t.Errorf("HealthStatus.Status = %q, want %q", status.Status, gen.Ok)
		}

		// The body is asserted key by key rather than field by field, because the
		// shrinking of it is the point: this server was given both a version and a
		// start time, and neither may appear here. A decoded struct cannot say
		// that — it would silently drop whatever it has no field for, which is
		// exactly the leak issue #30 was.
		var body map[string]any
		decodeJSON(t, rec, &body)
		if _, present := body["status"]; !present {
			t.Errorf("the health body is %v, want it to carry a status key — it is the one "+
				"thing the supervisor reads", body)
		}
		if len(body) != 1 {
			t.Errorf("the health body carries %d keys (%v), want only status; whatever this "+
				"answers is answered to whoever can reach the port", len(body), body)
		}
	})

	t.Run("the server info counts uptime from the start time", func(t *testing.T) {
		// Attributes checked: the status code, the Content-Type, and the decoded
		// ServerInfo.UptimeSeconds for a server started 90 seconds ago and for one
		// started now.
		t.Parallel()

		const uptime = 90 * time.Second
		handler := newHandler(t, api.Options{StartedAt: time.Now().Add(-uptime)})

		rec := do(t, handler, http.MethodGet, "/api/v1/admin/info")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/info = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		var info gen.ServerInfo
		decodeJSON(t, rec, &info)
		// Bounded rather than exact: the clock moves during the test, and an
		// assertion on the exact second would fail on a loaded machine. What is
		// being pinned is that the field counts from StartedAt rather than
		// reporting a constant.
		if info.UptimeSeconds < int64(uptime.Seconds()) || info.UptimeSeconds > int64(uptime.Seconds())+30 {
			t.Errorf("ServerInfo.UptimeSeconds = %d, want about %d",
				info.UptimeSeconds, int64(uptime.Seconds()))
		}

		// A server given no start time measures from when it was built, so the
		// first reading after startup reports a small non-negative uptime rather
		// than a nonsense one derived from the zero time.
		fresh := do(t, newHandler(t, api.Options{}), http.MethodGet, "/api/v1/admin/info")
		var freshInfo gen.ServerInfo
		decodeJSON(t, fresh, &freshInfo)
		if freshInfo.UptimeSeconds < 0 || freshInfo.UptimeSeconds > 30 {
			t.Errorf("a server started now reports UptimeSeconds = %d, want about 0",
				freshInfo.UptimeSeconds)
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
		decodeJSON(t, do(t, newHandler(t, api.Options{}), http.MethodGet, "/api/v1/admin/info"), &body)
		if _, present := body["version"]; present {
			t.Errorf("the response carries a version key (%v) for a build with no version to "+
				"report; the contract says it is omitted", body["version"])
		}

		body = nil
		decodeJSON(t, do(t, newHandler(t, api.Options{Version: "1.2.3"}), http.MethodGet, "/api/v1/admin/info"), &body)
		if got, want := body["version"], "1.2.3"; got != want {
			t.Errorf("version = %v, want %q", got, want)
		}
	})

	t.Run("the build detail is reachable only with the admin token", func(t *testing.T) {
		// Attributes checked: the keys of the health body a caller with no
		// credential gets, and the status code of GET /api/v1/admin/info for no
		// credential, a device token and the admin token, plus the
		// `uptimeSeconds` key it carries for the last of those.
		t.Parallel()

		// This is issue #30 in executable form. A build string is the first step
		// in matching a published advisory to a host, and an uptime says how long
		// a host has gone without the fix — so neither may be answered to whoever
		// can reach the port, only to whoever holds the operator's credential.
		handler := newHandler(t, api.Options{
			Version:   "1.2.3",
			StartedAt: time.Now().Add(-90 * time.Second),
		})

		var health map[string]any
		decodeJSON(t, doAs(t, handler, http.MethodGet, "/healthz", ""), &health)
		// streamingUnsigned belongs on the same list as the other two: it says
		// this host will refuse every playback, which tells a scanner of the LAN
		// that the operator is not watching, and it is answered to the operator
		// alone for that reason.
		for _, key := range []string{"version", "uptimeSeconds", "streamingUnsigned"} {
			if _, present := health[key]; present {
				t.Errorf("an unauthenticated GET /healthz carries %q (%v); the health probe "+
					"reports liveness and nothing a scanner of the LAN can act on",
					key, health[key])
			}
		}

		// 401 for nothing and 403 for a device token, which is the same line the
		// rest of the administration surface draws: a device that could read this
		// would be a device that had been told what to attack.
		if rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/info", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET /api/v1/admin/info with no credential = %d, want %d (body: %s)",
				rec.Code, http.StatusUnauthorized, rec.Body)
		}
		device := "Bearer " + harness(t, handler).deviceToken
		if rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/info", device); rec.Code != http.StatusForbidden {
			t.Errorf("GET /api/v1/admin/info with a device token = %d, want %d (body: %s)",
				rec.Code, http.StatusForbidden, rec.Body)
		}

		// And it is genuinely served to the operator rather than merely closed to
		// everyone: a refusal on all three would satisfy the two checks above
		// while having moved the detail nowhere.
		rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/info", "Bearer "+testAdminToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/info with the admin token = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}
		var info map[string]any
		decodeJSON(t, rec, &info)
		if _, present := info["uptimeSeconds"]; !present {
			t.Errorf("the info body is %v, want the uptime the health probe no longer reports",
				info)
		}
	})

	t.Run("the server info says whether this server can sign a stream at all", func(t *testing.T) {
		// Attributes checked: the decoded ServerInfo.StreamingUnsigned for a
		// server with no signing key and for one with a usable key, the raw
		// `streamingUnsigned` key on the second of those, and the status /healthz
		// answers the first with.
		t.Parallel()

		// Issue #105. A signing key the operator got wrong costs a household its
		// playback and not its boot — streaming.New holds no signer rather than
		// refusing to build, and /healthz goes on answering 200 by design — so
		// until this field there was nothing a monitor could read that told "up
		// and cannot stream" apart from "up", short of attempting a playback and
		// getting a generic failure. Both halves are asserted together for that
		// reason: that the field reports the state, and that the state still
		// shows nowhere else.
		db := openIndex(t)
		unsigned := newHandler(t, api.Options{
			DB:       db,
			Streamer: newStreamer(t, db, "", nil, nil),
		})

		rec := do(t, unsigned, http.MethodGet, "/api/v1/admin/info")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/info = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}
		var info gen.ServerInfo
		decodeJSON(t, rec, &info)
		if !info.StreamingUnsigned {
			t.Errorf("ServerInfo.StreamingUnsigned = false for a server holding no signing key, want " +
				"true — it is the only place that state is visible short of a failed playback")
		}

		// And the server really is up while it says so, which is the whole reason
		// the field has to exist rather than the liveness probe simply failing.
		if health := do(t, unsigned, http.MethodGet, "/healthz"); health.Code != http.StatusOK {
			t.Errorf("GET /healthz on a server holding no signing key = %d, want %d — a key an "+
				"operator can correct must not become a restart loop", health.Code, http.StatusOK)
		}

		signed := do(t, newHandler(t, api.Options{}), http.MethodGet, "/api/v1/admin/info")
		var signedInfo gen.ServerInfo
		decodeJSON(t, signed, &signedInfo)
		if signedInfo.StreamingUnsigned {
			t.Errorf("ServerInfo.StreamingUnsigned = true for a server signing with a usable key, " +
				"want false")
		}

		// False rather than absent, asserted against the raw object because the
		// decoded struct reads the same for both. The contract makes the field
		// required, and a monitor that meets it missing has no way to tell a
		// server that can stream from a build that never learned to answer.
		var body map[string]any
		decodeJSON(t, signed, &body)
		if got, present := body["streamingUnsigned"]; !present || got != false {
			t.Errorf("the info body is %v, want a streamingUnsigned key reading false; the contract "+
				"makes it required, so an absent one is not an answer", body)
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
		// 403: the token above is not a signature this server minted, which is
		// what a token picked off a log file months later would also be.
		for _, want := range []string{`"method":"GET"`, `"status":403`, `"bytes":`, `"duration_ms":`} {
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
