// Tests for internal/api's getSubtitle operation, GET /api/v1/subtitles/{id}:
// the cached WebVTT file it serves to a paired device, the caching exchange it
// takes part in, and the refusals it collapses into one 404 (#609).
//
// Every scenario drives the real handler through the whole middleware chain,
// for api_test.go's reason, and every request but the one about the credential
// carries the harness's device token: unlike getImage, this route inherits the
// contract's global security requirement (ADR 0025), so a request without one
// would never reach the handler at all.
//
// The subtitle directory is a t.TempDir populated by the test rather than by a
// scan. internal/scanner owns converting a track and naming the file; this file
// owns what happens when a request asks for one. Every id that is meant to be
// well formed is minted by library.SubtitleID itself, for the reason
// mintedSubtitleID gives.
//
// Scenarios — TestGetSubtitle:
//  1. a cached WebVTT file is served to a paired device — checks: the status
//     code, Content-Type, X-Content-Type-Options, Cache-Control, ETag,
//     Content-Length and the response bytes against the file's own
//  2. a client that already holds the file is told nothing changed — checks, per
//     If-None-Match: the status code, the body (empty on the 304, the whole file
//     on the 200), and the ETag carried on both
//  3. a request without a device token is refused — checks: the status code and
//     Error.Code
//  4. a request carrying another page's Origin is answered without granting that
//     page a read — checks: the status code and the absence of
//     Access-Control-Allow-Origin
//  5. a well-formed id naming no cached file is not found — checks: the status
//     code, Error.Code, that the id is not echoed, and that neither ETag nor
//     Cache-Control is set on the refusal
//  6. a subtitle directory that does not exist yet is a miss rather than a
//     failure — checks: the status code against 404 and against 500, Error.Code,
//     and the body against the answer an empty cache gives
//  7. a file outside the cache under a minted id's name is not reachable —
//     checks: the status code, Error.Code, and the absence of that file's bytes
//  8. a malformed id is refused exactly as a missing one is — checks, per id: the
//     status code against 404 and against both 400 and 500, the body byte for
//     byte against the well-formed miss, and that no planted file's bytes came
//     back
//  9. a subtitle directory that is itself a regular file is an internal error —
//     checks: the status code, Error.Code, the absence of the filesystem path
//     from the body, and the log record's operation with the absence of the path
//     from it
//  10. a Range request is answered with the whole file — checks: the status code
//     against 200 and against 206, the absence of Content-Range, Content-Length
//     and the whole file in the body
//  11. the request log names the route and never the id — checks: the logged
//     path, and the absence of the `sb_` id from every record
//
// Out of scope:
//   - A symbolic link, a named pipe and a hard link standing where a cached file
//     should be. They need links and modes Windows would stage differently, so
//     they live in subtitle_unix_test.go, alongside the build tag that says so.
//   - That New refuses a server with no subtitle directory, which is
//     api_test.go's construction table, beside the thumbnail directory's row.
//   - The admin token on this route. auth_test.go asserts which credential each
//     route class accepts; this route is in the device class by the contract's
//     global requirement, which contract_test.go pins.
//   - Path redaction's spellings. middleware_test.go holds redactPath to every
//     encoded and dot-segment form; this file asserts the plain one end to end.
//   - How a track becomes a WebVTT file and which name it is cached under.
//     internal/media and internal/scanner own both; this file starts from an id
//     and a directory.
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

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// subtitleExtension is what the scanner's cache names every converted track
// with, and so what the handler appends to an id before opening it. Restated
// rather than imported, for thumbnailExtension's reason.
const subtitleExtension = ".vtt"

// fakeSubtitle stands in for a converted track: a minimal WebVTT document with
// one cue. The cue is German on purpose — the library is full of it — so that a
// Content-Type without its charset would be the difference between "Grüß" and
// mojibake on a client that took the default.
var fakeSubtitle = []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.500\nGrüß Gott, Herr Kommissar.\n")

