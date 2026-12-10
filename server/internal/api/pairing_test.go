// Tests for the six operations that issue, list and end a device token:
// startPairing, claimPairing, approvePairing, issuePairing, listDevices and
// revokeDevice, plus the rate limit in front of three of them.
//
// Package api_test, and every scenario drives the real handler with a real
// authenticator over a real index in a t.TempDir(). Nothing below the handler is
// faked, because the properties worth pinning here are the ones that only exist
// once a code has been through the database: that a claim succeeds exactly once,
// that an approval cannot be repeated, that a revoked approval takes its attempt
// with it. A stub would answer whatever the scenario put in it.
//
// The one thing that is not real is the clock, and only where it has to be. The
// rate-limit scenarios inject one because the window is a minute and a test that
// waited one out would be a minute of nothing on every run; the device listing
// injects one because its order is by a timestamp the index stores to the second,
// and two devices paired in the same second have no order to assert. Two more —
// scenarios 15 and 16 — inject a clock that changes what it answers partway
// through a single request, which is the only way to open the window between a
// claim's verdict and the read behind it that the handler has two branches for.
//
// An index that will not answer is a request whose context is already cancelled,
// which is auth_test.go's idiom and reaches exactly one request rather than
// breaking the handler for the rest of the scenario.
//
// The harness — newHandler, harness, doAs, send, sendAs and decodeJSON — lives
// in api_test.go and handlers_test.go. auth_test.go covers which credential each
// of these routes demands; this file assumes the right one and looks at what
// comes back.
//
// Scenarios:
//  1. starting a pairing hands out two codes and a deadline — checks: the
//     status code, PairingSession.UserCode against the contract's pattern,
//     DeviceCode against its own, that the two differ, ExpiresAt against the
//     wall clock, and PollIntervalSeconds
//  2. a device name the server will not take is refused — checks, per body: the
//     status code, Error.Code and Error.Details; and that a name of exactly the
//     maximum length is accepted
//  3. a device polls until somebody approves it, and collects its token once —
//     checks: the 202 and PairingPending.ExpiresAt and PollIntervalSeconds
//     before approval; the 200, DeviceToken.Token and DeviceToken.Device.Id
//     after it; and the status of the poll that follows
//  4. the token a claim hands over authenticates the next request — checks: the
//     status code of a library request carrying it, and that it is not the
//     token the harness already held
//  5. a claim naming nothing is refused without saying which nothing — checks:
//     the status code and Error.Code for an unknown device code, and that the
//     body echoes neither the code nor a reason
//  6. a claim body the server will not read is refused — checks, per body: the
//     status code and Error.Code
//  7. approving names the device it will hand a token to — checks: the status
//     code, Device.Id, Device.Name, and that `pairedAt` is absent from the body
//  8. approving twice is a conflict, and an unknown code a 404 — checks: the
//     status code and Error.Code for the second approval, for an unissued code,
//     and for a body that is not an approval
//  9. the device list carries every device and no credential — checks: the
//     order of Device.Id, the null pairedAt on the unclaimed row, Total, and
//     that neither the issued token nor the word "token" appears in the body
//  10. revoking ends a token, and revoking an approval ends the pairing behind
//     it — checks: the 204, the status of the revoked device's next request,
//     the 404 on a second revocation, and the status of a claim for a revoked
//     approval
//  11. a caller pairing faster than the server will take is told to wait —
//     checks: the status code of each request across the burst, the 429's
//     Error.Code and Retry-After header, that a claim is refused in the same
//     window, and that the next window admits a request again
//  12. a household already pairing as much as the server will hold is told to
//     wait, in the same words — checks: the status code, Error.Code,
//     Error.Message against the per-address refusal's, the Retry-After header,
//     and that the body carries neither code
//  13. a pairing the index cannot record hands out no codes — checks: the
//     status code, Error.Code, Error.Details, the absence of either code from
//     the body, and the operation the log names
//  14. a device code the contract's pattern could not have produced is refused
//     before the index is touched — checks, per length: the status code,
//     Error.Code, Error.Details, and that the refusal echoes no code
//  15. an attempt that expires between the claim and the read behind it is a
//     404 rather than a stale wait — checks: the 202 while the clock is still,
//     then the status code, Error.Code, Error.Details and the absence of a
//     deadline from the body
//  16. a read the index will not answer behind a claim is a 500 rather than a
//     wait — checks: the status code, Error.Code, the absence of a deadline and
//     a poll interval from the body, and the operation the log names
//  17. a claim the index cannot answer at all is a 500 and never a 404 —
//     checks: the status code, Error.Code and the operation the log names
//  18. a user code outside the contract's bounds is refused, and the bound is
//     measured on what was typed — checks, per code: the status code,
//     Error.Code and Error.Details
//  19. a code naming more than one open attempt is refused rather than resolved
//     — checks: the status code, Error.Code, Error.Details and DeviceList.Total
//     afterwards
//  20. an approval the index cannot record mints nothing — checks: the status
//     code, Error.Code, the operation the log names, and the status of a claim
//     for the attempt afterwards
//  21. a device list the index cannot answer is a 500 and never an empty list —
//     checks: the status code, Error.Code, the absence of `items` and `total`
//     from the body, and the operation the log names
//  22. a revocation the index cannot record leaves the token working — checks:
//     the status code, Error.Code, the operation the log names, and the status
//     of the device's next request
//  23. a device name is bounded in characters rather than in bytes — checks:
//     the status code for a name of the maximum length in non-ASCII characters,
//     and the status code and Error.Details for one character more
//  24. a claim from an address the pairing was not started from is refused —
//     checks: the status code and Error.Code of a claim sent from a second
//     address, that the body carries no deadline or poll interval, and the
//     status code, DeviceToken.Token and Device.Id of the claim the starting
//     address then makes; plus that a differing port alone changes nothing
//  25. a pairing request declared as text is refused — checks: the status code
//     and Error.Code of a startPairing whose body is valid JSON sent as
//     text/plain
//  26. a pairing request declared as text holds no slot under the household
//     cap — checks: the status code and Error.Code of each text/plain start from
//     its own address, and the status code of the JSON start after them
//  27. a claim declared as text is refused and leaves the pairing waiting —
//     checks: the status code and Error.Code of a text/plain claim for an open
//     attempt, and the status code of the JSON claim that follows
//  28. pairing requests declared as text spend none of the address's budget —
//     checks: the status code and Error.Code of more text/plain starts from one
//     address than its rate limit allows, and the status code of the JSON start
//     from that address after them
//
// Issued pairings — TestIssuePairing, issue #362. The operator calls
// issuePairing with the admin token and gets back a device code that is already
// approved and bound to no address, so a household whose shared /64 is full can
// still pair. The #83 regression this exemption must not widen — an ordinary
// approved attempt claimed from another address is a 404 — is scenario 24
// above, unchanged:
//  29. an operator pairs a device while the caps refuse everyone else, over two
//     fixtures — one /64 holding its whole share, and the household ceiling
//     reached across four — checks: the status of each startPairing and of the
//     one refused; the 201, deviceCode against the contract's pattern,
//     expiresAt, and device.id, name and the absence of pairedAt; the 200,
//     DeviceToken.Token and Device.Id of the claim from another address;
//     DeviceList.Total and its ids; and the status of a request carrying the
//     token
//  30. a caller without the admin token issues nothing — checks, per
//     credential: the status code, and the rows in pairing_attempt and device
//     before and after
//  31. a device name the server will not take is refused — checks, per body:
//     the status code, Error.Code, Error.Details and the rows in device
//     afterwards; and that a name of exactly the maximum length is accepted
//  32. an issued code is collected once, and revoking its device ends it —
//     checks: the status and Error.Code of a second claim, and the 204 of the
//     revocation and the status of a claim after it
//  33. issuing is not rate-limited — checks: the status code of more issues
//     from one address in one window than the pairing burst allows, and
//     DeviceList.Total afterwards
//  34. an issue the index cannot record hands out no code — checks: the status
//     code, Error.Code, Error.Details, the operation the log names, and the
//     absence of deviceCode, expiresAt and device from the body
//
// Behind a reverse proxy — TestPairingBehindAProxy, issue #85. A request from
// a peer inside Options.TrustedProxies is attributed to the client its
// X-Forwarded-For names, and that attribution is what the rate limit counts and
// what the #83 binding compares:
//  35. each forwarded client has its own pairing budget, and only behind a
//     trusted proxy — checks, per configuration: the status of each claim
//     across one forwarded client's burst and the one past it, and the status
//     of a claim forwarded for a second client in the same window (404 behind
//     a trusted proxy; 429 with no proxy trusted, from a peer outside the
//     trusted prefix, or from an identity proxy that is not a trusted proxy,
//     #1584)
//  36. a pairing opened for one forwarded client is claimed by that client
//     alone — checks: the status code and Error.Code of a claim forwarded for
//     a second client, the status of a claim from the proxy with no header and
//     of a direct claim spoofing the first client's address, and the status
//     code, DeviceToken.Token and Device.Id of the claim forwarded for the
//     client that opened it
//
// Behind a trusted hop — TestPairingBehindATrustedHop, issue #765. With the
// add-on's split, the ingress proxy (172.30.32.2) in Options.TrustedProxies and
// the bridge gateway (172.30.32.1) only in Options.TrustedHops:
//  37. a caller arriving from a trusted hop is the hop, whatever it forwards —
//     checks: the status code of a claim through the ingress proxy forwarded
//     for the address the gateway caller forged (404), then the status code and
//     Device.Id of a claim from the gateway forging a different one (200)
//  38. a hop the ingress proxy names is skipped to the client behind it —
//     checks: the status code of a claim through the proxy naming only the
//     gateway (404), then the status code and Device.Id of a claim through it
//     forwarded for the client that opened the attempt via the gateway (200)
//
// Beside a trusted proxy — TestPairingBehindAProxy, issue #1584. A peer in
// Options.IdentityProxies has its Home Assistant identity believed, and that is
// all; whose X-Forwarded-For is read stays Options.TrustedProxies' decision:
//  39. an identity proxy that is not a trusted proxy forwards for nobody —
//     checks: the status code and Device.Id of a claim from the identity proxy
//     forwarded for a second client, against an attempt the same peer opened
//     forwarded for the first (200: both are the peer's own address)
//
// Empty pairing requests — TestPairingHandlers, issue #1565. The empty-body
// twins of scenarios 25 to 28: a POST with no body is refused before the rate
// limit counts it, as one declared as text is:
//  40. empty pairing requests spend none of the address's budget — checks, per
//     route (startPairing, claimPairing, and approvePairing and previewPairing
//     with the admin token) and per declared type (none, and JSON): the status
//     code and Error.Code of one more empty POST from one address than its rate
//     limit allows, and the status code of the JSON request from that address
//     after them
//  41. an empty approval is refused for its body before its credential is
//     checked — checks: the status code and Error.Code of an empty
//     approvePairing carrying a wrong admin token
//
// Out of scope:
//   - Which credential each route requires, and what the refusals look like.
//     auth_test.go's subject.
//   - The generated request types' own bounds. The generated server is the
//     non-strict one and validates no body, which is why the handler checks the
//     two bounds the contract states on deviceName; the rest of the shape is
//     enforced by the decoder, and body_test coverage of that lives in
//     handlers_test.go's request-body scenarios.
//   - What the global cap on open attempts is by default, and how internal/auth
//     counts towards it. Scenario 12 drives the refusal it produces through an
//     authenticator configured to hold one attempt, because sixteen startPairing
//     calls would spend most of a rate-limit window getting there;
//     auth/service_test.go owns the cap itself.
//   - Every edge of the forwarded-for rule — header lines, whitespace, a chain
//     of proxies, an entry that is not an IP. ratelimit_test.go tables them
//     against forwardedClient; scenarios 35 and 36 assert only that the
//     handlers use that rule at both ends.
package api_test

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"

	// The driver behind the one raw connection this file opens; see
	// duplicateUserCode. internal/storage registers it for its own pools, but a
	// test that opens a second connection to the same file names it itself.
	_ "modernc.org/sqlite"
)

const (
	// deviceNameMaxLength is the contract's maxLength on
	// PairingRequest.deviceName. Restated here because the server's own constant
	// is unexported and these scenarios assert from outside the package — which is
	// the point: a bound only the handler knows about is not one the contract
	// describes.
	deviceNameMaxLength = 64
	// pairingBurst is how many pairing requests one address may make per window,
	// and pairingWindow is how long that window lasts. Restated for the same
	// reason. The burst sits above what an honest device needs — one startPairing
	// and eleven polls at the interval it is told to wait — so that a retry, an
	// expiry or two clients behind one address do not throttle a pairing somebody
	// is standing in front of.
	pairingBurst  = 20
	pairingWindow = time.Minute
	// The contract's length bounds on the two pairing codes, from the patterns on
	// PairingClaim.deviceCode and PairingApproval.userCode. Restated here for the
	// reason deviceNameMaxLength is, and the same numbers the patterns below
	// carry: a bound the handler enforces more narrowly than the document states
	// refuses a request every generated client believes is valid.
	deviceCodeMinLength = 22
	deviceCodeMaxLength = 256
	userCodeMinLength   = 8
	userCodeMaxLength   = 32
)

// contractUserCode and contractDeviceCode are the patterns the contract puts on
// the two codes a pairing session hands out. A generated client validates its
// own request against them, so a code this server displays but would not accept
// back is a flow that fails only once a person is standing at the device.
var (
	contractUserCode   = regexp.MustCompile(`^[A-Za-z0-9 -]{8,32}$`)
	contractDeviceCode = regexp.MustCompile(`^[A-Za-z0-9_-]{22,256}$`)
)

// startPairing opens a pairing attempt over HTTP and returns the recorded
// response, without asserting anything about it.
func startPairing(t *testing.T, handler http.Handler, deviceName string) *httptest.ResponseRecorder {
	t.Helper()

	return sendAs(t, handler, http.MethodPost, "/api/v1/pairing",
		`{"deviceName":`+quote(deviceName)+`}`, "")
}

