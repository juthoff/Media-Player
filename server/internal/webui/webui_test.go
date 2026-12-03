// Tests for internal/webui: which files of the built web client Handler serves,
// with which headers, which requests it hands to the fallback instead, and how
// bundle decides whether a compiled-in dist directory is a bundle at all.
//
// Package webui rather than webui_test, so that bundle can be handed a fixture.
// FS can only ever see the dist directory the binary was compiled with, and
// whether that holds a build depends on whether `make` ran the web build first,
// so the rooting rule is asserted through bundle and FS is held only to its
// two possible answers.
//
// Every Handler scenario drives a fstest.MapFS through httptest, with a
// notFound handler that records that it ran and answers 404 "fallback", so a
// response can be told apart from the fallback's by its body alone.
//
// Scenarios:
//  1. the entry document is served at / and at /index.html, revalidated on
//     every load and never redirected — checks: the status code, Content-Type,
//     Cache-Control, X-Content-Type-Options, the Location header, the body, and
//     whether the fallback ran
//  2. a hashed asset under assets/ is served as immutable — checks, for a
//     script and a stylesheet: the status code, Content-Type, Cache-Control,
//     X-Content-Type-Options, the body, and whether the fallback ran
//  3. a file whose name starts with an underscore is served like any other —
//     checks: the status code, Cache-Control, the body, and whether the
//     fallback ran
//  4. every request the bundle cannot answer goes to the fallback — checks, for
//     missing files, directories with and without a trailing slash, dotfiles
//     and names fs.ValidPath refuses: the status code, the body, and whether the
//     fallback ran
//  5. HEAD / answers the headers of GET / and no body — checks: the status
//     code, Content-Length, and the body length
//  6. a range request on an asset gets the range — checks: the status code,
//     Content-Range and the body
//  7. every extension in the pinned contentTypes table is served with exactly
//     the type the table gives, under assets/ and outside it, and an extension
//     outside the table gets the standard library's type — checks, for .html,
//     .js, .mjs, .css, .json, .webmanifest, .svg, .wasm and .png: the status
//     code, Content-Type, the body, and whether the fallback ran
//  8. a file that cannot seek goes to the fallback — checks, for a filesystem
//     whose regular files implement no io.Seeker: the status code, the body,
//     whether the fallback ran, and that the opened file was closed
//  9. bundle roots a filesystem at its dist directory only when that holds an
//     index.html — checks: whether the result is nil, and the bytes index.html
//     reads back through it
//  10. FS answers either nothing or a bundle with an entry document — checks:
//     whether the result is nil, and that index.html reads through it
//  11. the entry document carries a strong ETag of its contents' SHA-256, at /
//     and at /index.html and on HEAD /, and nothing else does — checks: the
//     ETag header on GET /, GET /index.html, HEAD /, a hashed asset and an
//     underscore-prefixed chunk
//  12. If-None-Match answers the entry document's revalidation — checks, for a
//     matching tag at / and at /index.html: the status code, the body, and
//     whether the fallback ran; for a tag that does not match: the status code
//     and the body
//  13. entryETag derives the tag once from the entry document and gives none
//     without one — checks: the returned string for a nil filesystem, a
//     filesystem without index.html, an index.html that opens but whose read
//     fails, and the fixture
//  14. an entry document whose read failed while Handler hashed it is still
//     served, with no ETag, and the tag it would have carried earns no 304 —
//     checks, for a plain GET / and one with that tag in If-None-Match: the
//     status code, the body, whether the fallback ran, and whether any ETag
//     header is present
//  15. every response the bundle answers itself carries the security headers,
//     with a framing policy that lets the same origin (Home Assistant Ingress)
//     frame the client, and the fallback's responses carry none of them —
//     checks, for GET /, GET /index.html, a hashed asset, HEAD / and a 304
//     revalidation of /: the status code, whether the fallback ran, and
//     Content-Security-Policy, X-Frame-Options and Referrer-Policy each equal
//     to its pinned value; for GET /: that X-Frame-Options is not DENY, that
//     the CSP's frame-ancestors is exactly 'self', that its media-src holds
//     blob: and that its img-src holds data: and blob:; for a missing file and
//     a dotfile: whether the fallback ran and whether any of the three headers
//     is present
//
// The content types in scenario 7 are pinned as literals rather than read back
// from the production table, so a changed entry fails here instead of being
// mirrored silently. The security headers of scenario 15 are pinned the same
// way. Only the .png row asks mime.TypeByExtension, because the
// claim it checks is that an extension outside the table is left to the
// standard library.
//
// Out of scope:
//   - Which paths reach this handler. internal/api decides that, and its
//     webui_test.go asserts that no API route, the health probe or the stream
//     route ever falls through to the bundle.
package webui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	// indexHTML is the fixture's entry document.
	indexHTML = "<!doctype html><title>fixture index</title>"
	// assetJS is the fixture's hashed script.
	assetJS = "console.log(\"fixture asset\");"
	// assetCSS is the fixture's hashed stylesheet.
	assetCSS = "body{color:black}"
	// chunkJS is the fixture's underscore-prefixed chunk, the shape Vite gives
	// a shared chunk whose name it derived from a module starting with one.
	chunkJS = "export const chunk = 1;"
	// fallbackBody is what recordingFallback answers, so that a response the
	// fallback wrote is recognisable by its body.
	fallbackBody = "fallback"
	// immutable is the Cache-Control a content-hashed asset is served with.
	immutable = "public, max-age=31536000, immutable"
	// noCache is the Cache-Control everything without a hash in its name is
	// served with, so a new build reaches the browser on its next load.
	noCache = "no-cache"
	// wantCSP is the Content-Security-Policy every response the bundle answers
	// must carry, pinned here rather than read back from production code.
	wantCSP = "default-src 'self'; script-src 'self'; style-src 'self'; " +
		"img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; " +
		"worker-src 'self'; object-src 'none'; base-uri 'self'; " +
		"form-action 'self'; frame-ancestors 'self'"
	// wantFrameOptions is the X-Frame-Options every response the bundle answers
	// must carry: SAMEORIGIN, so the Ingress panel on the same origin can frame
	// the client.
	wantFrameOptions = "SAMEORIGIN"
	// wantReferrerPolicy is the Referrer-Policy every response the bundle
	// answers must carry.
	wantReferrerPolicy = "no-referrer"
)

