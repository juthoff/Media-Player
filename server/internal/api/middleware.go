package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"slices"
	"strings"
	"time"
)

// streamPrefix is the path prefix of the media-streaming route. It is the one
// place two policies key off: the write deadline does not apply to it, and its
// path is redacted before it reaches a log.
const streamPrefix = "/stream/"

// redactedStreamPath is what a streaming request's path is logged as. It
// matches the contract's own spelling of the route.
const redactedStreamPath = "/stream/{token}"

// imagePrefix is the path prefix of the thumbnail-serving route. Unlike
// streamPrefix it affects only redaction: an image is small enough that
// jsonWriteTimeout already suits it, so nothing here skips the write deadline
// for it the way isStreamPath does.
const imagePrefix = "/api/v1/images/"

// redactedImagePath is what an image request's path is logged as. It matches
// the contract's own spelling of the route.
const redactedImagePath = "/api/v1/images/{id}"

// subtitlePrefix is the path prefix of the subtitle-serving route. Like
// imagePrefix it affects only redaction; a subtitle file is a few kilobytes.
const subtitlePrefix = "/api/v1/subtitles/"

// redactedSubtitlePath is what a subtitle request's path is logged as. It
// matches the contract's own spelling of the route.
const redactedSubtitlePath = "/api/v1/subtitles/{id}"

// redactedTail stands in for the rest of a path that the router and a decoded
// reading disagree about, from the segment where they part. See withheldPath.
const redactedTail = "{redacted}"

// jsonWriteTimeout bounds how long a JSON handler may take to write its
// response. It is generous for a query against a local SQLite file, and short
// enough that a client which stops reading cannot hold a connection open
// indefinitely.
const jsonWriteTimeout = 30 * time.Second

// redactPath renders a request path for logging.
//
// Anything under the streaming route collapses to a literal, because the rest
// of that path is an HMAC-signed token: a credential until it expires. The LAN
// runs plain HTTP and a log file outlives a token by a wide margin, so the
// token must not reach one. Query strings never reach a log at all, which is
// why this takes a path rather than a URL — passing the whole URL would make
// the safe behaviour depend on remembering to strip it.
//
// The path is cleaned before the prefix is tested, and that is the whole
// difference between a control and a control-shaped comment. r.URL.Path is
// whatever the client sent, so //stream/TOKEN, /./stream/TOKEN and
// /media/../stream/TOKEN all fail a raw prefix test while still naming the
// streaming route, and so does a percent-encoded literal such as
// /%73tream/TOKEN, which the router unescapes before it matches. net/http
// cleans the path and redirects only after this middleware has already logged,
// so a plain HasPrefix would write the token out in full and the request would
// still look ordinary. The realistic cause is not an attacker but a client
// joining a URL against a base that ends in a slash.
//
// A path the router does not send to any of the three routes can still spell
// a credential out once decoded: /stream%2FTOKEN is one segment to the router
// and a 404, but its decoded path is /stream/TOKEN. withheldPath covers that
// case without filing the request as playback.
//
// Identifiers elsewhere in a path are opaque but not secret, and are logged as
// they are; without them a log line cannot say which title a request was for.
//
// An image id is the first exception, and redacted the same way a stream token
// is despite being the weaker credential. A first pass over this reasoned that
// weaker meant safer to log — an image id never expires, so the log cannot
// outlive it the way it outlives a stream token — but that has the direction
// backwards: never expiring is exactly why a copy sitting in an unrotated log
// is worse, not better, since nothing will ever make that copy stop working.
// ADR 0010 states plainly that this value is getImage's whole authentication;
// a log line is not a place to keep repeating it.
//
// A subtitle id is the second, redacted although getSubtitle checks the device
// token and the id alone opens nothing: it names a file of the film's dialogue,
// never expires, and ADR 0019 asks for it to be kept out of the log as an
// image id is.
func redactPath(r *http.Request) string {
	for _, route := range redactedRoutes {
		if routesUnder(r, route.segments) {
			return route.redacted
		}
	}
	if withheld, ok := withheldPath(r); ok {
		return withheld
	}
	return r.URL.Path
}