// startSession opens a pairing attempt and returns the session it produced,
// failing the test if the server would not open one.
func startSession(t *testing.T, handler http.Handler, deviceName string) gen.PairingSession {
	t.Helper()

	rec := startPairing(t, handler, deviceName)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/pairing = %d, want %d (body: %s)",
			rec.Code, http.StatusCreated, rec.Body)
	}
	var session gen.PairingSession
	decodeJSON(t, rec, &session)
	return session
}

// approvePairing approves a user code with the admin token.
func approvePairing(t *testing.T, handler http.Handler, userCode string) *httptest.ResponseRecorder {
	t.Helper()

	return sendAs(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve",
		`{"userCode":`+quote(userCode)+`}`, "Bearer "+testAdminToken)
}

// claimPairing polls for the token behind a device code.
func claimPairing(t *testing.T, handler http.Handler, deviceCode string) *httptest.ResponseRecorder {
	t.Helper()

	return sendAs(t, handler, http.MethodPost, "/api/v1/pairing/claim",
		`{"deviceCode":`+quote(deviceCode)+`}`, "")
}

// quote renders a string as a JSON string literal. The bodies above are written
// out rather than marshalled, so that a scenario sending something that is not
// valid JSON can say so directly; this is what keeps the ordinary ones honest.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// sendFrom sends one unauthenticated request with a body, from a RemoteAddr the
// caller chooses.
//
// httptest.NewRequest writes a fixed RemoteAddr, which is the right default
// everywhere else in this file — every request looks like the same device — and
// is exactly what scenario 24 cannot use: what it asserts is that two requests
// from *different* addresses are treated differently, which is unobservable
// while they share one.
//
// The address carries a port, because that is what net/http hands a handler for
// a TCP connection, and stripping it is the behaviour under test rather than
// something the test should do first.
func sendFrom(
	t *testing.T,
	handler http.Handler,
	method, target, body, remoteAddr string,
) *httptest.ResponseRecorder {
	t.Helper()

	return sendTypedFrom(t, handler, method, target, body, bodyContentType(body), remoteAddr)
}

// sendTypedFrom is sendFrom with the body declared as contentType rather than
// as JSON. An empty contentType sends no Content-Type header.
//
// The pairing routes are the ones a caller with no credential reaches, and
// those are counted per address, so a scenario about what a refused body costs
// against those counts needs both the type and the address in its hands.
func sendTypedFrom(
	t *testing.T,
	handler http.Handler,
	method, target, body, contentType, remoteAddr string,
) *httptest.ResponseRecorder {
	t.Helper()

	r := newBodyRequest(method, target, body, contentType)
	r.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// sendWithUnreadableIndex sends one request carrying a body, against an index
// that will not answer.
//
// The body-carrying counterpart of auth_test.go's doWithUnreadableIndex, and it
// makes the index unanswerable the same way and for the same reasons: a
// cancelled request context rather than a closed database. Closing the index
// would leave newHandler's own cleanup closing it a second time and would break
// every later request through the same handler, where cancelling reaches exactly
// the one request the scenario is about. The error it produces is also the one
// these branches are written for — the index could not answer — rather than a
// sentinel the handler has a case of its own for.
func sendWithUnreadableIndex(
	t *testing.T,
	handler http.Handler,
	method, target, body, authorization string,
) *httptest.ResponseRecorder {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	r := newBodyRequest(method, target, body, bodyContentType(body)).WithContext(ctx)
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// assertInternalError checks the shape every 500 in this package answers with,
// and that the log says which operation produced it.
//
// The body is asserted to carry no detail because everything reaching
// internalError is a wrapped storage error, and those name tables, columns and
// identifiers — all of which the contract forbids in an error body. The log is
// asserted to name the operation because a 500 that says nothing about where it
// came from is indistinguishable from a 500 anywhere else in the chain.
func assertInternalError(t *testing.T, rec *httptest.ResponseRecorder, recorded *bytes.Buffer, operation string) {
	t.Helper()

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("the response is %d, want %d (body: %s)",
			rec.Code, http.StatusInternalServerError, rec.Body)
	}

	var body gen.Error
	decodeJSON(t, rec, &body)
	if got, want := body.Code, "internal_error"; got != want {
		t.Errorf("Error.Code = %q, want %q", got, want)
	}
	if body.Details != nil {
		t.Errorf("Error.Details = %q, want it omitted: the cause belongs in the log", *body.Details)
	}
	if record := recorded.String(); !strings.Contains(record, `"operation":"`+operation+`"`) {
		t.Errorf("the log is %s, want it to name the failing operation as %q", record, operation)
	}
}

// assertAbsent checks that a response body carries none of the named keys.
//
// Asserted against the raw object rather than a decoded struct, because what the
// scenarios below need to know is whether the server sent a field at all: a
// failure that answered with a zero-valued session or an empty list would decode
// into exactly the same Go value as one that sent nothing.
func assertAbsent(t *testing.T, rec *httptest.ResponseRecorder, keys ...string) {
	t.Helper()

	body := decodeObject(t, rec)
	for _, key := range keys {
		if value, present := body[key]; present {
			t.Errorf("the response carries %s = %v, want the key absent", key, value)
		}
	}
}

// openIndexAt opens a migrated index in the test's own temporary directory and
// returns it along with the path it lives at.
//
// The path is the whole difference from openIndex, and one scenario needs it:
// two open attempts sharing a user code cannot be produced through the server's
// own API, so duplicateUserCode reaches the same file over a second connection.
func openIndexAt(t *testing.T) (*storage.DB, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "index.db")
	return storagetest.OpenAt(t, path), path
}

// duplicateUserCode copies the user code of the one open pairing attempt onto a
// second attempt row, which is the state approvePairing answers 409 for.
//
// It drops pairing_attempt_user_code_unique first, over a second connection to
// the same file, because that index is exactly what makes this state impossible
// through the server: internal/storage records the ambiguous case as
// unreachable for that reason, and its own sentinel as existing "for a future
// migration that relaxed the index". This is that migration, applied to a
// database that lives for the length of one test — and it is worth applying,
// because the branch under test is not storage's detection but the handler's
// answer to it, which is the difference between refusing an ambiguous code and
// silently approving one of the two devices that share it.
func duplicateUserCode(t *testing.T, path string) {
	t.Helper()

	// busy_timeout so this connection waits for the writer pool's lock rather
	// than failing the moment the server happens to hold it.
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("opening a second connection to the index: %v", err)
	}
	t.Cleanup(func() {
		if err := raw.Close(); err != nil {
			t.Errorf("closing the second connection: %v", err)
		}
	})

	if _, err := raw.ExecContext(t.Context(),
		`DROP INDEX pairing_attempt_user_code_unique`); err != nil {
		t.Fatalf("dropping the user-code index: %v", err)
	}

	result, err := raw.ExecContext(t.Context(),
		`INSERT INTO pairing_attempt
		   (id, device_name, user_code_hash, device_code_hash, device_id, created_at, expires_at)
		 SELECT 'pair_duplicate', 'Second device', user_code_hash,
		        'a-second-device-code-hash', NULL, created_at, expires_at
		 FROM pairing_attempt`)
	if err != nil {
		t.Fatalf("copying the user code onto a second attempt: %v", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		t.Fatalf("counting the copied attempts: %v", err)
	}
	// One attempt in, one copy out. Any other number means the fixture built
	// something other than the two-attempt collision the scenario asserts on.
	if affected != 1 {
		t.Fatalf("the fixture copied %d attempts, want exactly one", affected)
	}
}

