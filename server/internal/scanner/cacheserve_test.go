// Tests for the one fact internal/scanner and internal/api have to agree on
// without either asking the other: the name a cached file is stored under. A
// scan mints an id, writes the file and stores the id on a row; a request
// hands the id back and the handler opens a file. A layout that moved on one
// side alone would cost every thumbnail a 404, or leave the sweep deleting
// files the routes still serve (#1482).
//
// Placement note: package scanner_test, and nowhere else would do. The test
// needs a real scan — the fake ffprobe and ffmpeg of scanner_test.go,
// thumbnail_test.go and webvtt_test.go — and the real handler, and the import
// graph has one direction for that: internal/api imports internal/scanner, so
// this package's external tests may import internal/api while nothing in
// internal/api's own tests can reach these unexported fixtures. Both sides run
// as shipped: the ids come from library.ImageID and library.SubtitleID through
// the scan, the files are written by the scan's own passes, and the bytes come
// back through api.Server.Handler with its whole middleware chain.
//
// Scenarios:
//  1. the frame a scan cached is served by getImage under the image id the
//     scan stored — checks: the status, the body against the frame the fake
//     ffmpeg printed, the ETag against the quoted id, and that the cache holds
//     exactly one entry, that its name begins with the id, and that its bytes
//     are the body
//  2. every subtitle a scan cached is served by getSubtitle under the name the
//     scan stored — checks, for the embedded track and both sidecars: the
//     status, the ETag against the quoted name, and that the body is the bytes
//     of the one cache entry whose name begins with that name; and that the
//     cache holds exactly one entry per name
//
// Out of scope:
//   - What either route refuses, which internal/api's image_test.go and
//     subtitle_test.go cover against staged directories.
//   - What a scan caches and when, which thumbnail_test.go and webvtt_test.go
//     cover; this file asserts only that what was cached is what is served.
package scanner_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/auth"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// cacheServeAddr is the address the test's device pairs from and the host its
// requests name. An IP address, so the host check answers it without an
// allowed-hosts entry.
const cacheServeAddr = "192.0.2.1"

// servedCaches is a real api handler over the index and the two cache
// directories a scan filled, with the token of a device paired into it.
type servedCaches struct {
	// handler is api.Server.Handler, middleware chain included.
	handler http.Handler
	// deviceToken is the bearer token getSubtitle is asked with.
	deviceToken string
}

// serveCaches builds the real handler over db, thumbnailDir and subtitleDir,
// configured with the one library root, and pairs a device into it.
//
// The streamer and the authenticator are the real ones because api.New requires
// both; neither is what this file is about. scan stands in as the handler's
// scanner, which only the admin scan routes would ask.
func serveCaches(t *testing.T, db *storage.DB, scan *scanner.Scanner, root library.Library,
	thumbnailDir, subtitleDir string) servedCaches {
	t.Helper()

	stream, err := streaming.New(streaming.Options{
		DB:         db,
		Logger:     storagetest.DiscardLogger(),
		SigningKey: []byte("a signing key long enough for the streamer to accept"),
		Roots:      []string{root.Path},
	})
	if err != nil {
		t.Fatalf("streaming.New() = %v, want a streamer", err)
	}
	credentials, err := auth.New(auth.Options{
		DB:         db,
		Logger:     storagetest.DiscardLogger(),
		AdminToken: "an admin token long enough for the authenticator",
	})
	if err != nil {
		t.Fatalf("auth.New() = %v, want an authenticator", err)
	}
	server, err := api.New(api.Options{
		Logger:       storagetest.DiscardLogger(),
		DB:           db,
		Scanner:      scan,
		Streamer:     stream,
		Auth:         credentials,
		ThumbnailDir: thumbnailDir,
		SubtitleDir:  subtitleDir,
		LibraryIDs:   []string{root.ID},
	})
	if err != nil {
		t.Fatalf("api.New() = %v, want a server", err)
	}

	// A real pairing, as internal/api's own harness runs one: getSubtitle sits
	// behind a device token and nothing but the flow issues one.
	ctx := t.Context()
	session, err := credentials.Start(ctx, auth.StartRequest{
		DeviceName: "Test device",
		Addr:       cacheServeAddr,
	})
	if err != nil {
		t.Fatalf("starting a pairing: %v", err)
	}
	if _, err := credentials.Approve(ctx, session.UserCode); err != nil {
		t.Fatalf("approving a pairing: %v", err)
	}
	token, _, err := credentials.Claim(ctx, auth.ClaimRequest{
		DeviceCode: session.DeviceCode,
		Addr:       cacheServeAddr,
	})
	if err != nil {
		t.Fatalf("claiming a pairing: %v", err)
	}
	return servedCaches{handler: server.Handler(), deviceToken: token}
}

