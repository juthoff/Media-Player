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
	// codeNotFound is a path that matches no route, or a title or library the
	// index does not hold.
	codeNotFound = "not_found"
	// codeInvalidRequest is a request the server understood and will not act
	// on: a parameter it could not bind, a body it could not decode, or a value
	// that breaks a rule the contract states and no schema check covers.
	codeInvalidRequest = "invalid_request"
	// codeNotImplemented is an operation the contract declares that this build
	// does not serve yet.
	codeNotImplemented = "not_implemented"
	// codeNotPlayable is a title the index holds whose file cannot be played as
	// it is — an unsupported container or codec, or a file that has left the
	// mount since the last scan. Named by the contract.
	codeNotPlayable = "not_playable"
	// codeForbidden is a stream token that does not verify or has expired.
	//
	// Not codeNotFound, which would deny that the route exists, and not
	// codeInvalidRequest, which would invite the caller to retry with a
	// different request when the only useful answer is to fetch a fresh URL.
	codeForbidden = "forbidden"
	// codeInternal is an unexpected failure. The detail stays in the log.
	codeInternal = "internal_error"
	// codeScanInProgress is a second scan asked for while one is running.
	codeScanInProgress = "scan_in_progress"
)

// writeJSON writes v as a JSON response with the given status.
//
// An encoding failure cannot be reported to the client: the status line and
// headers have already gone out by the time the encoder runs, so there is no
// way to turn the result into an error response. It is logged instead, which is
// the only remaining honest option. What the client sees is a status and a
// content type with an empty body rather than a truncated one — Encode marshals
// the whole value into a buffer and writes it in a single call, so a value it
// cannot marshal never reaches the wire — and the one value that could produce
// it, a non-finite float, is refused where it enters: by ffprobe's parser on the
// way into the index, and by upsertProgress on the way in from a request.
func (s *Server) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.logger.ErrorContext(r.Context(), "writing a response body failed",
			"path", redactPath(r), "error", err)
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

// missing answers a request for a title the index does not hold.
//
// The identifier is not echoed back. It came from the caller, and reflecting it
// into a response body is how an error becomes a way to probe what a server
// holds — the same reason handleBindError below keeps the value it rejected in
// the log instead.
func (s *Server) missing(w http.ResponseWriter, r *http.Request, message string) {
	s.writeError(w, r, http.StatusNotFound, codeNotFound, message, "")
}

// invalid answers a request the server understood and will not act on. detail
// names the field at fault and must never quote its value.
func (s *Server) invalid(w http.ResponseWriter, r *http.Request, message, detail string) {
	s.writeError(w, r, http.StatusBadRequest, codeInvalidRequest, message, detail)
}

// internalError logs a failure and answers with a body that says nothing about
// it.
//
// Everything reaching here is a wrapped storage error, and those name tables,
// columns and identifiers — all of which the contract forbids in an error body.
// So the cause goes to the log and the caller gets a fixed sentence: the
// alternative is one careless %w away from serving the schema.
func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	s.logger.ErrorContext(r.Context(), "an operation failed",
		"operation", operation, "path", redactPath(r), "error", err)

	s.writeError(w, r, http.StatusInternalServerError, codeInternal,
		"the request could not be completed", "")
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
		"path", redactPath(r), "error", err)

	s.writeError(w, r, http.StatusBadRequest, codeInvalidRequest,
		"the request could not be understood", "")
}
