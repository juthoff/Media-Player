// Tests for the shape GetImage and GetSubtitle hold an id to before it names a
// file: exactly what library.ImageID and library.SubtitleID mint, and nothing
// else.
//
// Placement note: package api rather than api_test, and driven through the two
// handler methods rather than through a request, because two of the rows cannot
// arrive over HTTP at all. An empty id never matches the route, and net/http
// cleans a literal dot segment out of a path before any handler sees it; the
// handlers still take a plain string, so both are reachable by calling them,
// and both name a file the cache directory could hold. image_test.go's
// scenario 6 and subtitle_test.go's scenario 8 cover the spellings a request
// can carry, percent-escapes included, through the whole middleware chain.
//
// Every refused row has a file planted where the id would resolve were it
// joined into a path unchecked, so a 404 is seen to come from the shape check
// and not from an empty directory.
//
// Scenarios, each for both caches:
//  1. the id the minter produced is served — checks: the status is 200 and the
//     body is the cached file's bytes
//  2. an id that is not the minted shape is refused exactly as a well-formed id
//     naming nothing is — checks, for an empty id, the other cache's minted id,
//     an id one character short, one character long, upper-cased, carrying a
//     separator out of the cache, carrying a separator into a subdirectory,
//     the parent directory itself, a dot in place of its last character, and
//     the id with the cache's extension appended: the status is 404 and the
//     body is byte for byte the reference miss
//
// Out of scope:
//   - Everything past the shape check, which image_test.go and subtitle_test.go
//     cover: the owner lookup, the confinement of the open, the headers.
package api

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// mintedCacheIDs returns one image id and one subtitle id, each from its real
// minter under a fixed key, and a second id of each kind that the test caches
// nothing under.
func mintedCacheIDs(t *testing.T) (image, subtitle, unknownImage, unknownSubtitle string) {
	t.Helper()

	key := sha256.Sum256([]byte("a fixed key the id-shape scenarios mint with"))
	mintImage := func(relPath string) string {
		id, err := library.ImageID(key[:], "recipe", "lb_films", relPath, 1024, 1700000000)
		if err != nil {
			t.Fatalf("library.ImageID(%q) = %v, want an id", relPath, err)
		}
		return id
	}
	mintSubtitle := func(content string) string {
		id, err := library.SubtitleID(key[:], "recipe", []byte(content))
		if err != nil {
			t.Fatalf("library.SubtitleID(%q) = %v, want an id", content, err)
		}
		return id
	}
	return mintImage("Casablanca.mp4"), mintSubtitle("WEBVTT\n\ncached"),
		mintImage("Metropolis.mp4"), mintSubtitle("WEBVTT\n\nnever cached")
}