// TestPairingHandlers checks the five operations of the device-token lifecycle.
// See the file header for the scenario list.
func TestPairingHandlers(t *testing.T) {
	t.Parallel()

	t.Run("starting a pairing hands out two codes and a deadline", func(t *testing.T) {
		// Attributes checked: the status code, PairingSession.UserCode,
		// DeviceCode, ExpiresAt and PollIntervalSeconds.
		t.Parallel()

		// This response is the only time either code exists outside a hash, and it
		// is the widest surface in the API: a device with no token cannot present
		// one to ask for one. What it hands out therefore has to be exactly what the
		// contract promised, since a client generated from that document is what
		// reads it.
		before := time.Now()
		handler := newHandler(t, api.Options{})

		rec := startPairing(t, handler, "Kitchen tablet")
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /api/v1/pairing = %d, want %d (body: %s)",
				rec.Code, http.StatusCreated, rec.Body)
		}

		var session gen.PairingSession
		decodeJSON(t, rec, &session)

		if !contractUserCode.MatchString(session.UserCode) {
			t.Errorf("PairingSession.UserCode = %q, which the contract's pattern refuses — the "+
				"code this server displays has to be one it will accept back", session.UserCode)
		}
		if !contractDeviceCode.MatchString(session.DeviceCode) {
			t.Errorf("PairingSession.DeviceCode = %q, which the contract's pattern refuses",
				session.DeviceCode)
		}
		if session.UserCode == session.DeviceCode {
			t.Error("PairingSession carries the same value as both codes; two are issued " +
				"precisely so that the string read aloud is not the string that mints the token")
		}
		// Minutes, not hours: a person is standing at the device while this runs,
		// and an attempt left open is an unauthenticated route to a token.
		if !session.ExpiresAt.After(before) {
			t.Errorf("PairingSession.ExpiresAt = %s, want a time after the request at %s",
				session.ExpiresAt, before)
		}
		if session.ExpiresAt.After(before.Add(auth.MaxLifetime)) {
			t.Errorf("PairingSession.ExpiresAt = %s, want no more than %s after the request",
				session.ExpiresAt, auth.MaxLifetime)
		}
		if session.PollIntervalSeconds <= 0 {
			t.Errorf("PairingSession.PollIntervalSeconds = %d, want a positive number — a device "+
				"told to wait zero seconds polls as fast as it can and is rate-limited for it",
				session.PollIntervalSeconds)
		}
	})

	t.Run("a device name the server will not take is refused", func(t *testing.T) {
		t.Parallel()

		// The generated server validates no body, so the contract's minLength and
		// maxLength are checked by the handler or not at all. Neither refusal quotes
		// what was sent.
		handler := newHandler(t, api.Options{})

		tests := []struct {
			name string
			body string
			// detail is the field the refusal names, empty where a body that would
			// not decode has no one field to blame.
			detail string
		}{
			{
				name:   "an empty name, which tells an approver nothing about what they are letting in",
				body:   `{"deviceName":""}`,
				detail: "deviceName",
			},
			{
				name:   "a name of only whitespace, which reads as empty on the approval screen",
				body:   `{"deviceName":"   "}`,
				detail: "deviceName",
			},
			{
				name:   "a name one character past the contract's bound",
				body:   `{"deviceName":"` + strings.Repeat("a", deviceNameMaxLength+1) + `"}`,
				detail: "deviceName",
			},
			{
				name: "a field the request object does not declare",
				body: `{"deviceName":"Kitchen tablet","role":"admin"}`,
			},
			{
				name: "a body that is not JSON at all",
				body: `deviceName=Kitchen tablet`,
			},
			{
				name: "no body, which the operation requires",
				body: ``,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code and Error.Details.
				t.Parallel()

				rec := sendAs(t, handler, http.MethodPost, "/api/v1/pairing", tc.body, "")
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("POST /api/v1/pairing = %d, want %d (body: %s)",
						rec.Code, http.StatusBadRequest, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				switch {
				case tc.detail == "" && body.Details != nil:
					t.Errorf("Error.Details = %q, want it omitted — a body that would not decode "+
						"has no one field to blame", *body.Details)
				case tc.detail != "" && (body.Details == nil || *body.Details != tc.detail):
					t.Errorf("Error.Details = %v, want %q", body.Details, tc.detail)
				}
			})
		}

		t.Run("a name of exactly the maximum length is accepted", func(t *testing.T) {
			// Attributes checked: the status code for a name at the bound.
			t.Parallel()

			// The bound is inclusive in the contract, and an off-by-one here would
			// refuse a name a client's own validation had just approved.
			rec := startPairing(t, handler, strings.Repeat("a", deviceNameMaxLength))
			if rec.Code != http.StatusCreated {
				t.Errorf("POST /api/v1/pairing with a %d-character name = %d, want %d (body: %s)",
					deviceNameMaxLength, rec.Code, http.StatusCreated, rec.Body)
			}
		})
	})

	t.Run("a device polls until somebody approves it, and collects its token once", func(t *testing.T) {
		// Attributes checked: the 202 and PairingPending.ExpiresAt and
		// PollIntervalSeconds; the 200, DeviceToken.Token and Device.Id; and the
		// status of the poll after that.
		t.Parallel()

		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		// 202 rather than a refusal: the device is meant to keep polling, and a 404
		// here would end its loop before approval could ever arrive.
		polled := claimPairing(t, handler, session.DeviceCode)
		if polled.Code != http.StatusAccepted {
			t.Fatalf("POST /api/v1/pairing/claim before approval = %d, want %d (body: %s)",
				polled.Code, http.StatusAccepted, polled.Body)
		}
		var pending gen.PairingPending
		decodeJSON(t, polled, &pending)
		if !pending.ExpiresAt.Equal(session.ExpiresAt) {
			t.Errorf("PairingPending.ExpiresAt = %s, want %s — the deadline does not move because "+
				"the device polled", pending.ExpiresAt, session.ExpiresAt)
		}
		if got, want := pending.PollIntervalSeconds, session.PollIntervalSeconds; got != want {
			t.Errorf("PairingPending.PollIntervalSeconds = %d, want %d", got, want)
		}

		approval := approvePairing(t, handler, session.UserCode)
		if approval.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
				approval.Code, http.StatusOK, approval.Body)
		}
		var approved gen.Device
		decodeJSON(t, approval, &approved)

		claimed := claimPairing(t, handler, session.DeviceCode)
		if claimed.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/pairing/claim after approval = %d, want %d (body: %s)",
				claimed.Code, http.StatusOK, claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)
		if issued.Token == "" {
			t.Error("DeviceToken.Token is empty; this response is the sole copy the system will " +
				"ever have of that credential")
		}
		if got, want := issued.Device.Id, approved.Id; got != want {
			t.Errorf("DeviceToken.Device.Id = %q, want %q — the approval is what mints the device "+
				"the token is issued to", got, want)
		}
		if issued.Device.PairedAt == nil {
			t.Error("DeviceToken.Device.PairedAt is null on the device that has just collected " +
				"its token, so it reads as one still waiting")
		}

		// The attempt is consumed by the response that carried the token, so the
		// next poll — from the real device or from whoever copied its code — finds
		// nothing.
		again := claimPairing(t, handler, session.DeviceCode)
		if again.Code != http.StatusNotFound {
			t.Fatalf("the second POST /api/v1/pairing/claim = %d, want %d (body: %s) — a code "+
				"that still worked after its token was collected would issue a second credential "+
				"nobody approved", again.Code, http.StatusNotFound, again.Body)
		}
		var body gen.Error
		decodeJSON(t, again, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
	})

	t.Run("the token a claim hands over authenticates the next request", func(t *testing.T) {
		// Attributes checked: the status code of a library request carrying the
		// issued token, and that it differs from the token the harness held.
		t.Parallel()

		// The end of the flow, and the thing all of it is for. Every other scenario
		// in this file is about a step; this is the one that says the steps add up.
		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		if rec := approvePairing(t, handler, session.UserCode); rec.Code != http.StatusOK {
			t.Fatalf("approving the pairing = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		claimed := claimPairing(t, handler, session.DeviceCode)
		if claimed.Code != http.StatusOK {
			t.Fatalf("claiming the token = %d, want %d (body: %s)", claimed.Code, http.StatusOK, claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)

		if issued.Token == harness(t, handler).deviceToken {
			t.Error("the newly issued token is the one the harness already held; two devices " +
				"sharing a credential would be indistinguishable in every log and every revocation")
		}
		if rec := doAs(t, handler, http.MethodGet, "/api/v1/movies", "Bearer "+issued.Token); rec.Code != http.StatusOK {
			t.Errorf("GET /api/v1/movies with the freshly issued token = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}
	})

	t.Run("a claim naming nothing is refused without saying which nothing", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code for an unknown device
		// code, and that neither the code nor a reason appears in the body.
		t.Parallel()

		// Unknown, expired and already claimed are one answer on purpose: telling
		// them apart tells someone working through guesses which of them was close,
		// and the whole value of the long code is that a wrong guess yields nothing.
		handler := newHandler(t, api.Options{})
		const unissued = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"

		rec := claimPairing(t, handler, unissued)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("POST /api/v1/pairing/claim with an unissued code = %d, want %d (body: %s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if strings.Contains(rec.Body.String(), unissued) {
			t.Errorf("the refusal echoes the code it was given: %s", rec.Body)
		}
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted — a detail here is the difference "+
				"between the three reasons a claim misses", *body.Details)
		}
	})

	t.Run("a claim body the server will not read is refused", func(t *testing.T) {
		t.Parallel()

		handler := newHandler(t, api.Options{})

		tests := []struct {
			name string
			body string
		}{
			{
				name: "a body naming a user code as well, which would redeem an attempt with the displayed code",
				body: `{"deviceCode":"8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN","userCode":"KRPD-9F4T"}`,
			},
			{
				// Field names match case-insensitively (#99, ADR 0018), and that must not
				// become a way round the closed body: a mis-cased user code still
				// matches nothing a claim declares. Ignored rather than refused, the
				// unknown device code would answer 404 here instead.
				name: "a body naming a user code in another case",
				body: `{"deviceCode":"8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN","USERCODE":"KRPD-9F4T"}`,
			},
			{
				name: "a body that is not JSON",
				body: `deviceCode`,
			},
			{
				name: "no body at all",
				body: ``,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code.
				t.Parallel()

				rec := sendAs(t, handler, http.MethodPost, "/api/v1/pairing/claim", tc.body, "")
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("POST /api/v1/pairing/claim = %d, want %d (body: %s)",
						rec.Code, http.StatusBadRequest, rec.Body)
				}
				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
			})
		}
	})

	t.Run("approving names the device it will hand a token to", func(t *testing.T) {
		// Attributes checked: the status code, Device.Id, Device.Name, and the
		// absence of `pairedAt` from the body.
		t.Parallel()

		// Approving issues nothing on its own — the token is minted for whoever
		// presents the matching device code — so the response names the device that
		// will be created, and a mis-approval can be revoked before that device ever
		// polls.
		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		rec := approvePairing(t, handler, session.UserCode)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		var device gen.Device
		decodeJSON(t, rec, &device)
		if device.Id == "" {
			t.Error("Device.Id is empty; it is the identifier a mis-approval is revoked by, and " +
				"it is written down nowhere else")
		}
		if got, want := device.Name, "Kitchen tablet"; got != want {
			t.Errorf("Device.Name = %q, want %q", got, want)
		}

		// Asserted against the raw object rather than the decoded struct: a pointer
		// field reads as nil for both "absent" and "null", and what distinguishes an
		// approved device from a paired one is that this key is not there.
		body := decodeObject(t, rec)
		if value, present := body["pairedAt"]; present && value != nil {
			t.Errorf("the approval reports pairedAt = %v, want it absent — dating a device before "+
				"its token exists makes a mis-approval indistinguishable from a real pairing", value)
		}
	})

	t.Run("approving twice is a conflict, and an unknown code a 404", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code for a second approval,
		// for an unissued code, and for a body that is not an approval.
		t.Parallel()

		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		if rec := approvePairing(t, handler, session.UserCode); rec.Code != http.StatusOK {
			t.Fatalf("the first approval = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}

		// Distinguished from the 404 below, unlike on a claim, because this caller
		// is authenticated and is being told about their own action rather than
		// probing. The second approval is likelier to be a second device showing a
		// colliding code than the same person clicking twice.
		second := approvePairing(t, handler, session.UserCode)
		if second.Code != http.StatusConflict {
			t.Fatalf("the second approval = %d, want %d (body: %s)",
				second.Code, http.StatusConflict, second.Body)
		}
		var body gen.Error
		decodeJSON(t, second, &body)
		if got, want := body.Code, "conflict"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}

		unknown := approvePairing(t, handler, "ZZZZ-ZZZZ")
		if unknown.Code != http.StatusNotFound {
			t.Fatalf("approving an unissued code = %d, want %d (body: %s)",
				unknown.Code, http.StatusNotFound, unknown.Body)
		}
		decodeJSON(t, unknown, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}

		// A body carrying a device code would turn this route into a way to mint a
		// token outright rather than to bless one being asked for, which is why the
		// request object is closed to unknown fields.
		malformed := sendAs(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve",
			`{"deviceCode":"8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"}`, "Bearer "+testAdminToken)
		if malformed.Code != http.StatusBadRequest {
			t.Fatalf("approving with a device code = %d, want %d (body: %s)",
				malformed.Code, http.StatusBadRequest, malformed.Body)
		}
		decodeJSON(t, malformed, &body)
		if got, want := body.Code, "invalid_request"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
	})

	t.Run("an approval carrying a device code in another case approves nothing", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of the refused body, and
		// that the attempt it named is still waiting to be approved.
		t.Parallel()

		// Field names match case-insensitively (#99, ADR 0018), so the closed body is what keeps
		// a device code off this route whatever case its name arrives in. The user
		// code is a real one, so a body that bound it and dropped the extra field
		// would approve the attempt; the approval afterwards shows it did not.
		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		rec := sendAs(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve",
			`{"userCode":`+quote(session.UserCode)+`,"DeviceCode":"8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"}`,
			"Bearer "+testAdminToken)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("approving with a mis-cased device code = %d, want %d (body: %s)",
				rec.Code, http.StatusBadRequest, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "invalid_request"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}

		if approved := approvePairing(t, handler, session.UserCode); approved.Code != http.StatusOK {
			t.Errorf("approving after the refused body = %d, want %d — the refused body "+
				"approved the attempt (body: %s)", approved.Code, http.StatusOK, approved.Body)
		}
	})

	t.Run("the device list carries every device and no credential", func(t *testing.T) {
		// Attributes checked: the order of Device.Id, the null pairedAt on the
		// unclaimed row, Total, and the absence of any token from the body.
		t.Parallel()

		// The list is how a lost device is found in order to be revoked, since the
		// identifier revokeDevice needs is minted during pairing and written down
		// nowhere the household would think to look. It has to include the approved
		// but unclaimed row, which is exactly what an operator is looking for after
		// a mis-approval — and it must not include anything that would let a reader
		// of the response impersonate one of them.
		//
		// The clock is injected because the ordering key is a timestamp the index
		// stores to the second: two devices paired in the same second have no order
		// to assert. It drives the authenticator only; the rate limit has its own.
		now := time.Now()
		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{
			AdminToken: testAdminToken,
			Now:        func() time.Time { return now },
		})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})
		first := harness(t, handler).device

		now = now.Add(time.Second)
		session := startSession(t, handler, "Kitchen tablet")
		approval := approvePairing(t, handler, session.UserCode)
		if approval.Code != http.StatusOK {
			t.Fatalf("approving the pairing = %d, want %d (body: %s)",
				approval.Code, http.StatusOK, approval.Body)
		}
		var approved gen.Device
		decodeJSON(t, approval, &approved)

		rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", "Bearer "+testAdminToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/devices = %d, want %d (body: %s)",
				rec.Code, http.StatusOK, rec.Body)
		}

		var list gen.DeviceList
		decodeJSON(t, rec, &list)
		if len(list.Items) != 2 {
			t.Fatalf("DeviceList.Items = %v, want the paired device and the approved one", list.Items)
		}
		if got, want := list.Items[0].Id, approved.Id; got != want {
			t.Errorf("DeviceList.Items[0].Id = %q, want %q — newest first, and the newest here is "+
				"the one an operator would be undoing", got, want)
		}
		if got, want := list.Items[1].Id, first.ID; got != want {
			t.Errorf("DeviceList.Items[1].Id = %q, want %q", got, want)
		}
		if list.Items[0].PairedAt != nil {
			t.Errorf("the approved device reports pairedAt = %s, want null until it collects its "+
				"token", list.Items[0].PairedAt)
		}
		if list.Items[1].PairedAt == nil {
			t.Error("the paired device reports no pairedAt")
		}
		if got, want := list.Total, len(list.Items); got != want {
			t.Errorf("DeviceList.Total = %d, want %d", got, want)
		}

		// The body is checked as text rather than through the decoded struct: a
		// field that leaked a credential would be one the generated type does not
		// declare, and decoding would drop it silently.
		body := rec.Body.String()
		if strings.Contains(body, harness(t, handler).deviceToken) {
			t.Errorf("the device list contains a device token: %s", body)
		}
		if strings.Contains(strings.ToLower(body), "token") {
			t.Errorf("the device list mentions a token: %s — no token, hashed or otherwise, "+
				"appears in this response", body)
		}
	})

	t.Run("revoking ends a token, and revoking an approval ends the pairing behind it", func(t *testing.T) {
		// Attributes checked: the 204, the status of the revoked device's next
		// request, the 404 on a second revocation, and the status of a claim for a
		// revoked approval.
		t.Parallel()

		handler := newHandler(t, api.Options{})
		paired := harness(t, handler)
		admin := "Bearer " + testAdminToken

		rec := doAs(t, handler, http.MethodDelete, "/api/v1/admin/devices/"+paired.device.ID, admin)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE /api/v1/admin/devices/{id} = %d, want %d (body: %s)",
				rec.Code, http.StatusNoContent, rec.Body)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("the revocation returned a body of %d bytes, want none", rec.Body.Len())
		}
		if next := doAs(t, handler, http.MethodGet, "/api/v1/movies",
			"Bearer "+paired.deviceToken); next.Code != http.StatusUnauthorized {
			t.Errorf("the revoked device's next request = %d, want %d — revocation is the only "+
				"thing that ends a device token, which does not expire",
				next.Code, http.StatusUnauthorized)
		}

		// Idempotent in effect but not in status: the likeliest cause of a second
		// revocation is the wrong identifier, and reporting success would tell an
		// operator that a device they still want gone has been dealt with.
		repeat := doAs(t, handler, http.MethodDelete, "/api/v1/admin/devices/"+paired.device.ID, admin)
		if repeat.Code != http.StatusNotFound {
			t.Fatalf("the second DELETE = %d, want %d (body: %s)",
				repeat.Code, http.StatusNotFound, repeat.Body)
		}
		var body gen.Error
		decodeJSON(t, repeat, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}

		// Undoing a mis-approval before the device it approved ever polls. An undo
		// that left the attempt claimable would undo nothing.
		session := startSession(t, handler, "Kitchen tablet")
		approval := approvePairing(t, handler, session.UserCode)
		if approval.Code != http.StatusOK {
			t.Fatalf("approving the pairing = %d, want %d (body: %s)",
				approval.Code, http.StatusOK, approval.Body)
		}
		var approved gen.Device
		decodeJSON(t, approval, &approved)

		if undo := doAs(t, handler, http.MethodDelete,
			"/api/v1/admin/devices/"+approved.Id, admin); undo.Code != http.StatusNoContent {
			t.Fatalf("revoking the approved device = %d, want %d (body: %s)",
				undo.Code, http.StatusNoContent, undo.Body)
		}
		if claim := claimPairing(t, handler, session.DeviceCode); claim.Code != http.StatusNotFound {
			t.Errorf("claiming a revoked approval = %d, want %d (body: %s) — the attempt has to "+
				"go with the device, or the undo left a token still collectable",
				claim.Code, http.StatusNotFound, claim.Body)
		}
	})

	t.Run("a caller pairing faster than the server will take is told to wait", func(t *testing.T) {
		// Attributes checked: the status code of each request across the burst, the
		// 429's Error.Code and Retry-After header, the status of a claim in the same
		// window, and the status of a request in the next one.
		t.Parallel()

		// The clock is injected rather than slept on. The window is a minute, and a
		// test that waited one out would be a minute of nothing on every run.
		now := time.Now()
		handler := newHandler(t, api.Options{Now: func() time.Time { return now }})

		// Polls rather than fresh pairings, because the two bounds are different
		// things and this scenario is about only one of them. Twenty startPairing
		// calls would open twenty attempts and trip internal/auth's global cap of
		// sixteen first, and the 429 that came back would be the wrong one — a
		// statement about how many pairings the server is holding rather than about
		// how fast this address is going. An unknown device code costs the limiter
		// exactly what a real poll does and opens nothing.
		const unknownCode = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"
		for i := range pairingBurst {
			rec := claimPairing(t, handler, unknownCode)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("request %d of the burst = %d, want %d (body: %s) — the burst has to "+
					"leave room for the polls an honest device makes",
					i+1, rec.Code, http.StatusNotFound, rec.Body)
			}
		}

		refused := claimPairing(t, handler, unknownCode)
		if refused.Code != http.StatusTooManyRequests {
			t.Fatalf("request %d of the burst = %d, want %d (body: %s)",
				pairingBurst+1, refused.Code, http.StatusTooManyRequests, refused.Body)
		}
		var body gen.Error
		decodeJSON(t, refused, &body)
		if got, want := body.Code, "rate_limited"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// A client told to back off without being told for how long backs off by
		// guessing, which is why the contract declares the header on every 429.
		retryAfter := refused.Header().Get("Retry-After")
		seconds, err := strconv.Atoi(retryAfter)
		if err != nil {
			t.Fatalf("Retry-After = %q, want a whole number of seconds: %v", retryAfter, err)
		}
		if seconds < 1 || time.Duration(seconds)*time.Second > pairingWindow {
			t.Errorf("Retry-After = %d seconds, want between 1 and %s — the header carries what "+
				"remains of the window", seconds, pairingWindow)
		}

		// The limit is per address across the pairing operations rather than per
		// route: a caller working through device codes would otherwise get a fresh
		// allowance by switching endpoint.
		if start := startPairing(t, handler, "Kitchen tablet"); start.Code != http.StatusTooManyRequests {
			t.Errorf("a pairing inside the exhausted window = %d, want %d (body: %s)",
				start.Code, http.StatusTooManyRequests, start.Body)
		}

		now = now.Add(pairingWindow)
		if admitted := startPairing(t, handler, "Kitchen tablet"); admitted.Code != http.StatusCreated {
			t.Errorf("the first request of the next window = %d, want %d (body: %s) — a limit "+
				"that never reopened would end pairing for that address for good",
				admitted.Code, http.StatusCreated, admitted.Body)
		}
	})

	t.Run("guessing at the admin token is throttled, not only using it", func(t *testing.T) {
		// Attributes checked: the status of each approval attempt carrying a wrong
		// admin token across the burst and one past it.
		t.Parallel()

		// The reason this scenario exists rather than being covered by the burst
		// above. Authentication runs as middleware outside the router, so a wrong
		// admin token is refused before ApprovePairing is ever entered — a limit
		// applied inside that handler would count only callers who had already
		// authenticated, which is to say it would throttle the household and leave
		// the attacker unbounded. The contract puts a 429 on this operation
		// precisely because repeated failures against it are guesses at the admin
		// token rather than at a pairing code.
		now := time.Now()
		handler := newHandler(t, api.Options{Now: func() time.Time { return now }})

		const wrong = "Bearer not-the-admin-token"
		for i := range pairingBurst {
			rec := sendAs(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve",
				`{"userCode":"KRPD-9F4T"}`, wrong)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("guess %d = %d, want %d (body: %s) — a wrong admin token is refused "+
					"before the handler, and every attempt has to be counted",
					i+1, rec.Code, http.StatusUnauthorized, rec.Body)
			}
		}

		refused := sendAs(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve",
			`{"userCode":"KRPD-9F4T"}`, wrong)
		if refused.Code != http.StatusTooManyRequests {
			t.Errorf("guess %d = %d, want %d (body: %s) — unthrottled, the admin token is the "+
				"one credential in this API an attacker may work through at line speed",
				pairingBurst+1, refused.Code, http.StatusTooManyRequests, refused.Body)
		}
	})

	t.Run("a household already pairing as much as the server will hold is told to wait", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Message, the
		// Retry-After header, Error.Details, and the absence of either code from
		// the body.
		t.Parallel()

		// The second of the two bounds in front of this route, and the one that is
		// about the household rather than about the caller. The cap is set to one
		// so that reaching it costs two requests instead of seventeen: what is
		// under test is the answer, not the number, and seventeen requests would
		// spend most of the per-address window getting to it and leave the 429
		// ambiguous about which bound produced it.
		//
		// The per-address share is switched off so that the one bound left is the
		// household's. Both answer with this same 429 and the same sentence, so a
		// scenario that left both in force would not be able to say which of them
		// it had shown — and every request here comes from the one RemoteAddr
		// httptest writes, which is exactly the case the per-address share is for.
		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{
			AdminToken:                     testAdminToken,
			MaxOpenAttempts:                1,
			MaxOpenAttemptsPerAddressGroup: -1,
		})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})

		// The harness's own pairing is claimed rather than open, and a claim
		// consumes its attempt, so the cap is untouched when this one opens.
		if first := startPairing(t, handler, "Kitchen tablet"); first.Code != http.StatusCreated {
			t.Fatalf("the first pairing = %d, want %d (body: %s)",
				first.Code, http.StatusCreated, first.Body)
		}

		rec := startPairing(t, handler, "Living room television")
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("a pairing opened while the server is full = %d, want %d (body: %s)",
				rec.Code, http.StatusTooManyRequests, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "rate_limited"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// The same sentence the per-address limit uses, deliberately: an
		// unauthenticated caller who could tell the two apart could ask this
		// endpoint whether the household is mid-pairing, which is the one thing
		// worth knowing before trying to have an attempt approved in place of
		// theirs.
		if got, want := body.Message, "too many pairing attempts; wait before trying again"; got != want {
			t.Errorf("Error.Message = %q, want %q — the two bounds answer in one sentence so that "+
				"the caller cannot tell which of them refused", got, want)
		}
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted for the same reason", *body.Details)
		}
		// The Retry-After does differ, and that is the deliberate half: it is a
		// hint an honest client acts on, and what frees a slot here is somebody
		// finishing or abandoning a pairing elsewhere in the house rather than a
		// window running out.
		if got, want := rec.Header().Get("Retry-After"), "30"; got != want {
			t.Errorf("Retry-After = %q, want %q — the interval a crowded server offers is a plain "+
				"guess at when a slot frees, not the remainder of a rate-limit window", got, want)
		}
		assertAbsent(t, rec, "userCode", "deviceCode")
	})

	t.Run("a pairing request declared as text is refused", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code.
		t.Parallel()

		// This route takes no credential, and text/plain is a type a page on any
		// origin may post without the browser asking the server first. A body
		// read as JSON whatever it says it is lets any website a household member
		// visits open pairing attempts on the LAN server behind them.
		handler := newHandler(t, api.Options{})

		rec := sendTyped(t, handler, http.MethodPost, "/api/v1/pairing",
			`{"deviceName":"Kitchen tablet"}`, "text/plain;charset=UTF-8")
		assertRefusedBody(t, rec, "POST /api/v1/pairing declared as text")
	})

	t.Run("a pairing request declared as text holds no slot under the household cap", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of each refused
		// start, and the status code of the JSON start that follows them.
		t.Parallel()

		// The setup of the household-cap scenario above: room for one open attempt
		// and the per-address share switched off. Each refused start comes from an
		// address of its own, so that the per-address rate limit cannot be what
		// answers; if any of them had opened an attempt, the cap would be full and
		// the JSON start at the end would be told to wait.
		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{
			AdminToken:                     testAdminToken,
			MaxOpenAttempts:                1,
			MaxOpenAttemptsPerAddressGroup: -1,
		})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})

		for _, address := range []string{"198.51.100.1:40000", "198.51.100.2:40000", "198.51.100.3:40000"} {
			rec := sendTypedFrom(t, handler, http.MethodPost, "/api/v1/pairing",
				`{"deviceName":"Kitchen tablet"}`, "text/plain;charset=UTF-8", address)
			assertRefusedBody(t, rec, "POST /api/v1/pairing declared as text from "+address)
		}

		if rec := startPairing(t, handler, "Living room television"); rec.Code != http.StatusCreated {
			t.Fatalf("a JSON pairing after the refused ones = %d, want %d (body: %s) — a body "+
				"the server would not read must not hold one of the household's slots",
				rec.Code, http.StatusCreated, rec.Body)
		}
	})

	t.Run("pairing requests declared as text spend none of the address's budget", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of each refused
		// start, and the status code of the JSON start from the same address.
		t.Parallel()

		// A page in a household browser posts from that browser's own address,
		// so a refusal the rate limit still counted would let any such page hold
		// that address at 429 on every pairing route — the admin's approval
		// included — without ever opening an attempt.
		handler := newHandler(t, api.Options{})
		const address = "198.51.100.7:40000"

		for i := range pairingBurst + 5 {
			rec := sendTypedFrom(t, handler, http.MethodPost, "/api/v1/pairing",
				`{"deviceName":"Kitchen tablet"}`, "text/plain;charset=UTF-8", address)
			assertRefusedBody(t, rec, "text pairing request "+strconv.Itoa(i+1))
		}

		rec := sendTypedFrom(t, handler, http.MethodPost, "/api/v1/pairing",
			`{"deviceName":"Kitchen tablet"}`, jsonContentType, address)
		if rec.Code != http.StatusCreated {
			t.Fatalf("a JSON pairing after %d refused text ones = %d, want %d (body: %s) — a "+
				"request refused for its type must not be counted against its address",
				pairingBurst+5, rec.Code, http.StatusCreated, rec.Body)
		}
	})

	t.Run("a claim declared as text is refused and leaves the pairing waiting", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of the text claim,
		// and the status code of the JSON claim for the same code afterwards.
		t.Parallel()

		// The device code is real and the attempt is open, so read as JSON this
		// claim would be told to keep waiting; what refuses it is the type alone.
		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		rec := sendTyped(t, handler, http.MethodPost, "/api/v1/pairing/claim",
			`{"deviceCode":`+quote(session.DeviceCode)+`}`, "text/plain;charset=UTF-8")
		assertRefusedBody(t, rec, "POST /api/v1/pairing/claim declared as text")

		if pending := claimPairing(t, handler, session.DeviceCode); pending.Code != http.StatusAccepted {
			t.Errorf("a JSON claim after the refused one = %d, want %d (body: %s) — the refusal "+
				"must not have spent the attempt", pending.Code, http.StatusAccepted, pending.Body)
		}
	})

	t.Run("empty pairing requests spend none of the address's budget", func(t *testing.T) {
		t.Parallel()

		// The empty-body twin of the text/plain scenarios above (#1565). A POST
		// with no body carries no Content-Type to refuse it by, so it used to slip
		// past that check, be counted, and only then be refused by the handler:
		// twenty of them, which any page can send, held the address at 429 on
		// every pairing route, the admin's approval included.
		routes := []struct {
			name string
			// target is the route posted to.
			target string
			// headers is the credential the caller presents: the admin token on
			// the two administration routes, so that what refuses the empty
			// request is its body rather than its credential, and nothing on the
			// two open ones.
			headers map[string]string
			// followUp is a well-formed JSON body for the same route, sent after
			// the empty ones from the same address.
			followUp string
			// wantFollowUp is the status that body answers with when nothing has
			// been counted: a pairing opened, or an unknown code looked up.
			wantFollowUp int
		}{
			{
				name:         "startPairing",
				target:       "/api/v1/pairing",
				headers:      map[string]string{},
				followUp:     `{"deviceName":"Kitchen tablet"}`,
				wantFollowUp: http.StatusCreated,
			},
			{
				name:         "claimPairing",
				target:       "/api/v1/pairing/claim",
				headers:      map[string]string{},
				followUp:     `{"deviceCode":"8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"}`,
				wantFollowUp: http.StatusNotFound,
			},
			{
				name:         "approvePairing with the admin token",
				target:       "/api/v1/admin/pairing/approve",
				headers:      map[string]string{"Authorization": "Bearer " + testAdminToken},
				followUp:     `{"userCode":"ZZZZ-ZZZZ"}`,
				wantFollowUp: http.StatusNotFound,
			},
			{
				name:         "previewPairing with the admin token",
				target:       "/api/v1/admin/pairing/preview",
				headers:      map[string]string{"Authorization": "Bearer " + testAdminToken},
				followUp:     `{"userCode":"ZZZZ-ZZZZ"}`,
				wantFollowUp: http.StatusNotFound,
			},
		}
		contentTypes := []struct {
			name string
			// contentType is what the empty request declares; empty sends no
			// Content-Type header at all.
			contentType string
		}{
			{name: "with no declared type", contentType: ""},
			{name: "declared as JSON", contentType: jsonContentType},
		}

		for _, route := range routes {
			for _, declared := range contentTypes {
				t.Run(route.name+", "+declared.name, func(t *testing.T) {
					// Attributes checked: the status code and Error.Code of each empty
					// request, and the status code of the JSON request from the same
					// address after them.
					t.Parallel()

					// The clock is held still so that the window cannot roll over
					// partway through and let the request past the burst in by luck.
					now := time.Now()
					handler := newHandler(t, api.Options{Now: func() time.Time { return now }})
					const address = "198.51.100.9:40000"

					// One past the burst: counted, the last of these would be a 429.
					for i := range pairingBurst + 1 {
						rec := sendWithHeaders(t, handler, http.MethodPost, route.target, "",
							declared.contentType, address, route.headers)
						assertRefusedBody(t, rec, "empty POST "+route.target+" "+strconv.Itoa(i+1))
					}

					rec := sendWithHeaders(t, handler, http.MethodPost, route.target, route.followUp,
						jsonContentType, address, route.headers)
					if rec.Code != route.wantFollowUp {
						t.Fatalf("a JSON POST %s after %d empty ones = %d, want %d (body: %s) — a "+
							"request refused for having no body must not be counted against its address",
							route.target, pairingBurst+1, rec.Code, route.wantFollowUp, rec.Body)
					}
				})
			}
		}
	})

	t.Run("an empty approval is refused for its body before its credential is checked", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code.
		t.Parallel()

		// The order the text/plain refusal already has: a body the handler would
		// never read is refused ahead of the credential, so a request that could
		// not have approved anything is not answered as a guess at the admin token.
		handler := newHandler(t, api.Options{})

		rec := sendWithHeaders(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve", "", "",
			"198.51.100.9:40000", map[string]string{"Authorization": "Bearer not-the-admin-token"})
		assertRefusedBody(t, rec, "an empty POST /api/v1/admin/pairing/approve with a wrong admin token")
	})

	t.Run("a pairing the index cannot record hands out no codes", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details, the
		// absence of either code from the body, and the operation the log names.
		t.Parallel()

		// A refusal here would be wrong twice over: a device told 400 stops asking
		// with a name it will never fix, and a device told 429 waits out a window
		// that changes nothing. What it is being told is that the server is broken.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})

		rec := sendWithUnreadableIndex(t, handler, http.MethodPost, "/api/v1/pairing",
			`{"deviceName":"Kitchen tablet"}`, "")
		assertInternalError(t, rec, recorded, "startPairing")
		// A failed attempt that still answered with codes would hand out a pair
		// nothing in the index is waiting for, and the device would poll them
		// until they expired.
		assertAbsent(t, rec, "userCode", "deviceCode", "expiresAt")
	})

	t.Run("a device code the contract's pattern could not have produced is refused before the index is touched", func(t *testing.T) {
		t.Parallel()

		// The contract's bound on deviceCode, checked by the handler or not at
		// all: the generated server is the non-strict one and validates no body.
		// What the bound buys is that a megabyte of nonsense is not hashed and
		// looked up; the length that actually matters is an entropy floor no
		// document can express.
		handler := newHandler(t, api.Options{})

		tests := []struct {
			name string
			// code is the deviceCode sent, chosen by length rather than content.
			code string
			// wantStatus and wantCode are the answer; a code inside the bound is
			// refused by the index rather than by the bound, and says so
			// differently.
			wantStatus int
			wantCode   string
			// wantDetail is the field the refusal names, empty where the answer is
			// a 404 that names nothing.
			wantDetail string
		}{
			{
				name:       "an empty code, which is what a client with an unset field sends",
				code:       "",
				wantStatus: http.StatusBadRequest,
				wantCode:   "invalid_request",
				wantDetail: "deviceCode",
			},
			{
				name:       "one character below the contract's minimum",
				code:       strings.Repeat("a", deviceCodeMinLength-1),
				wantStatus: http.StatusBadRequest,
				wantCode:   "invalid_request",
				wantDetail: "deviceCode",
			},
			{
				name:       "exactly the contract's minimum, which is a lookup rather than a refusal",
				code:       strings.Repeat("a", deviceCodeMinLength),
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
			{
				name:       "exactly the contract's maximum",
				code:       strings.Repeat("a", deviceCodeMaxLength),
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
			{
				name:       "one character past the contract's maximum",
				code:       strings.Repeat("a", deviceCodeMaxLength+1),
				wantStatus: http.StatusBadRequest,
				wantCode:   "invalid_request",
				wantDetail: "deviceCode",
			},
			{
				name:       "the minimum counted in characters, which is more than that many bytes",
				code:       strings.Repeat("ü", deviceCodeMinLength),
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code and Error.Details.
				t.Parallel()

				rec := claimPairing(t, handler, tc.code)
				if rec.Code != tc.wantStatus {
					t.Fatalf("POST /api/v1/pairing/claim = %d, want %d (body: %s)",
						rec.Code, tc.wantStatus, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got := body.Code; got != tc.wantCode {
					t.Errorf("Error.Code = %q, want %q", got, tc.wantCode)
				}
				switch {
				case tc.wantDetail == "" && body.Details != nil:
					t.Errorf("Error.Details = %q, want it omitted", *body.Details)
				case tc.wantDetail != "" && (body.Details == nil || *body.Details != tc.wantDetail):
					t.Errorf("Error.Details = %v, want %q", body.Details, tc.wantDetail)
				}
				// The refusal names the field and never its value: a code that was
				// long enough to be real is one an error body must not carry back.
				if tc.code != "" && strings.Contains(rec.Body.String(), tc.code) {
					t.Errorf("the refusal echoes the code it was given: %s", rec.Body)
				}
			})
		}
	})

	t.Run("an attempt that expires between the claim and the read behind it is a 404", func(t *testing.T) {
		// Attributes checked: the 202 while the clock is still, then the status
		// code, Error.Code, Error.Details and the absence of a deadline.
		t.Parallel()

		// A claim that finds an unapproved attempt answers 202, and the deadline
		// in that answer comes from a second statement against the reader pool.
		// Between the two the attempt can expire, and the handler has a branch for
		// it: the 404 is what the device's next poll would have got anyway, and
		// the alternative is a 202 carrying a deadline that has already passed.
		//
		// The clock is what puts the expiry in that gap, and the count is the
		// coupling worth naming: it answers `base` until the scenario arms it, so
		// newHandler's own pairing and the session below are minted against a
		// still clock, and from then on every reading after the first is past the
		// attempt's deadline. One reading belongs to the claim's conditional
		// write, the next to the read behind it. A claim that consulted the clock
		// twice would answer 202 here and fail this scenario rather than pass it
		// for the wrong reason.
		base := time.Now()
		armed := false
		readings := 0
		clock := func() time.Time {
			if !armed {
				return base
			}
			readings++
			if readings > 1 {
				return base.Add(2 * auth.MaxLifetime)
			}
			return base
		}

		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{
			AdminToken: testAdminToken,
			Now:        clock,
		})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})
		session := startSession(t, handler, "Kitchen tablet")

		if polled := claimPairing(t, handler, session.DeviceCode); polled.Code != http.StatusAccepted {
			t.Fatalf("the claim before the clock moves = %d, want %d (body: %s) — the scenario "+
				"needs an attempt that is genuinely still waiting",
				polled.Code, http.StatusAccepted, polled.Body)
		}

		armed = true
		rec := claimPairing(t, handler, session.DeviceCode)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("the claim whose read falls past the expiry = %d, want %d (body: %s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// The same answer an unknown code gets, with the same absence of a
		// reason: unknown, expired and already claimed are one response on
		// purpose.
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted — a detail here is the difference "+
				"between the three reasons a claim misses", *body.Details)
		}
		assertAbsent(t, rec, "expiresAt", "pollIntervalSeconds")
	})

	t.Run("a read the index will not answer behind a claim is a 500 rather than a wait", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, the absence of a
		// deadline and a poll interval from the body, and the operation the log
		// names.
		t.Parallel()

		// The other way the read behind a 202 can fail, and it is not the same
		// answer: an attempt that expired is gone and 404 is the truth, where an
		// index that would not answer says nothing about whether the attempt is
		// still there. A 404 here would end the polling loop of a device whose
		// pairing is still open and still approvable.
		//
		// The cancellation is driven from the clock for the reason the scenario
		// above injects one: it is the only place that runs between the claim's
		// verdict and the read behind it. The claim's own transaction has already
		// committed by the second reading, so what this breaks is exactly the one
		// statement under test.
		base := time.Now()
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		armed := false
		readings := 0
		clock := func() time.Time {
			if armed {
				readings++
				if readings == 2 {
					cancel()
				}
			}
			return base
		}

		logger, recorded := capturingLogger()
		db := openIndex(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{
			AdminToken: testAdminToken,
			Now:        clock,
		})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials, Logger: logger})
		session := startSession(t, handler, "Kitchen tablet")

		armed = true
		r := newBodyRequest(http.MethodPost, "/api/v1/pairing/claim",
			`{"deviceCode":`+quote(session.DeviceCode)+`}`, jsonContentType).WithContext(ctx)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)

		assertInternalError(t, rec, recorded, "claimPairing")
		// A 500 that still carried the pending shape would tell the device to
		// wait a poll interval it was never given.
		assertAbsent(t, rec, "expiresAt", "pollIntervalSeconds")
	})

	t.Run("a claim the index cannot answer at all is a 500 and never a 404", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details and the
		// operation the log names.
		t.Parallel()

		// The distinction this earns: a device that is told 404 gives up its code
		// and starts a pairing somebody has to approve again, so answering one
		// while the index is unreachable turns a passing fault into a person
		// walking to the television.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})
		const unissued = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"

		rec := sendWithUnreadableIndex(t, handler, http.MethodPost, "/api/v1/pairing/claim",
			`{"deviceCode":`+quote(unissued)+`}`, "")
		assertInternalError(t, rec, recorded, "claimPairing")
		if strings.Contains(rec.Body.String(), unissued) {
			t.Errorf("the failure echoes the code it was given: %s", rec.Body)
		}
	})

	t.Run("a user code outside the contract's bounds is refused, on what was typed", func(t *testing.T) {
		t.Parallel()

		// The bound is checked before normalisation, on what was sent, because it
		// describes what a person may type rather than what the comparison ends up
		// seeing. The two spaced cases below are the ones that say so: they carry
		// the same eight-character code and differ only in how much punctuation
		// was typed around it.
		handler := newHandler(t, api.Options{})

		tests := []struct {
			name       string
			code       string
			wantStatus int
			wantCode   string
			wantDetail string
		}{
			{
				name:       "one character below the contract's minimum",
				code:       strings.Repeat("A", userCodeMinLength-1),
				wantStatus: http.StatusBadRequest,
				wantCode:   "invalid_request",
				wantDetail: "userCode",
			},
			{
				name:       "exactly the contract's minimum, which is a lookup rather than a refusal",
				code:       strings.Repeat("A", userCodeMinLength),
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
			{
				name:       "exactly the contract's maximum, spaced out as a person might type it",
				code:       "KRPD9F4T" + strings.Repeat("-", userCodeMaxLength-8),
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
			{
				name:       "one character past the maximum, though it normalises to eight",
				code:       "KRPD9F4T" + strings.Repeat("-", userCodeMaxLength-7),
				wantStatus: http.StatusBadRequest,
				wantCode:   "invalid_request",
				wantDetail: "userCode",
			},
			{
				name:       "the maximum counted in characters, which is more than that many bytes",
				code:       strings.Repeat("ü", userCodeMaxLength),
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code and Error.Details.
				t.Parallel()

				rec := approvePairing(t, handler, tc.code)
				if rec.Code != tc.wantStatus {
					t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
						rec.Code, tc.wantStatus, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got := body.Code; got != tc.wantCode {
					t.Errorf("Error.Code = %q, want %q", got, tc.wantCode)
				}
				switch {
				case tc.wantDetail == "" && body.Details != nil:
					t.Errorf("Error.Details = %q, want it omitted", *body.Details)
				case tc.wantDetail != "" && (body.Details == nil || *body.Details != tc.wantDetail):
					t.Errorf("Error.Details = %v, want %q", body.Details, tc.wantDetail)
				}
			})
		}
	})

	t.Run("a code naming more than one open attempt is refused rather than resolved", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details, and
		// DeviceList.Total afterwards.
		t.Parallel()

		// What the contract requires of an ambiguous code, and what makes it worth
		// asserting even though the index makes it unreachable today: approving
		// one of two attempts sharing a code hands a token to whichever device is
		// not the one in the room, and nothing about the response would say so.
		// The fixture drops that index — see duplicateUserCode — so this is the
		// handler's answer to the state a relaxed schema would allow.
		db, path := openIndexAt(t)
		credentials := newAuth(t, db, storagetest.DiscardLogger(),
			auth.Options{AdminToken: testAdminToken})
		handler := newHandler(t, api.Options{DB: db, Auth: credentials})
		session := startSession(t, handler, "Kitchen tablet")
		duplicateUserCode(t, path)

		rec := approvePairing(t, handler, session.UserCode)
		if rec.Code != http.StatusConflict {
			t.Fatalf("approving an ambiguous code = %d, want %d (body: %s) — resolving it by "+
				"picking one attempt pairs a device nobody in the room is holding",
				rec.Code, http.StatusConflict, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "conflict"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted", *body.Details)
		}

		// The refusal has to leave nothing behind: approving mints the device the
		// token will be issued to, so an ambiguous approval that got half way
		// would leave a device row an operator has to find and revoke.
		listed := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", "Bearer "+testAdminToken)
		if listed.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/admin/devices = %d, want %d (body: %s)",
				listed.Code, http.StatusOK, listed.Body)
		}
		var list gen.DeviceList
		decodeJSON(t, listed, &list)
		if got, want := list.Total, 1; got != want {
			t.Errorf("DeviceList.Total = %d, want %d — the refused approval minted a device", got, want)
		}
	})

	t.Run("an approval the index cannot record mints nothing", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, the operation the log
		// names, and the status of a claim for the attempt afterwards.
		t.Parallel()

		// A 404 or a 409 here would tell an operator standing at the device that
		// the code they read aloud is wrong or already used, and the next thing
		// they do is start the pairing again. The 500 says the code is fine and
		// the server is not.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})
		session := startSession(t, handler, "Kitchen tablet")

		rec := sendWithUnreadableIndex(t, handler, http.MethodPost, "/api/v1/admin/pairing/approve",
			`{"userCode":`+quote(session.UserCode)+`}`, "Bearer "+testAdminToken)
		assertInternalError(t, rec, recorded, "approvePairing")

		// The attempt is still waiting rather than half-approved: a 202 here says
		// no device was minted and the code the household is holding still works.
		claim := claimPairing(t, handler, session.DeviceCode)
		if claim.Code != http.StatusAccepted {
			t.Errorf("claiming after the failed approval = %d, want %d (body: %s) — an approval "+
				"that failed must leave the attempt exactly as it found it",
				claim.Code, http.StatusAccepted, claim.Body)
		}
	})

	t.Run("a device list the index cannot answer is a 500 and never an empty list", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, the absence of `items`
		// and `total`, and the operation the log names.
		t.Parallel()

		// An empty list is a statement — nothing is paired — and it is the one an
		// operator acts on by re-pairing every device in the house. A read that
		// failed has to say so.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})

		rec := sendWithUnreadableIndex(t, handler, http.MethodGet, "/api/v1/admin/devices",
			"", "Bearer "+testAdminToken)
		assertInternalError(t, rec, recorded, "listDevices")
		assertAbsent(t, rec, "items", "total")
	})

	t.Run("a revocation the index cannot record leaves the token working", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, the operation the log
		// names, and the status of the revoked device's next request.
		t.Parallel()

		// The one refusal in this file where reporting success would be actively
		// dangerous: an operator revoking a device that has left the house and
		// being told 204 stops looking, and the token keeps working. So the answer
		// is a 500, and the assertion below is that the answer was true.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})
		paired := harness(t, handler)

		rec := sendWithUnreadableIndex(t, handler, http.MethodDelete,
			"/api/v1/admin/devices/"+paired.device.ID, "", "Bearer "+testAdminToken)
		assertInternalError(t, rec, recorded, "revokeDevice")

		if next := doAs(t, handler, http.MethodGet, "/api/v1/movies",
			"Bearer "+paired.deviceToken); next.Code != http.StatusOK {
			t.Errorf("the device's next request after the failed revocation = %d, want %d (body: "+
				"%s) — the 500 said the revocation did not happen, and it has to be true",
				next.Code, http.StatusOK, next.Body)
		}
	})

	t.Run("a device name is bounded in characters rather than in bytes", func(t *testing.T) {
		// Attributes checked: the status code for a name of the maximum length in
		// non-ASCII characters, and the status code and Error.Details for one
		// character more.
		t.Parallel()

		// JSON Schema's maxLength counts characters, so this is what the contract
		// promised every generated client. A byte count would refuse a
		// sixty-four-character name in German or Japanese that the client's own
		// validation had just approved — and would do it only for households that
		// do not name their devices in ASCII.
		handler := newHandler(t, api.Options{})

		atBound := strings.Repeat("ü", deviceNameMaxLength)
		if rec := startPairing(t, handler, atBound); rec.Code != http.StatusCreated {
			t.Errorf("POST /api/v1/pairing with a %d-character name of %d bytes = %d, want %d "+
				"(body: %s)", deviceNameMaxLength, len(atBound), rec.Code, http.StatusCreated, rec.Body)
		}

		rec := startPairing(t, handler, strings.Repeat("ü", deviceNameMaxLength+1))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /api/v1/pairing with a name one character past the bound = %d, want %d "+
				"(body: %s)", rec.Code, http.StatusBadRequest, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if body.Details == nil || *body.Details != "deviceName" {
			t.Errorf("Error.Details = %v, want %q", body.Details, "deviceName")
		}
	})

	t.Run("a claim from an address the pairing was not started from is refused", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of a claim from a second
		// address, the absence of a deadline and a poll interval from that body, and
		// the status code, DeviceToken.Token and Device.Id of the claim the starting
		// address then makes.
		t.Parallel()

		// The replay window issue #83 closes, asserted at the only layer that can
		// show it end to end: the device code leaves the server once, in
		// startPairing's response, over the plain HTTP LAN ADR 0006 accepts. Whoever
		// captures it waits for the household to approve and claims first; the real
		// device gets a 404, follows the contract's advice and pairs again, and the
		// theft passes for a glitch.
		//
		// internal/auth and internal/storage each pin their own half of the binding.
		// What only this layer can pin is that the address reaching them is derived
		// from the request at both ends — a handler that passed a constant, or
		// derived the claim's address differently from the start's, would satisfy
		// both of those suites and none of this.
		const (
			// The address the device pairs from, twice, on two connections: the port
			// differs because a caller gets a new one per connection, and counting
			// those would be counting nothing.
			startedFrom = "192.0.2.44:51234"
			claimedFrom = "192.0.2.44:51999"
			// A different host on the same LAN. This is the captured-code replay.
			elsewhere = "198.51.100.9:40000"
		)

		handler := newHandler(t, api.Options{})

		started := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing",
			`{"deviceName":"Hallway display"}`, startedFrom)
		if started.Code != http.StatusCreated {
			t.Fatalf("POST /api/v1/pairing = %d, want %d (body: %s)",
				started.Code, http.StatusCreated, started.Body)
		}
		var session gen.PairingSession
		decodeJSON(t, started, &session)

		// Not address-bound before approval: polling from elsewhere still gets
		// the pending answer, since the binding takes effect only where the
		// token is handed over. This is what tells a captured code is live
		// apart from claiming it — a pre-existing property this change leaves
		// alone.
		polled := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing/claim",
			`{"deviceCode":`+quote(session.DeviceCode)+`}`, elsewhere)
		if polled.Code != http.StatusAccepted {
			t.Fatalf("POST /api/v1/pairing/claim from %s, before approval = %d, want %d (body: %s)",
				elsewhere, polled.Code, http.StatusAccepted, polled.Body)
		}

		approval := approvePairing(t, handler, session.UserCode)
		if approval.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
				approval.Code, http.StatusOK, approval.Body)
		}
		var approved gen.Device
		decodeJSON(t, approval, &approved)

		stolen := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing/claim",
			`{"deviceCode":`+quote(session.DeviceCode)+`}`, elsewhere)

		// The same 404 an unknown or expired code gets, and for the same reason: a
		// caller working through captured codes must not be able to tell which of
		// them named a real attempt.
		if stolen.Code != http.StatusNotFound {
			t.Fatalf("POST /api/v1/pairing/claim from %s, against an attempt started at %s = %d, "+
				"want %d (body: %s)", elsewhere, startedFrom, stolen.Code, http.StatusNotFound,
				stolen.Body)
		}
		var refusal gen.Error
		decodeJSON(t, stolen, &refusal)
		if got, want := refusal.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// A 202 carries these two and a 404 carries neither. Asserting their absence
		// is what says the refusal is not a "keep polling" wearing a 404: either
		// would tell the holder of the code that it names a live attempt.
		refused := decodeObject(t, stolen)
		for _, field := range []string{"expiresAt", "pollIntervalSeconds"} {
			if _, present := refused[field]; present {
				t.Errorf("the refusal carries %q, want it absent — that field only exists on the "+
					"202 a waiting device gets, and its presence would confirm the code names a "+
					"real attempt", field)
			}
		}

		// The device that actually started the pairing, back on a fresh connection
		// and therefore a fresh port, completes it. This is both halves of the
		// property in one request: the refusal above consumed nothing, and the
		// address is compared on the host alone rather than on host and port — which
		// would refuse every honest second request there is.
		claimed := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing/claim",
			`{"deviceCode":`+quote(session.DeviceCode)+`}`, claimedFrom)
		if claimed.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/pairing/claim from %s, having started at %s = %d, want %d "+
				"(body: %s) — the two differ only in the ephemeral port, and a device gets a new "+
				"one per connection", claimedFrom, startedFrom, claimed.Code, http.StatusOK,
				claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)
		if issued.Token == "" {
			t.Error("DeviceToken.Token is empty on the claim that succeeded")
		}
		if got, want := issued.Device.Id, approved.Id; got != want {
			t.Errorf("DeviceToken.Device.Id = %q, want %q", got, want)
		}
	})
}

