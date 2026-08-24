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

// GetImage fetches a title's thumbnail. Not served by this build: it answers 501
// through notImplemented.
//
// It is the one operation the contract declares that this build does not serve,
// and it is not work left undone here. The pictures exist — a scan grabs a frame
// per title and caches it, and image_id is populated on the rows that have one.
// What is missing is not the image but the decision about who may ask for it.
//
// A bearer header is not something an <img> tag can send, so the auth model the
// contract puts on this operation is one no browser can satisfy, and the exits
// that leaves a client author are two vulnerabilities and a decision nobody has
// taken: a long-lived token in a query string, no auth at all, or a scheme
// specified on purpose. Issue #26 is where that is settled, and this handler
// arrives with the decision rather than before it.
//
// Answering 501 meanwhile is honest in a way that a route quietly missing from
// the mux would not be: a client generated from the contract finds the path, and
// is told plainly that this build does not serve it.
func (s *Server) GetImage(w http.ResponseWriter, r *http.Request, id gen.ImageId, params gen.GetImageParams) {
	s.notImplemented(w, r, "getImage")
}
