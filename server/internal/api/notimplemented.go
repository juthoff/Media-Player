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

// The three operations below are the ones the contract declares that this build
// still does not serve. Each is one line so that implementing one is a
// self-contained diff, and so that the ones outstanding are a single grep for
// notImplemented.
//
// All three are somebody else's issue rather than work left undone here.
// getImage needs thumbnails, which no scan generates yet, so image_id is null on
// every row. createStreamUrl and streamMedia both need internal/streaming, which
// is empty: one signs a URL and the other verifies that signature and
// range-serves the file behind it, and splitting them across two changes would
// ship a signature nothing checks.

// GetImage fetches a title's thumbnail. Not served by this build: it answers
// 501 through notImplemented.
func (s *Server) GetImage(w http.ResponseWriter, r *http.Request, id gen.ImageId, params gen.GetImageParams) {
	s.notImplemented(w, r, "getImage")
}

// CreateStreamUrl issues a short-lived signed URL for playing a title. Not
// served by this build: it answers 501 through notImplemented.
func (s *Server) CreateStreamUrl(w http.ResponseWriter, r *http.Request, pType gen.ItemTypePath, id gen.ItemId) {
	s.notImplemented(w, r, "createStreamUrl")
}

// StreamMedia streams a title's original file, with range support. Not served
// by this build: it answers 501 through notImplemented.
func (s *Server) StreamMedia(w http.ResponseWriter, r *http.Request, token gen.StreamToken, params gen.StreamMediaParams) {
	s.notImplemented(w, r, "streamMedia")
}