// TestCacheRoutesHoldAnIDToTheMintedShape covers scenarios 1 and 2 of the file
// header.
func TestCacheRoutesHoldAnIDToTheMintedShape(t *testing.T) {
	t.Parallel()

	image, subtitle, unknownImage, unknownSubtitle := mintedCacheIDs(t)

	// cached is what every staged file holds, wherever it is planted.
	const cached = "CACHED-BYTES-ONLY-A-MINTED-ID-MAY-FETCH"

	// route is one of the two operations that open a cached file by id.
	type route struct {
		// name is the operation's operationId.
		name string
		// extension is what the cache's files are named with, restated here so
		// the planted files stand where an unchecked join would look.
		extension string
		// minted is an id this cache's minter produced, whose file is staged.
		minted string
		// unknown is a second minted id whose file is not staged.
		unknown string
		// other is the other cache's minted id.
		other string
		// dir picks this cache's directory off the server.
		dir func(s *Server) string
		// serve calls the handler for id.
		serve func(s *Server, w http.ResponseWriter, r *http.Request, id string)
	}
	routes := []route{
		{
			name: "getImage", extension: ".jpg", minted: image, unknown: unknownImage, other: subtitle,
			dir: func(s *Server) string { return s.thumbnailDir },
			serve: func(s *Server, w http.ResponseWriter, r *http.Request, id string) {
				s.GetImage(w, r, gen.ImageId(id), gen.GetImageParams{})
			},
		},
		{
			name: "getSubtitle", extension: ".vtt", minted: subtitle, unknown: unknownSubtitle, other: image,
			dir: func(s *Server) string { return s.subtitleDir },
			serve: func(s *Server, w http.ResponseWriter, r *http.Request, id string) {
				s.GetSubtitle(w, r, gen.SubtitleId(id), gen.GetSubtitleParams{})
			},
		},
	}

	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			t.Parallel()

			last := len(rt.minted) - 1
			separator := len(rt.minted) - 4
			tests := []struct {
				// name is the subtest's title.
				name string
				// id is what the handler is called with.
				id string
				// planted is the path, relative to the cache directory, a file is
				// staged at: where id would resolve if it were joined unchecked.
				planted string
				// wantServed says whether the row is the accepted one.
				wantServed bool
				// why says what the row buys, and goes into the failure message.
				why string
			}{
				{
					name: "the id the minter produced is served", id: rt.minted,
					planted: rt.minted + rt.extension, wantServed: true,
					why: "the acceptance row: a check that refused what the minter emits would " +
						"serve nothing at all",
				},
				{
					name: "an empty id", id: "", planted: rt.extension,
					why: "joined unchecked it names a file called by the bare extension, which a " +
						"cache directory can hold",
				},
				{
					name: "the other cache's minted id", id: rt.other, planted: rt.other + rt.extension,
					why: "the right width and alphabet under the wrong prefix: an id of one cache is " +
						"never a file of the other",
				},
				{
					name: "one character short", id: rt.minted[:last], planted: rt.minted[:last] + rt.extension,
					why: "128 bits is 26 characters exactly, so a shorter tail is nothing the minter made",
				},
				{
					name: "one character long", id: rt.minted + "a", planted: rt.minted + "a" + rt.extension,
					why: "the contract's Id pattern runs to 64 characters and the minted shape stops at 29",
				},
				{
					name: "upper-cased", id: strings.ToUpper(rt.minted),
					planted: strings.ToUpper(rt.minted) + rt.extension,
					why: "a case-insensitive filesystem opens the lowercase file for it, and a " +
						"case-sensitive one has the planted file (#364)",
				},
				{
					name: "a separator leading out of the cache", id: "../secret",
					planted: filepath.Join("..", "secret"+rt.extension),
					why:     "the join that would leave the cache directory, onto a real file one level up",
				},
				{
					name: "a separator leading into a subdirectory",
					id:   rt.minted[:separator] + "/" + rt.minted[separator+1:],
					planted: filepath.Join(rt.minted[:separator],
						rt.minted[separator+1:]+rt.extension),
					why: "the minted length with a separator in it names a path below the cache, " +
						"which the scanner never writes",
				},
				{
					name: "the parent directory", id: "..", planted: ".." + rt.extension,
					why: "the shortest traversal there is; with the extension appended it is an " +
						"ordinary file name",
				},
				{
					name: "a dot in place of its last character", id: rt.minted[:last] + ".",
					planted: rt.minted[:last] + "." + rt.extension,
					why:     "the alphabet has no dot, which is what keeps every dot segment out",
				},
				{
					name: "the id with the cache's extension appended", id: rt.minted + rt.extension,
					planted: rt.minted + rt.extension + rt.extension,
					why:     "a caller that saw a file name must not be able to name a file by it",
				},
			}

			server, _ := testServer(t)
			// A child of the server's directory, so the row that climbs out of
			// the cache lands in a directory this test owns alone.
			dir := filepath.Join(rt.dir(server), "cache")
			if rt.name == "getImage" {
				server.thumbnailDir = dir
			} else {
				server.subtitleDir = dir
			}
			for _, tc := range tests {
				path := filepath.Join(dir, tc.planted)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatalf("staging the directory of %q: %v", tc.planted, err)
				}
				if err := os.WriteFile(path, []byte(cached), 0o600); err != nil {
					t.Fatalf("staging %q: %v", tc.planted, err)
				}
			}

			request := func(id string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				rt.serve(server, rec, httptest.NewRequest(http.MethodGet, "/", nil), id)
				return rec
			}
			// The answer every refused row has to match byte for byte: a
			// well-formed id that names nothing.
			reference := request(rt.unknown)
			if reference.Code != http.StatusNotFound {
				t.Fatalf("%s for a minted id naming nothing = %d, want %d (body: %s)",
					rt.name, reference.Code, http.StatusNotFound, reference.Body)
			}

			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the status and the body.
					t.Parallel()

					rec := request(tc.id)

					if tc.wantServed {
						if rec.Code != http.StatusOK || rec.Body.String() != cached {
							t.Errorf("%s(%q) = %d with %q, want %d with the cached bytes: %s",
								rt.name, tc.id, rec.Code, rec.Body, http.StatusOK, tc.why)
						}
						return
					}
					if rec.Code != http.StatusNotFound {
						t.Fatalf("%s(%q) = %d, want %d (body: %s): %s",
							rt.name, tc.id, rec.Code, http.StatusNotFound, rec.Body, tc.why)
					}
					if got, want := rec.Body.String(), reference.Body.String(); got != want {
						t.Errorf("%s(%q) answered %s, want it identical to the answer a well-formed "+
							"id naming nothing gets, %s: %s", rt.name, tc.id, got, want, tc.why)
					}
				})
			}
		})
	}
}
