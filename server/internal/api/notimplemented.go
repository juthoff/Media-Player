package api

import (
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// notImplemented answers an operation the contract declares but this build does
// not serve.
//
// 501 rather than 404, 500 or 503: the route exists, nothing failed, and
// retrying will not help until a later build ships.
//
// operation names the contract's operationId and is reported to the caller as
// the error's detail. That is safe where an internal error's text would not be
// — it is a constant from the contract, not a value derived from the request —
// and it tells a client developer which operation they reached without their
// having to map a path back to the specification. It is not logged separately:
// the request log already carries the path and the status.
func (s *Server) notImplemented(w http.ResponseWriter, r *http.Request, operation string) {
	s.writeError(w, r, http.StatusNotImplemented, codeNotImplemented,
		"this operation is not available in this build", operation)
}

// Six operations the contract declares are not served by this build, in two
// unrelated groups, and neither is work left undone here.
//
// getImage needs thumbnails, which no scan generates yet, so image_id is null on
// every row and there would be nothing to return.
//
// The five pairing operations are the device-token lifecycle. The contract
// specifies them so that the endpoints reachable without a token were designed
// under review rather than improvised against a deadline; implementing them
// needs a token store, a hash at rest and rate limiting, which is issue #13.
// Until it lands nothing authenticates, so these answering 501 is honest in a
// way that a route quietly missing from the mux would not be: a
// client generated from the contract finds the path, and is told plainly that
// this build does not serve it.
//
// What remains outstanding in either group is a single grep for notImplemented.

// GetImage fetches a title's thumbnail. Not served by this build: it answers
// 501 through notImplemented.
func (s *Server) GetImage(w http.ResponseWriter, r *http.Request, id gen.ImageId, params gen.GetImageParams) {
	s.notImplemented(w, r, "getImage")
}

// StartPairing begins a pairing attempt for a device that has no token. The
// contract leaves it unauthenticated, since a device with no token cannot
// present one to ask for one. Not served by this build: it answers 501 through
// notImplemented.
func (s *Server) StartPairing(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "startPairing")
}

// ClaimPairing collects the device token once a pairing attempt has been
// approved. Polled by the device, so it answers 202 while the attempt is still
// waiting and 200 exactly once when it is not; unauthenticated for the same
// reason as StartPairing. Not served by this build: it answers 501 through
// notImplemented.
func (s *Server) ClaimPairing(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "claimPairing")
}

// ApprovePairing approves a waiting pairing attempt by the code the device
// displays. Behind adminAuth: it is what turns an unauthenticated request into
// a device token. Not served by this build: it answers 501 through
// notImplemented.
func (s *Server) ApprovePairing(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "approvePairing")
}

// ListDevices lists the devices holding a token. Behind adminAuth. Not served
// by this build: it answers 501 through notImplemented.
func (s *Server) ListDevices(w http.ResponseWriter, r *http.Request) {
	s.notImplemented(w, r, "listDevices")
}

// RevokeDevice revokes one device's token. Behind adminAuth, since a device
// able to reach it could lock the household out of its own player. Not served
// by this build: it answers 501 through notImplemented.
func (s *Server) RevokeDevice(w http.ResponseWriter, r *http.Request, id gen.DeviceId) {
	s.notImplemented(w, r, "revokeDevice")
}
