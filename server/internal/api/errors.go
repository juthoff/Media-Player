package api

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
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
	// codeMisdirected is a request naming a host this server does not answer
	// to. Named by the contract, which declares the response carrying it on
	// every operation. See checkHost.
	codeMisdirected = "misdirected_request"
)

// maxLoggedHostBytes bounds how much of a refused Host value reaches the log.
// 255 is the longest name DNS can carry; anything past it is not a name a
// household could have meant, and the header is the caller's to make as long
// as net/http's header limit allows.
const maxLoggedHostBytes = 255

// internalErrorMessage is the fixed sentence every 500 carries, whatever failed.
const internalErrorMessage = "the request could not be completed"

// encodeFailureBody is the 500 body writeJSON falls back to when the value it
// was handed cannot be encoded: gen.Error{Code: codeInternal, Message:
// internalErrorMessage} as JSON, newline-terminated like every other body. It
// is written out rather than marshalled so the fallback can neither fail in
// turn nor recurse into writeJSON. TestEncodeFailureBody holds it to what the
// contract type marshals to.
//
// It is a constant, not a package-level json.Marshal, because package init
// is not only the server's: internal/memlimit's trampoline is mediaserver
// re-executed, and it runs every package's init under the server's own
// RLIMIT_AS before it lowers that limit for its child. Close to the floor
// that boot is unreliable (#755): this Go build then intermittently faults
// on its own text or misreads its own read-only data, wherever init happens
// to be, and a marshal here reported that as "invalid jsontext.Token". A
// constant takes this package out of that lottery. It does not make a boot
// that close to the floor safe; deploy/addon/README.md sizes a limit with
// headroom for that reason.
const encodeFailureBody = `{"code":"` + codeInternal + `","message":"` + internalErrorMessage + `"}` + "\n"

// writeJSON writes v as a JSON response with the given status.
//
// The value is marshalled before anything is written, so the status line only
// goes out once there is a body to back it. A value that cannot be encoded — a
// non-finite float is the only kind, and both routes into the index refuse
// those where they enter — is logged and answered with the contract's 500
// instead of the caller's status over an empty body (#67).
//
// A failure writing the body, once the status has gone, cannot be reported to
// the client; it is a connection that has gone away. It is logged, which is the
// only remaining honest option. The body is written in a single call, so a
// write that fails takes all of it or none of it.
//
// The body ends with a newline, as json.Encoder.Encode's always did.
func (s *Server) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "encoding a response body failed",
			"path", redactPath(r), "error", err)
		status, body = http.StatusInternalServerError, []byte(encodeFailureBody)
	} else {
		body = append(body, '\n')
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if _, err := w.Write(body); err != nil {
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
// the log instead, unless that value is a credential.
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
	// the window rather than landing on its last instant and being refused again,
	// and never less than one second.
	seconds := max(1, int(math.Ceil(retryAfter.Seconds())))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))

	s.writeError(w, r, http.StatusTooManyRequests, codeRateLimited, message, "")
}

// misdirected answers a request naming a host this server does not answer to.
//
// It writes no log record of its own. The request line logRequest writes for
// every response carries the refused name whenever the status is 421 (see
// attrs), which is what an operator locked out by a name their router hands
// out needs to see — and one record per refusal rather than two keeps a page
// that rebound its name and loops on fetch from doubling what it costs the
// log. The body does not echo the name, for the reason missing gives.
func (s *Server) misdirected(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, http.StatusMisdirectedRequest, codeMisdirected,
		"this server does not answer to the host the request named", "")
}

// loggableHost renders the name a request carried for the log: control and
// bidi characters stripped, invalid UTF-8 dropped and the result capped at
// maxLoggedHostBytes, since it is text the caller chose.
func loggableHost(r *http.Request) string {
	host := strings.ToValidUTF8(textsafe.StripControlAndBidi(r.Host), "")
	if len(host) > maxLoggedHostBytes {
		// The cut can land inside a multi-byte rune; the half is dropped
		// rather than logged as a byte that is not text.
		host = strings.ToValidUTF8(host[:maxLoggedHostBytes], "")
	}
	return host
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
		internalErrorMessage, "")
}