// securityHeaders lists the headers scenario 15 pins, each with the value a
// response the bundle answers must carry.
var securityHeaders = []struct {
	// name is the header's canonical name.
	name string
	// want is the exact value the header must hold.
	want string
}{
	{name: "Content-Security-Policy", want: wantCSP},
	{name: "X-Frame-Options", want: wantFrameOptions},
	{name: "Referrer-Policy", want: wantReferrerPolicy},
}

// cspDirectives splits a Content-Security-Policy into its directives, keyed by
// the lowercased directive name, each mapped to its source list in order. An
// empty directive between semicolons is skipped, as the CSP grammar allows.
func cspDirectives(policy string) map[string][]string {
	directives := map[string][]string{}
	for directive := range strings.SplitSeq(policy, ";") {
		fields := strings.Fields(directive)
		if len(fields) == 0 {
			continue
		}
		directives[strings.ToLower(fields[0])] = fields[1:]
	}
	return directives
}

// fixture returns a bundle shaped like Vite's output, plus the files a
// handler must refuse to serve even though they are in it.
func fixture() fstest.MapFS {
	return fstest.MapFS{
		"index.html":          {Data: []byte(indexHTML)},
		"assets/index-abc.js": {Data: []byte(assetJS)},
		"assets/style-x.css":  {Data: []byte(assetCSS)},
		"_chunk.js":           {Data: []byte(chunkJS)},
		".gitkeep":            {Data: []byte("dotfile at the root")},
		"assets/.hidden":      {Data: []byte("dotfile below the root")},
		"assets/sub/x.js":     {Data: []byte("nested")},
		// One file per extension the content-type scenario covers, at the root
		// and under assets/, each holding its own name so a body identifies it.
		"t.html":                   {Data: []byte("t.html")},
		"assets/t-abc.html":        {Data: []byte("assets/t-abc.html")},
		"t.js":                     {Data: []byte("t.js")},
		"assets/t-abc.js":          {Data: []byte("assets/t-abc.js")},
		"t.mjs":                    {Data: []byte("t.mjs")},
		"assets/t-abc.mjs":         {Data: []byte("assets/t-abc.mjs")},
		"t.css":                    {Data: []byte("t.css")},
		"assets/t-abc.css":         {Data: []byte("assets/t-abc.css")},
		"t.json":                   {Data: []byte("t.json")},
		"assets/t-abc.json":        {Data: []byte("assets/t-abc.json")},
		"t.webmanifest":            {Data: []byte("t.webmanifest")},
		"assets/t-abc.webmanifest": {Data: []byte("assets/t-abc.webmanifest")},
		"t.svg":                    {Data: []byte("t.svg")},
		"assets/t-abc.svg":         {Data: []byte("assets/t-abc.svg")},
		"t.wasm":                   {Data: []byte("t.wasm")},
		"assets/t-abc.wasm":        {Data: []byte("assets/t-abc.wasm")},
		"t.png":                    {Data: []byte("t.png")},
		"assets/t-abc.png":         {Data: []byte("assets/t-abc.png")},
	}
}