// operatorAddr is the RemoteAddr the operator issues pairings from: a host on
// the LAN outside every /64 the scenarios below fill.
const operatorAddr = "192.0.2.10:40000"

// issuedPairing is the body issuePairing answers 201 with.
//
// A hand-written mirror of gen.IssuedPairing, kept from before the generated
// tree carried the operation. Decoding into it still pins the wire field names
// independently of the generated struct tags, so a rename in the contract that
// regenerated both sides consistently would still fail here. Its device is the
// contract's Device, the same object listDevices and approvePairing return.
type issuedPairing struct {
	// DeviceCode is the code the new device redeems through claimPairing.
	DeviceCode string `json:"deviceCode"`
	// ExpiresAt is when that code stops being accepted.
	ExpiresAt time.Time `json:"expiresAt"`
	// Device is the device the code will pair.
	Device gen.Device `json:"device"`
}

// sendFromAs is sendFrom presenting exactly the credential it is given, which
// may be none.
func sendFromAs(
	t *testing.T,
	handler http.Handler,
	method, target, body, authorization, remoteAddr string,
) *httptest.ResponseRecorder {
	t.Helper()

	r := newBodyRequest(method, target, body, bodyContentType(body))
	r.RemoteAddr = remoteAddr
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// issuePairing asks the server, as the operator, to issue a pairing for a
// device calling itself deviceName, and returns the recorded response without
// asserting anything about it.
func issuePairing(t *testing.T, handler http.Handler, deviceName string) *httptest.ResponseRecorder {
	t.Helper()

	return sendFromAs(t, handler, http.MethodPost, "/api/v1/admin/pairing",
		`{"deviceName":`+quote(deviceName)+`}`, "Bearer "+testAdminToken, operatorAddr)
}

// issueSession issues a pairing and returns what the server issued, failing
// the test if it would not issue one.
func issueSession(t *testing.T, handler http.Handler, deviceName string) issuedPairing {
	t.Helper()

	rec := issuePairing(t, handler, deviceName)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/admin/pairing = %d, want %d (body: %s)",
			rec.Code, http.StatusCreated, rec.Body)
	}
	var issued issuedPairing
	decodeJSON(t, rec, &issued)
	return issued
}