// handleBindError answers a request whose path parameters or headers the
// generated code could not bind.
//
// It replaces the generated default, which writes a plain-text body containing
// the underlying parse error. That error names the parameter and echoes the
// value, so it belongs in the log rather than the response — the value came
// from the caller, and reflecting it back is how an error body becomes a way to
// probe the server. What reaches the log goes through loggableBindError first,
// because on two routes the value is itself the credential, and on a third it
// names a file that must not be logged either.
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
// and getImage's and getSubtitle's If-None-Match — and that error names only
// the parameter and a count, never a value. All three declare the 400 this
// answers with in their own responses (#71); the RangeHeader, IfRangeHeader and
// IfNoneMatchHeader parameter descriptions are where a repeated header is
// named as its cause.
//
// A malformed percent-escape in a URL does not arrive here either — net/http
// rejects it while parsing the request line, before any handler runs.
func (s *Server) handleBindError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.WarnContext(r.Context(), "rejected a malformed request",
		"path", redactPath(r), "error", loggableBindError(r, err))

	s.writeError(w, r, http.StatusBadRequest, codeInvalidRequest,
		"the request could not be understood", "")
}

// The routes whose requests carry a value that must not reach a log, as
// ServeMux reports the pattern a request matched. They are the patterns the
// generated code registers, which has no base URL here (see Handler). Each is
// the method and the path the request log writes for the route, which is the
// contract's spelling of it.
const (
	// streamMediaPattern is streamMedia's route: the token in its path is a
	// signed credential until it expires.
	streamMediaPattern = http.MethodGet + " " + redactedStreamPath
	// getImagePattern is getImage's route: the id in its path is the whole
	// credential and never expires (ADR 0010).
	getImagePattern = http.MethodGet + " " + redactedImagePath
	// getSubtitlePattern is getSubtitle's route. Its id is not the credential
	// — the device token is — but it is kept out of the log all the same, as
	// ADR 0019 requires: it names a file of the film's dialogue and never
	// expires.
	getSubtitlePattern = http.MethodGet + " " + redactedSubtitlePath
)

// streamLoggableParams are the parameters on streamMedia whose rejected values
// may be logged: the conditional and range headers, none of which carries the
// token.
var streamLoggableParams = map[string]bool{
	"Range":         true,
	"If-Range":      true,
	"If-None-Match": true,
}

// loggableBindError renders a bind error for the log, with the rejected value
// withheld on the routes where a value can be a credential, or names a file
// redactPath keeps out of the log.
//
// The generated binder quotes the value it refused, and redactPath is no help
// here — the value sits inside the error, not the path. Today every parameter
// binds to a string and nothing can quote one; this exists so that the day the
// contract constrains one, a malformed credential is not written to a log that
// outlives it.
//
// Off those routes the error is logged as it is: other operations bind a
// path parameter called id that is no credential, and a rejected title id is
// what someone reading the log needs to see. On them it is an allowlist rather
// than a list of credentials, because getImage's and getSubtitle's
// If-None-Match carry the id back as their ETag, and because a credential
// parameter renamed in the contract must fail closed, not open. A parameter
// that is not listed keeps its
// name and loses its value; an error this does not recognise loses both.
//
// The route is the pattern ServeMux matched rather than a reading of the path,
// so it is the router's decision by construction. A credential added on any
// other route has to be added here, as it does to redactPath.
func loggableBindError(r *http.Request, err error) string {
	var loggable map[string]bool
	switch r.Pattern {
	case streamMediaPattern:
		loggable = streamLoggableParams
	case getImagePattern, getSubtitlePattern:
		// Every parameter either operation takes is, or echoes as its ETag,
		// the id in the path.
	default:
		return err.Error()
	}

	// Asserted rather than unwrapped with errors.As: the generated code hands
	// these over bare, and an outer wrapper would bring its own text, which
	// cannot be shown not to quote the value.
	var name string
	switch bindErr := err.(type) { //nolint:errorlint // asserted bare, see above
	case *gen.TooManyValuesForParamError:
		// A name and a count, never a value — and the one bind error a request
		// can actually produce today.
		return bindErr.Error()
	case *gen.InvalidParamFormatError:
		name = bindErr.ParamName
	case *gen.UnmarshalingParamError:
		name = bindErr.ParamName
	default:
		return "a parameter could not be bound (redacted)"
	}

	if loggable[name] {
		return err.Error()
	}
	return "invalid value for parameter " + name + " (redacted)"
}
