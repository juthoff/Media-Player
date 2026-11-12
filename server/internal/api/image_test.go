// Tests for internal/api's getImage: the cached frame it serves, the caching
// exchange it takes part in, and the two refusals it deliberately collapses
// into one answer.
//
// Every scenario drives the real handler through the whole middleware chain,
// for api_test.go's reason — the route is generated from the contract, and a
// request reaching the wrong handler is exactly what a direct method call
// cannot see. It matters twice over here: getImage is one of the five
// operations declared `security: []`, so the requests below carry no
// Authorization header at all, and a chain that started demanding one would
// break every <img> tag in the PWA while every handler-level test still passed.
//
// The thumbnail directory is a t.TempDir populated by the test rather than by a
// scan. internal/scanner owns extracting a frame and naming the file; this file
// owns what happens when a request asks for one, and coupling the two would
// mean an ffmpeg on the machine for a handler that only ever opens a file.
//
// Scenarios:
//  1. a cached frame is served to a caller holding no credential — checks, per
//     form of the minted id shape (random, derived, empty frame): the status
//     code, Content-Type, X-Content-Type-Options, Cache-Control, ETag,
//     Content-Length and the response bytes against the file's own
//  2. a client that already holds the frame is told nothing changed — checks,
//     per If-None-Match and If-Modified-Since form: the status code, the
//     emptiness of the body, and the ETag and Cache-Control still carried on
//     the 304
//  3. a well-formed id naming no cached frame is not found — checks: the status
//     code, the decoded Error.Code, that the id is not echoed into the body, and
//     that neither ETag nor Cache-Control is set on the refusal
//  4. a thumbnail directory that does not exist yet is a miss rather than a
//     failure — checks: the status code against 404 and against 500, the
//     decoded Error.Code, and the body against the answer an empty cache gives
//  5. an entry that is not a regular file is refused as though it were missing
//     — checks: the status code, the decoded Error.Code, and the response body
//     against the well-formed miss
//  6. a malformed id is refused exactly as a missing one is — where malformed
//     means anything but the shape library.ImageID mints, including an
//     uppercased spelling a case-insensitive filesystem would resolve to the
//     real frame (#364) — checks, per id: the status code against 404 and
//     against both 400 and 500, the response body byte for byte against the
//     well-formed miss, that no cached frame's bytes came back, and — for the
//     row aiming at a real file one directory up — that none of that file's
//     bytes came back
//  7. a thumbnail directory that cannot be opened is an internal error — checks:
//     the status code, the decoded Error.Code, the absence of the filesystem
//     path from the body, and the log record's operation, path and error
//     attributes together with the absence of the path and the id from it
//  8. a thumbnail directory that is itself a regular file is an internal error
//     — checks: the status code and the decoded Error.Code, distinguishing a
//     configured path that exists but is the wrong kind from scenario 4's path
//     that does not exist yet
//  9. a literal parent segment never reaches the handler — checks: the status
//     code, the Location the router sends instead, and that no file's bytes
//     came back
//  10. a conditional this operation declares no answer for is stripped rather
//     than answered — checks, per header: the status code against 200 and
//     against the 206, 416 and 412 the stripping exists to prevent, the absence
//     of Content-Range, and the whole frame in the body
//  11. a duplicated If-None-Match header is refused before the handler runs —
//     checks: the status code, the decoded Error.Code, and that neither value
//     is echoed — the contract's one declared 400 for this operation (#71),
//     which never reaches the id at all
//  12. a percent-encoded route literal is served and its id kept out of the log
//     — checks: the status code, the response bytes, and the logged path with
//     the absence of the id from it
//  17. an index that cannot answer which roots own a frame is an internal
//     error, not a miss and not the frame (#639) — checks: the status code, the
//     decoded Error.Code and the absence of Error.Details, that neither the id,
//     the cache path nor the frame's bytes reach the body, and the log record's
//     operation, path and ownership-lookup error together with the absence of
//     the id and the cache path from it. Numbered on from image_unix_test.go's
//     13 to 16
//
// Out of scope:
//   - That the route demands no credential in the routing table. auth_test.go's
//     openRoutes asserts that against the generated table; scenario 1 asserts
//     the consequence, which is that a request carrying nothing is answered.
//   - The redaction of an image id from the request log, which is
//     middleware_test.go's subject. Scenario 7 asserts only that getImage's own
//     error record carries neither the id nor the path, which is this handler's
//     to get wrong; scenario 12 is the one exception, because only a request
//     that really reaches getImage proves an encoded spelling is this route.
//   - How an id is minted, and that the one in a title's summary names a file
//     that exists. library.ImageID and internal/scanner own both ends of that;
//     this file starts from an id and a directory.
//   - A symbolic link, a hard link, an unreadable frame or an unsearchable
//     cache directory. All four need modes and links Windows would stage
//     differently, so they live in image_unix_test.go, as scenarios 13 to 16,
//     alongside the build tag that says so; scenario 5 covers the same
//     regular-file refusal the symlink rows meet through a directory, which is
//     portable.
//   - getSubtitle's counterpart of scenario 17. Its credential check looks the
//     device token up in the index before the handler runs, so an index that
//     cannot answer is met there first and the ownership lookup is never
//     reached; auth_test.go covers that 500.
//   - The os.SameFile mismatch after os.OpenRoot, which is rootdir.Open's and
//     staged deterministically by internal/rootdir's TestEnter.
//   - The branches in openCachedFile that only a race can reach: the
//     not-exist error from OpenFile, the Stat on the already-open descriptor
//     and the regular-file check that follows it. Each needs the directory or
//     the entry to be replaced in the instant between the Lstat that approved
//     it and the call that resolves it again — which is the window those
//     checks exist to close, not a state a test can stage without racing the
//     function it is asserting on. They are the whole of what keeps
//     openCachedFile short of 100% measured statement coverage; GetImage
//     itself, which only branches on openCachedFile's return, is fully
//     covered.
package api_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// thumbnailExtension is what the scanner's cache names every frame with, and so
// what this handler appends to an id before opening it. Restated here rather
// than imported, for the reason internal/api restates it rather than importing
// internal/scanner: the two agree by contract, and a test sharing the constant
// would agree with whatever the server said.
const thumbnailExtension = ".jpg"

