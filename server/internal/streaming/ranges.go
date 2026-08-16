package streaming

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/textproto"
	"path"
	"strconv"
	"strings"
	"time"
)

// MaxRangeLength is the longest Range header this server will look at, matching
// the contract's maxLength for the parameter.
//
// The contract says of that bound that it "describes the contract; it is not
// self-enforcing" — nothing in an HTTP server applies an OpenAPI constraint to
// a header. This constant and checkRange are where it becomes true.
//
// Exceeding it is answered 416, which says "unsatisfiable" where "too long"
// would be more precise. The contract declares only 200, 206, 304, 403, 404 and
// 416 on this operation, so 416 is the only refusal available; 400 or 431 would
// be a status no generated client is written to expect.
const MaxRangeLength = 1024

// rangeUnit is the only range unit this server understands. Compared
// case-sensitively, as net/http compares it, so the two cannot disagree about
// what counts as a range request.
const rangeUnit = "bytes="

// rangeDecision is what a Range header means for the response being built.
type rangeDecision int

const (
	// rangeAbsent is no Range header: the whole file.
	rangeAbsent rangeDecision = iota
	// rangeSingle is one satisfiable range. http.ServeContent parses the header
	// again and is what actually serves it.
	rangeSingle
	// rangeIgnored is a header that is present and must be disregarded, leaving
	// the whole file. The caller strips the header before handing off, because
	// http.ServeContent would otherwise reach its own conclusion about it.
	rangeIgnored
)

// checkRange decides what to do with a Range header against a file of the given
// size, refusing with a *RangeError anything this server will not serve.
//
// It exists because http.ServeContent cannot produce the 416 the contract
// describes. ServeContent writes a text/plain body carrying its own parse
// error, and it answers a multi-range request with a multipart/byteranges 206
// rather than a 416 at all. So the header is judged here first, and ServeContent
// only ever sees one it will agree with.
//
// That makes one rule load-bearing: everything accepted here must be accepted
// by net/http's parseRange too, because ServeContent re-parses the header and
// is what sets Content-Range and copies the bytes. The clamping cases below are
// where that is easy to get wrong — a range reaching past the end of the file
// is not an error, it is clamped — and ranges_test.go is the guard.
//
// The reverse does not have to hold: a header refused here never reaches
// ServeContent, so this may be, and in four places is, stricter than net/http —
// the length cap above, and the three noted where they happen.
func checkRange(header string, size int64) (rangeDecision, error) {
	if header == "" {
		return rangeAbsent, nil
	}
	if len(header) > MaxRangeLength {
		// rangeAbsent is the zero value on every error path below, not a
		// verdict: a caller that reads the decision without checking the error
		// first would serve a whole file for a header this just refused.
		return rangeAbsent, &RangeError{Size: size}
	}

	// An empty file has no satisfiable range, and net/http's answers for one
	// disagree with each other: a prefix range gets a 200, because ServeContent
	// special-cases an unsatisfiable range on a zero-length body, while a suffix
	// range gets a 206 carrying "bytes 0--1/0". Ignoring the header answers both
	// with the empty body the client is going to get regardless. Unreachable in
	// practice — a zero-byte file never probes as playable — but a stated answer
	// beats an accidental one.
	if size == 0 {
		return rangeIgnored, nil
	}

	if !strings.HasPrefix(header, rangeUnit) {
		return rangeAbsent, &RangeError{Size: size}
	}

	// Empty elements are dropped rather than counted, which is what net/http
	// does: "bytes=0-1," is one range to it and must stay one range here.
	var specs []string
	for _, spec := range strings.Split(header[len(rangeUnit):], ",") {
		if spec = textproto.TrimString(spec); spec != "" {
			specs = append(specs, spec)
		}
	}

	// No spec at all — "bytes=" or "bytes=,". net/http reads this as no ranges
	// and serves 200; this refuses it. A client that sent a range unit and then
	// no range asked a question this server would rather answer than guess at.
	if len(specs) == 0 {
		return rangeAbsent, &RangeError{Size: size}
	}

	// More than one range is the contract's own policy: "a request naming
	// several is answered with 416 rather than a multipart body — honouring a
	// long list would mean one seek per range against a network mount, which is
	// the cheapest way to make this server work hard."
	if len(specs) > 1 {
		return rangeAbsent, &RangeError{Size: size}
	}

	if err := checkSpec(specs[0], size); err != nil {
		return rangeAbsent, err
	}
	return rangeSingle, nil
}

