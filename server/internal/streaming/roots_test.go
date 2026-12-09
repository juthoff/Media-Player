// Tests for which library rows internal/streaming will open at all: the roots
// this boot was actually configured with, and how a stored path is matched
// against them.
//
// Package streaming_test, driving Issue and Serve. The check itself sits inside
// locate, which is unexported, and it is reached the way a request reaches it —
// an index holding a library row this boot's configuration does not, and a
// correctly signed token asking for a title under it.
//
// The state under test is one internal/storage produces on purpose:
// LibraryRepo.Sync never deletes a row, so a root a previous boot configured
// outlives its own configuration for as long as the index does. Taking the
// stored path on trust would let that row — or one written into the index by
// anything else with access to it — name any directory on the server, the
// filesystem root included, and os.OpenRoot would open it and Serve would hand
// out its bytes. Both scenario 1 rows therefore stage a row whose file really
// is readable through it, so that a refusal here cannot be confused with a file
// that was not there: without the membership check, both would play.
//
// The index harness, the fixture builder, the streamer builder and the request
// helper live in streamer_test.go; the token helpers in token_test.go.
//
// Scenarios:
//  1. a library row outside the configured roots is refused at both ends —
//     checks, per staged row: that Issue reports ErrTitleNotFound and Serve
//     reports ErrFileGone — the same outcomes either gives an unknown or a
//     vanished title, since a deconfigured root is reported no differently —
//     that no Grant came back, that Serve wrote no bytes, that a second
//     Streamer configured with that root serves exactly those bytes for the
//     same token, and that a title under the configured root still plays
//     through the refusing Streamer
//  2. a configured root matches a stored path however either is spelled —
//     checks, per pair of spellings: for a pair that names one directory, the
//     /stream/ prefix on Grant.URL, the status code and the bytes on the wire;
//     and for a configured root that merely contains the stored one, the same
//     refusal scenario 1 asserts
//
// Scenarios 3 and 4 need a symbolic link and live in roots_unix_test.go,
// and scenario 5 in root_swap_unix_test.go. The descriptor comparison that
// tells a swapped root apart is internal/rootdir's, and tested there.
//
// Out of scope:
//   - Roots naming something that is not a directory, or that is not there at
//     all. The membership check is on the string alone, and what happens when a
//     root will not open is resolve_test.go's subject.
//   - Whether main.go passes the roots it configured. That wiring is
//     cmd/mediaserver's, and this package is given them.
package streaming_test

