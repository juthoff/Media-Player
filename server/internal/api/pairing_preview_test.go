// Tests for previewPairing — naming the device a user code would approve,
// without approving it — issue #1295, ADR 0038.
//
// An approver about to let a device in checks that the name the server holds
// under the code is the one on the screen in front of them. The operation takes
// the approvers approvePairing takes, as alternatives: the admin token, or a Home
// Assistant user through Ingress (ingressAuth). It shares approvePairing's rate
// limit and its JSON-only rule, and it refuses a code exactly as approvePairing
// would refuse it, so a preview never promises an approval that would then fail.
//
// Package api_test, through the real handler, authenticator and index, for the
// reason pairing_test.go gives. Scenarios about the Ingress identity configure
// hopOptions(), the add-on's split, as pairing_approver_test.go's do.
//
// Most refusals below end with a control: the same code previewed by a caller
// the server does accept. It is what makes the refusal mean something — without
// it, a server answering every preview with the same refusal would pass.
//
// Scenarios:
//  1. the admin token previews a waiting device and approves nothing — checks:
//     the status code, PairingPreview.deviceName and .expiresAt against the
//     session's, and that the body carries exactly those two keys; the status
//     of a claim afterwards (still 202); and the status code and Device.Name of
//     the approval that follows
//  2. a Home Assistant user previews through the Supervisor's proxy, and from
//     no other peer — checks: the status code, deviceName and expiresAt of the
//     preview through the proxy; per peer (a LAN client, the trusted hop), the
//     status code and Error.Code of the same request, and the control
//  3. a caller holding neither approver credential previews nothing — checks,
//     per credential (none, a device token): the status code and Error.Code,
//     and the control with the admin token
//  4. a code a preview cannot name is refused as an approval would be — checks,
//     per case (a code nobody issued, an expired attempt, an approved one, a
//     code two open attempts share): the status code and Error.Code
//  5. the code is normalised the way an approver types it — checks, per
//     spelling (lower case, spaces for hyphens, no separator, padded and lower
//     case): the status code and deviceName
//  6. previews share approvePairing's rate limit — checks: the status of each
//     preview of an unknown code across the burst, then the status code and
//     Error.Code of an approval past it; and the status of each preview
//     carrying a wrong admin token across the burst, then the status code and
//     Error.Code of the one past it
//  7. a preview declared as text is refused before it is counted — checks, per
//     caller (the admin token, the Ingress identity): the status code and
//     Error.Code of more text/plain previews than the burst allows, then the
//     status code and deviceName of the JSON preview from the same caller
//  8. a body that is not a PairingApproval is refused — checks, per body (a
//     device code beside the user code, a code one character short, one
//     character long, an empty body, a JSON string): the status code,
//     Error.Code and, for the two bounds, Error.Details; and the control
//  9. a preview the index cannot answer is a fault, not a refusal of the code —
//     checks: the status code, Error.Code, Error.Details and the operation the
//     log names; and the control
//
// The mis-cased field names of ADR 0018 and the JSON-only rule per Content-Type
// are asserted on this operation by handlers_test.go's request-body table
// (TestRequestBodyGuards), with every other operation that reads a body.
//
// Out of scope:
//   - Every edge of the Ingress identity — the id's and name's bounds, repeated
//     headers, the IPv4-mapped proxy address. pairing_approver_test.go walks them
//     on approvePairing, and the server decides the identity once for every
//     approver route; scenario 2 asserts only that this route is one.
//   - What the stored rows look like after a preview. storage's
//     pairing_preview_test.go reads them back; scenario 1 asserts the outcome an
//     approver can observe, that the attempt is still pending and approvable.
package api_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// previewTarget is previewPairing's path.
const previewTarget = "/api/v1/admin/pairing/preview"

// previewPairing previews userCode with the admin token, from the address
// httptest writes.
func previewPairing(t *testing.T, handler http.Handler, userCode string) *httptest.ResponseRecorder {
	t.Helper()

	return sendAs(t, handler, http.MethodPost, previewTarget,
		`{"userCode":`+quote(userCode)+`}`, "Bearer "+testAdminToken)
}