// checkSpec reports whether one byte-range-spec is satisfiable against size,
// following net/http's parseRange exactly for everything it accepts.
func checkSpec(spec string, size int64) error {
	first, last, ok := strings.Cut(spec, "-")
	if !ok {
		return &RangeError{Size: size}
	}
	first, last = textproto.TrimString(first), textproto.TrimString(last)

	// A suffix range: the last N bytes.
	if first == "" {
		suffix, err := strconv.ParseInt(last, 10, 64)
		if err != nil || suffix < 0 {
			return &RangeError{Size: size}
		}
		// A suffix of zero selects nothing. net/http accepts it and emits a 206
		// carrying "bytes <size>-<size-1>/<size>", which is not a range any
		// client can act on; refusing is the stricter and more useful answer.
		if suffix == 0 {
			return &RangeError{Size: size}
		}
		// A suffix longer than the file is clamped to the whole file, not an
		// error. This is the case a stricter implementation gets wrong.
		return nil
	}

	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return &RangeError{Size: size}
	}
	// The one genuine unsatisfiable case, and the only one net/http reports as
	// errNoOverlap: a first byte at or past the end of the file.
	if start >= size {
		return &RangeError{Size: size}
	}

	// An open-ended range runs to the end of the file.
	if last == "" {
		return nil
	}

	end, err := strconv.ParseInt(last, 10, 64)
	if err != nil || start > end {
		return &RangeError{Size: size}
	}
	// A last byte past the end is clamped, not an error — the other half of the
	// clamping rule above.
	return nil
}

// ifRangeMatches reports whether a Range header may be honoured given the
// request's If-Range.
//
// RFC 7233 section 3.2 says a validator that does not match means the Range
// header is ignored entirely and the whole representation is sent.
// http.ServeContent reaches the same conclusion on its own, in checkIfRange, and
// the two have to agree: without this, a client resuming against a file that has
// changed would get a 416 from here where the RFC and ServeContent both say 200.
//
// An absent If-Range matches, which is the common case — a player seeking within
// one playback sends none.
func ifRangeMatches(r *http.Request, etag string, modTime time.Time) bool {
	ir := textproto.TrimString(r.Header.Get("If-Range"))
	if ir == "" {
		return true
	}

	// A weak validator never satisfies If-Range: the comparison is defined to be
	// strong, and net/http implements it as such. Answering false here is what
	// keeps the two in step.
	if strings.HasPrefix(ir, "W/") {
		return false
	}
	if strings.HasPrefix(ir, `"`) {
		return ir == etag
	}

	// If-Range may also carry a date rather than an entity tag. Truncated to a
	// second because that is the resolution an HTTP-date has.
	sent, err := http.ParseTime(ir)
	if err != nil || modTime.IsZero() {
		return false
	}
	return sent.Equal(modTime.Truncate(time.Second))
}

// entityTag derives an entity tag from what the file is right now.
//
// Size and modification time, the construction nginx uses. Both come from a stat
// of the open descriptor rather than from the index, so the tag describes the
// bytes about to be served rather than the bytes the last scan saw.
//
// Strong rather than weak, and that is not cosmetic: net/http compares If-Range
// with a strong comparison, which requires the tag to begin with a quote. A
// W/-prefixed tag would make every conditional seek fall back to a full 200,
// which is the opposite of what an entity tag is here for.
func entityTag(info fs.FileInfo) string {
	return fmt.Sprintf(`"%x-%x"`, info.ModTime().UTC().UnixNano(), info.Size())
}

// contentTypeFor maps a stored relative path to the media type the contract
// declares for it.
//
// Set explicitly so that http.ServeContent neither consults mime.TypeByExtension
// — whose answer for .m4v depends on /etc/mime.types existing in the add-on
// image, which is not something this server should depend on — nor sniffs, which
// would cost a 512-byte read and a seek back over SMB on every single request.
//
// The two extensions are the two the scanner indexes. Anything else cannot reach
// here through a playable row, so the fallback is the honest "some bytes" type
// rather than a guess.
func contentTypeFor(relPath string) string {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".mp4":
		return "video/mp4"
	case ".m4v":
		return "video/x-m4v"
	default:
		return "application/octet-stream"
	}
}