// unseekableFS wraps a filesystem so that every file it opens hides its Seek
// method, the shape of an fs.FS handed in from somewhere other than embed or
// fstest.
type unseekableFS struct {
	// inner is the filesystem whose files are wrapped.
	inner fs.FS
	// closed counts the files opened through this filesystem that were closed.
	closed int
}

// Open opens name in inner and returns it with only fs.File's methods.
func (u *unseekableFS) Open(name string) (fs.File, error) {
	file, err := u.inner.Open(name)
	if err != nil {
		return nil, err
	}
	return &unseekableFile{File: file, fsys: u}, nil
}

// unseekableFile is an fs.File whose method set is exactly fs.File's: the
// embedded interface exposes Stat, Read and Close, and nothing else, so an
// assertion to io.Seeker fails even when the file underneath could seek.
type unseekableFile struct {
	// File is the opened file, embedded as the interface so that only its
	// interface methods are promoted.
	fs.File
	// fsys is the filesystem that opened the file, whose closed count Close
	// bumps.
	fsys *unseekableFS
}

// Close records the close on the owning filesystem and closes the file.
func (f *unseekableFile) Close() error {
	f.fsys.closed++
	return f.File.Close()
}

// errEntryRead is the error a file opened through failingReadFS answers every
// Read with.
var errEntryRead = errors.New("fixture: entry document read failed")

// failingReadFS wraps a filesystem so that the first opens of the entry
// document succeed but cannot be read: the shape of a disk error that strikes
// after the file was found.
type failingReadFS struct {
	// inner is the filesystem every open is passed to.
	inner fs.FS
	// failures is how many more opens of index.html hand back a file whose
	// Read fails; once it reaches zero, index.html opens as inner serves it.
	failures int
}

// Open opens name in inner and, while failures lasts, wraps index.html in a
// file whose Read fails.
func (f *failingReadFS) Open(name string) (fs.File, error) {
	file, err := f.inner.Open(name)
	if err != nil {
		return nil, err
	}
	if name != "index.html" || f.failures == 0 {
		return file, nil
	}
	f.failures--
	return failingReadFile{File: file}, nil
}

// failingReadFile is an fs.File whose Stat and Close are the opened file's and
// whose Read always fails with errEntryRead.
type failingReadFile struct {
	// File is the opened file, whose Stat and Close are promoted.
	fs.File
}

// Read fails without reading anything.
func (failingReadFile) Read([]byte) (int, error) {
	return 0, errEntryRead
}

// recordingFallback is the notFound handler every Handler scenario passes. It
// answers 404 with fallbackBody and records that it ran.
type recordingFallback struct {
	// called reports whether ServeHTTP has run.
	called bool
}

// ServeHTTP records the call and answers 404 with fallbackBody.
func (f *recordingFallback) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	f.called = true
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, fallbackBody)
}

// serve sends r through a Handler over the fixture and returns the recorded
// response together with the fallback that handler was given.
func serve(t *testing.T, r *http.Request) (*httptest.ResponseRecorder, *recordingFallback) {
	t.Helper()

	fallback := &recordingFallback{}
	rec := httptest.NewRecorder()
	Handler(fixture(), fallback).ServeHTTP(rec, r)
	return rec, fallback
}