// fakeThumbnail is what a cached frame stands in for: a JPEG's opening and
// closing markers around a few bytes that are not an image at all.
//
// Deliberately not a real image. Nothing in this path decodes one — the handler
// opens a file, sets a content type from the route rather than from the bytes,
// and copies — so a real frame would only put a binary fixture in the tree for
// no assertion's benefit. The markers are there so that a body compared against
// this reads as image-shaped in a failure message.
var fakeThumbnail = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00 not a real frame \xff\xd9")

// newImageEndpoint builds a server whose thumbnail directory holds exactly
// files, keyed by image id, and returns the handler alongside that directory.
//
// The directory is returned because two scenarios write outside it — one plants
// a file a traversal would reach, and the caching scenarios read a frame's own
// bytes back to compare against a response.
//
// logger may be nil, meaning discard. Scenario 12 passes its own, because the
// path the request log records is half of what that scenario asserts.
func newImageEndpoint(t *testing.T, logger *slog.Logger, files map[string][]byte) (http.Handler, string) {
	t.Helper()

	dir := t.TempDir()
	for id, content := range files {
		if err := os.WriteFile(filepath.Join(dir, id+thumbnailExtension), content, 0o600); err != nil {
			t.Fatalf("writing the cached frame for %q: %v", id, err)
		}
	}
	return newHandler(t, api.Options{Logger: logger, ThumbnailDir: dir}), dir
}

