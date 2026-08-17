// Tests for the five operations that issue, list and end a device token:
// startPairing, claimPairing, approvePairing, listDevices and revokeDevice, plus
// the rate limit in front of the three a caller with no credential can reach.
//
// Package api_test, and every scenario drives the real handler with a real
// authenticator over a real index in a t.TempDir(). Nothing below the handler is
// faked, because the properties worth pinning here are the ones that only exist
// once a code has been through the database: that a claim succeeds exactly once,
// that an approval cannot be repeated, that a revoked approval takes its attempt
// with it. A stub would answer whatever the scenario put in it.
//
// The one thing that is not real is the clock, and only where it has to be. Two
// scenarios inject one: the rate limit, which would otherwise mean sleeping
// through a minute, and the device listing, whose order is by a timestamp the
// index stores to the second — two devices paired in the same second have no
// order to assert.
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
//
// Out of scope:
//   - Which credential each route requires, and what the refusals look like.
//     auth_test.go's subject.
//   - The generated request types' own bounds. The generated server is the
//     non-strict one and validates no body, which is why the handler checks the
//     two bounds the contract states on deviceName; the rest of the shape is
//     enforced by the decoder, and body_test coverage of that lives in
//     handlers_test.go's request-body scenarios.
//   - The global cap on open attempts. It is internal/auth's, and
//     auth/service_test.go drives it; here it would need sixteen requests
//     against a rate limit of twelve.
package api_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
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
		credentials := newAuth(t, db, discardLogger(), auth.Options{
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
}