// get sends a GET for path, with the device token when authorized is set.
func (s servedCaches) get(path string, authorized bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://"+cacheServeAddr+path, nil)
	if authorized {
		req.Header.Set("Authorization", "Bearer "+s.deviceToken)
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	return rec
}

// TestAScanCachesUnderTheNameTheAPIServes covers scenarios 1 and 2 of the file
// header: one scan fills both caches, and each route is asked for every id that
// scan stored.
func TestAScanCachesUnderTheNameTheAPIServes(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	_, root, probe := subtitledLibrary(t, db)
	thumbnailDir := newCacheDir(t)
	subtitleDir := newSubtitleDir(t)
	scan := scannerFrom(t, scanner.Options{
		DB:                db,
		Prober:            probe.prober(t),
		Extensions:        indexedExtensions,
		Logger:            storagetest.DiscardLogger(),
		Thumbnailer:       newFFmpeg(t).thumbnailer(t),
		ThumbnailDir:      thumbnailDir,
		SubtitleConverter: newConverterFFmpeg(t).converter(t),
		SubtitleDir:       subtitleDir,
		SubtitleIDKey:     testSubtitleIDKey,
	})
	scanCompletes(t, scan, scanner.Request{})

	film := movieNamed(t, db, root.ID, "Casablanca")
	if film.ImageID == nil {
		t.Fatalf("Movie{Casablanca}.ImageID = nil, want the id of the frame the scan cached")
	}
	subtitleNames := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4").names(t)
	if len(subtitleNames) != 3 {
		t.Fatalf("the film's rows name %v, want the embedded track and both sidecars", subtitleNames)
	}
	served := serveCaches(t, db, scan, root, thumbnailDir, subtitleDir)

	tests := []struct {
		// name is the subtest's title.
		name string
		// route is the path every id is appended to.
		route string
		// authorized says whether the route takes the device token.
		authorized bool
		// dir is the cache directory the scan wrote this route's files into.
		dir string
		// ids are the identifiers the scan stored on the film's rows.
		ids []string
		// wantBody, when set, is what every served body must equal.
		wantBody []byte
		// why says what the row buys, and goes into the failure message.
		why string
	}{
		{
			name:     "the frame a scan cached is served by getImage under the stored image id",
			route:    "/api/v1/images/",
			dir:      thumbnailDir,
			ids:      []string{*film.ImageID},
			wantBody: cannedJPEG,
			why: "the id on the title's row is the only thing a client holds, so the file the " +
				"scan wrote for it has to be the file the handler opens for it",
		},
		{
			name:       "every subtitle a scan cached is served by getSubtitle under the stored name",
			route:      "/api/v1/subtitles/",
			authorized: true,
			dir:        subtitleDir,
			ids:        subtitleNames,
			why: "a track's row carries the name its conversion minted, and the player fetches " +
				"the track by exactly that name",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: each response's status, ETag and body, and the
			// cache entry the body came from.
			t.Parallel()

			entries := cacheEntries(t, tc.dir)
			if len(entries) != len(tc.ids) {
				t.Fatalf("the cache holds %v, want one entry for each of %v: %s", entries, tc.ids, tc.why)
			}
			for _, id := range tc.ids {
				// Found by its prefix rather than by a name built here, so the
				// test restates no extension: whatever the scan appended, the
				// handler has to append the same.
				at := slices.IndexFunc(entries, func(entry string) bool { return strings.HasPrefix(entry, id) })
				if at < 0 {
					t.Fatalf("no cache entry among %v begins with the stored id %q: %s", entries, id, tc.why)
				}
				written, err := os.ReadFile(filepath.Join(tc.dir, entries[at]))
				if err != nil {
					t.Fatalf("reading the cache entry %q: %v", entries[at], err)
				}

				rec := served.get(tc.route+id, tc.authorized)

				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s%s = %d, want %d for the entry the scan wrote as %q (body: %s): %s",
						tc.route, id, rec.Code, http.StatusOK, entries[at], rec.Body, tc.why)
				}
				if got, want := rec.Header().Get("ETag"), `"`+id+`"`; got != want {
					t.Errorf("GET %s%s answered ETag %s, want %s", tc.route, id, got, want)
				}
				if !slices.Equal(rec.Body.Bytes(), written) {
					t.Errorf("GET %s%s answered %d bytes, want the %d the scan wrote to %q: %s",
						tc.route, id, rec.Body.Len(), len(written), entries[at], tc.why)
				}
				if tc.wantBody != nil && !slices.Equal(rec.Body.Bytes(), tc.wantBody) {
					t.Errorf("GET %s%s answered %d bytes, want the %d the fake ffmpeg printed",
						tc.route, id, rec.Body.Len(), len(tc.wantBody))
				}
			}
		})
	}
}