// listedDevices reads the device list as the operator sees it.
func listedDevices(t *testing.T, handler http.Handler) gen.DeviceList {
	t.Helper()

	rec := doAs(t, handler, http.MethodGet, "/api/v1/admin/devices", "Bearer "+testAdminToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/devices = %d, want %d (body: %s)",
			rec.Code, http.StatusOK, rec.Body)
	}
	var list gen.DeviceList
	decodeJSON(t, rec, &list)
	return list
}

// indexRows counts the rows of a table in the index at path, over a connection
// of the test's own. It is how a scenario whose server answers every admin
// request with 401 can still say that nothing was written.
func indexRows(t *testing.T, path, table string) int {
	t.Helper()

	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("opening a second connection to the index: %v", err)
	}
	defer raw.Close()

	var count int
	if err := raw.QueryRowContext(t.Context(), `SELECT count(*) FROM `+table).Scan(&count); err != nil {
		t.Fatalf("counting %s: %v", table, err)
	}
	return count
}

// addressesIn returns n distinct IPv6 addresses inside one /64, each as a
// RemoteAddr with a port. prefix is that /64's leading hextets without a
// trailing colon, such as "2001:db8:1", so every address shares one address
// group under storage's grouping.
func addressesIn(prefix string, n int) []string {
	addrs := make([]string, 0, n)
	for i := range n {
		addrs = append(addrs, "["+prefix+"::a"+strconv.Itoa(i+1)+"]:40000")
	}
	return addrs
}