// newSubtitleEndpoint builds a server whose subtitle directory holds exactly
// files, keyed by subtitle id, and returns the handler alongside that
// directory.
//
// The directory is a child of its own t.TempDir rather than the TempDir itself,
// so that the traversal scenarios have a parent and a sibling of it to plant
// files in that belong to this test alone.
//
// logger may be nil, meaning discard.
func newSubtitleEndpoint(t *testing.T, logger *slog.Logger, files map[string][]byte) (http.Handler, string) {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "subtitles")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("creating the subtitle directory: %v", err)
	}
	for id, content := range files {
		if err := os.WriteFile(filepath.Join(dir, id+subtitleExtension), content, 0o600); err != nil {
			t.Fatalf("writing the cached subtitle for %q: %v", id, err)
		}
	}
	return newHandler(t, api.Options{Logger: logger, SubtitleDir: dir}), dir
}

// fetchSubtitle sends a GET for a subtitle id carrying the harness's device
// token and whatever headers a scenario asks for.
//
// It goes through newRequest, which attaches the token to anything under
// /api/v1/, and then sets the extra headers the do helper has no way to send.
// id is spliced into the path unescaped, so a scenario can send a percent
// escape and have it arrive as written. headers may be nil.
func fetchSubtitle(t *testing.T, handler http.Handler, id string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	r := newRequest(handler, http.MethodGet, "/api/v1/subtitles/"+id, "", "")
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	return serve(handler, r)
}

// mintedSubtitleIDKey is the key every id mintedSubtitleID derives under.
// SubtitleID checks the key's length, not that DeriveSubtitleIDKey produced it.
var mintedSubtitleIDKey = func() []byte {
	key := sha256.Sum256([]byte("the key these scenarios derive their subtitle ids under"))
	return key[:]
}()

// mintedSubtitleID returns a fresh subtitle id of exactly the shape a scan
// would produce, by going through library.SubtitleID with the real recipe.
//
// Deriving through the minter rather than writing an id out by hand is what
// ties each fixture to the function the handler's pattern is written against:
// a hand-written id that drifted from the minted shape would turn every 404
// below into one the pattern produced rather than the directory. The content
// is random, so two calls never collide.
func mintedSubtitleID(t *testing.T) string {
	t.Helper()

	id, err := library.SubtitleID(mintedSubtitleIDKey, media.WebVTTRecipe, []byte(rand.Text()))
	if err != nil {
		t.Fatalf("deriving a subtitle id: %v", err)
	}
	return id
}