// wantETag is the strong ETag the fixture's entry document must carry: the
// lowercase hex SHA-256 of indexHTML, quoted, with no W/ prefix. It is computed
// here from the constant, not read from production code, so a change to how
// the tag is derived fails these tests.
func wantETag() string {
	sum := sha256.Sum256([]byte(indexHTML))
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// TestHandler checks what Handler serves from a bundle and what it hands on.
// See the file header for the scenario list.
func TestHandler(t *testing.T) {
	t.Parallel()

	t.Run("the bundle's files are served with the headers their names call for", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name      string
			target    string
			wantType  string
			wantCache string
			wantBody  string
		}{
			{
				name:      "the root serves the entry document",
				target:    "/",
				wantType:  "text/html; charset=utf-8",
				wantCache: noCache,
				wantBody:  indexHTML,
			},
			{
				// http.FileServer would answer this with a redirect to "./", which
				// costs a round trip and is not what a link to it asked for.
				name:      "the entry document by name is served, not redirected",
				target:    "/index.html",
				wantType:  "text/html; charset=utf-8",
				wantCache: noCache,
				wantBody:  indexHTML,
			},
			{
				name:      "a hashed script is immutable",
				target:    "/assets/index-abc.js",
				wantType:  "text/javascript; charset=utf-8",
				wantCache: immutable,
				wantBody:  assetJS,
			},
			{
				name:      "a hashed stylesheet is immutable",
				target:    "/assets/style-x.css",
				wantType:  "text/css; charset=utf-8",
				wantCache: immutable,
				wantBody:  assetCSS,
			},
			{
				// A leading underscore is not a dotfile, and Vite emits files named
				// this way, so refusing them would break the page.
				name:      "an underscore-prefixed chunk outside assets is served and revalidated",
				target:    "/_chunk.js",
				wantType:  "text/javascript; charset=utf-8",
				wantCache: noCache,
				wantBody:  chunkJS,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Content-Type, Cache-Control,
				// X-Content-Type-Options, Location, the body, and whether the
				// fallback ran.
				t.Parallel()

				rec, fallback := serve(t, httptest.NewRequest(http.MethodGet, tc.target, nil))

				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s = %d, want %d (body: %q)", tc.target, rec.Code, http.StatusOK, rec.Body)
				}
				if fallback.called {
					t.Errorf("GET %s ran the fallback, want the bundle to answer it", tc.target)
				}
				if got := rec.Header().Get("Location"); got != "" {
					t.Errorf("GET %s carries Location %q, want no redirect", tc.target, got)
				}
				if got := rec.Header().Get("Content-Type"); got != tc.wantType {
					t.Errorf("GET %s: Content-Type = %q, want %q", tc.target, got, tc.wantType)
				}
				if got := rec.Header().Get("Cache-Control"); got != tc.wantCache {
					t.Errorf("GET %s: Cache-Control = %q, want %q", tc.target, got, tc.wantCache)
				}
				if got, want := rec.Header().Get("X-Content-Type-Options"), "nosniff"; got != want {
					t.Errorf("GET %s: X-Content-Type-Options = %q, want %q", tc.target, got, want)
				}
				if got := rec.Body.String(); got != tc.wantBody {
					t.Errorf("GET %s: body = %q, want %q", tc.target, got, tc.wantBody)
				}
			})
		}
	})

	t.Run("every request the bundle cannot answer goes to the fallback", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// target is the request target httptest.NewRequest parses.
			target string
			// rawPath, when set, replaces r.URL.Path after parsing, for a path no
			// request line could carry past the parser.
			rawPath string
		}{
			{name: "a missing file at the root", target: "/nope.js"},
			{name: "a missing file under assets", target: "/assets/missing.js"},
			{name: "a directory without a trailing slash", target: "/assets"},
			{name: "a directory with a trailing slash", target: "/assets/"},
			{name: "a nested directory", target: "/assets/sub/"},
			{name: "a dotfile at the root that the bundle holds", target: "/.gitkeep"},
			{name: "a dotfile under assets that the bundle holds", target: "/assets/.hidden"},
			{name: "a path climbing out of the root", target: "/", rawPath: "/../index.html"},
			{name: "a path carrying a NUL byte", target: "/", rawPath: "/index.html\x00"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the body, and whether the
				// fallback ran.
				t.Parallel()

				r := httptest.NewRequest(http.MethodGet, tc.target, nil)
				path := tc.target
				if tc.rawPath != "" {
					r.URL.Path = tc.rawPath
					path = strconv.Quote(tc.rawPath)
				}
				rec, fallback := serve(t, r)

				if !fallback.called {
					t.Errorf("GET %s did not run the fallback (status %d, body %q)", path, rec.Code, rec.Body)
				}
				if rec.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want the fallback's %d", path, rec.Code, http.StatusNotFound)
				}
				if got := rec.Body.String(); got != fallbackBody {
					t.Errorf("GET %s: body = %q, want the fallback's %q", path, got, fallbackBody)
				}
			})
		}
	})

	t.Run("HEAD answers the headers of GET and no body", func(t *testing.T) {
		// Attributes checked: the status code, Content-Length, and the body
		// length.
		t.Parallel()

		rec, _ := serve(t, httptest.NewRequest(http.MethodHead, "/", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("HEAD / = %d, want %d", rec.Code, http.StatusOK)
		}
		if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(indexHTML)); got != want {
			t.Errorf("HEAD /: Content-Length = %q, want %q", got, want)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("HEAD /: body = %q, want none", rec.Body)
		}
	})

	t.Run("a range request on an asset gets the range", func(t *testing.T) {
		// Attributes checked: the status code, Content-Range and the body.
		t.Parallel()

		r := httptest.NewRequest(http.MethodGet, "/assets/index-abc.js", nil)
		r.Header.Set("Range", "bytes=0-3")
		rec, _ := serve(t, r)

		if rec.Code != http.StatusPartialContent {
			t.Fatalf("GET /assets/index-abc.js with Range bytes=0-3 = %d, want %d", rec.Code, http.StatusPartialContent)
		}
		if got, want := rec.Header().Get("Content-Range"), "bytes 0-3/"+strconv.Itoa(len(assetJS)); got != want {
			t.Errorf("Content-Range = %q, want %q", got, want)
		}
		if got, want := rec.Body.String(), assetJS[:4]; got != want {
			t.Errorf("body = %q, want %q", got, want)
		}
	})

	t.Run("each pinned extension is served with the table's type, any other with the standard library's", func(t *testing.T) {
		t.Parallel()

		// pngType is what the standard library answers for an extension the
		// pinned table leaves out; asked here, not hard-coded, because the claim
		// is that Handler defers to it, whatever it says on this host.
		pngType := mime.TypeByExtension(".png")
		if pngType == "" {
			t.Fatal(`mime.TypeByExtension(".png") is empty, so the .png rows could not tell deferral from sniffing`)
		}

		tests := []struct {
			name     string
			target   string
			wantType string
		}{
			{name: ".html at the root", target: "/t.html", wantType: "text/html; charset=utf-8"},
			{name: ".html under assets", target: "/assets/t-abc.html", wantType: "text/html; charset=utf-8"},
			{name: ".js at the root", target: "/t.js", wantType: "text/javascript; charset=utf-8"},
			{name: ".js under assets", target: "/assets/t-abc.js", wantType: "text/javascript; charset=utf-8"},
			{name: ".mjs at the root", target: "/t.mjs", wantType: "text/javascript; charset=utf-8"},
			{name: ".mjs under assets", target: "/assets/t-abc.mjs", wantType: "text/javascript; charset=utf-8"},
			{name: ".css at the root", target: "/t.css", wantType: "text/css; charset=utf-8"},
			{name: ".css under assets", target: "/assets/t-abc.css", wantType: "text/css; charset=utf-8"},
			{name: ".json at the root", target: "/t.json", wantType: "application/json"},
			{name: ".json under assets", target: "/assets/t-abc.json", wantType: "application/json"},
			{name: ".webmanifest at the root", target: "/t.webmanifest", wantType: "application/manifest+json"},
			{name: ".webmanifest under assets", target: "/assets/t-abc.webmanifest", wantType: "application/manifest+json"},
			{name: ".svg at the root", target: "/t.svg", wantType: "image/svg+xml"},
			{name: ".svg under assets", target: "/assets/t-abc.svg", wantType: "image/svg+xml"},
			{name: ".wasm at the root", target: "/t.wasm", wantType: "application/wasm"},
			{name: ".wasm under assets", target: "/assets/t-abc.wasm", wantType: "application/wasm"},
			{name: ".png, outside the table, at the root", target: "/t.png", wantType: pngType},
			{name: ".png, outside the table, under assets", target: "/assets/t-abc.png", wantType: pngType},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, Content-Type, the body, and
				// whether the fallback ran.
				t.Parallel()

				rec, fallback := serve(t, httptest.NewRequest(http.MethodGet, tc.target, nil))

				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s = %d, want %d (body: %q)", tc.target, rec.Code, http.StatusOK, rec.Body)
				}
				if fallback.called {
					t.Errorf("GET %s ran the fallback, want the bundle to answer it", tc.target)
				}
				if got := rec.Header().Get("Content-Type"); got != tc.wantType {
					t.Errorf("GET %s: Content-Type = %q, want %q", tc.target, got, tc.wantType)
				}
				if got, want := rec.Body.String(), tc.target[1:]; got != want {
					t.Errorf("GET %s: body = %q, want %q", tc.target, got, want)
				}
			})
		}
	})

	t.Run("only the entry document carries a strong ETag of its contents", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			method string
			target string
			// wantETag is the ETag header the response must carry; empty means
			// none.
			wantETag string
		}{
			{name: "GET / carries the entry document's tag", method: http.MethodGet, target: "/", wantETag: wantETag()},
			{name: "GET /index.html carries the same tag", method: http.MethodGet, target: "/index.html", wantETag: wantETag()},
			{name: "HEAD / carries the same tag", method: http.MethodHead, target: "/", wantETag: wantETag()},
			{name: "a hashed asset carries none", method: http.MethodGet, target: "/assets/index-abc.js"},
			{name: "an underscore-prefixed chunk carries none", method: http.MethodGet, target: "/_chunk.js"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code and the ETag header.
				t.Parallel()

				rec, _ := serve(t, httptest.NewRequest(tc.method, tc.target, nil))

				if rec.Code != http.StatusOK {
					t.Fatalf("%s %s = %d, want %d", tc.method, tc.target, rec.Code, http.StatusOK)
				}
				if got := rec.Header().Get("ETag"); got != tc.wantETag {
					t.Errorf("%s %s: ETag = %q, want %q", tc.method, tc.target, got, tc.wantETag)
				}
			})
		}
	})

	t.Run("a matching If-None-Match on the entry document is answered 304", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			target string
		}{
			{name: "at the root", target: "/"},
			{name: "by name", target: "/index.html"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the body, and whether the
				// fallback ran.
				t.Parallel()

				r := httptest.NewRequest(http.MethodGet, tc.target, nil)
				r.Header.Set("If-None-Match", wantETag())
				rec, fallback := serve(t, r)

				if rec.Code != http.StatusNotModified {
					t.Fatalf("GET %s with If-None-Match %s = %d, want %d (body: %q)",
						tc.target, wantETag(), rec.Code, http.StatusNotModified, rec.Body)
				}
				if rec.Body.Len() != 0 {
					t.Errorf("GET %s with a matching If-None-Match: body = %q, want none", tc.target, rec.Body)
				}
				if fallback.called {
					t.Errorf("GET %s with a matching If-None-Match ran the fallback", tc.target)
				}
			})
		}
	})

	t.Run("a non-matching If-None-Match on the entry document gets the full document", func(t *testing.T) {
		// Attributes checked: the status code and the body.
		t.Parallel()

		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("If-None-Match", `"other"`)
		rec, _ := serve(t, r)

		if rec.Code != http.StatusOK {
			t.Fatalf(`GET / with If-None-Match "other" = %d, want %d`, rec.Code, http.StatusOK)
		}
		if got := rec.Body.String(); got != indexHTML {
			t.Errorf(`GET / with If-None-Match "other": body = %q, want %q`, got, indexHTML)
		}
	})

	t.Run("an entry document that could not be hashed is served without an ETag", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// ifNoneMatch, when set, is sent as If-None-Match: the tag the
			// document would carry had it been hashed.
			ifNoneMatch string
		}{
			{name: "a plain GET gets the document and no tag"},
			{name: "the tag it would have had does not earn a 304", ifNoneMatch: wantETag()},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the body, whether the
				// fallback ran, and whether any ETag header is present.
				t.Parallel()

				// Only the read Handler hashes at construction fails; the
				// request's own open reads normally, so the document can still
				// be served.
				ui := &failingReadFS{inner: fixture(), failures: 1}
				fallback := &recordingFallback{}
				handler := Handler(ui, fallback)
				if ui.failures != 0 {
					t.Fatalf("Handler did not open index.html to hash it (%d failing opens left)", ui.failures)
				}

				r := httptest.NewRequest(http.MethodGet, "/", nil)
				if tc.ifNoneMatch != "" {
					r.Header.Set("If-None-Match", tc.ifNoneMatch)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, r)

				if rec.Code != http.StatusOK {
					t.Fatalf("GET / after a failed hash = %d, want %d (body: %q)", rec.Code, http.StatusOK, rec.Body)
				}
				if fallback.called {
					t.Error("GET / after a failed hash ran the fallback, want the bundle to answer it")
				}
				if got := rec.Body.String(); got != indexHTML {
					t.Errorf("GET / after a failed hash: body = %q, want %q", got, indexHTML)
				}
				// Values rather than Get, so an ETag header set to "" counts too.
				if got := rec.Header().Values("ETag"); len(got) != 0 {
					t.Errorf("GET / after a failed hash: ETag = %q, want no ETag header", got)
				}
			})
		}
	})

	t.Run("a file that cannot seek goes to the fallback", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			target string
			// file is the bundle name target resolves to.
			file string
		}{
			{name: "the entry document", target: "/", file: "index.html"},
			{name: "a hashed asset", target: "/assets/index-abc.js", file: "assets/index-abc.js"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, the body, whether the
				// fallback ran, and how many opened files were closed.
				t.Parallel()

				ui := &unseekableFS{inner: fixture()}

				// The wrapped file is regular and readable, so seekability is the
				// only thing Handler can be refusing it for.
				probe, err := ui.Open(tc.file)
				if err != nil {
					t.Fatalf("opening %s through the wrapper: %v", tc.file, err)
				}
				info, err := probe.Stat()
				if err != nil || !info.Mode().IsRegular() {
					t.Fatalf("%s through the wrapper: Stat() = %v, %v, want a regular file", tc.file, info, err)
				}
				if _, ok := probe.(io.Seeker); ok {
					t.Fatalf("%s through the wrapper implements io.Seeker, want it hidden", tc.file)
				}
				_ = probe.Close()

				fallback := &recordingFallback{}
				handler := Handler(ui, fallback)
				// Reset after construction: Handler opens and closes the entry once
				// to hash it, and only the request's own file is counted here.
				ui.closed = 0
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))

				if !fallback.called {
					t.Errorf("GET %s over an unseekable file did not run the fallback (status %d, body %q)",
						tc.target, rec.Code, rec.Body)
				}
				if rec.Code != http.StatusNotFound {
					t.Errorf("GET %s = %d, want the fallback's %d", tc.target, rec.Code, http.StatusNotFound)
				}
				if got := rec.Body.String(); got != fallbackBody {
					t.Errorf("GET %s: body = %q, want the fallback's %q", tc.target, got, fallbackBody)
				}
				if ui.closed != 1 {
					t.Errorf("GET %s closed %d opened files, want 1 — a refused file must not leak", tc.target, ui.closed)
				}
			})
		}
	})

	t.Run("every response the bundle answers carries the security headers", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			method string
			target string
			// ifNoneMatch, when set, is sent as If-None-Match.
			ifNoneMatch string
			wantStatus  int
		}{
			{name: "GET /", method: http.MethodGet, target: "/", wantStatus: http.StatusOK},
			{name: "GET /index.html", method: http.MethodGet, target: "/index.html", wantStatus: http.StatusOK},
			{name: "a hashed asset", method: http.MethodGet, target: "/assets/index-abc.js", wantStatus: http.StatusOK},
			{name: "HEAD /", method: http.MethodHead, target: "/", wantStatus: http.StatusOK},
			{
				name:        "a 304 revalidation of /",
				method:      http.MethodGet,
				target:      "/",
				ifNoneMatch: wantETag(),
				wantStatus:  http.StatusNotModified,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status code, whether the fallback ran,
				// and Content-Security-Policy, X-Frame-Options and
				// Referrer-Policy each holding exactly its pinned value.
				t.Parallel()

				r := httptest.NewRequest(tc.method, tc.target, nil)
				if tc.ifNoneMatch != "" {
					r.Header.Set("If-None-Match", tc.ifNoneMatch)
				}
				rec, fallback := serve(t, r)

				if rec.Code != tc.wantStatus {
					t.Fatalf("%s %s = %d, want %d", tc.method, tc.target, rec.Code, tc.wantStatus)
				}
				if fallback.called {
					t.Errorf("%s %s ran the fallback, want the bundle to answer it", tc.method, tc.target)
				}
				for _, header := range securityHeaders {
					// Values rather than Get, so a duplicated header fails too.
					if got := rec.Header().Values(header.name); len(got) != 1 || got[0] != header.want {
						t.Errorf("%s %s: %s = %q, want exactly [%q]", tc.method, tc.target, header.name, got, header.want)
					}
				}
			})
		}
	})

	t.Run("the framing policy lets the same origin frame the client", func(t *testing.T) {
		// Attributes checked: X-Frame-Options is not DENY, and the
		// Content-Security-Policy's frame-ancestors directive is exactly 'self'.
		t.Parallel()

		rec, _ := serve(t, httptest.NewRequest(http.MethodGet, "/", nil))

		// The Home Assistant Ingress panel frames the client from the same
		// origin; DENY or frame-ancestors 'none' would leave it blank.
		if got := rec.Header().Get("X-Frame-Options"); strings.EqualFold(got, "DENY") {
			t.Errorf("GET /: X-Frame-Options = %q, want a value that allows the same origin", got)
		}
		policy := rec.Header().Get("Content-Security-Policy")
		got, ok := cspDirectives(policy)["frame-ancestors"]
		if !ok {
			t.Fatalf("GET /: Content-Security-Policy %q has no frame-ancestors directive", policy)
		}
		if want := []string{"'self'"}; !slices.Equal(got, want) {
			t.Errorf("GET /: frame-ancestors = %q, want exactly %q", got, want)
		}
	})

	t.Run("the CSP admits blob: media and data: and blob: images", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name      string
			directive string
			source    string
		}{
			// Subtitle tracks are handed to the video element as blob: URLs
			// (ADR 0025).
			{name: "media-src holds blob:", directive: "media-src", source: "blob:"},
			{name: "img-src holds data:", directive: "img-src", source: "data:"},
			{name: "img-src holds blob:", directive: "img-src", source: "blob:"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the Content-Security-Policy directive's
				// source list.
				t.Parallel()

				rec, _ := serve(t, httptest.NewRequest(http.MethodGet, "/", nil))

				policy := rec.Header().Get("Content-Security-Policy")
				sources, ok := cspDirectives(policy)[tc.directive]
				if !ok {
					t.Fatalf("GET /: Content-Security-Policy %q has no %s directive", policy, tc.directive)
				}
				if !slices.Contains(sources, tc.source) {
					t.Errorf("GET /: %s = %q, want it to hold %q", tc.directive, sources, tc.source)
				}
			})
		}
	})

	t.Run("a request the fallback answers carries none of the security headers", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			target string
		}{
			{name: "a missing file", target: "/nope.js"},
			{name: "a dotfile the bundle holds", target: "/.gitkeep"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: whether the fallback ran, and whether
				// Content-Security-Policy, X-Frame-Options or Referrer-Policy is
				// present at all.
				t.Parallel()

				rec, fallback := serve(t, httptest.NewRequest(http.MethodGet, tc.target, nil))

				if !fallback.called {
					t.Fatalf("GET %s did not run the fallback (status %d, body %q)", tc.target, rec.Code, rec.Body)
				}
				for _, header := range securityHeaders {
					// Values rather than Get, so a header set to "" counts too.
					if got := rec.Header().Values(header.name); len(got) != 0 {
						t.Errorf("GET %s: %s = %q, want the header left to the fallback", tc.target, header.name, got)
					}
				}
			})
		}
	})
}

