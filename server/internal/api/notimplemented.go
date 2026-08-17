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

// One operation the contract declares is not served by this build, and it is
// not work left undone here.
//
// getImage needs thumbnails, which no scan generates yet, so image_id is null on
// every row and there would be nothing to return. Answering 501 is honest in a
// way that a route quietly missing from the mux would not be: a client generated
// from the contract finds the path, and is told plainly that this build does not
// serve it.
//
// It also has a question to settle before it has an answer to give. A bearer
// header is not something an <img> tag can send, so the auth model the contract
// puts on it is one no browser can satisfy; that is issue #26, and the handler
// arrives with the decision rather than before it.
//
// What remains outstanding is a single grep for notImplemented.

// GetImage fetches a title's thumbnail. Not served by this build: it answers
// 501 through notImplemented.
func (s *Server) GetImage(w http.ResponseWriter, r *http.Request, id gen.ImageId, params gen.GetImageParams) {
	s.notImplemented(w, r, "getImage")
}
