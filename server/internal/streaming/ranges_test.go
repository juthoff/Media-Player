// Tests for what internal/streaming does with a Range header, an If-Range
// validator and the two headers it sets itself.
//
// Package streaming_test, driving Serve through httptest against a real file
// under a real root, rather than calling checkRange directly. The unexported
// parser could be reached from inside the package, and reaching it would prove
// less: the rule this file exists to guard is that everything this server
// accepts must be accepted by net/http's own parseRange too, because
// http.ServeContent re-parses the header and is what actually sets Content-Range
// and copies the bytes. Asserting the status, the Content-Range and the bytes
// that came back is what makes the two agree; asserting checkRange's return
// value would only say that this package agrees with itself. The api package's
// end-to-end tests cross-check the same headers one layer up, over a real client
// round-trip.
//
// The reverse does not have to hold, and in three places this server is
// deliberately stricter than net/http: a multi-range request, a range unit with
// no range after it, and a zero-length suffix. Each is a row in the refusal
// table with a note saying so.
//
// The index harness, the fixture builder and the request helper live in
// streamer_test.go.
//
// Scenarios:
//  1. a range this server accepts is one net/http then serves — checks, per
//     header: the status code, Content-Range, Content-Length, Accept-Ranges and
//     the bytes on the wire against the bytes on disk
//  2. a range this server refuses never reaches ServeContent — checks, per
//     header: that Serve returns a *RangeError, RangeError.Size, that no bytes
//     were written, and that no Content-Range was set
//  3. an empty file ignores the header rather than refusing it — checks: the
//     status code, the body length, and the absence of Content-Range
//  4. an If-Range validator decides whether the range is honoured — checks, per
//     validator: the status code and Content-Range
//  5. the response names the media type the contract declares — checks: the
//     Content-Type for each indexed extension, for each of them spelled in
//     capitals, for one that cannot reach a playable row and for a name carrying
//     no extension at all
//  6. the response describes the bytes on the mount, not the row in the index —
//     checks: Content-Length, the entity tag's shape and its size component,
//     and that a range past the indexed size is still served
//
// Out of scope:
//   - Multipart byte ranges. The contract answers a request naming several with
//     416 rather than a multipart body, which scenario 2 asserts; there is no
//     multipart response to test.
//   - The 416 body and its Content-Range: */<size>. Serve returns the error and
//     internal/api renders it, so the rendering is asserted there. What is
//     asserted here is the size the error carries, which is what that header is
//     built from.
//   - A range against a file that changes mid-copy. http.ServeContent discards
//     its own copy error, so there is nothing to observe and nothing to report.
package streaming_test

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// rangeFileSize is how big the file every range scenario is asserted against
// is.
//
// Two kilobytes: big enough that a first byte at 500 is inside it and a suffix
// of 500 is not the whole file, small enough that a body comparison is cheap.
const rangeFileSize = 2048

