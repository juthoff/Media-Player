package api

import (
	"encoding/json"
	"net/http"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
)

// Error codes this server emits. The contract describes the set as open, so a
// client treats an unrecognised code as a generic failure; these are the ones
// that exist today.
const (
	// codeNotFound is a path that matches no route, or a title that is not in
	// the index.
	codeNotFound = "not_found"
	// codeInvalidRequest is a request the server could not bind — a path
	// parameter of the wrong shape, or a malformed header.
	codeInvalidRequest = "invalid_request"
	// codeNotImplemented is an operation the contract declares that this build
	// does not serve yet.
	codeNotImplemented = "not_implemented"
	// codeInternal is an unexpected failure. The detail stays in the log.
	codeInternal = "internal_error"
)

// writeJSON writes v as a JSON response with the given status.
//
// An encoding failure cannot be reported to the client: the status line and
// headers have already gone out by the time the encoder runs, so there is no
// way to turn a partial body into an error response. It is logged instead,
// which is the only remaining honest option.
func (s *Server) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.logger.ErrorContext(r.Context(), "writing a response body failed",
			"path", redactPath(r.URL.Path), "error", err)
	}
}

// writeError writes the contract's error shape.
//
// details is optional and is omitted when empty. Nothing passed to it may carry
// an absolute filesystem path, a token, a signed URL or a database identifier —
// the contract forbids all four in an error body, and an internal error passed
// through untouched is the easiest way to break that.
func (s *Server) writeError(w http.ResponseWriter, r *http.Request, status int, code, message, details string) {
	body := gen.Error{Code: code, Message: message}
	if details != "" {
		body.Details = &details
	}
	s.writeJSON(w, r, status, body)
}

// notFound answers a path that matched no route.
//
// net/http's own answer is a plain-text body, which no client of this API is
// written to parse; every response this server produces carries the contract's
// error shape, including the ones the contract does not describe.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, http.StatusNotFound, codeNotFound, "no such endpoint", "")
}

// handleBindError answers a request whose path parameters or headers the
// generated code could not bind.
//
// It replaces the generated default, which writes a plain-text body containing
// the underlying parse error. That error names the parameter and echoes the
// value, so it belongs in the log rather than the response — the value came
// from the caller, and reflecting it back is how an error body becomes a way to
// probe the server.
//
// Nothing can reach it today: every parameter the contract declares binds to a
// string, and a string cannot fail to parse. It is wired now rather than later
// because the first typed parameter added to the contract would otherwise
// silently inherit the generated default, and a plain-text body from one
// endpoint among thirteen is not a difference anyone notices in review.
//
// A malformed percent-escape in a URL does not arrive here either — net/http
// rejects it while parsing the request line, before any handler runs.
func (s *Server) handleBindError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.WarnContext(r.Context(), "rejected a malformed request",
		"path", redactPath(r.URL.Path), "error", err)

	s.writeError(w, r, http.StatusBadRequest, codeInvalidRequest,
		"the request could not be understood", "")
}