// withheldPath renders a path that does not route to the streaming, image or
// subtitle route but whose decoded form names one, and reports whether r is
// such a path.
//
// The router and a decoded reading part company at the first segment that
// unescapes to something containing a separator or to a dot segment: before
// it the two agree, and from it on only the router's reading is real. So the
// segments before it are kept, decoded as the rest of a log line is, and
// everything from it on becomes redactedTail. A credential the decoded form
// spells out always lies past that point — were it before, the router would
// have read the route too, and the request would have been redacted as one.
//
// The request is deliberately not logged as the route. The router sent it
// elsewhere, so /api/v1/series/%2E%2E%2F…stream%2Fx still reads as a probe of
// /api/v1/series/ rather than as playback, and nothing a client can do with
// escapes puts a request it made under the streaming route in the log.
func withheldPath(r *http.Request) (string, bool) {
	decoded := path.Clean(r.URL.Path)
	namesRoute := slices.ContainsFunc(redactedRoutes, func(route redactedRoute) bool {
		return underPrefix(decoded, route.prefix)
	})
	if !namesRoute {
		return "", false
	}

	var kept strings.Builder
	rest := strings.TrimPrefix(path.Clean(r.URL.EscapedPath()), "/")
	for rest != "" {
		var segment string
		segment, rest, _ = strings.Cut(rest, "/")
		unescaped, err := url.PathUnescape(segment)
		if err != nil || strings.Contains(unescaped, "/") || unescaped == "." || unescaped == ".." {
			break
		}
		kept.WriteString("/")
		kept.WriteString(unescaped)
	}
	return kept.String() + "/" + redactedTail, true
}

// underPrefix reports whether a cleaned path is prefix or lies below it.
//
// The equality clause is not redundant with the prefix test: path.Clean strips
// the trailing slash, so a bare /stream/ arrives here as /stream.
func underPrefix(cleaned, prefix string) bool {
	return cleaned == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(cleaned, prefix)
}

// isStreamPath reports whether a request will be routed to the streaming route,
// whatever spelling it arrived in.
//
// Both callers have to agree on this: the request log redacts on it, and the
// write deadline is skipped on it. A path that one recognised and the other did
// not would either log a credential or cut a stream short.
//
// The test is routesUnder's, which matches the way ServeMux does: on the
// escaped path, cleaned, split on its literal separators, with each segment
// unescaped only after the split. Both halves of that matter, because each one
// alone lets the classifier disagree with routing:
//
//   - Classifying on the decoded path instead lets an escaped separator move a
//     request onto the route on paper. A request to
//     /api/v1/series/%2E%2E%2F%2E%2E%2F%2E%2E%2Fstream%2Fx carries no literal
//     ".." for the router to collapse, so it reaches GetSeries, while its
//     decoded path cleans to /stream/x. That would record an ordinary metadata
//     probe as a playback request and skip the deadline on a handler that is
//     not streaming.
//   - Comparing the escaped path as a string instead misses an escaped letter.
//     /%73tream/TOKEN reaches the streaming handler, because the mux unescapes
//     the segment to "stream" before matching it, and a plain prefix test would
//     log its token in full and bound the stream to jsonWriteTimeout (#353).
//
// The result is deliberately a superset of the route rather than the route
// itself. /stream, /stream/a/b and POST /stream/TOKEN are all classified here
// and all answered by the "/" fallback or a redirect, which costs a redacted
// 404 and nothing else. That is also why this is not asked of the matched
// pattern, the way authenticate asks: "/" matches every method and every path
// no route claims, so a request that reports it may still carry a token, and
// redacting on the pattern alone would log one. middleware_test.go holds the
// classifier to the server's own mux in both directions.
//
// All of this assumes the routing net/http has used since Go 1.22. The older
// matcher, which GODEBUG=httpmuxgo121=1 restores, routes on the decoded path
// and would disagree on the series request above.
func isStreamPath(r *http.Request) bool {
	return routesUnder(r, streamSegments)
}

// streamSegments is streamPrefix as the literal segments routesUnder compares.
var streamSegments = prefixSegments(streamPrefix)

// redactedRoute is one route whose requests are logged as the route rather
// than as the path they carried.
type redactedRoute struct {
	// prefix is the route's path prefix, trailing separator included. It is
	// what withheldPath looks for in a decoded path.
	prefix string
	// redacted is what a request to the route is logged as.
	redacted string
	// segments is prefix as the literal segments routesUnder compares, which
	// is how redactPath decides that a request is routed here.
	segments []string
}

