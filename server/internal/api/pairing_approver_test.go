// Tests for approvePairing approved by a Home Assistant user through Ingress —
// the ingressAuth scheme, issue #1295, ADR 0038.
//
// The Supervisor's proxy adds X-Remote-User-Id and X-Remote-User-Name to every
// request it forwards, replacing whatever a browser sent. The server believes
// them only when the connecting peer is inside Options.IdentityProxies, a list
// apart from Options.TrustedProxies since #1584: a peer trusted for
// X-Forwarded-For is not thereby believed about who is asking. Of the
// administration routes, only approvePairing (and previewPairing) take them in
// place of the admin token; the user is recorded on the device it lets in and
// returned as Device.approvedBy. The device operations accept the same identity
// in place of a device token (#1560), which ingress_device_test.go covers.
//
// Package api_test, through the real handler, authenticator and index, for the
// reason pairing_test.go gives: what is pinned is only real once it has been
// through the database. Every scenario configures hopOptions() — the add-on's
// split, the ingress proxy (172.30.32.2) trusted as a peer and listed as the
// one identity proxy, and the bridge gateway (172.30.32.1) only as a hop —
// unless it is about a server configured otherwise. Pairings are started from httptest's default address, so their
// claims come from there too; only the approval travels through the proxy.
//
// Most refusals below end with a control: the same attempt approved by the
// valid identity from the proxy. It is what makes a refusal mean something —
// without it, a server that ignored the headers everywhere would pass every
// "refused" case — and it is what shows the refused request approved nothing.
//
// Scenarios:
//  1. a Home Assistant user approves through the Supervisor's proxy — checks:
//     the status code, Device.Name, Device.approvedBy.id and .name; the
//     approvedBy listDevices shows for that device; the status code,
//     DeviceToken.Token, Device.Id and Device.approvedBy of the claim
//  2. the identity is believed from no peer but an identity proxy — checks, per
//     peer (a LAN client, the trusted hop, a LAN client naming the proxy in
//     X-Forwarded-For): the status code and Error.Code of the approval, the
//     status of a claim afterwards (still pending), and the control
//  3. with no trusted proxy configured, the Supervisor's address carries no
//     identity — checks: the status code and Error.Code of the approval, and
//     that an admin-token approval afterwards succeeds and records no approver
//  4. a user id the server will not believe is no identity — checks, per id
//     (missing, empty, 129 characters, a space, a tab, a DEL): the status code
//     and Error.Code, and the control; and that an id of exactly 128 characters
//     is accepted and recorded as sent
//  5. the user's name is recorded as one line of visible text — checks, per
//     name: Device.approvedBy.name for a name wrapped in a bidi override and a
//     BEL, a missing name, an empty one, one that is visibly empty, one with a
//     line break inside, one of exactly 64 non-ASCII characters, and one of 64
//     characters behind a bidi override, which is measured after the strip;
//     and, for a name of 65 characters, the status code, Error.Code and the
//     control
//  6. the admin token still approves, and records no Home Assistant user —
//     checks: the status code and the absence of `approvedBy` for an admin
//     approval carrying identity headers from a LAN peer, then the approvedBy
//     listDevices shows on that device and on one an identity approved
//  7. a device token on approvePairing is still refused as the wrong
//     credential — checks: the status code and Error.Code
//  8. the identity reaches no other administration — checks, per operation
//     (listDevices, issuePairing, revokeDevice, getServerInfo): the status
//     code and Error.Code; and, after the identity's own successful approval,
//     that the device list still holds exactly the harness device and that one
//  9. an identity approval declared as text is refused and approves nothing —
//     checks: the status code and Error.Code of the text/plain request, then
//     the status code and approvedBy of the same request as JSON
//  10. identity approvals share the pairing rate limit — checks: the status of
//     each approval of an unknown code across the burst, and the status code
//     and Error.Code of the one past it
//  11. an identity sent beside the admin token is still recorded — checks: the
//     status code and Device.approvedBy
//  12. a repeated identity header is no identity — checks, per header
//     (X-Remote-User-Id twice, X-Remote-User-Name twice): the status code and
//     Error.Code, and the control
//  13. the identity proxy's address in IPv4-mapped IPv6 form is believed —
//     checks: the status code and Device.approvedBy
//  14. with no admin token configured, the identity still approves — checks:
//     the status code and Error.Code of an admin-token approval through the
//     proxy without the identity, then the status code and Device.approvedBy
//     of the identity's
//  15. a trusted proxy that is not an identity proxy carries no identity
//     (#1584) — checks: the status code and Error.Code of approvePairing and
//     of previewPairing from the trusted proxy, the status of a claim
//     afterwards (still pending), and the status code and absent approvedBy
//     of an admin approval on the same handler
//  16. an identity proxy is believed although it is not a trusted proxy
//     (#1584) — checks, per configuration (no trusted proxy at all, a trusted
//     proxy elsewhere): the status code, deviceName and expiresAt of
//     previewPairing, and the status code and Device.approvedBy of
//     approvePairing
//
// Out of scope:
//   - Which peers are trusted and how X-Forwarded-For is walked. pairing_test.go
//     (scenarios 35 to 39) and ratelimit_test.go own that rule; scenarios 2,
//     15 and 16 assert only which peers the identity is believed from.
//   - Which other routes the identity authorises. ingress_device_test.go drives
//     the device operations it reaches (#1560) and startScan and getScanStatus,
//     which it does not; auth_test.go and contract_auth_test.go walk every route
//     against the contract's schemes.
//   - What the stored columns look like. storage's pairing_approver_test.go
//     asserts them; auth's service_approver_test.go the service between.
//   - A device token sent beside a valid identity, and a wrong admin token
//     beside one. The contract does not say which wins; see the report.
package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