// TestIssuePairing checks the operator's pairing path around both caps on open
// attempts. See the file header, scenarios 29 to 34.
func TestIssuePairing(t *testing.T) {
	t.Parallel()

	t.Run("an operator pairs a device while the caps refuse everyone else", func(t *testing.T) {
		t.Parallel()

		// Issue #362's reproduction, at defaults. Every household device shares
		// one delegated /64, so four attempts from it — a flooding host rotating
		// SLAAC addresses, or four honest devices — refuse the fifth whoever it
		// is; and sixteen across four blocks refuse anyone at all. The operator
		// pairing a new device through issuePairing is what must still work in
		// both.
		var acrossFour []string
		for _, prefix := range []string{"2001:db8:1", "2001:db8:2", "2001:db8:3", "2001:db8:4"} {
			acrossFour = append(acrossFour, addressesIn(prefix, auth.DefaultMaxOpenAttemptsPerAddressGroup)...)
		}

		tests := []struct {
			name string
			// opened is the RemoteAddr of every startPairing that fills the caps.
			opened []string
			// refused is the RemoteAddr of the startPairing those leave no room for.
			refused string
		}{
			{
				name:    "one /64 holding its whole share",
				opened:  addressesIn("2001:db8:1", auth.DefaultMaxOpenAttemptsPerAddressGroup),
				refused: "[2001:db8:1::b]:40000",
			},
			{
				name:    "the household ceiling reached across four /64s",
				opened:  acrossFour,
				refused: "[2001:db8:5::b]:40000",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status of each startPairing; the 201,
				// deviceCode, expiresAt, device.id, device.name and pairedAt's
				// absence; the 200, Token and Device.Id of the claim; Total and the
				// listed ids; and the status of a request carrying the token.
				t.Parallel()

				handler := newHandler(t, api.Options{})

				for _, addr := range tc.opened {
					rec := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing",
						`{"deviceName":"Somebody's phone"}`, addr)
					if rec.Code != http.StatusCreated {
						t.Fatalf("POST /api/v1/pairing from %s = %d, want %d (body: %s)",
							addr, rec.Code, http.StatusCreated, rec.Body)
					}
				}
				refused := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing",
					`{"deviceName":"Hallway display"}`, tc.refused)
				if refused.Code != http.StatusTooManyRequests {
					t.Fatalf("POST /api/v1/pairing from %s = %d, want %d (body: %s) — the scenario "+
						"needs ordinary pairing closed", tc.refused, refused.Code,
						http.StatusTooManyRequests, refused.Body)
				}

				before := time.Now()
				rec := issuePairing(t, handler, "Hallway display")
				if rec.Code != http.StatusCreated {
					t.Fatalf("POST /api/v1/admin/pairing with ordinary pairing closed = %d, want %d "+
						"(body: %s) — the operator's path is the one neither cap applies to",
						rec.Code, http.StatusCreated, rec.Body)
				}
				var issued issuedPairing
				decodeJSON(t, rec, &issued)

				if !contractDeviceCode.MatchString(issued.DeviceCode) {
					t.Errorf("deviceCode = %q, which the contract's pattern refuses — claimPairing "+
						"would turn it away at the edge", issued.DeviceCode)
				}
				if !issued.ExpiresAt.After(before) || issued.ExpiresAt.After(before.Add(auth.MaxLifetime)) {
					t.Errorf("expiresAt = %s, want a time after %s and no more than %s past it",
						issued.ExpiresAt, before, auth.MaxLifetime)
				}
				if issued.Device.Id == "" {
					t.Error("device.id is empty; it is how the operator revokes a code handed to the " +
						"wrong device")
				}
				if got, want := issued.Device.Name, "Hallway display"; got != want {
					t.Errorf("device.name = %q, want %q", got, want)
				}
				if device, ok := decodeObject(t, rec)["device"].(map[string]any); !ok {
					t.Errorf("the response carries no device object: %s", rec.Body)
				} else if value, present := device["pairedAt"]; present && value != nil {
					t.Errorf("device.pairedAt = %v, want it absent until the code is claimed", value)
				}

				// From inside the flooded block and on an address that issued
				// nothing: the code is the capability, not where it is presented.
				claimed := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing/claim",
					`{"deviceCode":`+quote(issued.DeviceCode)+`}`, "[2001:db8:1::c]:40000")
				if claimed.Code != http.StatusOK {
					t.Fatalf("POST /api/v1/pairing/claim with the issued code = %d, want %d (body: %s)",
						claimed.Code, http.StatusOK, claimed.Body)
				}
				var token gen.DeviceToken
				decodeJSON(t, claimed, &token)
				if token.Token == "" {
					t.Error("DeviceToken.Token is empty on the claim of an issued code")
				}
				if got, want := token.Device.Id, issued.Device.Id; got != want {
					t.Errorf("DeviceToken.Device.Id = %q, want %q", got, want)
				}

				list := listedDevices(t, handler)
				if got, want := list.Total, 2; got != want {
					t.Errorf("DeviceList.Total = %d, want %d — the harness's device and the issued one",
						got, want)
				}
				var listed bool
				for _, device := range list.Items {
					if device.Id == issued.Device.Id {
						listed = true
					}
				}
				if !listed {
					t.Errorf("DeviceList.Items = %v, want it to carry the issued device %q",
						list.Items, issued.Device.Id)
				}

				if next := doAs(t, handler, http.MethodGet, "/api/v1/movies",
					"Bearer "+token.Token); next.Code != http.StatusOK {
					t.Errorf("GET /api/v1/movies with the token the issued code paired = %d, want %d "+
						"(body: %s)", next.Code, http.StatusOK, next.Body)
				}
			})
		}
	})

	t.Run("a caller without the admin token issues nothing", func(t *testing.T) {
		t.Parallel()

		// Issuing mints an approved pairing, which is a device token one claim
		// away. It is therefore the admin token's to ask for and nobody else's —
		// a paired device included, which must not be able to vouch for another.
		tests := []struct {
			name string
			// configured is the admin token the server holds, empty for none.
			configured string
			// authorization returns the header sent, given the harness's handler.
			authorization func(t *testing.T, handler http.Handler) string
			// want is the status the request is refused with.
			want int
		}{
			{
				name:          "no Authorization header at all",
				configured:    testAdminToken,
				authorization: func(*testing.T, http.Handler) string { return "" },
				want:          http.StatusUnauthorized,
			},
			{
				name:          "a wrong admin token",
				configured:    testAdminToken,
				authorization: func(*testing.T, http.Handler) string { return "Bearer not-the-admin-token" },
				want:          http.StatusUnauthorized,
			},
			{
				name:       "a paired device's token",
				configured: testAdminToken,
				authorization: func(t *testing.T, handler http.Handler) string {
					return "Bearer " + harness(t, handler).deviceToken
				},
				want: http.StatusForbidden,
			},
			{
				// The fail-closed deployment: no admin token configured refuses every
				// administration request, so nothing can be issued either.
				name:          "the admin token, against a server configured with none",
				configured:    "",
				authorization: func(*testing.T, http.Handler) string { return "Bearer " + testAdminToken },
				want:          http.StatusUnauthorized,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, and the rows in
				// pairing_attempt and device before and after.
				t.Parallel()

				db, path := openIndexAt(t)
				credentials := newAuth(t, db, storagetest.DiscardLogger(),
					auth.Options{AdminToken: tc.configured})
				handler := newHandler(t, api.Options{DB: db, Auth: credentials})

				attempts, devices := indexRows(t, path, "pairing_attempt"), indexRows(t, path, "device")

				rec := sendFromAs(t, handler, http.MethodPost, "/api/v1/admin/pairing",
					`{"deviceName":"Hallway display"}`, tc.authorization(t, handler), operatorAddr)
				if rec.Code != tc.want {
					t.Fatalf("POST /api/v1/admin/pairing with %s = %d, want %d (body: %s)",
						tc.name, rec.Code, tc.want, rec.Body)
				}
				if got := indexRows(t, path, "pairing_attempt"); got != attempts {
					t.Errorf("pairing_attempt holds %d rows after the refusal, want %d", got, attempts)
				}
				if got := indexRows(t, path, "device"); got != devices {
					t.Errorf("device holds %d rows after the refusal, want %d", got, devices)
				}
			})
		}
	})

	t.Run("a device name the server will not take is refused", func(t *testing.T) {
		t.Parallel()

		// The same two bounds startPairing enforces, on the same scrubbed name:
		// this is the name the operator's device list will show, and an
		// operator's own typo is no reason to store one blank or one that
		// reorders itself on screen.
		tests := []struct {
			name string
			body string
			// detail is the field the refusal names, empty where a body that would
			// not decode has no one field to blame.
			detail string
		}{
			{
				name:   "an empty name",
				body:   `{"deviceName":""}`,
				detail: "deviceName",
			},
			{
				name:   "a name of only whitespace",
				body:   `{"deviceName":"   "}`,
				detail: "deviceName",
			},
			{
				name:   "a name of only bidi-formatting characters, which scrubs to nothing",
				body:   `{"deviceName":` + quote(rightToLeftOverride+leftToRightMark) + `}`,
				detail: "deviceName",
			},
			{
				// Survives the scrub as a non-empty string and still draws nothing
				// on the device list; refused on the operator's route the same way
				// the device's own is (#369).
				name:   "a name of only a zero-width joiner, which scrubs to nothing visible",
				body:   `{"deviceName":` + quote(zeroWidthJoiner) + `}`,
				detail: "deviceName",
			},
			{
				name:   "a name one character past the contract's bound",
				body:   `{"deviceName":"` + strings.Repeat("a", deviceNameMaxLength+1) + `"}`,
				detail: "deviceName",
			},
			{
				name: "a field the request object does not declare",
				body: `{"deviceName":"Hallway display","deviceCode":"8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"}`,
			},
			{
				name: "a body that is not JSON at all",
				body: `deviceName=Hallway display`,
			},
			{
				name: "no body, which the operation requires",
				body: ``,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code, Error.Details and
				// the rows in device afterwards.
				t.Parallel()

				db, path := openIndexAt(t)
				handler := newHandler(t, api.Options{DB: db})

				rec := sendFromAs(t, handler, http.MethodPost, "/api/v1/admin/pairing", tc.body,
					"Bearer "+testAdminToken, operatorAddr)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("POST /api/v1/admin/pairing = %d, want %d (body: %s)",
						rec.Code, http.StatusBadRequest, rec.Body)
				}
				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				switch {
				case tc.detail == "" && body.Details != nil:
					t.Errorf("Error.Details = %q, want it omitted — a body that would not decode "+
						"has no one field to blame", *body.Details)
				case tc.detail != "" && (body.Details == nil || *body.Details != tc.detail):
					t.Errorf("Error.Details = %v, want %q", body.Details, tc.detail)
				}
				// Only the harness's own device: a refused issue mints nothing.
				if got, want := indexRows(t, path, "device"), 1; got != want {
					t.Errorf("device holds %d rows after the refusal, want %d", got, want)
				}
			})
		}

		t.Run("a name of exactly the maximum length is accepted", func(t *testing.T) {
			// Attributes checked: the status code for a name at the bound.
			t.Parallel()

			handler := newHandler(t, api.Options{})
			if rec := issuePairing(t, handler, strings.Repeat("a", deviceNameMaxLength)); rec.Code != http.StatusCreated {
				t.Errorf("POST /api/v1/admin/pairing with a %d-character name = %d, want %d (body: %s)",
					deviceNameMaxLength, rec.Code, http.StatusCreated, rec.Body)
			}
		})
	})

	t.Run("an issued code is collected once, and revoking its device ends it", func(t *testing.T) {
		t.Parallel()

		// Bound to no address, an issued code is limited by being single-use,
		// by its expiry and by the operator revoking the device it names. The
		// first two leave a copy worth nothing once the real device has claimed;
		// the third is how an operator takes back a code handed to the wrong
		// device before it claims.
		t.Run("a second claim is refused like an unknown code", func(t *testing.T) {
			// Attributes checked: the 200 of the first claim, and the status code and
			// Error.Code of the second.
			t.Parallel()

			handler := newHandler(t, api.Options{})
			issued := issueSession(t, handler, "Hallway display")

			if first := claimPairing(t, handler, issued.DeviceCode); first.Code != http.StatusOK {
				t.Fatalf("the first claim = %d, want %d (body: %s)", first.Code, http.StatusOK, first.Body)
			}
			again := sendFrom(t, handler, http.MethodPost, "/api/v1/pairing/claim",
				`{"deviceCode":`+quote(issued.DeviceCode)+`}`, "198.51.100.9:40000")
			if again.Code != http.StatusNotFound {
				t.Fatalf("the second claim of an issued code = %d, want %d (body: %s)",
					again.Code, http.StatusNotFound, again.Body)
			}
			var body gen.Error
			decodeJSON(t, again, &body)
			if got, want := body.Code, "not_found"; got != want {
				t.Errorf("Error.Code = %q, want %q", got, want)
			}
		})

		t.Run("revoking the issued device before it claims takes the code with it", func(t *testing.T) {
			// Attributes checked: the 204 of the revocation, and the status code of
			// the claim after it.
			t.Parallel()

			handler := newHandler(t, api.Options{})
			issued := issueSession(t, handler, "Hallway display")

			if undo := doAs(t, handler, http.MethodDelete, "/api/v1/admin/devices/"+issued.Device.Id,
				"Bearer "+testAdminToken); undo.Code != http.StatusNoContent {
				t.Fatalf("revoking the issued device = %d, want %d (body: %s)",
					undo.Code, http.StatusNoContent, undo.Body)
			}
			if claim := claimPairing(t, handler, issued.DeviceCode); claim.Code != http.StatusNotFound {
				t.Errorf("claiming an issued code whose device was revoked = %d, want %d (body: %s)",
					claim.Code, http.StatusNotFound, claim.Body)
			}
		})
	})

	t.Run("issuing is not rate-limited", func(t *testing.T) {
		// Attributes checked: the status code of each issue, and DeviceList.Total
		// afterwards.
		t.Parallel()

		// The pairing rate limit bounds guessing by callers with no credential,
		// and the contract declares no 429 on this operation. An operator pairing
		// a houseful of devices from one machine in one sitting is the case this
		// path exists for. The clock is held still so every request falls in one
		// window.
		now := time.Now()
		handler := newHandler(t, api.Options{Now: func() time.Time { return now }})

		const issues = pairingBurst + 5
		for i := range issues {
			rec := issuePairing(t, handler, "Device "+strconv.Itoa(i+1))
			if rec.Code != http.StatusCreated {
				t.Fatalf("issue %d of %d from one address in one window = %d, want %d (body: %s)",
					i+1, issues, rec.Code, http.StatusCreated, rec.Body)
			}
		}
		if got, want := listedDevices(t, handler).Total, issues+1; got != want {
			t.Errorf("DeviceList.Total = %d, want %d — the harness's device and every issued one",
				got, want)
		}
	})

	t.Run("an issue the index cannot record hands out no code", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details, the
		// operation the log names, and the absence of deviceCode, expiresAt and
		// device from the body.
		t.Parallel()

		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})

		rec := sendWithUnreadableIndex(t, handler, http.MethodPost, "/api/v1/admin/pairing",
			`{"deviceName":"Hallway display"}`, "Bearer "+testAdminToken)
		assertInternalError(t, rec, recorded, "issuePairing")
		// A code handed out for a row that was never written would be one the
		// device claims until it gives up.
		assertAbsent(t, rec, "deviceCode", "expiresAt", "device")
	})
}

