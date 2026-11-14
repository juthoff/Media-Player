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
//
// The content types in scenario 7 are pinned as literals rather than read back
// from the production table, so a changed entry fails here instead of being
// mirrored silently. Only the .png row asks mime.TypeByExtension, because the
// claim it checks is that an extension outside the table is left to the
// standard library.
//
// Out of scope:
//   - Which paths reach this handler. internal/api decides that, and its
//     webui_test.go asserts that no API route, the health probe or the stream
//     route ever falls through to the bundle.
package webui

import (
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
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
)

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
				ui.closed = 0

				fallback := &recordingFallback{}
				rec := httptest.NewRecorder()
				Handler(ui, fallback).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))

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
