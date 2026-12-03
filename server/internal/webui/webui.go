// Package webui carries the built web client inside the server binary and
// serves its files.
//
// The bundle is Vite's output, web/dist, which `make build-web` copies into
// this package's dist directory. The copy is not incidental: go:embed cannot
// reach outside the directory of the package that declares it, so the files
// have to be here before the compiler can see them. That is what makes the
// add-on one artifact, server and UI together.
//
// dist is never empty. It holds a tracked, empty .gitkeep, so a fresh clone, a
// `go vet` and CI's `make test` all compile without a web build having run. A
// binary built that way embeds no index.html, and FS reports it as no bundle at
// all rather than as a bundle with nothing in it.
//
// The directive is `all:dist` rather than `dist` for two reasons. Without the
// prefix, a directory holding only a dotfile matches nothing and fails to
// compile; and files whose names start with "." or "_" are silently left out,
// which would drop any chunk Rollup names with a leading underscore.
//
// Handler serves exactly the files the bundle holds and nothing else: there is
// no fallback to index.html for an unknown path, because the client routes on
// the URL fragment (#/play/…), which a browser never sends. Every deep link is
// therefore a request for "/". Which paths may reach Handler at all is decided
// by internal/api, which owns the routing table.
//
// Every file Handler serves carries a Content-Security-Policy, X-Frame-Options
// and Referrer-Policy (#721): the client holds a device token in localStorage,
// so script injection and framing by a foreign site are what the headers close.
package webui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// embedded is the dist directory as it was when the binary was compiled.
//
//go:embed all:dist
var embedded embed.FS

// entry is the document a request for the root is answered with.
const entry = "index.html"

// assetsDir is where Vite writes the files whose names carry a content hash:
// its default build.assetsDir, which web/vite.config.ts does not override.
// A file under it can be cached for good, because a changed file gets a new
// name.
const assetsDir = "assets/"

// cacheImmutable is the Cache-Control a content-hashed asset is served with.
const cacheImmutable = "public, max-age=31536000, immutable"

// cacheRevalidate is the Cache-Control every other file is served with. no-cache
// does not forbid caching; it makes the browser ask before reusing a copy, so a
// new build's index.html, which names the new assets, is picked up on the next
// load.
const cacheRevalidate = "no-cache"

// contentSecurityPolicy is the Content-Security-Policy every file of the bundle
// is served with (#721). The device token lives in localStorage (ADR 0026), so
// any script injected into the page could read it; the policy admits only the
// client's own origin. 'self' covers the API and the stream route, which share
// it. blob: in media-src admits the subtitle tracks the player builds from
// fetched text (ADR 0025), and img-src admits data: and blob: images. React's
// style props go through the CSSOM, which style-src does not block, so no
// 'unsafe-inline' is needed; an inline <style> element or style="" attribute in
// the HTML shell, or a CSS-in-JS library that injects <style> tags, would be
// blocked. frame-ancestors 'self' rather than 'none': under
// Home Assistant Ingress the panel that frames the client shares its origin,
// and on the direct port a foreign site still cannot frame it, with no
// per-request Ingress detection (which ADR 0029 rejected).
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; worker-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

// frameOptions is the X-Frame-Options every file is served with: the
// same-origin framing rule of contentSecurityPolicy's frame-ancestors, for a
// browser that predates it.
const frameOptions = "SAMEORIGIN"

// referrerPolicy is the Referrer-Policy every file is served with. Nothing the
// client requests or links to needs to know which page asked, so no URL of the
// client, with whatever its fragment or a future query carries, leaves in a
// Referer header.
const referrerPolicy = "no-referrer"

// contentTypes pins the Content-Type of the extensions a browser enforces under
// nosniff, keyed by path.Ext. mime.TypeByExtension is not used for them: on
// Linux, Go merges /etc/mime.types and the like over its built-in table, so the
// answer for .js can be application/javascript or whatever the host's file says,
// and the same binary would serve different types on different machines.
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
	".wasm":        "application/wasm",
}

// FS returns the embedded bundle rooted at its index.html, or nil when the
// binary was built without one.
func FS() fs.FS {
	return bundle(embedded)
}