// TestGetSubtitle checks what a request for a cached WebVTT file is answered
// with. See the file header for the scenario list.
func TestGetSubtitle(t *testing.T) {
	t.Parallel()

	t.Run("a cached WebVTT file is served to a paired device", func(t *testing.T) {
		// Attributes checked: the status code, Content-Type,
		// X-Content-Type-Options, Cache-Control, ETag, Content-Length, and the
		// body against the bytes on disk.
		t.Parallel()

		// Two files in one directory, so that serving the right one is asserted
		// rather than serving the only one there was.
		id := mintedSubtitleID(t)
		other := mintedSubtitleID(t)
		handler, _ := newSubtitleEndpoint(t, nil, map[string][]byte{
			id:    fakeSubtitle,
			other: []byte("WEBVTT\n\n00:00:03.000 --> 00:00:04.000\nsome other track\n"),
		})

		rec := fetchSubtitle(t, handler, id, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/subtitles/%s = %d, want %d (body: %s)",
				id, rec.Code, http.StatusOK, rec.Body)
		}
		// The charset is spelled out because WebVTT is UTF-8 by definition and a
		// client is not obliged to know that from the type alone.
		if got, want := rec.Header().Get("Content-Type"), "text/vtt; charset=utf-8"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
		if got, want := rec.Header().Get("X-Content-Type-Options"), "nosniff"; got != want {
			t.Errorf("X-Content-Type-Options = %q, want %q", got, want)
		}
		// Private, unlike a thumbnail's: the request carried a device token, so
		// no shared cache may keep what it was answered with. A year and
		// immutable all the same, because the id is derived from the bytes.
		if got, want := rec.Header().Get("Cache-Control"), "private, max-age=31536000, immutable"; got != want {
			t.Errorf("Cache-Control = %q, want %q", got, want)
		}
		if got, want := rec.Header().Get("ETag"), `"`+id+`"`; got != want {
			t.Errorf("ETag = %q, want %q", got, want)
		}
		if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(fakeSubtitle)); got != want {
			t.Errorf("Content-Length = %q, want %q", got, want)
		}
		if got := rec.Body.Bytes(); !bytes.Equal(got, fakeSubtitle) {
			t.Errorf("the body is %q, want the cached file's own bytes %q", got, fakeSubtitle)
		}
	})

	t.Run("a client that already holds the file is told nothing changed", func(t *testing.T) {
		t.Parallel()

		// The web client fetches the file itself and keeps it, so the 304 is
		// what spares it the transfer every time a title's player opens again —
		// and http.ServeContent only produces one if the ETag was set before it
		// ran.
		id := mintedSubtitleID(t)
		handler, _ := newSubtitleEndpoint(t, nil, map[string][]byte{id: fakeSubtitle})
		etag := `"` + id + `"`

		tests := []struct {
			// name is the subtest name, describing the If-None-Match sent.
			name string
			// ifNoneMatch is the header's value.
			ifNoneMatch string
			// wantStatus is the answer the row expects.
			wantStatus int
			// wantBody is whether the file's bytes must come back.
			wantBody bool
		}{
			{
				name:        "the exact ETag the last response carried",
				ifNoneMatch: etag,
				wantStatus:  http.StatusNotModified,
			},
			{
				name:        "the ETag of a different subtitle",
				ifNoneMatch: `"sb_someothertrack"`,
				wantStatus:  http.StatusOK,
				wantBody:    true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the body, and the ETag.
				t.Parallel()

				rec := fetchSubtitle(t, handler, id, map[string]string{"If-None-Match": tc.ifNoneMatch})
				if rec.Code != tc.wantStatus {
					t.Fatalf("GET with If-None-Match %s = %d, want %d (body: %s)",
						tc.ifNoneMatch, rec.Code, tc.wantStatus, rec.Body)
				}
				if tc.wantBody {
					if !bytes.Equal(rec.Body.Bytes(), fakeSubtitle) {
						t.Errorf("the body is %q, want the cached file's own bytes", rec.Body.Bytes())
					}
				} else if rec.Body.Len() != 0 {
					t.Errorf("a %d carried %d bytes of body (%q), want none", rec.Code, rec.Body.Len(), rec.Body)
				}
				// On the 304 too: a client told its copy is current with no tag to
				// store has nothing to send next time.
				if got := rec.Header().Get("ETag"); got != etag {
					t.Errorf("ETag = %q, want %q on a %d", got, etag, rec.Code)
				}
			})
		}
	})

	t.Run("a request without a device token is refused", func(t *testing.T) {
		// Attributes checked: the status code and Error.Code.
		t.Parallel()

		// Unlike getImage, this route inherits the device token (ADR 0025), so
		// knowing a subtitle's id is not enough to read it — even one naming a
		// file the cache really holds.
		id := mintedSubtitleID(t)
		handler, _ := newSubtitleEndpoint(t, nil, map[string][]byte{id: fakeSubtitle})

		rec := doAs(t, handler, http.MethodGet, "/api/v1/subtitles/"+id, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET a subtitle with no token = %d, want %d (body: %s)",
				rec.Code, http.StatusUnauthorized, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "unauthorized"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
	})

	t.Run("a request carrying another page's Origin is answered without granting that page a read", func(t *testing.T) {
		// Attributes checked: the status code and the absence of
		// Access-Control-Allow-Origin, on the served file and on both refusals.
		t.Parallel()

		// getSubtitle is same-origin by decision (ADR 0025): the PWA fetches the
		// file with its token and hands <track> a Blob URL, so no response from
		// this route may let a page on another host read the dialogue — nor read
		// a refusal, which goes through writeError rather than the serving path
		// and is where a CORS header added by later middleware would show first.
		id := mintedSubtitleID(t)
		handler, _ := newSubtitleEndpoint(t, nil, map[string][]byte{id: fakeSubtitle})

		tests := []struct {
			// name describes the response being checked.
			name string
			// id is the subtitle requested.
			id string
			// withToken is whether the request carries the device token.
			withToken bool
			// wantStatus is the status the request must be answered with.
			wantStatus int
		}{
			{name: "the served file", id: id, withToken: true, wantStatus: http.StatusOK},
			{name: "a miss", id: mintedSubtitleID(t), withToken: true, wantStatus: http.StatusNotFound},
			{name: "a request with no token", id: id, withToken: false, wantStatus: http.StatusUnauthorized},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				r := newRequest(handler, http.MethodGet, "/api/v1/subtitles/"+tc.id, "", "")
				if !tc.withToken {
					r.Header.Del("Authorization")
				}
				r.Header.Set("Origin", "http://elsewhere.example")
				rec := serve(handler, r)

				if rec.Code != tc.wantStatus {
					t.Fatalf("GET a subtitle with an Origin = %d, want %d (body: %s)",
						rec.Code, tc.wantStatus, rec.Body)
				}
				if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
					t.Errorf("Access-Control-Allow-Origin = %q, want none — the route is same-origin", got)
				}
			})
		}
	})

	t.Run("a well-formed id naming no cached file is not found", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, the absence of the id
		// from the body, and the absence of ETag and Cache-Control.
		t.Parallel()

		// The ordinary miss — a track whose conversion has not run, or a file a
		// sweep removed. A client shows no subtitles; nobody gets paged.
		handler, _ := newSubtitleEndpoint(t, nil, nil)
		id := mintedSubtitleID(t)

		rec := fetchSubtitle(t, handler, id, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /api/v1/subtitles/%s with nothing cached = %d, want %d (body: %s)",
				id, rec.Code, http.StatusNotFound, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if strings.Contains(rec.Body.String(), id) {
			t.Errorf("the refusal echoes the id back: %s", rec.Body)
		}
		// A refusal cached under the year-long freshness the 200 states would
		// hide the track after the next scan converted it.
		for _, header := range []string{"ETag", "Cache-Control"} {
			if got := rec.Header().Get(header); got != "" {
				t.Errorf("the refusal carries %s: %q, want none", header, got)
			}
		}
	})

	t.Run("a subtitle directory that does not exist yet is a miss rather than a failure", func(t *testing.T) {
		// Attributes checked: the status code against 404 and against 500,
		// Error.Code, and the body against the answer an empty cache gives.
		t.Parallel()

		// Nothing creates the cache until the first scan converts a track, so a
		// fresh install is in this state for every id. That is not a fault.
		absent := filepath.Join(t.TempDir(), "subtitles-not-created-yet")
		handler := newHandler(t, api.Options{SubtitleDir: absent})

		id := mintedSubtitleID(t)
		rec := fetchSubtitle(t, handler, id, nil)
		if rec.Code == http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/subtitles/%s before the first scan = %d; a cache that has not "+
				"been created yet is not a fault (body: %s)", id, rec.Code, rec.Body)
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /api/v1/subtitles/%s before the first scan = %d, want %d (body: %s)",
				id, rec.Code, http.StatusNotFound, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		empty, _ := newSubtitleEndpoint(t, nil, nil)
		reference := fetchSubtitle(t, empty, id, nil)
		if got, want := rec.Body.String(), reference.Body.String(); got != want {
			t.Errorf("the refusal is %s, want it identical to the one a created but empty cache "+
				"gives, %s", got, want)
		}
	})

	t.Run("a file outside the cache under a minted id's name is not reachable", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, and the absence of
		// the planted file's bytes from the body.
		t.Parallel()

		// A valid id whose file exists only in a directory beside the cache. The
		// handler must open the id in SubtitleDir and nowhere else — not in the
		// working directory, not in the thumbnail cache, not one level up.
		handler, dir := newSubtitleEndpoint(t, nil, nil)
		id := mintedSubtitleID(t)
		const planted = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\na file the cache does not hold\n"
		sibling := filepath.Join(filepath.Dir(dir), "elsewhere")
		if err := os.Mkdir(sibling, 0o700); err != nil {
			t.Fatalf("creating a sibling of the subtitle directory: %v", err)
		}
		for _, path := range []string{
			filepath.Join(sibling, id+subtitleExtension),
			filepath.Join(filepath.Dir(dir), id+subtitleExtension),
		} {
			if err := os.WriteFile(path, []byte(planted), 0o600); err != nil {
				t.Fatalf("planting %s: %v", path, err)
			}
		}

		rec := fetchSubtitle(t, handler, id, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /api/v1/subtitles/%s held only outside the cache = %d, want %d (body: %s)",
				id, rec.Code, http.StatusNotFound, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "not_found"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		if strings.Contains(rec.Body.String(), "a file the cache does not hold") {
			t.Fatalf("the response carries a file from outside the subtitle directory: %s", rec.Body)
		}
	})

	t.Run("a malformed id is refused exactly as a missing one is", func(t *testing.T) {
		t.Parallel()

		// The id is about to name a file, so the handler holds it to the shape
		// library.SubtitleID mints before anything is resolved. Every row inside
		// the contract's looser Id pattern has a file planted under its exact
		// spelling, so a pattern that admitted it would serve it rather than
		// miss it, and the refusal is seen to come from the check rather than
		// from the directory.
		//
		// The alphabet is 26 letters, all inside base32's a-z, so this is a
		// minted-shape id that the rows below vary one property of at a time.
		const lower = "sb_abcdefghijklmnopqrstuvwxyz"
		tail := lower[len(library.PrefixSubtitle)+1:]
		wrongPrefix := library.PrefixImage + "_" + tail
		tooShort := lower[:len(lower)-1]
		tooLong := lower + "a"
		oneUpper := "sb_Abcdefghijklmnopqrstuvwxyz"
		files := map[string][]byte{
			lower:       fakeSubtitle,
			wrongPrefix: fakeSubtitle,
			tooShort:    fakeSubtitle,
			tooLong:     fakeSubtitle,
			// On APFS this and lower are one entry holding the same bytes, so the
			// order the map writes them in cannot matter.
			oneUpper: fakeSubtitle,
		}
		handler, dir := newSubtitleEndpoint(t, nil, files)

		// Planted one level up and in a sibling, which the traversal rows aim at.
		const planted = "a file the cache does not hold"
		parent := filepath.Dir(dir)
		if err := os.WriteFile(filepath.Join(parent, "secret.vtt"), []byte(planted), 0o600); err != nil {
			t.Fatalf("planting a file above the subtitle directory: %v", err)
		}
		sibling := filepath.Join(parent, "elsewhere")
		if err := os.Mkdir(sibling, 0o700); err != nil {
			t.Fatalf("creating a sibling of the subtitle directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(sibling, lower+subtitleExtension), []byte(planted), 0o600); err != nil {
			t.Fatalf("planting a file beside the subtitle directory: %v", err)
		}

		// The answer every row has to match byte for byte.
		reference := fetchSubtitle(t, handler, mintedSubtitleID(t), nil)
		if reference.Code != http.StatusNotFound {
			t.Fatalf("the reference miss = %d, want %d (body: %s)",
				reference.Code, http.StatusNotFound, reference.Body)
		}

		tests := []struct {
			// name is the subtest name, describing what is wrong with the id.
			name string
			// id is spliced into the path as written.
			id string
			// why is what a pass on this row proves, quoted in its failures.
			why string
		}{
			{
				name: "an image id's prefix on an otherwise minted tail",
				id:   wrongPrefix,
				why:  "an image id names a thumbnail, never a subtitle, and a file planted under it must not be reachable here",
			},
			{
				name: "one base32 character short",
				id:   tooShort,
				why:  "128 bits is 26 characters exactly, so a shorter tail is not something SubtitleID produced",
			},
			{
				name: "one base32 character long",
				id:   tooLong,
				why:  "the contract's Id pattern runs to sixty-four characters and the minted shape stops at twenty-nine",
			},
			{
				name: "one uppercase letter in an otherwise minted id",
				id:   oneUpper,
				why:  "a file is planted under exactly this spelling, so only the pattern stands between it and a 200 on ext4",
			},
			{
				name: "a cached id uppercased",
				id:   strings.ToUpper(lower),
				why:  "on a case-insensitive filesystem this opens the lowercase file under an ETag no scan ever issued",
			},
			{
				name: "the parent directory, escaped so the router passes it through",
				id:   "%2E%2E",
				why:  "the shortest traversal there is; net/http cleans a literal one away before routing, so this is the spelling that arrives",
			},
			{
				name: "an escaped separator after a literal parent segment",
				id:   "..%2Fsecret",
				why:  "the segment arrives unescaped as ../secret, which a join would resolve onto the planted file",
			},
			{
				name: "a fully percent-encoded traversal",
				id:   "%2e%2e%2fsecret",
				why:  "the same ../secret spelled entirely in lowercase escapes, which no lexical check on the raw path would see",
			},
			{
				name: "a traversal into a sibling directory onto a minted name",
				id:   "..%2Felsewhere%2F" + lower,
				why:  "a minted basename at the end does not make the path inside the cache; the planted sibling file must stay unreachable",
			},
			{
				name: "an id carrying the extension the handler appends",
				id:   lower + subtitleExtension,
				why:  "a caller that saw a filename must not be able to name a file by its full name",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code against 404 and against
				// both 400 and 500, the body against the well-formed miss, and the
				// absence of any planted file's bytes.
				t.Parallel()

				rec := fetchSubtitle(t, handler, tc.id, nil)
				if rec.Code == http.StatusBadRequest {
					t.Errorf("GET /api/v1/subtitles/%s = %d; a malformed id must be "+
						"indistinguishable from an unknown one: %s", tc.id, rec.Code, tc.why)
				}
				if rec.Code == http.StatusInternalServerError {
					t.Errorf("GET /api/v1/subtitles/%s = %d; an id chosen badly is not a failure "+
						"of this server: %s", tc.id, rec.Code, tc.why)
				}
				if rec.Code != http.StatusNotFound {
					t.Fatalf("GET /api/v1/subtitles/%s = %d, want %d (body: %s): %s",
						tc.id, rec.Code, http.StatusNotFound, rec.Body, tc.why)
				}
				if got, want := rec.Body.String(), reference.Body.String(); got != want {
					t.Errorf("the refusal is %s, want it identical to the answer a well-formed "+
						"unknown id gets, %s: %s", got, want, tc.why)
				}
				if strings.Contains(rec.Body.String(), planted) {
					t.Fatalf("the response carries a file from outside the subtitle directory: %s", rec.Body)
				}
				if bytes.Contains(rec.Body.Bytes(), fakeSubtitle) {
					t.Fatalf("the response carries a cached subtitle; the id was refused by the "+
						"directory rather than by the pattern, or not refused at all: %s", tc.why)
				}
			})
		}
	})

	t.Run("a subtitle directory that is itself a regular file is an internal error", func(t *testing.T) {
		// Attributes checked: the status code, Error.Code, the absence of the
		// path from the body, and the log record's operation with the absence of
		// the path from it.
		t.Parallel()

		// A configured path that exists but is the wrong kind is a
		// misconfiguration an operator has to fix, unlike the directory that
		// does not exist yet, which the first scan fixes on its own.
		root := t.TempDir()
		notADir := filepath.Join(root, "subtitles")
		if err := os.WriteFile(notADir, []byte("a file where the subtitle directory belongs"), 0o600); err != nil {
			t.Fatalf("planting a file where the subtitle directory belongs: %v", err)
		}
		var logged bytes.Buffer
		handler := newHandler(t, api.Options{
			Logger:      slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
			SubtitleDir: notADir,
		})

		id := mintedSubtitleID(t)
		rec := fetchSubtitle(t, handler, id, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET /api/v1/subtitles/%s against a subtitle directory that is a file = %d, "+
				"want %d (body: %s)", id, rec.Code, http.StatusInternalServerError, rec.Body)
		}
		var body gen.Error
		decodeJSON(t, rec, &body)
		if got, want := body.Code, "internal_error"; got != want {
			t.Errorf("Error.Code = %q, want %q", got, want)
		}
		// The contract forbids a filesystem path in an error body.
		if strings.Contains(rec.Body.String(), root) {
			t.Errorf("the error body carries the configured path: %s", rec.Body)
		}
		record := logged.String()
		if !strings.Contains(record, `"operation":"getSubtitle"`) {
			t.Errorf("the log record is %s, want it to name getSubtitle as the failing operation", record)
		}
		if strings.Contains(record, root) {
			t.Errorf("the log record carries the subtitle path: %s", record)
		}
		if strings.Contains(record, id) {
			t.Errorf("the log record carries the subtitle id: %s", record)
		}
	})

	t.Run("a Range request is answered with the whole file", func(t *testing.T) {
		// Attributes checked: the status code against 200 and 206, the absence
		// of Content-Range, Content-Length, and the whole file in the body.
		t.Parallel()

		// getSubtitle declares no 206. A partial WebVTT document is not a
		// shorter subtitle but a broken one, so the Range header is ignored
		// rather than honoured.
		id := mintedSubtitleID(t)
		handler, _ := newSubtitleEndpoint(t, nil, map[string][]byte{id: fakeSubtitle})

		rec := fetchSubtitle(t, handler, id, map[string]string{"Range": "bytes=0-3"})
		if rec.Code == http.StatusPartialContent {
			t.Fatalf("GET with Range = %d; the operation declares no partial answer (body: %q)",
				rec.Code, rec.Body)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("GET with Range = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		if got := rec.Header().Get("Content-Range"); got != "" {
			t.Errorf("the response carries Content-Range %q, want none", got)
		}
		if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(fakeSubtitle)); got != want {
			t.Errorf("Content-Length = %q, want %q", got, want)
		}
		if got := rec.Body.Bytes(); !bytes.Equal(got, fakeSubtitle) {
			t.Errorf("the body is %q, want the whole file %q", got, fakeSubtitle)
		}
	})

	t.Run("the request log names the route and never the id", func(t *testing.T) {
		// Attributes checked: the logged path, and the absence of the id from the
		// whole log.
		t.Parallel()

		// A subtitle id names a file cut from the household's library by its
		// bytes. It is redacted from the request log as an image id is, so a log
		// line says getSubtitle was asked for and not what (ADR 0019). The file
		// is really there, so the record is the one a served request leaves.
		var logged bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
		id := mintedSubtitleID(t)
		handler, _ := newSubtitleEndpoint(t, logger, map[string][]byte{id: fakeSubtitle})

		do(t, handler, http.MethodGet, "/api/v1/subtitles/"+id)

		record := logged.String()
		if strings.Contains(record, id) {
			t.Errorf("the request log contains the subtitle id: %s", record)
		}
		if !strings.Contains(record, `"path":"/api/v1/subtitles/{id}"`) {
			t.Errorf("the request log is %s, want the path recorded as the contract's own spelling "+
				"of the route", record)
		}
	})
}

// serve delivers an already-built request through a handler and returns the
// recorded response, for a scenario that has to set a header the harness's
// own helpers do not.
func serve(handler http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec
}