// fetchImage sends a GET for an image id carrying no credential and whatever
// headers a scenario asks for.
//
// It builds the request itself rather than going through do or newRequest,
// for two reasons the scenarios rest on: those helpers attach the harness's
// device token to anything under /api/v1/, and this operation is declared
// `security: []` — a request that carried one would prove nothing about whether
// an <img> tag can reach it. And If-None-Match is the whole of scenario 2,
// which neither helper can set.
//
// id is spliced into the path unescaped, so a scenario can send a percent
// escape or a separator and have it arrive as written.
func fetchImage(t *testing.T, handler http.Handler, id string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/images/"+id, nil)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// mintedImageIDKey is the key every id mintedImageID derives under. Any 32
// bytes will do: ImageID checks the key's length, not that DeriveImageIDKey
// produced it.
var mintedImageIDKey = func() []byte {
	key := sha256.Sum256([]byte("the key these scenarios derive their image ids under"))
	return key[:]
}()

// mintedImageID returns a fresh image id of exactly the shape a scan would
// produce, by going through library.ImageID rather than library.NewID.
//
// NewID happens to produce the same 29 characters today, but only because
// crypto/rand.Text currently returns 26 characters of base32 — a promise Go
// does not make. An id from NewID that grew past the handler's pattern would
// turn every 404 these scenarios expect into one the pattern produced rather
// than the directory, and the tests would keep passing while proving nothing
// about the check they exist for. Deriving through the real minter ties each
// fixture to the one function the pattern is written against.
//
// The relative path is a random string, so two calls never collide; the
// other inputs are fixed because nothing here depends on them.
func mintedImageID(t *testing.T) string {
	t.Helper()

	id, err := library.ImageID(mintedImageIDKey, "jpeg-v1", "lb_x", rand.Text(), 1, 2)
	if err != nil {
		t.Fatalf("deriving an image id: %v", err)
	}
	return id
}

// TestGetImage checks what a request for a cached thumbnail is answered with.
// See the file header for the scenario list.
func TestGetImage(t *testing.T) {
	t.Parallel()

	t.Run("a cached frame is served to a caller holding no credential", func(t *testing.T) {
		t.Parallel()

		// Two ids, both derived by library.ImageID itself, held in one
		// directory at once: one naming a frame and one naming a file of no
		// bytes at all. One directory rather than two, so that serving the
		// right file is asserted rather than serving the only one there was.
		// Nothing shorter, longer or differently spelled is a positive here any
		// more — scenario 6 holds those (#364).
		minted := mintedImageID(t)
		empty := mintedImageID(t)
		files := map[string][]byte{
			minted: fakeThumbnail,
			empty:  nil,
		}
		handler, _ := newImageEndpoint(t, nil, files)

		tests := []struct {
			name string
			id   string
			// why says what the row buys, so a failure message names which
			// form of the shape moved rather than only which id.
			why string
		}{
			{
				name: "an id library.ImageID derived",
				id:   minted,
				why:  "the pattern the handler checks is spelled independently of the minter, and this is the row that would catch the two drifting apart",
			},
			{
				name: "a cached frame of no bytes",
				id:   empty,
				why:  "an interrupted extraction can leave an empty file, and it must be served as the empty body it is rather than mistaken for a missing one",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Content-Type,
				// Cache-Control, ETag, Content-Length, and the body against the
				// bytes on disk.
				t.Parallel()

				rec := fetchImage(t, handler, tc.id, nil)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET /api/v1/images/%s = %d, want %d (body: %s): %s",
						tc.id, rec.Code, http.StatusOK, rec.Body, tc.why)
				}

				if got, want := rec.Header().Get("Content-Type"), "image/jpeg"; got != want {
					t.Errorf("Content-Type = %q, want %q — the type comes from the route rather "+
						"than from sniffing the bytes", got, want)
				}
				// The one route in this API that answers a credential-less
				// request with something a browser renders. Without nosniff a
				// browser is free to override the type above from the bytes
				// ffmpeg actually wrote, which is how a cache entry becomes a
				// document.
				if got, want := rec.Header().Get("X-Content-Type-Options"), "nosniff"; got != want {
					t.Errorf("X-Content-Type-Options = %q, want %q", got, want)
				}
				// A year and immutable, which is what makes an id that never
				// names two different frames worth having: a changed frame gets a
				// new id, so nothing cached under this one can go stale.
				if got, want := rec.Header().Get("Cache-Control"), "public, max-age=31536000, immutable"; got != want {
					t.Errorf("Cache-Control = %q, want %q", got, want)
				}
				// The id itself, quoted. It is a stronger cache key than
				// anything read off the file, because it already moves whenever
				// the frame it names could have.
				if got, want := rec.Header().Get("ETag"), `"`+tc.id+`"`; got != want {
					t.Errorf("ETag = %q, want %q", got, want)
				}

				want := files[tc.id]
				if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(want)); got != want {
					t.Errorf("Content-Length = %q, want %q", got, want)
				}
				if got := rec.Body.Bytes(); !bytes.Equal(got, want) {
					t.Errorf("the body is %q, want the cached frame's own bytes %q: %s",
						got, want, tc.why)
				}
			})
		}
	})

	t.Run("a client that already holds the frame is told nothing changed", func(t *testing.T) {
		t.Parallel()

		// ADR 0010's cache story in executable form. The PWA renders a wall of
		// thumbnails on every screen, so what this exchange saves is the whole
		// library's worth of bytes on every revisit — and http.ServeContent, not
		// the handler, decides it, by comparing the request against the ETag the
		// handler set. A handler that set the ETag after calling it would still
		// serve a correct 200 and never a 304, which is a regression nothing
		// else here would notice.
		id := mintedImageID(t)
		handler, dir := newImageEndpoint(t, nil, map[string][]byte{id: fakeThumbnail})
		etag := `"` + id + `"`

		// The date rows below are measured against the frame's own modification
		// time, which is what the handler hands ServeContent and what a client
		// would have read off Last-Modified — a fixed date would pass or fail
		// depending on when the tree was checked out.
		info, err := os.Stat(filepath.Join(dir, id+thumbnailExtension))
		if err != nil {
			t.Fatalf("stat'ing the cached frame: %v", err)
		}
		writtenAt := info.ModTime().UTC()

		tests := []struct {
			name        string
			ifNoneMatch string
			// ifModifiedSince is the older half of the conditional pair. It is
			// deliberately not stripped, unlike If-Unmodified-Since: what it
			// produces is the 304 the contract declares.
			ifModifiedSince string
			wantStatus      int
			wantBodyBack    bool
			why             string
		}{
			{
				name:        "the exact ETag the last response carried",
				ifNoneMatch: etag,
				wantStatus:  http.StatusNotModified,
				why:         "this is what a browser sends back on its own, and it is the whole of what the ETag exists for",
			},
			{
				name:        "the same ETag marked weak",
				ifNoneMatch: `W/` + etag,
				wantStatus:  http.StatusNotModified,
				why:         "a cache is free to weaken an entity tag it stores, and If-None-Match is compared weakly by definition",
			},
			{
				name:        "a list of tags one of which is this frame's",
				ifNoneMatch: `"im_somethingelse", ` + etag,
				wantStatus:  http.StatusNotModified,
				why:         "a client holding several versions offers all of them, and one match is a match",
			},
			{
				name:        "the wildcard, which matches any representation",
				ifNoneMatch: "*",
				wantStatus:  http.StatusNotModified,
				why:         "a caller asking only whether anything is there is answered without the bytes",
			},
			{
				name:         "the ETag of a different frame",
				ifNoneMatch:  `"im_someotherframe"`,
				wantStatus:   http.StatusOK,
				wantBodyBack: true,
				why:          "a client holding a different image must be sent this one rather than told its own is current",
			},
			{
				name:         "no If-None-Match at all",
				ifNoneMatch:  "",
				wantStatus:   http.StatusOK,
				wantBodyBack: true,
				why:          "the first request of the exchange, which has nothing to compare and must get the bytes",
			},
			{
				name:            "an If-Modified-Since later than the frame was written",
				ifModifiedSince: writtenAt.Add(time.Hour).Format(http.TimeFormat),
				wantStatus:      http.StatusNotModified,
				why: "the date half of the same exchange, which a client sends when it stored " +
					"Last-Modified rather than the tag — and unlike its If-Unmodified-Since mirror it " +
					"is left on the request, because a 304 is an answer this operation declares",
			},
			{
				name:            "an If-Modified-Since earlier than the frame was written",
				ifModifiedSince: writtenAt.Add(-time.Hour).Format(http.TimeFormat),
				wantStatus:      http.StatusOK,
				wantBodyBack:    true,
				why:             "a client holding something older than what the cache has must be sent the newer frame",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the response body, and the
				// ETag and Cache-Control still carried.
				t.Parallel()

				headers := map[string]string{}
				if tc.ifNoneMatch != "" {
					headers["If-None-Match"] = tc.ifNoneMatch
				}
				if tc.ifModifiedSince != "" {
					headers["If-Modified-Since"] = tc.ifModifiedSince
				}
				rec := fetchImage(t, handler, id, headers)
				if rec.Code != tc.wantStatus {
					t.Fatalf("GET with %v = %d, want %d (body: %s): %s",
						headers, rec.Code, tc.wantStatus, rec.Body, tc.why)
				}

				if tc.wantBodyBack {
					if !bytes.Equal(rec.Body.Bytes(), fakeThumbnail) {
						t.Errorf("the body is %q, want the cached frame's own bytes: %s",
							rec.Body.Bytes(), tc.why)
					}
				} else if rec.Body.Len() != 0 {
					t.Errorf("a %d carried %d bytes of body (%q), want none — the saved transfer "+
						"is the entire point of the exchange", rec.Code, rec.Body.Len(), rec.Body)
				}

				// Carried on both answers, and on the 304 in particular: a client
				// told its copy is current with no tag to store has nothing to
				// send next time, and the exchange degrades to a full transfer on
				// every second request.
				if got, want := rec.Header().Get("ETag"), etag; got != want {
					t.Errorf("ETag = %q, want %q on a %d", got, want, rec.Code)
				}
				if got := rec.Header().Get("Cache-Control"); got == "" {
					t.Errorf("a %d carries no Cache-Control, want the same freshness the 200 states",
						rec.Code)
				}
			})
		}
	})

	t.Run("a well-formed id naming no cached frame is not found", func(t *testing.T) {
		// Attributes checked: the status code, the decoded Error.Code, the
		// absence of the id from the body, and the absence of ETag and
		// Cache-Control.
		t.Parallel()

		// The ordinary miss: a sweep collected the frame, or a scan never
		// produced one. It is a 404 rather than a 500, which is the difference
		// between a client that shows a placeholder and an operator paged about a
		// server that is working correctly.
		handler, _ := newImageEndpoint(t, nil, nil)
		id := mintedImageID(t)

		rec := fetchImage(t, handler, id, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /api/v1/images/%s with nothing cached = %d, want %d (body: %s)",
				id, rec.Code, http.StatusNotFound, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// The id came from the caller, and reflecting it back is how an error
		// body becomes a way to probe what the server holds.
		if strings.Contains(rec.Body.String(), id) {
			t.Errorf("the refusal echoes the id back: %s", rec.Body)
		}
		// Nothing cacheable about a refusal: a client that stored this under the
		// year-long freshness the 200 states would go on showing a hole after the
		// next scan put the frame back.
		for _, header := range []string{"ETag", "Cache-Control"} {
			if got := rec.Header().Get(header); got != "" {
				t.Errorf("the refusal carries %s: %q, want none", header, got)
			}
		}
	})

	t.Run("a thumbnail directory that does not exist yet is a miss rather than a failure", func(t *testing.T) {
		// Attributes checked: the status code against 404 and against 500, the
		// decoded Error.Code, and the body against a well-formed miss.
		t.Parallel()

		// The state every server is in between its first boot and its first
		// scan: nothing creates the cache directory until the thumbnailer runs,
		// so until then every id names no cached file. That is the same answer as
		// any other unknown id and not a failure — a fresh install would
		// otherwise answer 500 to every thumbnail on the first screen the PWA
		// draws, and page whoever is watching the logs for it.
		absent := filepath.Join(t.TempDir(), "thumbnails-not-created-yet")
		handler := newHandler(t, api.Options{ThumbnailDir: absent})

		id := mintedImageID(t)
		rec := fetchImage(t, handler, id, nil)
		if rec.Code == http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/images/%s before the first scan = %d; a cache that has not been "+
				"created yet is not a fault (body: %s)", id, rec.Code, rec.Body)
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /api/v1/images/%s before the first scan = %d, want %d (body: %s)",
				id, rec.Code, http.StatusNotFound, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// Indistinguishable from a server whose cache exists and holds nothing,
		// which is the same reasoning the malformed ids get: what a caller may
		// learn from this route is whether their id names a frame, and nothing
		// about how the server is arranged.
		populated, _ := newImageEndpoint(t, nil, nil)
		reference := fetchImage(t, populated, id, nil)
		if got, want := rec.Body.String(), reference.Body.String(); got != want {
			t.Errorf("the refusal is %s, want it identical to the one a created but empty cache "+
				"gives, %s", got, want)
		}
	})

	t.Run("an entry that is not a regular file is refused as though it were missing", func(t *testing.T) {
		// Attributes checked: the status code, the decoded Error.Code, and the
		// response body against the answer a well-formed unknown id gets.
		t.Parallel()

		// The id pattern rules out a traversal spelled in the id, and os.Root
		// rules out one that resolves outside the cache — neither says anything
		// about what is standing inside the cache under a name that matches. A
		// directory is the portable half of that: opening one succeeds on Unix
		// and reading it fails only after the status line has gone out, so a
		// handler that checked only for existence would answer 200 and then a
		// truncated body. image_unix_test.go covers the symlink half.
		handler, dir := newImageEndpoint(t, nil, nil)
		id := mintedImageID(t)
		if err := os.Mkdir(filepath.Join(dir, id+thumbnailExtension), 0o700); err != nil {
			t.Fatalf("planting a directory where a cached frame belongs: %v", err)
		}

		reference := fetchImage(t, handler, mintedImageID(t), nil)
		rec := fetchImage(t, handler, id, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /api/v1/images/%s naming a directory = %d, want %d (body: %s)",
				id, rec.Code, http.StatusNotFound, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// The same answer as an id nobody has heard of, for the same reason the
		// malformed ones get it: what is on disk under a matching name is not
		// something the caller is entitled to learn from the status code.
		if got, want := rec.Body.String(), reference.Body.String(); got != want {
			t.Errorf("the refusal is %s, want it identical to the answer a well-formed unknown "+
				"id gets, %s", got, want)
		}
	})

	t.Run("a malformed id is refused exactly as a missing one is", func(t *testing.T) {
		t.Parallel()

		// The deliberate design in image.go, and the reason the id pattern is
		// checked here rather than trusted to the generated binder. The
		// contract's one 400 for this operation is the binding layer's, for a
		// duplicated header (#71); the id has none to spend, and the id is the
		// whole of the operation's authentication — so a caller working
		// through guesses must not learn from the answer whether the shape
		// they tried was the right one. Identical bodies, not merely
		// identical statuses, is what says so.
		//
		// Malformed means anything but the shape library.ImageID mints, not
		// merely anything outside the contract's Id pattern (#364). The
		// difference is a cached frame held under the lowercase id below and
		// requested under an uppercase spelling: APFS opens the same file for
		// both and the old pattern let that through, answering 200 with an
		// ETag the minter never issued, while ext4 on the Pi answered 404.
		// Every row that is inside the contract's pattern but outside the
		// minted shape has a file planted under its exact spelling too — all
		// but the fully uppercased one, which reaches the lowercase frame on a
		// case-insensitive filesystem and nothing at all on ext4 — so that a
		// pattern which admitted it would serve it rather than miss it, and
		// the refusal is seen to come from the check and not from the
		// directory. The two case rows therefore divide the work by host: the
		// uppercased id is the issue's own reproduction on APFS, and the
		// single-letter row, with its own file, is what proves the same thing
		// on the Pi.
		//
		// The alphabet is exactly 26 letters, all inside base32's a-z, so this is a
		// minted-shape id; the rows below splice it so they stay 29 bytes long.
		const lower = "im_abcdefghijklmnopqrstuvwxyz"
		// 25 so that one appended character restores the minted length: each
		// tooShort-plus-one row below is wrong in that character alone.
		tooShort := "im_" + strings.Repeat("a", 25)
		tooLong := "im_" + strings.Repeat("a", 27)
		otherPrefix := library.NewID(library.PrefixMovie)
		files := map[string][]byte{
			lower: fakeThumbnail,
			// On APFS this and lower are one directory entry; both hold the
			// same bytes, so the order the map writes them in cannot matter.
			"im_Abcdefghijklmnopqrstuvwxyz": fakeThumbnail,
			otherPrefix:                     fakeThumbnail,
			tooShort:                        fakeThumbnail,
			tooLong:                         fakeThumbnail,
			tooShort + "0":                  fakeThumbnail,
			tooShort + "1":                  fakeThumbnail,
			tooShort + "8":                  fakeThumbnail,
			tooShort + "9":                  fakeThumbnail,
			tooShort + "-":                  fakeThumbnail,
			"im" + strings.Repeat("a", 27):  fakeThumbnail,
		}
		handler, dir := newImageEndpoint(t, nil, files)

		// Planted one directory above the thumbnail cache, which is what the
		// traversal row below aims at. Without the pattern check the join would
		// resolve onto this file and serve it — the row asserts both that it did
		// not and that none of its bytes came back.
		const planted = "a file the cache does not hold"
		if err := os.WriteFile(filepath.Join(dir, "..", "secret.jpg"), []byte(planted), 0o600); err != nil {
			t.Fatalf("planting a file outside the thumbnail directory: %v", err)
		}

		// The answer every row below has to match byte for byte, taken from a
		// well-formed id that simply names nothing.
		reference := fetchImage(t, handler, mintedImageID(t), nil)
		if reference.Code != http.StatusNotFound {
			t.Fatalf("the reference miss = %d, want %d (body: %s)",
				reference.Code, http.StatusNotFound, reference.Body)
		}

		tests := []struct {
			name string
			// id is spliced into the path as written, so a row can send a percent
			// escape and have net/http unescape it into the segment the handler
			// receives.
			id  string
			why string
		}{
			{
				name: "the parent directory, escaped so the router passes it through",
				id:   "%2E%2E",
				why: "the shortest traversal there is, and the one the pattern's exclusion of '.' rules " +
					"out by construction. Escaped because net/http canonicalises a literal one out of the " +
					"path before any handler runs — see the scenario below — so this is the spelling that " +
					"actually arrives here as an id",
			},
			{
				name: "an escaped traversal onto a real file one directory up",
				id:   "..%2Fsecret",
				why: "the segment arrives unescaped, so this is the join that would leave the cache " +
					"directory — it is the whole reason the pattern is checked before the join rather than after",
			},
			{
				name: "an id carrying the extension the handler appends",
				id:   lower + ".jpg",
				why:  "a caller that saw a filename and sent it back must not be able to name a file by its full name",
			},
			{
				name: "an escaped separator inside the id",
				// The separator takes the underscore's place, keeping the length.
				id:  "im%2F" + lower[3:],
				why: "a separator would make the id name a subdirectory of the cache, which is a path the scanner never writes",
			},
			{
				name: "a non-ASCII character",
				// Two ASCII bytes out and the two UTF-8 bytes of ä in, so the
				// length still fits and only the character is wrong.
				id:  lower[:10] + "%C3%A4" + lower[12:],
				why: "the library is full of German titles, and an id is not: the pattern is ASCII, and a filesystem's own normalisation must never get a say in which file is opened",
			},
			{
				name: "an embedded NUL",
				id:   lower + "%00",
				why:  "a NUL truncates a path in a syscall, so a name that carries one must be refused before it reaches one",
			},
			{
				name: "a space",
				// One byte for one, for the non-ASCII row's reason.
				id:  lower[:10] + "%20" + lower[11:],
				why: "the pattern admits no whitespace, and a name that survived it would be one the scanner could never have written",
			},
			{
				name: "the cached id uppercased",
				id:   strings.ToUpper(lower),
				why: "the minter never emits an uppercase letter, and on a case-insensitive filesystem this " +
					"spelling opens the lowercase frame — which the old pattern served under an ETag no scan " +
					"ever handed out, while the Pi's ext4 missed it (#364)",
			},
			{
				name: "one uppercase letter in an otherwise minted id",
				id:   "im_Abcdefghijklmnopqrstuvwxyz",
				why:  "on ext4 a file is planted under exactly this spelling, and on APFS it is the lowercase frame's own entry — either way only the pattern stands between it and a 200",
			},
			{
				name: "a minted id under another prefix",
				id:   otherPrefix,
				why:  "a movie id is a row in the index, never a file in the cache, and a file planted under it must still not be reachable here",
			},
			{
				name: "one base32 character short",
				id:   tooShort,
				why:  "128 bits is 26 characters exactly; a shorter tail is not something ImageID can have produced",
			},
			{
				name: "one base32 character long",
				id:   tooLong,
				why:  "the contract's pattern runs to sixty-four characters and the minted shape stops at twenty-nine",
			},
			{
				name: "a trailing zero",
				id:   tooShort + "0",
				why:  "base32 has no 0, so this is a 29-character id no scan could have minted",
			},
			{
				name: "a trailing one",
				id:   tooShort + "1",
				why:  "base32 has no 1 either",
			},
			{
				name: "a trailing eight",
				id:   tooShort + "8",
				why:  "base32 stops at 7",
			},
			{
				name: "a trailing nine",
				id:   tooShort + "9",
				why:  "as above, from the other side of the alphabet's gap",
			},
			{
				name: "a hyphen the contract admits and the minter never emits",
				id:   tooShort + "-",
				why:  "the contract's Id pattern allows '-' for identifiers in general; an image id has 26 base32 characters and nothing else after its separator",
			},
			{
				name: "no separator after the prefix",
				id:   "im" + strings.Repeat("a", 27),
				why:  "the same twenty-nine characters without the underscore are not the minted shape",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code against 404 and against
				// both 400 and 500, and the response body against the
				// well-formed miss byte for byte.
				t.Parallel()

				rec := fetchImage(t, handler, tc.id, nil)

				// Named separately rather than folded into the equality below,
				// because these are the two answers the design specifically rules
				// out: a 400 would tell a caller their shape was wrong, and a 500
				// would tell them they had found something the server could not
				// handle.
				if rec.Code == http.StatusBadRequest {
					t.Errorf("GET /api/v1/images/%s = %d; the contract's only 400 here is for a "+
						"duplicated header, and a malformed id must be indistinguishable from an "+
						"unknown one: %s",
						tc.id, rec.Code, tc.why)
				}
				if rec.Code == http.StatusInternalServerError {
					t.Errorf("GET /api/v1/images/%s = %d; an id the caller chose badly is not a "+
						"failure of this server: %s", tc.id, rec.Code, tc.why)
				}
				if rec.Code != http.StatusNotFound {
					t.Fatalf("GET /api/v1/images/%s = %d, want %d (body: %s): %s",
						tc.id, rec.Code, http.StatusNotFound, rec.Body, tc.why)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if got, want := body.Code, "not_found"; got != want {
					t.Errorf("Error.Code = %q, want %q", got, want)
				}
				if got, want := rec.Body.String(), reference.Body.String(); got != want {
					t.Errorf("the refusal is %s, want it identical to the answer a well-formed "+
						"unknown id gets, %s: %s", got, want, tc.why)
				}
				if strings.Contains(rec.Body.String(), planted) {
					t.Fatalf("the response carries the contents of a file outside the thumbnail "+
						"directory: %s", rec.Body)
				}
				if bytes.Contains(rec.Body.Bytes(), fakeThumbnail) {
					t.Fatalf("the response carries a cached frame; the id was refused by the "+
						"directory rather than by the pattern, or not refused at all: %s", tc.why)
				}
			})
		}
	})

	t.Run("a thumbnail directory that cannot be opened is an internal error", func(t *testing.T) {
		// Attributes checked: the status code, the decoded Error.Code, the
		// absence of the filesystem path from the body, and the log record's
		// operation, path and error attributes plus the absence of the path and
		// the id from it.
		t.Parallel()

		// A thumbnail directory whose parent is a regular file, which is what an
		// operator produces by pointing the data directory at a file. os.Open
		// answers ENOTDIR rather than ENOENT, so it lands on the branch below the
		// not-exist one — the only reachable way to get there without a fake
		// filesystem, and worth reaching because that branch is where a
		// misconfiguration is told apart from an id nobody has heard of.
		root := t.TempDir()
		blocker := filepath.Join(root, "not-a-directory")
		if err := os.WriteFile(blocker, []byte("a regular file where a directory was configured"), 0o600); err != nil {
			t.Fatalf("planting a file where the thumbnail directory's parent belongs: %v", err)
		}
		unopenable := filepath.Join(blocker, "thumbnails")

		var logged bytes.Buffer
		handler := newHandler(t, api.Options{
			Logger:       slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
			ThumbnailDir: unopenable,
		})

		id := mintedImageID(t)
		rec := fetchImage(t, handler, id, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/images/%s against an unopenable cache = %d, want %d (body: %s)",
				id, rec.Code, http.StatusInternalServerError, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "internal_error"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// The contract forbids a filesystem path in an error body, and an
		// *fs.PathError passed through untouched is the easiest way to break it.
		if strings.Contains(rec.Body.String(), unopenable) || strings.Contains(rec.Body.String(), root) {
			t.Errorf("the error body carries the configured path: %s", rec.Body)
		}

		record := logged.String()
		// The cause does reach the log, named as this operation's: an operator
		// looking at a 500 needs to be told which directory arrangement produced
		// it, in words rather than by inference.
		for _, want := range []string{`"operation":"getImage"`, `"path":"/api/v1/images/{id}"`, "not a directory"} {
			if !strings.Contains(record, want) {
				t.Errorf("the log record is %s, want it to contain %s", record, want)
			}
		}
		// And withoutPath is what keeps the path out of it, because the log line
		// would otherwise carry the data directory's layout into whatever
		// aggregator collects it.
		if strings.Contains(record, unopenable) || strings.Contains(record, root) {
			t.Errorf("the log record carries the thumbnail path: %s", record)
		}
		// The id is a credential that never expires, which is a stronger reason
		// to keep it out of a log than an ordinary identifier's, not a weaker one.
		if strings.Contains(record, id) {
			t.Errorf("the log record carries the image id, which is this operation's whole "+
				"credential: %s", record)
		}
	})

	t.Run("a thumbnail directory that is itself a regular file is an internal error", func(t *testing.T) {
		// Attributes checked: the status code and the decoded Error.Code,
		// distinguishing this from the previous scenario's ENOTDIR-from-a-bad-
		// parent case and from scenario 4's does-not-exist-yet case.
		t.Parallel()

		// Unlike the previous scenario, os.Lstat on this exact path succeeds —
		// it names a real, readable file — so this reaches openCachedFile's
		// !rootInfo.IsDir() branch rather than its err != nil one.
		root := t.TempDir()
		notADir := filepath.Join(root, "thumbnails")
		if err := os.WriteFile(notADir, []byte("a file where the thumbnail directory belongs"), 0o600); err != nil {
			t.Fatalf("planting a file where the thumbnail directory belongs: %v", err)
		}

		handler := newHandler(t, api.Options{ThumbnailDir: notADir})

		id := mintedImageID(t)
		rec := fetchImage(t, handler, id, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/images/%s against a thumbnail directory that is a file = %d, want %d (body: %s)",
				id, rec.Code, http.StatusInternalServerError, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "internal_error"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
	})

	t.Run("a literal parent segment never reaches the handler", func(t *testing.T) {
		// Attributes checked: the status code, the Location the router answers
		// with, and the absence of any planted file's bytes from the body.
		t.Parallel()

		// The companion to the escaped row in the scenario above, and the reason
		// that row is escaped at all: net/http canonicalises the path before it
		// routes, so a literal ".." segment is resolved away and the request
		// leaves the image route entirely rather than arriving here as an id.
		// Worth an assertion of its own because it is a guarantee this test file
		// otherwise leans on invisibly — if the router ever stopped cleaning,
		// this is what would say so, rather than the escaped row silently
		// becoming the only traversal under test.
		handler, dir := newImageEndpoint(t, nil, nil)
		const planted = "a file the cache does not hold"
		if err := os.WriteFile(filepath.Join(dir, "..", "secret.jpg"), []byte(planted), 0o600); err != nil {
			t.Fatalf("planting a file outside the thumbnail directory: %v", err)
		}

		rec := fetchImage(t, handler, "..", nil)
		if rec.Code == http.StatusOK {
			t.Fatalf("GET /api/v1/images/.. = %d, want the router to redirect or refuse it "+
				"(body: %s)", rec.Code, rec.Body)
		}
		if got, want := rec.Header().Get("Location"), "/api/v1"; got != want {
			t.Errorf("Location = %q, want %q — the segment is resolved away before routing, "+
				"which is what takes the request off this route", got, want)
		}
		if strings.Contains(rec.Body.String(), planted) {
			t.Fatalf("the response carries the contents of a file outside the thumbnail "+
				"directory: %s", rec.Body)
		}
	})

	t.Run("a conditional this operation declares no answer for is stripped rather than answered", func(t *testing.T) {
		t.Parallel()

		// http.ServeContent answers Range, If-Range, If-Match and
		// If-Unmodified-Since itself — with a 206, a 416 or a bare 412, none of
		// which getImage declares and none of which carry the contract's error
		// shape, because the handler never gets a chance to shape them. Deleting
		// the four headers before the call is what holds this operation to the
		// 200, 304 and 404 the contract lists, and each row below is a request
		// that would produce one of those undeclared answers if a delete were
		// dropped.
		id := mintedImageID(t)
		handler, _ := newImageEndpoint(t, nil, map[string][]byte{id: fakeThumbnail})

		tests := []struct {
			name    string
			headers map[string]string
			// wouldBe is the status ServeContent answers this request with when
			// the header reaches it, and goes into the failure message so that a
			// row going red names the delete that went missing.
			wouldBe int
			why     string
		}{
			{
				name:    "a range inside the frame",
				headers: map[string]string{"Range": "bytes=0-3"},
				wouldBe: http.StatusPartialContent,
				why:     "a 206 and four bytes, where a client asked for a thumbnail and the contract promises a whole one",
			},
			{
				name:    "a range starting past the end of the frame",
				headers: map[string]string{"Range": "bytes=9999-"},
				wouldBe: http.StatusRequestedRangeNotSatisfiable,
				why:     "a 416 carrying ServeContent's own plain-text body, which no client of this API parses",
			},
			{
				name: "a range guarded by an If-Range that does not match",
				headers: map[string]string{
					"Range":    "bytes=0-3",
					"If-Range": `"im_someotherframe"`,
				},
				wouldBe: http.StatusOK,
				why:     "the pair a resuming client sends, and the one row where the undeclared answer is avoided by luck rather than by design",
			},
			{
				name:    "an If-Match naming a different entity",
				headers: map[string]string{"If-Match": `"im_someotherframe"`},
				wouldBe: http.StatusPreconditionFailed,
				why:     "a bare 412 with no body at all, which a client would have to guess the meaning of",
			},
			{
				name:    "an If-Unmodified-Since older than the cached frame",
				headers: map[string]string{"If-Unmodified-Since": "Mon, 02 Jan 2006 15:04:05 GMT"},
				wouldBe: http.StatusPreconditionFailed,
				why:     "the same bare 412, reached through the date form rather than the entity-tag one",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the absence of
				// Content-Range, and the body against the whole frame.
				t.Parallel()

				rec := fetchImage(t, handler, id, tc.headers)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET with %v = %d, want %d — unstripped this request is answered %d, "+
						"which is %s (body: %s)",
						tc.headers, rec.Code, http.StatusOK, tc.wouldBe, tc.why, rec.Body)
				}
				if got := rec.Header().Get("Content-Range"); got != "" {
					t.Errorf("the response carries Content-Range %q, want none — a whole frame is "+
						"not a part of one", got)
				}
				if got := rec.Body.Bytes(); !bytes.Equal(got, fakeThumbnail) {
					t.Errorf("the body is %q, want the whole frame %q: a partial body here is a "+
						"corrupt image rather than a header difference", got, fakeThumbnail)
				}
				if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(fakeThumbnail)); got != want {
					t.Errorf("Content-Length = %q, want %q", got, want)
				}
			})
		}
	})

	t.Run("a duplicated If-None-Match header is refused before the handler runs", func(t *testing.T) {
		// Attributes checked: the status code, the decoded Error.Code, and
		// that neither value reaches the body.
		t.Parallel()

		// The contract's one declared 400 for this operation (#71) — the
		// generated binding wrapper's, for a header sent more than once,
		// refused before GetImage or imageIDPattern ever sees the id. A
		// well-shaped id proves the point: the 400 here has nothing to do
		// with the id at all, which is scenario 6's own subject from the
		// other direction.
		handler, _ := newImageEndpoint(t, nil, nil)
		id := mintedImageID(t)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/images/"+id, nil)
		req.Header.Add("If-None-Match", `"firstetag"`)
		req.Header.Add("If-None-Match", `"secondetag"`)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET with two If-None-Match headers = %d, want %d (body: %s)",
				rec.Code, http.StatusBadRequest, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "invalid_request"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if strings.Contains(rec.Body.String(), "etag") {
			t.Errorf("the refusal echoes a header value it rejected: %s", rec.Body)
		}
	})

	t.Run("a percent-encoded route literal is served and its id kept out of the log", func(t *testing.T) {
		// Attributes checked: the status code, the response bytes, and the path
		// the request log recorded together with the absence of the id from it.
		t.Parallel()

		// ServeMux unescapes each literal segment before matching it, so
		// /api/v1/image%73/ is this route as far as routing is concerned. The log
		// has to agree, or a client that encodes a letter — deliberately or
		// through a sloppy URL builder — writes a credential that never expires
		// into it (#353). The 200 is what proves the request really reached
		// getImage; without it the redaction assertion could pass on a 404.
		var logged bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
		id := mintedImageID(t)
		handler, _ := newImageEndpoint(t, logger, map[string][]byte{id: fakeThumbnail})

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/image%73/"+id, nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/image%%73/{id} = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		if got := rec.Body.Bytes(); !bytes.Equal(got, fakeThumbnail) {
			t.Errorf("the body is %q, want the cached frame %q", got, fakeThumbnail)
		}
		record := logged.String()
		if strings.Contains(record, id) {
			t.Errorf("the request log carries the image id: %s", record)
		}
		if !strings.Contains(record, "/api/v1/images/{id}") {
			t.Errorf("the request log is %s, want the route spelled as the contract spells it", record)
		}
	})

	t.Run("an index that cannot answer which roots own a frame is an internal error", func(t *testing.T) {
		// Attributes checked: the status code, the decoded Error.Code and
		// Error.Details, the absence of the id, the cache path and the frame's
		// bytes from the body, and the log record's operation, path and
		// ownership-lookup error plus the absence of the id and the cache path.
		t.Parallel()

		// The frame is on disk, so the two wrong answers are both reachable: a
		// handler that ignored the lookup's error would serve it with a 200, and
		// one that took the error for "no owner" would do the same, while one
		// that took it for "owned elsewhere" would answer 404 and hide a fault
		// as a miss. The index is made unanswerable the way auth_test.go's
		// doWithUnreadableIndex does it — a cancelled request context — for the
		// reason pairing_test.go's sendWithUnreadableIndex gives; getImage takes
		// no credential, so nothing reads the index before the handler does.
		var logged bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
		id := mintedImageID(t)
		handler, dir := newImageEndpoint(t, logger, map[string][]byte{id: fakeThumbnail})

		rec := doWithUnreadableIndex(t, handler, http.MethodGet, "/api/v1/images/"+id, "")
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/images/%s with an unreadable index = %d, want %d — a lookup that "+
				"failed says nothing about whether a configured root owns the frame (body: %s)",
				id, rec.Code, http.StatusInternalServerError, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "internal_error"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if body.Details != nil {
			t.Errorf("Error.Details = %q, want it omitted: the storage error belongs in the log", *body.Details)
		}
		if strings.Contains(rec.Body.String(), id) || strings.Contains(rec.Body.String(), dir) {
			t.Errorf("the error body carries the id or the cache path: %s", rec.Body)
		}
		if bytes.Contains(rec.Body.Bytes(), fakeThumbnail) {
			t.Errorf("the error body carries the cached frame's bytes: %s", rec.Body)
		}

		record := logged.String()
		// The storage error's own wording is what says the 500 came from the
		// ownership lookup rather than from opening the cache directory, which
		// scenarios 7 and 8 already reach.
		for _, want := range []string{
			`"operation":"getImage"`,
			`"path":"/api/v1/images/{id}"`,
			"reading the libraries a thumbnail belongs to",
		} {
			if !strings.Contains(record, want) {
				t.Errorf("the log record is %s, want it to contain %s", record, want)
			}
		}
		if strings.Contains(record, id) {
			t.Errorf("the log record carries the image id, which is this operation's whole "+
				"credential: %s", record)
		}
		if strings.Contains(record, dir) {
			t.Errorf("the log record carries the thumbnail path: %s", record)
		}
	})
}