// redactedRoutes are the routes redactPath and withheldPath both go by, so
// the two cannot disagree about which routes carry a value to keep out of a
// log. No request is routed under two of them, so their order decides nothing.
//
// An image or a subtitle is classified by routesUnder for the reason
// isStreamPath gives, an encoded letter included. Only the stream entry has a
// second reader: an image or a subtitle is small enough that jsonWriteTimeout
// suits it, so nothing skips the write deadline for either.
var redactedRoutes = []redactedRoute{
	{
		prefix:   streamPrefix,
		redacted: redactedStreamPath,
		segments: streamSegments,
	},
	{
		prefix:   imagePrefix,
		redacted: redactedImagePath,
		segments: prefixSegments(imagePrefix),
	},
	{
		prefix:   subtitlePrefix,
		redacted: redactedSubtitlePath,
		segments: prefixSegments(subtitlePrefix),
	},
}

// prefixSegments splits a route prefix into its literal segments, once, at
// package initialisation rather than on every request.
func prefixSegments(prefix string) []string {
	return strings.Split(strings.Trim(prefix, "/"), "/")
}

// routesUnder reports whether r's path, read the way ServeMux reads it to
// route, begins with the literal segments given.
//
// The escaped path is cleaned and split on its literal separators first, and
// only then is each segment unescaped, as the mux does it: an escaped separator
// therefore stays inside its segment, while an escaped letter compares as the
// letter. A segment that does not unescape is compared as it stands, which is
// the mux's own fallback too.
//
// A bare /stream/ cleans to /stream, so the prefix's trailing separator is not
// required of the path; only its segments are.
func routesUnder(r *http.Request, literals []string) bool {
	// Clean sees %2E%2E as an ordinary name, not a step up, so only a literal
	// ".." collapses here — the same dot segments the mux collapses before it
	// routes. The split stops one past the literals: the path is the client's,
	// up to the server's header limit, and splitting all of it would cost a
	// slice header per segment on every request for segments nothing reads.
	segments := strings.SplitN(strings.TrimPrefix(path.Clean(r.URL.EscapedPath()), "/"), "/", len(literals)+1)
	if len(segments) < len(literals) {
		return false
	}
	for i, literal := range literals {
		segment := segments[i]
		if unescaped, err := url.PathUnescape(segment); err == nil {
			segment = unescaped
		}
		if segment != literal {
			return false
		}
	}
	return true
}

// recorder wraps a ResponseWriter to capture what was written, so the request
// log can report a status and a byte count.
//
// It implements three interfaces beyond ResponseWriter, and all three matter:
//
//   - Unwrap, so http.ResponseController can reach the underlying writer. The
//     write deadline below is set through the controller and would fail
//     without it.
//   - Flush, so a handler that streams incrementally still reaches the client.
//   - ReadFrom, so the kernel's sendfile path survives the wrapping. Without
//     it, net/http cannot recognise the underlying writer and range serving
//     falls back to copying every byte through userspace — on a box where those
//     bytes already cross one gigabit link, that is the difference between idle
//     and busy.
type recorder struct {
	// ResponseWriter is the writer being wrapped.
	http.ResponseWriter
	// status is the status code written, defaulting to 200 for a handler that
	// writes a body without calling WriteHeader.
	status int
	// bytes is how much body has been written.
	bytes int64
	// wrote reports whether the response has begun — a status line sent, or a
	// body byte written. Once it is true nothing can change the response, which
	// is what panic recovery checks before trying to replace it with a 500.
	wrote bool
}

// WriteHeader records the status on its way through.
func (rec *recorder) WriteHeader(status int) {
	rec.status = status
	rec.wrote = true
	rec.ResponseWriter.WriteHeader(status)
}

// Write records the body size on its way through.
func (rec *recorder) Write(b []byte) (int, error) {
	rec.wrote = true
	n, err := rec.ResponseWriter.Write(b)
	rec.bytes += int64(n)
	return n, err
}