// bundle roots fsys at its dist directory, or returns nil when that directory
// holds no index.html — the placeholder-only tree a build without the web
// client embeds.
func bundle(fsys fs.FS) fs.FS {
	sub, err := fs.Sub(fsys, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, entry); err != nil {
		return nil
	}
	return sub
}

// Handler serves the files of ui, and hands every request it does not answer
// to notFound: a name the bundle does not hold, a directory, a dotfile and a
// name that is not a valid fs path all go there, so the caller decides what a
// miss looks like.
//
// It does not check the method; the caller routes only GET and HEAD here.
// http.ServeContent writes the body, which is what answers HEAD, a Range
// request and a conditional one. Content-Type comes from contentTypes for the
// extensions a bundle is made of, and from the standard library's table for any
// other.
//
// The entry document also carries a strong ETag of its contents, hashed once
// here rather than per request, so a revalidation that no-cache forces is
// answered 304 instead of resending the body. Only the entry gets one: it is
// the document every load revalidates, while a hashed asset under assetsDir is
// never revalidated and the few other root files are left to a full response.
// The tag is fixed for the handler's lifetime, so ui must not change under it.
// The embedded bundle that FS returns cannot.
//
// http.FileServerFS is deliberately not used: it lists directories, redirects
// /index.html to ./, and answers a miss in plain text of its own.
func Handler(ui fs.FS, notFound http.Handler) http.Handler {
	etag := entryETag(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = entry
		}
		file, ok := open(ui, name)
		if !ok {
			notFound.ServeHTTP(w, r)
			return
		}
		defer file.Close()

		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		// After open, so a miss answered by notFound carries none of these, and
		// before ServeContent, so a 304 keeps them too.
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Frame-Options", frameOptions)
		header.Set("Referrer-Policy", referrerPolicy)
		// Any other extension is left unset on purpose: ServeContent fills in a
		// Content-Type only when none has been set, so it must come first.
		if contentType, ok := contentTypes[path.Ext(name)]; ok {
			header.Set("Content-Type", contentType)
		}
		if strings.HasPrefix(name, assetsDir) {
			header.Set("Cache-Control", cacheImmutable)
		} else {
			header.Set("Cache-Control", cacheRevalidate)
		}
		// Set before ServeContent, which answers If-None-Match from this header.
		if name == entry && etag != "" {
			header.Set("ETag", etag)
		}
		// A zero modification time: embedded files carry none, and ServeContent
		// then sends no Last-Modified rather than a meaningless one.
		http.ServeContent(w, r, name, time.Time{}, file)
	})
}

// entryETag returns the strong ETag of ui's entry document: the quoted hex
// SHA-256 of its bytes. It returns "" when ui is nil or the entry cannot be
// read, and Handler then sends no ETag at all. The file is streamed into the
// hash rather than read whole.
func entryETag(ui fs.FS) string {
	if ui == nil {
		return ""
	}
	file, err := ui.Open(entry)
	if err != nil {
		return ""
	}
	// The close error is dropped: the file was only read, and a failed read is
	// already reported by io.Copy.
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return ""
	}
	return `"` + hex.EncodeToString(hash.Sum(nil)) + `"`
}

// open returns the regular file name names in ui, and false for anything
// Handler must not serve.
//
// A dotfile is refused by any segment, not only the last, so the placeholder
// .gitkeep and anything under a hidden directory stay out of reach. A file that
// cannot seek is refused too: ServeContent needs one, and both embed.FS and
// fstest.MapFS provide it, so the check only guards a filesystem handed in from
// elsewhere. The file comes back as the io.ReadSeekCloser ServeContent and the
// caller's Close need, so no later assertion can fail.
func open(ui fs.FS, name string) (io.ReadSeekCloser, bool) {
	if !fs.ValidPath(name) || hidden(name) {
		return nil, false
	}
	file, err := ui.Open(name)
	if err != nil {
		return nil, false
	}
	info, err := file.Stat()
	seeker, seekable := file.(io.ReadSeekCloser)
	if err != nil || !info.Mode().IsRegular() || !seekable {
		// The close error is dropped: nothing was read, and the request is
		// answered as a miss either way.
		_ = file.Close()
		return nil, false
	}
	return seeker, true
}

// hidden reports whether any segment of name starts with a dot.
func hidden(name string) bool {
	for segment := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}