// TestRanges checks which Range headers this server serves and which it
// refuses. See the file header for the scenario list.
func TestRanges(t *testing.T) {
	t.Parallel()

	t.Run("a range this server accepts is one net/http then serves", func(t *testing.T) {
		t.Parallel()

		// Every row here has to be accepted by net/http's parseRange as well, which
		// is what the assertions on the status and the Content-Range establish: if
		// checkRange let through something ServeContent then refused, the response
		// would be a 416 with a text/plain body rather than the 206 named below.
		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(rangeFileSize))
		token := p.token(t)

		tests := []struct {
			name   string
			header string
			// first and last are the byte offsets the response must carry, or -1
			// for a whole-file 200.
			first int64
			last  int64
		}{
			{
				name:  "no Range header at all, which is the whole file",
				first: -1, last: -1,
			},
			{
				name:   "the whole file asked for as a range",
				header: "bytes=0-",
				first:  0, last: rangeFileSize - 1,
			},
			{
				name:   "the first five hundred bytes, which is what a player opens with",
				header: "bytes=0-499",
				first:  0, last: 499,
			},
			{
				name:   "a single byte at the very start",
				header: "bytes=0-0",
				first:  0, last: 0,
			},
			{
				name:   "a single byte at the very end",
				header: "bytes=2047-2047",
				first:  rangeFileSize - 1, last: rangeFileSize - 1,
			},
			{
				name:   "an open-ended range starting at the last byte",
				header: "bytes=2047-",
				first:  rangeFileSize - 1, last: rangeFileSize - 1,
			},
			{
				name:   "the last five hundred bytes, which is where the moov atom would be",
				header: "bytes=-500",
				first:  rangeFileSize - 500, last: rangeFileSize - 1,
			},
			{
				// The clamping cases, and the ones a stricter implementation gets
				// wrong: a range reaching past the end of the file is not an error.
				name:   "a suffix longer than the file, which is clamped to all of it",
				header: "bytes=-99999",
				first:  0, last: rangeFileSize - 1,
			},
			{
				name:   "a last byte past the end, which is clamped to the end",
				header: "bytes=500-99999",
				first:  500, last: rangeFileSize - 1,
			},
			{
				name:   "whitespace around the spec, which net/http trims and so does this",
				header: "bytes= 0-1 ",
				first:  0, last: 1,
			},
			{
				name:   "a trailing empty element, which net/http reads as one range",
				header: "bytes=0-1,",
				first:  0, last: 1,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Content-Range, Content-Length,
				// Accept-Ranges, and the body against the bytes on disk.
				t.Parallel()

				header := http.Header{}
				if tc.header != "" {
					header.Set("Range", tc.header)
				}
				rec, err := serve(t, p.stream, token, header)
				if err != nil {
					t.Fatalf("Serve() = %v, want the range served", err)
				}

				wantStatus, wantBody := http.StatusOK, p.content
				wantContentRange := ""
				if tc.first >= 0 {
					wantStatus = http.StatusPartialContent
					wantBody = p.content[tc.first : tc.last+1]
					wantContentRange = fmt.Sprintf("bytes %d-%d/%d", tc.first, tc.last, rangeFileSize)
				}

				if rec.Code != wantStatus {
					t.Fatalf("Serve() wrote %d, want %d (body: %d bytes)",
						rec.Code, wantStatus, rec.Body.Len())
				}
				if got := rec.Header().Get("Content-Range"); got != wantContentRange {
					t.Errorf("Content-Range = %q, want %q", got, wantContentRange)
				}
				if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(wantBody)); got != want {
					t.Errorf("Content-Length = %q, want %q", got, want)
				}
				// Advertised on every response, which is how a player learns it may
				// seek at all.
				if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
					t.Errorf("Accept-Ranges = %q, want %q", got, "bytes")
				}
				if !bytes.Equal(rec.Body.Bytes(), wantBody) {
					t.Errorf("Serve() wrote %d bytes, want the %d at that offset",
						rec.Body.Len(), len(wantBody))
				}
			})
		}
	})

	t.Run("a range this server refuses never reaches ServeContent", func(t *testing.T) {
		t.Parallel()

		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(rangeFileSize))
		token := p.token(t)

		tests := []struct {
			name   string
			header string
		}{
			{
				// The contract's own policy rather than a parse failure: honouring a
				// long list would mean one seek per range against a network mount.
				// net/http would answer this with a multipart/byteranges 206, which
				// is why it is judged here first.
				name:   "several ranges at once",
				header: "bytes=0-1,2-3",
			},
			{
				name:   "a first byte exactly at the end of the file",
				header: "bytes=2048-",
			},
			{
				name:   "a first byte past the end of the file",
				header: "bytes=2058-",
			},
			{
				name:   "an inverted range",
				header: "bytes=5-1",
			},
			{
				name:   "a spec that is not a number",
				header: "bytes=abc",
			},
			{
				// The dash makes this a well-formed spec whose first byte is not a
				// number, which is the other half of the row above: that one has no
				// dash at all and is refused before either end is parsed.
				name:   "a first byte that is not a number",
				header: "bytes=abc-1",
			},
			{
				// Stricter than net/http, which reads this as no ranges and serves
				// 200. A client that sent a range unit and then no range asked a
				// question this server would rather answer than guess at.
				name:   "a range unit with nothing after it",
				header: "bytes=",
			},
			{
				// The same empty-element drop that reads "bytes=0-1," as one range
				// in the table above leaves this one with no spec at all, which is
				// the refusal.
				name:   "a range unit with only an empty element",
				header: "bytes=,",
			},
			{
				// The only spelling that reaches checkSpec's suffix < 0 guard: Cut
				// takes the first dash and leaves "-1", where "bytes=-1" is an
				// ordinary suffix.
				name:   "a negative suffix",
				header: "bytes=--1",
			},
			{
				// Also stricter: net/http accepts it and emits a 206 carrying
				// "bytes 2048-2047/2048", which is not a range any client can act on.
				name:   "a zero-length suffix",
				header: "bytes=-0",
			},
			{
				name:   "a suffix that is not a number",
				header: "bytes=-abc",
			},
			{
				name:   "a unit this server does not serve",
				header: "items=0-1",
			},
			{
				name:   "a range with no equals sign",
				header: "bytes 0-1",
			},
			{
				// The contract's maxLength for the parameter describes the contract
				// and is not self-enforcing; this is where it becomes true. Padded
				// with leading zeros rather than repeated nines, so the header is
				// refused for its length alone: a spec this long but otherwise
				// well-formed (offset 1, open-ended) would still parse if the length
				// cap were ever dropped, so a header that also overflows int64 could
				// pass this row for the wrong reason.
				name:   "a header longer than the contract's cap",
				header: "bytes=" + strings.Repeat("0", 1020) + "1-",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Serve returns a *RangeError, its Size, that
				// no bytes were written, and that no Content-Range was set.
				t.Parallel()

				header := http.Header{}
				header.Set("Range", tc.header)
				rec, err := serve(t, p.stream, token, header)

				var rangeErr *streaming.RangeError
				if !errors.As(err, &rangeErr) {
					t.Fatalf("Serve() = %v, want a *RangeError", err)
				}
				// The size is what internal/api builds "Content-Range: bytes */<size>"
				// from, which is how a client corrects itself.
				if rangeErr.Size != rangeFileSize {
					t.Errorf("RangeError.Size = %d, want %d", rangeErr.Size, rangeFileSize)
				}
				// Nothing is written on a refusal: the status and the body are
				// internal/api's to render, and a byte written here would commit the
				// response before it could.
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes for a refused range, want none", rec.Body.Len())
				}
				if got := rec.Header().Get("Content-Range"); got != "" {
					t.Errorf("Content-Range = %q, want it unset on a refusal", got)
				}
			})
		}
	})

	t.Run("an empty file ignores the header rather than refusing it", func(t *testing.T) {
		// Attributes checked: the status code, the body length, and the absence of
		// Content-Range.
		t.Parallel()

		// Unreachable in practice — a zero-byte file never probes as playable — but
		// net/http's own answers for one disagree with each other: a prefix range
		// is a 416 while a suffix range is a 206 carrying "bytes 0--1/0". Ignoring
		// the header answers both with the empty body the client is going to get
		// either way, and a stated answer beats an accidental one.
		p := seedPlayable(t, "Leer.mp4", nil)
		token := p.token(t)

		// "bytes=abc" is the row that pins the ordering: checkRange answers a
		// zero-length file before it parses a spec, so even a malformed header is
		// ignored here rather than refused.
		for _, header := range []string{"bytes=0-499", "bytes=-500", "bytes=0-", "bytes=abc"} {
			t.Run(header, func(t *testing.T) {
				t.Parallel()

				h := http.Header{}
				h.Set("Range", header)
				rec, err := serve(t, p.stream, token, h)
				if err != nil {
					t.Fatalf("Serve() = %v, want the empty file", err)
				}
				if rec.Code != http.StatusOK {
					t.Errorf("Serve() wrote %d, want %d", rec.Code, http.StatusOK)
				}
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes, want none", rec.Body.Len())
				}
				if got := rec.Header().Get("Content-Range"); got != "" {
					t.Errorf("Content-Range = %q, want it unset", got)
				}
			})
		}
	})

	t.Run("an If-Range validator decides whether the range is honoured", func(t *testing.T) {
		t.Parallel()

		// A validator that does not match means the range is disregarded and the
		// whole representation is sent — RFC 7233 section 3.2, and what
		// http.ServeContent concludes on its own. The two have to reach the same
		// verdict: without this, a client resuming against a file that has changed
		// would get a 416 from here where the RFC and ServeContent both say 200.
		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(rangeFileSize))
		token := p.token(t)

		first, err := serve(t, p.stream, token, nil)
		if err != nil {
			t.Fatalf("Serve() = %v, want the file", err)
		}
		etag := first.Header().Get("ETag")
		if !strings.HasPrefix(etag, `"`) {
			t.Fatalf("ETag = %q, want a strong entity tag — net/http compares If-Range "+
				"strongly, and a weak tag makes every conditional seek fall back to a 200", etag)
		}
		info, err := os.Stat(filepath.Join(p.root.Path, p.relPath))
		if err != nil {
			t.Fatalf("stating the fixture: %v", err)
		}

		tests := []struct {
			name    string
			ifRange string
			// wantRange is whether the range survives the validator.
			wantRange bool
		}{
			{
				name:      "no validator at all, which is what a seek within one playback sends",
				ifRange:   "",
				wantRange: true,
			},
			{
				name:      "the entity tag the response carried",
				ifRange:   etag,
				wantRange: true,
			},
			{
				name:      "an entity tag from a file that has since changed",
				ifRange:   `"1234abcd-99"`,
				wantRange: false,
			},
			{
				// A weak validator never satisfies If-Range: the comparison is
				// defined to be strong, and net/http implements it as such.
				name:      "the matching tag in its weak form",
				ifRange:   "W/" + etag,
				wantRange: false,
			},
			{
				// Matches only because ifRangeMatches truncates the file's mtime to a
				// second: an HTTP-date carries no finer resolution and the mtime
				// carries nanoseconds.
				name:      "the file's own modification time",
				ifRange:   info.ModTime().UTC().Format(http.TimeFormat),
				wantRange: true,
			},
			{
				name:      "a modification time from before the file was written",
				ifRange:   info.ModTime().Add(-time.Hour).UTC().Format(http.TimeFormat),
				wantRange: false,
			},
			{
				name:      "a validator that is neither a tag nor a date",
				ifRange:   "gestern",
				wantRange: false,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and Content-Range.
				t.Parallel()

				header := http.Header{}
				header.Set("Range", "bytes=0-99")
				if tc.ifRange != "" {
					header.Set("If-Range", tc.ifRange)
				}

				rec, err := serve(t, p.stream, token, header)
				if err != nil {
					t.Fatalf("Serve() = %v, want a response rather than a refusal", err)
				}

				wantStatus, wantContentRange := http.StatusOK, ""
				if tc.wantRange {
					wantStatus = http.StatusPartialContent
					wantContentRange = fmt.Sprintf("bytes 0-99/%d", rangeFileSize)
				}
				if rec.Code != wantStatus {
					t.Errorf("Serve() wrote %d, want %d", rec.Code, wantStatus)
				}
				if got := rec.Header().Get("Content-Range"); got != wantContentRange {
					t.Errorf("Content-Range = %q, want %q", got, wantContentRange)
				}
			})
		}
	})

	t.Run("the response names the media type the contract declares", func(t *testing.T) {
		t.Parallel()

		// Set from the extension rather than left to ServeContent, which would
		// consult mime.TypeByExtension — whose answer for .m4v depends on
		// /etc/mime.types existing in the add-on image — or sniff, costing a
		// 512-byte read and a seek back over SMB on every single request.
		tests := []struct {
			name    string
			relPath string
			want    string
		}{
			{name: "the container the scanner indexes", relPath: "Ein Film.mp4", want: "video/mp4"},
			{name: "the other one", relPath: "Ein Film.m4v", want: "video/x-m4v"},
			{name: "an extension a household typed in capitals", relPath: "EIN FILM.MP4", want: "video/mp4"},
			{
				// The other extension case-folded as well, because a fold applied to
				// one arm and not the other is a plausible edit that the .mp4 row
				// above would not notice.
				name:    "the other one, typed in capitals",
				relPath: "Ein Film.M4V",
				want:    "video/x-m4v",
			},
			{
				// Cannot reach here through a playable row, so the fallback is the
				// honest "some bytes" type rather than a guess.
				name:    "an extension no playable row can carry",
				relPath: "Ein Film.mkv",
				want:    "application/octet-stream",
			},
			{
				// The boundary of the same arm: no extension at all, which is what a
				// file whose name is only a title looks like. It reaches the fallback
				// rather than an empty Content-Type that would send ServeContent
				// sniffing — a 512-byte read and a seek back over SMB per request.
				name:    "a stored name carrying no extension at all",
				relPath: "Ein Film",
				want:    "application/octet-stream",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the Content-Type header.
				t.Parallel()

				p := seedPlayable(t, tc.relPath, mediaBytes(64))
				rec, err := serve(t, p.stream, p.token(t), nil)
				if err != nil {
					t.Fatalf("Serve() = %v, want the file", err)
				}
				if got := rec.Header().Get("Content-Type"); got != tc.want {
					t.Errorf("Content-Type = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("the response describes the bytes on the mount, not the row in the index", func(t *testing.T) {
		// Attributes checked: Content-Length, the entity tag's shape and its size
		// component, and that a range past the indexed size is still served.
		t.Parallel()

		// Every fixture in this package stores a deliberately wrong size in the
		// index, so a Content-Range built from the row rather than from the open
		// descriptor would disagree with the bytes actually sent — which is worse
		// than being out of date. This is the scenario that says so out loud.
		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(rangeFileSize))
		if p.file.SizeBytes == rangeFileSize {
			t.Fatalf("the fixture stored the real size (%d), so this scenario proves nothing",
				p.file.SizeBytes)
		}
		token := p.token(t)

		rec, err := serve(t, p.stream, token, nil)
		if err != nil {
			t.Fatalf("Serve() = %v, want the file", err)
		}
		if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(rangeFileSize); got != want {
			t.Errorf("Content-Length = %q, want %q — the length comes from the descriptor", got, want)
		}
		// Size and modification time, the construction nginx uses, and strong so
		// that a conditional seek does not fall back to a full 200.
		etag := rec.Header().Get("ETag")
		if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `-`+strconv.FormatInt(rangeFileSize, 16)+`"`) {
			t.Errorf("ETag = %q, want a strong tag ending in the file's own size in hex", etag)
		}

		// A range the index row says is past the end of the file, and the mount
		// says is not.
		header := http.Header{}
		header.Set("Range", "bytes=2000-")
		rec, err = serve(t, p.stream, token, header)
		if err != nil {
			t.Fatalf("Serve() = %v, want a range the file on disk can satisfy", err)
		}
		if got, want := rec.Header().Get("Content-Range"), fmt.Sprintf("bytes 2000-%d/%d", rangeFileSize-1, rangeFileSize); got != want {
			t.Errorf("Content-Range = %q, want %q", got, want)
		}

		// And the same again once the file has grown underneath an index nobody
		// rescanned, which is what a re-encode on the NAS looks like.
		grown := append(p.content, mediaBytes(512)...)
		writeUnder(t, p.root.Path, p.relPath, grown)

		rec, err = serve(t, p.stream, token, nil)
		if err != nil {
			t.Fatalf("Serve() = %v, want the file as it is now", err)
		}
		if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(grown)); got != want {
			t.Errorf("Content-Length = %q after the file grew, want %q", got, want)
		}
		if got := rec.Header().Get("ETag"); got == etag {
			t.Errorf("ETag = %q for a file that changed size, want a different tag", got)
		}
	})
}
