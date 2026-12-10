package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"mime"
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

// errNotJSON reports a body with content whose Content-Type is not
// application/json.
//
// A browser sends text/plain, a form type or no type at all cross-origin without
// a preflight, and the pairing routes take no credential that would force one.
// Refusing every other type means the only request a cross-origin page could
// get read is one that needs a preflight, which the server never answers (#359).
// The simple request still reaches the server and is refused; on the pairing
// routes authenticate refuses it before the rate limit counts it.
var errNotJSON = errors.New("api: request body is not declared application/json")

// notJSONMessage is what a request refused for its body's type is told when the
// refusal comes before any handler, which would otherwise supply its own
// sentence.
const notJSONMessage = "request body must be sent as application/json"

// emptyBodyMessage is what a request with no body is told when a route that
// requires one refuses it before any handler, which would otherwise supply its
// own sentence.
const emptyBodyMessage = "a request body is required"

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
// Before any of that it refuses a body with content that is not declared
// application/json, with errNotJSON; that check is about who can send the
// request at all rather than what it says, and the sentinel's own comment has
// the reasoning. An empty body is never judged on its type — see io.EOF below.
//
// "The target type does not declare" is encoding/json's own notion of unknown,
// which folds case: DisallowUnknownFields only rejects a name that matches no
// declared field under bytes.EqualFold, so `allowemptyroot` binds to a field
// tagged `json:"allowEmptyRoot"` exactly as the correctly-cased name would
// (#99). That fold is Unicode simple case folding, not ASCII — U+017F (ſ)
// matches `s` — though no two closed-body field names this API declares fold
// together, so the wider set changes nothing about which field a name lands on.
// A decoder that compared exactly would make a mis-cased name a rejection
// instead, and the looser match is accepted because no caller of readBody is
// exposed by it:
//
//   - decodeScanRequest (StartScan) calls it directly, behind the admin token;
//   - decodeBody calls it for ApprovePairing and PreviewPairing, behind the
//     admin token or a Home Assistant user through Ingress (ADR 0038), whose
//     body declares only userCode; through pairingDeviceName, for IssuePairing,
//     behind the admin token; and for UpsertProgress, behind a device token
//     or a Home Assistant user through Ingress (#1560);
//   - decodeBody also calls it for StartPairing (through pairingDeviceName) and
//     ClaimPairing, which are unauthenticated, but their bodies declare exactly
//     one field each (deviceName, deviceCode), so a name that folds onto a
//     declared one can only ever bind that same field.
//
// Accepted for that reason, not overlooked, and pinned so that a decoder change
// reversing it fails rather than passes (#378): TestScanHandlers shows a
// mis-cased name reaching the scanner as the declared field, and the later of
// two spellings of one field winning; TestRequestBodyGuards shows every
// operation that reads a body answering its success status with every name
// upper-cased; TestPairingHandlers shows that a mis-cased name for the code the
// other side of the claim/approval boundary holds still matches nothing and is
// refused; and TestContract shows that no two closed-body names fold together.
//
// The decision itself, with the alternatives it was weighed against, is
// docs/decisions/0018; this comment keeps how the decoder produces it and which
// callers the exposure argument rests on, since those change with the code.
// The contract states the rule once, on ScanRequest's schema description, and
// every other closed body points there. ScanRequest.allowEmptyRoot is the
// sharpest instance, since it is the one field here that lets a scan tombstone
// a whole root's titles. A tombstone is not yet a deletion, but a title whose
// file does not come back is reaped for good once the retention window passes,
// or sooner when a later scan needs its row gone (docs/decisions/0011, 0013 and
// 0014).
//
// An over-limit body comes back as the *http.MaxBytesError itself, which
// rejectBody answers with 400 like any other bad body, not with the 413 a reader
// of MaxBytesReader might expect. r.Body is replaced with the limited reader as a
// side effect and is left part-read, so anything that reads it afterwards reads
// through the cap and finds the bytes consumed here, including the ones buffered
// below, already gone. Nothing here drains or closes the body on a refusal: what
// is left is net/http's once the handler returns, which drains up to a quarter
// megabyte of it before closing the connection, unless a tripped limit,
// signalled through baseWriter, has already told it to stop reading.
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

	// The media type is only judged once there is something to judge: a body
	// that is empty or only whitespace is "nothing was sent" under any header,
	// which keeps a bodiless startScan valid however its client labels it.
	// Small, because it only ever has to hold the one byte peeked at; the
	// decoder keeps a buffer of its own.
	body := bufio.NewReaderSize(r.Body, 512)
	if err := skipJSONSpace(body); err != nil {
		return err
	}
	if !isJSONMediaType(r.Header.Get("Content-Type")) {
		return errNotJSON
	}

	// INVARIANT: decode from body, never r.Body again — the bufio.Reader has
	// already pulled the document's opening bytes off the wire.
	decoder := json.NewDecoder(body)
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

// skipJSONSpace consumes the JSON whitespace at the front of body, leaving the
// first byte of content unread.
//
// The set is JSON's four bytes and nothing wider — not unicode.IsSpace — because
// it has to agree with json.Decoder about what an empty body is: a form feed is
// content to the decoder, so it is content here and gets its media type judged.
// io.EOF comes back unchanged when nothing but whitespace was sent.
func skipJSONSpace(body *bufio.Reader) error {
	for {
		b, err := body.ReadByte()
		if err != nil {
			return err
		}
		switch b {
		case ' ', '\t', '\n', '\r':
		default:
			return body.UnreadByte()
		}
	}
}

// isJSONMediaType reports whether a Content-Type header names application/json.
//
// mime.ParseMediaType lowercases the type and accepts any parameters, so
// `Application/JSON; charset=utf-8` passes. A header it cannot parse fails,
// even when it hands back a usable type alongside the error, and so does a
// structured-syntax type such as application/vnd.api+json: the contract names
// application/json and nothing else.
func isJSONMediaType(header string) bool {
	mediaType, _, err := mime.ParseMediaType(header)
	return err == nil && mediaType == "application/json"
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