import (
	"bytes"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// pathSeparator is the separator a spelling below appends or doubles, taken
// from the host rather than written as "/" so that the spellings mean the same
// thing wherever the tests run.
var pathSeparator = string(filepath.Separator)

// seedRoots reconciles several configured roots into the index in one call and
// returns them as stored, in the order given.
//
// seedRoot in streamer_test.go declares exactly one, which is all a scenario
// about a single library needs. Every scenario here needs two at once — the root
// the server was configured with and the row that is not it — and they cannot be
// two calls to seedRoot: Sync matches an existing row by path and then by name,
// so a second "Filme" would repoint the first rather than adding a second.
func seedRoots(t *testing.T, db *storage.DB, paths ...string) []library.Library {
	t.Helper()

	configured := make([]library.Library, 0, len(paths))
	for i, path := range paths {
		configured = append(configured, library.Library{
			Name: "Filme " + strconv.Itoa(i+1),
			Type: library.TypeMovie,
			Path: path,
		})
	}

	stored, err := db.Libraries().Sync(t.Context(), configured)
	if err != nil {
		t.Fatalf("seeding %d library roots: %v", len(paths), err)
	}
	if len(stored) != len(paths) {
		t.Fatalf("Sync returned %d roots, want %d", len(stored), len(paths))
	}
	return stored
}

// filesystemRoot returns the root of the volume a path lives on: "/" on unix,
// and the drive on Windows.
//
// It is what a crafted library row names to reach every file on the server, and
// it is walked up to rather than written as "/" so that the scenario is the same
// scenario on a host where that is not what the root is called.
func filesystemRoot(t *testing.T, path string) string {
	t.Helper()

	for {
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

// assertIssueRefusedRoot checks that Issue refuses a library row outside the
// configured roots the same way it refuses an identifier the index does not
// hold at all: a deconfigured root is an ordinary operator edit, not index
// corruption, so it is reported as ErrTitleNotFound rather than logged as a
// fault.
func assertIssueRefusedRoot(t *testing.T, err error) {
	t.Helper()

	if !errors.Is(err, streaming.ErrTitleNotFound) {
		t.Errorf("Issue() = %v, want ErrTitleNotFound: a library row outside the configured "+
			"roots is reported the same way an unknown title is", err)
	}
}

// assertServeRefusedRoot checks that Serve refuses a library row outside the
// configured roots the same way it refuses a file that has left the mount:
// locate's ErrTitleNotFound maps to ErrFileGone here exactly as it does for any
// other title that has since dropped out of the index.
func assertServeRefusedRoot(t *testing.T, err error) {
	t.Helper()

	if !errors.Is(err, streaming.ErrFileGone) {
		t.Errorf("Serve() = %v, want ErrFileGone: a library row outside the configured roots "+
			"is reported the same way a vanished file is", err)
	}
}

// TestConfiguredRoots checks that a library row is opened only when its path is
// one of the roots this boot was configured with. See the file header for the
// scenario list.
func TestConfiguredRoots(t *testing.T) {
	t.Parallel()

	t.Run("a library row outside the configured roots is refused at both ends", func(t *testing.T) {
		tests := []struct {
			name string
			// stray turns the file that is really on disk into the row that must be
			// refused: the path the library row holds, and the slash-separated path
			// stored beside it. Both rows resolve to those exact bytes, which is what
			// makes the refusal a refusal rather than a miss.
			stray func(t *testing.T, file string) (rootPath, relPath string)
		}{
			{
				// The ordinary way this row comes to exist: an operator drops a root
				// from the add-on's options, or repoints one, and Sync leaves the old
				// row behind because deleting it would wipe an index over a typo.
				name: "a root a previous boot configured and this one does not",
				stray: func(t *testing.T, file string) (string, string) {
					t.Helper()
					return filepath.Dir(file), filepath.Base(file)
				},
			},
			{
				// The crafted one, and the reason the check is not merely tidiness: a
				// row rooted at the filesystem itself turns a signed URL into a reader
				// for every file the server process can open, with the stored relative
				// path choosing which.
				name: "a crafted row rooted at the filesystem itself",
				stray: func(t *testing.T, file string) (string, string) {
					t.Helper()

					// Resolved first because the temporary directory reaches through a
					// symlink on some hosts — /var/folders on macOS — and the row has to
					// name a path that really does resolve from the filesystem root, or
					// the scenario would pass for the wrong reason.
					resolved, err := filepath.EvalSymlinks(file)
					if err != nil {
						t.Fatalf("resolving %s: %v", file, err)
					}
					root := filesystemRoot(t, resolved)
					rel, err := filepath.Rel(root, resolved)
					if err != nil {
						t.Fatalf("expressing %s below %s: %v", resolved, root, err)
					}
					return root, filepath.ToSlash(rel)
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Issue's error against ErrTitleNotFound and
				// Serve's against ErrFileGone, the absent Grant, the empty body, and
				// the bytes the configured root still serves.
				t.Parallel()

				const (
					// configuredRel is the title that stays playable throughout, which is
					// what separates "this row is refused" from "this server refuses".
					configuredRel = "Ein Film (2019).mp4"
					strayRel      = "Ein zweiter Film (2021).mp4"
				)
				configuredRoot := t.TempDir()
				configuredContent := mediaBytes(64)
				strayContent := mediaBytes(128)
				writeUnder(t, configuredRoot, configuredRel, configuredContent)
				strayFile := writeUnder(t, t.TempDir(), strayRel, strayContent)

				strayRootPath, strayRelPath := tc.stray(t, strayFile)

				db := openIndex(t)
				roots := seedRoots(t, db, configuredRoot, strayRootPath)
				configured, stray := roots[0], roots[1]

				strayMovie := indexMovie(t, db, stray,
					indexFile(t, db, stray, strayRelPath, true, nil), "Ein Film ausserhalb")
				playableMovie := indexMovie(t, db, configured,
					indexFile(t, db, configured, configuredRel, true, nil), "Ein Film")

				// Roots is given explicitly rather than left to newStreamer's default,
				// which is the whole scenario: the index holds two roots and this boot
				// was configured with one of them.
				stream := newStreamer(t, streaming.Options{
					DB:         db,
					SigningKey: []byte(testSigningKey),
					Roots:      []string{configuredRoot},
				})

				grant, err := stream.Issue(t.Context(), library.ItemMovie, strayMovie.ID, streaming.UnpairedHolder)
				assertIssueRefusedRoot(t, err)
				if grant != (streaming.Grant{}) {
					t.Errorf("Issue() returned %+v for a row outside the configured roots", grant)
				}

				// Minted directly, because Issue has just refused to mint one. The
				// sequence is the one that matters: a token minted while the row was
				// still configured must stop working when it is not.
				rec, serveErr := serve(t, stream, mintToken(t, library.ItemMovie, strayMovie.ID), nil)
				assertServeRefusedRoot(t, serveErr)
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes from a root this server was not configured with, "+
						"want none", rec.Body.Len())
				}

				// The same row, the same token and the same bytes through a second
				// Streamer that was configured with that root. This is what makes the
				// refusal above a refusal rather than a miss: nothing about the file,
				// the index or the token differs between the two calls, only which
				// roots the server was given — so a build without the check would have
				// served these bytes from a directory nobody configured, and this
				// assertion is what fails if the fixture ever stops being readable and
				// starts passing the scenario for the wrong reason.
				permissive := newStreamer(t, streaming.Options{
					DB:         db,
					SigningKey: []byte(testSigningKey),
					Roots:      []string{configuredRoot, strayRootPath},
				})
				rec, err = serve(t, permissive, mintToken(t, library.ItemMovie, strayMovie.ID), nil)
				if err != nil {
					t.Fatalf("Serve() over a Streamer configured with that root = %v, want the file: "+
						"the row resolves to bytes, and only the configuration refuses it", err)
				}
				if !bytes.Equal(rec.Body.Bytes(), strayContent) {
					t.Errorf("Serve() over a Streamer configured with that root wrote %d bytes, want "+
						"the %d on disk", rec.Body.Len(), len(strayContent))
				}

				// And the configured root is untouched by all of it, through the same
				// Streamer: the check refuses one row, not every row.
				grant, err = stream.Issue(t.Context(), library.ItemMovie, playableMovie.ID, streaming.UnpairedHolder)
				if err != nil {
					t.Fatalf("Issue() for a title under the configured root = %v, want a grant", err)
				}
				rec, err = serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
				if err != nil {
					t.Fatalf("Serve() for a title under the configured root = %v, want the file", err)
				}
				if !bytes.Equal(rec.Body.Bytes(), configuredContent) {
					t.Errorf("Serve() wrote %d bytes for the configured root, want the %d on disk",
						rec.Body.Len(), len(configuredContent))
				}
			})
		}
	})

	t.Run("a configured root matches a stored path however either is spelled", func(t *testing.T) {
		// A root reaches this check twice over as text: once out of the add-on's
		// options and once out of a database column written on some earlier boot. A
		// separator an operator left on the end of a form field, or a path a script
		// composed, must not be the difference between a household's films playing
		// and every one of them answering 500 — and matching them as raw strings
		// would make it exactly that.
		tests := []struct {
			name string
			// configured is how Options.Roots spells the directory, and stored is how
			// the library row does.
			configured func(dir string) string
			stored     func(dir string) string
			// wantServed is whether the two spellings name one directory.
			wantServed bool
		}{
			{
				name:       "a trailing separator on the configured root",
				configured: func(dir string) string { return dir + pathSeparator },
				stored:     func(dir string) string { return dir },
				wantServed: true,
			},
			{
				name:       "a \".\" segment on the configured root",
				configured: func(dir string) string { return dir + pathSeparator + "." },
				stored:     func(dir string) string { return dir },
				wantServed: true,
			},
			{
				// Lexical, so the directory stepped into and back out of need not exist:
				// filepath.Clean resolves the pair without touching the filesystem,
				// which is the same thing it does to a path an operator typed.
				name:       "a \"..\" detour through a directory that is not there",
				configured: func(dir string) string { return dir + pathSeparator + "Ordner" + pathSeparator + ".." },
				stored:     func(dir string) string { return dir },
				wantServed: true,
			},
			{
				name:       "doubled separators in the configured root",
				configured: func(dir string) string { return dir + pathSeparator + pathSeparator },
				stored:     func(dir string) string { return dir },
				wantServed: true,
			},
			{
				// The other side of the comparison: the stored column is the one value
				// here that this boot did not write, so it is the likelier of the two
				// to be spelled by something else.
				name:       "a trailing separator on the stored row",
				configured: func(dir string) string { return dir },
				stored:     func(dir string) string { return dir + pathSeparator },
				wantServed: true,
			},
			{
				// Membership, not containment. A row nested inside a configured root is
				// still not that root, and accepting it would hand the check back to
				// whatever wrote the row: "/media" configured would authorise every
				// library row anyone could write below it.
				name:       "a configured root that merely contains the stored one",
				configured: func(dir string) string { return filepath.Dir(dir) },
				stored:     func(dir string) string { return dir },
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Grant.URL's prefix, the status code and the body
				// against the file on disk for a pair naming one directory; and Issue's
				// ErrTitleNotFound, Serve's ErrFileGone and the empty body for a pair
				// that does not.
				t.Parallel()

				const relPath = "Ein Film (2019).mp4"
				content := mediaBytes(96)
				dir := t.TempDir()
				writeUnder(t, dir, relPath, content)

				db := openIndex(t)
				root := seedRoots(t, db, tc.stored(dir))[0]
				movie := indexMovie(t, db, root, indexFile(t, db, root, relPath, true, nil), "Ein Film")
				stream := newStreamer(t, streaming.Options{
					DB:         db,
					SigningKey: []byte(testSigningKey),
					Roots:      []string{tc.configured(dir)},
				})

				grant, err := stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedHolder)
				if !tc.wantServed {
					assertIssueRefusedRoot(t, err)
					if grant != (streaming.Grant{}) {
						t.Errorf("Issue() returned %+v for a root that was not configured", grant)
					}

					rec, serveErr := serve(t, stream, mintToken(t, library.ItemMovie, movie.ID), nil)
					assertServeRefusedRoot(t, serveErr)
					if rec.Body.Len() != 0 {
						t.Errorf("Serve() wrote %d bytes for a root that was not configured, want none",
							rec.Body.Len())
					}
					return
				}

				if err != nil {
					t.Fatalf("Issue() over %q configured as %q = %v, want a grant: the two spell one "+
						"directory", tc.stored(dir), tc.configured(dir), err)
				}
				if !strings.HasPrefix(grant.URL, "/stream/") {
					t.Errorf("Grant.URL = %q, want it rooted at the contract's /stream/", grant.URL)
				}

				rec, err := serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
				if err != nil {
					t.Fatalf("Serve() = %v, want the file", err)
				}
				if rec.Code != http.StatusOK {
					t.Errorf("Serve() answered %d, want %d", rec.Code, http.StatusOK)
				}
				if !bytes.Equal(rec.Body.Bytes(), content) {
					t.Errorf("Serve() wrote %d bytes, want the %d on disk", rec.Body.Len(), len(content))
				}
			})
		}
	})
}