// Unwrap returns the wrapped writer, which is how http.ResponseController
// finds the interfaces this type does not implement itself.
func (rec *recorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

// Flush forwards a flush to the wrapped writer when it supports one.
func (rec *recorder) Flush() {
	if f, ok := rec.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// ReadFrom forwards a whole-reader copy to the wrapped writer when it supports
// one, preserving the kernel-level copy net/http would otherwise use, and falls
// back to a plain copy when it does not.
func (rec *recorder) ReadFrom(src io.Reader) (int64, error) {
	rec.wrote = true
	if rf, ok := rec.ResponseWriter.(io.ReaderFrom); ok {
		n, err := rf.ReadFrom(src)
		rec.bytes += n
		return n, err
	}
	n, err := io.Copy(rec.ResponseWriter, src)
	rec.bytes += n
	return n, err
}

// recoverPanic turns a panic in a handler into a 500 rather than a dropped
// connection.
//
// It sits inside logRequest rather than outside it, which costs coverage of a
// panic in the logger itself and buys two things worth more. The writer it
// receives is the recorder, so recovery can tell whether a response has already
// begun: appending WriteHeader(500) to a half-written body produces a corrupt
// response and a "superfluous WriteHeader" line, and that becomes reachable as
// soon as a handler streams. And because logRequest defers its own record, a
// panicking request still produces a request line instead of only the panic.
func (s *Server) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			// http.ErrAbortHandler is net/http's documented way for a handler
			// to give up on a connection deliberately. Recovering from it would
			// convert an intentional abort into an error response on a
			// connection the handler has already decided to drop. Matched with
			// errors.Is so a wrapped one is still honoured, and re-raised as the
			// bare sentinel: net/http suppresses its own panic log only for a value
			// equal to http.ErrAbortHandler, and would otherwise print a wrapper's
			// text, which loggablePanic exists to keep out of the log.
			if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(http.ErrAbortHandler)
			}

			s.logger.ErrorContext(r.Context(), "handler panicked",
				"method", r.Method, "path", redactPath(r), "panic", loggablePanic(recovered))

			// Nothing useful can be sent once bytes have gone out: the status
			// line is already on the wire. Dropping the connection is the
			// honest outcome, and net/http treats a re-panic as exactly that. The
			// re-panic is the sentinel, not the recovered value: net/http prints
			// any other value with %v to its ErrorLog, which is the add-on log,
			// and that would undo loggablePanic one line after the record above.
			if rec, ok := w.(*recorder); ok && rec.wrote {
				panic(http.ErrAbortHandler)
			}

			s.writeError(w, r, http.StatusInternalServerError, codeInternal,
				"the server failed to handle this request", "")
		}()

		next.ServeHTTP(w, r)
	})
}

// loggablePanic renders a recovered panic value for the log, with its text
// withheld unless the Go runtime produced it.
//
// redactPath keeps a credential out of the path a panic record names, but the
// panic value is free text from whoever panicked: an *fs.PathError names a
// file under the library mount, and a panic(fmt.Sprintf(...)) added later could
// quote a stream token. So this is an allowlist rather than a screen. A
// runtime.Error (a nil dereference, an index out of range, a write to a nil
// map) is built by the runtime from no request data and is the diagnostic
// worth keeping, so its message is logged. Every other value is logged only
// by its type, and a new panic site is withheld by default rather than
// leaking until someone notices. The cost is that a deliberate panic("...")
// loses its message, which the type and the redacted route have to make up
// for.
//
// The runtime.Error is asserted directly rather than found with errors.As. A
// wrapper brings its own text, which cannot be shown not to quote a value,
// the same reasoning loggableBindError applies.
func loggablePanic(recovered any) string {
	if err, ok := recovered.(runtime.Error); ok {
		return err.Error()
	}
	return fmt.Sprintf("value of type %T withheld", recovered)
}

// logRequest records one line per request.
//
// The path is redacted and the query string is never included; see redactPath.
// The record is deferred so that a request which panics is still logged — the
// panic record alone says what went wrong but not what was asked for.
func (s *Server) logRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}

		defer func() {
			s.logger.LogAttrs(r.Context(), levelFor(rec.status), "request",
				attrs(r, rec, time.Since(started))...)
		}()

		next.ServeHTTP(rec, r)
	})
}

// writeDeadline bounds how long a JSON handler may spend writing.
//
// The server sets no WriteTimeout of its own, because one long enough for a
// feature film would leave the metadata API open to a slow reader for the same
// duration, and one short enough for the metadata API would cut every stream.
// The policy is therefore per route rather than per server: a deadline here,
// and, for the streaming route, whatever rolling deadline the handler that
// serves it decides on as it copies.
func (s *Server) writeDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isStreamPath(r) {
			// A failure here means the writer does not support deadlines, which
			// is the case under httptest. The request is still served; it
			// simply runs without the bound. It is logged rather than dropped
			// because the other way this fails is a future middleware wrapping
			// the writer without an Unwrap method, which would silently disable
			// the deadline on every request instead of one.
			if err := http.NewResponseController(w).SetWriteDeadline(
				time.Now().Add(jsonWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				s.logger.WarnContext(r.Context(), "could not set a write deadline",
					"path", redactPath(r), "error", err)
			}
		}
		next.ServeHTTP(w, r)
	})
}