// previewWith previews userCode from remoteAddr, as JSON, carrying exactly
// headers — the preview counterpart of approveWith.
func previewWith(
	t *testing.T,
	handler http.Handler,
	userCode, remoteAddr string,
	headers map[string]string,
) *httptest.ResponseRecorder {
	t.Helper()

	return sendWithHeaders(t, handler, http.MethodPost, previewTarget,
		`{"userCode":`+quote(userCode)+`}`, jsonContentType, remoteAddr, headers)
}

// assertPreview checks that rec is a 200 carrying a PairingPreview naming
// wantName and expiring at wantExpiry, and nothing else, and returns it.
//
// The key set is asserted on the raw object, not only the decoded struct: the
// contract closes PairingPreview to two keys because the approver already
// holds the code and the device has no id until it is approved, and a body
// that also carried either would decode into the same struct.
func assertPreview(
	t *testing.T,
	rec *httptest.ResponseRecorder,
	wantName string,
	wantExpiry time.Time,
) gen.PairingPreview {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("the preview = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
	}
	var preview gen.PairingPreview
	decodeJSON(t, rec, &preview)
	if got := preview.DeviceName; got != wantName {
		t.Errorf("PairingPreview.deviceName = %q, want %q — the name is the one thing an "+
			"approver judges a device by", got, wantName)
	}
	if got := preview.ExpiresAt; !got.Equal(wantExpiry) {
		t.Errorf("PairingPreview.expiresAt = %s, want %s, the deadline the device was given",
			got, wantExpiry)
	}
	keys := make([]string, 0, 2)
	for key := range decodeObject(t, rec) {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if want := []string{"deviceName", "expiresAt"}; !slices.Equal(keys, want) {
		t.Errorf("the preview carries the keys %q, want exactly %q", keys, want)
	}
	return preview
}

// TestPreviewPairing checks previewPairing. See the file header for the
// scenario list.
func TestPreviewPairing(t *testing.T) {
	t.Parallel()

	t.Run("the admin token previews a waiting device and approves nothing", func(t *testing.T) {
		// Attributes checked: the status code, deviceName, expiresAt and key set
		// of the preview; the claim's status afterwards; the approval's status
		// code and Device.Name.
		t.Parallel()

		handler := newHandler(t, api.Options{})
		session := startSession(t, handler, "Kitchen tablet")

		preview := assertPreview(t, previewPairing(t, handler, session.UserCode),
			"Kitchen tablet", session.ExpiresAt)

		// Still waiting: a preview that approved would hand the device its token
		// on its next poll, before the approver had decided anything.
		if polled := claimPairing(t, handler, session.DeviceCode); polled.Code != http.StatusAccepted {
			t.Fatalf("a claim after the preview = %d, want %d — the preview approved the attempt "+
				"(body: %s)", polled.Code, http.StatusAccepted, polled.Body)
		}

		// The same code still approves, and the device it names is the one the
		// preview showed.
		approval := approvePairing(t, handler, session.UserCode)
		if approval.Code != http.StatusOK {
			t.Fatalf("approving after the preview = %d, want %d (body: %s)",
				approval.Code, http.StatusOK, approval.Body)
		}
		var device gen.Device
		decodeJSON(t, approval, &device)
		if got, want := device.Name, preview.DeviceName; got != want {
			t.Errorf("the approved Device.Name = %q, want %q, the name the preview showed", got, want)
		}
	})

	t.Run("a Home Assistant user previews through the Supervisor's proxy, and from no other peer", func(t *testing.T) {
		t.Parallel()

		t.Run("through the proxy", func(t *testing.T) {
			// Attributes checked: the status code, deviceName and expiresAt.
			t.Parallel()

			handler := newHandler(t, hopOptions())
			session := startSession(t, handler, "Kitchen tablet")

			// No Authorization header: the identity is the whole credential.
			assertPreview(t,
				previewWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
				"Kitchen tablet", session.ExpiresAt)
		})

		tests := []struct {
			name       string
			remoteAddr string
		}{
			{name: "a LAN client on the published port", remoteAddr: directAddr},
			{name: "the bridge gateway, a trusted hop only", remoteAddr: gatewayAddr},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code, and the control.
				t.Parallel()

				handler := newHandler(t, hopOptions())
				session := startSession(t, handler, "Kitchen tablet")

				assertRefused(t,
					previewWith(t, handler, session.UserCode, tc.remoteAddr, identity(haUserID, haUserName)),
					http.StatusUnauthorized, "unauthorized")

				// The control: the very same headers through the proxy preview it.
				assertPreview(t,
					previewWith(t, handler, session.UserCode, proxyAddr, identity(haUserID, haUserName)),
					"Kitchen tablet", session.ExpiresAt)
			})
		}
	})

	t.Run("a caller holding neither approver credential previews nothing", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// authorization returns the Authorization header to send, empty for
			// none.
			authorization func(t *testing.T, handler http.Handler) string
			wantStatus    int
			wantCode      string
		}{
			{
				name:          "no credential at all",
				authorization: func(*testing.T, http.Handler) string { return "" },
				wantStatus:    http.StatusUnauthorized,
				wantCode:      "unauthorized",
			},
			{
				// A paired device reading the name of the next device waiting
				// would learn who in the household is pairing what.
				name: "a device token",
				authorization: func(t *testing.T, handler http.Handler) string {
					return "Bearer " + harness(t, handler).deviceToken
				},
				wantStatus: http.StatusForbidden,
				wantCode:   "forbidden",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code, and the control.
				t.Parallel()

				handler := newHandler(t, api.Options{})
				session := startSession(t, handler, "Kitchen tablet")

				rec := sendAs(t, handler, http.MethodPost, previewTarget,
					`{"userCode":`+quote(session.UserCode)+`}`, tc.authorization(t, handler))
				assertRefused(t, rec, tc.wantStatus, tc.wantCode)

				assertPreview(t, previewPairing(t, handler, session.UserCode),
					"Kitchen tablet", session.ExpiresAt)
			})
		}
	})

	t.Run("a code a preview cannot name is refused as an approval would be", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// setup builds the server and returns it with the code to preview.
			setup      func(t *testing.T) (http.Handler, string)
			wantStatus int
			wantCode   string
		}{
			{
				name: "a code nobody issued",
				setup: func(t *testing.T) (http.Handler, string) {
					return newHandler(t, api.Options{}), "ZZZZ-ZZZZ"
				},
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
			{
				// The contract folds expired into unknown, as approvePairing does.
				// The clock is the authenticator's, the one that decides expiry.
				name: "an attempt past its expiry",
				setup: func(t *testing.T) (http.Handler, string) {
					now := time.Now()
					db := openIndex(t)
					credentials := newAuth(t, db, storagetest.DiscardLogger(), auth.Options{
						AdminToken: testAdminToken,
						Now:        func() time.Time { return now },
					})
					handler := newHandler(t, api.Options{DB: db, Auth: credentials})
					session := startSession(t, handler, "Kitchen tablet")
					now = now.Add(2 * auth.MaxLifetime)
					return handler, session.UserCode
				},
				wantStatus: http.StatusNotFound,
				wantCode:   "not_found",
			},
			{
				// A preview of an approved code that answered 200 would show an
				// approver a device their approval can no longer reach.
				name: "an attempt somebody already approved",
				setup: func(t *testing.T) (http.Handler, string) {
					handler := newHandler(t, api.Options{})
					session := startSession(t, handler, "Kitchen tablet")
					if rec := approvePairing(t, handler, session.UserCode); rec.Code != http.StatusOK {
						t.Fatalf("approving before the preview = %d, want %d (body: %s)",
							rec.Code, http.StatusOK, rec.Body)
					}
					return handler, session.UserCode
				},
				wantStatus: http.StatusConflict,
				wantCode:   "conflict",
			},
			{
				// Naming one of two devices sharing a code would show a name the
				// approval might not go to. See duplicateUserCode for the staging.
				name: "a code two open attempts share",
				setup: func(t *testing.T) (http.Handler, string) {
					db, path := openIndexAt(t)
					credentials := newAuth(t, db, storagetest.DiscardLogger(),
						auth.Options{AdminToken: testAdminToken})
					handler := newHandler(t, api.Options{DB: db, Auth: credentials})
					session := startSession(t, handler, "Kitchen tablet")
					duplicateUserCode(t, path)
					return handler, session.UserCode
				},
				wantStatus: http.StatusConflict,
				wantCode:   "conflict",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code.
				t.Parallel()

				handler, code := tc.setup(t)
				assertRefused(t, previewPairing(t, handler, code), tc.wantStatus, tc.wantCode)
			})
		}
	})

	t.Run("the code is normalised the way an approver types it", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// retype turns the displayed code into what the approver typed.
			retype func(code string) string
		}{
			{name: "in lower case", retype: strings.ToLower},
			{
				name:   "with spaces for hyphens",
				retype: func(code string) string { return strings.ReplaceAll(code, "-", " ") },
			},
			{
				name:   "with no separator",
				retype: func(code string) string { return strings.ReplaceAll(code, "-", "") },
			},
			{
				name: "padded with spaces and hyphens, in lower case",
				retype: func(code string) string {
					return "  " + strings.ToLower(strings.ReplaceAll(code, "-", " - ")) + "  "
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and deviceName.
				t.Parallel()

				handler := newHandler(t, api.Options{})
				session := startSession(t, handler, "Kitchen tablet")

				typed := tc.retype(session.UserCode)
				if typed == session.UserCode {
					t.Fatalf("the displayed code %q is unchanged by this spelling, so the scenario "+
						"asserts nothing", session.UserCode)
				}
				assertPreview(t, previewPairing(t, handler, typed), "Kitchen tablet", session.ExpiresAt)
			})
		}
	})

	t.Run("previews share approvePairing's rate limit", func(t *testing.T) {
		t.Parallel()

		t.Run("previews spend the budget an approval then finds empty", func(t *testing.T) {
			// Attributes checked: the status of each preview across the burst, and
			// the status code and Error.Code of the approval past it.
			t.Parallel()

			// A preview answers the same question about a code that an approval
			// does, so a budget of its own would double the rate a code can be
			// guessed at. The clock is injected for the reason pairing_test.go's
			// scenario 11 gives.
			now := time.Now()
			handler := newHandler(t, api.Options{Now: func() time.Time { return now }})

			const unknownCode = "ZZZZ-ZZZZ"
			for i := range pairingBurst {
				rec := previewPairing(t, handler, unknownCode)
				if rec.Code != http.StatusNotFound {
					t.Fatalf("preview %d of an unknown code = %d, want %d (body: %s)",
						i+1, rec.Code, http.StatusNotFound, rec.Body)
				}
			}

			assertRefused(t, approvePairing(t, handler, unknownCode),
				http.StatusTooManyRequests, "rate_limited")
		})

		t.Run("guessing at the admin token through a preview is throttled", func(t *testing.T) {
			// Attributes checked: the status of each preview carrying a wrong admin
			// token across the burst, and the status code and Error.Code of the one
			// past it.
			t.Parallel()

			// The limit sits in front of the credential check for the reason
			// limitedPatterns gives; a preview route outside it would be a second,
			// unthrottled place to work through admin tokens.
			now := time.Now()
			handler := newHandler(t, api.Options{Now: func() time.Time { return now }})

			const wrong = "Bearer not-the-admin-token"
			for i := range pairingBurst {
				rec := sendAs(t, handler, http.MethodPost, previewTarget, `{"userCode":"KRPD-9F4T"}`, wrong)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("guess %d = %d, want %d (body: %s)",
						i+1, rec.Code, http.StatusUnauthorized, rec.Body)
				}
			}

			assertRefused(t,
				sendAs(t, handler, http.MethodPost, previewTarget, `{"userCode":"KRPD-9F4T"}`, wrong),
				http.StatusTooManyRequests, "rate_limited")
		})
	})

	t.Run("a preview declared as text is refused before it is counted", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// options configures the server.
			options func() api.Options
			// remoteAddr is where the caller's requests come from.
			remoteAddr string
			// headers is the credential the caller presents.
			headers map[string]string
		}{
			{
				name:       "with the admin token",
				options:    func() api.Options { return api.Options{} },
				remoteAddr: directAddr,
				headers:    map[string]string{"Authorization": "Bearer " + testAdminToken},
			},
			{
				// The cross-origin case ADR 0038 rests on: a page posting text/plain
				// to the Ingress URL carries the user's session without a preflight.
				name:       "as a Home Assistant user through the proxy",
				options:    hopOptions,
				remoteAddr: proxyAddr,
				headers:    identity(haUserID, haUserName),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Error.Code of each text
				// preview, then the status code and deviceName of the JSON one.
				t.Parallel()

				opts := tc.options()
				now := time.Now()
				opts.Now = func() time.Time { return now }
				handler := newHandler(t, opts)
				session := startSession(t, handler, "Kitchen tablet")
				body := `{"userCode":` + quote(session.UserCode) + `}`

				// More than the burst: counted, these would leave the JSON preview
				// below at 429.
				for i := range pairingBurst + 5 {
					rec := sendWithHeaders(t, handler, http.MethodPost, previewTarget, body,
						"text/plain;charset=UTF-8", tc.remoteAddr, tc.headers)
					assertRefusedBody(t, rec, "text preview "+strconv.Itoa(i+1))
				}

				assertPreview(t,
					sendWithHeaders(t, handler, http.MethodPost, previewTarget, body,
						jsonContentType, tc.remoteAddr, tc.headers),
					"Kitchen tablet", session.ExpiresAt)
			})
		}
	})

	t.Run("a body that is not a PairingApproval is refused", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// body builds the request body from the session's real user code.
			body func(userCode string) string
			// wantDetail is the Error.Details the refusal names, empty where the
			// scenario does not assert one.
			wantDetail string
		}{
			{
				// A body carrying a device code is closed out on approvePairing so
				// that the route cannot mint a token outright; this route reads the
				// same schema and is held to it.
				name: "a device code beside the user code",
				body: func(userCode string) string {
					return `{"userCode":` + quote(userCode) + `,"deviceCode":"8Qm2vTn6xYc0LpJhR3sWbA7dKfZg1EuN"}`
				},
			},
			{
				name: "a user code one character short of the contract's minimum",
				body: func(string) string {
					return `{"userCode":` + quote(strings.Repeat("A", userCodeMinLength-1)) + `}`
				},
				wantDetail: "userCode",
			},
			{
				name: "a user code one character past the contract's maximum",
				body: func(string) string {
					return `{"userCode":` + quote(strings.Repeat("A", userCodeMaxLength+1)) + `}`
				},
				wantDetail: "userCode",
			},
			{
				name: "an empty body",
				body: func(string) string { return "" },
			},
			{
				name: "a JSON string rather than an object",
				body: func(userCode string) string { return quote(userCode) },
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Error.Code and Error.Details,
				// and the control.
				t.Parallel()

				handler := newHandler(t, api.Options{})
				session := startSession(t, handler, "Kitchen tablet")

				rec := sendWithHeaders(t, handler, http.MethodPost, previewTarget,
					tc.body(session.UserCode), jsonContentType, directAddr,
					map[string]string{"Authorization": "Bearer " + testAdminToken})
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("the preview = %d, want %d (body: %s)", rec.Code, http.StatusBadRequest, rec.Body)
				}
				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "invalid_request"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				if tc.wantDetail != "" && (body.Details == nil || *body.Details != tc.wantDetail) {
					t.Errorf("Error.Details = %v, want %q", body.Details, tc.wantDetail)
				}

				// The control: the same code in a well-formed body is previewed.
				assertPreview(t, previewPairing(t, handler, session.UserCode),
					"Kitchen tablet", session.ExpiresAt)
			})
		}
	})

	t.Run("a preview the index cannot answer is a fault, not a refusal of the code", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, Error.Details and the
		// operation the log names; and the control.
		t.Parallel()

		// A 404 here would tell the approver the code on the screen is wrong, and
		// the next thing they do is have the device start over. The 500 says the
		// code may be fine and the server is not.
		logger, recorded := capturingLogger()
		handler := newHandler(t, api.Options{Logger: logger})
		session := startSession(t, handler, "Kitchen tablet")

		rec := sendWithUnreadableIndex(t, handler, http.MethodPost, previewTarget,
			`{"userCode":`+quote(session.UserCode)+`}`, "Bearer "+testAdminToken)
		assertInternalError(t, rec, recorded, "previewPairing")

		// The control: the index answers again, and the same code is previewed.
		assertPreview(t, previewPairing(t, handler, session.UserCode),
			"Kitchen tablet", session.ExpiresAt)
	})
}