const (
	// proxyAddr is the RemoteAddr of a reverse proxy inside proxyPrefix: a Home
	// Assistant ingress proxy on the supervisor network, with an ephemeral port.
	proxyAddr = "172.30.32.2:50000"
	// forwardedA and forwardedB are two household devices behind that proxy.
	forwardedA = "203.0.113.7"
	forwardedB = "198.51.100.9"
	// directAddr is a LAN host reaching the server without the proxy, outside
	// proxyPrefix, so whatever forwarded-for header it writes is its own.
	directAddr = "192.0.2.66:40000"
)

// proxyPrefix is the trusted-proxy range the scenarios below configure.
var proxyPrefix = netip.MustParsePrefix("172.30.32.0/23")

// sendForwarded sends one unauthenticated POST from remoteAddr, carrying one
// X-Forwarded-For header line per entry of forwardedFor — none when it is
// empty, which is a request the proxy forwarded without naming anyone.
func sendForwarded(
	t *testing.T,
	handler http.Handler,
	target, body, remoteAddr string,
	forwardedFor ...string,
) *httptest.ResponseRecorder {
	t.Helper()

	r := newBodyRequest(http.MethodPost, target, body, bodyContentType(body))
	r.RemoteAddr = remoteAddr
	for _, line := range forwardedFor {
		r.Header.Add("X-Forwarded-For", line)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// TestPairingBehindAProxy checks that the pairing routes attribute a request
// forwarded by a trusted proxy to the client it names, at the rate limit and at
// the #83 claim binding alike, and that an identity proxy is not thereby one.
// See the file header, scenarios 35, 36 and 39.
func TestPairingBehindAProxy(t *testing.T) {
	t.Parallel()

	t.Run("each forwarded client has its own pairing budget, and only behind a trusted proxy", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			trusted []netip.Prefix
			// identity is Options.IdentityProxies, the peers whose Home
			// Assistant identity is believed; nil for none.
			identity   []netip.Prefix
			remoteAddr string
			// wantOther is the status of a claim forwarded for forwardedB once
			// forwardedA has spent the whole burst: 404 is a budget of its own
			// (the code is unknown), 429 is forwardedA's budget shared.
			wantOther int
		}{
			{
				// Without this, every device behind an ingress proxy shares the
				// proxy's one budget, and one household member pairing twice
				// throttles everyone else.
				name:       "behind a trusted proxy a second client is not throttled by the first",
				trusted:    []netip.Prefix{proxyPrefix},
				remoteAddr: proxyAddr,
				wantOther:  http.StatusNotFound,
			},
			{
				// The default: the header is something a caller writes, and a
				// fresh budget per name written would unbind the limit entirely.
				name:       "with no proxy trusted the header buys no second budget",
				trusted:    nil,
				remoteAddr: proxyAddr,
				wantOther:  http.StatusTooManyRequests,
			},
			{
				name:       "a peer outside the trusted prefix buys no second budget with the header",
				trusted:    []netip.Prefix{proxyPrefix},
				remoteAddr: directAddr,
				wantOther:  http.StatusTooManyRequests,
			},
			{
				// Issue #1584: believing a peer's identity headers is not
				// believing its X-Forwarded-For. The two lists are independent.
				name:       "an identity proxy that is not a trusted proxy buys no second budget with the header",
				trusted:    nil,
				identity:   []netip.Prefix{proxyPrefix},
				remoteAddr: proxyAddr,
				wantOther:  http.StatusTooManyRequests,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status of each claim across forwardedA's
				// burst and the one past it, and the status of a claim forwarded
				// for forwardedB in the same window.
				t.Parallel()

				now := time.Now()
				handler := newHandler(t, api.Options{
					Now:             func() time.Time { return now },
					TrustedProxies:  tc.trusted,
					IdentityProxies: tc.identity,
				})

				// Polls of an unknown code, for the reason scenario 11 gives: they
				// spend the limiter exactly as a real poll does and open nothing.
				const unknownCode = "8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"
				body := `{"deviceCode":` + quote(unknownCode) + `}`
				for i := range pairingBurst {
					rec := sendForwarded(t, handler, "/api/v1/pairing/claim", body, tc.remoteAddr, forwardedA)
					if rec.Code != http.StatusNotFound {
						t.Fatalf("claim %d forwarded for %s = %d, want %d (body: %s)",
							i+1, forwardedA, rec.Code, http.StatusNotFound, rec.Body)
					}
				}
				if rec := sendForwarded(t, handler, "/api/v1/pairing/claim", body, tc.remoteAddr,
					forwardedA); rec.Code != http.StatusTooManyRequests {
					t.Fatalf("claim %d forwarded for %s = %d, want %d — one client's burst is still "+
						"bounded (body: %s)", pairingBurst+1, forwardedA, rec.Code,
						http.StatusTooManyRequests, rec.Body)
				}

				other := sendForwarded(t, handler, "/api/v1/pairing/claim", body, tc.remoteAddr, forwardedB)
				if other.Code != tc.wantOther {
					t.Errorf("a claim from %s forwarded for %s, after %s spent its burst = %d, want %d "+
						"(body: %s)", tc.remoteAddr, forwardedB, forwardedA, other.Code, tc.wantOther,
						other.Body)
				}
			})
		}
	})

	t.Run("a pairing opened for one forwarded client is claimed by that client alone", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of a claim forwarded
		// for forwardedB, the status of a claim from the proxy with no header and
		// of a direct claim naming forwardedA, then the status code,
		// DeviceToken.Token and Device.Id of the claim forwarded for forwardedA.
		t.Parallel()

		// Scenario 24's replay, moved behind the proxy. Were the binding still
		// on RemoteAddr, every device behind the proxy would share one address
		// and a code captured from any of them could be claimed by any other —
		// the #83 hole reopened for exactly the deployment this issue enables.
		handler := newHandler(t, api.Options{TrustedProxies: []netip.Prefix{proxyPrefix}})

		started := sendForwarded(t, handler, "/api/v1/pairing",
			`{"deviceName":"Hallway display"}`, proxyAddr, forwardedA)
		if started.Code != http.StatusCreated {
			t.Fatalf("POST /api/v1/pairing forwarded for %s = %d, want %d (body: %s)",
				forwardedA, started.Code, http.StatusCreated, started.Body)
		}
		var session gen.PairingSession
		decodeJSON(t, started, &session)

		approval := approvePairing(t, handler, session.UserCode)
		if approval.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
				approval.Code, http.StatusOK, approval.Body)
		}
		var approved gen.Device
		decodeJSON(t, approval, &approved)

		claim := `{"deviceCode":` + quote(session.DeviceCode) + `}`

		// Fatal rather than an error: a claim that wrongly succeeded here has
		// consumed the attempt, and every check after it would fail for that
		// reason instead of its own.
		stolen := sendForwarded(t, handler, "/api/v1/pairing/claim", claim, proxyAddr, forwardedB)
		if stolen.Code != http.StatusNotFound {
			t.Fatalf("a claim forwarded for %s, against an attempt opened for %s = %d, want %d "+
				"(body: %s)", forwardedB, forwardedA, stolen.Code, http.StatusNotFound, stolen.Body)
		}
		var refusal gen.Error
		decodeJSON(t, stolen, &refusal)
		if got, want := refusal.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}

		// The proxy's own address is not a wildcard for the clients behind it.
		if bare := sendForwarded(t, handler, "/api/v1/pairing/claim", claim,
			proxyAddr); bare.Code != http.StatusNotFound {
			t.Fatalf("a claim from the proxy naming no client = %d, want %d (body: %s)",
				bare.Code, http.StatusNotFound, bare.Body)
		}

		// A LAN host outside the trusted prefix writing forwardedA's address
		// into the header is still itself.
		if spoofed := sendForwarded(t, handler, "/api/v1/pairing/claim", claim,
			directAddr, forwardedA); spoofed.Code != http.StatusNotFound {
			t.Fatalf("a direct claim from %s naming %s in X-Forwarded-For = %d, want %d (body: %s)",
				directAddr, forwardedA, spoofed.Code, http.StatusNotFound, spoofed.Body)
		}

		claimed := sendForwarded(t, handler, "/api/v1/pairing/claim", claim, proxyAddr, forwardedA)
		if claimed.Code != http.StatusOK {
			t.Fatalf("a claim forwarded for %s, which opened the attempt = %d, want %d (body: %s)",
				forwardedA, claimed.Code, http.StatusOK, claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)
		if issued.Token == "" {
			t.Error("DeviceToken.Token is empty on the claim that succeeded")
		}
		if got, want := issued.Device.Id, approved.Id; got != want {
			t.Errorf("DeviceToken.Device.Id = %q, want %q", got, want)
		}
	})

	t.Run("an identity proxy that is not a trusted proxy forwards for nobody", func(t *testing.T) {
		// Attributes checked: the status code and Device.Id of a claim from the
		// identity proxy forwarded for forwardedB, against an attempt the same
		// peer opened forwarded for forwardedA.
		t.Parallel()

		// Issue #1584: listing a peer so its identity headers are believed must
		// not also hand it X-Forwarded-For. Were the header read, the attempt
		// would be bound to forwardedA and this claim, naming forwardedB, would
		// be refused with 404; read as the peer itself, both are 172.30.32.2.
		handler := newHandler(t, api.Options{
			IdentityProxies: []netip.Prefix{netip.MustParsePrefix("172.30.32.2/32")},
		})
		claim, approved := startAndApprove(t, handler, ingressAddr, forwardedA)

		claimed := sendForwarded(t, handler, "/api/v1/pairing/claim", claim, ingressAddr, forwardedB)
		if claimed.Code != http.StatusOK {
			t.Fatalf("a claim from the identity proxy forwarded for %s, against an attempt it opened "+
				"forwarded for %s = %d, want %d — an identity proxy's X-Forwarded-For is not read, so "+
				"both are the proxy's own address (body: %s)",
				forwardedB, forwardedA, claimed.Code, http.StatusOK, claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)
		if got, want := issued.Device.Id, approved.Id; got != want {
			t.Errorf("DeviceToken.Device.Id = %q, want %q", got, want)
		}
	})
}