// TestBundle checks when bundle treats a filesystem as holding a bundle. See
// the file header, scenario 9.
func TestBundle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		fsys fs.FS
		// wantIndex is what index.html must read back through the result. Empty
		// means the result must be nil.
		wantIndex string
	}{
		{
			// The tree a checkout without a web build compiles: dist exists only
			// so that go:embed has something to embed.
			name: "a dist directory holding only .gitkeep is no bundle",
			fsys: fstest.MapFS{"dist/.gitkeep": {}},
		},
		{
			name: "a filesystem with no dist directory is no bundle",
			fsys: fstest.MapFS{"index.html": {Data: []byte(indexHTML)}},
		},
		{
			name: "a dist directory holding index.html is rooted at dist",
			fsys: fstest.MapFS{
				"dist/.gitkeep":   {},
				"dist/index.html": {Data: []byte(indexHTML)},
			},
			wantIndex: indexHTML,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: whether the result is nil, and the bytes
			// index.html reads back through it.
			t.Parallel()

			got := bundle(tc.fsys)
			if tc.wantIndex == "" {
				if got != nil {
					t.Errorf("bundle() = %v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("bundle() = nil, want a filesystem rooted at dist")
			}
			data, err := fs.ReadFile(got, "index.html")
			if err != nil {
				t.Fatalf("reading index.html through bundle(): %v", err)
			}
			if string(data) != tc.wantIndex {
				t.Errorf("index.html through bundle() = %q, want %q", data, tc.wantIndex)
			}
		})
	}
}