const (
	// userIDHeader and userNameHeader are the Supervisor's identity headers,
	// the two ADR 0038 reads.
	userIDHeader   = "X-Remote-User-Id"
	userNameHeader = "X-Remote-User-Name"
	// haUserID is a Home Assistant user id in the shape the Supervisor sends:
	// thirty-two hex characters, the contract's own example.
	haUserID = "4c1d6e0b9a2f47b8a3e5d7c9f1b2a4e6"
	// haUserName is that user's login name.
	haUserName = "anna"
	// approveTarget is approvePairing's path.
	approveTarget = "/api/v1/admin/pairing/approve"
	// homeAssistantNameMaxLength is the longest approver name the server
	// records, in characters — the same bound a device name has.
	homeAssistantNameMaxLength = 64
	// homeAssistantIDMaxLength is the longest X-Remote-User-Id the server
	// believes, in characters.
	homeAssistantIDMaxLength = 128
)

// sendWithHeaders sends one request from remoteAddr with body declared as
// contentType, carrying every entry of headers verbatim and nothing else.
//
// The headers go in as given rather than through a helper per scheme, because
// what these scenarios vary is exactly which of the identity headers and the
// Authorization header a request carries, and what is in them — including a
// header present and empty, which a map can say and an omitted argument
// cannot. An empty contentType sends no Content-Type header.
func sendWithHeaders(
	t *testing.T,
	handler http.Handler,
	method, target, body, contentType, remoteAddr string,
	headers map[string]string,
) *httptest.ResponseRecorder {
	t.Helper()

	r := newBodyRequest(method, target, body, contentType)
	r.RemoteAddr = remoteAddr
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}

// identity returns the two identity headers the Supervisor sends for the user
// with id and name.
func identity(id, name string) map[string]string {
	return map[string]string{userIDHeader: id, userNameHeader: name}
}

// approveWith approves userCode from remoteAddr, as JSON, carrying headers.
func approveWith(
	t *testing.T,
	handler http.Handler,
	userCode, remoteAddr string,
	headers map[string]string,
) *httptest.ResponseRecorder {
	t.Helper()

	return sendWithHeaders(t, handler, http.MethodPost, approveTarget,
		`{"userCode":`+quote(userCode)+`}`, jsonContentType, remoteAddr, headers)
}

// assertApprovedBy checks that rec is a 200 carrying a Device approved by the
// Home Assistant user wantID, recorded under wantName, and returns the device.
func assertApprovedBy(t *testing.T, rec *httptest.ResponseRecorder, wantID, wantName string) gen.Device {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("the approval = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
	}
	var device gen.Device
	decodeJSON(t, rec, &device)
	if device.ApprovedBy == nil {
		t.Fatalf("Device.approvedBy is absent on %s, want the Home Assistant user %q — the "+
			"approver is what an administrator reads before revoking", rec.Body, wantID)
	}
	if got := device.ApprovedBy.Id; got != wantID {
		t.Errorf("Device.approvedBy.id = %q, want %q", got, wantID)
	}
	if got := device.ApprovedBy.Name; got != wantName {
		t.Errorf("Device.approvedBy.name = %q, want %q", got, wantName)
	}
	return device
}