const (
	// ingressAddr is the RemoteAddr of the Supervisor's ingress proxy, the one
	// peer the add-on trusts since issue #765.
	ingressAddr = "172.30.32.2:50000"
	// gatewayHost is the Docker bridge gateway: a hop the ingress proxy may
	// name, and also where a caller reaching the add-on's published port
	// arrives from, so never a peer to believe.
	gatewayHost = "172.30.32.1"
	// gatewayAddr is gatewayHost with an ephemeral port, as RemoteAddr.
	gatewayAddr = gatewayHost + ":40000"
)

// hopOptions is the add-on's default split since issue #765: the ingress
// proxy trusted as a peer, the bridge gateway only skipped as a hop. Since
// issue #1584 the ingress proxy is also the one identity proxy, the only peer
// whose X-Remote-User-Id is believed — a list of its own, which the add-on
// fixes at that address.
func hopOptions() api.Options {
	return api.Options{
		TrustedProxies:  []netip.Prefix{netip.MustParsePrefix("172.30.32.2/32")},
		TrustedHops:     []netip.Prefix{netip.MustParsePrefix("172.30.32.1/32")},
		IdentityProxies: []netip.Prefix{netip.MustParsePrefix("172.30.32.2/32")},
	}
}

// startAndApprove opens a pairing from remoteAddr with the given
// X-Forwarded-For lines, approves it, and returns the claim body for its
// device code and the approved device. It fails the test at either step.
func startAndApprove(
	t *testing.T,
	handler http.Handler,
	remoteAddr string,
	forwardedFor ...string,
) (claim string, approved gen.Device) {
	t.Helper()

	started := sendForwarded(t, handler, "/api/v1/pairing",
		`{"deviceName":"Hallway display"}`, remoteAddr, forwardedFor...)
	if started.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/pairing from %s forwarded for %q = %d, want %d (body: %s)",
			remoteAddr, forwardedFor, started.Code, http.StatusCreated, started.Body)
	}
	var session gen.PairingSession
	decodeJSON(t, started, &session)

	approval := approvePairing(t, handler, session.UserCode)
	if approval.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/admin/pairing/approve = %d, want %d (body: %s)",
			approval.Code, http.StatusOK, approval.Body)
	}
	decodeJSON(t, approval, &approved)
	return `{"deviceCode":` + quote(session.DeviceCode) + `}`, approved
}

// TestPairingBehindATrustedHop checks the split issue #765 makes between a
// peer trusted to write X-Forwarded-For and a hop only skipped in it. See the
// file header, scenarios 37 and 38.
func TestPairingBehindATrustedHop(t *testing.T) {
	t.Parallel()

	t.Run("a caller arriving from a trusted hop is the hop, whatever it forwards", func(t *testing.T) {
		// Attributes checked: the status code of a claim through the ingress
		// proxy forwarded for the address the caller forged, then the status
		// code and Device.Id of a claim from the gateway forging another one.
		t.Parallel()

		// The #765 hole: with the gateway trusted as a proxy, a caller on the
		// published port could forge any address and so any budget and any
		// binding. As a hop only, its header is never read.
		handler := newHandler(t, hopOptions())
		claim, approved := startAndApprove(t, handler, gatewayAddr, forwardedA)

		// Fatal rather than an error: a claim that wrongly succeeded here has
		// consumed the attempt.
		if forged := sendForwarded(t, handler, "/api/v1/pairing/claim", claim,
			ingressAddr, forwardedA); forged.Code != http.StatusNotFound {
			t.Fatalf("a claim through the ingress proxy for %s, the address the gateway caller "+
				"forged = %d, want %d — the attempt is bound to %s (body: %s)",
				forwardedA, forged.Code, http.StatusNotFound, gatewayHost, forged.Body)
		}

		claimed := sendForwarded(t, handler, "/api/v1/pairing/claim", claim, gatewayAddr, forwardedB)
		if claimed.Code != http.StatusOK {
			t.Fatalf("a claim from %s forging %s, against its own attempt = %d, want %d (body: %s)",
				gatewayAddr, forwardedB, claimed.Code, http.StatusOK, claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)
		if got, want := issued.Device.Id, approved.Id; got != want {
			t.Errorf("DeviceToken.Device.Id = %q, want %q", got, want)
		}
	})

	t.Run("a hop the ingress proxy names is skipped to the client behind it", func(t *testing.T) {
		// Attributes checked: the status code of a claim through the ingress
		// proxy naming only the gateway, then the status code and Device.Id of
		// a claim through it forwarded for the client.
		t.Parallel()

		handler := newHandler(t, hopOptions())
		claim, approved := startAndApprove(t, handler, ingressAddr, forwardedA+", "+gatewayHost)

		// A header naming nothing but the hop is the proxy itself, not the
		// client the attempt was opened for.
		if hopOnly := sendForwarded(t, handler, "/api/v1/pairing/claim", claim,
			ingressAddr, gatewayHost); hopOnly.Code != http.StatusNotFound {
			t.Fatalf("a claim through the ingress proxy naming only %s = %d, want %d (body: %s)",
				gatewayHost, hopOnly.Code, http.StatusNotFound, hopOnly.Body)
		}

		claimed := sendForwarded(t, handler, "/api/v1/pairing/claim", claim, ingressAddr, forwardedA)
		if claimed.Code != http.StatusOK {
			t.Fatalf("a claim through the ingress proxy for %s, which opened the attempt via %s "+
				"= %d, want %d (body: %s)", forwardedA, gatewayHost, claimed.Code, http.StatusOK,
				claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)
		if got, want := issued.Device.Id, approved.Id; got != want {
			t.Errorf("DeviceToken.Device.Id = %q, want %q", got, want)
		}
	})
}