// TestEntryETag checks the tag entryETag derives from a bundle's entry
// document. See the file header, scenario 13.
func TestEntryETag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		ui   fs.FS
		want string
	}{
		{name: "a nil filesystem has no tag", ui: nil, want: ""},
		{
			name: "a filesystem without index.html has no tag",
			ui:   fstest.MapFS{"assets/index-abc.js": {Data: []byte(assetJS)}},
			want: "",
		},
		{
			// Open succeeds, so only the io.Copy into the hash can be what fails.
			name: "an index.html that opens but cannot be read has no tag",
			ui:   &failingReadFS{inner: fixture(), failures: 1},
			want: "",
		},
		{name: "the fixture's tag is the quoted hex SHA-256 of its index.html", ui: fixture(), want: wantETag()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the string entryETag returns.
			t.Parallel()

			if got := entryETag(tc.ui); got != tc.want {
				t.Errorf("entryETag() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFS checks that the embedded bundle is either absent or usable. See the
// file header, scenario 10.
func TestFS(t *testing.T) {
	// Attributes checked: whether FS returns nil, and that index.html reads
	// through what it returns otherwise.
	t.Parallel()

	ui := FS()
	if ui == nil {
		return
	}
	if _, err := fs.ReadFile(ui, "index.html"); err != nil {
		t.Errorf("FS() returned a bundle whose index.html cannot be read: %v", err)
	}
}