// assertRefused checks that rec is a refusal with status want and Error.Code
// code.
func assertRefused(t *testing.T, rec *httptest.ResponseRecorder, want int, code string) {
	t.Helper()

	if rec.Code != want {
		t.Fatalf("the response = %d, want %d (body: %s)", rec.Code, want, rec.Body)
	}
	var body gen.Error
	decodeJSON(t, rec, &body)
	if body.Code != code {
		t.Errorf("Error.Code = %q, want %q", body.Code, code)
	}
}

// listedDevice returns the device with id from the operator's device list,
// failing the test when it is not there.
func listedDevice(t *testing.T, handler http.Handler, id string) gen.Device {
	t.Helper()

	for _, device := range listedDevices(t, handler).Items {
		if device.Id == id {
			return device
		}
	}
	t.Fatalf("listDevices does not carry device %q", id)
	return gen.Device{}
}

// TestApprovePairingAsHomeAssistantUser checks the ingressAuth scheme on
// approvePairing. See the file header for the scenario list.
func TestApprovePairingAsHomeAssistantUser(t *testing.T) {
	t.Parallel()

	t.Run("a Home Assistant user approves through the Supervisor's proxy", func(t *testing.T) {
		// Attributes checked: the status code, Device.Name, Device.approvedBy;
		// approvedBy in listDevices; the claim's status code, DeviceToken.Token,
		// Device.Id and Device.approvedBy.
		t.Parallel()

		handler := newHandler(t, hopOptions())
		session := startSession(t, handler, "Kitchen tablet")

		// No Authorization header at all: Home Assistant has authenticated the
		// user, and that is the whole of what this request presents.
		approved := assertApprovedBy(t,
			approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			haUserID, haUserName)
		if got, want := approved.Name, "Kitchen tablet"; got != want {
			t.Errorf("Device.Name = %q, want %q", got, want)
		}

		listed := listedDevice(t, handler, approved.Id)
		if listed.ApprovedBy == nil {
			t.Fatalf("listDevices shows device %q with no approvedBy, want %q — an administrator "+
				"deciding what to revoke reads this list, not the approval response", approved.Id, haUserID)
		}
		if got, want := *listed.ApprovedBy, (gen.HomeAssistantUser{Id: haUserID, Name: haUserName}); got != want {
			t.Errorf("listDevices approvedBy = %+v, want %+v", got, want)
		}

		claimed := claimPairing(t, handler, session.DeviceCode)
		if claimed.Code != http.StatusOK {
			t.Fatalf("claiming after an identity approval = %d, want %d (body: %s)",
				claimed.Code, http.StatusOK, claimed.Body)
		}
		var issued gen.DeviceToken
		decodeJSON(t, claimed, &issued)
		if issued.Token == "" {
			t.Error("DeviceToken.Token is empty")
		}
		if got, want := issued.Device.Id, approved.Id; got != want {
			t.Errorf("DeviceToken.Device.Id = %q, want %q", got, want)
		}
		// The claiming device is unauthenticated and is not told who approved it:
		// that would hand a phishing device the approver's Home Assistant login.
		if issued.Device.ApprovedBy != nil {
			t.Errorf("DeviceToken.Device.approvedBy = %+v, want absent on the unauthenticated claim",
				issued.Device.ApprovedBy)
		}
		// Collecting the token does not erase who approved it.
		after := listedDevice(t, handler, approved.Id)
		if after.ApprovedBy == nil || after.ApprovedBy.Id != haUserID {
			t.Errorf("listDevices approvedBy after the claim = %+v, want the user %q", after.ApprovedBy, haUserID)
		}
	})

	t.Run("the identity is believed from no peer but an identity proxy", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name       string
			remoteAddr string
			// forwardedFor is an X-Forwarded-For value the peer writes, empty
			// for none.
			forwardedFor string
		}{
			{
				// The add-on's published port: a LAN client writes these headers
				// exactly as it likes and they arrive untouched.
				name:       "a LAN client on the published port",
				remoteAddr: directAddr,
			},
			{
				// A hop is skipped in a header, never trusted as the peer — and the
				// gateway is also where a published-port caller arrives from.
				name:       "the bridge gateway, a trusted hop only",
				remoteAddr: gatewayAddr,
			},
			{
				// Naming the proxy in X-Forwarded-For does not make the peer the
				// proxy: the identity is decided by RemoteAddr, never by a header.
				name:         "a LAN client naming the proxy in X-Forwarded-For",
				remoteAddr:   directAddr,
				forwardedFor: "172.30.32.2",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code of the
				// approval, the claim's status code afterwards, and the control.
				t.Parallel()

				handler := newHandler(t, hopOptions())
				session := startSession(t, handler, "Kitchen tablet")

				headers := identity(haUserID, haUserName)
				if tc.forwardedFor != "" {
					headers["X-Forwarded-For"] = tc.forwardedFor
				}
				assertRefused(t, approveWith(t, handler, session.UserCode, tc.remoteAddr, headers),
					http.StatusUnauthorized, "unauthorized")

				// Still waiting: the refused request approved nothing.
				if polled := claimPairing(t, handler, session.DeviceCode); polled.Code != http.StatusAccepted {
					t.Fatalf("a claim after the refused approval = %d, want %d (body: %s)",
						polled.Code, http.StatusAccepted, polled.Body)
				}

				// The control: the very same headers through the proxy approve it,
				// so the peer is the only thing that differed.
				assertApprovedBy(t,
					approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
					haUserID, haUserName)
			})
		}
	})

	t.Run("with no trusted proxy configured, the Supervisor's address carries no identity", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of the approval, and
		// the status code and absent approvedBy of an admin approval afterwards.
		t.Parallel()

		// The server's default. 172.30.32.2 is then a peer like any other, and
		// the identity the ADR rests on is only as good as this list.
		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		assertRefused(t, approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			http.StatusUnauthorized, "unauthorized")

		admin := approvePairing(t, handler, session.UserCode)
		if admin.Code != http.StatusOK {
			t.Fatalf("the admin approval afterwards = %d, want %d (body: %s)", admin.Code, http.StatusOK, admin.Body)
		}
		assertAbsent(t, admin, "approvedBy")
	})

	t.Run("a user id the server will not believe is no identity", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			headers map[string]string
		}{
			{
				name:    "no X-Remote-User-Id at all, only a name",
				headers: map[string]string{userNameHeader: haUserName},
			},
			{
				name:    "an empty X-Remote-User-Id",
				headers: identity("", haUserName),
			},
			{
				name:    "an id one character past the bound",
				headers: identity(strings.Repeat("a", homeAssistantIDMaxLength+1), haUserName),
			},
			{
				name:    "an id containing a space",
				headers: identity("4c1d6e0b 9a2f47b8", haUserName),
			},
			{
				// A tab is the one control character a real HTTP header value may
				// carry, so it is the one that can actually arrive.
				name:    "an id containing a tab",
				headers: identity("4c1d6e0b\t9a2f47b8", haUserName),
			},
			{
				name:    "an id containing a DEL",
				headers: identity("4c1d6e0b\x7f9a2f47b8", haUserName),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code, and the control.
				t.Parallel()

				handler := newHandler(t, hopOptions())
				session := startSession(t, handler, "Kitchen tablet")

				assertRefused(t, approveWith(t, handler, session.UserCode, proxyAddr, tc.headers),
					http.StatusUnauthorized, "unauthorized")

				assertApprovedBy(t,
					approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
					haUserID, haUserName)
			})
		}

		t.Run("an id of exactly the bound is believed and recorded as sent", func(t *testing.T) {
			// Attributes checked: the status code and Device.approvedBy.
			t.Parallel()

			handler := newHandler(t, hopOptions())
			session := startSession(t, handler, "Kitchen tablet")

			longest := strings.Repeat("f", homeAssistantIDMaxLength)
			assertApprovedBy(t,
				approveWith(t, handler, session.UserCode, proxyAddr, identity(longest, haUserName)),
				longest, haUserName)
		})

		t.Run("an id of exactly the bound with no name stands in as the name", func(t *testing.T) {
			// The id's own bound is the one it answers to: it is longer than a
			// name may be, and standing in for a missing name does not subject
			// it to the name's.
			//
			// Attributes checked: the status code and Device.approvedBy.
			t.Parallel()

			handler := newHandler(t, hopOptions())
			session := startSession(t, handler, "Kitchen tablet")

			longest := strings.Repeat("f", homeAssistantIDMaxLength)
			assertApprovedBy(t,
				approveWith(t, handler, session.UserCode, proxyAddr,
					map[string]string{userIDHeader: longest}),
				longest, longest)
		})
	})

	t.Run("the user's name is recorded as one line of visible text", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// headers is what the approval carries.
			headers map[string]string
			// want is the approvedBy.name recorded.
			want string
		}{
			{
				// A name free to reorder its own display could pose as another
				// user on the device list, the one place it is read.
				name:    "a name wrapped in a right-to-left override and a BEL",
				headers: identity(haUserID, "\u202eanna\a"),
				want:    haUserName,
			},
			{
				name:    "no X-Remote-User-Name, so the id stands in",
				headers: map[string]string{userIDHeader: haUserID},
				want:    haUserID,
			},
			{
				name:    "an empty X-Remote-User-Name, so the id stands in",
				headers: identity(haUserID, ""),
				want:    haUserID,
			},
			{
				// Nothing survives the strip, and a blank approver is no approver.
				name:    "a visibly empty name, so the id stands in",
				headers: identity(haUserID, "\u202e \u202c"),
				want:    haUserID,
			},
			{
				name:    "a name with a line break inside, which is one line afterwards",
				headers: identity(haUserID, "anna\nmaria"),
				want:    "anna maria",
			},
			{
				// Counted in characters, as a device name is: a byte count would
				// refuse this name at half its length.
				name: "a name of exactly the bound in non-ASCII characters",
				headers: identity(haUserID,
					strings.Repeat("ä", homeAssistantNameMaxLength)),
				want: strings.Repeat("ä", homeAssistantNameMaxLength),
			},
			{
				// The bound is on what is recorded, not on what was sent: an
				// override the strip removes does not count against it.
				name: "a name of exactly the bound behind a bidi override, measured after the strip",
				headers: identity(haUserID,
					string(rune(0x202E))+strings.Repeat("a", homeAssistantNameMaxLength)),
				want: strings.Repeat("a", homeAssistantNameMaxLength),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Device.approvedBy.id and .name.
				t.Parallel()

				handler := newHandler(t, hopOptions())
				session := startSession(t, handler, "Kitchen tablet")

				assertApprovedBy(t, approveWith(t, handler, session.UserCode, proxyAddr, tc.headers),
					haUserID, tc.want)
			})
		}

		t.Run("a name one character past the bound is no identity", func(t *testing.T) {
			// Attributes checked: the status code and Error.Code, and the control.
			t.Parallel()

			handler := newHandler(t, hopOptions())
			session := startSession(t, handler, "Kitchen tablet")

			assertRefused(t, approveWith(t, handler, session.UserCode, proxyAddr,
				identity(haUserID, strings.Repeat("a", homeAssistantNameMaxLength+1))),
				http.StatusUnauthorized, "unauthorized")

			assertApprovedBy(t,
				approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
				haUserID, haUserName)
		})
	})

	t.Run("the admin token still approves, and records no Home Assistant user", func(t *testing.T) {
		// Attributes checked: the status code and absent approvedBy of the admin
		// approval; approvedBy in listDevices for it and for an identity approval.
		t.Parallel()

		handler := newHandler(t, hopOptions())
		byAdmin := startSession(t, handler, "Kitchen tablet")
		byUser := startSession(t, handler, "Hallway display")

		// The identity headers ride along from a LAN peer, where they are
		// ignored rather than refused: the admin token approves, and the name a
		// LAN client wrote is not recorded as the approver.
		headers := identity(haUserID, haUserName)
		headers["Authorization"] = "Bearer " + testAdminToken
		admin := approveWith(t, handler, byAdmin.UserCode, directAddr, headers)
		if admin.Code != http.StatusOK {
			t.Fatalf("the admin approval = %d, want %d (body: %s)", admin.Code, http.StatusOK, admin.Body)
		}
		assertAbsent(t, admin, "approvedBy")
		var adminDevice gen.Device
		decodeJSON(t, admin, &adminDevice)

		userDevice := assertApprovedBy(t,
			approveWith(t, handler, byUser.UserCode, proxyAddr, identity(haUserID, haUserName)),
			haUserID, haUserName)

		if got := listedDevice(t, handler, adminDevice.Id).ApprovedBy; got != nil {
			t.Errorf("listDevices shows the admin-approved device with approvedBy = %+v, want it absent", *got)
		}
		if got := listedDevice(t, handler, userDevice.Id).ApprovedBy; got == nil || got.Id != haUserID {
			t.Errorf("listDevices shows the identity-approved device with approvedBy = %+v, want %q",
				got, haUserID)
		}
	})

	t.Run("a device token on approvePairing is still refused as the wrong credential", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code.
		t.Parallel()

		handler := newHandler(t, hopOptions())
		session := startSession(t, handler, "Kitchen tablet")

		rec := approveWith(t, handler, session.UserCode, directAddr,
			map[string]string{"Authorization": "Bearer " + harness(t, handler).deviceToken})
		assertRefused(t, rec, http.StatusForbidden, "forbidden")
	})

	t.Run("the identity reaches no other administration", func(t *testing.T) {
		// Attributes checked: per operation, the status code and Error.Code; then
		// the ids in the device list.
		t.Parallel()

		// Every Home Assistant user may approve a device, so the identity is
		// worth exactly one operation. listDevices would show every device,
		// issuePairing would mint a code outright, revokeDevice would lock the
		// household out of its own player.
		handler := newHandler(t, hopOptions())
		session := startSession(t, handler, "Kitchen tablet")

		// The control first, so each refusal below is of an identity the server
		// does believe.
		approved := assertApprovedBy(t,
			approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			haUserID, haUserName)

		tests := []struct {
			name   string
			method string
			target string
			body   string
		}{
			{name: "listDevices", method: http.MethodGet, target: "/api/v1/admin/devices"},
			{
				name: "issuePairing", method: http.MethodPost, target: "/api/v1/admin/pairing",
				body: `{"deviceName":"Smuggled device"}`,
			},
			{name: "revokeDevice", method: http.MethodDelete, target: "/api/v1/admin/devices/" + approved.Id},
			{name: "getServerInfo", method: http.MethodGet, target: "/api/v1/admin/info"},
		}

		for _, tc := range tests {
			// Not parallel: every case shares the one handler whose device list
			// the assertion after the loop reads.
			rec := sendWithHeaders(t, handler, tc.method, tc.target, tc.body, bodyContentType(tc.body),
				proxyAddr, identity(haUserID, haUserName))
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s with only a Home Assistant identity = %d, want %d (body: %s)",
					tc.name, rec.Code, http.StatusUnauthorized, rec.Body)
				continue
			}
			var body gen.Error
			decodeJSON(t, rec, &body)
			if got, want := body.Code, "unauthorized"; got != want {
				t.Errorf("%s: Error.Code = %q, want %q", tc.name, got, want)
			}
		}

		// Nothing was issued and nothing revoked: the harness's device and the
		// one just approved, and no third.
		list := listedDevices(t, handler)
		ids := make(map[string]bool, len(list.Items))
		for _, device := range list.Items {
			ids[device.Id] = true
		}
		if len(list.Items) != 2 || !ids[approved.Id] || !ids[harness(t, handler).device.ID] {
			t.Errorf("listDevices = %+v, want exactly the harness device and %q", list.Items, approved.Id)
		}
	})

	t.Run("an identity approval declared as text is refused and approves nothing", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of the text/plain
		// request, then the status code and approvedBy of the same one as JSON.
		t.Parallel()

		// The one thing between an ambient Ingress cookie and a cross-origin
		// approval is that a JSON body needs a preflight the server never grants
		// (ADR 0038, Consequences). text/plain needs none.
		handler := newHandler(t, hopOptions())
		session := startSession(t, handler, "Kitchen tablet")

		body := `{"userCode":` + quote(session.UserCode) + `}`
		refused := sendWithHeaders(t, handler, http.MethodPost, approveTarget, body, "text/plain",
			proxyAddr, identity(haUserID, haUserName))
		assertRefused(t, refused, http.StatusBadRequest, "invalid_request")

		// Approving it now succeeds rather than conflicting, so the text/plain
		// request approved nothing.
		assertApprovedBy(t,
			approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			haUserID, haUserName)
	})

	t.Run("identity approvals share the pairing rate limit", func(t *testing.T) {
		// Attributes checked: the status of each approval across the burst, and
		// the status code and Error.Code of the one past it.
		t.Parallel()

		// The user code is forty bits; an identity working through them is
		// guessing at codes exactly as an admin-token holder would be, so it is
		// held to the same budget. The clock is injected for the reason
		// pairing_test.go's scenario 11 gives.
		now := time.Now()
		opts := hopOptions()
		opts.Now = func() time.Time { return now }
		handler := newHandler(t, opts)

		const unknownCode = "ZZZZ-ZZZZ"
		for i := range pairingBurst {
			rec := approveWith(t, handler, unknownCode, proxyAddr, identity(haUserID, haUserName))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("identity approval %d of an unknown code = %d, want %d (body: %s)",
					i+1, rec.Code, http.StatusNotFound, rec.Body)
			}
		}

		assertRefused(t, approveWith(t, handler, unknownCode, proxyAddr, identity(haUserID, haUserName)),
			http.StatusTooManyRequests, "rate_limited")
	})

	t.Run("an identity sent beside the admin token is still recorded", func(t *testing.T) {
		// Attributes checked: the status code and Device.approvedBy.
		t.Parallel()

		// A browser in the Home Assistant sidebar that also holds the admin token
		// is still a known person, and knowing who let a device in is the point.
		handler := newHandler(t, hopOptions())
		session := startSession(t, handler, "Kitchen tablet")

		headers := identity(haUserID, haUserName)
		headers["Authorization"] = "Bearer " + testAdminToken
		assertApprovedBy(t, approveWith(t, handler, session.UserCode, proxyAddr, headers),
			haUserID, haUserName)
	})

	t.Run("a repeated identity header is no identity", func(t *testing.T) {
		t.Parallel()

		// The Supervisor replaces each header with one value of its own, so a
		// second value is something it did not send: a client's own, appended.
		tests := []struct {
			name string
			// ids and names are the X-Remote-User-Id and X-Remote-User-Name
			// values sent, one header line each.
			ids, names []string
		}{
			{
				name:  "X-Remote-User-Id twice",
				ids:   []string{haUserID, "0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f"},
				names: []string{haUserName},
			},
			{
				name:  "X-Remote-User-Name twice",
				ids:   []string{haUserID},
				names: []string{haUserName, "mallory"},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code, and the control.
				t.Parallel()

				handler := newHandler(t, hopOptions())
				session := startSession(t, handler, "Kitchen tablet")

				assertRefused(t, approveRepeated(t, handler, session.UserCode, tc.ids, tc.names),
					http.StatusUnauthorized, "unauthorized")

				assertApprovedBy(t,
					approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
					haUserID, haUserName)
			})
		}
	})

	t.Run("the identity proxy's address in IPv4-mapped IPv6 form is believed", func(t *testing.T) {
		// Attributes checked: the status code and Device.approvedBy.
		t.Parallel()

		// A dual-stack listener reports an IPv4 peer in this form; it is the
		// same proxy, and the identity prefix is written in IPv4.
		handler := newHandler(t, hopOptions())
		session := startSession(t, handler, "Kitchen tablet")

		assertApprovedBy(t,
			approveWith(t, handler, session.UserCode, mappedProxyAddr, identity(haUserID, haUserName)),
			haUserID, haUserName)
	})

	t.Run("with no admin token configured, the identity still approves", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of the admin-token
		// approval, then the status code and Device.approvedBy of the identity's.
		t.Parallel()

		// An add-on installed without an admin token is the deployment the
		// identity exists for: Home Assistant has authenticated the user, and
		// that is not made to wait on a secret nobody set.
		db := openIndex(t)
		logger := storagetest.DiscardLogger()
		handler := newHandler(t, api.Options{
			DB:              db,
			Logger:          logger,
			Auth:            newAuth(t, db, logger, auth.Options{AdminToken: ""}),
			TrustedProxies:  hopOptions().TrustedProxies,
			TrustedHops:     hopOptions().TrustedHops,
			IdentityProxies: hopOptions().IdentityProxies,
		})
		session := startSession(t, handler, "Kitchen tablet")

		// Without the identity the route is an admin route on a server holding
		// no admin token, which refuses every token.
		assertRefused(t, approveWith(t, handler, session.UserCode, proxyAddr,
			map[string]string{"Authorization": "Bearer " + testAdminToken}),
			http.StatusUnauthorized, "unauthorized")

		assertApprovedBy(t,
			approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			haUserID, haUserName)
	})

	t.Run("a trusted proxy that is not an identity proxy carries no identity", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code of approvePairing
		// and of previewPairing from the trusted proxy, the claim's status
		// afterwards, and the status code and absent approvedBy of an admin
		// approval on the same handler.
		t.Parallel()

		// Issue #1584: an operator who lists a proxy for X-Forwarded-For has not
		// said it strips and rewrites X-Remote-User-Id. Only IdentityProxies
		// says that, and here it is empty.
		handler := newHandler(t, api.Options{
			TrustedProxies: hopOptions().TrustedProxies,
			TrustedHops:    hopOptions().TrustedHops,
		})
		session := startSession(t, handler, "Kitchen tablet")

		assertRefused(t, approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			http.StatusUnauthorized, "unauthorized")
		assertRefused(t, previewWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
			http.StatusUnauthorized, "unauthorized")

		// Still waiting: the refused approval approved nothing.
		if polled := claimPairing(t, handler, session.DeviceCode); polled.Code != http.StatusAccepted {
			t.Fatalf("a claim after the refused approval = %d, want %d (body: %s)",
				polled.Code, http.StatusAccepted, polled.Body)
		}

		// The control: the route answers an approver this server does accept,
		// and records no Home Assistant user for it.
		admin := approvePairing(t, handler, session.UserCode)
		if admin.Code != http.StatusOK {
			t.Fatalf("the admin approval afterwards = %d, want %d (body: %s)", admin.Code, http.StatusOK, admin.Body)
		}
		assertAbsent(t, admin, "approvedBy")
	})

	t.Run("an identity proxy is believed although it is not a trusted proxy", func(t *testing.T) {
		t.Parallel()

		ingressProxy := []netip.Prefix{netip.MustParsePrefix("172.30.32.2/32")}
		tests := []struct {
			name string
			// trusted is Options.TrustedProxies, never holding the peer.
			trusted []netip.Prefix
		}{
			{name: "with no trusted proxy at all", trusted: nil},
			{
				name:    "beside a trusted proxy elsewhere",
				trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, deviceName and expiresAt of
				// the preview, then the status code and Device.approvedBy of the
				// approval.
				t.Parallel()

				// The two lists are independent: the peer delivering the identity
				// need not be one whose X-Forwarded-For is read.
				handler := newHandler(t, api.Options{
					TrustedProxies:  tc.trusted,
					IdentityProxies: ingressProxy,
				})
				session := startSession(t, handler, "Kitchen tablet")

				assertPreview(t,
					previewWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
					"Kitchen tablet", session.ExpiresAt)
				assertApprovedBy(t,
					approveWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
					haUserID, haUserName)
			})
		}
	})
}

// mappedProxyAddr is proxyAddr's host written as an IPv4-mapped IPv6 address,
// as a dual-stack listener reports an IPv4 peer.
const mappedProxyAddr = "[::ffff:172.30.32.2]:50000"

// approveRepeated approves userCode through the trusted proxy, as JSON, with
// one X-Remote-User-Id header line per entry of ids and one X-Remote-User-Name
// line per entry of names. sendWithHeaders cannot say this: a map holds one
// value per header.
func approveRepeated(
	t *testing.T,
	handler http.Handler,
	userCode string,
	ids, names []string,
) *httptest.ResponseRecorder {
	t.Helper()

	r := newBodyRequest(http.MethodPost, approveTarget,
		`{"userCode":`+quote(userCode)+`}`, jsonContentType)
	r.RemoteAddr = proxyAddr
	for _, id := range ids {
		r.Header.Add(userIDHeader, id)
	}
	for _, name := range names {
		r.Header.Add(userNameHeader, name)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}
