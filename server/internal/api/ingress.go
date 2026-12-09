package api

import (
	"context"
	"net/http"
	"unicode/utf8"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// homeAssistantUserIDHeader is the header the Home Assistant Supervisor puts
// the logged-in user's id in on every request it forwards through Ingress, and
// the one the contract's ingressAuth scheme names.
const homeAssistantUserIDHeader = "X-Remote-User-Id"

// homeAssistantUserNameHeader is the header the Supervisor puts the same
// user's login name in, read beside homeAssistantUserIDHeader.
const homeAssistantUserNameHeader = "X-Remote-User-Name"

// homeAssistantIDMaxLength is the longest X-Remote-User-Id believed. Home
// Assistant's ids are 32 hexadecimal characters (#1294); the bound leaves room
// for another format without letting a header of any length reach the index.
const homeAssistantIDMaxLength = 128

// homeAssistantNameMaxLength is the longest login name believed, in runes after
// the one-line reduction: the same bound a device name has, since both are
// short labels shown in the same device list.
const homeAssistantNameMaxLength = deviceNameMaxLength

// approverPatterns are the routes a Home Assistant user identified through
// Ingress may reach in place of the admin token (ADR 0038).
//
// Only approvePairing and previewPairing, which looks a code up the way an
// approval would and changes nothing. Every Home Assistant user may approve a
// device, and that is all the identity grants: every other administration route
// ignores the headers and keeps asking for the admin token, because a household
// member who can reach the sidebar is not thereby trusted to list, revoke or
// issue devices, or to start a scan.
var approverPatterns = map[string]bool{
	// INVARIANT: an entry must refuse a body that is not JSON (body.go), which
	// is the CSRF defence: the identity rides Home Assistant's ambient Ingress
	// cookie (ADR 0038). Mirror it in contract_test.go's alternatives
	// allowlist; nothing checks that the two agree. It must be in
	// limitedPatterns (auth.go) too: authenticate's requireApprover case
	// assumes the JSON-only check and the pairing limit already ran, so a route
	// missing there is neither throttled nor CSRF-safe.
	"POST /api/v1/admin/pairing/approve": true,
	"POST /api/v1/admin/pairing/preview": true,
}

// approverKey is the context key the Home Assistant user who approved a request
// is carried under, unforgeable outside this package for the reason deviceKey
// is.
type approverKey struct{}

// approverFromContext returns the Home Assistant user authenticate identified
// for this request, and whether there was one. There is none on a request the
// admin token authorised.
func approverFromContext(ctx context.Context) (library.Approver, bool) {
	approver, ok := ctx.Value(approverKey{}).(library.Approver)
	return approver, ok
}

// ingressUser returns the Home Assistant user a request carries, and whether it
// carries one this server believes.
//
// The headers are believed only from a connecting peer inside the configured
// trusted proxies — the Supervisor, which replaces whatever a browser sent in
// them with the logged-in user's own values (#1294). A trusted hop is not
// enough: hops are skipped in X-Forwarded-For, never trusted as the peer
// (#765), and everything in the host's network namespace connects from the one
// the add-on lists. Neither is X-Forwarded-For consulted, since the identity
// belongs to the connection that delivered it, not to an address it names.
//
// From a trusted peer the id must be one value of 1 to
// homeAssistantIDMaxLength printable ASCII characters with no space. The name is
// reduced to one line of visible text and must then fit
// homeAssistantNameMaxLength; the id stands in for a missing or visibly empty
// one, bounded by its own limit rather than the name's. A header
// repeated, or a value outside those bounds, is no identity at all rather than a
// corrected one: the Supervisor sends neither, so either means the request did
// not come the way this function assumes.
func (s *Server) ingressUser(r *http.Request) (library.Approver, bool) {
	if !inPrefixes(clientAddr(r), s.trustedProxies) {
		return library.Approver{}, false
	}

	ids := r.Header.Values(homeAssistantUserIDHeader)
	if len(ids) == 0 {
		return library.Approver{}, false
	}
	names := r.Header.Values(homeAssistantUserNameHeader)
	if len(ids) > 1 || len(names) > 1 || !validHomeAssistantID(ids[0]) {
		s.logger.WarnContext(r.Context(),
			"ignored a Home Assistant identity from a trusted proxy: an identity header is repeated or the user id is not one this server believes")
		return library.Approver{}, false
	}
	id := ids[0]

	name := id
	if len(names) == 1 {
		if reduced := textsafe.SingleLine(names[0]); !textsafe.VisiblyEmpty(reduced) {
			// Only a name that was sent answers to the name's bound: the id
			// standing in for a missing one has passed its own, longer bound.
			if utf8.RuneCountInString(reduced) > homeAssistantNameMaxLength {
				s.logger.WarnContext(r.Context(),
					"ignored a Home Assistant identity from a trusted proxy: the user name is too long")
				return library.Approver{}, false
			}
			name = reduced
		}
	}
	return library.Approver{UserID: id, Name: name}, true
}

// validHomeAssistantID reports whether id is a user id this server records: 1
// to homeAssistantIDMaxLength bytes, each a printable ASCII character other than
// a space, so it can be stored, logged and compared without any reduction.
func validHomeAssistantID(id string) bool {
	if id == "" || len(id) > homeAssistantIDMaxLength {
		return false
	}
	for i := range len(id) {
		if c := id[i]; c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}
