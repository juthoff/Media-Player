package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// maxRequestBody is the largest JSON body any operation accepts.
//
// The bodies this API takes are a playback position, a list of at most
// sixty-four identifiers, a device name and two pairing codes, so 64 KiB is
// orders of magnitude more than any of them needs and small enough that
// refusing costs nothing.
//
// A limit is necessary rather than tidy: json.Decoder reads a complete value
// into a growing buffer before any field is examined, so DisallowUnknownFields
// cannot refuse a single enormous string, and the server runs on a Pi with a
// gigabyte of memory. Two of those bodies arrive on the pairing routes, which
// take no credential at all — nothing upstream has vouched for the caller, so
// there this cap is the only thing between an anonymous request and that buffer.
const maxRequestBody = 64 << 10

// errTrailingContent reports a body carrying something after its JSON value.
var errTrailingContent = errors.New("api: trailing content after the request body")

// readBody decodes a JSON request body into what into points at.
//
// It refuses three things nothing else checks, because the generated server is
// the non-strict one and binds only parameters: a body larger than
// maxRequestBody, a field the target type does not declare, and a second
// document after the first. The middle one is how the contract's closed request
// objects are enforced — encoding/json ignores an unknown field unless asked not
// to — and the last is worth refusing for the same reason, since a client
// sending two positions has a bug that silently discarding one would hide.
//
// "The target type does not declare" is encoding/json's own notion of unknown,
// which is case-insensitive: DisallowUnknownFields only rejects a name with no
// case-insensitive match, so `allowemptyroot` binds to a field tagged
// `json:"allowEmptyRoot"` exactly as the correctly-cased name would (#99). A
// decoder that compared exactly would make that a rejection instead, but every
// closed body in this API sits behind a route this project already trusts to
// have vouched for the caller — decodeBody's admin- or device-token-checked
// caller for everything but the two pairing routes, and those two take no field
// this loose a match could arm anything with — so the fix would tighten a
// binding contract_test.go already pins as case-sensitive on the wire (every
// example in contracts/openapi.yaml is written in the declared casing) without
// closing a reachable gap. Accepted rather than fixed for that reason, not
// because it was overlooked; ScanRequest.allowEmptyRoot's own description
// carries the sharpest instance of it, since it is the one field here that
// authorises deleting data.
//
// It writes nothing to w. The writer is taken so that http.MaxBytesReader can
// tell net/http to stop reading a body it has already refused; the response to a
// refusal belongs to the caller, which is what decodeBody does with it. That
// signal is the reason for baseWriter below.
//
// io.EOF is returned for an empty body and passed through rather than folded
// into an error, so that an operation whose body is optional can tell "nothing
// was sent" from "what was sent is wrong". A body that is only whitespace reads
// as empty too; one that starts and stops short is io.ErrUnexpectedEOF and is
// not that case.
func (s *Server) readBody(w http.ResponseWriter, r *http.Request, into any) error {
	r.Body = http.MaxBytesReader(baseWriter(w), r.Body, maxRequestBody)

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}

	// A second value where there should be none. Anything but a clean end is
	// reported as itself rather than as errTrailingContent, so that a read that
	// failed partway is logged as what it was.
	switch err := decoder.Decode(new(struct{})); {
	case err == nil:
		return errTrailingContent
	case errors.Is(err, io.EOF):
		return nil
	default:
		return err
	}
}

// baseWriter unwraps a ResponseWriter down to the one net/http passed in.
//
// http.MaxBytesReader signals "stop reading, this body is refused" by type-
// asserting its writer against an unexported net/http interface. The assertion
// does not follow Unwrap, and every handler here is given the logging recorder
// rather than the original writer, so passing that through leaves the signal
// silently unsent — net/http then drains up to a quarter megabyte of a body the
// server has already decided to reject. Unwrapping first is what makes the limit
// cost what it looks like it costs.
func baseWriter(w http.ResponseWriter) http.ResponseWriter {
	for {
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return w
		}
		w = unwrapper.Unwrap()
	}
}

// decodeBody reads a required JSON body, writing the refusal itself and
// reporting whether the caller may continue.
//
// Required is the whole difference from readBody: an absent body arrives as
// io.EOF and is refused along with everything else, so an operation whose body
// is optional calls readBody and decides for itself.
//
// message is the sentence a rejected body answers with. It says what the server
// expected rather than what it got: the decoder's own error quotes the offending
// input, which is the caller's, and reflecting it back is how an error body
// becomes a way to probe the server. No field is named alongside it either — a
// body that would not decode has no one field to blame.
func (s *Server) decodeBody(w http.ResponseWriter, r *http.Request, into any, message string) bool {
	if err := s.readBody(w, r, into); err != nil {
		s.rejectBody(w, r, err, message)
		return false
	}
	return true
}

// rejectBody logs why a body was refused and answers 400.
//
// The cause is logged rather than returned for the reason handleBindError gives,
// and it is logged rather than dropped for the same reason handleBindError logs
// its own: "unknown field" naming the field is the one line that turns a client
// bug into a five-second diagnosis, and the response cannot carry it.
func (s *Server) rejectBody(w http.ResponseWriter, r *http.Request, err error, message string) {
	s.logger.WarnContext(r.Context(), "rejected a request body",
		"path", redactPath(r), "error", err)

	s.invalid(w, r, message, "")
}
