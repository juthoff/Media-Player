package api

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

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
	// codeNotPlayable is a title the index holds whose file cannot be played as
	// it is — an unsupported container or codec, or a file that has left the
	// mount since the last scan. Named by the contract.
	codeNotPlayable = "not_playable"
	// codeForbidden is a credential that will not do: a stream token that does
	// not verify or has expired, or one that is valid and does not carry the
	// rights the operation needs.
	//
	// Not codeNotFound, which would deny that the route exists, and not
	// codeInvalidRequest, which would invite the caller to retry with a
	// different request when the only useful answer is to fetch a fresh URL or
	// present a different credential.
	codeForbidden = "forbidden"
	// codeUnauthorized is a token that is missing, malformed, unknown or
	// revoked. Named by the contract.
	//
	// One code for all four, matching the one answer internal/auth gives them:
	// the caller's next step is the same either way, and telling them apart tells
	// a forger whether the structure they guessed was right.
	codeUnauthorized = "unauthorized"
	// codeConflict is a request refused because of the state of what it names —
	// a pairing attempt already approved or already claimed.
	codeConflict = "conflict"
	// codeRateLimited is a caller making attempts faster than the server will
	// take them. It is answered with a Retry-After header.
	codeRateLimited = "rate_limited"
	// codeInternal is an unexpected failure. The detail stays in the log. Named
	// by the contract, which declares the response carrying it on every
	// operation.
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

// unauthorized answers a request whose credential was missing, malformed,
// unknown or revoked.
//
// One sentence for all four, and no detail. Which of them it was is exactly
// what a caller working through guesses would like to know, and it is never
// information the honest client needs: a device that is refused re-pairs, and an
// operator who is refused checks the token they configured.
//
// No WWW-Authenticate header. The contract describes none, and a browser that
// saw one on a fetch from the PWA would put up its own credential dialog over an
// application that has its own pairing screen.
func (s *Server) unauthorized(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, http.StatusUnauthorized, codeUnauthorized,
		"the request carried no usable credential", "")
}

// conflict answers a request refused because of the state of what it names,
// rather than because of anything wrong with the request itself.
func (s *Server) conflict(w http.ResponseWriter, r *http.Request, message string) {
	s.writeError(w, r, http.StatusConflict, codeConflict, message, "")
}

// tooManyRequests answers a caller that is going faster than the server will
// take, telling them how long to wait.
//
// The Retry-After header is set before the body, because writeError commits the
// status and no header can follow it. The contract declares that header on every
// 429 it describes, and a client that is told to back off without being told for
// how long backs off by guessing.
func (s *Server) tooManyRequests(w http.ResponseWriter, r *http.Request, retryAfter time.Duration, message string) {
	// Rounded up, so a caller that waits exactly as long as it was told is past
	// the window rather than landing on its last instant and being refused again.
	seconds := int(math.Ceil(retryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))

	s.writeError(w, r, http.StatusTooManyRequests, codeRateLimited, message, "")
}

// internalError logs a failure and answers with a body that says nothing about
// it.
//
// Everything reaching here is a failure the caller is not answerable for:
// mostly a wrapped storage error, which names tables, columns and identifiers,
// and occasionally a deployment fault such as internal/streaming refusing to
// sign without a usable key. The contract forbids all of that in an error body,
// so the cause goes to the log and the caller gets a fixed sentence: the
// alternative is one careless %w away from serving the schema.
//
// This is the contract's InternalError response, which every operation
// declares — so no handler has to decide whether a 500 is in its own list.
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
// The value-echoing case above cannot reach it today: every parameter the
// contract declares binds to a string, and a string cannot fail to parse. It
// is wired now rather than later because the first typed parameter added to
// the contract would otherwise silently inherit the generated default, and a
// plain-text body from one endpoint among all the others is not a difference
// anyone notices in review.
//
// A duplicate header does reach it, though, on any operation that declares a
// header parameter at all — streamMedia's Range, If-Range and If-None-Match,
// and getImage's If-None-Match — and that error names only the parameter and
// a count, never a value. Both operations declare the 400 this answers with
// in their own responses (#71); the RangeHeader, IfRangeHeader and
// IfNoneMatchHeader parameter descriptions are where a repeated header is
// named as its cause.
//
// A malformed percent-escape in a URL does not arrive here either — net/http
// rejects it while parsing the request line, before any handler runs.
func (s *Server) handleBindError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.WarnContext(r.Context(), "rejected a malformed request",
		"path", redactPath(r), "error", err)

	s.writeError(w, r, http.StatusBadRequest, codeInvalidRequest,
		"the request could not be understood", "")
}
